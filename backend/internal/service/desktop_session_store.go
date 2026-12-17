package service

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
)

var (
	errDesktopSessionInvalid = errors.New("invalid desktop session")
	errDesktopSessionExists  = errors.New("desktop session already exists")
)

const desktopSessionPrefix = "desktop_session:v1:user:"

var desktopSessionCreateScript = redis.NewScript(
	"if redis.call('EXISTS', KEYS[1]) ~= 0 then return 0 end " +
		"redis.call('SET', KEYS[1], ARGV[1], 'EX', ARGV[2]); return 1",
)
var desktopSessionRevokeScript = redis.NewScript(
	"if redis.call('GET', KEYS[1]) ~= ARGV[1] then return 0 end " +
		"redis.call('DEL', KEYS[1]); return 1",
)
var desktopSessionReplaceScript = redis.NewScript(
	"if redis.call('GET', KEYS[1]) ~= ARGV[1] then return 0 end " +
		"redis.call('SET', KEYS[1], ARGV[2], 'EX', ARGV[3]); return 1",
)

// desktopSessionStore is independent from the web refresh-token family.
// No caller may issue or accept a desktop grant without checking this store.
type desktopSessionStore struct {
	client *redis.Client
	ttl    time.Duration
}

func newDesktopSessionStore(client *redis.Client, ttl time.Duration) (*desktopSessionStore, error) {
	if client == nil || ttl < time.Second || ttl > 3650*24*time.Hour || ttl%time.Second != 0 {
		return nil, errDesktopSessionInvalid
	}
	return &desktopSessionStore{client: client, ttl: ttl}, nil
}

func desktopSessionKey(accountID int64) (string, error) {
	if accountID <= 0 {
		return "", errDesktopSessionInvalid
	}
	return desktopSessionPrefix + strconv.FormatInt(accountID, 10), nil
}

func newDesktopSessionID() (string, error) {
	var random [32]byte
	if _, err := rand.Read(random[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(random[:]), nil
}

func validDesktopSessionID(sid string) bool {
	if len(sid) != 64 || strings.ToLower(sid) != sid {
		return false
	}
	_, err := hex.DecodeString(sid)
	return err == nil
}

func (s *desktopSessionStore) create(ctx context.Context, accountID int64) (string, error) {
	key, err := desktopSessionKey(accountID)
	if err != nil || s == nil || s.client == nil {
		return "", errDesktopSessionInvalid
	}
	sid, err := newDesktopSessionID()
	if err != nil {
		return "", err
	}
	result, err := desktopSessionCreateScript.Run(ctx, s.client, []string{key}, sid, int64(s.ttl/time.Second)).Int()
	if err != nil {
		return "", err
	}
	if result != 1 {
		return "", errDesktopSessionExists
	}
	return sid, nil
}

func (s *desktopSessionStore) active(ctx context.Context, accountID int64, sid string) (bool, error) {
	key, err := desktopSessionKey(accountID)
	if err != nil || s == nil || s.client == nil || !validDesktopSessionID(sid) {
		return false, errDesktopSessionInvalid
	}
	current, err := s.client.Get(ctx, key).Result()
	if errors.Is(err, redis.Nil) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return current == sid, nil
}

func (s *desktopSessionStore) revoke(ctx context.Context, accountID int64, sid string) (bool, error) {
	key, err := desktopSessionKey(accountID)
	if err != nil || s == nil || s.client == nil || !validDesktopSessionID(sid) {
		return false, errDesktopSessionInvalid
	}
	result, err := desktopSessionRevokeScript.Run(ctx, s.client, []string{key}, sid).Int()
	return result == 1, err
}

// replace requires an independently authenticated, one-time takeover flow.
// Knowing a session ID alone must never grant permission to invoke it.
func (s *desktopSessionStore) replace(ctx context.Context, accountID int64, expected string) (string, error) {
	key, err := desktopSessionKey(accountID)
	if err != nil || s == nil || s.client == nil || !validDesktopSessionID(expected) {
		return "", errDesktopSessionInvalid
	}
	next, err := newDesktopSessionID()
	if err != nil {
		return "", err
	}
	result, err := desktopSessionReplaceScript.Run(ctx, s.client, []string{key}, expected, next, int64(s.ttl/time.Second)).Int()
	if err != nil {
		return "", err
	}
	if result != 1 {
		return "", errDesktopSessionInvalid
	}
	return next, nil
}
