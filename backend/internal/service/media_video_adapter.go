package service

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"mime"
	"mime/multipart"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/abema/go-mp4"
	"github.com/tidwall/gjson"
)

const (
	dashScopeVideoPath = "/api/v1/services/aigc/video-generation/video-synthesis"
	dashScopeTaskPath  = "/api/v1/tasks"
	seedanceVideoPath  = "/api/v3/contents/generations/tasks"
	openAIVideoPath    = "/v1/videos"
)

// MediaVideoRequest is the common subset translated between video protocols.
// The original body is retained only until submission for transparent relays.
type DashScopeVideoMedia struct {
	Type string `json:"type"`
	URL  string `json:"url"`
}

type MediaVideoRequest struct {
	Model, Prompt, Size, Reference string
	RoutingModel                   string
	Seconds                        int
	Media                          []DashScopeVideoMedia
	Parameters                     map[string]any
	Body                           []byte
	ContentType                    string
}

func ParseMediaVideoRequest(contentType string, body []byte) (*MediaVideoRequest, error) {
	r := &MediaVideoRequest{Body: body, ContentType: contentType}
	mediaType, params, _ := mime.ParseMediaType(contentType)
	values := map[string]string{}
	if mediaType == "multipart/form-data" {
		if params["boundary"] == "" {
			return nil, fmt.Errorf("multipart boundary is required")
		}
		reader := multipart.NewReader(bytes.NewReader(body), params["boundary"])
		for {
			part, err := reader.NextPart()
			if err == io.EOF {
				break
			}
			if err != nil {
				return nil, err
			}
			data, err := io.ReadAll(io.LimitReader(part, 20<<20+1))
			_ = part.Close()
			if err != nil || len(data) > 20<<20 {
				return nil, fmt.Errorf("video input part too large")
			}
			key := part.FormName()
			if _, exists := values[key]; exists {
				return nil, fmt.Errorf("duplicate video field %s", key)
			}
			if part.FileName() != "" {
				if key != "input_reference" {
					return nil, fmt.Errorf("unsupported file field %s", key)
				}
				ct := http.DetectContentType(data)
				if !strings.HasPrefix(ct, "image/") {
					return nil, fmt.Errorf("input_reference must be an image")
				}
				values[key] = "data:" + ct + ";base64," + base64.StdEncoding.EncodeToString(data)
			} else {
				values[key] = string(data)
			}
		}
	} else {
		if !gjson.ValidBytes(body) || !gjson.ParseBytes(body).IsObject() {
			return nil, fmt.Errorf("video request must be a JSON object")
		}
		for _, key := range []string{"model", "prompt", "size", "seconds"} {
			values[key] = gjson.GetBytes(body, key).String()
		}
		duration := gjson.GetBytes(body, "duration")
		if duration.Type == gjson.Number {
			values["duration"] = duration.Raw
		} else {
			values["duration"] = duration.String()
		}
		ref := gjson.GetBytes(body, "input_reference")
		if ref.Type == gjson.String {
			values["input_reference"] = ref.String()
		} else if ref.Exists() {
			if !ref.IsObject() {
				return nil, fmt.Errorf("input_reference must contain an image_url")
			}
			if ref.Get("file_id").Exists() {
				return nil, fmt.Errorf("input_reference.file_id is not supported")
			}
			values["input_reference"] = ref.Get("image_url").String()
		}
		if ref.Exists() && strings.TrimSpace(values["input_reference"]) == "" {
			return nil, fmt.Errorf("input_reference.image_url is required")
		}
	}
	r.Model, r.Prompt = strings.TrimSpace(values["model"]), strings.TrimSpace(values["prompt"])
	r.Size, r.Reference = strings.TrimSpace(values["size"]), strings.TrimSpace(values["input_reference"])
	if r.Model == "" || r.Prompt == "" {
		return nil, fmt.Errorf("model and prompt are required")
	}
	if value := firstNonEmptyVideoValue(strings.TrimSpace(values["seconds"]), strings.TrimSpace(values["duration"])); value != "" {
		seconds, err := strconv.Atoi(value)
		validDuration := seconds >= 1 && seconds <= 600
		if IsCanvasEmbedWan3VideoModel(r.Model) {
			validDuration = seconds == -1 || seconds >= 2 && seconds <= 30
		}
		if err != nil || !validDuration {
			return nil, fmt.Errorf("invalid video duration")
		}
		r.Seconds = seconds
	}
	if IsCanvasEmbedWan3VideoModel(r.Model) {
		if err := parseWan3DashScopeMetadata(body, r); err != nil {
			return nil, err
		}
	}
	return r, nil
}

