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

var errReportPhaseUnavailable = errors.New("report phase unavailable")

type failSecondCompletionTxStore struct {
	repository.Store
	calls int
}

func (s *failSecondCompletionTxStore) WithTx(ctx context.Context, fn func(repository.Tx) error) error {
	s.calls++
	if s.calls == 2 {
		return errReportPhaseUnavailable
	}
	return s.Store.WithTx(ctx, fn)
}

func TestInspectionCompletionRemainsAtomicWhenReportPhaseFails(t *testing.T) {
	now := time.Date(2026, 8, 24, 11, 0, 0, 0, time.UTC)
	store, err := sqlite.Open(context.Background(), filepath.Join(t.TempDir(), "completion.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })

	organization, err := store.CreateOrganization(context.Background(), domain.Organization{
		Name: "Coastal Supervision Office", Code: "COAST-ATOMIC", CreatedAt: now,
	})
	if err != nil {
		t.Fatalf("create organization: %v", err)
	}
	inspector, err := store.CreateUser(context.Background(), domain.User{
		Organization: organization.ID,
		Username:     "atomic.inspector",
		DisplayName:  "Atomic Inspector",
		PasswordHash: "unused-in-service-test",
		Role:         domain.RoleInspector,
		Active:       true,
		CreatedAt:    now,
		UpdatedAt:    now,
	})
	if err != nil {
		t.Fatalf("create inspector: %v", err)
	}

	var report domain.Report
	var inspection domain.Inspection
	err = store.WithTx(context.Background(), func(tx repository.Tx) error {
		var createErr error
		report, createErr = tx.CreateReport(context.Background(), domain.Report{
			OrganizationID: organization.ID,
			ReporterID:     inspector.ID,
			Title:          "Wastewater treatment bypass under inspection",
			Description:    "Field staff are documenting a suspected bypass at the coastal treatment outlet.",
			Location:       "Coastal treatment outlet",
			Category:       "water",
			Severity:       domain.SeverityHigh,
			Status:         domain.ReportInspecting,
			Version:        4,
			SubmittedAt:    now.Add(-2 * time.Hour),
			UpdatedAt:      now.Add(-time.Hour),
		})
		if createErr != nil {
			return createErr
		}
		started := now.Add(-time.Hour)
		inspection, createErr = tx.CreateInspection(context.Background(), domain.Inspection{
			ReportID: report.ID, InspectorID: inspector.ID, Status: domain.InspectionInProgress,
			StartedAt: &started, Version: 2, CreatedAt: now.Add(-time.Hour), UpdatedAt: started,
		})
		if createErr != nil {
			return createErr
		}
		_, createErr = tx.CreateEvidence(context.Background(), domain.Evidence{
			InspectionID: inspection.ID,
			Kind:         "sample",
			URI:          "evidence://coastal/sample-77",
			Digest:       "0123456789abcdef0123456789abcdef",
			Notes:        "Outlet sample collected during the bypass inspection.",
			CreatedBy:    inspector.ID,
			CreatedAt:    now.Add(-30 * time.Minute),
		})
		return createErr
	})
	if err != nil {
		t.Fatalf("prepare inspection state: %v", err)
	}

	principal := domain.Principal{UserID: inspector.ID, Organization: organization.ID, Username: inspector.Username, Role: domain.RoleInspector}
	failingStore := &failSecondCompletionTxStore{Store: store}
	_, err = NewInspections(failingStore, &clock.Fixed{Value: now}).Complete(
		context.Background(), principal, inspection.ID, inspection.Version,
		"The sampled outlet exceeded the documented discharge limit during the bypass inspection.",
	)
	if !errors.Is(err, errReportPhaseUnavailable) {
		t.Fatalf("completion error = %v, want report phase failure", err)
	}

	persistedInspection, err := store.GetInspection(context.Background(), inspection.ID)
	if err != nil {
		t.Fatalf("load inspection after failure: %v", err)
	}
	persistedReport, err := store.GetReport(context.Background(), report.ID)
	if err != nil {
		t.Fatalf("load report after failure: %v", err)
	}
	if persistedInspection.Status != domain.InspectionInProgress || persistedInspection.Version != inspection.Version {
		t.Fatalf("failed completion left partial inspection state: %#v", persistedInspection)
	}
	if persistedReport.Status != domain.ReportInspecting || persistedReport.Version != report.Version {
		t.Fatalf("failed completion changed report state: %#v", persistedReport)
	}

	completed, err := NewInspections(store, &clock.Fixed{Value: now.Add(time.Minute)}).Complete(
		context.Background(), principal, inspection.ID, inspection.Version,
		"The sampled outlet exceeded the documented discharge limit during the bypass inspection.",
	)
	if err != nil {
		t.Fatalf("complete after dependency recovery: %v", err)
	}
	if completed.Status != domain.InspectionCompleted {
		t.Fatalf("recovered completion status = %s", completed.Status)
	}
}
