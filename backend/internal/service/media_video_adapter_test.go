package service

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/abema/go-mp4"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

type mediaVideoHTTPStub struct {
	HTTPUpstream
	requests   []*http.Request
	bodies     []string
	response   string
	statusCode int
	content    *http.Response
}

func (s *mediaVideoHTTPStub) Do(req *http.Request, _ string, _ int64, _ int) (*http.Response, error) {
	s.requests = append(s.requests, req)
	if s.content != nil && strings.HasSuffix(req.URL.Path, "/content") {
		return s.content, nil
	}
	if req.Body != nil {
		b, _ := io.ReadAll(req.Body)
		s.bodies = append(s.bodies, string(b))
	}
	status := s.statusCode
	if status == 0 {
		status = http.StatusOK
	}
	return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(s.response))}, nil
}

func TestMediaVideoAdaptersPreserveModelDurationAndReference(t *testing.T) {
	for _, tc := range []struct{ protocol, path string }{
		{MediaProtocolOpenAIVideos, "/relay/v1/videos"},
		{MediaProtocolDashScopeVideo, "/relay/api/v1/services/aigc/video-generation/video-synthesis"},
		{MediaProtocolSeedance, "/relay/api/v3/contents/generations/tasks"},
	} {
		t.Run(tc.protocol, func(t *testing.T) {
			body := []byte(`{"model":"public","prompt":"waves","seconds":"4","size":"1280x720","input_reference":{"image_url":"https://example.com/frame.png"}}`)
			request, err := ParseMediaVideoRequest("application/json", body)
			require.NoError(t, err)
			account := &Account{ID: 1, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Credentials: map[string]any{"api_key": "secret", "model_mapping": map[string]any{"public": "upstream-model"}}}
			upstream := &mediaVideoHTTPStub{response: `{"id":"upstream-123","status":"queued"}`}
			svc := &OpenAIGatewayService{httpUpstream: upstream}
			result, err := svc.CallMediaVideo(context.Background(), account, "https://relay.example/relay", tc.protocol, "", request)
			require.NoError(t, err)
			require.Equal(t, "upstream-123", result.ID)
			require.Equal(t, tc.path, upstream.requests[0].URL.Path)
			require.Equal(t, "Bearer secret", upstream.requests[0].Header.Get("Authorization"))
			require.Equal(t, "upstream-model", gjson.Get(upstream.bodies[0], "model").String())
			switch tc.protocol {
			case MediaProtocolOpenAIVideos:
				require.Equal(t, "4", gjson.Get(upstream.bodies[0], "seconds").String())
				require.Equal(t, "https://example.com/frame.png", gjson.Get(upstream.bodies[0], "input_reference.image_url").String())
			case MediaProtocolDashScopeVideo:
				require.EqualValues(t, 4, gjson.Get(upstream.bodies[0], "parameters.duration").Int())
				require.Equal(t, "https://example.com/frame.png", gjson.Get(upstream.bodies[0], "input.img_url").String())
				require.Equal(t, "enable", upstream.requests[0].Header.Get("X-DashScope-Async"))
			case MediaProtocolSeedance:
				require.EqualValues(t, 4, gjson.Get(upstream.bodies[0], "duration").Int())
				require.Equal(t, "https://example.com/frame.png", gjson.Get(upstream.bodies[0], "content.1.image_url.url").String())
			}
		})
	}
}

func TestMediaVideoUpstreamRejectionReportsSanitizedDetails(t *testing.T) {
	account := &Account{
		ID: 8, Platform: PlatformOpenAI, Type: AccountTypeAPIKey,
		Credentials: map[string]any{"api_key": "test-key"},
	}
	requestBody := []byte("{\"model\":\"wan3.0-video\",\"prompt\":\"cat\",\"duration\":4}")
	request, err := ParseMediaVideoRequest("application/json", requestBody)
	require.NoError(t, err)
	upstream := &mediaVideoHTTPStub{
		statusCode: http.StatusNotFound,
		response:   "{\"Code\":\"InvalidModel\",\"Message\":\"video route was not found; Authorization: Bearer sensitive-token-value sk-0123456789abcdef; https://relay.example/task?token=private-query\"}",
	}
	svc := &OpenAIGatewayService{httpUpstream: upstream}
	result, err := svc.CallMediaVideo(context.Background(), account, "https://relay.example", MediaProtocolDashScopeVideo, "", request)
	require.NoError(t, err)
	require.Equal(t, http.StatusNotFound, result.HTTPStatus)
	require.Contains(t, result.Error, "HTTP 404")
	require.Contains(t, result.Error, "InvalidModel")
	require.Contains(t, result.Error, "video route was not found")
	require.NotContains(t, result.Error, "sensitive-token-value")
	require.NotContains(t, result.Error, "sk-0123456789abcdef")
	require.NotContains(t, result.Error, "private-query")
}