func firstNonEmptyVideoValue(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}

func parseWan3DashScopeMetadata(body []byte, request *MediaVideoRequest) error {
	var topLevel map[string]json.RawMessage
	if err := json.Unmarshal(body, &topLevel); err != nil {
		return err
	}
	for key := range topLevel {
		if key != "model" && key != "prompt" && key != "duration" && key != "seconds" && key != "size" && key != "input_reference" && key != "metadata" {
			return fmt.Errorf("field %s is not supported for Wan 3", key)
		}
	}
	if request.Reference != "" {
		return fmt.Errorf("Wan 3 references must use metadata.input.media")
	}
	metadata := gjson.GetBytes(body, "metadata")
	if !metadata.Exists() {
		return nil
	}
	if !metadata.IsObject() {
		return fmt.Errorf("metadata must be an object")
	}
	var envelope map[string]json.RawMessage
	if err := json.Unmarshal([]byte(metadata.Raw), &envelope); err != nil {
		return err
	}
	for key := range envelope {
		if key != "input" && key != "parameters" {
			return fmt.Errorf("metadata.%s is not supported", key)
		}
	}
	if raw := envelope["input"]; len(raw) > 0 {
		var input map[string]json.RawMessage
		if err := json.Unmarshal(raw, &input); err != nil || !gjson.ParseBytes(raw).IsObject() {
			return fmt.Errorf("metadata.input must be an object")
		}
		for key := range input {
			if key != "media" {
				return fmt.Errorf("metadata.input.%s is not supported", key)
			}
		}
		if mediaRaw := input["media"]; len(mediaRaw) > 0 {
			var items []json.RawMessage
			if err := json.Unmarshal(mediaRaw, &items); err != nil || !gjson.ParseBytes(mediaRaw).IsArray() || len(items) > 20 {
				return fmt.Errorf("metadata.input.media must contain at most 20 valid items")
			}
			counts := map[string]int{}
			for _, rawItem := range items {
				var fields map[string]json.RawMessage
				if err := json.Unmarshal(rawItem, &fields); err != nil {
					return fmt.Errorf("media item must be an object")
				}
				for key := range fields {
					if key != "type" && key != "url" {
						return fmt.Errorf("media.%s is not supported", key)
					}
				}
				var item DashScopeVideoMedia
				if err := json.Unmarshal(rawItem, &item); err != nil {
					return fmt.Errorf("media type and url must be strings")
				}
				if item.Type != "reference_image" && item.Type != "first_frame" && item.Type != "last_frame" && item.Type != "reference_video" && item.Type != "reference_audio" {
					return fmt.Errorf("unsupported Wan 3 media type")
				}
				if err := validateWan3MediaURL(item.URL, item.Type); err != nil {
					return err
				}
				counts[item.Type]++
				request.Media = append(request.Media, item)
			}
			if counts["reference_image"] > 10 || counts["first_frame"] > 1 || counts["last_frame"] > 1 || counts["reference_video"] > 5 || counts["reference_audio"] > 5 {
				return fmt.Errorf("Wan 3 media count exceeds limits")
			}
			if counts["first_frame"] > 0 && counts["reference_image"]+counts["reference_video"]+counts["reference_audio"] > 0 || counts["last_frame"] > 0 && (counts["first_frame"] == 0 || counts["reference_image"]+counts["reference_video"]+counts["reference_audio"] > 0) {
				return fmt.Errorf("Wan 3 frame media combination is invalid")
			}
		}
	}
	if raw := envelope["parameters"]; len(raw) > 0 {
		var params map[string]json.RawMessage
		if err := json.Unmarshal(raw, &params); err != nil || !gjson.ParseBytes(raw).IsObject() {
			return fmt.Errorf("metadata.parameters must be an object")
		}
		request.Parameters = map[string]any{}
		for key, value := range params {
			switch key {
			case "resolution", "ratio":
				var text string
				if json.Unmarshal(value, &text) != nil || len(text) > 24 {
					return fmt.Errorf("metadata.parameters.%s must be a short string", key)
				}
				request.Parameters[key] = text
			case "watermark", "audio":
				var flag bool
				if json.Unmarshal(value, &flag) != nil {
					return fmt.Errorf("metadata.parameters.%s must be boolean", key)
				}
				request.Parameters[key] = flag
			case "duration":
				var duration int
				if json.Unmarshal(value, &duration) != nil || duration != -1 && (duration < 2 || duration > 30) {
					return fmt.Errorf("invalid Wan 3 duration")
				}
				if request.Seconds != 0 && request.Seconds != duration {
					return fmt.Errorf("video duration fields do not match")
				}
				request.Seconds = duration
				request.Parameters[key] = duration
			default:
				return fmt.Errorf("metadata.parameters.%s is not supported", key)
			}
		}
	}
	return nil
}

