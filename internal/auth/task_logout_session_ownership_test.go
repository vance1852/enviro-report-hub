package auth

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/vance1852/enviro-report-hub/internal/clock"
	"github.com/vance1852/enviro-report-hub/internal/domain"
	"github.com/vance1852/enviro-report-hub/internal/storage/sqlite"
)

func TestLogoutRevokesOnlyCurrentSession(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 8, 24, 15, 0, 0, 0, time.UTC)
	store, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "logout-ownership.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	organization, err := store.CreateOrganization(ctx, domain.Organization{
		Name: "Wetland Reporting Center", Code: "WETLAND-SESSION", CreatedAt: now,
	})
	if err != nil {
		t.Fatalf("create organization: %v", err)
	}
	hash, err := HashPassword("correct-horse-battery")
	if err != nil {
		t.Fatalf("hash password: %v", err)
	}
	_, err = store.CreateUser(ctx, domain.User{
		Organization: organization.ID, Username: "wetland.reporter", DisplayName: "Wetland Reporter",
		PasswordHash: hash, Role: domain.RoleReporter, Active: true, CreatedAt: now, UpdatedAt: now,
	})
	if err != nil {
		t.Fatalf("create user: %v", err)
	}
	current := &clock.Fixed{Value: now}
	service := New(store, current, 8*time.Hour)
	older, err := service.Login(ctx, "wetland.reporter", "correct-horse-battery")
	if err != nil {
		t.Fatalf("login older device: %v", err)
	}
	current.Value = now.Add(time.Minute)
	newer, err := service.Login(ctx, "wetland.reporter", "correct-horse-battery")
	if err != nil {
		t.Fatalf("login newer device: %v", err)
	}
	newerPrincipal, err := service.Authenticate(ctx, newer.Token)
	if err != nil {
		t.Fatalf("authenticate newer device: %v", err)
	}
	if err := service.Logout(ctx, newerPrincipal); err != nil {
		t.Fatalf("logout newer device: %v", err)
	}
	if _, err := service.Authenticate(ctx, newer.Token); err != domain.ErrUnauthorized {
		t.Fatalf("logged-out current token remains active: %v", err)
	}
	if _, err := service.Authenticate(ctx, older.Token); err != nil {
		t.Fatalf("logout revoked a different active device: %v", err)
	}
}
