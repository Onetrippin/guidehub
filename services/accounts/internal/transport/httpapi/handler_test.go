package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Onetrippin/guidehub/services/accounts/internal/domain"
	"github.com/Onetrippin/guidehub/services/accounts/internal/usecase"
	"github.com/gin-gonic/gin"
)

func TestHealthz(t *testing.T) {
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, "/healthz", nil)

	NewHandler().ServeHTTP(recorder, request)

	if recorder.Code != http.StatusOK {
		t.Fatalf("GET /healthz status = %d, want %d", recorder.Code, http.StatusOK)
	}
}

type fakeRegistrar struct {
	user     domain.User
	err      error
	retry    time.Duration
	clientIP string
}

func (f *fakeRegistrar) Execute(_ context.Context, clientIP, _, _ string) (domain.User, time.Duration, error) {
	f.clientIP = clientIP
	return f.user, f.retry, f.err
}

func TestRegisterRejectsRoleAndExtraFields(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, body := range []string{
		`{"username":"guest_1","password":"long enough password","role":"admin"}`,
		`{"username":"guest_1","password":"long enough password","extra":true}`,
		`{"Username":"guest_1","password":"long enough password"}`,
	} {
		recorder := httptest.NewRecorder()
		request := httptest.NewRequest(http.MethodPost, "/v1/auth/register", strings.NewReader(body))
		request.Header.Set("Content-Type", "application/json")
		NewHandlerWithRegistrar(&fakeRegistrar{}).ServeHTTP(recorder, request)
		if recorder.Code != http.StatusBadRequest {
			t.Errorf("register %s status = %d, want 400", body, recorder.Code)
		}
		var response ErrorResponse
		if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
			t.Fatal(err)
		}
		if response.Code != "invalid_input" || response.RequestID == "" {
			t.Errorf("response = %#v, want invalid_input and request_id", response)
		}
	}
}

func TestRegisterWithoutDatabaseReturnsDependencyUnavailable(t *testing.T) {
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/v1/auth/register", strings.NewReader(`{"username":"guest_1","password":"long enough password"}`))
	request.Header.Set("Content-Type", "application/json")
	NewHandler().ServeHTTP(recorder, request)
	if recorder.Code != http.StatusServiceUnavailable || !strings.Contains(recorder.Body.String(), `"code":"dependency_unavailable"`) {
		t.Fatalf("status = %d, body = %s; want dependency_unavailable", recorder.Code, recorder.Body.String())
	}
}

func TestRegisterUsesPeerUnlessDirectPeerIsTrustedProxy(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, test := range []struct {
		name       string
		trusted    []string
		remote     string
		realIP     string
		forwarded  string
		wantClient string
	}{
		{name: "untrusted spoof headers", remote: "198.51.100.8:443", realIP: "203.0.113.9", forwarded: "203.0.113.9", wantClient: "198.51.100.8"},
		{name: "trusted ingress uses overwritten real ip", trusted: []string{"172.30.0.10/32"}, remote: "172.30.0.10:8080", realIP: "198.51.100.8", forwarded: "203.0.113.9", wantClient: "198.51.100.8"},
		{name: "different peer cannot spoof", trusted: []string{"172.30.0.10/32"}, remote: "172.30.0.11:8080", realIP: "203.0.113.9", forwarded: "203.0.113.9", wantClient: "172.30.0.11"},
	} {
		t.Run(test.name, func(t *testing.T) {
			registrar := &fakeRegistrar{}
			recorder := httptest.NewRecorder()
			request := httptest.NewRequest(http.MethodPost, "/v1/auth/register", strings.NewReader(`{"username":"guest_1","password":"long enough password"}`))
			request.Header.Set("Content-Type", "application/json")
			request.Header.Set("X-Real-IP", test.realIP)
			request.Header.Set("X-Forwarded-For", test.forwarded)
			request.RemoteAddr = test.remote
			NewHandlerWithTrustedProxies(registrar, nil, test.trusted).ServeHTTP(recorder, request)
			if recorder.Code != http.StatusCreated || registrar.clientIP != test.wantClient {
				t.Fatalf("status = %d, client IP = %q; want 201 and %q", recorder.Code, registrar.clientIP, test.wantClient)
			}
		})
	}
}

func TestRegisterRateLimitHasRetryAfterRoundedUp(t *testing.T) {
	gin.SetMode(gin.TestMode)
	registrar := &fakeRegistrar{err: usecase.ErrRateLimited, retry: 1500 * time.Millisecond}
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/v1/auth/register", strings.NewReader(`{"username":"guest_1","password":"long enough password"}`))
	request.Header.Set("Content-Type", "application/json")
	NewHandlerWithRegistrar(registrar).ServeHTTP(recorder, request)
	if recorder.Code != http.StatusTooManyRequests || recorder.Header().Get("Retry-After") != "2" || !strings.Contains(recorder.Body.String(), `"code":"rate_limited"`) {
		t.Fatalf("status = %d, Retry-After = %q, body = %s", recorder.Code, recorder.Header().Get("Retry-After"), recorder.Body.String())
	}

	registrar.retry = 0
	recorder = httptest.NewRecorder()
	request = httptest.NewRequest(http.MethodPost, "/v1/auth/register", strings.NewReader(`{"username":"guest_1","password":"long enough password"}`))
	request.Header.Set("Content-Type", "application/json")
	NewHandlerWithRegistrar(registrar).ServeHTTP(recorder, request)
	if recorder.Header().Get("Retry-After") != "1" {
		t.Fatalf("Retry-After = %q, want minimum 1", recorder.Header().Get("Retry-After"))
	}
}

func TestRegisterDependencyFailureReturnsServiceUnavailable(t *testing.T) {
	gin.SetMode(gin.TestMode)
	registrar := &fakeRegistrar{err: errors.New("redis unavailable")}
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/v1/auth/register", strings.NewReader(`{"username":"guest_1","password":"long enough password"}`))
	request.Header.Set("Content-Type", "application/json")
	NewHandlerWithRegistrar(registrar).ServeHTTP(recorder, request)
	if recorder.Code != http.StatusServiceUnavailable || !strings.Contains(recorder.Body.String(), `"code":"dependency_unavailable"`) {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
}
