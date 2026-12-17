package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/alicebob/miniredis/v2"
	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
)

func TestDesktopTakeoverSummarySignalsRequiredClientFlow(t *testing.T) {
	server := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: server.Addr(), MaxRetries: -1})
	t.Cleanup(func() { _ = client.Close() })
	authority, err := service.NewDesktopGrantAuthority(client, &service.APIKeyService{}, strings.Repeat("s", 32), time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	sid, err := authority.CreateSession(context.Background(), 7)
	if err != nil {
		t.Fatal(err)
	}

	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.GET("/test", func(c *gin.Context) {
		(&AuthHandler{desktopAuthority: authority}).desktopTakeoverSummary(c, 7, sid)
	})
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/test", nil))
	var response struct {
		Success bool `json:"success"`
		Data    struct {
			RequireTakeover bool   `json:"require_takeover"`
			TakeoverToken   string `json:"takeover_token"`
		} `json:"data"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil || recorder.Code != http.StatusOK ||
		!response.Success || !response.Data.RequireTakeover || response.Data.TakeoverToken == "" {
		t.Fatalf("unexpected takeover response: code=%d body=%s error=%v", recorder.Code, recorder.Body, err)
	}
}

func TestDesktopChallengeStartNeverRequiresHumanVerification(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.POST("/challenge", (&AuthHandler{}).DesktopChallengeStart)
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/challenge", strings.NewReader(`{"purpose":"login"}`))
	request.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(recorder, request)
	var body struct {
		Success bool `json:"success"`
		Data    struct {
			Required bool `json:"required"`
		} `json:"data"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil || recorder.Code != http.StatusOK || !body.Success || body.Data.Required {
		t.Fatalf("desktop login must not request human verification: status=%d body=%s error=%v", recorder.Code, recorder.Body, err)
	}
}
