//go:build integration

package integration

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Onetrippin/guidehub/services/accounts/internal/adapter/password"
	"github.com/Onetrippin/guidehub/services/accounts/internal/adapter/postgres"
	"github.com/Onetrippin/guidehub/services/accounts/internal/transport/httpapi"
	"github.com/Onetrippin/guidehub/services/accounts/internal/usecase"
	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestRegistrationPersistenceRaceAndRoleRejection(t *testing.T) {
	connectionString := os.Getenv("ACCOUNTS_TEST_DATABASE_URL")
	if connectionString == "" {
		t.Skip("ACCOUNTS_TEST_DATABASE_URL is not set")
	}
	adminConnectionString := os.Getenv("ACCOUNTS_TEST_ADMIN_DATABASE_URL")
	if adminConnectionString == "" {
		t.Skip("ACCOUNTS_TEST_ADMIN_DATABASE_URL is not set")
	}
	gin.SetMode(gin.TestMode)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	pool, err := pgxpool.New(ctx, connectionString)
	if err != nil {
		t.Fatal(err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		t.Fatalf("ping test database: %v", err)
	}
	defer pool.Close()
	inspector, err := pgxpool.New(ctx, adminConnectionString)
	if err != nil {
		t.Fatal(err)
	}
	if err := inspector.Ping(ctx); err != nil {
		inspector.Close()
		t.Fatalf("ping test inspector database: %v", err)
	}
	defer inspector.Close()

	username := fmt.Sprintf("it_%d", time.Now().UnixNano())
	passwordValue := "    a unicode password ЖЖ"
	var success, conflict atomic.Int32
	var wait sync.WaitGroup
	start := make(chan struct{})
	for _, candidate := range []string{strings.ToUpper(username), username} {
		candidate := candidate
		wait.Add(1)
		go func() {
			defer wait.Done()
			<-start
			recorder := registerUsername(pool, candidate, passwordValue)
			if recorder.Code == http.StatusCreated {
				success.Add(1)
			} else if recorder.Code == http.StatusConflict {
				conflict.Add(1)
			} else {
				t.Errorf("register status = %d, body %s", recorder.Code, recorder.Body.String())
			}
		}()
	}
	close(start)
	wait.Wait()
	if success.Load() != 1 || conflict.Load() != 1 {
		t.Fatalf("successes=%d conflicts=%d, want one each", success.Load(), conflict.Load())
	}

	secondUsername := username + "_2"
	secondResponse := registerUsername(pool, secondUsername, passwordValue)
	if secondResponse.Code != http.StatusCreated {
		t.Fatalf("second registration status = %d, body = %s", secondResponse.Code, secondResponse.Body.String())
	}
	var storedHash, secondHash string
	if err := inspector.QueryRow(ctx, `SELECT password_hash FROM accounts.users WHERE username=$1`, username).Scan(&storedHash); err != nil {
		t.Fatal(err)
	}
	if err := inspector.QueryRow(ctx, `SELECT password_hash FROM accounts.users WHERE username=$1`, secondUsername).Scan(&secondHash); err != nil {
		t.Fatal(err)
	}
	parts := strings.Split(storedHash, "$")
	if len(parts) != 6 || parts[1] != "argon2id" || parts[2] != "v=19" || parts[3] != "m=19456,t=2,p=1" {
		t.Fatalf("stored password hash has unexpected PHC parameters: %q", storedHash)
	}
	if storedHash == secondHash || parts[4] == strings.Split(secondHash, "$")[4] {
		t.Fatal("registrations with the same password did not receive unique Argon2id salts")
	}

	pool.Close()
	pool, err = pgxpool.New(ctx, connectionString)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	var count int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM accounts.users WHERE username=$1`, username).Scan(&count); err != nil || count != 1 {
		t.Fatalf("persisted row count = %d, err %v; want 1 after reconnect", count, err)
	}

	roleRequest := httptest.NewRequest(http.MethodPost, "/v1/auth/register", strings.NewReader(fmt.Sprintf(`{"username":%q,"password":%q,"role":"admin"}`, username+"x", passwordValue)))
	roleRequest.Header.Set("Content-Type", "application/json")
	roleResponse := httptest.NewRecorder()
	httpapi.NewHandlerWithRegistrar(usecase.NewRegister(postgres.NewUsers(pool), password.Argon2id{})).ServeHTTP(roleResponse, roleRequest)
	if roleResponse.Code != http.StatusBadRequest || !strings.Contains(roleResponse.Body.String(), `"code":"invalid_input"`) {
		t.Fatalf("role injection status = %d, response = %s", roleResponse.Code, roleResponse.Body.String())
	}
	var role string
	if err := pool.QueryRow(ctx, `SELECT role FROM accounts.users WHERE username=$1`, username).Scan(&role); err != nil || role != "user" {
		t.Fatalf("stored role = %q, err %v; want user", role, err)
	}
	if _, err := pool.Exec(ctx, `UPDATE accounts.users SET role='admin' WHERE username=$1`, username); err == nil {
		t.Fatal("accounts_app unexpectedly changed role")
	}
}

func registerUsername(pool *pgxpool.Pool, username, passwordValue string) *httptest.ResponseRecorder {
	handler := httpapi.NewHandlerWithRegistrar(usecase.NewRegister(postgres.NewUsers(pool), password.Argon2id{}))
	request := httptest.NewRequest(http.MethodPost, "/v1/auth/register", strings.NewReader(fmt.Sprintf(`{"username":%q,"password":%q}`, username, passwordValue)))
	request.Header.Set("Content-Type", "application/json")
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	return recorder
}
