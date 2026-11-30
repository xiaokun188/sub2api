package service

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/tidwall/gjson"
)

var authenticityTokenizerPrompts = []string{
	"Tokenizer probe A: Hello 世界 — café, naïve, Здравствуйте, مرحبا, 😀.",
	"Tokenizer probe B: 0123456789 abcABC _-+= []{} () <> /\\ | ~ ^ `.",
	"Tokenizer probe C: repeat repeat repeat repeat 甲乙丙丁 alpha-beta gamma_delta.",
}

const (
	authenticitySignalPass = "pass"
	authenticitySignalFail = "fail"
	authenticitySignalSkip = "skip"
)

// RunAuthenticityCheck runs the configured authenticity probes for every
// selected model and persists each result. It is intentionally independent of
// health history so a failed signal never changes channel availability.
func (s *ChannelMonitorService) RunAuthenticityCheck(ctx context.Context, id int64) ([]*AuthenticityResult, error) {
	rt := s.probeRuntime(ctx)
	if !rt.Enabled {
		return nil, ErrChannelMonitorDisabled
	}
	if !rt.ActiveProbesAllowed() {
		return nil, ErrChannelMonitorActiveProbesRetired
	}
	m, err := s.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	if m.APIKeyDecryptFailed {
		return nil, ErrChannelMonitorAPIKeyDecryptFailed
	}
	if !m.AuthenticityEnabled {
		return nil, fmt.Errorf("authenticity checks are disabled")
	}
	if err := validateAuthenticityConfig(true, normalizeAuthenticityEveryN(m.AuthenticityEveryN), m.Provider, m.CheckMode, m.BodyOverrideMode); err != nil {
		return nil, err
	}
	models := append([]string(nil), m.AuthenticityModels...)
	if len(models) == 0 {
		models = []string{m.PrimaryModel}
	}
	results := make([]*AuthenticityResult, 0, len(models))
	for _, model := range models {
		res := runAuthenticityCheck(ctx, m, model, s.billing)
		res.MonitorID = m.ID
		if err := s.repo.InsertAuthenticityCheck(ctx, res); err != nil {
			return results, fmt.Errorf("persist authenticity check: %w", err)
		}
		results = append(results, res)
	}
	return results, nil
}

