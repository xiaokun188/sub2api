package service

import (
	"context"
	"errors"
	"time"

	"github.com/redis/go-redis/v9"
)

// DesktopGrantAuthority validates an active desktop session and current key
// ownership for both issuance and use. It never exposes the underlying API key.
type DesktopGrantAuthority struct {
	sessions *desktopSessionStore
	keys desktopGrantKeyReader
	secret string
}

type desktopGrantKeyReader interface {
	GetByID(context.Context, int64) (*APIKey, error)
}

func NewDesktopGrantAuthority(client *redis.Client, keys *APIKeyService, secret string, sessionTTL time.Duration) (*DesktopGrantAuthority, error) {
	if keys == nil {
		return nil, errDesktopModelGrantInvalid
	}
	return newDesktopGrantAuthority(client, keys, secret, sessionTTL)
}

func newDesktopGrantAuthority(client *redis.Client, keys desktopGrantKeyReader, secret string, sessionTTL time.Duration) (*DesktopGrantAuthority, error) {
	if keys == nil {
		return nil, errDesktopModelGrantInvalid
	}
	if _, err := desktopModelGrantKey(secret); err != nil {
		return nil, err
	}
	sessions, err := newDesktopSessionStore(client, sessionTTL)
	if err != nil {
		return nil, err
	}
	return &DesktopGrantAuthority{sessions: sessions, keys: keys, secret: secret}, nil
}

func (a *DesktopGrantAuthority) check(ctx context.Context, accountID, keyID int64, sid string) (*APIKey, error) {
	if a == nil || a.sessions == nil || a.keys == nil || accountID <= 0 || keyID <= 0 {
		return nil, errDesktopModelGrantInvalid
	}
	active, err := a.sessions.active(ctx, accountID, sid)
	if err != nil {
		return nil, err
	}
	if !active {
		return nil, errDesktopModelGrantInvalid
	}
	key, err := a.keys.GetByID(ctx, keyID)
	if err != nil {
		return nil, err
	}
	if key == nil || key.ID != keyID || key.UserID != accountID || key.User == nil ||
		key.User.ID != accountID || !key.User.IsActive() || !key.IsActive() ||
		key.IsExpired() || key.IsQuotaExhausted() {
		return nil, errDesktopModelGrantInvalid
	}
	return key, nil
}

func (a *DesktopGrantAuthority) Issue(ctx context.Context, accountID, keyID int64, sid string) (string, time.Time, error) {
	key, err := a.check(ctx, accountID, keyID, sid)
	if err != nil {
		return "", time.Time{}, err
	}
	return createDesktopModelGrant(a.secret, accountID, keyID, sid, resolvedTokenVersion(key.User), time.Now())
}

func (a *DesktopGrantAuthority) Resolve(ctx context.Context, token string) (*APIKey, error) {
	if a == nil {
		return nil, errDesktopModelGrantInvalid
	}
	claims, err := parseDesktopModelGrant(a.secret, token, time.Now())
	if err != nil {
		return nil, errDesktopModelGrantInvalid
	}
	key, err := a.check(ctx, claims.AccountID, claims.KeyID, claims.SessionID)
	if err != nil { return nil, err }
	if resolvedTokenVersion(key.User) != claims.TokenVersion { return nil, errDesktopModelGrantInvalid }
	return key, nil
}

func IsDesktopModelGrant(token string) bool {
	return len(token) >= len(desktopModelGrantPrefix) && token[:len(desktopModelGrantPrefix)] == desktopModelGrantPrefix
}

func IsInvalidDesktopModelGrant(err error) bool {
	return errors.Is(err, errDesktopModelGrantInvalid) || errors.Is(err, ErrAPIKeyNotFound)
}
// SetDesktopGrantAuthority is called during router initialization, before requests.
func (s *APIKeyService) SetDesktopGrantAuthority(authority *DesktopGrantAuthority) {
	s.desktopGrantAuthority = authority
}

