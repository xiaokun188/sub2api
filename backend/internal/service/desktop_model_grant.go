package service

import (
	"crypto/hmac"
	"crypto/sha256"
	"errors"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

const desktopModelGrantPrefix = "icg.v1."
const desktopModelGrantLifetime = 5 * time.Minute
const desktopModelGrantMaxLength = 2048

var errDesktopModelGrantInvalid = errors.New("invalid desktop model grant")

// desktopModelGrantClaims is only a signed reference. It contains no API key.
// A valid signature does not establish a live session or active key: callers
// must check both against their authoritative stores on every use.
type desktopModelGrantClaims struct {
	AccountID int64
	KeyID     int64
	SessionID string
	TokenVersion int64
	jwt.RegisteredClaims
}

func desktopModelGrantKey(secret string) ([]byte, error) {
	if len(secret) < 32 {
		return nil, errDesktopModelGrantInvalid
	}
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write([]byte("sub2api:desktop-model-grant:v1"))
	return mac.Sum(nil), nil
}

func createDesktopModelGrant(secret string, accountID, keyID int64, sessionID string, tokenVersion int64, now time.Time) (string, time.Time, error) {
	key, err := desktopModelGrantKey(secret)
	if err != nil || accountID <= 0 || keyID <= 0 || len(sessionID) == 0 || len(sessionID) > 128 || strings.TrimSpace(sessionID) != sessionID {
		return "", time.Time{}, errDesktopModelGrantInvalid
	}
	now = now.UTC().Truncate(time.Second)
	expires := now.Add(desktopModelGrantLifetime)
	claims := desktopModelGrantClaims{
		AccountID: accountID,
		KeyID: keyID,
		SessionID: sessionID,
		TokenVersion: tokenVersion,
		RegisteredClaims: jwt.RegisteredClaims{
			Issuer: "sub2api-desktop",
			Audience: jwt.ClaimStrings{"desktop-model"},
			IssuedAt: jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(expires),
		},
	}
	signed, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString(key)
	if err != nil {
		return "", time.Time{}, err
	}
	return desktopModelGrantPrefix + signed, expires, nil
}

func parseDesktopModelGrant(secret, token string, now time.Time) (*desktopModelGrantClaims, error) {
	key, err := desktopModelGrantKey(secret)
	if err != nil || len(token) > desktopModelGrantMaxLength || !strings.HasPrefix(token, desktopModelGrantPrefix) {
		return nil, errDesktopModelGrantInvalid
	}
	claims := &desktopModelGrantClaims{}
	parsed, err := jwt.ParseWithClaims(strings.TrimPrefix(token, desktopModelGrantPrefix), claims,
		func(token *jwt.Token) (any, error) { return key, nil },
		jwt.WithValidMethods([]string{jwt.SigningMethodHS256.Alg()}),
		jwt.WithIssuer("sub2api-desktop"), jwt.WithAudience("desktop-model"),
		jwt.WithExpirationRequired(), jwt.WithIssuedAt(), jwt.WithTimeFunc(func() time.Time { return now }),
	)
	if err != nil || parsed == nil || !parsed.Valid || claims.AccountID <= 0 || claims.KeyID <= 0 ||
		claims.SessionID == "" || len(claims.SessionID) > 128 || strings.TrimSpace(claims.SessionID) != claims.SessionID ||
		claims.IssuedAt == nil || claims.ExpiresAt == nil ||
		claims.ExpiresAt.Time.Sub(claims.IssuedAt.Time) != desktopModelGrantLifetime {
		return nil, errDesktopModelGrantInvalid
	}
	return claims, nil
}