package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/bcrypt"
)

func TestBrowserSessionOriginRequiresExactConfiguredOrigin(t *testing.T) {
	allowed := []string{"https://canvas.example", "http://localhost:2000"}
	for _, test := range []struct {
		name   string
		origin string
		want   bool
	}{
		{name: "configured https", origin: "https://canvas.example", want: true},
		{name: "configured localhost", origin: "http://localhost:2000", want: true},
		{name: "missing origin", origin: "", want: false},
		{name: "prefix spoof", origin: "https://canvas.example.attacker.test", want: false},
		{name: "different port", origin: "http://localhost:2001", want: false},
		{name: "wildcard does not authorize", origin: "https://canvas.example", want: false},
	} {
		t.Run(test.name, func(t *testing.T) {
			origins := allowed
			if test.name == "wildcard does not authorize" {
				origins = []string{"*", "https://canvas.example"}
			}
			require.Equal(t, test.want, browserSessionOriginAllowed(test.origin, origins))
		})
	}
}

func TestBrowserSessionRefreshCookieIsHttpOnlySecureAndScoped(t *testing.T) {
	cookie, err := newBrowserSessionCookie("refresh-secret", 30)
	require.NoError(t, err)
	require.Equal(t, browserSessionRefreshCookie, cookie.Name)
	require.Equal(t, "refresh-secret", cookie.Value)
	require.True(t, cookie.HttpOnly)
	require.True(t, cookie.Secure)
	require.Equal(t, http.SameSiteNoneMode, cookie.SameSite)
	require.Equal(t, browserSessionCookiePath, cookie.Path)
	require.Positive(t, cookie.MaxAge)
	_, err = newBrowserSessionCookie("", 30)
	require.Error(t, err)
	_, err = newBrowserSessionCookie("refresh-secret", 0)
	require.Error(t, err)
}

func TestBrowserSessionResponseNeverSerializesRefreshToken(t *testing.T) {
	body, err := json.Marshal(browserSessionResponse{
		AccessToken: "short-access",
		ExpiresIn:   1200,
		TokenType:   "Bearer",
		SessionID:   "session-id",
	})
	require.NoError(t, err)
	require.Contains(t, string(body), `"access_token":"short-access"`)
	require.NotContains(t, string(body), "refresh_token")
	require.NotContains(t, string(body), "refresh-secret")
}

func TestBrowserPasswordOnlyLoginFailsClosedForTOTPOrMissingSettings(t *testing.T) {
	user := &service.User{ID: 7, TotpEnabled: true}
	require.False(t, browserPasswordOnlyAllowed(nil, user), "missing public settings must fail closed")
	require.False(t, browserPasswordOnlyAllowed(&service.PublicSettings{TotpEnabled: true}, user), "a TOTP account cannot receive a password-only browser session")
	require.True(t, browserPasswordOnlyAllowed(&service.PublicSettings{TotpEnabled: false}, user))
}

type browserSessionSettingRepo struct {
	service.SettingRepository
	values map[string]string
	err    error
}

func (r *browserSessionSettingRepo) GetMultiple(_ context.Context, keys []string) (map[string]string, error) {
	if r.err != nil {
		return nil, r.err
	}
	values := make(map[string]string, len(keys))
	for _, key := range keys {
		if value, ok := r.values[key]; ok {
			values[key] = value
		}
	}
	return values, nil
}

type browserSessionUserRepo struct {
	service.UserRepository
	user *service.User
}

func (r *browserSessionUserRepo) GetByEmail(_ context.Context, email string) (*service.User, error) {
	if r.user == nil || !strings.EqualFold(r.user.Email, email) {
		return nil, service.ErrUserNotFound
	}
	return r.user, nil
}