// ResolveDesktopGrant reuses normal key authentication after verifying the
// grant and its current account, key and desktop session.
func (s *APIKeyService) ResolveDesktopGrant(ctx context.Context, token string) (*APIKey, error) {
	if s == nil || s.desktopGrantAuthority == nil {
		return nil, errDesktopModelGrantInvalid
	}
	key, err := s.desktopGrantAuthority.Resolve(ctx, token)
	if err != nil { return nil, err }
	resolved, err := s.GetByKey(ctx, key.Key)
	if err != nil { return nil, err }
	if resolved == nil || resolved.ID != key.ID || resolved.UserID != key.UserID {
		return nil, errDesktopModelGrantInvalid
	}
	return resolved, nil
}
func (a *DesktopGrantAuthority) Ready(ctx context.Context) error {
	if a == nil || a.sessions == nil || a.keys == nil || len(a.secret) < 32 { return errDesktopSessionInvalid }
	return a.sessions.client.Ping(ctx).Err()
}

func (a *DesktopGrantAuthority) NewSessionID() (string, error) { return newDesktopSessionID() }

func (a *DesktopGrantAuthority) IssueModelGrant(ctx context.Context, accountID, keyID int64, sid string) (string, time.Time, error) { return a.Issue(ctx, accountID, keyID, sid) }
// CreateSession establishes a single current session for the authenticated account.
func (a *DesktopGrantAuthority) CreateSession(ctx context.Context, accountID int64) (string, error) {
	if a == nil || a.sessions == nil { return "", errDesktopSessionInvalid }
	return a.sessions.create(ctx, accountID)
}

// CurrentSession is for authentication handlers after the user's factors are verified.
func (a *DesktopGrantAuthority) CurrentSession(ctx context.Context, accountID int64) (string, error) {
	if a == nil || a.sessions == nil { return "", errDesktopSessionInvalid }
	key, err := desktopSessionKey(accountID)
	if err != nil { return "", err }
	sid, err := a.sessions.client.Get(ctx, key).Result()
	if errors.Is(err, redis.Nil) { return "", nil }
	if err != nil { return "", err }
	if !validDesktopSessionID(sid) { return "", errDesktopSessionInvalid }
	return sid, nil
}

func (a *DesktopGrantAuthority) SessionActive(ctx context.Context, accountID int64, sid string) (bool, error) {
	if a == nil || a.sessions == nil { return false, errDesktopSessionInvalid }
	return a.sessions.active(ctx, accountID, sid)
}

func (a *DesktopGrantAuthority) RevokeSession(ctx context.Context, accountID int64, sid string) (bool, error) {
	if a == nil || a.sessions == nil { return false, errDesktopSessionInvalid }
	return a.sessions.revoke(ctx, accountID, sid)
}

// PrepareTakeover requires independently verified credentials and any required 2FA.
func (a *DesktopGrantAuthority) PrepareTakeover(ctx context.Context, accountID int64, expected string) (string, time.Time, error) {
	if a == nil || a.sessions == nil { return "", time.Time{}, errDesktopSessionInvalid }
	return a.sessions.issueTakeover(ctx, accountID, expected)
}

func (a *DesktopGrantAuthority) TakeoverAccount(ctx context.Context, ticket string) (int64, string, error) {
	if a == nil || a.sessions == nil { return 0, "", errDesktopSessionInvalid }
	return a.sessions.takeoverAccount(ctx, ticket)
}
// ConfirmTakeover atomically consumes a previously issued one-time ticket.
func (a *DesktopGrantAuthority) ConfirmTakeover(ctx context.Context, ticket, next string) (int64, string, error) {
	if a == nil || a.sessions == nil { return 0, "", errDesktopSessionInvalid }
	return a.sessions.confirmTakeover(ctx, ticket, next)
}

func IsDesktopSessionConflict(err error) bool { return errors.Is(err, errDesktopSessionExists) }
func IsInvalidDesktopSession(err error) bool { return errors.Is(err, errDesktopSessionInvalid) }