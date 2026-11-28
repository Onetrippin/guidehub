//go:build integration

package redisrate

import (
	"context"
	"fmt"
	"net"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Onetrippin/guidehub/services/accounts/internal/domain"
	"github.com/Onetrippin/guidehub/services/accounts/internal/usecase"
)

func TestRedisLimiterAtomicParallelWindowsTTLAndNormalizedLogin(t *testing.T) {
	redisURL := os.Getenv("ACCOUNTS_TEST_REDIS_URL")
	if redisURL == "" {
		t.Skip("ACCOUNTS_TEST_REDIS_URL is not set")
	}
	limiter, err := New(redisURL)
	if err != nil {
		t.Fatal("create Redis limiter")
	}
	defer limiter.Close()
	ctx := context.Background()
	unique := fmt.Sprintf("test-%d", time.Now().UnixNano())

	const workers = 32
	var allowed atomic.Int32
	var wait sync.WaitGroup
	for i := 0; i < workers; i++ {
		wait.Add(1)
		go func() {
			defer wait.Done()
			_, limited, checkErr := limiter.Check(ctx, usecase.RateLimitWindow{Name: "integration-register-" + unique, Key: "198.51.100.1", Limit: 5, Window: time.Minute})
			if checkErr != nil {
				t.Errorf("concurrent Redis check failed: %v", checkErr)
				return
			}
			if !limited {
				allowed.Add(1)
			}
		}()
	}
	wait.Wait()
	if got := allowed.Load(); got != 5 {
		t.Fatalf("concurrent allowed requests = %d, want exactly 5", got)
	}

	username, err := domain.NormalizeUsername("ALIce_1")
	if err != nil {
		t.Fatal("normalize username")
	}
	var loginAllowed atomic.Int32
	wait = sync.WaitGroup{}
	for i := 0; i < workers; i++ {
		wait.Add(1)
		go func() {
			defer wait.Done()
			_, limited, checkErr := limiter.Check(ctx,
				usecase.RateLimitWindow{Name: "integration-login-ip-" + unique, Key: "198.51.100.2", Limit: 20, Window: time.Minute},
				usecase.RateLimitWindow{Name: "integration-login-user-" + unique, Key: "198.51.100.2\x00" + username, Limit: 3, Window: time.Minute},
			)
			if checkErr != nil {
				t.Errorf("dual Redis check failed: %v", checkErr)
				return
			}
			if !limited {
				loginAllowed.Add(1)
			}
		}()
	}
	wait.Wait()
	if got := loginAllowed.Load(); got != 3 {
		t.Fatalf("login allowed requests = %d, want exactly 3", got)
	}

	ttlWindow := usecase.RateLimitWindow{Name: "integration-ttl-" + unique, Key: "198.51.100.3", Limit: 1, Window: 350 * time.Millisecond}
	if _, limited, checkErr := limiter.Check(ctx, ttlWindow); checkErr != nil || limited {
		t.Fatalf("initial TTL check: limited=%t err=%v", limited, checkErr)
	}
	retryAfter, limited, err := limiter.Check(ctx, ttlWindow)
	if err != nil || !limited || retryAfter <= 0 || retryAfter > ttlWindow.Window {
		t.Fatalf("exhausted TTL check: retry=%v limited=%t err=%v", retryAfter, limited, err)
	}
	time.Sleep(retryAfter + 50*time.Millisecond)
	if _, limited, err := limiter.Check(ctx, ttlWindow); err != nil || limited {
		t.Fatalf("expired TTL check: limited=%t err=%v", limited, err)
	}
}

func TestRedisLimiterFailsClosedWhenRedisIsUnavailable(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal("open temporary listener")
	}
	address := listener.Addr().String()
	if err := listener.Close(); err != nil {
		t.Fatal("close temporary listener")
	}
	limiter, err := New("redis://" + address + "/0")
	if err != nil {
		t.Fatal("create Redis limiter")
	}
	defer limiter.Close()
	start := time.Now()
	_, _, err = limiter.Check(context.Background(), usecase.RateLimitWindow{Name: "integration-unavailable", Key: "198.51.100.4", Limit: 1, Window: time.Minute})
	if err == nil {
		t.Fatal("expected Redis dependency failure")
	}
	if time.Since(start) > 2*time.Second {
		t.Fatalf("Redis failure took too long: %s", time.Since(start))
	}
}
