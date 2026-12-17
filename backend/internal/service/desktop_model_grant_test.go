package service

import (
	"strings"
	"testing"
	"time"
)

func TestDesktopModelGrantClaimsAndRejection(t *testing.T) {
	secret := strings.Repeat("s", 32)
	now := time.Unix(1800000000, 0)
	token, expires, err := createDesktopModelGrant(secret, 7, 42, "session-1", 0, now)
	if err != nil || !expires.Equal(now.Add(5*time.Minute)) {
		t.Fatalf("issue failed: %v", err)
	}
	claims, err := parseDesktopModelGrant(secret, token, now)
	if err != nil || claims.AccountID != 7 || claims.KeyID != 42 || claims.SessionID != "session-1" {
		t.Fatalf("invalid claims: %#v %v", claims, err)
	}
	for _, tc := range []struct {
		name string
		secret string
		token string
		now time.Time
	}{
		{"wrong secret", strings.Repeat("x", 32), token, now},
		{"missing prefix", secret, strings.TrimPrefix(token, desktopModelGrantPrefix), now},
		{"expired", secret, token, expires},
		{"future issued", secret, token, now.Add(-time.Second)},
		{"oversized", secret, token + strings.Repeat("x", desktopModelGrantMaxLength), now},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := parseDesktopModelGrant(tc.secret, tc.token, tc.now); err == nil {
				t.Fatal("expected rejection")
			}
		})
	}
	for _, tc := range []struct { user, key int64; sid string }{
		{0, 42, "session"}, {7, 0, "session"}, {7, 42, ""}, {7, 42, " session"},
	} {
		if _, _, err := createDesktopModelGrant(secret, tc.user, tc.key, tc.sid, 0, now); err == nil {
			t.Fatal("expected invalid identity rejection")
		}
	}
	if _, _, err := createDesktopModelGrant("weak", 7, 42, "session", 0, now); err == nil {
		t.Fatal("expected weak secret rejection")
	}
}