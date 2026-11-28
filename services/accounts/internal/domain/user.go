package domain

import (
	"errors"
	"strings"
	"time"
	"unicode/utf8"
)

var ErrInvalidCredentials = errors.New("invalid credentials")

type User struct {
	ID        string    `json:"id"`
	Username  string    `json:"username"`
	Role      string    `json:"role"`
	CreatedAt time.Time `json:"created_at"`
}

func NormalizeUsername(username string) (string, error) {
	if len(username) < 3 || len(username) > 32 {
		return "", ErrInvalidCredentials
	}
	for _, r := range username {
		if (r < 'A' || r > 'Z') && (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '_' {
			return "", ErrInvalidCredentials
		}
	}
	return strings.ToLower(username), nil
}

func ValidatePassword(password string) error {
	if !utf8.ValidString(password) {
		return ErrInvalidCredentials
	}
	length := utf8.RuneCountInString(password)
	if length < 15 || length > 128 {
		return ErrInvalidCredentials
	}
	return nil
}
