package domain

import "time"

type Session struct {
	Token     string
	User      User
	ExpiresAt time.Time
}

type Principal struct {
	UserID string `json:"user_id"`
	Role   string `json:"role"`
}
