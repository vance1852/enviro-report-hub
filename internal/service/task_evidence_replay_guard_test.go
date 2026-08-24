package service

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/vance1852/enviro-report-hub/internal/clock"
	"github.com/vance1852/enviro-report-hub/internal/domain"
	"github.com/vance1852/enviro-report-hub/internal/repository"
	"github.com/vance1852/enviro-report-hub/internal/storage/sqlite"
)

func TestRepeatedEvidenceSubmissionHonorsLifecycleAndOwnership(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 8, 24, 20, 0, 0, 0, time.UTC)
	store, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "evidence-replay.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	org, _ := store.CreateOrganization(ctx, domain.Organization{Name: "River Evidence Office", Code: "EVIDENCE-REPLAY", CreatedAt: now})
	owner, _ := store.CreateUser(ctx, domain.User{Organization: org.ID, Username: "evidence.owner", DisplayName: "Evidence Owner", PasswordHash: "unused", Role: domain.RoleInspector, Active: true, CreatedAt: now, UpdatedAt: now})
	other, _ := store.CreateUser(ctx, domain.User{Organization: org.ID, Username: "evidence.other", DisplayName: "Other Inspector", PasswordHash: "unused", Role: domain.RoleInspector, Active: true, CreatedAt: now, UpdatedAt: now})
	var inspection domain.Inspection
	err = store.WithTx(ctx, func(tx repository.Tx) error {
		report, createErr := tx.CreateReport(ctx, domain.Report{OrganizationID: org.ID, ReporterID: owner.ID, Title: "River sample review", Description: "Inspectors are collecting evidence for a suspected wastewater discharge.", Location: "North river outlet", Category: "water", Severity: domain.SeverityHigh, Status: domain.ReportInspecting, Version: 4, SubmittedAt: now.Add(-time.Hour), UpdatedAt: now})
		if createErr != nil {
			return createErr
		}
		inspection, createErr = tx.CreateInspection(ctx, domain.Inspection{ReportID: report.ID, InspectorID: owner.ID, Status: domain.InspectionInProgress, Version: 2, CreatedAt: now, UpdatedAt: now})
		return createErr
	})
	if err != nil {
		t.Fatalf("prepare inspection: %v", err)
	}
	service := NewInspections(store, &clock.Fixed{Value: now})
	ownerPrincipal := domain.Principal{UserID: owner.ID, Organization: org.ID, Role: domain.RoleInspector}
	otherPrincipal := domain.Principal{UserID: other.ID, Organization: org.ID, Role: domain.RoleInspector}
	input := domain.Evidence{InspectionID: inspection.ID, Kind: "laboratory_sample", URI: "evidence://river/repeated-sample", Digest: "eeeeeeeeeeeeeeee", Notes: "Accredited laboratory sample from the north outlet."}
	first, err := service.AddEvidence(ctx, ownerPrincipal, input)
	if err != nil || first.ID == 0 {
		t.Fatalf("initial in-progress evidence = %#v err=%v", first, err)
	}
	err = store.WithTx(ctx, func(tx repository.Tx) error {
		current, loadErr := tx.GetInspection(ctx, inspection.ID)
		if loadErr != nil {
			return loadErr
		}
		version := current.Version
		if completeErr := current.Complete("Laboratory analysis confirmed discharge above the permitted threshold.", 1, now.Add(time.Minute)); completeErr != nil {
			return completeErr
		}
		return tx.UpdateInspection(ctx, current, version)
	})
	if err != nil {
		t.Fatalf("complete inspection: %v", err)
	}
	if _, err = service.AddEvidence(ctx, ownerPrincipal, input); !errors.Is(err, domain.ErrInvalidState) {
		t.Fatalf("completed inspection replay error = %v", err)
	}
	if _, err = service.AddEvidence(ctx, otherPrincipal, input); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("foreign inspector replay error = %v", err)
	}
	items, err := store.ListEvidence(ctx, inspection.ID)
	if err != nil || len(items) != 1 || items[0].ID != first.ID {
		t.Fatalf("persisted evidence after rejected replays = %#v err=%v", items, err)
	}
}
