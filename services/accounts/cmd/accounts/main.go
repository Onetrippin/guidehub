package main

import (
	"context"
	"errors"
	"log"
	"net/netip"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/Onetrippin/guidehub/services/accounts/internal/adapter/password"
	"github.com/Onetrippin/guidehub/services/accounts/internal/adapter/postgres"
	"github.com/Onetrippin/guidehub/services/accounts/internal/adapter/redisrate"
	"github.com/Onetrippin/guidehub/services/accounts/internal/transport/httpapi"
	"github.com/Onetrippin/guidehub/services/accounts/internal/usecase"
	"github.com/jackc/pgx/v5/pgxpool"
)

var errInvalidRateLimitConfiguration = errors.New("invalid account rate limit configuration")

func main() {
	var registrar httpapi.Registrar
	var authenticator httpapi.Authenticator
	limiter, err := redisrate.New(os.Getenv("REDIS_URL"))
	if err != nil {
		log.Printf("accounts rate limit dependency unavailable")
		limiter = nil
	}
	var rateLimiter usecase.RateLimiter = redisrate.Unavailable{}
	if limiter != nil {
		defer func() {
			if err := limiter.Close(); err != nil {
				log.Printf("accounts Redis client close failed")
			}
		}()
		rateLimiter = limiter
	}
	policy, policyErr := rateLimitPolicyFromEnv()
	if policyErr != nil {
		log.Printf("accounts rate limit configuration unavailable")
		rateLimiter = redisrate.Unavailable{}
	}
	trustedProxyCIDRs, trustedProxyErr := trustedProxyCIDRsFromEnv()
	if trustedProxyErr != nil {
		log.Printf("accounts trusted proxy configuration unavailable")
		rateLimiter = redisrate.Unavailable{}
	}
	if databaseURL := os.Getenv("DATABASE_URL"); databaseURL != "" {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		pool, err := pgxpool.New(ctx, databaseURL)
		cancel()
		if err != nil {
			log.Printf("accounts database configuration unavailable")
		} else {
			defer pool.Close()
			users := postgres.NewUsers(pool)
			registrar = usecase.NewRateLimitedRegister(users, password.Argon2id{}, rateLimiter, policy)
			authenticator = usecase.NewRateLimitedAuth(postgres.NewSessions(pool), password.Argon2id{}, password.Argon2id{}, rateLimiter, policy)
			if err := httpapi.NewHandlerWithTrustedProxies(registrar, authenticator, trustedProxyCIDRs).Run(":8081"); err != nil {
				log.Fatal(err)
			}
			return
		}
	}
	if err := httpapi.NewHandlerWithTrustedProxies(registrar, authenticator, trustedProxyCIDRs).Run(":8081"); err != nil {
		log.Fatal(err)
	}
}

func rateLimitPolicyFromEnv() (usecase.RateLimitPolicy, error) {
	registerLimit, err := positiveIntEnv("ACCOUNTS_RATE_LIMIT_REGISTER_LIMIT", 5)
	if err != nil {
		return usecase.RateLimitPolicy{}, err
	}
	registerWindow, err := positiveDurationEnv("ACCOUNTS_RATE_LIMIT_REGISTER_WINDOW", time.Hour)
	if err != nil {
		return usecase.RateLimitPolicy{}, err
	}
	loginIPLimit, err := positiveIntEnv("ACCOUNTS_RATE_LIMIT_LOGIN_IP_LIMIT", 30)
	if err != nil {
		return usecase.RateLimitPolicy{}, err
	}
	loginIPWindow, err := positiveDurationEnv("ACCOUNTS_RATE_LIMIT_LOGIN_IP_WINDOW", 15*time.Minute)
	if err != nil {
		return usecase.RateLimitPolicy{}, err
	}
	loginIdentityLimit, err := positiveIntEnv("ACCOUNTS_RATE_LIMIT_LOGIN_IDENTITY_LIMIT", 5)
	if err != nil {
		return usecase.RateLimitPolicy{}, err
	}
	loginIdentityWindow, err := positiveDurationEnv("ACCOUNTS_RATE_LIMIT_LOGIN_IDENTITY_WINDOW", 15*time.Minute)
	if err != nil {
		return usecase.RateLimitPolicy{}, err
	}
	return usecase.RateLimitPolicy{
		Register:      usecase.RateLimitWindow{Name: "register", Limit: registerLimit, Window: registerWindow},
		LoginIP:       usecase.RateLimitWindow{Name: "login:ip", Limit: loginIPLimit, Window: loginIPWindow},
		LoginIdentity: usecase.RateLimitWindow{Name: "login:identity", Limit: loginIdentityLimit, Window: loginIdentityWindow},
	}, nil
}

func positiveIntEnv(name string, fallback int64) (int64, error) {
	value := os.Getenv(name)
	if value == "" {
		return fallback, nil
	}
	parsed, err := strconv.ParseInt(value, 10, 64)
	if err != nil || parsed < 1 {
		return 0, errInvalidRateLimitConfiguration
	}
	return parsed, nil
}

func positiveDurationEnv(name string, fallback time.Duration) (time.Duration, error) {
	value := os.Getenv(name)
	if value == "" {
		return fallback, nil
	}
	parsed, err := time.ParseDuration(value)
	if err != nil || parsed <= 0 {
		return 0, errInvalidRateLimitConfiguration
	}
	return parsed, nil
}

func trustedProxyCIDRsFromEnv() ([]string, error) {
	value := os.Getenv("TRUSTED_PROXY_CIDRS")
	if value == "" {
		return nil, nil
	}
	parts := strings.Split(value, ",")
	for _, part := range parts {
		if _, err := netip.ParsePrefix(strings.TrimSpace(part)); err != nil {
			return nil, errInvalidRateLimitConfiguration
		}
	}
	return parts, nil
}
