package sqlite

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/vance1852/enviro-report-hub/internal/domain"
	"github.com/vance1852/enviro-report-hub/internal/repository"
)

type fixture struct {
	store      *Store
	org        domain.Organization
	reporter   domain.User
	inspector  domain.User
	supervisor domain.User
	now        time.Time
}

func newFixture(t *testing.T) fixture {
	t.Helper()
	ctx := context.Background()
	store, err := Open(ctx, filepath.Join(t.TempDir(), "fixture.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	now := time.Date(2026, 8, 24, 8, 0, 0, 0, time.UTC)
	org, err := store.CreateOrganization(ctx, domain.Organization{Name: "River Basin Bureau", Code: "RIVER", CreatedAt: now})
	if err != nil {
		t.Fatalf("create organization: %v", err)
	}
	createUser := func(username string, role domain.Role) domain.User {
		user, err := store.CreateUser(ctx, domain.User{Organization: org.ID, Username: username, DisplayName: username + " display",
			PasswordHash: "not-used-in-storage-tests", Role: role, Active: true, CreatedAt: now, UpdatedAt: now})
		if err != nil {
			t.Fatalf("create user %s: %v", username, err)
		}
		return user
	}
	return fixture{store: store, org: org, reporter: createUser("reporter", domain.RoleReporter),
		inspector: createUser("inspector", domain.RoleInspector), supervisor: createUser("supervisor", domain.RoleSupervisor), now: now}
}

func (f fixture) createReport(t *testing.T, status domain.ReportStatus) domain.Report {
	t.Helper()
	var created domain.Report
	err := f.store.WithTx(context.Background(), func(tx repository.Tx) error {
		var err error
		created, err = tx.CreateReport(context.Background(), domain.Report{OrganizationID: f.org.ID, ReporterID: f.reporter.ID,
			Title: "Waste discharge near canal", Description: "A detailed report about wastewater entering the north canal.",
			Location: "North canal", Category: "water", Severity: domain.SeverityHigh, Status: status,
			Version: 1, SubmittedAt: f.now, UpdatedAt: f.now})
		return err
	})
	if err != nil {
		t.Fatalf("create report: %v", err)
	}
	return created
}

func TestOpenAppliesMigrationsAndEnablesForeignKeys(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	if err := f.store.Ping(context.Background()); err != nil {
		t.Fatalf("ping: %v", err)
	}
	rows, err := f.store.db.QueryContext(context.Background(), `SELECT name FROM sqlite_master WHERE type='table' ORDER BY name`)
	if err != nil {
		t.Fatalf("list tables: %v", err)
	}
	defer rows.Close()
	tables := map[string]bool{}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatalf("scan table: %v", err)
		}
		tables[name] = true
	}
	required := []string{"schema_migrations", "organizations", "users", "sessions", "reports", "report_events",
		"assignments", "inspections", "evidence", "enforcement_actions", "notification_jobs", "idempotency_keys", "audit_events"}
	for _, name := range required {
		if !tables[name] {
			t.Errorf("required table %s is absent", name)
		}
	}
	var migrations int
	if err := f.store.db.QueryRowContext(context.Background(), `SELECT COUNT(*) FROM schema_migrations`).Scan(&migrations); err != nil {
		t.Fatalf("count migrations: %v", err)
	}
	if migrations != 1 {
		t.Fatalf("migration count = %d, want 1", migrations)
	}
}

