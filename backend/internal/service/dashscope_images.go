package service

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
)

const dashScopeImagePath = "/api/v1/services/aigc/multimodal-generation/generation"

// joinMediaUpstreamPath preserves gateway prefixes and avoids duplicating a
// protocol prefix already present in the configured base URL.
func joinMediaUpstreamPath(base, endpoint string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(base))
	if err != nil || u.Scheme == "" || u.Host == "" || u.RawQuery != "" || u.Fragment != "" {
		return "", fmt.Errorf("invalid media upstream base URL")
	}
	basePath := strings.TrimRight(u.Path, "/")
	parts := strings.Split(strings.Trim(endpoint, "/"), "/")
	overlap := 0
	for i := len(parts); i > 0; i-- {
		if strings.HasSuffix(basePath, "/"+strings.Join(parts[:i], "/")) {
			overlap = i
			break
		}
	}
	if overlap < len(parts) {
		basePath += "/" + strings.Join(parts[overlap:], "/")
	}
	u.Path, u.RawPath = basePath, ""
	return u.String(), nil
}

func (s *OpenAIGatewayService) forwardDashScopeImage(ctx context.Context, c *gin.Context, account *Account, parsed *OpenAIImagesRequest, requestModel, upstreamModel string) (*OpenAIForwardResult, error) {
	invalid := func(reason string) (*OpenAIForwardResult, error) {
		return nil, &GrokMediaInputValidationError{Reason: reason}
	}
	if parsed.IsEdits() || parsed.Stream || parsed.HasNativeOptions || parsed.HasMask || parsed.Multipart {
		return invalid("DashScope image adapter supports non-streaming text-to-image requests only")
	}
	if parsed.ResponseFormat != "" && parsed.ResponseFormat != "url" && parsed.ResponseFormat != "b64_json" {
		return invalid("unsupported response_format for DashScope image")
	}
	if strings.TrimSpace(parsed.Prompt) == "" {
		return invalid("prompt is required")
	}
	var requestFields map[string]json.RawMessage
	if err := json.Unmarshal(parsed.Body, &requestFields); err != nil {
		return invalid("invalid image request")
	}
	for name := range requestFields {
		switch name {
		case "model", "prompt", "n", "size", "response_format", "stream":
		default:
			return invalid("unsupported DashScope image field: " + name)
		}
	}
	key := getAPIKeyFromContext(c)
	configuredPrice := key != nil && key.Group != nil && key.Group.GetImagePrice(parsed.SizeTier) != nil
	pricing := s.resolveOpenAIChannelPricing(ctx, requestModel, key)
	configuredPerImage := pricing != nil && (pricing.Mode == BillingModeImage || pricing.Mode == BillingModePerRequest)
	if !configuredPerImage && !(imageCountBillingEnabled(key) && configuredPrice) {
		return invalid("configure per-image pricing for this Wan model before submitting")
	}
	parameters := map[string]any{"n": parsed.N}
	if parsed.ExplicitSize {
		parameters["size"] = parsed.Size
	}
	payload, err := json.Marshal(map[string]any{
		"model":      upstreamModel,
		"input":      map[string]any{"messages": []any{map[string]any{"role": "user", "content": []any{map[string]any{"text": parsed.Prompt}}}}},
		"parameters": parameters,
	})
	if err != nil {
		return nil, err
	}
	base, err := s.validateUpstreamBaseURL(account.GetCredential("base_url"))
	if err != nil {
		return nil, err
	}
	target, err := joinMediaUpstreamPath(base, dashScopeImagePath)
	if err != nil {
		return nil, err
	}
	upstreamCtx, cancel := detachUpstreamContext(ctx, s.openAIImageDrainTimeout())
	defer cancel()
	req, err := http.NewRequestWithContext(upstreamCtx, http.MethodPost, target, bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+account.GetCredential("api_key"))
	req.Header.Set("Content-Type", "application/json")
	account.ApplyHeaderOverrides(req.Context(), req.Header)
	start := time.Now()
	resp, err := s.doOpenAIUpstream(req, accountProxyURL(account), account)
	SetOpsLatencyMs(c, OpsUpstreamLatencyMsKey, time.Since(start).Milliseconds())
	if err != nil {
		return nil, fmt.Errorf("DashScope image upstream request failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return s.handleOpenAIImagesErrorResponse(upstreamCtx, resp, c, account, upstreamModel)
	}
	body, err := ReadUpstreamResponseBody(resp.Body, s.cfg, c, openAITooLargeError)
	if err != nil {
		return nil, err
	}
	urls := dashScopeImageURLs(body)
	if len(urls) == 0 {
		return nil, fmt.Errorf("DashScope image response has no image outputs")
	}
	result := &OpenAIForwardResult{RequestID: resp.Header.Get("x-request-id"), Model: requestModel, UpstreamModel: upstreamModel, Duration: time.Since(start), ImageEndpoint: true, ImageCount: len(urls), ImageSize: parsed.SizeTier, ImageInputSize: parsed.Size, ResponseHeaders: resp.Header.Clone(), UpstreamEndpoint: dashScopeImagePath}
	data := make([]map[string]string, 0, len(urls))
	for _, imageURL := range urls {
		item := map[string]string{"url": imageURL}
		if parsed.ResponseFormat == "b64_json" {
			encoded, downloadErr := s.fetchOpenAIImageURLBase64(upstreamCtx, account, imageURL)
			if downloadErr != nil {
				c.JSON(http.StatusBadGateway, gin.H{"error": gin.H{"type": "upstream_error", "message": "generated image could not be downloaded"}})
				return result, fmt.Errorf("generated image could not be downloaded")
			}
			item = map[string]string{"b64_json": encoded}
		}
		data = append(data, item)
	}
	SetActualOpenAIUpstreamEndpoint(c, dashScopeImagePath)
	c.JSON(http.StatusOK, gin.H{"created": time.Now().Unix(), "data": data})
	return result, nil
}

func accountProxyURL(account *Account) string {
	if account != nil && account.ProxyID != nil && account.Proxy != nil {
		return account.Proxy.URL()
	}
	return ""
}

func dashScopeImageURLs(body []byte) []string {
	seen := map[string]bool{}
	var urls []string
	add := func(value string) {
		value = strings.TrimSpace(value)
		u, err := url.Parse(value)
		if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || seen[value] {
			return
		}
		seen[value] = true
		urls = append(urls, value)
	}
	for _, path := range []string{"output.images", "output.results"} {
		for _, item := range gjson.GetBytes(body, path).Array() {
			add(item.Get("url").String())
			add(item.Get("image").String())
		}
	}
	for _, choice := range gjson.GetBytes(body, "output.choices").Array() {
		for _, item := range choice.Get("message.content").Array() {
			add(item.Get("image").String())
			add(item.Get("url").String())
		}
	}
	return urls
}
