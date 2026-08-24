package domain

import (
	"strings"
	"time"
)

type InspectionStatus string

const (
	InspectionPlanned    InspectionStatus = "planned"
	InspectionInProgress InspectionStatus = "in_progress"
	InspectionCompleted  InspectionStatus = "completed"
	InspectionCancelled  InspectionStatus = "cancelled"
)

type Inspection struct {
	ID          int64            `json:"id"`
	ReportID    int64            `json:"report_id"`
	InspectorID int64            `json:"inspector_id"`
	Status      InspectionStatus `json:"status"`
	Finding     string           `json:"finding"`
	StartedAt   *time.Time       `json:"started_at,omitempty"`
	CompletedAt *time.Time       `json:"completed_at,omitempty"`
	Version     int64            `json:"version"`
	CreatedAt   time.Time        `json:"created_at"`
	UpdatedAt   time.Time        `json:"updated_at"`
}

func (i Inspection) CanTransition(to InspectionStatus) bool {
	switch i.Status {
	case InspectionPlanned:
		return to == InspectionInProgress || to == InspectionCancelled
	case InspectionInProgress:
		return to == InspectionCompleted || to == InspectionCancelled
	default:
		return false
	}
}

func (i *Inspection) Start(now time.Time) error {
	if !i.CanTransition(InspectionInProgress) {
		return StateError{Entity: "inspection", From: string(i.Status), To: string(InspectionInProgress)}
	}
	started := now.UTC()
	i.Status = InspectionInProgress
	i.StartedAt = &started
	i.UpdatedAt = started
	i.Version++
	return nil
}

func (i *Inspection) Complete(finding string, evidenceCount int, now time.Time) error {
	if !i.CanTransition(InspectionCompleted) {
		return StateError{Entity: "inspection", From: string(i.Status), To: string(InspectionCompleted)}
	}
	if len(strings.TrimSpace(finding)) < 20 {
		return FieldError{Field: "finding", Message: "must contain at least 20 characters"}
	}
	if evidenceCount < 1 {
		return ConflictError{Resource: "inspection", Reason: "at least one evidence item is required"}
	}
	completed := now.UTC()
	i.Status = InspectionCompleted
	i.Finding = strings.TrimSpace(finding)
	i.CompletedAt = &completed
	i.UpdatedAt = completed
	i.Version++
	return nil
}

type Evidence struct {
	ID           int64     `json:"id"`
	InspectionID int64     `json:"inspection_id"`
	Kind         string    `json:"kind"`
	URI          string    `json:"uri"`
	Digest       string    `json:"digest"`
	Notes        string    `json:"notes"`
	CreatedBy    int64     `json:"created_by"`
	CreatedAt    time.Time `json:"created_at"`
}

func (e Evidence) Validate() error {
	if e.InspectionID <= 0 {
		return FieldError{Field: "inspection_id", Message: "must be positive"}
	}
	if strings.TrimSpace(e.Kind) == "" {
		return FieldError{Field: "kind", Message: "is required"}
	}
	if strings.TrimSpace(e.URI) == "" {
		return FieldError{Field: "uri", Message: "is required"}
	}
	if len(strings.TrimSpace(e.Digest)) < 16 {
		return FieldError{Field: "digest", Message: "must be a stable content digest"}
	}
	return nil
}