func validateWan3MediaURL(value, kind string) error {
	if value == "" || len(value) > 32<<20 {
		return fmt.Errorf("Wan 3 media URL is missing or too large")
	}
	if strings.HasPrefix(value, "data:image/") {
		if kind != "reference_image" && kind != "first_frame" && kind != "last_frame" {
			return fmt.Errorf("data URLs are only allowed for Wan 3 images")
		}
		comma := strings.IndexByte(value, ',')
		if comma < 0 || !strings.HasSuffix(value[:comma], ";base64") {
			return fmt.Errorf("invalid Wan 3 image data URL")
		}
		switch strings.ToLower(strings.TrimSuffix(value[:comma], ";base64")) {
		case "data:image/jpeg", "data:image/jpg", "data:image/png", "data:image/bmp", "data:image/webp":
		default:
			return fmt.Errorf("unsupported Wan 3 image data URL format")
		}
		data, err := base64.StdEncoding.DecodeString(value[comma+1:])
		if err != nil || len(data) > 20<<20 {
			return fmt.Errorf("invalid or oversized Wan 3 image data URL")
		}
		return nil
	}
	parsed, err := url.Parse(value)
	if err != nil {
		return fmt.Errorf("invalid Wan 3 media URL")
	}
	scheme := strings.ToLower(parsed.Scheme)
	if parsed.User != nil || parsed.Fragment != "" || parsed.Host == "" || scheme != "http" && scheme != "https" && scheme != "oss" {
		return fmt.Errorf("Wan 3 media URL must use HTTP, HTTPS or OSS")
	}
	return nil
}