func runAuthenticityCheck(ctx context.Context, m *ChannelMonitor, model string, billing *BillingService) *AuthenticityResult {
	started := time.Now()
	res := &AuthenticityResult{Model: model, Verdict: AuthenticityVerdictUnknown, CheckedAt: started, Signals: []AuthenticitySignal{}}
	var usage UsageTokens
	opts := &CheckOptions{APIMode: m.APIMode, ExtraHeaders: m.ExtraHeaders, BodyOverrideMode: MonitorBodyOverrideModeOff}
	if m.BodyOverrideMode == MonitorBodyOverrideModeMerge {
		opts.BodyOverrideMode = m.BodyOverrideMode
		opts.BodyOverride = m.BodyOverride
	}

	// S5: the upstream self-reported model is cheap and useful when a relay is honest.
	_, raw, status, err := callProvider(ctx, m.Provider, m.Endpoint, m.APIKey, model, "Reply with the single word OK.", opts)
	if err != nil || status < 200 || status >= 300 {
		res.Signals = append(res.Signals, AuthenticitySignal{Signal: "self_report", Result: authenticitySignalSkip, Weight: 10, Detail: "probe request failed"})
	} else {
		usage = addAuthenticityUsage(usage, parseMonitorUsage(m.Provider, checkAPIMode(opts), []byte(raw)))
		reported := reportedMonitorModel(m.Provider, m.APIMode, []byte(raw))
		if reported == "" || strings.EqualFold(reported, model) {
			res.Signals = append(res.Signals, AuthenticitySignal{Signal: "self_report", Result: authenticitySignalPass, Weight: 10, Detail: reported})
		} else {
			res.Signals = append(res.Signals, AuthenticitySignal{Signal: "self_report", Result: authenticitySignalFail, Weight: 30, Detail: reported})
		}
	}

	// S1: usage must be present for the fixed tokenizer probes. A missing usage
	// field is a skip; three missing values are surfaced as unknown rather than a
	// counterfeit verdict because compatible relays commonly omit usage.
	usagePass, usageFail, usageSeen := 0, 0, 0
	for _, prompt := range authenticityTokenizerPrompts {
		_, body, code, callErr := callProvider(ctx, m.Provider, m.Endpoint, m.APIKey, model, prompt, opts)
		if callErr != nil || code < 200 || code >= 300 {
			continue
		}
		u := parseMonitorUsage(m.Provider, checkAPIMode(opts), []byte(body))
		usage = addAuthenticityUsage(usage, u)
		if u.InputTokens <= 0 {
			continue
		}
		usageSeen++
		if tokenizerUsageInRange(m.Provider, model, u.InputTokens) {
			usagePass++
		} else {
			usageFail++
		}
	}
	if usageSeen == 0 {
		res.Signals = append(res.Signals, AuthenticitySignal{Signal: "tokenizer", Result: authenticitySignalSkip, Weight: 35, Detail: "usage.input_tokens unavailable"})
	} else if usageFail > 0 && usageFail >= usagePass {
		res.Signals = append(res.Signals, AuthenticitySignal{Signal: "tokenizer", Result: authenticitySignalFail, Weight: 35, Detail: fmt.Sprintf("%d/%d probes outside calibrated range", usageFail, usageSeen)})
	} else {
		res.Signals = append(res.Signals, AuthenticitySignal{Signal: "tokenizer", Result: authenticitySignalPass, Weight: 35, Detail: fmt.Sprintf("%d/%d probes in calibrated range", usagePass, usageSeen)})
	}

	// S2: Anthropic cache semantics are distinctive. Other providers are kept as
	// an explicit skip until their cache contracts are added to the signal table.
	if m.Provider == MonitorProviderAnthropic {
		cacheResult, detail, cacheUsage := runAnthropicCacheProbe(ctx, m, model, opts)
		usage = addAuthenticityUsage(usage, cacheUsage)
		res.Signals = append(res.Signals, AuthenticitySignal{Signal: "prompt_cache", Result: cacheResult, Weight: 25, Detail: detail})
	} else {
		res.Signals = append(res.Signals, AuthenticitySignal{Signal: "prompt_cache", Result: authenticitySignalSkip, Weight: 25, Detail: "provider cache contract not calibrated"})
	}

	// S3: basic capability screening only; these questions cannot establish model
	// identity or a statistically significant degradation of model performance.
	for _, q := range []struct{ prompt, answer, name string }{
		{"Capability L2. Return only the result of 37*19.", "703", "capability_l2"},
		{"Capability L3. Return only the letters in reverse order: A C E G.", "G E C A", "capability_l3"},
	} {
		text, body, code, callErr := callProvider(ctx, m.Provider, m.Endpoint, m.APIKey, model, q.prompt, opts)
		if callErr != nil || code < 200 || code >= 300 {
			res.Signals = append(res.Signals, AuthenticitySignal{Signal: q.name, Result: authenticitySignalSkip, Weight: 10, Detail: "probe request failed"})
			continue
		}
		usage = addAuthenticityUsage(usage, parseMonitorUsage(m.Provider, checkAPIMode(opts), []byte(body)))
		if strings.EqualFold(strings.TrimSpace(text), q.answer) {
			res.Signals = append(res.Signals, AuthenticitySignal{Signal: q.name, Result: authenticitySignalPass, Weight: 10, Detail: "exact answer"})
		} else {
			res.Signals = append(res.Signals, AuthenticitySignal{Signal: q.name, Result: authenticitySignalFail, Weight: 10, Detail: "graded answer mismatch"})
		}
	}
	latency := int(time.Since(started) / time.Millisecond)
	res.LatencyMs = &latency
	if billing != nil && (usage.InputTokens > 0 || usage.OutputTokens > 0 || usage.CacheCreationTokens > 0 || usage.CacheReadTokens > 0) {
		if breakdown, err := billing.CalculateCost(model, usage, 1.0); err == nil && breakdown != nil {
			res.Cost = breakdown.TotalCost
		}
	}
	res.Score, res.Verdict = aggregateAuthenticitySignals(res.Signals)
	return res
}

