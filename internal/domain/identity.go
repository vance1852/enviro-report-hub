package domain

import (
	"strings"
	"time"
)

type Role string

const (
	RoleReporter   Role = "reporter"
	RoleInspector  Role = "inspector"
	RoleSupervisor Role = "supervisor"
)

func (r Role) Valid() bool {
	switch r {
	case RoleReporter, RoleInspector, RoleSupervisor:
		return true
	default:
		return false
	}
}

type Organization struct {
	ID        int64     `json:"id"`
	Name      string    `json:"name"`
	Code      string    `json:"code"`
	CreatedAt time.Time `json:"created_at"`
}

type User struct {
	ID           int64     `json:"id"`
	Organization int64     `json:"organization_id"`
	Username     string    `json:"username"`
	DisplayName  string    `json:"display_name"`
	PasswordHash string    `json:"-"`
	Role         Role      `json:"role"`
	Active       bool      `json:"active"`
	CreatedAt    time.Time `json:"created_at"`
	UpdatedAt    time.Time `json:"updated_at"`
}

func (u User) Validate() error {
	if u.Organization <= 0 {
		return FieldError{Field: "organization_id", Message: "must be positive"}
	}
	if strings.TrimSpace(u.Username) == "" {
		return FieldError{Field: "username", Message: "is required"}
	}
	if strings.TrimSpace(u.DisplayName) == "" {
		return FieldError{Field: "display_name", Message: "is required"}
	}
	if !u.Role.Valid() {
		return FieldError{Field: "role", Message: "is not supported"}
	}
	return nil
}

type Session struct {
	ID        int64      `json:"id"`
	UserID    int64      `json:"user_id"`
	TokenHash string     `json:"-"`
	ExpiresAt time.Time  `json:"expires_at"`
	RevokedAt *time.Time `json:"revoked_at,omitempty"`
	CreatedAt time.Time  `json:"created_at"`
	LastSeen  time.Time  `json:"last_seen_at"`
}

func (s Session) ActiveAt(now time.Time) bool {
	return s.RevokedAt == nil && now.Before(s.ExpiresAt)
}

type Principal struct {
	SessionID    int64  `json:"session_id"`
	UserID       int64  `json:"user_id"`
	Organization int64  `json:"organization_id"`
	Username     string `json:"username"`
	DisplayName  string `json:"display_name"`
	Role         Role   `json:"role"`
}

func (p Principal) Require(roles ...Role) error {
	for _, role := range roles {
		if p.Role == role {
			return nil
		}
	}
	return ErrForbidden
}
