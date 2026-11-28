package usecase

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Onetrippin/guidehub/services/accounts/internal/domain"
)

type rateLimiterFunc func(context.Context, ...RateLimitWindow) (time.Duration, bool, error)

func (f rateLimiterFunc) Check(ctx context.Context, windows ...RateLimitWindow) (time.Duration, bool, error) {
	return f(ctx, windows...)
}

type countingHasher struct{ calls int }

func (h *countingHasher) Hash(string) (string, error)       { h.calls++; return "encoded", nil }
func (*countingHasher) Verify(string, string) (bool, error) { return false, nil }

type unusedUserRepository struct{ created bool }

func (r *unusedUserRepository) Create(context.Context, string, string) (domain.User, error) {
	r.created = true
	return domain.User{}, nil
}

type unusedAuthRepository struct{ found bool }

func (r *unusedAuthRepository) FindByUsername(context.Context, string) (domain.User, string, error) {
	r.found = true
	return domain.User{}, "", ErrUserNotFound
}
func (*unusedAuthRepository) CreateSession(context.Context, [32]byte, string, time.Time, time.Time) error {
	return nil
}
func (*unusedAuthRepository) ResolveSession(context.Context, [32]byte) (domain.User, error) {
	return domain.User{}, nil
}
func (*unusedAuthRepository) RevokeSession(context.Context, [32]byte) error { return nil }

func TestRegisterRateLimitPrecedesPasswordHashAndRepository(t *testing.T) {
	hasher := &countingHasher{}
	repository := &unusedUserRepository{}
	register := NewRateLimitedRegister(repository, hasher, rateLimiterFunc(func(_ context.Context, windows ...RateLimitWindow) (time.Duration, bool, error) {
		if len(windows) != 1 || windows[0].Key != "198.51.100.4" {
			t.Fatalf("windows = %#v", windows)
		}
		return 1300 * time.Millisecond, true, nil
	}), RateLimitPolicy{Register: RateLimitWindow{Name: "register", Limit: 1, Window: time.Minute}})

	_, retryAfter, err := register.Execute(context.Background(), "198.51.100.4", "guest_1", "long enough password")
	if !errors.Is(err, ErrRateLimited) || retryAfter != 1300*time.Millisecond || hasher.calls != 0 || repository.created {
		t.Fatalf("retry = %v, err = %v, hash calls = %d, created = %t", retryAfter, err, hasher.calls, repository.created)
	}
}

func TestLoginRateLimitPrecedesAccountLookupAndUsesNormalizedUsername(t *testing.T) {
	hasher := &countingHasher{}
	repository := &unusedAuthRepository{}
	auth := NewRateLimitedAuth(repository, hasher, hasher, rateLimiterFunc(func(_ context.Context, windows ...RateLimitWindow) (time.Duration, bool, error) {
		if len(windows) != 2 || windows[0].Key != "198.51.100.4" || windows[1].Key != "198.51.100.4\x00alice_1" {
			t.Fatalf("windows = %#v", windows)
		}
		return 1500 * time.Millisecond, true, nil
	}), RateLimitPolicy{
		LoginIP:       RateLimitWindow{Name: "login:ip", Limit: 2, Window: time.Minute},
		LoginIdentity: RateLimitWindow{Name: "login:identity", Limit: 1, Window: time.Minute},
	})

	_, retryAfter, err := auth.Login(context.Background(), "198.51.100.4", "ALICE_1", "long enough password")
	if !errors.Is(err, ErrRateLimited) || retryAfter != 1500*time.Millisecond || repository.found || hasher.calls != 0 {
		t.Fatalf("retry = %v, err = %v, looked up = %t, hash calls = %d", retryAfter, err, repository.found, hasher.calls)
	}
}