func (r *MediaVideoRequest) nativePayload(protocol, model string) ([]byte, error) {
	if r == nil {
		return nil, fmt.Errorf("video request is required")
	}
	if mediaType, params, _ := mime.ParseMediaType(r.ContentType); mediaType == "multipart/form-data" {
		reader := multipart.NewReader(bytes.NewReader(r.Body), params["boundary"])
		for {
			p, err := reader.NextPart()
			if err == io.EOF {
				break
			}
			if err != nil {
				return nil, err
			}
			name := p.FormName()
			_ = p.Close()
			switch name {
			case "model", "prompt", "seconds", "size", "input_reference":
			default:
				return nil, fmt.Errorf("field %s is not supported by the native video adapter", name)
			}
		}
	} else {
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(r.Body, &fields); err != nil {
			return nil, err
		}
		for name := range fields {
			switch name {
			case "model", "prompt", "seconds", "size", "input_reference":
			case "duration", "metadata":
				if !IsCanvasEmbedWan3VideoModel(r.Model) {
					return nil, fmt.Errorf("field %s is not supported by the native video adapter", name)
				}
			default:
				return nil, fmt.Errorf("field %s is not supported by the native video adapter", name)
			}
		}
		if ref := gjson.GetBytes(r.Body, "input_reference"); ref.IsObject() {
			var invalidField string
			ref.ForEach(func(key, _ gjson.Result) bool {
				if key.String() != "image_url" {
					invalidField = key.String()
					return false
				}
				return true
			})
			if invalidField != "" {
				return nil, fmt.Errorf("input_reference.%s is not supported by the native video adapter", invalidField)
			}
		}
	}
	resolution, ratio := "", ""
	if r.Size != "" {
		switch r.Size {
		case "1280x720":
			resolution, ratio = "720p", "16:9"
		case "720x1280":
			resolution, ratio = "720p", "9:16"
		default:
			return nil, fmt.Errorf("size %s has no verified native video equivalent", r.Size)
		}
	}
	var payload map[string]any
	switch protocol {
	case MediaProtocolDashScopeVideo:
		input := map[string]any{"prompt": r.Prompt}
		if len(r.Media) > 0 {
			input["media"] = r.Media
		}
		if r.Reference != "" {
			input["img_url"] = r.Reference
		}
		params := map[string]any{}
		if r.Seconds != 0 {
			params["duration"] = r.Seconds
		}
		if resolution != "" {
			params["resolution"] = strings.ToUpper(resolution)
			if r.Reference == "" {
				params["ratio"] = ratio
			}
		}
		for key, value := range r.Parameters {
			params[key] = value
		}
		payload = map[string]any{"model": model, "input": input, "parameters": params}
	case MediaProtocolSeedance:
		content := []any{map[string]any{"type": "text", "text": r.Prompt}}
		if r.Reference != "" {
			content = append(content, map[string]any{"type": "image_url", "image_url": map[string]string{"url": r.Reference}})
		}
		payload = map[string]any{"model": model, "content": content}
		if r.Seconds != 0 {
			payload["duration"] = r.Seconds
		}
		if resolution != "" {
			payload["resolution"], payload["ratio"] = resolution, ratio
		}
	default:
		return nil, fmt.Errorf("unsupported native video protocol")
	}
	return json.Marshal(payload)
}

type MediaVideoUpstreamResult struct {
	ID, Status, URL, Error string
	Duration, OutputTokens int
	Body                   []byte
	HTTPStatus             int
}

var (
	mediaVideoBearerSecret     = regexp.MustCompile("(?i)\\bBearer\\s+[A-Za-z0-9._~+/-]{8,}")
	mediaVideoCredentialSecret = regexp.MustCompile("(?i)\\b(?:api[_ -]?key|access[_ -]?token|refresh[_ -]?token|authorization|secret|credential)\\s*[:=]\\s*[^\\s,;]+")
	mediaVideoTokenSecret      = regexp.MustCompile("(?i)\\bsk-[A-Za-z0-9_-]{12,}")
	mediaVideoURLQuery         = regexp.MustCompile("(?i)(https?://[^\\s?]+)\\?[^\\s]+")
)

func mediaVideoUpstreamRejection(status int, body []byte) string {
	first := func(paths ...string) string {
		for _, path := range paths {
			if value := strings.TrimSpace(gjson.GetBytes(body, path).String()); value != "" {
				return value
			}
		}
		return ""
	}
	code := safeMediaVideoErrorField(first("error.code", "code", "Code", "error.type", "type"))
	message := safeMediaVideoErrorField(first("error.message", "message", "Message", "error.description", "detail"))
	summary := fmt.Sprintf("video upstream rejected the request (HTTP %d", status)
	if code != "" {
		summary += ", " + code
	}
	summary += ")"
	if message != "" {
		summary += ": " + message
	}
	return summary
}

