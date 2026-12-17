package handler

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/handler/dto"
	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	middleware2 "github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

type desktopLoginRequest struct {
	Username        string `json:"username" binding:"required,max=320"`
	Password        string `json:"password" binding:"required,max=4096"`
	Challenge       string `json:"challenge"`
	PrepareTakeover bool   `json:"prepare_takeover"`
}

type desktopFactorRequest struct {
	FlowToken string `json:"flow_token" binding:"required,max=128"`
	Code      string `json:"code" binding:"required,len=6"`
}

type desktopRefreshRequest struct {
	RefreshToken string `json:"refresh_token" binding:"required,max=256"`
}

type desktopLogoutRequest struct {
	RefreshToken string `json:"refresh_token" binding:"required,max=256"`
}

type desktopGrantRequest struct {
	TokenID int64 `json:"token_id" binding:"required,gt=0"`
}

type desktopChallengeStartRequest struct {
	Purpose string `json:"purpose" binding:"required,oneof=login takeover register"`
}

func desktopSuccess(c *gin.Context, data any) {
	c.JSON(http.StatusOK, gin.H{"success": true, "data": data})
}

func desktopFailure(c *gin.Context, status int, code, message string) {
	c.JSON(status, gin.H{"success": false, "code": code, "message": message})
}

func (h *AuthHandler) desktopAuthorityReady() bool {
	return h != nil && h.desktopAuthority != nil && h.authService != nil && h.userService != nil && h.settingSvc != nil
}

func (h *AuthHandler) desktopSettings(c *gin.Context) (*service.PublicSettings, error) {
	if !h.desktopAuthorityReady() {
		return nil, service.ErrServiceUnavailable
	}
	return h.settingSvc.GetPublicSettings(c.Request.Context())
}

func (h *AuthHandler) issueDesktopFactor(c *gin.Context, user *service.User, purpose string) {
	token, expires, err := h.desktopAuthority.IssueFactor(c.Request.Context(), user.ID, service.ResolvedTokenVersion(user), purpose)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	desktopSuccess(c, gin.H{"require_2fa": true, "flow_token": token, "expires_at": expires.Unix()})
}

func (h *AuthHandler) desktopTakeoverSummary(c *gin.Context, accountID int64, sid string) {
	token, expires, err := h.desktopAuthority.PrepareTakeover(c.Request.Context(), accountID, sid)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	desktopSuccess(c, gin.H{
		"require_takeover": true,
		"takeover_token":   token,
		"session_count":    1,
		"last_active_at":   []int64{},
		"expires_at":       expires.Unix(),
	})
}

func (h *AuthHandler) desktopBundle(c *gin.Context, user *service.User, sid string) {
	if err := ensureLoginUserActive(user); err != nil {
		response.ErrorFrom(c, err)
		return
	}
	pair, err := h.authService.GenerateTokenPair(c.Request.Context(), user, sid, true)
	if err != nil {
		_, _ = h.desktopAuthority.RevokeSession(c.Request.Context(), user.ID, sid)
		response.ErrorFrom(c, service.ErrServiceUnavailable)
		return
	}
	h.authService.RecordSuccessfulLogin(c.Request.Context(), user.ID)
	now := time.Now().Unix()
	desktopSuccess(c, gin.H{
		"access_token":      pair.AccessToken,
		"refresh_token":     pair.RefreshToken,
		"expires_in":        pair.ExpiresIn,
		"access_expires_at": now + int64(pair.ExpiresIn),
		"token_type":        "Bearer",
		"session":           gin.H{"sid": pair.SessionID},
		"user":              dto.UserFromService(user),
	})
}

