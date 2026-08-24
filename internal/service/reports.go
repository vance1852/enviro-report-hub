package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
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

type Reports struct {
	store repository.Store
	clock clock.Clock
}

func NewReports(store repository.Store, current clock.Clock) *Reports {
	return &Reports{store: store, clock: current}
}

func (s *Reports) Submit(ctx context.Context, actor domain.Principal, key string, input domain.NewReport) (domain.Report, bool, error) {
	if err := actor.Require(domain.RoleReporter); err != nil {
		return domain.Report{}, false, err
	}
	if err := input.Validate(); err != nil {
		return domain.Report{}, false, err
	}
	key = strings.TrimSpace(key)
	if len(key) < 8 || len(key) > 120 {
		return domain.Report{}, false, domain.FieldError{Field: "idempotency_key", Message: "must contain 8 to 120 characters"}
	}
	fingerprint, err := fingerprint(input)
	if err != nil {
		return domain.Report{}, false, err
	}
	now := s.clock.Now()
	var created domain.Report
	var replay bool
	err = s.store.WithTx(ctx, func(tx repository.Tx) error {
		writeCtx := context.WithoutCancel(ctx)
		record, lookupErr := tx.GetIdempotency(writeCtx, actor.UserID, key)
		if lookupErr == nil {
			if record.Fingerprint != fingerprint || record.Resource != "report" {
				return domain.ErrIdempotency
			}
			created, lookupErr = tx.GetReport(writeCtx, record.ResourceID)
			replay = lookupErr == nil
			return lookupErr
		}
		if !errors.Is(lookupErr, domain.ErrNotFound) {
			return lookupErr
		}
		created, err = tx.CreateReport(writeCtx, domain.Report{
			OrganizationID: actor.Organization,
			ReporterID:     actor.UserID,
			Title:          strings.TrimSpace(input.Title),
			Description:    strings.TrimSpace(input.Description),
			Location:       strings.TrimSpace(input.Location),
			Category:       strings.TrimSpace(input.Category),
			Severity:       input.Severity,
			Status:         domain.ReportSubmitted,
			Version:        1,
			SubmittedAt:    now,
			UpdatedAt:      now,
		})
		if err != nil {
			return err
		}
		if err := tx.AddReportEvent(writeCtx, domain.ReportEvent{
			ReportID: created.ID, ActorID: actor.UserID, To: domain.ReportSubmitted,
			Note: "report submitted", CreatedAt: now,
		}); err != nil {
			return err
		}
		if err := tx.PutIdempotency(writeCtx, repository.IdempotencyRecord{
			ActorID: actor.UserID, Key: key, Fingerprint: fingerprint,
			Resource: "report", ResourceID: created.ID, CreatedAt: now,
		}); err != nil {
			return err
		}
		details, detailErr := audit.Details(map[string]any{"category": created.Category, "severity": created.Severity})
		if detailErr != nil {
			return detailErr
		}
		if err := tx.CreateAudit(writeCtx, domain.AuditEvent{
			ActorID: actor.UserID, Action: "report.submit", ObjectType: "report", ObjectID: created.ID,
			Result: "success", RequestID: requestmeta.RequestID(ctx), Details: details, CreatedAt: now,
		}); err != nil {
			return err
		}
		payload, _ := json.Marshal(map[string]any{"report_id": created.ID, "event": "submitted"})
		_, err = tx.CreateJob(writeCtx, domain.NotificationJob{
			Topic: "report.submitted", Payload: string(payload), Status: domain.JobPending,
			AvailableAt: now, CreatedAt: now, UpdatedAt: now,
		})
		return err
	})
	if err != nil {
		return domain.Report{}, false, fmt.Errorf("submit report: %w", err)
	}
	return created, replay, nil
}

