package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/vance1852/enviro-report-hub/internal/clock"
	"github.com/vance1852/enviro-report-hub/internal/domain"
	"github.com/vance1852/enviro-report-hub/internal/repository"
)

type Service struct {
	store repository.Store
	clock clock.Clock
	ttl   time.Duration
}

type LoginResult struct {
	Token     string           `json:"token"`
	ExpiresAt time.Time        `json:"expires_at"`
	User      domain.Principal `json:"user"`
}

func New(store repository.Store, current clock.Clock, ttl time.Duration) *Service {
	return &Service{store: store, clock: current, ttl: ttl}
}

func HashPassword(password string) (string, error) {
	if len(password) < 10 || len(password) > 200 {
		return "", domain.FieldError{Field: "password", Message: "must contain 10 to 200 characters"}
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return "", fmt.Errorf("hash password: %w", err)
	}
	return string(hash), nil
}

func (s *Service) Login(ctx context.Context, username, password string) (LoginResult, error) {
	username = strings.TrimSpace(username)
	if username == "" || password == "" {
		return LoginResult{}, domain.ErrUnauthorized
	}
	user, err := s.store.UserByUsername(ctx, username)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return LoginResult{}, domain.ErrUnauthorized
		}
		return LoginResult{}, fmt.Errorf("load login user: %w", err)
	}
	if !user.Active || bcrypt.CompareHashAndPassword([]byte(user.PasswordHash), []byte(password)) != nil {
		return LoginResult{}, domain.ErrUnauthorized
	}
	token, err := randomToken()
	if err != nil {
		return LoginResult{}, err
	}
	now := s.clock.Now()
	session, err := s.store.CreateSession(ctx, domain.Session{
		UserID:    user.ID,
		TokenHash: hashToken(token),
		ExpiresAt: now.Add(s.ttl),
		CreatedAt: now,
		LastSeen:  now,
	})
	if err != nil {
		return LoginResult{}, fmt.Errorf("create session: %w", err)
	}
	return LoginResult{
		Token:     token,
		ExpiresAt: session.ExpiresAt,
		User:      principal(session, user),
	}, nil
}

func (s *Service) Authenticate(ctx context.Context, token string) (domain.Principal, error) {
	if strings.TrimSpace(token) == "" {
		return domain.Principal{}, domain.ErrUnauthorized
	}
	session, user, err := s.store.SessionByHash(ctx, hashToken(token))
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return domain.Principal{}, domain.ErrUnauthorized
		}
		return domain.Principal{}, fmt.Errorf("load session: %w", err)
	}
	now := s.clock.Now()
	if !session.ActiveAt(now) || !user.Active {
		return domain.Principal{}, domain.ErrUnauthorized
	}
	if now.Sub(session.LastSeen) >= time.Minute {
		if err := s.store.TouchSession(ctx, session.ID, now); err != nil {
			if errors.Is(err, domain.ErrExpired) {
				return domain.Principal{}, domain.ErrUnauthorized
			}
			return domain.Principal{}, fmt.Errorf("touch session: %w", err)
		}
	}
	return principal(session, user), nil
}

func (s *Service) Logout(ctx context.Context, principal domain.Principal) error {
	if principal.SessionID <= 0 || principal.UserID <= 0 {
		return domain.ErrUnauthorized
	}
	if err := s.store.RevokeUserSession(ctx, principal.UserID, s.clock.Now()); err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return nil
		}
		return fmt.Errorf("logout: %w", err)
	}
	return nil
}

func (s *Service) RevokeExpired(ctx context.Context) (int64, error) {
	count, err := s.store.RevokeExpiredSessions(ctx, s.clock.Now())
	if err != nil {
		return 0, fmt.Errorf("revoke expired sessions: %w", err)
	}
	return count, nil
}

func principal(session domain.Session, user domain.User) domain.Principal {
	return domain.Principal{
		SessionID:    session.ID,
		UserID:       user.ID,
		Organization: user.Organization,
		Username:     user.Username,
		DisplayName:  user.DisplayName,
		Role:         user.Role,
	}
}

func randomToken() (string, error) {
	bytes := make([]byte, 32)
	if _, err := rand.Read(bytes); err != nil {
		return "", fmt.Errorf("generate session token: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(bytes), nil
}

func hashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}