func (h *AuthHandler) finishDesktopLogin(c *gin.Context, user *service.User, prepareTakeover bool) {
	current, err := h.desktopAuthority.CurrentSession(c.Request.Context(), user.ID)
	if err != nil {
		response.ErrorFrom(c, service.ErrServiceUnavailable)
		return
	}
	if current != "" {
		if !prepareTakeover {
			desktopFailure(c, http.StatusConflict, "DESKTOP_ACCOUNT_ALREADY_ACTIVE", "A desktop session is already active")
			return
		}
		h.desktopTakeoverSummary(c, user.ID, current)
		return
	}
	sid, err := h.desktopAuthority.CreateSession(c.Request.Context(), user.ID)
	if err != nil {
		if service.IsDesktopSessionConflict(err) {
			current, readErr := h.desktopAuthority.CurrentSession(c.Request.Context(), user.ID)
			if readErr == nil && current != "" && prepareTakeover {
				h.desktopTakeoverSummary(c, user.ID, current)
				return
			}
			desktopFailure(c, http.StatusConflict, "DESKTOP_ACCOUNT_ALREADY_ACTIVE", "A desktop session is already active")
			return
		}
		response.ErrorFrom(c, service.ErrServiceUnavailable)
		return
	}
	h.desktopBundle(c, user, sid)
}

func (h *AuthHandler) desktopAuthenticate(c *gin.Context, req desktopLoginRequest) (*service.User, bool) {
	if !h.desktopAuthorityReady() {
		desktopFailure(c, http.StatusServiceUnavailable, "DESKTOP_ACCOUNT_UNAVAILABLE", "Desktop account service is unavailable")
		return nil, false
	}
	if _, err := h.desktopSettings(c); err != nil {
		response.ErrorFrom(c, service.ErrServiceUnavailable)
		return nil, false
	}
	_, user, err := h.authService.LoginByIdentifier(c.Request.Context(), req.Username, req.Password)
	if err != nil {
		response.ErrorFrom(c, err)
		return nil, false
	}
	if err := h.ensureBackendModeAllowsUser(c.Request.Context(), user); err != nil {
		response.ErrorFrom(c, err)
		return nil, false
	}
	return user, true
}

func (h *AuthHandler) DesktopLogin(c *gin.Context) {
	var req desktopLoginRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "Invalid desktop login request")
		return
	}
	user, ok := h.desktopAuthenticate(c, req)
	if !ok {
		return
	}
	if h.settingSvc.IsTotpEnabled(c.Request.Context()) && user.TotpEnabled {
		h.issueDesktopFactor(c, user, "login")
		return
	}
	h.finishDesktopLogin(c, user, req.PrepareTakeover)
}

func (h *AuthHandler) DesktopLogin2FA(c *gin.Context) {
	var req desktopFactorRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "Invalid desktop 2FA request")
		return
	}
	h.completeDesktopFactor(c, req, "login")
}

func (h *AuthHandler) completeDesktopFactor(c *gin.Context, req desktopFactorRequest, purpose string) {
	userID, version, err := h.desktopAuthority.Factor(c.Request.Context(), req.FlowToken, purpose)
	if err != nil {
		response.ErrorFrom(c, service.ErrInvalidCredentials)
		return
	}
	user, err := h.userService.GetByID(c.Request.Context(), userID)
	if err != nil || user == nil || !user.IsActive() || service.ResolvedTokenVersion(user) != version {
		response.ErrorFrom(c, service.ErrInvalidCredentials)
		return
	}
	if h.totpService == nil {
		response.ErrorFrom(c, service.ErrServiceUnavailable)
		return
	}
	if err := h.totpService.VerifyCode(c.Request.Context(), user.ID, req.Code); err != nil {
		response.ErrorFrom(c, err)
		return
	}
	consumed, err := h.desktopAuthority.ConsumeFactor(c.Request.Context(), req.FlowToken, user.ID, version, purpose)
	if err != nil || !consumed {
		response.ErrorFrom(c, service.ErrInvalidCredentials)
		return
	}
	if purpose == "takeover" {
		current, err := h.desktopAuthority.CurrentSession(c.Request.Context(), user.ID)
		if err != nil || current == "" {
			response.ErrorFrom(c, service.ErrInvalidCredentials)
			return
		}
		h.desktopTakeoverSummary(c, user.ID, current)
		return
	}
	if err := h.ensureBackendModeAllowsUser(c.Request.Context(), user); err != nil {
		response.ErrorFrom(c, err)
		return
	}
	h.finishDesktopLogin(c, user, true)
}

