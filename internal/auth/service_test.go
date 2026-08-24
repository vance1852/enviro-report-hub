package auth

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/vance1852/enviro-report-hub/internal/clock"
	"github.com/vance1852/enviro-report-hub/internal/domain"
	"github.com/vance1852/enviro-report-hub/internal/storage/sqlite"
)

type authFixture struct {
	service *Service
	clock   *clock.Fixed
	store   *sqlite.Store
	user    domain.User
}

func newAuthFixture(t *testing.T) authFixture {
	t.Helper()
	ctx := context.Background()
	store, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "auth.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	now := time.Date(2026, 8, 24, 9, 30, 0, 0, time.UTC)
	current := &clock.Fixed{Value: now}
	org, err := store.CreateOrganization(ctx, domain.Organization{Name: "Environmental Office", Code: "ENV", CreatedAt: now})
	if err != nil {
		t.Fatalf("create organization: %v", err)
	}
	hash, err := HashPassword("correct-horse-battery")
	if err != nil {
		t.Fatalf("hash password: %v", err)
	}
	user, err := store.CreateUser(ctx, domain.User{Organization: org.ID, Username: "case.worker", DisplayName: "Case Worker",
		PasswordHash: hash, Role: domain.RoleInspector, Active: true, CreatedAt: now, UpdatedAt: now})
	if err != nil {
		t.Fatalf("create user: %v", err)
	}
	return authFixture{service: New(store, current, 2*time.Hour), clock: current, store: store, user: user}
}

func TestHashPasswordValidatesLengthAndProducesBcryptHash(t *testing.T) {
	t.Parallel()
	if _, err := HashPassword("short"); !errors.Is(err, domain.ErrInvalid) {
		t.Fatalf("short password error = %v", err)
	}
	long := make([]byte, 201)
	if _, err := HashPassword(string(long)); !errors.Is(err, domain.ErrInvalid) {
		t.Fatalf("long password error = %v", err)
	}
	hash, err := HashPassword("a-valid-password")
	if err != nil {
		t.Fatalf("valid password: %v", err)
	}
	if hash == "a-valid-password" || len(hash) < 40 {
		t.Fatalf("password was not securely hashed: %q", hash)
	}
}

func TestLoginAuthenticateAndLogoutLifecycle(t *testing.T) {
	t.Parallel()
	f := newAuthFixture(t)
	ctx := context.Background()
	result, err := f.service.Login(ctx, "case.worker", "correct-horse-battery")
	if err != nil {
		t.Fatalf("login: %v", err)
	}
	if result.Token == "" || len(result.Token) < 40 {
		t.Fatalf("token is unexpectedly short: %q", result.Token)
	}
	if !result.ExpiresAt.Equal(f.clock.Now().Add(2 * time.Hour)) {
		t.Fatalf("expiry = %s", result.ExpiresAt)
	}
	if result.User.UserID != f.user.ID || result.User.Role != domain.RoleInspector || result.User.SessionID == 0 {
		t.Fatalf("principal mismatch: %#v", result.User)
	}
	principal, err := f.service.Authenticate(ctx, result.Token)
	if err != nil {
		t.Fatalf("authenticate: %v", err)
	}
	if principal != result.User {
		t.Fatalf("authenticated principal = %#v, want %#v", principal, result.User)
	}
	if err := f.service.Logout(ctx, principal); err != nil {
		t.Fatalf("logout: %v", err)
	}
	if _, err := f.service.Authenticate(ctx, result.Token); !errors.Is(err, domain.ErrUnauthorized) {
		t.Fatalf("revoked token error = %v", err)
	}
	if err := f.service.Logout(ctx, principal); err != nil {
		t.Fatalf("repeated logout should be idempotent: %v", err)
	}
}