func safeMediaVideoErrorField(value string) string {
	value = strings.Join(strings.Fields(value), " ")
	value = mediaVideoBearerSecret.ReplaceAllString(value, "Bearer [redacted]")
	value = mediaVideoCredentialSecret.ReplaceAllString(value, "credential=[redacted]")
	value = mediaVideoTokenSecret.ReplaceAllString(value, "[redacted]")
	value = mediaVideoURLQuery.ReplaceAllString(value, "$1?[redacted]")
	runes := []rune(value)
	if len(runes) > 240 {
		value = string(runes[:240])
	}
	return value
}

// CallMediaVideo performs one upstream request. It intentionally does not retry
// creates: a timeout can occur after a billable task was accepted.
func (s *OpenAIGatewayService) CallMediaVideo(ctx context.Context, account *Account, base, protocol, taskID string, request *MediaVideoRequest) (*MediaVideoUpstreamResult, error) {
	if account == nil || account.Type != AccountTypeAPIKey {
		return nil, fmt.Errorf("media video requires an API key account")
	}
	base, err := s.validateUpstreamBaseURL(base)
	if err != nil {
		return nil, err
	}
	path := openAIVideoPath
	switch protocol {
	case MediaProtocolDashScopeVideo:
		if taskID == "" {
			path = dashScopeVideoPath
		} else {
			path = dashScopeTaskPath
		}
	case MediaProtocolSeedance:
		path = seedanceVideoPath
	case MediaProtocolOpenAIVideos:
	default:
		return nil, fmt.Errorf("unsupported video protocol")
	}
	if taskID != "" {
		if err := validateUpstreamPathSegment("video task ID", taskID); err != nil {
			return nil, err
		}
		path += "/" + taskID
	}
	target, err := joinMediaUpstreamPath(base, path)
	if err != nil {
		return nil, err
	}
	method, contentType := http.MethodGet, ""
	var body []byte
	if request != nil {
		method = http.MethodPost
		model := account.GetMappedModel(request.EffectiveRoutingModel())
		if protocol == MediaProtocolOpenAIVideos {
			body, contentType, err = rewriteOpenAIImagesModel(request.Body, request.ContentType, model)
		} else {
			body, err = request.nativePayload(protocol, model)
			contentType = "application/json"
		}
		if err != nil {
			return nil, &GrokMediaInputValidationError{Reason: err.Error()}
		}
	}
	callCtx := ctx
	if request != nil {
		callCtx = context.WithoutCancel(ctx)
	}
	callCtx, cancel := context.WithTimeout(callCtx, 90*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(callCtx, method, target, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+account.GetCredential("api_key"))
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	if protocol == MediaProtocolDashScopeVideo && method == http.MethodPost {
		req.Header.Set("X-DashScope-Async", "enable")
		for _, media := range request.Media {
			if strings.HasPrefix(media.URL, "oss://") {
				req.Header.Set("X-DashScope-OssResourceResolve", "enable")
				break
			}
		}
		if strings.HasPrefix(request.Reference, "oss://") {
			req.Header.Set("X-DashScope-OssResourceResolve", "enable")
		}
	}
	account.ApplyHeaderOverrides(req.Context(), req.Header)
	resp, err := s.doOpenAIUpstream(req, accountProxyURL(account), account)
	if err != nil {
		return nil, fmt.Errorf("video upstream request failed: %w", err)
	}
	defer resp.Body.Close()
	body, err = io.ReadAll(io.LimitReader(resp.Body, 2<<20+1))
	if err != nil || len(body) > 2<<20 {
		return nil, fmt.Errorf("video upstream response too large or unreadable")
	}
	result := &MediaVideoUpstreamResult{Body: body, HTTPStatus: resp.StatusCode}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		result.Error = mediaVideoUpstreamRejection(resp.StatusCode, body)
		return result, nil
	}
	first := func(paths ...string) string {
		for _, p := range paths {
			if v := strings.TrimSpace(gjson.GetBytes(body, p).String()); v != "" {
				return v
			}
		}
		return ""
	}
	result.ID = first("id", "task_id", "output.task_id", "data.id", "data.task_id")
	result.Status = strings.ToLower(first("status", "output.task_status", "data.status"))
	result.URL = first("content.video_url", "output.video_url", "video.url", "video_url", "data.video_url", "data.content.video_url")
	result.Error = first("error.message", "output.message", "message")
	result.OutputTokens = int(gjson.GetBytes(body, "usage.completion_tokens").Int())
	if result.OutputTokens <= 0 {
		result.OutputTokens = int(gjson.GetBytes(body, "data.usage.completion_tokens").Int())
	}
	for _, p := range []string{"duration", "seconds", "output.duration", "video.duration", "usage.duration"} {
		if n := int(math.Ceil(gjson.GetBytes(body, p).Float())); n > 0 {
			result.Duration = n
			break
		}
	}
	return result, nil
}

