package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
)

func TestDesktopSessionIsolationAndAtomicReplacement(t *testing.T) {
	server := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: server.Addr()})
	t.Cleanup(func() { _ = client.Close() })
	store, err := newDesktopSessionStore(client, time.Hour)
	if err != nil { t.Fatal(err) }
	ctx := context.Background()
	first, err := store.create(ctx, 7)
	if err != nil { t.Fatal(err) }
	other, err := store.create(ctx, 8)
	if err != nil { t.Fatal(err) }
	if _, err := store.create(ctx, 7); !errors.Is(err, errDesktopSessionExists) {
		t.Fatalf("duplicate session: %v", err)
	}
	if ok, err := store.active(ctx, 8, first); err != nil || ok {
		t.Fatalf("cross-account session accepted: %v %v", ok, err)
	}
	next, err := store.replace(ctx, 7, first)
	if err != nil { t.Fatal(err) }
	if ok, err := store.active(ctx, 7, first); err != nil || ok {
		t.Fatalf("old session accepted: %v %v", ok, err)
	}
	if ok, err := store.revoke(ctx, 7, first); err != nil || ok {
		t.Fatalf("stale logout revoked new session: %v %v", ok, err)
	}
	if ok, err := store.active(ctx, 7, next); err != nil || !ok {
		t.Fatalf("replacement missing: %v %v", ok, err)
	}
	if ok, err := store.active(ctx, 8, other); err != nil || !ok {
		t.Fatalf("other account affected: %v %v", ok, err)
	}
	if ok, err := store.revoke(ctx, 7, next); err != nil || !ok {
		t.Fatalf("logout failed: %v %v", ok, err)
	}
	if ok, err := store.active(ctx, 7, next); err != nil || ok {
		t.Fatalf("revoked session accepted: %v %v", ok, err)
	}
	server.FastForward(time.Hour + time.Second)
	if ok, err := store.active(ctx, 8, other); err != nil || ok {
		t.Fatalf("expired session accepted: %v %v", ok, err)
	}
	server.Close()
	if _, err := store.active(ctx, 7, next); err == nil {
		t.Fatal("redis failure must not be treated as a valid session")
	}
}