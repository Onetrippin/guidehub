package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/Onetrippin/guidehub/services/accounts/internal/domain"
	"github.com/Onetrippin/guidehub/services/accounts/internal/usecase"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Sessions struct{ pool *pgxpool.Pool }

func NewSessions(pool *pgxpool.Pool) *Sessions { return &Sessions{pool: pool} }

func (s *Sessions) FindByUsername(ctx context.Context, username string) (domain.User, string, error) {
	queryCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	var user domain.User
	var hash string
	err := s.pool.QueryRow(queryCtx, `SELECT id::text, username, role, created_at, password_hash
		FROM accounts.users WHERE username=$1`, username).
		Scan(&user.ID, &user.Username, &user.Role, &user.CreatedAt, &hash)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.User{}, "", usecase.ErrUserNotFound
	}
	if err != nil {
		return domain.User{}, "", fmt.Errorf("select account credentials: %w", err)
	}
	user.CreatedAt = user.CreatedAt.UTC()
	return user, hash, nil
}

func (s *Sessions) CreateSession(ctx context.Context, fingerprint [32]byte, userID string, createdAt, expiresAt time.Time) error {
	queryCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	_, err := s.pool.Exec(queryCtx, `INSERT INTO accounts.sessions (token_hash, user_id, created_at, expires_at)
		VALUES ($1, $2, $3, $4)`, fingerprint[:], userID, createdAt, expiresAt)
	if err != nil {
		return fmt.Errorf("insert account session: %w", err)
	}
	return nil
}

func (s *Sessions) ResolveSession(ctx context.Context, fingerprint [32]byte) (domain.User, error) {
	queryCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	var user domain.User
	err := s.pool.QueryRow(queryCtx, `SELECT u.id::text, u.username, u.role, u.created_at
		FROM accounts.sessions s JOIN accounts.users u ON u.id=s.user_id
		WHERE s.token_hash=$1 AND s.revoked_at IS NULL AND s.expires_at > now()`, fingerprint[:]).
		Scan(&user.ID, &user.Username, &user.Role, &user.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.User{}, usecase.ErrInvalidCredentials
	}
	if err != nil {
		return domain.User{}, fmt.Errorf("resolve account session: %w", err)
	}
	user.CreatedAt = user.CreatedAt.UTC()
	return user, nil
}

func (s *Sessions) RevokeSession(ctx context.Context, fingerprint [32]byte) error {
	queryCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	_, err := s.pool.Exec(queryCtx, `UPDATE accounts.sessions SET revoked_at=now()
		WHERE token_hash=$1 AND revoked_at IS NULL`, fingerprint[:])
	if err != nil {
		return fmt.Errorf("revoke account session: %w", err)
	}
	return nil
}
