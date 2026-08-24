package service

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/vance1852/enviro-report-hub/internal/domain"
	"github.com/vance1852/enviro-report-hub/internal/repository"
	"github.com/vance1852/enviro-report-hub/internal/storage/sqlite"
)

func TestFilteredReportTotalMatchesReturnedStatus(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 8, 24, 17, 0, 0, 0, time.UTC)
	store, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "filtered-total.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	org, _ := store.CreateOrganization(ctx, domain.Organization{Name: "Air Quality Office", Code: "AIR-PAGE", CreatedAt: now})
	user, _ := store.CreateUser(ctx, domain.User{Organization: org.ID, Username: "air.supervisor", DisplayName: "Air Supervisor", PasswordHash: "unused", Role: domain.RoleSupervisor, Active: true, CreatedAt: now, UpdatedAt: now})
	err = store.WithTx(ctx, func(tx repository.Tx) error {
		statuses := []domain.ReportStatus{domain.ReportSubmitted, domain.ReportSubmitted, domain.ReportTriaged}
		for index, status := range statuses {
			_, createErr := tx.CreateReport(ctx, domain.Report{OrganizationID: org.ID, ReporterID: user.ID, Title: "Air report", Description: "A documented industrial air emission report.", Location: "Industrial zone", Category: "air", Severity: domain.SeverityMedium, Status: status, Version: 1, SubmittedAt: now.Add(time.Duration(index) * time.Minute), UpdatedAt: now})
			if createErr != nil {
				return createErr
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("prepare reports: %v", err)
	}
	actor := domain.Principal{UserID: user.ID, Organization: org.ID, Role: domain.RoleSupervisor}
	page, err := NewQueries(store).Reports(ctx, actor, repository.ReportFilter{Statuses: []domain.ReportStatus{domain.ReportSubmitted}, Limit: 1, Offset: 0})
	if err != nil {
		t.Fatalf("query filtered reports: %v", err)
	}
	if page.Total != 2 {
		t.Fatalf("filtered total = %d, want 2; page=%#v", page.Total, page)
	}
	if len(page.Items) != 1 || page.Items[0].Status != domain.ReportSubmitted {
		t.Fatalf("filtered items = %#v", page.Items)
	}
	second, err := NewQueries(store).Reports(ctx, actor, repository.ReportFilter{Statuses: []domain.ReportStatus{domain.ReportSubmitted}, Limit: 1, Offset: 1})
	if err != nil || second.Total != 2 || len(second.Items) != 1 {
		t.Fatalf("second filtered page = %#v err=%v", second, err)
	}
}
