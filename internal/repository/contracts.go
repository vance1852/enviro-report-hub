package repository

import (
	"context"
	"time"

	"github.com/vance1852/enviro-report-hub/internal/domain"
)

type Tx interface {
	CreateReport(context.Context, domain.Report) (domain.Report, error)
	GetReport(context.Context, int64) (domain.Report, error)
	UpdateReport(context.Context, domain.Report, int64) error
	AddReportEvent(context.Context, domain.ReportEvent) error
	CreateAssignment(context.Context, domain.Assignment) (domain.Assignment, error)
	ActiveAssignment(context.Context, int64) (domain.Assignment, error)
	CreateInspection(context.Context, domain.Inspection) (domain.Inspection, error)
	GetInspection(context.Context, int64) (domain.Inspection, error)
	UpdateInspection(context.Context, domain.Inspection, int64) error
	CountEvidence(context.Context, int64) (int, error)
	CreateEvidence(context.Context, domain.Evidence) (domain.Evidence, error)
	CreateEnforcement(context.Context, domain.EnforcementAction) (domain.EnforcementAction, error)
	GetEnforcement(context.Context, int64) (domain.EnforcementAction, error)
	UpdateEnforcement(context.Context, domain.EnforcementAction, int64) error
	CreateJob(context.Context, domain.NotificationJob) (domain.NotificationJob, error)
	CreateAudit(context.Context, domain.AuditEvent) error
	GetIdempotency(context.Context, int64, string) (IdempotencyRecord, error)
	PutIdempotency(context.Context, IdempotencyRecord) error
}

type Store interface {
	Ping(context.Context) error
	Close() error
	WithTx(context.Context, func(Tx) error) error
	CreateOrganization(context.Context, domain.Organization) (domain.Organization, error)
	CreateUser(context.Context, domain.User) (domain.User, error)
	UserByUsername(context.Context, string) (domain.User, error)
	UserByID(context.Context, int64) (domain.User, error)
	SetUserActive(context.Context, int64, bool, time.Time) error
	CreateSession(context.Context, domain.Session) (domain.Session, error)
	SessionByHash(context.Context, string) (domain.Session, domain.User, error)
	TouchSession(context.Context, int64, time.Time) error
	RevokeSession(context.Context, int64, time.Time) error
	RevokeExpiredSessions(context.Context, time.Time) (int64, error)
	GetReport(context.Context, int64) (domain.Report, error)
	ListReports(context.Context, ReportFilter) (ReportPage, error)
	GetInspection(context.Context, int64) (domain.Inspection, error)
	ListEvidence(context.Context, int64) ([]domain.Evidence, error)
	GetEnforcement(context.Context, int64) (domain.EnforcementAction, error)
	LeaseJobs(context.Context, LeaseRequest) ([]domain.NotificationJob, error)
	LeaseJobsDetached(LeaseRequest) ([]domain.NotificationJob, error)
	ReleaseJob(context.Context, int64) error
	CompleteJob(context.Context, int64, time.Time) error
	RetryJob(context.Context, RetryJobRequest) error
	ListAudit(context.Context, int64, int) ([]domain.AuditEvent, error)
}

type IdempotencyRecord struct {
	ActorID     int64
	Key         string
	Fingerprint string
	Resource    string
	ResourceID  int64
	CreatedAt   time.Time
}

type ReportFilter struct {
	OrganizationID int64
	CallerID       int64
	CallerRole     domain.Role
	Statuses       []domain.ReportStatus
	Limit          int
	Offset         int
	SubmittedAfter *time.Time
}

type ReportPage struct {
	Items  []domain.Report `json:"items"`
	Total  int             `json:"total"`
	Limit  int             `json:"limit"`
	Offset int             `json:"offset"`
}

type LeaseRequest struct {
	Now       time.Time
	LeaseFor  time.Duration
	Limit     int
	MaxTrials int
}

type RetryJobRequest struct {
	ID          int64
	Now         time.Time
	AvailableAt time.Time
	LastError   string
	Permanent   bool
}
