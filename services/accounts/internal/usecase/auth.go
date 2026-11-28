package usecase

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"time"

	"github.com/Onetrippin/guidehub/services/accounts/internal/domain"
)

var (
	ErrInvalidCredentials = errors.New("invalid credentials")
	ErrInvalidBearer      = errors.New("invalid bearer token")
	ErrUserNotFound       = errors.New("user not found")
)

const sessionLifetime = 24 * time.Hour
const loginDeadline = 4 * time.Second

type AuthRepository interface {
	FindByUsername(context.Context, string) (domain.User, string, error)
	CreateSession(context.Context, [32]byte, string, time.Time, time.Time) error
	ResolveSession(context.Context, [32]byte) (domain.User, error)
	RevokeSession(context.Context, [32]byte) error
}

type PasswordVerifier interface {
	Verify(string, string) (bool, error)
}

type Auth struct {
	repository AuthRepository
	hasher     PasswordHasher
	verifier   PasswordVerifier
	clock      func() time.Time
	limiter    RateLimiter
	policy     RateLimitPolicy
}

func NewAuth(repository AuthRepository, hasher PasswordHasher, verifier PasswordVerifier) *Auth {
	return &Auth{repository: repository, hasher: hasher, verifier: verifier, clock: time.Now}
}

func NewRateLimitedAuth(repository AuthRepository, hasher PasswordHasher, verifier PasswordVerifier, limiter RateLimiter, policy RateLimitPolicy) *Auth {
	return &Auth{repository: repository, hasher: hasher, verifier: verifier, clock: time.Now, limiter: limiter, policy: policy}
}

func (a *Auth) Login(ctx context.Context, clientIP, username, secret string) (domain.Session, time.Duration, error) {
	ctx, cancel := context.WithTimeout(ctx, loginDeadline)
	defer cancel()
	normalized, err := domain.NormalizeUsername(username)
	if err != nil || domain.ValidatePassword(secret) != nil {
		return domain.Session{}, 0, domain.ErrInvalidCredentials
	}
	if a.limiter != nil {
		ipWindow := a.policy.LoginIP
		ipWindow.Key = clientIP
		identityWindow := a.policy.LoginIdentity
		identityWindow.Key = clientIP + "\x00" + normalized
		if retryAfter, limited, err := a.limiter.Check(ctx, ipWindow, identityWindow); err != nil || limited {
			return domain.Session{}, retryAfter, rateLimitResult(limited, err)
		}
	}
	user, encoded, err := a.repository.FindByUsername(ctx, normalized)
	if err != nil {
		if !errors.Is(err, ErrUserNotFound) {
			return domain.Session{}, 0, fmt.Errorf("find account for login: %w", err)
		}
		// Hash unknown-user attempts with the same Argon2id parameters as real accounts.
		if _, hashErr := a.hasher.Hash(secret); hashErr != nil {
			return domain.Session{}, 0, fmt.Errorf("equalize unknown account login: %w", hashErr)
		}
		return domain.Session{}, 0, ErrInvalidCredentials
	}
	valid, err := a.verifier.Verify(secret, encoded)
	if err != nil {
		return domain.Session{}, 0, fmt.Errorf("verify account password: %w", err)
	}
	if !valid {
		return domain.Session{}, 0, ErrInvalidCredentials
	}
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return domain.Session{}, 0, fmt.Errorf("generate bearer token: %w", err)
	}
	token := base64.RawURLEncoding.EncodeToString(raw)
	fingerprint := sha256.Sum256([]byte(token))
	created := a.clock().UTC()
	expires := created.Add(sessionLifetime)
	if err := a.repository.CreateSession(ctx, fingerprint, user.ID, created, expires); err != nil {
		return domain.Session{}, 0, fmt.Errorf("create account session: %w", err)
	}
	return domain.Session{Token: token, User: user, ExpiresAt: expires}, 0, nil
}

func (a *Auth) Resolve(ctx context.Context, token string) (domain.User, error) {
	fingerprint, err := tokenFingerprint(token)
	if err != nil {
		return domain.User{}, err
	}
	user, err := a.repository.ResolveSession(ctx, fingerprint)
	if err != nil {
		return domain.User{}, err
	}
	return user, nil
}

func (a *Auth) Logout(ctx context.Context, token string) error {
	fingerprint, err := tokenFingerprint(token)
	if err != nil {
		return err
	}
	return a.repository.RevokeSession(ctx, fingerprint)
}

func tokenFingerprint(token string) ([32]byte, error) {
	var zero [32]byte
	raw, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil || len(raw) != 32 || base64.RawURLEncoding.EncodeToString(raw) != token {
		return zero, ErrInvalidBearer
	}
	return sha256.Sum256([]byte(token)), nil
}

func ValidateBearerToken(token string) error {
	_, err := tokenFingerprint(token)
	return err
}
