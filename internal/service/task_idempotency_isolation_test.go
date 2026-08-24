package service

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/vance1852/enviro-report-hub/internal/clock"
	"github.com/vance1852/enviro-report-hub/internal/domain"
	"github.com/vance1852/enviro-report-hub/internal/repository"
	"github.com/vance1852/enviro-report-hub/internal/storage/sqlite"
)

func TestSubmitIdempotencyKeyIsIsolatedByReporter(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 8, 24, 13, 0, 0, 0, time.UTC)
	store, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "reporter-isolation.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })

	organization, err := store.CreateOrganization(ctx, domain.Organization{
		Name: "Harbor Environmental Bureau", Code: "HARBOR-IDEMP", CreatedAt: now,
	})
	if err != nil {
		t.Fatalf("create organization: %v", err)
	}
	createReporter := func(username string) domain.Principal {
		t.Helper()
		user, createErr := store.CreateUser(ctx, domain.User{
			Organization: organization.ID, Username: username, DisplayName: username,
			PasswordHash: "unused", Role: domain.RoleReporter, Active: true,
			CreatedAt: now, UpdatedAt: now,
		})
		if createErr != nil {
			t.Fatalf("create reporter %s: %v", username, createErr)
		}
		return domain.Principal{UserID: user.ID, Organization: organization.ID, Username: username, Role: domain.RoleReporter}
	}
	first := createReporter("river.citizen")
	second := createReporter("harbor.citizen")
	reports := NewReports(store, &clock.Fixed{Value: now})
	input := domain.NewReport{
		Title:       "Black wastewater at the harbor channel",
		Description: "Dark wastewater is entering the public harbor channel from an industrial drain.",
		Location:    "Harbor channel gate 4", Category: "water", Severity: domain.SeverityHigh,
	}

	firstReport, firstReplay, err := reports.Submit(ctx, first, "shared-mobile-key-77", input)
	if err != nil {
		t.Fatalf("first submit: %v", err)
	}
	if firstReplay {
		t.Fatal("first reporter submission was unexpectedly replayed")
	}
	secondReport, secondReplay, err := reports.Submit(ctx, second, "shared-mobile-key-77", input)
	if err != nil {
		t.Fatalf("second submit: %v", err)
	}
	if secondReplay {
		t.Fatalf("second reporter replayed another user's report: %#v", secondReport)
	}
	if secondReport.ID == firstReport.ID || secondReport.ReporterID != second.UserID {
		t.Fatalf("second reporter received foreign report: first=%#v second=%#v", firstReport, secondReport)
	}

	secondPage, err := store.ListReports(ctx, repository.ReportFilter{
		OrganizationID: organization.ID, CallerID: second.UserID, CallerRole: domain.RoleReporter, Limit: 10,
	})
	if err != nil {
		t.Fatalf("list second reporter reports: %v", err)
	}
	if secondPage.Total != 1 || len(secondPage.Items) != 1 || secondPage.Items[0].ID != secondReport.ID {
		t.Fatalf("second reporter ownership view = %#v", secondPage)
	}
	replayed, replay, err := reports.Submit(ctx, first, "shared-mobile-key-77", input)
	if err != nil {
		t.Fatalf("first reporter retry: %v", err)
	}
	if !replay || replayed.ID != firstReport.ID {
		t.Fatalf("first reporter retry lost idempotency: replay=%v report=%#v", replay, replayed)
	}
}
