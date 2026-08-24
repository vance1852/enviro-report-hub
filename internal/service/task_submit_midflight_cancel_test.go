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

type cancelAfterReportStore struct {
	repository.Store
	cancel context.CancelFunc
}

func (s cancelAfterReportStore) WithTx(ctx context.Context, fn func(repository.Tx) error) error {
	return s.Store.WithTx(ctx, func(tx repository.Tx) error {
		return fn(cancelAfterReportTx{Tx: tx, cancel: s.cancel})
	})
}

type cancelAfterReportTx struct {
	repository.Tx
	cancel context.CancelFunc
}

func (tx cancelAfterReportTx) CreateReport(ctx context.Context, report domain.Report) (domain.Report, error) {
	created, err := tx.Tx.CreateReport(ctx, report)
	if err == nil {
		tx.cancel()
	}
	return created, err
}

func TestCanceledSubmissionRollsBackAfterFirstWrite(t *testing.T) {
	now := time.Date(2026, 8, 24, 9, 30, 0, 0, time.UTC)
	store, err := sqlite.Open(context.Background(), filepath.Join(t.TempDir(), "report.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })

	organization, err := store.CreateOrganization(context.Background(), domain.Organization{
		Name: "River Basin Office", Code: "RIVER-CANCEL", CreatedAt: now,
	})
	if err != nil {
		t.Fatalf("create organization: %v", err)
	}
	reporter, err := store.CreateUser(context.Background(), domain.User{
		Organization: organization.ID,
		Username:     "canceled.reporter",
		DisplayName:  "Canceled Reporter",
		PasswordHash: "unused-in-service-test",
		Role:         domain.RoleReporter,
		Active:       true,
		CreatedAt:    now,
		UpdatedAt:    now,
	})
	if err != nil {
		t.Fatalf("create reporter: %v", err)
	}
	principal := domain.Principal{
		UserID: reporter.ID, Organization: organization.ID, Username: reporter.Username, Role: domain.RoleReporter,
	}
	input := domain.NewReport{
		Title:       "Chemical discharge visible beside the river intake",
		Description: "A dark discharge has continued from the factory outfall and is moving toward the public water intake.",
		Location:    "North River industrial outfall",
		Category:    "water",
		Severity:    domain.SeverityHigh,
	}

	ctx, cancel := context.WithCancel(context.Background())
	interrupted := NewReports(cancelAfterReportStore{Store: store, cancel: cancel}, &clock.Fixed{Value: now})
	_, _, err = interrupted.Submit(ctx, principal, "midflight-cancel-0001", input)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("submission error = %v, want context cancellation", err)
	}

	page, err := NewQueries(store).Reports(context.Background(), principal, repository.ReportFilter{Limit: 10})
	if err != nil {
		t.Fatalf("list reports after cancellation: %v", err)
	}
	if page.Total != 0 || len(page.Items) != 0 {
		t.Fatalf("canceled transaction remained visible: total=%d items=%#v", page.Total, page.Items)
	}

	created, replay, err := NewReports(store, &clock.Fixed{Value: now.Add(time.Minute)}).Submit(
		context.Background(), principal, "midflight-cancel-0001", input,
	)
	if err != nil {
		t.Fatalf("submit after rollback: %v", err)
	}
	if replay || created.ID <= 0 || created.Status != domain.ReportSubmitted {
		t.Fatalf("valid retry did not create a new report: replay=%v report=%#v", replay, created)
	}
}
