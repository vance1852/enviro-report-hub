package service

import (
	"context"
	"fmt"

	"github.com/vance1852/enviro-report-hub/internal/domain"
	"github.com/vance1852/enviro-report-hub/internal/repository"
)

type Queries struct {
	store repository.Store
}

func NewQueries(store repository.Store) *Queries { return &Queries{store: store} }

func (s *Queries) Report(ctx context.Context, actor domain.Principal, reportID int64) (domain.Report, error) {
	item, err := s.store.GetReport(ctx, reportID)
	if err != nil {
		return domain.Report{}, fmt.Errorf("get report: %w", err)
	}
	if item.OrganizationID != actor.Organization {
		return domain.Report{}, domain.ErrNotFound
	}
	if actor.Role == domain.RoleReporter && item.ReporterID != actor.UserID {
		return domain.Report{}, domain.ErrNotFound
	}
	return item, nil
}

func (s *Queries) Reports(ctx context.Context, actor domain.Principal, filter repository.ReportFilter) (repository.ReportPage, error) {
	filter.OrganizationID = actor.Organization
	filter.CallerID = actor.UserID
	filter.CallerRole = actor.Role
	page, err := s.store.ListReports(ctx, filter)
	if err != nil {
		return repository.ReportPage{}, fmt.Errorf("list reports: %w", err)
	}
	return page, nil
}

func (s *Queries) Evidence(ctx context.Context, actor domain.Principal, inspectionID int64) ([]domain.Evidence, error) {
	items, err := s.store.UnscopedEvidence(ctx, inspectionID)
	if err != nil {
		return nil, fmt.Errorf("list evidence: %w", err)
	}
	return items, nil
}