func TestMediaVideoRejectsUnsupportedInputs(t *testing.T) {
	for _, body := range []string{
		`{"model":"wan","prompt":"waves","seconds":"4","size":"1280x720","input_reference":{}}`,
		`{"model":"wan","prompt":"waves","seconds":"4","size":"1280x720","input_reference":{"file_id":"file-1"}}`,
	} {
		_, err := ParseMediaVideoRequest("application/json", []byte(body))
		require.Error(t, err, body)
	}
	request, err := ParseMediaVideoRequest("application/json", []byte(`{"model":"wan","prompt":"waves","seconds":"4","size":"1280x720","seed":42}`))
	require.NoError(t, err)
	_, err = request.nativePayload(MediaProtocolDashScopeVideo, "wan")
	require.ErrorContains(t, err, "seed")
	request.Size = "1024x1792"
	_, err = request.nativePayload(MediaProtocolSeedance, "wan")
	require.Error(t, err)
}

func TestMediaUpstreamURLKeepsProxyPrefix(t *testing.T) {
	for _, tc := range []struct{ base, path, want string }{
		{"https://example.com/relay", "/v1/videos", "https://example.com/relay/v1/videos"},
		{"https://example.com/relay/v1", "/v1/videos", "https://example.com/relay/v1/videos"},
		{"https://example.com/relay/api/v3", "/api/v3/contents/generations/tasks", "https://example.com/relay/api/v3/contents/generations/tasks"},
	} {
		got, err := joinMediaUpstreamPath(tc.base, tc.path)
		require.NoError(t, err)
		require.Equal(t, tc.want, got)
	}
}

type mediaVideoTaskStoreStub struct {
	MediaVideoTaskRepository
	saved []*MediaVideoTask
}

func (r *mediaVideoTaskStoreStub) UpdateMediaVideoTask(_ context.Context, task *MediaVideoTask, _ time.Duration) error {
	copy := *task
	r.saved = append(r.saved, &copy)
	return nil
}

type mediaVideoAccountRepoStub struct {
	AccountRepository
	account *Account
}

func (r *mediaVideoAccountRepoStub) GetByID(context.Context, int64) (*Account, error) {
	return r.account, nil
}

type mediaVideoBillingStub struct {
	UsageBillingRepository
	captures, releases int
}

func (r *mediaVideoBillingStub) CaptureBatchImageBalance(context.Context, *BatchImageBalanceHoldCommand) (*BatchImageBalanceHoldResult, error) {
	r.captures++
	return &BatchImageBalanceHoldResult{}, nil
}
func (r *mediaVideoBillingStub) ReleaseBatchImageBalance(context.Context, *BatchImageBalanceHoldCommand) (*BatchImageBalanceHoldResult, error) {
	r.releases++
	return &BatchImageBalanceHoldResult{}, nil
}

func TestMediaVideoSettlementRejectsMissingKeyBeforeCapture(t *testing.T) {
	billing := &mediaVideoBillingStub{}
	svc := &OpenAIGatewayService{accountRepo: &mediaVideoAccountRepoStub{account: &Account{ID: 3}}, usageBillingRepo: billing}
	task := &MediaVideoTask{ID: "vid_sub2_123", AccountID: 3, Status: "settling", FinalStatus: "completed", BillingUnits: "seconds", Duration: 4, HoldAmount: 10, UnitCost: CostBreakdown{ActualCost: 1}}
	var err error
	require.NotPanics(t, func() { err = svc.processMediaVideoTask(context.Background(), nil, task) })
	require.Error(t, err)
	require.Zero(t, billing.captures)
}