func (r *MediaVideoRequest) EffectiveRoutingModel() string {
	if value := strings.TrimSpace(r.RoutingModel); value != "" {
		return value
	}
	return r.Model
}

type MediaVideoContentStatusError struct {
	StatusCode int
}

func (e *MediaVideoContentStatusError) Error() string {
	return fmt.Sprintf("upstream video content status %d", e.StatusCode)
}

func (s *OpenAIGatewayService) OpenMediaVideoContent(ctx context.Context, task *MediaVideoTask) (*http.Response, error) {
	if task == nil || task.Protocol != MediaProtocolOpenAIVideos {
		return nil, fmt.Errorf("unsupported content protocol")
	}
	account, err := s.accountRepo.GetByID(ctx, task.AccountID)
	if err != nil {
		return nil, err
	}
	return s.openMediaVideoContent(ctx, task, account)
}

func (s *OpenAIGatewayService) openMediaVideoContent(ctx context.Context, task *MediaVideoTask, account *Account) (*http.Response, error) {
	if account == nil {
		return nil, fmt.Errorf("video content account is unavailable")
	}
	if err := validateUpstreamPathSegment("video task ID", task.UpstreamID); err != nil {
		return nil, err
	}
	base, err := s.validateUpstreamBaseURL(task.BaseURL)
	if err != nil {
		return nil, err
	}
	target, err := joinMediaUpstreamPath(base, openAIVideoPath+"/"+task.UpstreamID+"/content")
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+account.GetCredential("api_key"))
	account.ApplyHeaderOverrides(req.Context(), req.Header)
	resp, err := s.doOpenAIUpstream(req, accountProxyURL(account), account)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		_ = resp.Body.Close()
		return nil, &MediaVideoContentStatusError{StatusCode: resp.StatusCode}
	}
	return resp, nil
}

// OpenUsageVideoContent serves completed videos through the authenticated usage preview.
func (s *OpenAIGatewayService) OpenUsageVideoContent(ctx context.Context, task *MediaVideoTask) (*http.Response, error) {
	if task == nil || task.Status != "completed" {
		return nil, fmt.Errorf("video content is unavailable")
	}
	ctx = WithHTTPUpstreamRedirectsDisabled(ctx)
	switch task.Protocol {
	case MediaProtocolOpenAIVideos:
		return s.OpenMediaVideoContent(ctx, task)
	case MediaProtocolDashScopeVideo:
		// Preserve the signed object path and query exactly. Never attach provider credentials.
		asset, err := url.Parse(task.OutputURL)
		if err != nil || asset.Scheme != "https" || asset.User != nil || asset.Fragment != "" || asset.EscapedPath() == "" || asset.EscapedPath() == "/" || !dashScopeUsageVideoHost.MatchString(strings.ToLower(asset.Host)) {
			return nil, fmt.Errorf("video asset URL is not allowed")
		}
		ctx = WithHTTPUpstreamPublicHostsOnly(ctx)
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, task.OutputURL, nil)
		if err != nil {
			return nil, fmt.Errorf("video asset URL is not allowed")
		}
		resp, err := s.httpUpstream.Do(req, "", task.AccountID, 0)
		if err != nil {
			return nil, fmt.Errorf("video asset is unavailable")
		}
		if resp.StatusCode != http.StatusOK {
			_ = resp.Body.Close()
			return nil, &MediaVideoContentStatusError{StatusCode: resp.StatusCode}
		}
		return resp, nil
	default:
		return nil, fmt.Errorf("unsupported content protocol")
	}
}

