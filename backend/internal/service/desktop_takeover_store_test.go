package service

import (
	"context"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
)

func TestDesktopTakeoverTicketOneTimeAndSessionBound(t *testing.T) {
	server := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: server.Addr(), MaxRetries: -1})
	t.Cleanup(func() { _ = client.Close() })
	store, err := newDesktopSessionStore(client, time.Hour)
	if err != nil { t.Fatal(err) }
	ctx := context.Background()
	old, err := store.create(ctx, 7)
	if err != nil { t.Fatal(err) }
	ticket, _, err := store.issueTakeover(ctx, 7, old)
	if err != nil { t.Fatal(err) }
	stale, _, err := store.issueTakeover(ctx, 7, old)
	if err != nil { t.Fatal(err) }
	accountID, next, err := store.confirmTakeover(ctx, ticket, mustNewDesktopSessionForTest(t))
	if err != nil || accountID != 7 || next == old { t.Fatalf("takeover: %d %v", accountID, err) }
	if _, _, err := store.confirmTakeover(ctx, ticket, mustNewDesktopSessionForTest(t)); err == nil { t.Fatal("replayed ticket accepted") }
	if _, _, err := store.confirmTakeover(ctx, stale, mustNewDesktopSessionForTest(t)); err == nil { t.Fatal("stale ticket accepted") }
	if active, err := store.active(ctx, 7, old); err != nil || active { t.Fatal("old session remained active") }
	if active, err := store.active(ctx, 7, next); err != nil || !active { t.Fatal("new session missing") }
	expiring, _, err := store.issueTakeover(ctx, 7, next)
	if err != nil { t.Fatal(err) }
	server.FastForward(desktopTakeoverTTL + time.Second)
	if _, _, err := store.confirmTakeover(ctx, expiring, mustNewDesktopSessionForTest(t)); err == nil { t.Fatal("expired ticket accepted") }
}
func mustNewDesktopSessionForTest(t *testing.T) string {
	t.Helper()
	sid, err := newDesktopSessionID()
	if err != nil { t.Fatal(err) }
	return sid
}