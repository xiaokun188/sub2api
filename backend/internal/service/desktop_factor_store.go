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

const desktopFactorPrefix = "desktop_factor:v1:"
const desktopFactorTTL = 2 * time.Minute

var consumeDesktopFactor = redis.NewScript(
	"if redis.call('GET', KEYS[1]) ~= ARGV[1] then return 0 end " +
		"redis.call('DEL', KEYS[1]); return 1",
)

func desktopFactorKey(token string) (string, error) {
	if len(token) != 64 || strings.ToLower(token) != token {
		return "", errDesktopSessionInvalid
	}
	if _, err := hex.DecodeString(token); err != nil {
		return "", errDesktopSessionInvalid
	}
	hash := sha256.Sum256([]byte(token))
	return desktopFactorPrefix + hex.EncodeToString(hash[:]), nil
}

// IssueFactor is called only after the account password and required captcha
// have been verified. It does not create an account session.
func (a *DesktopGrantAuthority) IssueFactor(ctx context.Context, accountID, version int64, purpose string) (string, time.Time, error) {
	if a == nil || a.sessions == nil || accountID <= 0 || (purpose != "login" && purpose != "takeover") {
		return "", time.Time{}, errDesktopSessionInvalid
	}
	var random [32]byte
	if _, err := rand.Read(random[:]); err != nil { return "", time.Time{}, err }
	token := hex.EncodeToString(random[:])
	key, _ := desktopFactorKey(token)
	record := strconv.FormatInt(accountID, 10) + ":" + strconv.FormatInt(version, 10) + ":" + purpose
	ok, err := a.sessions.client.SetNX(ctx, key, record, desktopFactorTTL).Result()
	if err != nil { return "", time.Time{}, err }
	if !ok { return "", time.Time{}, errDesktopSessionInvalid }
	return token, time.Now().UTC().Add(desktopFactorTTL), nil
}

// Factor returns only server-side account identity; the caller must recheck the
// account, token version and 2FA, and then atomically consume the same record.
func (a *DesktopGrantAuthority) Factor(ctx context.Context, token, purpose string) (int64, int64, error) {
	key, err := desktopFactorKey(token)
	if err != nil || a == nil || a.sessions == nil || (purpose != "login" && purpose != "takeover") {
		return 0, 0, errDesktopSessionInvalid
	}
	record, err := a.sessions.client.Get(ctx, key).Result()
	if errors.Is(err, redis.Nil) { return 0, 0, errDesktopSessionInvalid }
	if err != nil { return 0, 0, err }
	parts := strings.Split(record, ":")
	if len(parts) != 3 || parts[2] != purpose { return 0, 0, errDesktopSessionInvalid }
	accountID, err1 := strconv.ParseInt(parts[0], 10, 64)
	version, err2 := strconv.ParseInt(parts[1], 10, 64)
	if err1 != nil || err2 != nil || accountID <= 0 || strconv.FormatInt(accountID, 10) != parts[0] ||
		strconv.FormatInt(version, 10) != parts[1] { return 0, 0, errDesktopSessionInvalid }
	return accountID, version, nil
}

func (a *DesktopGrantAuthority) ConsumeFactor(ctx context.Context, token string, accountID, version int64, purpose string) (bool, error) {
	key, err := desktopFactorKey(token)
	if err != nil || a == nil || a.sessions == nil || accountID <= 0 || (purpose != "login" && purpose != "takeover") {
		return false, errDesktopSessionInvalid
	}
	record := strconv.FormatInt(accountID, 10) + ":" + strconv.FormatInt(version, 10) + ":" + purpose
	result, err := consumeDesktopFactor.Run(ctx, a.sessions.client, []string{key}, record).Int()
	return result == 1, err
}