func TestMediaVideoPendingUsageMustBeRepolled(t *testing.T) {
	account := &Account{ID: 3, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Credentials: map[string]any{"api_key": "secret"}}
	upstream := &mediaVideoHTTPStub{response: `{"id":"remote","status":"completed"}`}
	store := &mediaVideoTaskStoreStub{}
	svc := &OpenAIGatewayService{accountRepo: &mediaVideoAccountRepoStub{account: account}, mediaVideoRepository: store, httpUpstream: upstream}
	task := &MediaVideoTask{ID: "vid_sub2_123", AccountID: 3, Status: "queued", Protocol: MediaProtocolOpenAIVideos, BaseURL: "https://relay.example", UpstreamID: "remote", BillingUnits: "seconds"}
	err := svc.processMediaVideoTask(context.Background(), nil, task)
	require.Error(t, err)
	require.NotEqual(t, "settling", task.Status, "missing usage must remain pollable")
	require.False(t, errors.Is(err, context.Canceled))
}

type mediaVideoQuotaStub struct{}

func (mediaVideoQuotaStub) UpdateQuotaUsed(context.Context, int64, float64) error      { return nil }
func (mediaVideoQuotaStub) UpdateRateLimitUsage(context.Context, int64, float64) error { return nil }

func TestMediaVideoPrepaidSettlementStillUpdatesKeyQuota(t *testing.T) {
	params := &postUsageBillingParams{
		BalancePrepaid: true,
		Cost:           &CostBreakdown{ActualCost: 1.5, TotalCost: 2},
		User:           &User{ID: 1},
		APIKey:         &APIKey{ID: 2, Quota: 10, RateLimit5h: 10},
		Account:        &Account{ID: 3},
		APIKeyService:  mediaVideoQuotaStub{},
	}
	cmd := buildUsageBillingCommand("vid_sub2_123", &UsageLog{Model: "wan-video"}, params)
	require.NotNil(t, cmd)
	require.Zero(t, cmd.BalanceCost, "captured balance must not be charged twice")
	require.Equal(t, 1.5, cmd.APIKeyQuotaCost)
	require.Equal(t, 1.5, cmd.APIKeyRateLimitCost)
}

type mediaVideoIdempotencyStoreStub struct {
	MediaVideoTaskRepository
	task *MediaVideoTask
}

func (r *mediaVideoIdempotencyStoreStub) GetMediaVideoTaskByKey(context.Context, string, int64, int64) (*MediaVideoTask, error) {
	return r.task, nil
}

func TestMediaVideoIdempotentReplayNeverResubmits(t *testing.T) {
	body := []byte(`{"model":"wan","prompt":"waves"}`)
	request := &MediaVideoRequest{Body: body, Model: "wan"}
	existing := &MediaVideoTask{ID: "vid_sub2_existing", Status: "submitting", PayloadHash: HashMediaVideoRequest(body)}
	store := &mediaVideoIdempotencyStoreStub{task: existing}
	billing := &mediaVideoBillingStub{}
	svc := &OpenAIGatewayService{mediaVideoRepository: store, usageBillingRepo: billing}
	key := &APIKey{ID: 2, User: &User{ID: 1}, Group: &Group{ID: 3}}
	task, created, err := svc.NewMediaVideoTask(context.Background(), request, &Account{}, key, nil, "same-key")
	require.NoError(t, err)
	require.False(t, created)
	require.Equal(t, existing.ID, task.ID)
	require.Zero(t, billing.captures)
	request.Body = []byte(`{"model":"wan","prompt":"different"}`)
	_, _, err = svc.NewMediaVideoTask(context.Background(), request, &Account{}, key, nil, "same-key")
	require.ErrorContains(t, err, "different request")
}

