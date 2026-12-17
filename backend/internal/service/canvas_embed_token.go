package service

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strings"
	"time"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

const (
	CanvasEmbedTokenPrefix   = "s2ec1."
	MaxCanvasEmbedTokenBytes = 2048
	CanvasEmbedTokenTTL      = 10 * time.Minute
)

var (
	ErrCanvasEmbedTokenInvalid     = errors.New("invalid canvas embed token")
	ErrCanvasEmbedOriginNotAllowed = infraerrors.Forbidden("CANVAS_EMBED_ORIGIN_NOT_ALLOWED", "canvas origin is not configured for cross-origin access")
)

type canvasEmbedTokenClaims struct {
	Version      int    `json:"v"`
	UserID       int64  `json:"u"`
	APIKeyID     int64  `json:"k"`
	ParentOrigin string `json:"p"`
	CanvasOrigin string `json:"c"`
	ExpiresAt    int64  `json:"e"`
	PollOnly     bool   `json:"po,omitempty"`
}

func canvasEmbedAPIKeyGrantMode(key *APIKey, userID int64) (bool, bool) {
	if key == nil || key.UserID != userID {
		return false, false
	}
	switch key.Status {
	case StatusAPIKeyActive:
		return true, key.IsExpired() || key.IsQuotaExhausted()
	case StatusAPIKeyExpired, StatusAPIKeyQuotaExhausted:
		return true, true
	default:
		return false, false
	}
}

func canvasEmbedAPIKeyUsableForRequest(key *APIKey, userID int64, method, requestPath string) bool {
	if key == nil || key.UserID != userID {
		return false
	}
	if key.Status == StatusAPIKeyActive && !key.IsExpired() && !key.IsQuotaExhausted() {
		return true
	}
	pollOnly := key.Status == StatusAPIKeyExpired || key.Status == StatusAPIKeyQuotaExhausted || key.Status == StatusAPIKeyActive && (key.IsExpired() || key.IsQuotaExhausted())
	return pollOnly && strings.EqualFold(method, "GET") && canvasEmbedTaskPathAllowed(requestPath)
}

func IsCanvasEmbedToken(token string) bool {
	return strings.HasPrefix(token, CanvasEmbedTokenPrefix)
}

func IsCanvasEmbedWan3VideoModel(model string) bool {
	if separator := strings.LastIndex(model, "::"); separator >= 0 {
		model = model[separator+2:]
	}
	switch strings.ToLower(strings.TrimSpace(model)) {
	case "wan3.0-video", "wan3.0-video-prime":
		return true
	default:
		return false
	}
}

func normalizeCanvasEmbedOrigin(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Path != "" && u.Path != "/") {
		return "", ErrCanvasEmbedTokenInvalid
	}
	if u.Scheme != "https" && !(u.Scheme == "http" && isLoopbackHost(u.Hostname())) {
		return "", ErrCanvasEmbedTokenInvalid
	}
	return u.Scheme + "://" + u.Host, nil
}

func isLoopbackHost(host string) bool {
	return strings.EqualFold(host, "localhost") || net.ParseIP(host) != nil && net.ParseIP(host).IsLoopback()
}

func (s *APIKeyService) IssueCanvasEmbedToken(ctx context.Context, userID, keyID int64, parentOrigin, canvasOrigin string) (string, time.Time, bool, error) {
	if s == nil || s.cfg == nil || strings.TrimSpace(s.cfg.JWT.Secret) == "" || userID <= 0 || keyID <= 0 {
		return "", time.Time{}, false, ErrCanvasEmbedTokenInvalid
	}
	parent, err := normalizeCanvasEmbedOrigin(parentOrigin)
	if err != nil {
		return "", time.Time{}, false, ErrCanvasEmbedTokenInvalid
	}
	canvas, err := normalizeCanvasEmbedOrigin(canvasOrigin)
	if err != nil || canvas == parent || !s.isConfiguredCanvasOrigin(canvas) {
		return "", time.Time{}, false, ErrCanvasEmbedOriginNotAllowed
	}
	key, err := s.GetByID(ctx, keyID)
	if err != nil {
		return "", time.Time{}, false, err
	}
	allowed, pollOnly := canvasEmbedAPIKeyGrantMode(key, userID)
	if !allowed {
		return "", time.Time{}, false, ErrAPIKeyNotFound
	}
	expiresAt := time.Now().UTC().Add(CanvasEmbedTokenTTL)
	claims := canvasEmbedTokenClaims{
		Version:      1,
		UserID:       userID,
		APIKeyID:     keyID,
		ParentOrigin: parent,
		CanvasOrigin: canvas,
		ExpiresAt:    expiresAt.Unix(),
		PollOnly:     pollOnly,
	}
	payload, err := json.Marshal(claims)
	if err != nil {
		return "", time.Time{}, false, fmt.Errorf("encode canvas embed token: %w", err)
	}
	encoded := base64.RawURLEncoding.EncodeToString(payload)
	signed := CanvasEmbedTokenPrefix + encoded
	signature := base64.RawURLEncoding.EncodeToString(s.signCanvasEmbedToken([]byte(signed)))
	return signed + "." + signature, expiresAt, pollOnly, nil
}

func (s *APIKeyService) ResolveCanvasEmbedToken(ctx context.Context, token, method, requestPath, rawQuery, origin string) (*APIKey, error) {
	claims, err := s.verifyCanvasEmbedToken(token)
	if err != nil || !canvasEmbedRouteAllowed(claims, method, requestPath, rawQuery, origin) {
		return nil, ErrCanvasEmbedTokenInvalid
	}
	key, err := s.GetByID(ctx, claims.APIKeyID)
	if err != nil {
		return nil, err
	}
	if !canvasEmbedAPIKeyUsableForRequest(key, claims.UserID, method, requestPath) {
		return nil, ErrAPIKeyNotFound
	}
	return key, nil
}

