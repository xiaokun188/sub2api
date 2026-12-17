package service

import (
	"encoding/base64"
	"encoding/json"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
)

func newCanvasEmbedTokenTestService() *APIKeyService {
	return &APIKeyService{cfg: &config.Config{
		JWT:  config.JWTConfig{Secret: "test-secret-that-is-not-production"},
		CORS: config.CORSConfig{AllowedOrigins: []string{"https://canvas.example"}},
	}}
}

func signCanvasEmbedClaimsForTest(t *testing.T, svc *APIKeyService, claims canvasEmbedTokenClaims) string {
	t.Helper()
	payload, err := json.Marshal(claims)
	if err != nil {
		t.Fatal(err)
	}
	encoded := base64.RawURLEncoding.EncodeToString(payload)
	signed := CanvasEmbedTokenPrefix + encoded
	signature := base64.RawURLEncoding.EncodeToString(svc.signCanvasEmbedToken([]byte(signed)))
	return signed + "." + signature
}

func TestCanvasEmbedTokenVerification(t *testing.T) {
	svc := newCanvasEmbedTokenTestService()
	claims := canvasEmbedTokenClaims{
		Version:      1,
		UserID:       7,
		APIKeyID:     42,
		ParentOrigin: "https://sub2api.example",
		CanvasOrigin: "https://canvas.example",
		ExpiresAt:    time.Now().Add(time.Minute).Unix(),
	}
	token := signCanvasEmbedClaimsForTest(t, svc, claims)
	got, err := svc.verifyCanvasEmbedToken(token)
	if err != nil || got.APIKeyID != 42 || got.UserID != 7 {
		t.Fatalf("verify token = %#v, %v", got, err)
	}

	tampered := token[:len(token)-1] + "A"
	if _, err := svc.verifyCanvasEmbedToken(tampered); err == nil {
		t.Fatal("tampered token was accepted")
	}

	claims.ExpiresAt = time.Now().Add(-time.Minute).Unix()
	expired := signCanvasEmbedClaimsForTest(t, svc, claims)
	if _, err := svc.verifyCanvasEmbedToken(expired); err == nil {
		t.Fatal("expired token was accepted")
	}
}

func TestCanvasEmbedWan3VideoModel(t *testing.T) {
	cases := map[string]bool{
		"wan3.0-video":           true,
		"wan3.0-video-prime":     true,
		"provider::wan3.0-video": true,
		"WAN3.0-VIDEO":           true,
		"wan2.7-i2v":             false,
		"wan3.0-video-extra":     false,
		"":                       false,
	}
	for model, want := range cases {
		if got := IsCanvasEmbedWan3VideoModel(model); got != want {
			t.Fatalf("IsCanvasEmbedWan3VideoModel(%q) = %v, want %v", model, got, want)
		}
	}
}

func TestCanvasEmbedTokenRequiresExactConfiguredCanvasOrigin(t *testing.T) {
	svc := newCanvasEmbedTokenTestService()
	for _, origin := range []string{"https://other.example", "https://canvas.example/path", "https://user:pass@canvas.example", "http://canvas.example"} {
		if svc.isConfiguredCanvasOrigin(origin) {
			t.Fatalf("unconfigured canvas origin accepted: %s", origin)
		}
	}
	svc.cfg.CORS.AllowedOrigins = []string{"*"}
	if svc.isConfiguredCanvasOrigin("https://canvas.example") {
		t.Fatal("wildcard CORS must not authorize Canvas grants")
	}
}

func TestCanvasEmbedGrantModeAndPollOnlyExpiry(t *testing.T) {
	key := &APIKey{UserID: 7, Status: StatusAPIKeyActive}
	if allowed, pollOnly := canvasEmbedAPIKeyGrantMode(key, 7); !allowed || pollOnly {
		t.Fatal("active unexpired key did not receive a full grant")
	}
	if allowed, _ := canvasEmbedAPIKeyGrantMode(key, 8); allowed {
		t.Fatal("key was accepted for another user")
	}
	if canvasEmbedAPIKeyUsableForRequest(key, 7, "POST", "/v1/images/generations") != true {
		t.Fatal("active key could not submit an image request")
	}
	key.Status = StatusAPIKeyQuotaExhausted
	if allowed, pollOnly := canvasEmbedAPIKeyGrantMode(key, 7); !allowed || !pollOnly {
		t.Fatal("quota-exhausted key did not receive a poll-only grant")
	}
	if !canvasEmbedAPIKeyUsableForRequest(key, 7, "GET", "/v1/images/tasks/task-1") || !canvasEmbedAPIKeyUsableForRequest(key, 7, "GET", "/v1/videos/vid_sub2_123") || !canvasEmbedAPIKeyUsableForRequest(key, 7, "GET", "/v1/videos/vid_sub2_123/content") || canvasEmbedAPIKeyUsableForRequest(key, 7, "POST", "/v1/images/generations") || canvasEmbedAPIKeyUsableForRequest(key, 7, "POST", "/v1/videos") {
		t.Fatal("quota-exhausted key must only poll existing image/video tasks")
	}
	key.Status = StatusAPIKeyExpired
	if !canvasEmbedAPIKeyUsableForRequest(key, 7, "GET", "/v1/images/tasks/task-1") {
		t.Fatal("expired key could not poll an existing image task")
	}
	key.Status = StatusAPIKeyDisabled
	if allowed, _ := canvasEmbedAPIKeyGrantMode(key, 7); allowed || canvasEmbedAPIKeyUsableForRequest(key, 7, "GET", "/v1/images/tasks/task-1") {
		t.Fatal("disabled key was accepted")
	}
}

