package httpapi

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"time"

	"github.com/Onetrippin/guidehub/services/accounts/internal/domain"
	"github.com/Onetrippin/guidehub/services/accounts/internal/usecase"
	"github.com/gin-gonic/gin"
)

type Registrar interface {
	Execute(context.Context, string, string, string) (domain.User, time.Duration, error)
}

type Authenticator interface {
	Login(context.Context, string, string, string) (domain.Session, time.Duration, error)
	Resolve(context.Context, string) (domain.User, error)
	Logout(context.Context, string) error
}

type ErrorResponse struct {
	Code      string `json:"code"`
	RequestID string `json:"request_id"`
}

type credentials struct {
	Username string
	Password string
}

// NewHandler builds the accounts HTTP adapter, retaining the health endpoint for callers without dependencies.
func NewHandler() *gin.Engine { return NewHandlerWithDependencies(nil, nil) }

func NewHandlerWithRegistrar(registrar Registrar) *gin.Engine {
	return NewHandlerWithDependencies(registrar, nil)
}

func NewHandlerWithDependencies(registrar Registrar, authenticator Authenticator) *gin.Engine {
	return NewHandlerWithTrustedProxies(registrar, authenticator, nil)
}

// NewHandlerWithTrustedProxies trusts X-Real-IP only when the direct peer matches one of these CIDRs.
func NewHandlerWithTrustedProxies(registrar Registrar, authenticator Authenticator, trustedProxyCIDRs []string) *gin.Engine {
	trustedProxies := make([]netip.Prefix, 0, len(trustedProxyCIDRs))
	for _, cidr := range trustedProxyCIDRs {
		if prefix, err := netip.ParsePrefix(strings.TrimSpace(cidr)); err == nil {
			trustedProxies = append(trustedProxies, prefix.Masked())
		}
	}
	router := gin.New()
	_ = router.SetTrustedProxies(nil)
	router.Use(requestID())
	router.GET("/healthz", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"status": "ok"})
	})
	router.POST("/v1/auth/register", register(registrar, trustedProxies))
	router.POST("/v1/auth/login", login(authenticator, trustedProxies))
	router.DELETE("/v1/auth/session", logout(authenticator))
	router.GET("/v1/users/me", currentUser(authenticator))
	router.POST("/internal/v1/sessions/resolve", resolveSession(authenticator))
	return router
}

func register(registrar Registrar, trustedProxies []netip.Prefix) gin.HandlerFunc {
	return func(c *gin.Context) {
		mediaType, _, mediaErr := mime.ParseMediaType(c.GetHeader("Content-Type"))
		if mediaErr != nil || mediaType != "application/json" {
			writeError(c, http.StatusBadRequest, "invalid_input")
			return
		}
		body, err := io.ReadAll(http.MaxBytesReader(c.Writer, c.Request.Body, 1<<20))
		if err != nil {
			writeError(c, http.StatusBadRequest, "invalid_input")
			return
		}
		input, ok := decodeCredentials(body)
		if !ok {
			writeError(c, http.StatusBadRequest, "invalid_input")
			return
		}
		if registrar == nil {
			writeError(c, http.StatusServiceUnavailable, "dependency_unavailable")
			return
		}
		user, retryAfter, err := registrar.Execute(c.Request.Context(), requestClientIP(c.Request, trustedProxies), input.Username, input.Password)
		switch {
		case errors.Is(err, usecase.ErrRateLimited):
			writeRateLimited(c, retryAfter)
		case errors.Is(err, usecase.ErrUsernameTaken):
			writeError(c, http.StatusConflict, "username_taken")
		case errors.Is(err, domain.ErrInvalidCredentials):
			writeError(c, http.StatusBadRequest, "invalid_input")
		case err != nil:
			writeError(c, http.StatusServiceUnavailable, "dependency_unavailable")
		default:
			c.JSON(http.StatusCreated, user)
		}
	}
}

func login(authenticator Authenticator, trustedProxies []netip.Prefix) gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Header("Cache-Control", "no-store")
		input, ok := readCredentials(c)
		if !ok {
			writeError(c, http.StatusBadRequest, "invalid_input")
			return
		}
		if _, err := domain.NormalizeUsername(input.Username); err != nil || domain.ValidatePassword(input.Password) != nil {
			writeError(c, http.StatusBadRequest, "invalid_input")
			return
		}
		if authenticator == nil {
			writeError(c, http.StatusServiceUnavailable, "dependency_unavailable")
			return
		}
		session, retryAfter, err := authenticator.Login(c.Request.Context(), requestClientIP(c.Request, trustedProxies), input.Username, input.Password)
		switch {
		case errors.Is(err, usecase.ErrRateLimited):
			writeRateLimited(c, retryAfter)
		case errors.Is(err, usecase.ErrInvalidCredentials):
			writeError(c, http.StatusUnauthorized, "invalid_credentials")
		case err != nil:
			writeError(c, http.StatusServiceUnavailable, "dependency_unavailable")
		default:
			c.JSON(http.StatusOK, gin.H{"access_token": session.Token, "token_type": "Bearer", "expires_at": session.ExpiresAt})
		}
	}
}

func writeRateLimited(c *gin.Context, retryAfter time.Duration) {
	seconds := int64(retryAfter / time.Second)
	if retryAfter%time.Second != 0 {
		seconds++
	}
	if seconds < 1 {
		seconds = 1
	}
	c.Header("Retry-After", strconv.FormatInt(seconds, 10))
	writeError(c, http.StatusTooManyRequests, "rate_limited")
}

