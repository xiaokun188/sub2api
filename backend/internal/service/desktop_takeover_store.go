package service

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
)

const desktopTakeoverPrefix = "desktop_takeover:v1:"
const desktopTakeoverTTL = 2 * time.Minute

var desktopTakeoverIssueScript = redis.NewScript(
	"if redis.call('GET', KEYS[1]) ~= ARGV[1] then return 0 end " +
		"if redis.call('SET', KEYS[2], ARGV[2], 'EX', ARGV[3], 'NX') then return 1 end return 0",
)

var desktopTakeoverConsumeScript = redis.NewScript(
	"if redis.call('GET', KEYS[1]) ~= ARGV[1] or redis.call('GET', KEYS[2]) ~= ARGV[2] then return 0 end " +
		"redis.call('SET', KEYS[2], ARGV[3], 'EX', ARGV[4]); redis.call('DEL', KEYS[1]); return 1",
)

func desktopTakeoverKey(token string) (string, error) {
	if len(token) != 64 || strings.ToLower(token) != token { return "", errDesktopSessionInvalid }
	if _, err := hex.DecodeString(token); err != nil { return "", errDesktopSessionInvalid }
	hash := sha256.Sum256([]byte(token))
	return desktopTakeoverPrefix + hex.EncodeToString(hash[:]), nil
}

func (s *desktopSessionStore) issueTakeover(ctx context.Context, accountID int64, expected string) (string, time.Time, error) {
	userKey, err := desktopSessionKey(accountID)
	if err != nil || s == nil || s.client == nil || !validDesktopSessionID(expected) {
		return "", time.Time{}, errDesktopSessionInvalid
	}
	var random [32]byte
	if _, err := rand.Read(random[:]); err != nil { return "", time.Time{}, err }
	token := hex.EncodeToString(random[:])
	ticketKey, _ := desktopTakeoverKey(token)
	record := strconv.FormatInt(accountID, 10) + ":" + expected
	result, err := desktopTakeoverIssueScript.Run(ctx, s.client, []string{userKey, ticketKey}, expected, record, int64(desktopTakeoverTTL/time.Second)).Int()
	if err != nil { return "", time.Time{}, err }
	if result != 1 { return "", time.Time{}, errDesktopSessionInvalid }
	return token, time.Now().UTC().Add(desktopTakeoverTTL), nil
}

func (s *desktopSessionStore) takeoverAccount(ctx context.Context, token string) (int64, string, error) {
	ticketKey, err := desktopTakeoverKey(token)
	if err != nil || s == nil || s.client == nil { return 0, "", errDesktopSessionInvalid }
	record, err := s.client.Get(ctx, ticketKey).Result()
	if errors.Is(err, redis.Nil) { return 0, "", errDesktopSessionInvalid }
	if err != nil { return 0, "", err }
	parts := strings.Split(record, ":")
	if len(parts) != 2 || !validDesktopSessionID(parts[1]) { return 0, "", errDesktopSessionInvalid }
	accountID, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil || accountID <= 0 || strconv.FormatInt(accountID, 10) != parts[0] { return 0, "", errDesktopSessionInvalid }
	return accountID, parts[1], nil
}

func (s *desktopSessionStore) confirmTakeover(ctx context.Context, token, next string) (int64, string, error) {
	ticketKey, err := desktopTakeoverKey(token)
	if err != nil || s == nil || s.client == nil || !validDesktopSessionID(next) { return 0, "", errDesktopSessionInvalid }
	accountID, expected, err := s.takeoverAccount(ctx, token)
	if err != nil { return 0, "", err }
	userKey, err := desktopSessionKey(accountID)
	if err != nil { return 0, "", errDesktopSessionInvalid }
	record := strconv.FormatInt(accountID, 10) + ":" + expected
	result, err := desktopTakeoverConsumeScript.Run(ctx, s.client, []string{ticketKey, userKey}, record, expected, next, int64(s.ttl/time.Second)).Int()
	if err != nil { return 0, "", err }
	if result != 1 { return 0, "", errDesktopSessionInvalid }
	return accountID, next, nil
}