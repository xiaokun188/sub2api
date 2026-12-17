//go:build unit

package service_test

import (
	"context"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/bcrypt"
)

type usernameLookupUserRepo struct {
	*emailBindUserRepoStub
	username string
	user     *service.User
}

func (r *usernameLookupUserRepo) GetByUsername(_ context.Context, username string) (*service.User, error) {
	if username != r.username {
		return nil, service.ErrUserNotFound
	}
	return cloneEmailBindUser(r.user), nil
}

func TestAuthServiceLoginByIdentifierAcceptsUsernameOrEmail(t *testing.T) {
	ctx := context.Background()
	passwordHash, err := bcrypt.GenerateFromPassword([]byte("password-for-test"), bcrypt.MinCost)
	require.NoError(t, err)
	user := &service.User{
		ID: 91, Email: "alice@example.com", Username: "alice", PasswordHash: string(passwordHash),
		Role: service.RoleUser, Status: service.StatusActive, TokenVersion: 1,
	}
	repo := &usernameLookupUserRepo{emailBindUserRepoStub: newEmailBindUserRepoStub(user), username: user.Username, user: user}
	cfg := &config.Config{JWT: config.JWTConfig{
		Secret: "test-login-identifier-secret", ExpireHour: 1, AccessTokenExpireMinutes: 60,
		RefreshTokenExpireDays: 7,
	}}
	svc := service.NewAuthService(nil, repo, nil, nil, cfg, nil, nil, nil, nil, nil, nil, nil, nil)

	for _, identifier := range []string{"alice", "alice@example.com"} {
		token, got, err := svc.LoginByIdentifier(ctx, identifier, "password-for-test")
		require.NoError(t, err)
		require.NotEmpty(t, token)
		require.Equal(t, user.ID, got.ID)
	}

	_, _, err = svc.LoginByIdentifier(ctx, "alice", "wrong-password")
	require.ErrorIs(t, err, service.ErrInvalidCredentials)
	_, _, err = svc.LoginByIdentifier(ctx, "unknown", "password-for-test")
	require.ErrorIs(t, err, service.ErrInvalidCredentials)
}

func TestAuthServiceLoginByIdentifierTreatsAtAsEmail(t *testing.T) {
	ctx := context.Background()
	passwordHash, err := bcrypt.GenerateFromPassword([]byte("password-for-test"), bcrypt.MinCost)
	require.NoError(t, err)
	emailUser := &service.User{
		ID: 91, Email: "alice@example.com", Username: "alice", PasswordHash: string(passwordHash),
		Role: service.RoleUser, Status: service.StatusActive, TokenVersion: 1,
	}
	usernameOwner := &service.User{
		ID: 92, Email: "other@example.com", Username: "alice@example.com", PasswordHash: string(passwordHash),
		Role: service.RoleUser, Status: service.StatusActive, TokenVersion: 1,
	}
	repo := &usernameLookupUserRepo{emailBindUserRepoStub: newEmailBindUserRepoStub(emailUser), username: usernameOwner.Username, user: usernameOwner}
	cfg := &config.Config{JWT: config.JWTConfig{Secret: "test-login-identifier-secret", ExpireHour: 1, AccessTokenExpireMinutes: 60}}
	svc := service.NewAuthService(nil, repo, nil, nil, cfg, nil, nil, nil, nil, nil, nil, nil, nil)

	_, got, err := svc.LoginByIdentifier(ctx, "alice@example.com", "password-for-test")
	require.NoError(t, err)
	require.Equal(t, emailUser.ID, got.ID, "an @ identifier is resolved in the email namespace, never by a colliding username")
}
