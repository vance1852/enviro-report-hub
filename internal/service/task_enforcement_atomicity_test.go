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

var errReportResolutionUnavailable = errors.New("report resolution unavailable")

type failReportApprovalStore struct{ repository.Store }

func (s failReportApprovalStore) WithReportTx(context.Context, func(repository.Tx) error) error {
	return errReportResolutionUnavailable
}

func TestEnforcementApprovalRollsBackWhenReportPhaseFails(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 8, 24, 18, 0, 0, 0, time.UTC)
	store, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "enforcement-atomic.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	org, _ := store.CreateOrganization(ctx, domain.Organization{Name: "Industrial Enforcement Office", Code: "ENFORCE-ATOMIC", CreatedAt: now})
	supervisor, _ := store.CreateUser(ctx, domain.User{Organization: org.ID, Username: "enforcement.supervisor", DisplayName: "Supervisor", PasswordHash: "unused", Role: domain.RoleSupervisor, Active: true, CreatedAt: now, UpdatedAt: now})
	inspector, _ := store.CreateUser(ctx, domain.User{Organization: org.ID, Username: "enforcement.inspector", DisplayName: "Inspector", PasswordHash: "unused", Role: domain.RoleInspector, Active: true, CreatedAt: now, UpdatedAt: now})
	var report domain.Report
	var action domain.EnforcementAction
	err = store.WithTx(ctx, func(tx repository.Tx) error {
		var createErr error
		report, createErr = tx.CreateReport(ctx, domain.Report{OrganizationID: org.ID, ReporterID: inspector.ID, Title: "Illegal discharge", Description: "Inspection confirmed an illegal industrial discharge.", Location: "Industrial outlet", Category: "water", Severity: domain.SeverityCritical, Status: domain.ReportReviewed, Version: 5, SubmittedAt: now.Add(-time.Hour), UpdatedAt: now})
		if createErr != nil {
			return createErr
		}
		inspection, createErr := tx.CreateInspection(ctx, domain.Inspection{ReportID: report.ID, InspectorID: inspector.ID, Status: domain.InspectionCompleted, Version: 3, CreatedAt: now, UpdatedAt: now})
		if createErr != nil {
			return createErr
		}
		action, createErr = tx.CreateEnforcement(ctx, domain.EnforcementAction{ReportID: report.ID, InspectionID: inspection.ID, ProposedBy: inspector.ID, ActionType: "shutdown", Rationale: "Immediate shutdown is required to prevent continued discharge.", DueAt: now.Add(24 * time.Hour), Status: domain.EnforcementDraft, Version: 1, CreatedAt: now, UpdatedAt: now})
		return createErr
	})
	if err != nil {
		t.Fatalf("prepare enforcement: %v", err)
	}
	actor := domain.Principal{UserID: supervisor.ID, Organization: org.ID, Role: domain.RoleSupervisor}
	_, err = NewEnforcement(failReportApprovalStore{Store: store}, &clock.Fixed{Value: now}).Approve(ctx, actor, action.ID, action.Version)
	if !errors.Is(err, errReportResolutionUnavailable) {
		t.Fatalf("approval error = %v", err)
	}
	persistedAction, _ := store.GetEnforcement(ctx, action.ID)
	persistedReport, _ := store.GetReport(ctx, report.ID)
	if persistedAction.Status != domain.EnforcementDraft || persistedAction.Version != action.Version {
		t.Fatalf("failed approval persisted action: %#v", persistedAction)
	}
	if persistedReport.Status != domain.ReportReviewed || persistedReport.Version != report.Version {
		t.Fatalf("failed approval changed report: %#v", persistedReport)
	}
}