func TestWan3MediaVideoMetadataPassesThroughDashScopeAdapter(t *testing.T) {
	body := []byte(`{"model":"provider::wan3.0-video-prime","prompt":"让画面动起来","duration":9,"metadata":{"input":{"media":[{"type":"reference_image","url":"data:image/png;base64,aGVsbG8="},{"type":"reference_video","url":"oss://bucket/ref.mp4"},{"type":"reference_audio","url":"https://media.example/music.wav"}]},"parameters":{"resolution":"720p","ratio":"16:9","duration":9,"audio":true,"watermark":false}}}`)
	request, err := ParseMediaVideoRequest("application/json", body)
	require.NoError(t, err)
	payload, err := request.nativePayload(MediaProtocolDashScopeVideo, "wan3.0-video-prime")
	require.NoError(t, err)
	require.Equal(t, "reference_image", gjson.GetBytes(payload, "input.media.0.type").String())
	require.Equal(t, "reference_video", gjson.GetBytes(payload, "input.media.1.type").String())
	require.Equal(t, "reference_audio", gjson.GetBytes(payload, "input.media.2.type").String())
	require.Equal(t, "720p", gjson.GetBytes(payload, "parameters.resolution").String())
	require.Equal(t, "16:9", gjson.GetBytes(payload, "parameters.ratio").String())
	require.EqualValues(t, 9, gjson.GetBytes(payload, "parameters.duration").Int())
	require.True(t, gjson.GetBytes(payload, "parameters.audio").Bool())
	require.False(t, gjson.GetBytes(payload, "parameters.watermark").Bool())
	account := &Account{ID: 2, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Credentials: map[string]any{"api_key": "secret"}}
	upstream := &mediaVideoHTTPStub{response: `{"id":"upstream-wan","status":"queued"}`}
	svc := &OpenAIGatewayService{httpUpstream: upstream}
	_, err = svc.CallMediaVideo(context.Background(), account, "https://relay.example", MediaProtocolDashScopeVideo, "", request)
	require.NoError(t, err)
	require.Equal(t, "enable", upstream.requests[0].Header.Get("X-DashScope-OssResourceResolve"))
	require.Equal(t, "reference_video", gjson.Get(upstream.bodies[0], "input.media.1.type").String())
}

func TestWan3MediaVideoMetadataRejectsUnsupportedShapes(t *testing.T) {
	for _, body := range []string{
		`{"model":"wan3.0-video","prompt":"x","duration":6,"metadata":{"input":{"media":[{"type":"reference_image","url":"https://media.example/a.png","role":"system"}]}}}`,
		`{"model":"wan3.0-video","prompt":"x","duration":6,"metadata":{"input":{"media":[{"type":"reference_audio","url":"data:image/png;base64,aGVsbG8="}]}}}`,
		`{"model":"wan3.0-video","prompt":"x","duration":6,"metadata":{"parameters":{"audio":"true"}}}`,
		`{"model":"wan3.0-video","prompt":"x","duration":6,"metadata":{"parameters":{"duration":31}}}`,
		`{"model":"wan3.0-video","prompt":"x","duration":6,"metadata":{"unknown":true}}`,
	} {
		_, err := ParseMediaVideoRequest("application/json", []byte(body))
		require.Error(t, err, body)
	}
	_, err := ParseMediaVideoRequest("application/json", []byte(`{"model":"wan3.0-video","prompt":"x","duration":-1}`))
	require.NoError(t, err, "Wan 3 intelligent duration remains valid")
	_, err = ParseMediaVideoRequest("application/json", []byte(`{"model":"wanx-v1","prompt":"x","duration":-1}`))
	require.Error(t, err, "non-Wan models must keep the existing duration bounds")
	framePair, err := ParseMediaVideoRequest("application/json", []byte(`{"model":"wan3.0-video","prompt":"x","duration":6,"metadata":{"input":{"media":[{"type":"first_frame","url":"https://media.example/start.png"},{"type":"last_frame","url":"https://media.example/end.png"}]}}}`))
	require.NoError(t, err, "Wan 3 first+last frame pair remains valid")
	require.Len(t, framePair.Media, 2)
}