func requestClientIP(request *http.Request, trustedProxies []netip.Prefix) string {
	peer := remoteIP(request.RemoteAddr)
	for _, prefix := range trustedProxies {
		if prefix.Contains(peer) {
			if forwarded, err := netip.ParseAddr(strings.TrimSpace(request.Header.Get("X-Real-IP"))); err == nil {
				return forwarded.Unmap().String()
			}
			break
		}
	}
	return peer.String()
}

func remoteIP(remoteAddr string) netip.Addr {
	if host, _, err := net.SplitHostPort(remoteAddr); err == nil {
		if address, parseErr := netip.ParseAddr(host); parseErr == nil {
			return address.Unmap()
		}
	}
	if address, err := netip.ParseAddr(remoteAddr); err == nil {
		return address.Unmap()
	}
	return netip.IPv4Unspecified()
}

func logout(authenticator Authenticator) gin.HandlerFunc {
	return func(c *gin.Context) {
		token, ok := bearerToken(c.GetHeader("Authorization"))
		if !ok || usecase.ValidateBearerToken(token) != nil {
			writeError(c, http.StatusUnauthorized, "unauthenticated")
			return
		}
		if authenticator == nil {
			writeError(c, http.StatusServiceUnavailable, "dependency_unavailable")
			return
		}
		if err := authenticator.Logout(c.Request.Context(), token); err != nil {
			if errors.Is(err, usecase.ErrInvalidBearer) {
				writeError(c, http.StatusUnauthorized, "unauthenticated")
				return
			}
			writeError(c, http.StatusServiceUnavailable, "dependency_unavailable")
			return
		}
		c.Status(http.StatusNoContent)
	}
}

func currentUser(authenticator Authenticator) gin.HandlerFunc {
	return func(c *gin.Context) {
		resolve(c, authenticator, false)
	}
}

func resolveSession(authenticator Authenticator) gin.HandlerFunc {
	return func(c *gin.Context) {
		resolve(c, authenticator, true)
	}
}

func resolve(c *gin.Context, authenticator Authenticator, internal bool) {
	token, ok := bearerToken(c.GetHeader("Authorization"))
	if !ok || usecase.ValidateBearerToken(token) != nil {
		writeError(c, http.StatusUnauthorized, "unauthenticated")
		return
	}
	if authenticator == nil {
		writeError(c, http.StatusServiceUnavailable, "dependency_unavailable")
		return
	}
	user, err := authenticator.Resolve(c.Request.Context(), token)
	if errors.Is(err, usecase.ErrInvalidCredentials) || errors.Is(err, usecase.ErrInvalidBearer) {
		writeError(c, http.StatusUnauthorized, "unauthenticated")
		return
	}
	if err != nil {
		writeError(c, http.StatusServiceUnavailable, "dependency_unavailable")
		return
	}
	if internal {
		c.JSON(http.StatusOK, domain.Principal{UserID: user.ID, Role: user.Role})
		return
	}
	c.JSON(http.StatusOK, user)
}

func bearerToken(header string) (string, bool) {
	parts := strings.Split(header, " ")
	if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") || parts[1] == "" {
		return "", false
	}
	return parts[1], true
}

func readCredentials(c *gin.Context) (credentials, bool) {
	mediaType, _, mediaErr := mime.ParseMediaType(c.GetHeader("Content-Type"))
	if mediaErr != nil || mediaType != "application/json" {
		return credentials{}, false
	}
	body, err := io.ReadAll(http.MaxBytesReader(c.Writer, c.Request.Body, 1<<20))
	if err != nil {
		return credentials{}, false
	}
	return decodeCredentials(body)
}

func decodeCredentials(body []byte) (credentials, bool) {
	decoder := json.NewDecoder(bytes.NewReader(body))
	token, err := decoder.Token()
	if err != nil || token != json.Delim('{') {
		return credentials{}, false
	}
	fields := make(map[string]json.RawMessage, 2)
	for decoder.More() {
		keyToken, err := decoder.Token()
		key, ok := keyToken.(string)
		if err != nil || !ok || (key != "username" && key != "password") {
			return credentials{}, false
		}
		if _, exists := fields[key]; exists {
			return credentials{}, false
		}
		var value json.RawMessage
		if err := decoder.Decode(&value); err != nil {
			return credentials{}, false
		}
		fields[key] = value
	}
	end, err := decoder.Token()
	if err != nil || end != json.Delim('}') || len(fields) != 2 {
		return credentials{}, false
	}
	if err := decoder.Decode(new(any)); !errors.Is(err, io.EOF) {
		return credentials{}, false
	}
	var input credentials
	if json.Unmarshal(fields["username"], &input.Username) != nil || json.Unmarshal(fields["password"], &input.Password) != nil {
		return credentials{}, false
	}
	return input, true
}

func requestID() gin.HandlerFunc {
	return func(c *gin.Context) {
		var id [16]byte
		if _, err := rand.Read(id[:]); err != nil {
			http.Error(c.Writer, "request id unavailable", http.StatusInternalServerError)
			c.Abort()
			return
		}
		id[6] = (id[6] & 0x0f) | 0x40
		id[8] = (id[8] & 0x3f) | 0x80
		requestID := hex.EncodeToString(id[0:4]) + "-" + hex.EncodeToString(id[4:6]) + "-" + hex.EncodeToString(id[6:8]) + "-" + hex.EncodeToString(id[8:10]) + "-" + hex.EncodeToString(id[10:16])
		c.Set("request_id", requestID)
		c.Header("X-Request-ID", requestID)
		c.Next()
	}
}

func writeError(c *gin.Context, status int, code string) {
	requestID, _ := c.Get("request_id")
	c.JSON(status, ErrorResponse{Code: code, RequestID: requestID.(string)})
}