var dashScopeUsageVideoHost = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*\.oss-accelerate\.aliyuncs\.com$`)

const mediaVideoProbeLimit = 32 << 20

func (s *OpenAIGatewayService) probeMediaVideoDuration(ctx context.Context, task *MediaVideoTask, account *Account) (int, error) {
	ctx, cancel := context.WithTimeout(WithHTTPUpstreamRedirectsDisabled(ctx), 15*time.Second)
	defer cancel()
	resp, err := s.openMediaVideoContent(ctx, task, account)
	if err != nil {
		return 0, fmt.Errorf("could not retrieve upstream video for duration probe")
	}
	defer resp.Body.Close()
	contentType, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if resp.StatusCode != http.StatusOK || (contentType != "video/mp4" && contentType != "application/octet-stream") || resp.ContentLength > mediaVideoProbeLimit {
		return 0, fmt.Errorf("upstream video is not a bounded complete MP4")
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, mediaVideoProbeLimit+1))
	if err != nil || len(body) > mediaVideoProbeLimit || (resp.ContentLength > 0 && int64(len(body)) != resp.ContentLength) {
		return 0, fmt.Errorf("upstream video is too large or unreadable for duration probe")
	}
	return mediaVideoMP4Duration(body)
}

func mediaVideoMP4Duration(body []byte) (int, error) {
	invalid := fmt.Errorf("upstream MP4 has no verifiable video track duration")
	r := bytes.NewReader(body)
	var movie *mp4.BoxInfo
	var hasMedia bool
	for offset, count := uint64(0), 0; offset < uint64(len(body)); count++ {
		box, err := mp4.ReadBoxInfo(r)
		if err != nil || count >= 256 || box.Size > uint64(len(body))-offset || (count == 0 && box.Type != mp4.BoxTypeFtyp()) {
			return 0, invalid
		}
		switch box.Type {
		case mp4.BoxTypeMoov():
			if movie != nil || box.Size > 1<<20 {
				return 0, invalid
			}
			movie = box
		case mp4.BoxTypeMdat():
			hasMedia = hasMedia || box.Size > box.HeaderSize
		case mp4.BoxTypeMoof():
			return 0, invalid
		}
		offset += box.Size
		if _, err := r.Seek(int64(offset), io.SeekStart); err != nil {
			return 0, invalid
		}
	}
	if movie == nil || !hasMedia {
		return 0, invalid
	}
	headers, err := mp4.ExtractBoxWithPayload(r, movie, mp4.BoxPath{mp4.BoxTypeMvhd()})
	if err != nil || len(headers) != 1 {
		return 0, invalid
	}
	scale := uint64(headers[0].Payload.(*mp4.Mvhd).Timescale)
	tracks, err := mp4.ExtractBox(r, movie, mp4.BoxPath{mp4.BoxTypeTrak()})
	if err != nil || scale == 0 {
		return 0, invalid
	}
	var seconds int
	for _, track := range tracks {
		handlers, err := mp4.ExtractBoxWithPayload(r, track, mp4.BoxPath{mp4.BoxTypeMdia(), mp4.BoxTypeHdlr()})
		if err != nil || len(handlers) != 1 {
			return 0, invalid
		}
		if string(handlers[0].Payload.(*mp4.Hdlr).HandlerType[:]) != "vide" {
			continue
		}
		headers, err := mp4.ExtractBoxWithPayload(r, track, mp4.BoxPath{mp4.BoxTypeTkhd()})
		if err != nil || len(headers) != 1 || seconds != 0 {
			return 0, invalid
		}
		// Track presentation duration uses the movie timescale; audio can outlast the video.
		duration := headers[0].Payload.(*mp4.Tkhd).GetDuration()
		if duration == 0 || duration > 30*scale {
			return 0, invalid
		}
		seconds = int((duration + scale - 1) / scale)
	}
	if seconds == 0 {
		return 0, invalid
	}
	return seconds, nil
}
