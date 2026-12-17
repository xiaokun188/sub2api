package handler

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/handler/dto"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/pkg/ip"
	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

const (
	browserSessionRefreshCookie = "sub2api_web_refresh"
	browserSessionCookiePath    = "/api/v1/auth/browser-session"
)

type browserSessionLoginRequest struct {
	Account               string `json:"account" binding:"required"`
	Password              string `json:"password" binding:"required"`
	TurnstileToken        string `json:"turnstile_token"`
	TencentCaptchaTicket  string `json:"tencent_captcha_ticket"`
	TencentCaptchaRandstr string `json:"tencent_captcha_randstr"`
}

type browserSessionResponse struct {
	AccessToken string    `json:"access_token"`
	ExpiresIn   int       `json:"expires_in"`
	TokenType   string    `json:"token_type"`
	SessionID   string    `json:"session_id"`
	User        *dto.User `json:"user,omitempty"`
}

type browserSessionRequest struct {
	SessionID string `json:"session_id"`
}

func browserPasswordOnlyAllowed(settings *service.PublicSettings, user *service.User) bool {
	return settings != nil && user != nil && !(settings.TotpEnabled && user.TotpEnabled)
}

func browserSessionOriginAllowed(origin string, allowedOrigins []string) bool {
	origin = strings.TrimSpace(origin)
	if origin == "" {
		return false
	}
	for _, allowed := range allowedOrigins {
		if strings.TrimSpace(allowed) == "*" {
			return false
		}
		if strings.TrimSpace(allowed) == origin {
			return true
		}
	}
	return false
}

func (h *AuthHandler) requireBrowserSessionOrigin(c *gin.Context) bool {
	if h.cfg != nil && browserSessionOriginAllowed(c.GetHeader("Origin"), h.cfg.CORS.AllowedOrigins) {
		return true
	}
	response.Forbidden(c, "Browser session origin is not allowed")
	return false
}

func newBrowserSessionCookie(refreshToken string, refreshDays int) (*http.Cookie, error) {
	if refreshToken == "" || refreshDays < 1 || refreshDays > 3650 {
		return nil, errors.New("browser refresh cookie configuration is invalid")
	}
	expires := time.Now().Add(time.Duration(refreshDays) * 24 * time.Hour)
	return &http.Cookie{
		Name:     browserSessionRefreshCookie,
		Value:    refreshToken,
		Path:     browserSessionCookiePath,
		HttpOnly: true,
		Secure:   true,
		SameSite: http.SameSiteNoneMode,
		Expires:  expires,
		MaxAge:   refreshDays * 24 * 60 * 60,
	}, nil
}

func clearBrowserSessionCookie(c *gin.Context) {
	http.SetCookie(c.Writer, &http.Cookie{
		Name:     browserSessionRefreshCookie,
		Value:    "",
		Path:     browserSessionCookiePath,
		HttpOnly: true,
		Secure:   true,
		SameSite: http.SameSiteNoneMode,
		Expires:  time.Unix(1, 0),
		MaxAge:   -1,
	})
}

func (h *AuthHandler) respondWithBrowserSession(c *gin.Context, user *service.User) {
	if err := ensureLoginUserActive(user); err != nil {
		response.ErrorFrom(c, err)
		return
	}
	pair, err := h.authService.GenerateTokenPair(c.Request.Context(), user, "")
	if err != nil {
		response.ErrorFrom(c, infraerrors.InternalServer("BROWSER_SESSION_UNAVAILABLE", "unable to create browser session").WithCause(err))
		return
	}
	h.writeBrowserSessionPair(c, pair, dto.UserFromService(user))
}