func serveBrowserSessionLogin(t *testing.T, user *service.User, settings map[string]string, configMode string, captchaRequired bool, settingErr error) *httptest.ResponseRecorder {
	t.Helper()
	passwordHash, err := bcrypt.GenerateFromPassword([]byte("browser-login-password"), bcrypt.MinCost)
	require.NoError(t, err)
	if user != nil {
		user.PasswordHash = string(passwordHash)
	}
	repo := &browserSessionSettingRepo{values: settings, err: settingErr}
	cfg := &config.Config{
		Server:    config.ServerConfig{Mode: configMode},
		Turnstile: config.TurnstileConfig{Required: captchaRequired},
		JWT:       config.JWTConfig{Secret: "browser-session-handler-test", ExpireHour: 1, AccessTokenExpireMinutes: 60, RefreshTokenExpireDays: 7},
		CORS:      config.CORSConfig{AllowedOrigins: []string{"https://canvas.example"}},
	}
	settingService := service.NewSettingService(repo, cfg)
	authService := service.NewAuthService(nil, &browserSessionUserRepo{user: user}, nil, nil, cfg, settingService, nil, nil, nil, nil, nil, nil, nil)
	handler := &AuthHandler{cfg: cfg, authService: authService, settingSvc: settingService}
	gin.SetMode(gin.TestMode)
	response := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/api/v1/auth/browser-session/login", strings.NewReader(`{"account":"alice@example.com","password":"browser-login-password"}`))
	request.Header.Set("Origin", "https://canvas.example")
	ctx, _ := gin.CreateTestContext(response)
	ctx.Request = request
	handler.BrowserSessionLogin(ctx)
	return response
}

func TestBrowserSessionLoginRejectsServerRequiredCaptchaWithoutProof(t *testing.T) {
	response := serveBrowserSessionLogin(t, &service.User{
		ID: 7, Email: "alice@example.com", Username: "alice", Role: service.RoleUser,
		Status: service.StatusActive, TokenVersion: 1,
	}, nil, "release", true, nil)
	require.Equal(t, http.StatusServiceUnavailable, response.Code)
	require.Contains(t, response.Body.String(), "TURNSTILE_NOT_CONFIGURED")
	require.Empty(t, response.Header().Values("Set-Cookie"))
}

func TestBrowserSessionLoginRejectsTOTPAccountWithoutBrowser2FA(t *testing.T) {
	response := serveBrowserSessionLogin(t, &service.User{
		ID: 7, Email: "alice@example.com", Username: "alice", Role: service.RoleUser,
		Status: service.StatusActive, TotpEnabled: true, TokenVersion: 1,
	}, map[string]string{service.SettingKeyTotpEnabled: "true"}, "development", false, nil)
	require.Equal(t, http.StatusForbidden, response.Code)
	require.Empty(t, response.Header().Values("Set-Cookie"))
}

func TestBrowserSessionLoginFailsClosedWhenCaptchaSettingsCannotBeRead(t *testing.T) {
	response := serveBrowserSessionLogin(t, &service.User{
		ID: 7, Email: "alice@example.com", Username: "alice", Role: service.RoleUser,
		Status: service.StatusActive, TotpEnabled: true, TokenVersion: 1,
	}, nil, "development", false, service.ErrServiceUnavailable)
	require.NotEqual(t, http.StatusOK, response.Code)
	require.Empty(t, response.Header().Values("Set-Cookie"))
}

func TestBrowserSessionLoginFailsClosedWithoutSettingService(t *testing.T) {
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/api/v1/auth/browser-session/login", strings.NewReader(`{"account":"alice","password":"password"}`))
	request.Header.Set("Origin", "https://canvas.example")
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = request
	handler := &AuthHandler{cfg: &config.Config{CORS: config.CORSConfig{AllowedOrigins: []string{"https://canvas.example"}}}}
	handler.BrowserSessionLogin(ctx)
	require.Equal(t, http.StatusServiceUnavailable, recorder.Code)
	require.Empty(t, recorder.Header().Values("Set-Cookie"))
}
