package domain

import (
	"strings"
	"time"
)

type ReportStatus string

const (
	ReportSubmitted  ReportStatus = "submitted"
	ReportTriaged    ReportStatus = "triaged"
	ReportAssigned   ReportStatus = "assigned"
	ReportInspecting ReportStatus = "inspecting"
	ReportReviewed   ReportStatus = "reviewed"
	ReportResolved   ReportStatus = "resolved"
	ReportRejected   ReportStatus = "rejected"
)

type Severity string

const (
	SeverityLow      Severity = "low"
	SeverityMedium   Severity = "medium"
	SeverityHigh     Severity = "high"
	SeverityCritical Severity = "critical"
)

type Report struct {
	ID             int64        `json:"id"`
	OrganizationID int64        `json:"organization_id"`
	ReporterID     int64        `json:"reporter_id"`
	Title          string       `json:"title"`
	Description    string       `json:"description"`
	Location       string       `json:"location"`
	Category       string       `json:"category"`
	Severity       Severity     `json:"severity"`
	Status         ReportStatus `json:"status"`
	Version        int64        `json:"version"`
	SubmittedAt    time.Time    `json:"submitted_at"`
	UpdatedAt      time.Time    `json:"updated_at"`
	ResolvedAt     *time.Time   `json:"resolved_at,omitempty"`
}

type NewReport struct {
	Title       string   `json:"title"`
	Description string   `json:"description"`
	Location    string   `json:"location"`
	Category    string   `json:"category"`
	Severity    Severity `json:"severity"`
}

func (n NewReport) Validate() error {
	if len(strings.TrimSpace(n.Title)) < 5 || len(n.Title) > 160 {
		return FieldError{Field: "title", Message: "must contain 5 to 160 characters"}
	}
	if len(strings.TrimSpace(n.Description)) < 20 || len(n.Description) > 4000 {
		return FieldError{Field: "description", Message: "must contain 20 to 4000 characters"}
	}
	if strings.TrimSpace(n.Location) == "" {
		return FieldError{Field: "location", Message: "is required"}
	}
	if strings.TrimSpace(n.Category) == "" {
		return FieldError{Field: "category", Message: "is required"}
	}
	switch n.Severity {
	case SeverityLow, SeverityMedium, SeverityHigh, SeverityCritical:
		return nil
	default:
		return FieldError{Field: "severity", Message: "is not supported"}
	}
}

func (r Report) CanTransition(to ReportStatus) bool {
	switch r.Status {
	case ReportSubmitted:
		return to == ReportTriaged || to == ReportRejected
	case ReportTriaged:
		return to == ReportAssigned || to == ReportRejected
	case ReportAssigned:
		return to == ReportInspecting || to == ReportTriaged
	case ReportInspecting:
		return to == ReportReviewed
	case ReportReviewed:
		return to == ReportResolved || to == ReportInspecting
	default:
		return false
	}
}

func (r *Report) Transition(to ReportStatus, now time.Time) error {
	if !r.CanTransition(to) {
		return StateError{Entity: "report", From: string(r.Status), To: string(to)}
	}
	r.Status = to
	r.Version++
	r.UpdatedAt = now.UTC()
	if to == ReportResolved || to == ReportRejected {
		resolved := now.UTC()
		r.ResolvedAt = &resolved
	}
	return nil
}

type ReportEvent struct {
	ID        int64        `json:"id"`
	ReportID  int64        `json:"report_id"`
	ActorID   int64        `json:"actor_id"`
	From      ReportStatus `json:"from_status"`
	To        ReportStatus `json:"to_status"`
	Note      string       `json:"note"`
	CreatedAt time.Time    `json:"created_at"`
}

type Assignment struct {
	ID          int64      `json:"id"`
	ReportID    int64      `json:"report_id"`
	InspectorID int64      `json:"inspector_id"`
	AssignedBy  int64      `json:"assigned_by"`
	AssignedAt  time.Time  `json:"assigned_at"`
	ReleasedAt  *time.Time `json:"released_at,omitempty"`
}