func (s *Reports) Triage(ctx context.Context, actor domain.Principal, reportID, expectedVersion int64, severity domain.Severity, note string) (domain.Report, error) {
	if err := actor.Require(domain.RoleSupervisor); err != nil {
		return domain.Report{}, err
	}
	if strings.TrimSpace(note) == "" {
		return domain.Report{}, domain.FieldError{Field: "note", Message: "is required"}
	}
	var updated domain.Report
	now := s.clock.Now()
	err := s.store.WithTx(ctx, func(tx repository.Tx) error {
		item, err := tx.GetReport(ctx, reportID)
		if err != nil {
			return err
		}
		if item.OrganizationID != actor.Organization {
			return domain.ErrNotFound
		}
		if item.Version != expectedVersion {
			return domain.ErrVersion
		}
		from := item.Status
		if err := item.Transition(domain.ReportTriaged, now); err != nil {
			return err
		}
		switch severity {
		case domain.SeverityLow, domain.SeverityMedium, domain.SeverityHigh, domain.SeverityCritical:
			item.Severity = severity
		default:
			return domain.FieldError{Field: "severity", Message: "is not supported"}
		}
		if err := tx.UpdateReport(ctx, item, expectedVersion); err != nil {
			return err
		}
		if err := tx.AddReportEvent(ctx, domain.ReportEvent{ReportID: item.ID, ActorID: actor.UserID, From: from, To: item.Status, Note: note, CreatedAt: now}); err != nil {
			return err
		}
		details, _ := audit.Details(map[string]any{"severity": severity, "note": note})
		if err := tx.CreateAudit(ctx, domain.AuditEvent{ActorID: actor.UserID, Action: "report.triage", ObjectType: "report", ObjectID: item.ID,
			Result: "success", RequestID: requestmeta.RequestID(ctx), Details: details, CreatedAt: now}); err != nil {
			return err
		}
		updated = item
		return nil
	})
	if err != nil {
		return domain.Report{}, fmt.Errorf("triage report: %w", err)
	}
	return updated, nil
}

func (s *Reports) Assign(ctx context.Context, actor domain.Principal, reportID, inspectorID, expectedVersion int64) (domain.Inspection, error) {
	if err := actor.Require(domain.RoleSupervisor); err != nil {
		return domain.Inspection{}, err
	}
	inspector, err := s.store.UserByID(ctx, inspectorID)
	if err != nil {
		return domain.Inspection{}, fmt.Errorf("load inspector: %w", err)
	}
	if inspector.Role != domain.RoleInspector || !inspector.Active || inspector.Organization != actor.Organization {
		return domain.Inspection{}, domain.ErrForbidden
	}
	now := s.clock.Now()
	var inspection domain.Inspection
	err = s.store.WithTx(ctx, func(tx repository.Tx) error {
		report, err := tx.GetReport(ctx, reportID)
		if err != nil {
			return err
		}
		if report.OrganizationID != actor.Organization {
			return domain.ErrNotFound
		}
		if report.Version != expectedVersion {
			return domain.ErrVersion
		}
		from := report.Status
		if err := report.Transition(domain.ReportAssigned, now); err != nil {
			return err
		}
		if _, err := tx.CreateAssignment(ctx, domain.Assignment{ReportID: report.ID, InspectorID: inspector.ID, AssignedBy: actor.UserID, AssignedAt: now}); err != nil {
			return err
		}
		inspection, err = tx.CreateInspection(ctx, domain.Inspection{ReportID: report.ID, InspectorID: inspector.ID,
			Status: domain.InspectionPlanned, Version: 1, CreatedAt: now, UpdatedAt: now})
		if err != nil {
			return err
		}
		if err := tx.UpdateReport(ctx, report, expectedVersion); err != nil {
			return err
		}
		if err := tx.AddReportEvent(ctx, domain.ReportEvent{ReportID: report.ID, ActorID: actor.UserID, From: from, To: report.Status,
			Note: "inspection assigned", CreatedAt: now}); err != nil {
			return err
		}
		details, _ := audit.Details(map[string]any{"inspector_id": inspector.ID, "inspection_id": inspection.ID})
		if err := tx.CreateAudit(ctx, domain.AuditEvent{ActorID: actor.UserID, Action: "report.assign", ObjectType: "report", ObjectID: report.ID,
			Result: "success", RequestID: requestmeta.RequestID(ctx), Details: details, CreatedAt: now}); err != nil {
			return err
		}
		payload, _ := json.Marshal(map[string]any{"report_id": report.ID, "inspection_id": inspection.ID, "inspector_id": inspector.ID})
		_, err = tx.CreateJob(ctx, domain.NotificationJob{Topic: "inspection.assigned", Payload: string(payload), Status: domain.JobPending,
			AvailableAt: now, CreatedAt: now, UpdatedAt: now})
		return err
	})
	if err != nil {
		return domain.Inspection{}, fmt.Errorf("assign report: %w", err)
	}
	return inspection, nil
}

func fingerprint(value any) (string, error) {
	encoded, err := json.Marshal(value)
	if err != nil {
		return "", fmt.Errorf("encode request fingerprint: %w", err)
	}
	sum := sha256.Sum256(encoded)
	return hex.EncodeToString(sum[:]), nil
}
