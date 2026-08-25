package service

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/vance1852/enviro-report-hub/internal/domain"
	"github.com/vance1852/enviro-report-hub/internal/repository"
	"github.com/vance1852/enviro-report-hub/internal/storage/sqlite"
)

func TestEvidenceQueryRejectsForeignOrganization(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 8, 24, 16, 0, 0, 0, time.UTC)
	store, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "evidence-tenant.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	ownerOrg, _ := store.CreateOrganization(ctx, domain.Organization{Name: "River Bureau", Code: "RIVER-EVID", CreatedAt: now})
	foreignOrg, _ := store.CreateOrganization(ctx, domain.Organization{Name: "Mountain Bureau", Code: "MOUNT-EVID", CreatedAt: now})
	owner, _ := store.CreateUser(ctx, domain.User{Organization: ownerOrg.ID, Username: "river.inspector", DisplayName: "River Inspector", PasswordHash: "unused", Role: domain.RoleInspector, Active: true, CreatedAt: now, UpdatedAt: now})
	var inspection domain.Inspection
	err = store.WithTx(ctx, func(tx repository.Tx) error {
		report, createErr := tx.CreateReport(ctx, domain.Report{OrganizationID: ownerOrg.ID, ReporterID: owner.ID, Title: "River foam", Description: "Persistent foam beside the river outlet.", Location: "River gate", Category: "water", Severity: domain.SeverityHigh, Status: domain.ReportInspecting, Version: 1, SubmittedAt: now, UpdatedAt: now})
		if createErr != nil {
			return createErr
		}
		inspection, createErr = tx.CreateInspection(ctx, domain.Inspection{ReportID: report.ID, InspectorID: owner.ID, Status: domain.InspectionInProgress, Version: 1, CreatedAt: now, UpdatedAt: now})
		if createErr != nil {
			return createErr
		}
		_, createErr = tx.CreateEvidence(ctx, domain.Evidence{InspectionID: inspection.ID, Kind: "sample", URI: "evidence://river/private-sample", Digest: "abcdef0123456789abcdef0123456789", Notes: "Confidential laboratory sample", CreatedBy: owner.ID, CreatedAt: now})
		return createErr
	})
	if err != nil {
		t.Fatalf("prepare evidence: %v", err)
	}
	queries := NewQueries(store)
	foreign := domain.Principal{UserID: 900, Organization: foreignOrg.ID, Role: domain.RoleSupervisor}
	if items, err := queries.Evidence(ctx, foreign, inspection.ID); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("foreign organization received evidence: items=%#v err=%v", items, err)
	}
	owned := domain.Principal{UserID: 901, Organization: ownerOrg.ID, Role: domain.RoleSupervisor}
	items, err := queries.Evidence(ctx, owned, inspection.ID)
	if err != nil || len(items) != 1 {
		t.Fatalf("own organization evidence: items=%#v err=%v", items, err)
	}
}
