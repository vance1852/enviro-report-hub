package bootstrap

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/vance1852/enviro-report-hub/internal/auth"
	"github.com/vance1852/enviro-report-hub/internal/domain"
	"github.com/vance1852/enviro-report-hub/internal/repository"
)

func Seed(ctx context.Context, store repository.Store, now time.Time) error {
	_, err := store.UserByUsername(ctx, "supervisor")
	if err == nil {
		return nil
	}
	if !errors.Is(err, domain.ErrNotFound) {
		return fmt.Errorf("check bootstrap user: %w", err)
	}
	org, err := store.CreateOrganization(ctx, domain.Organization{Name: "City Environmental Supervision Bureau", Code: "CITY-ENV", CreatedAt: now})
	if err != nil {
		return fmt.Errorf("create bootstrap organization: %w", err)
	}
	users := []struct {
		username string
		name     string
		role     domain.Role
		password string
	}{
		{"reporter", "Public Reporter", domain.RoleReporter, "reporter-change-me"},
		{"inspector", "Field Inspector", domain.RoleInspector, "inspector-change-me"},
		{"supervisor", "Duty Supervisor", domain.RoleSupervisor, "supervisor-change-me"},
	}
	for _, seed := range users {
		hash, err := auth.HashPassword(seed.password)
		if err != nil {
			return err
		}
		_, err = store.CreateUser(ctx, domain.User{Organization: org.ID, Username: seed.username, DisplayName: seed.name,
			PasswordHash: hash, Role: seed.role, Active: true, CreatedAt: now, UpdatedAt: now})
		if err != nil {
			return fmt.Errorf("create bootstrap user %s: %w", seed.username, err)
		}
	}
	return nil
}
