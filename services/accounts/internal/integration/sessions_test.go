//go:build integration

package integration

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Onetrippin/guidehub/services/accounts/internal/adapter/password"
	"github.com/Onetrippin/guidehub/services/accounts/internal/adapter/postgres"
	"github.com/Onetrippin/guidehub/services/accounts/internal/transport/httpapi"
	"github.com/Onetrippin/guidehub/services/accounts/internal/usecase"
	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgxpool"
)

type alwaysUnavailableRateLimiter struct{}

func (alwaysUnavailableRateLimiter) Check(context.Context, ...usecase.RateLimitWindow) (time.Duration, bool, error) {
	return 0, false, errors.New("Redis unavailable")
}

func TestSessionLifecycleAndResolution(t *testing.T) {
	appURL := os.Getenv("ACCOUNTS_TEST_DATABASE_URL")
	adminURL := os.Getenv("ACCOUNTS_TEST_ADMIN_DATABASE_URL")
	if appURL == "" || adminURL == "" {
		t.Skip("ACCOUNTS_TEST_DATABASE_URL and ACCOUNTS_TEST_ADMIN_DATABASE_URL are required")
	}
	gin.SetMode(gin.TestMode)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	pool, err := pgxpool.New(ctx, appURL)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	inspector, err := pgxpool.New(ctx, adminURL)
	if err != nil {
		t.Fatal(err)
	}
	defer inspector.Close()
	if err := pool.Ping(ctx); err != nil {
		t.Fatal(err)
	}
	if err := inspector.Ping(ctx); err != nil {
		t.Fatal(err)
	}

	username := fmt.Sprintf("session_%d", time.Now().UnixNano())
	secret := "  valid passphrase ЖЖ 123"
	if response := registerUsername(pool, username, secret); response.Code != http.StatusCreated {
		t.Fatalf("registration = %d: %s", response.Code, response.Body.String())
	}
	handler := httpapi.NewHandlerWithDependencies(nil, usecase.NewAuth(postgres.NewSessions(pool), password.Argon2id{}, password.Argon2id{}))

	unknown := authRequest(handler, http.MethodPost, "/v1/auth/login", `{"username":"missing_1","password":"  valid passphrase ЖЖ 123"}`, "")
	wrong := authRequest(handler, http.MethodPost, "/v1/auth/login", fmt.Sprintf(`{"username":%q,"password":%q}`, username, "  invalid passphrase ЖЖ 123"), "")
	if unknown.Code != http.StatusUnauthorized || wrong.Code != http.StatusUnauthorized {
		t.Fatalf("invalid login statuses = %d and %d, want both 401", unknown.Code, wrong.Code)
	}
	if !strings.Contains(unknown.Body.String(), `"code":"invalid_credentials"`) || !strings.Contains(wrong.Body.String(), `"code":"invalid_credentials"`) {
		t.Fatalf("invalid login responses differ: %s / %s", unknown.Body.String(), wrong.Body.String())
	}
	if unknown.Header().Get("Cache-Control") != "no-store" || wrong.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("login responses must set Cache-Control: no-store")
	}

	firstToken := loginToken(t, handler, username, secret)
	secondToken := loginToken(t, handler, username, secret)
	if firstToken == secondToken {
		t.Fatal("separate logins returned the same token")
	}
	for _, token := range []string{firstToken, secondToken} {
		digest := sha256.Sum256([]byte(token))
		var stored []byte
		var expires, created time.Time
		if err := inspector.QueryRow(ctx, `SELECT token_hash, created_at, expires_at FROM accounts.sessions WHERE token_hash=$1`, digest[:]).Scan(&stored, &created, &expires); err != nil {
			t.Fatal(err)
		}
		if hex.EncodeToString(stored) != hex.EncodeToString(digest[:]) || strings.Contains(string(stored), token) {
			t.Fatal("session storage does not contain only the SHA-256 token fingerprint")
		}
		if !expires.Equal(created.Add(24 * time.Hour)) {
			t.Fatalf("session times = created %v expires %v", created, expires)
		}
	}

	profile := authRequest(handler, http.MethodGet, "/v1/users/me", "", firstToken)
	if profile.Code != http.StatusOK || !strings.Contains(profile.Body.String(), `"username":"`+username+`"`) {
		t.Fatalf("profile = %d: %s", profile.Code, profile.Body.String())
	}
	resolved := authRequest(handler, http.MethodPost, "/internal/v1/sessions/resolve", "", secondToken)
	if resolved.Code != http.StatusOK || !strings.Contains(resolved.Body.String(), `"role":"user"`) {
		t.Fatalf("session resolution = %d: %s", resolved.Code, resolved.Body.String())
	}

	logout := authRequest(handler, http.MethodDelete, "/v1/auth/session", "", firstToken)
	logoutAgain := authRequest(handler, http.MethodDelete, "/v1/auth/session", "", firstToken)
	if logout.Code != http.StatusNoContent || logoutAgain.Code != http.StatusNoContent || logout.Body.Len() != 0 || logoutAgain.Body.Len() != 0 {
		t.Fatalf("logout statuses/bodies = %d/%q and %d/%q", logout.Code, logout.Body.String(), logoutAgain.Code, logoutAgain.Body.String())
	}
	if got := authRequest(handler, http.MethodGet, "/v1/users/me", "", firstToken); got.Code != http.StatusUnauthorized {
		t.Fatalf("revoked session profile status = %d, want 401", got.Code)
	}
	if got := authRequest(handler, http.MethodGet, "/v1/users/me", "", secondToken); got.Code != http.StatusOK {
		t.Fatalf("logging out one session invalidated another: %d %s", got.Code, got.Body.String())
	}

	secondDigest := sha256.Sum256([]byte(secondToken))
	if _, err := inspector.Exec(ctx, `UPDATE accounts.sessions
		SET created_at=now()-interval '24 hours 1 second', expires_at=now()-interval '1 second'
		WHERE token_hash=$1`, secondDigest[:]); err != nil {
		t.Fatal(err)
	}
	if got := authRequest(handler, http.MethodGet, "/v1/users/me", "", secondToken); got.Code != http.StatusUnauthorized {
		t.Fatalf("expired session profile status = %d, want 401", got.Code)
	}
	if got := authRequest(handler, http.MethodPost, "/internal/v1/sessions/resolve", "", secondToken); got.Code != http.StatusUnauthorized {
		t.Fatalf("expired session resolution status = %d, want 401", got.Code)
	}
	if got := authRequest(handler, http.MethodDelete, "/v1/auth/session", "", secondToken); got.Code != http.StatusNoContent {
		t.Fatalf("expired session logout status = %d, want 204", got.Code)
	}
}

