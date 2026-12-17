package repository

import (
	"context"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestUserRepositoryGetByUsernameTrimsInputAndRejectsAmbiguousNames(t *testing.T) {
	repo, _ := newUserEntRepo(t)
	ctx := context.Background()
	require.NoError(t, repo.Create(ctx, &service.User{
		Email: "alice@example.com", Username: "alice", PasswordHash: "hash",
		Role: service.RoleUser, Status: service.StatusActive,
	}))

	got, err := repo.GetByUsername(ctx, " ALICE ")
	require.NoError(t, err)
	require.Equal(t, "alice@example.com", got.Email)

	_, err = repo.GetByUsername(ctx, "unknown")
	require.ErrorIs(t, err, service.ErrUserNotFound)
	_, err = repo.GetByUsername(ctx, " ")
	require.ErrorIs(t, err, service.ErrUserNotFound)

	require.NoError(t, repo.Create(ctx, &service.User{
		Email: "alice-2@example.com", Username: "alice", PasswordHash: "hash",
		Role: service.RoleUser, Status: service.StatusActive,
	}))
	_, err = repo.GetByUsername(ctx, "alice")
	require.ErrorIs(t, err, service.ErrUserNotFound, "ambiguous usernames must never select an arbitrary account")
}