func TestMigrationIsIdempotentAcrossRestart(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "restart.db")
	ctx := context.Background()
	first, err := Open(ctx, path)
	if err != nil {
		t.Fatalf("first open: %v", err)
	}
	org, err := first.CreateOrganization(ctx, domain.Organization{Name: "Air Office", Code: "AIR", CreatedAt: time.Now().UTC()})
	if err != nil {
		t.Fatalf("create organization: %v", err)
	}
	if err := first.Close(); err != nil {
		t.Fatalf("first close: %v", err)
	}
	second, err := Open(ctx, path)
	if err != nil {
		t.Fatalf("second open: %v", err)
	}
	defer second.Close()
	var name string
	if err := second.db.QueryRowContext(ctx, `SELECT name FROM organizations WHERE id=?`, org.ID).Scan(&name); err != nil {
		t.Fatalf("read persistent organization: %v", err)
	}
	if name != "Air Office" {
		t.Fatalf("organization name = %q", name)
	}
	var count int
	if err := second.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM schema_migrations`).Scan(&count); err != nil {
		t.Fatalf("count migrations: %v", err)
	}
	if count != 1 {
		t.Fatalf("migration count after restart = %d", count)
	}
}

func TestForeignKeyViolationRollsBackTransaction(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	err := f.store.WithTx(context.Background(), func(tx repository.Tx) error {
		report, err := tx.CreateReport(context.Background(), domain.Report{OrganizationID: f.org.ID, ReporterID: f.reporter.ID,
			Title: "Valid report", Description: "Description is sufficiently long for this storage test.", Location: "Canal",
			Category: "water", Severity: domain.SeverityMedium, Status: domain.ReportSubmitted, Version: 1, SubmittedAt: f.now, UpdatedAt: f.now})
		if err != nil {
			return err
		}
		return tx.AddReportEvent(context.Background(), domain.ReportEvent{ReportID: report.ID, ActorID: 999999,
			To: domain.ReportSubmitted, Note: "invalid actor", CreatedAt: f.now})
	})
	if err == nil {
		t.Fatal("expected foreign key failure")
	}
	var count int
	if scanErr := f.store.db.QueryRowContext(context.Background(), `SELECT COUNT(*) FROM reports`).Scan(&count); scanErr != nil {
		t.Fatalf("count reports: %v", scanErr)
	}
	if count != 0 {
		t.Fatalf("transaction left %d reports after rollback", count)
	}
}

func TestWithTxRollsBackExplicitFailure(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	sentinel := errors.New("audit storage unavailable")
	err := f.store.WithTx(context.Background(), func(tx repository.Tx) error {
		_, createErr := tx.CreateReport(context.Background(), domain.Report{OrganizationID: f.org.ID, ReporterID: f.reporter.ID,
			Title: "Rolled back report", Description: "Description is sufficiently long for rollback coverage.", Location: "Factory",
			Category: "air", Severity: domain.SeverityHigh, Status: domain.ReportSubmitted, Version: 1, SubmittedAt: f.now, UpdatedAt: f.now})
		if createErr != nil {
			return createErr
		}
		return sentinel
	})
	if !errors.Is(err, sentinel) {
		t.Fatalf("error = %v, want sentinel", err)
	}
	var count int
	_ = f.store.db.QueryRowContext(context.Background(), `SELECT COUNT(*) FROM reports`).Scan(&count)
	if count != 0 {
		t.Fatalf("rollback retained %d reports", count)
	}
}

func TestUserAndSessionLifecycle(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	ctx := context.Background()
	byName, err := f.store.UserByUsername(ctx, f.reporter.Username)
	if err != nil {
		t.Fatalf("user by username: %v", err)
	}
	byID, err := f.store.UserByID(ctx, f.reporter.ID)
	if err != nil {
		t.Fatalf("user by id: %v", err)
	}
	if byName.ID != byID.ID || byName.Role != domain.RoleReporter || !byName.Active {
		t.Fatalf("user round trip mismatch: %#v %#v", byName, byID)
	}
	session, err := f.store.CreateSession(ctx, domain.Session{UserID: f.reporter.ID, TokenHash: "session-hash",
		ExpiresAt: f.now.Add(time.Hour), CreatedAt: f.now, LastSeen: f.now})
	if err != nil {
		t.Fatalf("create session: %v", err)
	}
	loadedSession, loadedUser, err := f.store.SessionByHash(ctx, "session-hash")
	if err != nil {
		t.Fatalf("load session: %v", err)
	}
	if loadedSession.ID != session.ID || loadedUser.ID != f.reporter.ID {
		t.Fatalf("session round trip mismatch: %#v %#v", loadedSession, loadedUser)
	}
	touched := f.now.Add(5 * time.Minute)
	if err := f.store.TouchSession(ctx, session.ID, touched); err != nil {
		t.Fatalf("touch session: %v", err)
	}
	loadedSession, _, _ = f.store.SessionByHash(ctx, "session-hash")
	if !loadedSession.LastSeen.Equal(touched) {
		t.Fatalf("last seen = %s, want %s", loadedSession.LastSeen, touched)
	}
	if err := f.store.RevokeSession(ctx, session.ID, touched.Add(time.Minute)); err != nil {
		t.Fatalf("revoke session: %v", err)
	}
	loadedSession, _, _ = f.store.SessionByHash(ctx, "session-hash")
	if loadedSession.RevokedAt == nil {
		t.Fatal("revocation was not persisted")
	}
}

func TestExpiredSessionsAreRevokedInBulk(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	ctx := context.Background()
	for index, expiry := range []time.Time{f.now.Add(-time.Hour), f.now, f.now.Add(time.Hour)} {
		_, err := f.store.CreateSession(ctx, domain.Session{UserID: f.reporter.ID, TokenHash: fmt.Sprintf("hash-%d", index),
			ExpiresAt: expiry, CreatedAt: f.now.Add(-2 * time.Hour), LastSeen: f.now.Add(-2 * time.Hour)})
		if err != nil {
			t.Fatalf("create session %d: %v", index, err)
		}
	}
	count, err := f.store.RevokeExpiredSessions(ctx, f.now)
	if err != nil {
		t.Fatalf("revoke expired: %v", err)
	}
	if count != 2 {
		t.Fatalf("revoked = %d, want 2", count)
	}
	active, _, err := f.store.SessionByHash(ctx, "hash-2")
	if err != nil || active.RevokedAt != nil {
		t.Fatalf("future session should remain active: %#v %v", active, err)
	}
}

func TestOptimisticReportUpdateAllowsOnlyOneWinner(t *testing.T) {
	f := newFixture(t)
	report := f.createReport(t, domain.ReportTriaged)
	start := make(chan struct{})
	var successes atomic.Int64
	var conflicts atomic.Int64
	var wg sync.WaitGroup
	for index := 0; index < 2; index++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			err := f.store.WithTx(context.Background(), func(tx repository.Tx) error {
				current, err := tx.GetReport(context.Background(), report.ID)
				if err != nil {
					return err
				}
				expected := report.Version
				current.Status = domain.ReportAssigned
				current.Version = expected + 1
				current.UpdatedAt = f.now.Add(time.Minute)
				return tx.UpdateReport(context.Background(), current, expected)
			})
			if err == nil {
				successes.Add(1)
			} else if errors.Is(err, domain.ErrVersion) || errors.Is(err, domain.ErrUnavailable) {
				conflicts.Add(1)
			} else {
				t.Errorf("unexpected update error: %v", err)
			}
		}()
	}
	close(start)
	wg.Wait()
	if successes.Load() != 1 || conflicts.Load() != 1 {
		t.Fatalf("successes=%d conflicts=%d", successes.Load(), conflicts.Load())
	}
}

func TestReportPaginationUsesSameFilterForCountAndRows(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	statuses := []domain.ReportStatus{domain.ReportSubmitted, domain.ReportTriaged, domain.ReportSubmitted, domain.ReportResolved, domain.ReportSubmitted}
	for index, status := range statuses {
		var created domain.Report
		err := f.store.WithTx(context.Background(), func(tx repository.Tx) error {
			var err error
			created, err = tx.CreateReport(context.Background(), domain.Report{OrganizationID: f.org.ID, ReporterID: f.reporter.ID,
				Title: fmt.Sprintf("Report number %d", index), Description: "A sufficiently detailed report for pagination and filtering behavior.",
				Location: "Zone", Category: "water", Severity: domain.SeverityMedium, Status: status, Version: 1,
				SubmittedAt: f.now.Add(time.Duration(index) * time.Minute), UpdatedAt: f.now})
			return err
		})
		if err != nil || created.ID == 0 {
			t.Fatalf("create report %d: %#v %v", index, created, err)
		}
	}
	page, err := f.store.ListReports(context.Background(), repository.ReportFilter{OrganizationID: f.org.ID, CallerID: f.reporter.ID,
		CallerRole: domain.RoleReporter, Statuses: []domain.ReportStatus{domain.ReportSubmitted}, Limit: 2, Offset: 1})
	if err != nil {
		t.Fatalf("list reports: %v", err)
	}
	if page.Total != 3 || len(page.Items) != 2 || page.Limit != 2 || page.Offset != 1 {
		t.Fatalf("unexpected page: %#v", page)
	}
	for _, item := range page.Items {
		if item.Status != domain.ReportSubmitted || item.ReporterID != f.reporter.ID {
			t.Fatalf("filter mismatch: %#v", item)
		}
	}
}

func TestEvidenceUniquenessAndRoundTrip(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	report := f.createReport(t, domain.ReportAssigned)
	var inspection domain.Inspection
	err := f.store.WithTx(context.Background(), func(tx repository.Tx) error {
		var err error
		inspection, err = tx.CreateInspection(context.Background(), domain.Inspection{ReportID: report.ID, InspectorID: f.inspector.ID,
			Status: domain.InspectionInProgress, Version: 1, CreatedAt: f.now, UpdatedAt: f.now})
		if err != nil {
			return err
		}
		_, err = tx.CreateEvidence(context.Background(), domain.Evidence{InspectionID: inspection.ID, Kind: "sample", URI: "evidence://sample/1",
			Digest: "0123456789abcdef", Notes: "water sample", CreatedBy: f.inspector.ID, CreatedAt: f.now})
		return err
	})
	if err != nil {
		t.Fatalf("create inspection/evidence: %v", err)
	}
	items, err := f.store.ListEvidence(context.Background(), inspection.ID)
	if err != nil || len(items) != 1 {
		t.Fatalf("list evidence: %#v %v", items, err)
	}
	err = f.store.WithTx(context.Background(), func(tx repository.Tx) error {
		_, err := tx.CreateEvidence(context.Background(), domain.Evidence{InspectionID: inspection.ID, Kind: "sample", URI: "evidence://sample/duplicate",
			Digest: "0123456789abcdef", Notes: "duplicate", CreatedBy: f.inspector.ID, CreatedAt: f.now})
		return err
	})
	if !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("duplicate evidence error = %v", err)
	}
}

func TestNotificationLeaseRetryAndCompletion(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	var job domain.NotificationJob
	err := f.store.WithTx(context.Background(), func(tx repository.Tx) error {
		var err error
		job, err = tx.CreateJob(context.Background(), domain.NotificationJob{Topic: "report.submitted", Payload: `{"report_id":1}`,
			Status: domain.JobPending, AvailableAt: f.now, CreatedAt: f.now, UpdatedAt: f.now})
		return err
	})
	if err != nil {
		t.Fatalf("create job: %v", err)
	}
	leased, err := f.store.LeaseJobs(context.Background(), repository.LeaseRequest{Now: f.now, LeaseFor: time.Minute, Limit: 10, MaxTrials: 3})
	if err != nil || len(leased) != 1 {
		t.Fatalf("lease jobs: %#v %v", leased, err)
	}
	if leased[0].ID != job.ID || leased[0].Attempts != 1 || leased[0].Status != domain.JobLeased {
		t.Fatalf("unexpected lease: %#v", leased[0])
	}
	retryAt := f.now.Add(2 * time.Minute)
	if err := f.store.RetryJob(context.Background(), repository.RetryJobRequest{ID: job.ID, Now: f.now,
		AvailableAt: retryAt, LastError: "temporary", Permanent: false}); err != nil {
		t.Fatalf("retry job: %v", err)
	}
	tooEarly, err := f.store.LeaseJobs(context.Background(), repository.LeaseRequest{Now: f.now.Add(time.Minute), LeaseFor: time.Minute, Limit: 10, MaxTrials: 3})
	if err != nil || len(tooEarly) != 0 {
		t.Fatalf("job leased before availability: %#v %v", tooEarly, err)
	}
	leased, err = f.store.LeaseJobs(context.Background(), repository.LeaseRequest{Now: retryAt, LeaseFor: time.Minute, Limit: 10, MaxTrials: 3})
	if err != nil || len(leased) != 1 || leased[0].Attempts != 2 {
		t.Fatalf("second lease: %#v %v", leased, err)
	}
	if err := f.store.CompleteJob(context.Background(), job.ID, retryAt); err != nil {
		t.Fatalf("complete job: %v", err)
	}
	remaining, err := f.store.LeaseJobs(context.Background(), repository.LeaseRequest{Now: retryAt.Add(time.Hour), LeaseFor: time.Minute, Limit: 10, MaxTrials: 3})
	if err != nil || len(remaining) != 0 {
		t.Fatalf("completed job leased again: %#v %v", remaining, err)
	}
}

func TestExpiredJobLeaseIsRecoveredAfterRestartWindow(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	err := f.store.WithTx(context.Background(), func(tx repository.Tx) error {
		_, err := tx.CreateJob(context.Background(), domain.NotificationJob{Topic: "inspection.assigned", Payload: `{}`,
			Status: domain.JobPending, AvailableAt: f.now, CreatedAt: f.now, UpdatedAt: f.now})
		return err
	})
	if err != nil {
		t.Fatalf("create job: %v", err)
	}
	first, err := f.store.LeaseJobs(context.Background(), repository.LeaseRequest{Now: f.now, LeaseFor: time.Minute, Limit: 1, MaxTrials: 5})
	if err != nil || len(first) != 1 {
		t.Fatalf("first lease: %#v %v", first, err)
	}
	duringLease, _ := f.store.LeaseJobs(context.Background(), repository.LeaseRequest{Now: f.now.Add(30 * time.Second), LeaseFor: time.Minute, Limit: 1, MaxTrials: 5})
	if len(duringLease) != 0 {
		t.Fatalf("active lease was stolen: %#v", duringLease)
	}
	afterLease, err := f.store.LeaseJobs(context.Background(), repository.LeaseRequest{Now: f.now.Add(time.Minute), LeaseFor: time.Minute, Limit: 1, MaxTrials: 5})
	if err != nil || len(afterLease) != 1 || afterLease[0].Attempts != 2 {
		t.Fatalf("expired lease was not recovered: %#v %v", afterLease, err)
	}
}

func TestContextCancellationPreventsTransactionWork(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	called := false
	err := f.store.WithTx(ctx, func(repository.Tx) error {
		called = true
		return nil
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v, want canceled", err)
	}
	if called {
		t.Fatal("transaction callback ran after context cancellation")
	}
}
