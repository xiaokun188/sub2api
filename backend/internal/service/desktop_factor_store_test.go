package service

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
)

func TestDesktopFactorIsPurposeBoundAndSingleUse(t *testing.T) {
	server := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: server.Addr(), MaxRetries: -1})
	t.Cleanup(func() { _ = client.Close() })
	a, err := newDesktopGrantAuthority(client, &desktopGrantTestKeys{}, strings.Repeat("s", 32), time.Hour)
	if err != nil { t.Fatal(err) }
	ctx := context.Background()
	token, _, err := a.IssueFactor(ctx, 7, 13, "login")
	if err != nil { t.Fatal(err) }
	if _, _, err := a.Factor(ctx, token, "takeover"); err == nil { t.Fatal("cross-purpose use accepted") }
	user, version, err := a.Factor(ctx, token, "login")
	if err != nil || user != 7 || version != 13 { t.Fatalf("invalid factor: %v", err) }
	if ok, err := a.ConsumeFactor(ctx, token, 7, 14, "login"); err != nil || ok { t.Fatal("wrong version consumed factor") }
	if ok, err := a.ConsumeFactor(ctx, token, 7, 13, "login"); err != nil || !ok { t.Fatal("valid consume failed") }
	if ok, err := a.ConsumeFactor(ctx, token, 7, 13, "login"); err != nil || ok { t.Fatal("replay accepted") }
	expiring, _, err := a.IssueFactor(ctx, 7, 13, "takeover")
	if err != nil { t.Fatal(err) }
	server.FastForward(desktopFactorTTL + time.Second)
	if _, _, err := a.Factor(ctx, expiring, "takeover"); err == nil { t.Fatal("expired factor accepted") }
}