func TestWan3VideoPricingUsesResolutionAndConservativeDuration(t *testing.T) {
	for _, resolution := range []string{"480p", "720p", "1080p"} {
		for _, tc := range []struct {
			model, protocol   string
			duration, reserve int
		}{
			{"wan3.0-video", MediaProtocolOpenAIVideos, 2, 5},
			{"wan3.0-video", MediaProtocolOpenAIVideos, 4, 5},
			{"wan3.0-video", MediaProtocolOpenAIVideos, 5, 5},
			{"wan3.0-video", MediaProtocolOpenAIVideos, 6, 6},
			{"wan3.0-video", MediaProtocolOpenAIVideos, -1, 30},
			{"wan3.0-video", MediaProtocolDashScopeVideo, 4, 4},
			{"wan3.0-video-prime", MediaProtocolOpenAIVideos, 4, 4},
		} {
			req := &MediaVideoRequest{Model: tc.model, Seconds: tc.duration, Parameters: map[string]any{"resolution": resolution}}
			seconds, tier, err := mediaVideoPricingDimensions(req, tc.protocol)
			require.NoError(t, err)
			require.Equal(t, tc.reserve, seconds)
			require.Equal(t, resolution, tier)
			require.Equal(t, tc.duration, req.Seconds, "reservation must not alter the upstream duration")
		}
	}
	for _, req := range []*MediaVideoRequest{
		{Model: "wan3.0-video", Seconds: 6},
		{Model: "wan3.0-video", Seconds: 6, Size: "1280x720", Parameters: map[string]any{"resolution": "1080p"}},
		{Model: "wan3.0-video", Seconds: 31, Parameters: map[string]any{"resolution": "720p"}},
		{Model: "wan3.0-video", Seconds: 6, Parameters: map[string]any{"resolution": "4k"}},
	} {
		_, _, err := mediaVideoPricingDimensions(req, MediaProtocolOpenAIVideos)
		require.Error(t, err)
	}
	seconds, tier, err := mediaVideoPricingDimensions(&MediaVideoRequest{Model: "other", Seconds: 4, Size: "1280x720"}, MediaProtocolOpenAIVideos)
	require.NoError(t, err)
	require.Equal(t, 4, seconds)
	require.Equal(t, "720p", tier)
}

func TestOpenMediaVideoContentReportsOnlyUpstreamStatus(t *testing.T) {
	account := &Account{ID: 3, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Credentials: map[string]any{"api_key": "test-key"}}
	upstream := &mediaVideoHTTPStub{statusCode: http.StatusUnauthorized, response: `{"message":"secret response body"}`}
	svc := &OpenAIGatewayService{accountRepo: &mediaVideoAccountRepoStub{account: account}, httpUpstream: upstream}
	task := &MediaVideoTask{ID: "vid_sub2_123", AccountID: 3, Protocol: MediaProtocolOpenAIVideos, BaseURL: "https://relay.example", UpstreamID: "remote-123"}

	_, err := svc.OpenMediaVideoContent(context.Background(), task)
	var statusErr *MediaVideoContentStatusError
	require.ErrorAs(t, err, &statusErr)
	require.Equal(t, http.StatusUnauthorized, statusErr.StatusCode)
	require.EqualError(t, err, "upstream video content status 401")
	require.NotContains(t, err.Error(), "secret response body")
}