func TestLoginRejectsUnknownWrongPasswordAndBlankCredentials(t *testing.T) {
	t.Parallel()
	f := newAuthFixture(t)
	tests := []struct {
		name     string
		username string
		password string
	}{
		{"unknown", "missing", "correct-horse-battery"},
		{"wrong password", "case.worker", "incorrect-password"},
		{"blank username", "", "correct-horse-battery"},
		{"blank password", "case.worker", ""},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			result, err := f.service.Login(context.Background(), test.username, test.password)
			if !errors.Is(err, domain.ErrUnauthorized) {
				t.Fatalf("error = %v", err)
			}
			if result.Token != "" {
				t.Fatalf("failed login returned token: %#v", result)
			}
		})
	}
}

func TestExpiredTokenCannotAuthenticate(t *testing.T) {
	t.Parallel()
	f := newAuthFixture(t)
	result, err := f.service.Login(context.Background(), "case.worker", "correct-horse-battery")
	if err != nil {
		t.Fatalf("login: %v", err)
	}
	f.clock.Advance(2 * time.Hour)
	if _, err := f.service.Authenticate(context.Background(), result.Token); !errors.Is(err, domain.ErrUnauthorized) {
		t.Fatalf("at-expiry authentication error = %v", err)
	}
	count, err := f.service.RevokeExpired(context.Background())
	if err != nil {
		t.Fatalf("revoke expired: %v", err)
	}
	if count != 1 {
		t.Fatalf("revoked count = %d, want 1", count)
	}
}

func TestAuthenticateTouchesLongLivedSessionButNotEveryRequest(t *testing.T) {
	t.Parallel()
	f := newAuthFixture(t)
	result, err := f.service.Login(context.Background(), "case.worker", "correct-horse-battery")
	if err != nil {
		t.Fatalf("login: %v", err)
	}
	session, _, err := f.store.SessionByHash(context.Background(), hashToken(result.Token))
	if err != nil {
		t.Fatalf("load initial session: %v", err)
	}
	initial := session.LastSeen
	f.clock.Advance(30 * time.Second)
	if _, err := f.service.Authenticate(context.Background(), result.Token); err != nil {
		t.Fatalf("authenticate after 30 seconds: %v", err)
	}
	session, _, _ = f.store.SessionByHash(context.Background(), hashToken(result.Token))
	if !session.LastSeen.Equal(initial) {
		t.Fatalf("session was touched too early: %s", session.LastSeen)
	}
	f.clock.Advance(31 * time.Second)
	if _, err := f.service.Authenticate(context.Background(), result.Token); err != nil {
		t.Fatalf("authenticate after 61 seconds: %v", err)
	}
	session, _, _ = f.store.SessionByHash(context.Background(), hashToken(result.Token))
	if !session.LastSeen.Equal(f.clock.Now()) {
		t.Fatalf("last seen = %s, want %s", session.LastSeen, f.clock.Now())
	}
}

func TestRawSessionTokenIsNeverStored(t *testing.T) {
	t.Parallel()
	f := newAuthFixture(t)
	result, err := f.service.Login(context.Background(), "case.worker", "correct-horse-battery")
	if err != nil {
		t.Fatalf("login: %v", err)
	}
	if _, _, err := f.store.SessionByHash(context.Background(), result.Token); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("raw token unexpectedly found in storage: %v", err)
	}
	if _, _, err := f.store.SessionByHash(context.Background(), hashToken(result.Token)); err != nil {
		t.Fatalf("hashed token missing: %v", err)
	}
}

func TestInactiveUserCannotLoginOrReuseSession(t *testing.T) {
	t.Parallel()
	f := newAuthFixture(t)
	result, err := f.service.Login(context.Background(), "case.worker", "correct-horse-battery")
	if err != nil {
		t.Fatalf("login: %v", err)
	}
	if err := f.store.SetUserActive(context.Background(), f.user.ID, false, f.clock.Now()); err != nil {
		t.Fatalf("deactivate user: %v", err)
	}
	if _, err := f.service.Authenticate(context.Background(), result.Token); !errors.Is(err, domain.ErrUnauthorized) {
		t.Fatalf("inactive authentication error = %v", err)
	}
	if _, err := f.service.Login(context.Background(), "case.worker", "correct-horse-battery"); !errors.Is(err, domain.ErrUnauthorized) {
		t.Fatalf("inactive login error = %v", err)
	}
}