func runAnthropicCacheProbe(ctx context.Context, m *ChannelMonitor, model string, opts *CheckOptions) (string, string, MonitorUsageTokens) {
	adapter, _, ok := providerAdapterFor(MonitorProviderAnthropic, "")
	if !ok {
		return authenticitySignalSkip, "adapter unavailable", MonitorUsageTokens{}
	}
	body, err := adapter.buildBody(model, "Cache probe: respond OK.")
	if err != nil {
		return authenticitySignalSkip, "body build failed", MonitorUsageTokens{}
	}
	var obj map[string]any
	if json.Unmarshal(body, &obj) != nil {
		return authenticitySignalSkip, "body build failed", MonitorUsageTokens{}
	}
	obj["system"] = []map[string]any{{"type": "text", "text": "cache probe", "cache_control": map[string]string{"type": "ephemeral"}}}
	body, _ = json.Marshal(obj)
	full := joinURL(m.Endpoint, monitorRequestPath(MonitorProviderAnthropic, m.Endpoint, adapter, model))
	body1, code1, err1 := postRawJSON(ctx, full, body, mergeHeaders(adapter.buildHeaders(m.APIKey), opts))
	body2, code2, err2 := postRawJSON(ctx, full, body, mergeHeaders(adapter.buildHeaders(m.APIKey), opts))
	if err1 != nil || err2 != nil || code1 < 200 || code1 >= 300 || code2 < 200 || code2 >= 300 {
		return authenticitySignalFail, "cache probe request failed", MonitorUsageTokens{}
	}
	u1 := parseMonitorUsage(MonitorProviderAnthropic, "", body1)
	u2 := parseMonitorUsage(MonitorProviderAnthropic, "", body2)
	if u2.CacheReadTokens > 0 {
		return authenticitySignalPass, fmt.Sprintf("cache_read_input_tokens=%d", u2.CacheReadTokens), addMonitorUsage(u1, u2)
	}
	return authenticitySignalFail, "cache_read_input_tokens missing", addMonitorUsage(u1, u2)
}

func addAuthenticityUsage(a UsageTokens, b MonitorUsageTokens) UsageTokens {
	return UsageTokens{InputTokens: a.InputTokens + b.InputTokens, OutputTokens: a.OutputTokens + b.OutputTokens, CacheCreationTokens: a.CacheCreationTokens + b.CacheCreationTokens, CacheReadTokens: a.CacheReadTokens + b.CacheReadTokens}
}

func addMonitorUsage(a, b MonitorUsageTokens) MonitorUsageTokens {
	return MonitorUsageTokens{InputTokens: a.InputTokens + b.InputTokens, OutputTokens: a.OutputTokens + b.OutputTokens, CacheCreationTokens: a.CacheCreationTokens + b.CacheCreationTokens, CacheReadTokens: a.CacheReadTokens + b.CacheReadTokens}
}

func tokenizerUsageInRange(provider, model string, input int) bool {
	if input <= 0 {
		return false
	}
	// Broad family calibration intentionally tolerates tokenizer upgrades while
	// still catching gross cross-family mappings and fabricated zero usage.
	if provider == MonitorProviderAnthropic || strings.Contains(strings.ToLower(model), "claude") {
		return input >= 8 && input <= 180
	}
	return input >= 5 && input <= 240
}

func reportedMonitorModel(provider, apiMode string, body []byte) string {
	if provider == MonitorProviderAnthropic {
		return gjson.GetBytes(body, "model").String()
	}
	if provider == MonitorProviderGemini {
		return gjson.GetBytes(body, "modelVersion").String()
	}
	if provider == MonitorProviderOpenAI && defaultAPIMode(apiMode) == MonitorAPIModeResponses {
		return gjson.GetBytes(body, "model").String()
	}
	return gjson.GetBytes(body, "model").String()
}

func aggregateAuthenticitySignals(signals []AuthenticitySignal) (int, string) {
	var total, passed, fails, effective int
	strongFail := false
	for _, s := range signals {
		if s.Result == authenticitySignalSkip {
			continue
		}
		effective++
		total += s.Weight
		if s.Result == authenticitySignalPass {
			passed += s.Weight
		}
		if s.Result == authenticitySignalFail {
			fails += s.Weight
			if s.Signal == "self_report" || s.Signal == "tokenizer" {
				strongFail = true
			}
		}
	}
	if effective == 0 {
		return 0, AuthenticityVerdictUnknown
	}
	score := 0
	if total > 0 {
		score = passed * 100 / total
	}
	if strongFail {
		return score, AuthenticityVerdictCounterfeit
	}
	if score < 55 || fails >= 20 {
		return score, AuthenticityVerdictSuspicious
	}
	return score, AuthenticityVerdictAuthentic
}