func TestMediaVideoCompletedMP4DurationFallback(t *testing.T) {
	box := func(kind string, parts ...[]byte) []byte {
		payload := bytes.Join(parts, nil)
		header := binary.BigEndian.AppendUint32(nil, uint32(8+len(payload)))
		return append(append(header, kind...), payload...)
	}
	marshal := func(v mp4.IImmutableBox) []byte {
		var b bytes.Buffer
		_, err := mp4.Marshal(&b, v, mp4.Context{})
		require.NoError(t, err)
		return b.Bytes()
	}
	track := func(kind string, duration uint32) []byte {
		handler := &mp4.Hdlr{}
		copy(handler.HandlerType[:], kind)
		return box("trak", box("tkhd", marshal(&mp4.Tkhd{DurationV0: duration})), box("mdia", box("hdlr", marshal(handler))))
	}
	fixture := func(duration uint32, withVideo bool) []byte {
		parts := [][]byte{box("mvhd", marshal(&mp4.Mvhd{Timescale: 1000, DurationV0: 5020})), track("soun", 5020)}
		if withVideo {
			parts = append(parts, track("vide", duration))
		}
		return bytes.Join([][]byte{box("ftyp", []byte("isom\x00\x00\x02\x00isom")), box("mdat", []byte{1}), box("moov", parts...)}, nil)
	}
	good := fixture(4000, true)
	for _, tc := range []struct {
		name, state, usage, model, units, contentType string
		body                                         []byte
		status                                       int
		length                                       int64
		wantSeconds                                  int
		wantProbe                                    bool
	}{
		{name: "reported seconds take priority", state: "completed", usage: `,"seconds":"5"`, wantSeconds: 5},
		{name: "video track not longer audio or requested duration", state: "completed", body: good, wantSeconds: 4, wantProbe: true},
		{name: "fraction rounds up", model: "wan3.0-video-prime", state: "completed", body: fixture(4001, true), wantSeconds: 5, wantProbe: true},
		{name: "pending skips content", state: "in_progress"},
		{name: "other model skips content", state: "completed", model: "other-video"},
		{name: "token billing skips content", state: "completed", units: "tokens"},
		{name: "content unavailable", state: "completed", status: 404, wantProbe: true},
		{name: "partial body", state: "completed", status: 206, body: good, wantProbe: true},
		{name: "wrong content type", state: "completed", contentType: "text/html", body: good, wantProbe: true},
		{name: "body exceeds size cap", state: "completed", length: mediaVideoProbeLimit + 1, body: good, wantProbe: true},
		{name: "short read", state: "completed", length: int64(len(good) + 1), body: good, wantProbe: true},
		{name: "truncated MP4", state: "completed", body: good[:len(good)-1], wantProbe: true},
		{name: "audio only", state: "completed", body: fixture(0, false), wantProbe: true},
		{name: "missing duration", state: "completed", body: fixture(0, true), wantProbe: true},
		{name: "duration out of range", state: "completed", body: fixture(30001, true), wantProbe: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.status == 0 {
				tc.status = http.StatusOK
			}
			if tc.contentType == "" {
				tc.contentType = "video/mp4"
			}
			if tc.model == "" {
				tc.model = "wan3.0-video"
			}
			if tc.units == "" {
				tc.units = "seconds"
			}
			account := &Account{ID: 3, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Credentials: map[string]any{"api_key": "test-key"}}
			upstream := &mediaVideoHTTPStub{
				response: `{"id":"remote","status":"` + tc.state + `"` + tc.usage + `}`,
				content: &http.Response{StatusCode: tc.status, Header: http.Header{"Content-Type": {tc.contentType}}, ContentLength: tc.length, Body: io.NopCloser(bytes.NewReader(tc.body))},
			}
			store, billing := &mediaVideoTaskStoreStub{}, &mediaVideoBillingStub{}
			svc := &OpenAIGatewayService{accountRepo: &mediaVideoAccountRepoStub{account: account}, mediaVideoRepository: store, usageBillingRepo: billing, httpUpstream: upstream}
			task := &MediaVideoTask{ID: "vid_sub2_123", AccountID: 3, Status: "queued", Model: tc.model, Protocol: MediaProtocolOpenAIVideos, BaseURL: "https://relay.example", UpstreamID: "remote", Seconds: 2, BillingUnits: tc.units, HoldAmount: 10, UnitCost: CostBreakdown{ActualCost: 1}}
			err := svc.processMediaVideoTask(context.Background(), nil, task)
			require.Equal(t, tc.wantSeconds, task.Duration)
			require.False(t, task.Billed)
			require.Zero(t, billing.captures)
			require.Zero(t, billing.releases)
			if tc.wantSeconds > 0 {
				// Stop just before billing, since this test intentionally supplies no key service.
				require.ErrorContains(t, err, "API key service is unavailable")
				require.Len(t, store.saved, 1)
				require.Equal(t, "settling", store.saved[0].Status)
				cost, err := mediaVideoSettlementCost(store.saved[0])
				require.NoError(t, err)
				require.Equal(t, tc.wantSeconds, cost.VideoBilledSeconds)
			} else {
				require.Equal(t, "in_progress", task.Status)
				if tc.state == "completed" {
					require.Error(t, err)
					require.Empty(t, store.saved)
				}
			}
			if tc.wantProbe {
				require.Len(t, upstream.requests, 2)
				request := upstream.requests[1]
				require.Equal(t, http.MethodGet, request.Method)
				require.Equal(t, "/v1/videos/remote/content", request.URL.Path)
				require.True(t, HTTPUpstreamRedirectsDisabled(request.Context()))
				_, timed := request.Context().Deadline()
				require.True(t, timed)
			} else {
				require.Len(t, upstream.requests, 1)
			}
		})
	}
}

