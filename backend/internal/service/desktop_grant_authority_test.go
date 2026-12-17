package service

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
)

type desktopGrantTestKeys struct { key *APIKey; err error }
func (k *desktopGrantTestKeys) GetByID(_ context.Context, _ int64) (*APIKey, error) {
	return k.key, k.err
}

func TestDesktopGrantAuthorityEnforcesSessionAndOwnership(t *testing.T) {
	server := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: server.Addr(), MaxRetries: -1})
	t.Cleanup(func() { _ = client.Close() })
	key := &APIKey{ID: 42, UserID: 7, Status: StatusAPIKeyActive, User: &User{ID: 7, Status: StatusActive}}
	keys := &desktopGrantTestKeys{key: key}
	a, err := newDesktopGrantAuthority(client, keys, strings.Repeat("s", 32), time.Hour)
	if err != nil { t.Fatal(err) }
	ctx := context.Background()
	sid, err := a.sessions.create(ctx, 7)
	if err != nil { t.Fatal(err) }
	token, _, err := a.Issue(ctx, 7, 42, sid)
	if err != nil { t.Fatal(err) }
	if got, err := a.Resolve(ctx, token); err != nil || got.ID != 42 {
		t.Fatalf("active session and key rejected: %v", err)
	}
	if _, _, err := a.Issue(ctx, 8, 42, sid); err == nil {
		t.Fatal("cross-account issuance accepted")
	}
	key.User.PasswordHash = "changed-password-hash"
	if _, err := a.Resolve(ctx, token); err == nil { t.Fatal("password change did not revoke grant") }
	key.User.PasswordHash = ""
	key.UserID = 8
	if _, err := a.Resolve(ctx, token); err == nil {
		t.Fatal("transferred key accepted")
	}
	key.UserID = 7
	key.Status = StatusAPIKeyDisabled
	if _, err := a.Resolve(ctx, token); err == nil {
		t.Fatal("disabled key accepted")
	}
	key.Status = StatusAPIKeyActive
	keys.err = errors.New("database unavailable")
	if _, err := a.Resolve(ctx, token); err == nil {
		t.Fatal("database failure accepted")
	}
	keys.err = nil
	if ok, err := a.sessions.revoke(ctx, 7, sid); err != nil || !ok { t.Fatalf("revoke: %v", err) }
	if _, err := a.Resolve(ctx, token); err == nil {
		t.Fatal("revoked session accepted")
	}
}