func (h *AuthHandler) writeBrowserSessionPair(c *gin.Context, pair *service.TokenPair, user *dto.User) {
	if pair == nil || pair.AccessToken == "" || pair.SessionID == "" {
		response.InternalError(c, "Unable to create browser session")
		return
	}
	cookie, err := newBrowserSessionCookie(pair.RefreshToken, h.cfg.JWT.RefreshTokenExpireDays)
	if err != nil {
		response.InternalError(c, "Browser session cookie is unavailable")
		return
	}
	http.SetCookie(c.Writer, cookie)
	response.Success(c, browserSessionResponse{
		AccessToken: pair.AccessToken,
		ExpiresIn:   pair.ExpiresIn,
		TokenType:   "Bearer",
		SessionID:   pair.SessionID,
		User:        user,
	})
}

// BrowserSessionLogin starts a browser-only session without returning a refresh token to JavaScript.
func (h *AuthHandler) BrowserSessionLogin(c *gin.Context) {
	if !h.requireBrowserSessionOrigin(c) {
		return
	}
	var req browserSessionLoginRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "Invalid request: "+err.Error())
		return
	}
	if h.settingSvc == nil {
		response.ErrorFrom(c, service.ErrServiceUnavailable)
		return
	}
	proof := captchaProof(req.TurnstileToken, req.TencentCaptchaTicket, req.TencentCaptchaRandstr)
	if err := h.authService.VerifyCaptcha(c.Request.Context(), proof, ip.GetClientIP(c)); err != nil {
		response.ErrorFrom(c, err)
		return
	}
	_, user, err := h.authService.LoginByIdentifier(c.Request.Context(), req.Account, req.Password)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	if err := h.ensureBackendModeAllowsUser(c.Request.Context(), user); err != nil {
		response.ErrorFrom(c, err)
		return
	}
	settings, err := h.settingSvc.GetPublicSettings(c.Request.Context())
	if err != nil {
		response.ErrorFrom(c, service.ErrServiceUnavailable)
		return
	}
	if !browserPasswordOnlyAllowed(settings, user) {
		response.Forbidden(c, "当前账号启用了网页端暂不支持的额外验证方式")
		return
	}
	h.authService.RecordSuccessfulLogin(c.Request.Context(), user.ID)
	h.respondWithBrowserSession(c, user)
}

// BrowserSessionRefresh rotates the HttpOnly refresh cookie and returns only a short-lived access token.
func (h *AuthHandler) BrowserSessionRefresh(c *gin.Context) {
	if !h.requireBrowserSessionOrigin(c) {
		return
	}
	var req browserSessionRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "Invalid browser session request")
		return
	}
	cookie, err := c.Request.Cookie(browserSessionRefreshCookie)
	if err != nil || cookie.Value == "" {
		response.Unauthorized(c, "Browser session is missing")
		return
	}
	pair, err := h.authService.RefreshTokenPair(c.Request.Context(), cookie.Value, strings.TrimSpace(req.SessionID))
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	if h.settingSvc.IsBackendModeEnabled(c.Request.Context()) && pair.UserRole != "admin" {
		response.Forbidden(c, "Backend mode is active. Only admin login is allowed.")
		return
	}
	if err := ensureLoginUserActive(pair.User); err != nil {
		response.ErrorFrom(c, err)
		return
	}
	h.writeBrowserSessionPair(c, &pair.TokenPair, dto.UserFromService(pair.User))
}

// BrowserSessionLogout revokes the current refresh token and clears the browser cookie.
func (h *AuthHandler) BrowserSessionLogout(c *gin.Context) {
	if !h.requireBrowserSessionOrigin(c) {
		return
	}
	var req browserSessionRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "Invalid browser session request")
		return
	}
	cookie, err := c.Request.Cookie(browserSessionRefreshCookie)
	if err != nil || cookie.Value == "" {
		clearBrowserSessionCookie(c)
		response.Success(c, gin.H{"message": "Logged out"})
		return
	}
	if err := h.authService.RevokeRefreshToken(c.Request.Context(), cookie.Value, strings.TrimSpace(req.SessionID)); err != nil {
		response.ErrorFrom(c, err)
		return
	}
	clearBrowserSessionCookie(c)
	response.Success(c, gin.H{"message": "Logged out"})
}