func TestOpenUsageVideoContentProtocols(t *testing.T) {
	const signed = "https://dashscope-a717.oss-accelerate.aliyuncs.com/path%2Fvideo.mp4?Signature=test%2Fsignature"
	for _, tc := range []struct {
		name, protocol, state, asset string
		status, calls                int
		ok                           bool
	}{
		{"DashScope signed OSS", MediaProtocolDashScopeVideo, "completed", signed, 200, 1, true},
		{"OpenAI fixed content", MediaProtocolOpenAIVideos, "completed", signed, 200, 1, true},
		{"not completed", MediaProtocolDashScopeVideo, "in_progress", signed, 200, 0, false},
		{"unrelated protocol", MediaProtocolSeedance, "completed", signed, 200, 0, false},
		{"unrelated host", MediaProtocolDashScopeVideo, "completed", "https://example.com/video.mp4", 200, 0, false},
		{"lookalike suffix", MediaProtocolDashScopeVideo, "completed", "https://dashscope-a717.oss-accelerate.aliyuncs.com.example.com/video.mp4", 200, 0, false},
		{"private IP", MediaProtocolDashScopeVideo, "completed", "https://127.0.0.1/video.mp4", 200, 0, false},
		{"userinfo", MediaProtocolDashScopeVideo, "completed", "https://user@dashscope-a717.oss-accelerate.aliyuncs.com/video.mp4", 200, 0, false},
		{"nonstandard port", MediaProtocolDashScopeVideo, "completed", "https://dashscope-a717.oss-accelerate.aliyuncs.com:8080/video.mp4", 200, 0, false},
		{"insecure scheme", MediaProtocolDashScopeVideo, "completed", "http://dashscope-a717.oss-accelerate.aliyuncs.com/video.mp4", 200, 0, false},
		{"redirect rejected", MediaProtocolDashScopeVideo, "completed", signed, 302, 1, false},
		{"expired signed URL", MediaProtocolDashScopeVideo, "completed", signed, 403, 1, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			account := &Account{ID: 3, Type: AccountTypeAPIKey, Platform: PlatformOpenAI, Credentials: map[string]any{"api_key": "test-key"}}
			upstream := &mediaVideoHTTPStub{statusCode: tc.status, response: "test response"}
			svc := &OpenAIGatewayService{accountRepo: &mediaVideoAccountRepoStub{account: account}, httpUpstream: upstream}
			task := &MediaVideoTask{Status: tc.state, Protocol: tc.protocol, AccountID: 3, BaseURL: "https://relay.example", UpstreamID: "remote-123", OutputURL: tc.asset}
			resp, err := svc.OpenUsageVideoContent(context.Background(), task)
			if tc.ok {
				require.NoError(t, err)
				require.Equal(t, http.StatusOK, resp.StatusCode)
				require.NoError(t, resp.Body.Close())
			} else {
				require.Error(t, err)
				require.NotContains(t, err.Error(), "Signature")
			}
			require.Len(t, upstream.requests, tc.calls)
			if tc.calls == 0 {
				return
			}
			req := upstream.requests[0]
			require.Equal(t, http.MethodGet, req.Method)
			require.True(t, HTTPUpstreamRedirectsDisabled(req.Context()))
			if tc.protocol == MediaProtocolDashScopeVideo {
				require.True(t, HTTPUpstreamPublicHostsOnly(req.Context()))
				require.Equal(t, signed, req.URL.String())
				require.Empty(t, req.Header.Get("Authorization"))
			} else {
				require.Equal(t, "https://relay.example/v1/videos/remote-123/content", req.URL.String())
				require.Equal(t, "Bearer test-key", req.Header.Get("Authorization"))
			}
		})
	}
}
