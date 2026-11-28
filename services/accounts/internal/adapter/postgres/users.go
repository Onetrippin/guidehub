package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/Onetrippin/guidehub/services/accounts/internal/domain"
	"github.com/Onetrippin/guidehub/services/accounts/internal/usecase"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Users struct{ pool *pgxpool.Pool }

func NewUsers(pool *pgxpool.Pool) *Users { return &Users{pool: pool} }

func (u *Users) Create(ctx context.Context, username, passwordHash string) (domain.User, error) {
	queryCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	var user domain.User
	err := u.pool.QueryRow(queryCtx, `
		INSERT INTO accounts.users (username, password_hash)
		VALUES ($1, $2)
		RETURNING id::text, username, role, created_at`, username, passwordHash).
		Scan(&user.ID, &user.Username, &user.Role, &user.CreatedAt)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" && pgErr.ConstraintName == "users_username_unique" {
			return domain.User{}, usecase.ErrUsernameTaken
		}
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.User{}, fmt.Errorf("insert account returned no row: %w", err)
		}
		return domain.User{}, fmt.Errorf("insert account: %w", err)
	}
	user.CreatedAt = user.CreatedAt.UTC()
	return user, nil
}
