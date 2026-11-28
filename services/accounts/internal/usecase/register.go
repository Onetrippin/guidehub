package usecase

import (
	"context"
	"errors"
	"time"

	"github.com/Onetrippin/guidehub/services/accounts/internal/domain"
)

var ErrUsernameTaken = errors.New("username already exists")
var ErrRateLimited = errors.New("request rate limit exceeded")

func rateLimitResult(limited bool, err error) error {
	if err != nil {
		return err
	}
	if limited {
		return ErrRateLimited
	}
	return nil
}

type UserRepository interface {
	Create(context.Context, string, string) (domain.User, error)
}

type PasswordHasher interface {
	Hash(string) (string, error)
}

type RateLimitWindow struct {
	Name   string
	Key    string
	Limit  int64
	Window time.Duration
}

// RateLimiter is owned by the account use cases; infrastructure provides its implementation.
type RateLimiter interface {
	Check(context.Context, ...RateLimitWindow) (time.Duration, bool, error)
}

type RateLimitPolicy struct {
	Register      RateLimitWindow
	LoginIP       RateLimitWindow
	LoginIdentity RateLimitWindow
}

type Register struct {
	repository UserRepository
	hasher     PasswordHasher
	limiter    RateLimiter
	policy     RateLimitPolicy
}

func NewRegister(repository UserRepository, hasher PasswordHasher) *Register {
	return &Register{repository: repository, hasher: hasher}
}

func NewRateLimitedRegister(repository UserRepository, hasher PasswordHasher, limiter RateLimiter, policy RateLimitPolicy) *Register {
	return &Register{repository: repository, hasher: hasher, limiter: limiter, policy: policy}
}

func (r *Register) Execute(ctx context.Context, clientIP, username, password string) (domain.User, time.Duration, error) {
	normalized, err := domain.NormalizeUsername(username)
	if err != nil {
		return domain.User{}, 0, err
	}
	if err := domain.ValidatePassword(password); err != nil {
		return domain.User{}, 0, err
	}
	if r.limiter != nil {
		window := r.policy.Register
		window.Key = clientIP
		if retryAfter, limited, err := r.limiter.Check(ctx, window); err != nil || limited {
			return domain.User{}, retryAfter, rateLimitResult(limited, err)
		}
	}
	hash, err := r.hasher.Hash(password)
	if err != nil {
		return domain.User{}, 0, err
	}
	user, err := r.repository.Create(ctx, normalized, hash)
	return user, 0, err
}
