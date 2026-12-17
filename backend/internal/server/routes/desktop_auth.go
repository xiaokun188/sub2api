package routes

import (
	"time"

	"github.com/Wei-Shaw/sub2api/internal/handler"
	"github.com/Wei-Shaw/sub2api/internal/middleware"
	servermiddleware "github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
)

func RegisterDesktopAuthRoutes(
	r *gin.Engine,
	auth *handler.AuthHandler,
	authority *service.DesktopGrantAuthority,
	jwtAuth servermiddleware.JWTAuthMiddleware,
	redisClient *redis.Client,
	settingService *service.SettingService,
) {
	if auth == nil || authority == nil {
		return
	}
	limiter := middleware.NewRateLimiter(redisClient)
	routes := r.Group("/api/user/auth/desktop")
	routes.POST("/challenge/start", limiter.LimitWithOptions("desktop-challenge-start", 20, time.Minute, middleware.RateLimitOptions{FailureMode: middleware.RateLimitFailClose}), auth.DesktopChallengeStart)
	routes.POST("/login", limiter.LimitWithOptions("desktop-login", 20, time.Minute, middleware.RateLimitOptions{FailureMode: middleware.RateLimitFailClose}), auth.DesktopLogin)
	routes.POST("/login/2fa", limiter.LimitWithOptions("desktop-login-2fa", 20, time.Minute, middleware.RateLimitOptions{FailureMode: middleware.RateLimitFailClose}), auth.DesktopLogin2FA)
	routes.POST("/refresh", limiter.LimitWithOptions("desktop-refresh", 30, time.Minute, middleware.RateLimitOptions{FailureMode: middleware.RateLimitFailClose}), auth.DesktopRefresh)
	routes.POST("/logout", limiter.LimitWithOptions("desktop-logout", 20, time.Minute, middleware.RateLimitOptions{FailureMode: middleware.RateLimitFailClose}), auth.DesktopLogout)
	routes.POST("/takeover/start", limiter.LimitWithOptions("desktop-takeover-start", 10, time.Minute, middleware.RateLimitOptions{FailureMode: middleware.RateLimitFailClose}), auth.DesktopTakeoverStart)
	routes.POST("/takeover/2fa", limiter.LimitWithOptions("desktop-takeover-2fa", 10, time.Minute, middleware.RateLimitOptions{FailureMode: middleware.RateLimitFailClose}), auth.DesktopTakeover2FA)
	routes.POST("/takeover/confirm", limiter.LimitWithOptions("desktop-takeover-confirm", 10, time.Minute, middleware.RateLimitOptions{FailureMode: middleware.RateLimitFailClose}), auth.DesktopTakeoverConfirm)
	routes.POST("/model-grant", gin.HandlerFunc(jwtAuth), auth.DesktopModelGrant)
	_ = settingService
}
