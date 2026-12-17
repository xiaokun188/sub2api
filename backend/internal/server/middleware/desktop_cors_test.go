package middleware

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/gin-gonic/gin"
)

func TestCORSElectronOriginAndDesktopSessionHeader(t *testing.T) {
	gin.SetMode(gin.TestMode)
	request := httptest.NewRequest(http.MethodOptions, "/api/user/auth/desktop/refresh", nil)
	request.Header.Set("Origin", "infinite-canvas://app")
	request.Header.Set("Access-Control-Request-Method", http.MethodPost)
	request.Header.Set("Access-Control-Request-Headers", "content-type,authorization,x-auth-session")
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = request

	CORS(config.CORSConfig{AllowedOrigins: []string{"https://console.example.com"}})(c)

	if recorder.Code != http.StatusNoContent || recorder.Header().Get("Access-Control-Allow-Origin") != "infinite-canvas://app" {
		t.Fatalf("desktop preflight rejected: status=%d origin=%q", recorder.Code, recorder.Header().Get("Access-Control-Allow-Origin"))
	}
	if !strings.Contains(strings.ToLower(recorder.Header().Get("Access-Control-Allow-Headers")), "x-auth-session") {
		t.Fatalf("desktop session header not allowed: %q", recorder.Header().Get("Access-Control-Allow-Headers"))
	}
}

func TestCORSVideoSubmissionPreflight(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, origin := range []string{"infinite-canvas://app", "https://canvas.example"} {
		t.Run(origin, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodOptions, "/v1/videos", nil)
			request.Header.Set("Origin", origin)
			request.Header.Set("Access-Control-Request-Method", http.MethodPost)
			request.Header.Set("Access-Control-Request-Headers", "authorization,content-type,idempotency-key,x-api-key")
			recorder := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(recorder)
			c.Request = request
			CORS(config.CORSConfig{AllowedOrigins: []string{"https://canvas.example"}})(c)
			allowed := strings.ToLower(recorder.Header().Get("Access-Control-Allow-Headers"))
			if recorder.Code != http.StatusNoContent || recorder.Header().Get("Access-Control-Allow-Origin") != origin {
				t.Fatalf("video preflight rejected: %d", recorder.Code)
			}
			for _, name := range []string{"authorization", "content-type", "idempotency-key", "x-api-key"} {
				if !strings.Contains(allowed, name) { t.Fatalf("missing allowed header %s", name) }
			}
		})
	}
}
