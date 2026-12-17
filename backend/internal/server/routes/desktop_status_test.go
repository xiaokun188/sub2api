package routes

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestDesktopStatusFailsClosedUntilAvailable(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	RegisterCommonRoutes(router)
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/status", nil))
	var body struct {
		Success bool `json:"success"`
		Data struct {
			Enabled bool `json:"desktop_account_enabled"`
			State string `json:"desktop_account_state"`
			Protocol int `json:"desktop_auth_protocol"`
		} `json:"data"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil || recorder.Code != http.StatusOK ||
		!body.Success || body.Data.Enabled || body.Data.State != "disabled" || body.Data.Protocol != 1 {
		t.Fatalf("unexpected desktop status: code=%d body=%s error=%v", recorder.Code, recorder.Body, err)
	}
}