func (h *AuthHandler) DesktopTakeoverStart(c *gin.Context) {
	var req desktopLoginRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "Invalid takeover request")
		return
	}
	user, ok := h.desktopAuthenticate(c, req)
	if !ok {
		return
	}
	current, err := h.desktopAuthority.CurrentSession(c.Request.Context(), user.ID)
	if err != nil {
		response.ErrorFrom(c, service.ErrServiceUnavailable)
		return
	}
	if current == "" {
		desktopFailure(c, http.StatusConflict, "DESKTOP_SESSION_NOT_ACTIVE", "No desktop session is available to replace")
		return
	}
	if h.settingSvc.IsTotpEnabled(c.Request.Context()) && user.TotpEnabled {
		h.issueDesktopFactor(c, user, "takeover")
		return
	}
	h.desktopTakeoverSummary(c, user.ID, current)
}

func (h *AuthHandler) DesktopTakeover2FA(c *gin.Context) {
	var req desktopFactorRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "Invalid takeover 2FA request")
		return
	}
	h.completeDesktopFactor(c, req, "takeover")
}

func (h *AuthHandler) DesktopTakeoverConfirm(c *gin.Context) {
	var req struct {
		Token   string `json:"takeover_token" binding:"required,max=128"`
		Confirm bool   `json:"confirm"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || !req.Confirm {
		response.BadRequest(c, "Invalid takeover confirmation")
		return
	}
	accountID, oldSID, err := h.desktopAuthority.TakeoverAccount(c.Request.Context(), req.Token)
	if err != nil {
		response.ErrorFrom(c, service.ErrInvalidCredentials)
		return
	}
	user, err := h.userService.GetByID(c.Request.Context(), accountID)
	if err != nil || user == nil || !user.IsActive() {
		response.ErrorFrom(c, service.ErrInvalidCredentials)
		return
	}
	nextSID, err := h.desktopAuthority.NewSessionID()
	if err != nil {
		response.ErrorFrom(c, service.ErrServiceUnavailable)
		return
	}
	pair, err := h.authService.GenerateTokenPair(c.Request.Context(), user, nextSID, true)
	if err != nil {
		response.ErrorFrom(c, service.ErrServiceUnavailable)
		return
	}
	committed, _, err := h.desktopAuthority.ConfirmTakeover(c.Request.Context(), req.Token, nextSID)
	if err != nil || committed != accountID {
		_ = h.authService.RevokeSessionFamily(c.Request.Context(), nextSID)
		response.ErrorFrom(c, service.ErrInvalidCredentials)
		return
	}
	_ = h.authService.RevokeSessionFamily(c.Request.Context(), oldSID)
	h.authService.RecordSuccessfulLogin(c.Request.Context(), accountID)
	desktopSuccess(c, gin.H{
		"access_token":      pair.AccessToken,
		"refresh_token":     pair.RefreshToken,
		"expires_in":        pair.ExpiresIn,
		"access_expires_at": time.Now().Unix() + int64(pair.ExpiresIn),
		"token_type":        "Bearer",
		"session":           gin.H{"sid": nextSID},
		"user":              dto.UserFromService(user),
	})
}

func (h *AuthHandler) DesktopRefresh(c *gin.Context) {
	var req desktopRefreshRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "Invalid refresh request")
		return
	}
	sid := strings.TrimSpace(c.GetHeader("X-Auth-Session"))
	if sid == "" {
		desktopFailure(c, http.StatusUnauthorized, "DESKTOP_SESSION_REQUIRED", "Desktop session is required")
		return
	}
	userID, err := refreshTokenDesktopUserID(c.Request.Context(), h.authService, req.RefreshToken, sid)
	if err != nil {
		response.ErrorFrom(c, service.ErrRefreshTokenInvalid)
		return
	}
	active, err := h.desktopAuthority.SessionActive(c.Request.Context(), userID, sid)
	if err != nil {
		response.ErrorFrom(c, service.ErrServiceUnavailable)
		return
	}
	if !active {
		response.ErrorFrom(c, service.ErrRefreshTokenInvalid)
		return
	}
	pair, err := h.authService.RefreshTokenPair(c.Request.Context(), req.RefreshToken, sid, "desktop")
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	if pair.User == nil || pair.User.ID != userID {
		response.ErrorFrom(c, service.ErrRefreshTokenInvalid)
		return
	}
	desktopSuccess(c, gin.H{
		"access_token": pair.AccessToken, "refresh_token": pair.RefreshToken,
		"expires_in": pair.ExpiresIn, "access_expires_at": time.Now().Unix() + int64(pair.ExpiresIn),
		"token_type": "Bearer", "session": gin.H{"sid": sid}, "user": dto.UserFromService(pair.User),
	})
}

func (h *AuthHandler) DesktopLogout(c *gin.Context) {
	var req desktopLogoutRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "Invalid logout request")
		return
	}
	sid := strings.TrimSpace(c.GetHeader("X-Auth-Session"))
	userID, err := refreshTokenDesktopUserID(c.Request.Context(), h.authService, req.RefreshToken, sid)
	if err != nil {
		response.ErrorFrom(c, service.ErrRefreshTokenInvalid)
		return
	}
	revoked, err := h.desktopAuthority.RevokeSession(c.Request.Context(), userID, sid)
	if err != nil {
		response.ErrorFrom(c, service.ErrServiceUnavailable)
		return
	}
	if !revoked {
		response.ErrorFrom(c, service.ErrRefreshTokenInvalid)
		return
	}
	if err := h.authService.RevokeRefreshToken(c.Request.Context(), req.RefreshToken, sid, "desktop"); err != nil {
		response.ErrorFrom(c, service.ErrServiceUnavailable)
		return
	}
	desktopSuccess(c, gin.H{"message": "Logged out"})
}

func refreshTokenDesktopUserID(ctx context.Context, auth *service.AuthService, token, sid string) (int64, error) {
	if auth == nil || token == "" || sid == "" {
		return 0, service.ErrRefreshTokenInvalid
	}
	data, err := auth.DesktopRefreshIdentity(ctx, token, sid)
	if err != nil {
		return 0, err
	}
	return data, nil
}
func (h *AuthHandler) DesktopModelGrant(c *gin.Context) {
	var req desktopGrantRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "Invalid model grant request")
		return
	}
	subject, ok := middleware2.GetAuthSubjectFromContext(c)
	sid := c.GetString(middleware2.ContextKeySessionID)
	if !ok || !c.GetBool("desktop_session") || sid == "" || c.GetHeader("X-Auth-Session") != sid {
		desktopFailure(c, http.StatusUnauthorized, "DESKTOP_SESSION_REQUIRED", "An active desktop session is required")
		return
	}
	grant, expires, err := h.desktopAuthority.IssueModelGrant(c.Request.Context(), subject.UserID, req.TokenID, sid)
	if err != nil {
		if service.IsInvalidDesktopModelGrant(err) || service.IsInvalidDesktopSession(err) {
			desktopFailure(c, http.StatusForbidden, "DESKTOP_MODEL_GRANT_DENIED", "The selected key is unavailable for this desktop account")
			return
		}
		response.ErrorFrom(c, service.ErrServiceUnavailable)
		return
	}
	desktopSuccess(c, gin.H{"credential_type": "desktop_model_grant", "grant": grant, "expires_at": expires.Unix()})
}

func (h *AuthHandler) DesktopChallengeStart(c *gin.Context) {
	var req desktopChallengeStartRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "Invalid challenge request")
		return
	}
	desktopSuccess(c, gin.H{"required": false})
}
