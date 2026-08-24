package service

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/vance1852/enviro-report-hub/internal/audit"
	"github.com/vance1852/enviro-report-hub/internal/clock"
	"github.com/vance1852/enviro-report-hub/internal/domain"
	"github.com/vance1852/enviro-report-hub/internal/repository"
	"github.com/vance1852/enviro-report-hub/internal/requestmeta"
)

type Enforcement struct {
	store repository.Store
	clock clock.Clock
}

type ProposeAction struct {
	InspectionID int64     `json:"inspection_id"`
	ActionType   string    `json:"action_type"`
	Rationale    string    `json:"rationale"`
	DueAt        time.Time `json:"due_at"`
}

func NewEnforcement(store repository.Store, current clock.Clock) *Enforcement {
	return &Enforcement{store: store, clock: current}
}

func (s *Enforcement) Propose(ctx context.Context, actor domain.Principal, input ProposeAction) (domain.EnforcementAction, error) {
	if err := actor.Require(domain.RoleInspector); err != nil {
		return domain.EnforcementAction{}, err
	}
	now := s.clock.Now()
	var created domain.EnforcementAction
	err := s.store.WithTx(ctx, func(tx repository.Tx) error {
		inspection, err := tx.GetInspection(ctx, input.InspectionID)
		if err != nil {
			return err
		}
		if inspection.InspectorID != actor.UserID {
			return domain.ErrForbidden
		}
		if inspection.Status != domain.InspectionCompleted {
			return domain.StateError{Entity: "inspection", From: string(inspection.Status), To: "propose_enforcement"}
		}
		report, err := tx.GetReport(ctx, inspection.ReportID)
		if err != nil {
			return err
		}
		if report.Status != domain.ReportReviewed {
			return domain.StateError{Entity: "report", From: string(report.Status), To: "propose_enforcement"}
		}
		created = domain.EnforcementAction{ReportID: report.ID, InspectionID: inspection.ID, ProposedBy: actor.UserID,
			ActionType: strings.TrimSpace(input.ActionType), Rationale: strings.TrimSpace(input.Rationale), DueAt: input.DueAt.UTC(),
			Status: domain.EnforcementDraft, Version: 1, CreatedAt: now, UpdatedAt: now}
		if err := created.ValidateDraft(now); err != nil {
			return err
		}
		created, err = tx.CreateEnforcement(ctx, created)
		if err != nil {
			return err
		}
		details, _ := audit.Details(map[string]any{"inspection_id": inspection.ID, "action_type": created.ActionType})
		return tx.CreateAudit(ctx, domain.AuditEvent{ActorID: actor.UserID, Action: "enforcement.propose", ObjectType: "enforcement",
			ObjectID: created.ID, Result: "success", RequestID: requestmeta.RequestID(ctx), Details: details, CreatedAt: now})
	})
	if err != nil {
		return domain.EnforcementAction{}, fmt.Errorf("propose enforcement: %w", err)
	}
	return created, nil
}

func (s *Enforcement) Approve(ctx context.Context, actor domain.Principal, actionID, expectedVersion int64) (domain.EnforcementAction, error) {
	if err := actor.Require(domain.RoleSupervisor); err != nil {
		return domain.EnforcementAction{}, err
	}
	now := s.clock.Now()
	var approved domain.EnforcementAction
	err := s.store.WithTx(ctx, func(tx repository.Tx) error {
		action, err := tx.GetEnforcement(ctx, actionID)
		if err != nil {
			return err
		}
		if err := action.Approve(actor.UserID, expectedVersion, now); err != nil {
			return err
		}
		if err := tx.UpdateEnforcement(ctx, action, expectedVersion); err != nil {
			return err
		}
		approved = action
		return nil
	})
	if err != nil {
		return domain.EnforcementAction{}, fmt.Errorf("approve enforcement: %w", err)
	}
	err = s.store.WithReportTx(ctx, func(tx repository.Tx) error {
		report, err := tx.GetReport(ctx, approved.ReportID)
		if err != nil {
			return err
		}
		if report.OrganizationID != actor.Organization {
			return domain.ErrNotFound
		}
		reportVersion := report.Version
		from := report.Status
		if err := report.Transition(domain.ReportResolved, now); err != nil {
			return err
		}
		if err := tx.UpdateReport(ctx, report, reportVersion); err != nil {
			return err
		}
		if err := tx.AddReportEvent(ctx, domain.ReportEvent{ReportID: report.ID, ActorID: actor.UserID, From: from,
			To: report.Status, Note: "enforcement approved", CreatedAt: now}); err != nil {
			return err
		}
		details, _ := audit.Details(map[string]any{"report_id": report.ID, "action_type": approved.ActionType})
		if err := tx.CreateAudit(ctx, domain.AuditEvent{ActorID: actor.UserID, Action: "enforcement.approve", ObjectType: "enforcement",
			ObjectID: approved.ID, Result: "success", RequestID: requestmeta.RequestID(ctx), Details: details, CreatedAt: now}); err != nil {
			return err
		}
		payload, _ := json.Marshal(map[string]any{"report_id": report.ID, "enforcement_id": approved.ID, "event": "approved"})
		_, err = tx.CreateJob(ctx, domain.NotificationJob{Topic: "enforcement.approved", Payload: string(payload), Status: domain.JobPending,
			AvailableAt: now, CreatedAt: now, UpdatedAt: now})
		return err
	})
	if err != nil {
		return domain.EnforcementAction{}, fmt.Errorf("approve enforcement: %w", err)
	}
	return approved, nil
}
