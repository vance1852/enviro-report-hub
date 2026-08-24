package domain

import (
	"strings"
	"time"
)

type EnforcementStatus string

const (
	EnforcementDraft     EnforcementStatus = "draft"
	EnforcementApproved  EnforcementStatus = "approved"
	EnforcementDelivered EnforcementStatus = "delivered"
	EnforcementCancelled EnforcementStatus = "cancelled"
)

type EnforcementAction struct {
	ID           int64             `json:"id"`
	ReportID     int64             `json:"report_id"`
	InspectionID int64             `json:"inspection_id"`
	ProposedBy   int64             `json:"proposed_by"`
	ApprovedBy   *int64            `json:"approved_by,omitempty"`
	ActionType   string            `json:"action_type"`
	Rationale    string            `json:"rationale"`
	DueAt        time.Time         `json:"due_at"`
	Status       EnforcementStatus `json:"status"`
	Version      int64             `json:"version"`
	CreatedAt    time.Time         `json:"created_at"`
	UpdatedAt    time.Time         `json:"updated_at"`
}

func (a EnforcementAction) ValidateDraft(now time.Time) error {
	if a.ReportID <= 0 || a.InspectionID <= 0 {
		return FieldError{Field: "report_id", Message: "report and inspection are required"}
	}
	if strings.TrimSpace(a.ActionType) == "" {
		return FieldError{Field: "action_type", Message: "is required"}
	}
	if len(strings.TrimSpace(a.Rationale)) < 20 {
		return FieldError{Field: "rationale", Message: "must contain at least 20 characters"}
	}
	if !a.DueAt.After(now) {
		return FieldError{Field: "due_at", Message: "must be in the future"}
	}
	return nil
}

func (a *EnforcementAction) Approve(supervisorID int64, expectedVersion int64, now time.Time) error {
	if a.Status != EnforcementDraft {
		return StateError{Entity: "enforcement", From: string(a.Status), To: string(EnforcementApproved)}
	}
	if a.Version != expectedVersion {
		return ErrVersion
	}
	if supervisorID == a.ProposedBy {
		return ConflictError{Resource: "enforcement", Reason: "proposer cannot approve own action"}
	}
	a.ApprovedBy = &supervisorID
	a.Status = EnforcementApproved
	a.Version++
	a.UpdatedAt = now.UTC()
	return nil
}
