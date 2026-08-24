package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/vance1852/enviro-report-hub/internal/audit"
	"github.com/vance1852/enviro-report-hub/internal/clock"
	"github.com/vance1852/enviro-report-hub/internal/domain"
	"github.com/vance1852/enviro-report-hub/internal/repository"
	"github.com/vance1852/enviro-report-hub/internal/requestmeta"
)

type Inspections struct {
	store repository.Store
	clock clock.Clock
}

func NewInspections(store repository.Store, current clock.Clock) *Inspections {
	return &Inspections{store: store, clock: current}
}

func (s *Inspections) Start(ctx context.Context, actor domain.Principal, inspectionID, expectedVersion int64) (domain.Inspection, error) {
	if err := actor.Require(domain.RoleInspector); err != nil {
		return domain.Inspection{}, err
	}
	now := s.clock.Now()
	var updated domain.Inspection
	err := s.store.WithTx(ctx, func(tx repository.Tx) error {
		inspection, err := tx.GetInspection(ctx, inspectionID)
		if err != nil {
			return err
		}
		if inspection.InspectorID != actor.UserID {
			return domain.ErrForbidden
		}
		if inspection.Version != expectedVersion {
			return domain.ErrVersion
		}
		report, err := tx.GetReport(ctx, inspection.ReportID)
		if err != nil {
			return err
		}
		assignment, err := tx.ActiveAssignment(ctx, report.ID)
		if err != nil || assignment.InspectorID != actor.UserID {
			return domain.ErrForbidden
		}
		inspectionVersion := inspection.Version
		if err := inspection.Start(now); err != nil {
			return err
		}
		if err := tx.UpdateInspection(ctx, inspection, inspectionVersion); err != nil {
			return err
		}
		reportVersion := report.Version
		from := report.Status
		if err := report.Transition(domain.ReportInspecting, now); err != nil {
			return err
		}
		if err := tx.UpdateReport(ctx, report, reportVersion); err != nil {
			return err
		}
		if err := tx.AddReportEvent(ctx, domain.ReportEvent{ReportID: report.ID, ActorID: actor.UserID, From: from,
			To: report.Status, Note: "inspection started", CreatedAt: now}); err != nil {
			return err
		}
		details, _ := audit.Details(map[string]any{"inspection_id": inspection.ID})
		if err := tx.CreateAudit(ctx, domain.AuditEvent{ActorID: actor.UserID, Action: "inspection.start", ObjectType: "inspection",
			ObjectID: inspection.ID, Result: "success", RequestID: requestmeta.RequestID(ctx), Details: details, CreatedAt: now}); err != nil {
			return err
		}
		updated = inspection
		return nil
	})
	if err != nil {
		return domain.Inspection{}, fmt.Errorf("start inspection: %w", err)
	}
	return updated, nil
}

func (s *Inspections) AddEvidence(ctx context.Context, actor domain.Principal, input domain.Evidence) (domain.Evidence, error) {
	if err := actor.Require(domain.RoleInspector); err != nil {
		return domain.Evidence{}, err
	}
	input.CreatedBy = actor.UserID
	input.Kind = strings.TrimSpace(input.Kind)
	input.URI = strings.TrimSpace(input.URI)
	input.Digest = strings.TrimSpace(input.Digest)
	input.Notes = strings.TrimSpace(input.Notes)
	input.CreatedAt = s.clock.Now()
	if err := input.Validate(); err != nil {
		return domain.Evidence{}, err
	}
	existing, err := s.store.EvidenceByDigest(ctx, input.InspectionID, input.Digest)
	if err == nil {
		return existing, nil
	}
	if !errors.Is(err, domain.ErrNotFound) {
		return domain.Evidence{}, fmt.Errorf("find existing evidence: %w", err)
	}
	var created domain.Evidence
	err = s.store.WithTx(ctx, func(tx repository.Tx) error {
		inspection, err := tx.GetInspection(ctx, input.InspectionID)
		if err != nil {
			return err
		}
		if inspection.InspectorID != actor.UserID {
			return domain.ErrForbidden
		}
		if inspection.Status != domain.InspectionInProgress {
			return domain.StateError{Entity: "inspection", From: string(inspection.Status), To: "add_evidence"}
		}
		created, err = tx.CreateEvidence(ctx, input)
		if err != nil {
			return err
		}
		details, _ := audit.Details(map[string]any{"inspection_id": input.InspectionID, "kind": input.Kind, "digest": input.Digest})
		return tx.CreateAudit(ctx, domain.AuditEvent{ActorID: actor.UserID, Action: "evidence.add", ObjectType: "inspection",
			ObjectID: input.InspectionID, Result: "success", RequestID: requestmeta.RequestID(ctx), Details: details, CreatedAt: input.CreatedAt})
	})
	if err != nil {
		return domain.Evidence{}, fmt.Errorf("add evidence: %w", err)
	}
	return created, nil
}

func (s *Inspections) Complete(ctx context.Context, actor domain.Principal, inspectionID, expectedVersion int64, finding string) (domain.Inspection, error) {
	if err := actor.Require(domain.RoleInspector); err != nil {
		return domain.Inspection{}, err
	}
	now := s.clock.Now()
	var updated domain.Inspection
	err := s.store.WithTx(ctx, func(tx repository.Tx) error {
		inspection, err := tx.GetInspection(ctx, inspectionID)
		if err != nil {
			return err
		}
		if inspection.InspectorID != actor.UserID {
			return domain.ErrForbidden
		}
		if inspection.Version != expectedVersion {
			return domain.ErrVersion
		}
		count, err := tx.CountEvidence(ctx, inspection.ID)
		if err != nil {
			return err
		}
		inspectionVersion := inspection.Version
		if err := inspection.Complete(finding, count, now); err != nil {
			return err
		}
		if err := tx.UpdateInspection(ctx, inspection, inspectionVersion); err != nil {
			return err
		}
		report, err := tx.GetReport(ctx, inspection.ReportID)
		if err != nil {
			return err
		}
		reportVersion := report.Version
		from := report.Status
		if err := report.Transition(domain.ReportReviewed, now); err != nil {
			return err
		}
		if err := tx.UpdateReport(ctx, report, reportVersion); err != nil {
			return err
		}
		if err := tx.AddReportEvent(ctx, domain.ReportEvent{ReportID: report.ID, ActorID: actor.UserID, From: from,
			To: report.Status, Note: "inspection completed", CreatedAt: now}); err != nil {
			return err
		}
		details, _ := audit.Details(map[string]any{"inspection_id": inspection.ID, "evidence_count": count})
		if err := tx.CreateAudit(ctx, domain.AuditEvent{ActorID: actor.UserID, Action: "inspection.complete", ObjectType: "inspection",
			ObjectID: inspection.ID, Result: "success", RequestID: requestmeta.RequestID(ctx), Details: details, CreatedAt: now}); err != nil {
			return err
		}
		payload, _ := json.Marshal(map[string]any{"report_id": report.ID, "inspection_id": inspection.ID, "event": "completed"})
		_, err = tx.CreateJob(ctx, domain.NotificationJob{Topic: "inspection.completed", Payload: string(payload), Status: domain.JobPending,
			AvailableAt: now, CreatedAt: now, UpdatedAt: now})
		updated = inspection
		return err
	})
	if err != nil {
		return domain.Inspection{}, fmt.Errorf("complete inspection: %w", err)
	}
	return updated, nil
}
