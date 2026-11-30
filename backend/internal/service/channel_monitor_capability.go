package service

import (
	"context"
	"log/slog"
	"sort"
	"time"
)

const monitorCapabilityWindow = 20

// MonitorCapabilitySummary is safe for the user-facing status page. It contains
// only graded capability outcomes, never credentials, prompts, or upstream errors.
type MonitorCapabilitySummary struct {
	Model             string                   `json:"model"`
	State             string                   `json:"state"`
	IntervalSeconds   int                      `json:"interval_seconds"`
	StaleAfterSeconds int                      `json:"stale_after_seconds"`
	CheckedAt         *time.Time               `json:"checked_at,omitempty"`
	Checks            []MonitorCapabilityPoint `json:"checks"`
}

type MonitorCapabilityPoint struct {
	Status    string    `json:"status"`
	CheckedAt time.Time `json:"checked_at"`
}

type monitorCapabilityRepository interface {
	ListRecentAuthenticityForMonitors(context.Context, []int64, map[int64]string, int) (map[int64][]*AuthenticityHistoryEntry, error)
}

type monitorCapabilitySource struct {
	Provider string
	Summary  *MonitorCapabilitySummary
}

// capabilitySources reads enabled monitors without decrypting their API keys.
// V2 only consumes these saved results; it never starts an active probe.
func (s *ChannelMonitorService) capabilitySources(ctx context.Context, ids map[int64]bool) map[int64]monitorCapabilitySource {
	monitors, err := s.repo.ListEnabled(ctx)
	if err != nil {
		slog.Warn("channel_monitor: load capability sources failed", "error", err)
		return nil
	}
	selected := make([]*ChannelMonitor, 0, len(ids))
	for _, m := range monitors {
		if ids[m.ID] {
			selected = append(selected, m)
		}
	}
	summaries := s.batchCapabilitySummaries(ctx, selected)
	out := make(map[int64]monitorCapabilitySource, len(monitors))
	for _, m := range selected {
		out[m.ID] = monitorCapabilitySource{Provider: m.Provider, Summary: summaries[m.ID]}
	}
	return out
}

func (s *ChannelMonitorService) batchCapabilitySummaries(ctx context.Context, monitors []*ChannelMonitor) map[int64]*MonitorCapabilitySummary {
	out := make(map[int64]*MonitorCapabilitySummary, len(monitors))
	ids := make([]int64, 0, len(monitors))
	models := make(map[int64]string, len(monitors))
	for _, m := range monitors {
		out[m.ID] = buildMonitorCapabilitySummary(m, nil, time.Now())
		if monitorCapabilityEnabled(m) {
			ids = append(ids, m.ID)
			models[m.ID] = m.PrimaryModel
		}
	}
	reader, ok := s.repo.(monitorCapabilityRepository)
	if !ok || len(ids) == 0 {
		return out
	}
	history, err := reader.ListRecentAuthenticityForMonitors(ctx, ids, models, monitorCapabilityWindow)
	if err != nil {
		slog.Warn("channel_monitor: batch capability history failed", "error", err)
		return out
	}
	for _, m := range monitors {
		out[m.ID] = buildMonitorCapabilitySummary(m, history[m.ID], time.Now())
	}
	return out
}

func monitorCapabilityEnabled(m *ChannelMonitor) bool {
	if !m.AuthenticityEnabled || defaultCheckMode(m.CheckMode) == MonitorCheckModeQuota {
		return false
	}
	if len(m.AuthenticityModels) == 0 {
		return true
	}
	for _, model := range m.AuthenticityModels {
		if model == m.PrimaryModel {
			return true
		}
	}
	return false
}

func buildMonitorCapabilitySummary(m *ChannelMonitor, history []*AuthenticityHistoryEntry, now time.Time) *MonitorCapabilitySummary {
	interval := m.IntervalSeconds * normalizeAuthenticityEveryN(m.AuthenticityEveryN)
	// Allow jitter plus one delayed/failed cycle before expiring a result.
	staleAfter := 3 * (m.IntervalSeconds + m.JitterSeconds) * normalizeAuthenticityEveryN(m.AuthenticityEveryN)
	if staleAfter < 300 {
		staleAfter = 300
	}
	out := &MonitorCapabilitySummary{Model: m.PrimaryModel, State: "disabled", IntervalSeconds: interval,
		StaleAfterSeconds: staleAfter, Checks: []MonitorCapabilityPoint{}}
	if !monitorCapabilityEnabled(m) {
		return out
	}
	out.State = "unknown"
	entries := make([]*AuthenticityHistoryEntry, 0, len(history))
	for _, entry := range history {
		if entry != nil && entry.Model == m.PrimaryModel {
			entries = append(entries, entry)
		}
	}
	sort.SliceStable(entries, func(i, j int) bool { return entries[i].CheckedAt.After(entries[j].CheckedAt) })
	if len(entries) > monitorCapabilityWindow {
		entries = entries[:monitorCapabilityWindow]
	}
	for _, entry := range entries {
		out.Checks = append(out.Checks, MonitorCapabilityPoint{Status: capabilityPointStatus(entry.Signals), CheckedAt: entry.CheckedAt})
	}
	if len(out.Checks) > 0 {
		out.CheckedAt = &out.Checks[0].CheckedAt
		out.State = out.Checks[0].Status
		if now.Sub(*out.CheckedAt) > time.Duration(staleAfter)*time.Second {
			out.State = "stale"
		}
	}
	return out
}

func capabilityPointStatus(signals []AuthenticitySignal) string {
	passed := make(map[string]bool, 2)
	for _, signal := range signals {
		if signal.Signal != "capability_l2" && signal.Signal != "capability_l3" {
			continue
		}
		// Legacy "answer mismatch" conflated network errors and wrong answers.
		// Only newly graded failures may produce a red capability bar.
		if signal.Result == authenticitySignalFail && signal.Detail == "graded answer mismatch" {
			return "failed"
		}
		passed[signal.Signal] = signal.Result == authenticitySignalPass
	}
	if passed["capability_l2"] && passed["capability_l3"] {
		return "passed"
	}
	return "unknown"
}