func TestExistingSessionsRemainAvailableWhenRedisIsUnavailable(t *testing.T) {
	appURL := os.Getenv("ACCOUNTS_TEST_DATABASE_URL")
	if appURL == "" {
		t.Skip("ACCOUNTS_TEST_DATABASE_URL is required")
	}
	gin.SetMode(gin.TestMode)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	pool, err := pgxpool.New(ctx, appURL)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if err := pool.Ping(ctx); err != nil {
		t.Fatal(err)
	}

	username := fmt.Sprintf("redis_down_%d", time.Now().UnixNano())
	secret := "valid passphrase for redis test"
	if response := registerUsername(pool, username, secret); response.Code != http.StatusCreated {
		t.Fatalf("registration = %d: %s", response.Code, response.Body.String())
	}
	legacyHandler := httpapi.NewHandlerWithDependencies(nil, usecase.NewAuth(postgres.NewSessions(pool), password.Argon2id{}, password.Argon2id{}))
	token := loginToken(t, legacyHandler, username, secret)

	limiter := alwaysUnavailableRateLimiter{}
	policy := usecase.RateLimitPolicy{
		Register:      usecase.RateLimitWindow{Name: "register", Limit: 5, Window: time.Hour},
		LoginIP:       usecase.RateLimitWindow{Name: "login:ip", Limit: 30, Window: 15 * time.Minute},
		LoginIdentity: usecase.RateLimitWindow{Name: "login:identity", Limit: 5, Window: 15 * time.Minute},
	}
	auth := usecase.NewRateLimitedAuth(postgres.NewSessions(pool), password.Argon2id{}, password.Argon2id{}, limiter, policy)
	handler := httpapi.NewHandlerWithDependencies(nil, auth)

	login := authRequest(handler, http.MethodPost, "/v1/auth/login", fmt.Sprintf(`{"username":%q,"password":%q}`, username, secret), "")
	if login.Code != http.StatusServiceUnavailable || !strings.Contains(login.Body.String(), `"code":"dependency_unavailable"`) {
		t.Fatalf("login with unavailable Redis = %d: %s", login.Code, login.Body.String())
	}
	if profile := authRequest(handler, http.MethodGet, "/v1/users/me", "", token); profile.Code != http.StatusOK {
		t.Fatalf("profile with unavailable Redis = %d: %s", profile.Code, profile.Body.String())
	}
	if resolved := authRequest(handler, http.MethodPost, "/internal/v1/sessions/resolve", "", token); resolved.Code != http.StatusOK {
		t.Fatalf("session resolution with unavailable Redis = %d: %s", resolved.Code, resolved.Body.String())
	}
	if logout := authRequest(handler, http.MethodDelete, "/v1/auth/session", "", token); logout.Code != http.StatusNoContent {
		t.Fatalf("logout with unavailable Redis = %d: %s", logout.Code, logout.Body.String())
	}
}

func loginToken(t *testing.T, handler http.Handler, username, secret string) string {
	t.Helper()
	response := authRequest(handler, http.MethodPost, "/v1/auth/login", fmt.Sprintf(`{"username":%q,"password":%q}`, username, secret), "")
	if response.Code != http.StatusOK || response.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("login = %d: %s", response.Code, response.Body.String())
	}
	var body struct {
		Token string `json:"access_token"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil || body.Token == "" {
		t.Fatalf("login token response = %s, err %v", response.Body.String(), err)
	}
	return body.Token
}

func authRequest(handler http.Handler, method, path, body, token string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(method, path, strings.NewReader(body))
	if method == http.MethodPost && path == "/v1/auth/login" {
		request.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	}
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	return recorder
}