func TestCanvasEmbedRouteAllowlist(t *testing.T) {
	claims := canvasEmbedTokenClaims{ParentOrigin: "https://sub2api.example", CanvasOrigin: "https://canvas.example"}
	cases := []struct {
		name, method, path, query, origin string
		want                              bool
	}{
		{"same-origin models request without Origin", "GET", "/v1/models", "", "", true},
		{"image generation without Origin denied", "POST", "/v1/images/generations", "", "", false},
		{"parent lists models", "GET", "/v1/models", "", "https://sub2api.example", true},

		{"canvas lists models", "GET", "/v1/models", "", "https://canvas.example", true},
		{"models manifest query denied", "GET", "/v1/models", "client_version=1", "", false},
		{"image generate", "POST", "/v1/images/generations", "", "https://canvas.example", true},
		{"image edit", "POST", "/v1/images/edits", "", "https://canvas.example", true},
		{"async image poll", "GET", "/v1/images/tasks/task-1", "", "https://canvas.example", true},
		{"image from parent denied", "POST", "/v1/images/generations", "", "https://sub2api.example", false},
		{"chat denied", "POST", "/v1/chat/completions", "", "https://canvas.example", false},
		{"Wan 3 video route (model checked by handler)", "POST", "/v1/videos", "", "https://canvas.example", true},
		{"video create query denied", "POST", "/v1/videos", "model=other", "https://canvas.example", false},
		{"video create parent origin denied", "POST", "/v1/videos", "", "https://sub2api.example", false},
		{"video edit denied", "POST", "/v1/videos/edits", "", "https://canvas.example", false},
		{"unscoped video alias denied", "POST", "/v1/videos/generations", "", "https://canvas.example", false},
		{"video task status", "GET", "/v1/videos/vid_sub2_123", "", "https://canvas.example", true},
		{"video content", "GET", "/v1/videos/vid_sub2_123/content", "", "https://canvas.example", true},
		{"video status query denied", "GET", "/v1/videos/vid_sub2_123", "include=all", "https://canvas.example", false},
		{"foreign video task ID denied", "GET", "/v1/videos/other", "", "https://canvas.example", false},
		{"nested video path denied", "GET", "/v1/videos/vid_sub2_123/content/other", "", "https://canvas.example", false},
		{"encoded video separator denied", "GET", "/v1/videos/vid_sub2_123%2Fcontent", "", "https://canvas.example", false},
		{"batch denied", "POST", "/v1/images/batches", "", "https://canvas.example", false},
		{"untrusted origin denied", "POST", "/v1/images/generations", "", "https://evil.example", false},
	}
	pollOnlyClaims := claims
	pollOnlyClaims.PollOnly = true
	if !canvasEmbedRouteAllowed(pollOnlyClaims, "GET", "/v1/images/tasks/task-1", "", "https://canvas.example") || !canvasEmbedRouteAllowed(pollOnlyClaims, "GET", "/v1/videos/vid_sub2_123", "", "https://canvas.example") || !canvasEmbedRouteAllowed(pollOnlyClaims, "GET", "/v1/videos/vid_sub2_123/content", "", "https://canvas.example") || canvasEmbedRouteAllowed(pollOnlyClaims, "GET", "/v1/videos/other", "", "https://canvas.example") || canvasEmbedRouteAllowed(pollOnlyClaims, "GET", "/v1/models", "", "https://canvas.example") || canvasEmbedRouteAllowed(pollOnlyClaims, "POST", "/v1/images/generations", "", "https://canvas.example") || canvasEmbedRouteAllowed(pollOnlyClaims, "POST", "/v1/videos", "", "https://canvas.example") {
		t.Fatal("poll-only grants must allow only existing image/video task reads")
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := canvasEmbedRouteAllowed(claims, tc.method, tc.path, tc.query, tc.origin); got != tc.want {
				t.Fatalf("canvasEmbedRouteAllowed() = %v, want %v", got, tc.want)
			}
		})
	}
}