func (s *APIKeyService) isConfiguredCanvasOrigin(canvasOrigin string) bool {
	if s == nil || s.cfg == nil {
		return false
	}
	for _, allowed := range s.cfg.CORS.AllowedOrigins {
		if strings.TrimSpace(allowed) == "*" {
			continue
		}
		origin, err := normalizeCanvasEmbedOrigin(allowed)
		if err == nil && origin == canvasOrigin {
			return true
		}
	}
	return false
}

func (s *APIKeyService) signCanvasEmbedToken(value []byte) []byte {
	derive := hmac.New(sha256.New, []byte(s.cfg.JWT.Secret))
	_, _ = derive.Write([]byte("sub2api:canvas-embed:v1"))
	signingKey := derive.Sum(nil)
	mac := hmac.New(sha256.New, signingKey)
	_, _ = mac.Write(value)
	return mac.Sum(nil)
}

func (s *APIKeyService) verifyCanvasEmbedToken(token string) (canvasEmbedTokenClaims, error) {
	if s == nil || s.cfg == nil || len(token) > MaxCanvasEmbedTokenBytes || !strings.HasPrefix(token, CanvasEmbedTokenPrefix) {
		return canvasEmbedTokenClaims{}, ErrCanvasEmbedTokenInvalid
	}
	parts := strings.Split(token[len(CanvasEmbedTokenPrefix):], ".")
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return canvasEmbedTokenClaims{}, ErrCanvasEmbedTokenInvalid
	}
	signed := CanvasEmbedTokenPrefix + parts[0]
	signature, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil || !hmac.Equal(signature, s.signCanvasEmbedToken([]byte(signed))) {
		return canvasEmbedTokenClaims{}, ErrCanvasEmbedTokenInvalid
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return canvasEmbedTokenClaims{}, ErrCanvasEmbedTokenInvalid
	}
	var claims canvasEmbedTokenClaims
	if err := json.Unmarshal(payload, &claims); err != nil || claims.Version != 1 || claims.UserID <= 0 || claims.APIKeyID <= 0 || claims.ExpiresAt <= time.Now().UTC().Unix() {
		return canvasEmbedTokenClaims{}, ErrCanvasEmbedTokenInvalid
	}
	parent, err := normalizeCanvasEmbedOrigin(claims.ParentOrigin)
	if err != nil || parent != claims.ParentOrigin {
		return canvasEmbedTokenClaims{}, ErrCanvasEmbedTokenInvalid
	}
	canvas, err := normalizeCanvasEmbedOrigin(claims.CanvasOrigin)
	if err != nil || canvas != claims.CanvasOrigin || !s.isConfiguredCanvasOrigin(canvas) {
		return canvasEmbedTokenClaims{}, ErrCanvasEmbedTokenInvalid
	}
	return claims, nil
}

func canvasEmbedRouteAllowed(claims canvasEmbedTokenClaims, method, requestPath, rawQuery, origin string) bool {
	method = strings.ToUpper(strings.TrimSpace(method))
	requestOrigin := ""
	if strings.TrimSpace(origin) != "" {
		var err error
		requestOrigin, err = normalizeCanvasEmbedOrigin(origin)
		if err != nil {
			return false
		}
	}
	if claims.PollOnly {
		return method == "GET" && requestOrigin == claims.CanvasOrigin && canvasEmbedTaskPathAllowed(requestPath) && (!strings.HasPrefix(requestPath, "/v1/videos/") || rawQuery == "")
	}
	if method == "GET" && requestPath == "/v1/models" && rawQuery == "" {
		return requestOrigin == "" || requestOrigin == claims.ParentOrigin || requestOrigin == claims.CanvasOrigin
	}
	if requestOrigin != claims.CanvasOrigin {
		return false
	}
	if method == "POST" {
		if requestPath == "/v1/videos" {
			return rawQuery == ""
		}
		switch requestPath {
		case "/v1/images/generations", "/v1/images/edits", "/v1/images/generations/async", "/v1/images/edits/async":
			return true
		}
	}
	if method == "GET" && canvasEmbedTaskPathAllowed(requestPath) && (!strings.HasPrefix(requestPath, "/v1/videos/") || rawQuery == "") {
		return requestOrigin == claims.CanvasOrigin
	}
	return false
}

func canvasEmbedTaskPathAllowed(requestPath string) bool {
	if strings.HasPrefix(requestPath, "/v1/images/tasks/") {
		taskID := strings.TrimPrefix(requestPath, "/v1/images/tasks/")
		return taskID != "" && !strings.Contains(taskID, "/") && !strings.Contains(strings.ToLower(taskID), "%2f")
	}
	if !strings.HasPrefix(requestPath, "/v1/videos/") {
		return false
	}
	parts := strings.Split(strings.TrimPrefix(requestPath, "/v1/videos/"), "/")
	var taskID string
	switch {
	case len(parts) == 1:
		taskID = parts[0]
	case len(parts) == 2 && parts[1] == "content":
		taskID = parts[0]
	default:
		return false
	}
	return strings.HasPrefix(taskID, "vid_sub2_") && len(taskID) > len("vid_sub2_") && !strings.Contains(strings.ToLower(taskID), "%2f")
}
