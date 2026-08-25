package service

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/vance1852/enviro-report-hub/internal/clock"
	"github.com/vance1852/enviro-report-hub/internal/domain"
	"github.com/vance1852/enviro-report-hub/internal/repository"
	"github.com/vance1852/enviro-report-hub/internal/requestmeta"
	"github.com/vance1852/enviro-report-hub/internal/storage/sqlite"
)

type workflowFixture struct {
	store       *sqlite.Store
	clock       *clock.Fixed
	reports     *Reports
	inspections *Inspections
	enforcement *Enforcement
	queries     *Queries
	reporter    domain.Principal
	inspector   domain.Principal
	inspector2  domain.Principal
	supervisor  domain.Principal
}

func newWorkflowFixture(t *testing.T) workflowFixture {
	t.Helper()
	ctx := context.Background()
	store, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "workflow.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	now := time.Date(2026, 8, 24, 8, 0, 0, 0, time.UTC)
	current := &clock.Fixed{Value: now}
	org, err := store.CreateOrganization(ctx, domain.Organization{Name: "Coastal Environment Office", Code: "COAST", CreatedAt: now})
	if err != nil {
		t.Fatalf("create organization: %v", err)
	}
	createUser := func(username string, role domain.Role) domain.Principal {
		user, err := store.CreateUser(ctx, domain.User{Organization: org.ID, Username: username, DisplayName: username,
			PasswordHash: "not-used", Role: role, Active: true, CreatedAt: now, UpdatedAt: now})
		if err != nil {
			t.Fatalf("create user %s: %v", username, err)
		}
		return domain.Principal{UserID: user.ID, Organization: org.ID, Username: username, DisplayName: username, Role: role}
	}
	return workflowFixture{
		store: store, clock: current,
		reports: NewReports(store, current), inspections: NewInspections(store, current),
		enforcement: NewEnforcement(store, current), queries: NewQueries(store),
		reporter: createUser("reporter", domain.RoleReporter), inspector: createUser("inspector", domain.RoleInspector),
		inspector2: createUser("inspector-two", domain.RoleInspector), supervisor: createUser("supervisor", domain.RoleSupervisor),
	}
}

func validReportInput() domain.NewReport {
	return domain.NewReport{
		Title:       "Persistent chemical odor near river",
		Description: "Residents observed a persistent chemical odor and discolored water beside the river outlet.",
		Location:    "East river outlet",
		Category:    "water_pollution",
		Severity:    domain.SeverityHigh,
	}
}

func submitAndTriage(t *testing.T, f workflowFixture) domain.Report {
	t.Helper()
	ctx := requestmeta.WithRequestID(context.Background(), "request-submit")
	report, replay, err := f.reports.Submit(ctx, f.reporter, "report-key-0001", validReportInput())
	if err != nil || replay {
		t.Fatalf("submit report: %#v replay=%v err=%v", report, replay, err)
	}
	f.clock.Advance(time.Minute)
	report, err = f.reports.Triage(ctx, f.supervisor, report.ID, report.Version, domain.SeverityCritical, "Nearby drinking-water intake requires urgent inspection.")
	if err != nil {
		t.Fatalf("triage report: %v", err)
	}
	return report
}

func TestCompleteEnvironmentalEnforcementWorkflow(t *testing.T) {
	t.Parallel()
	f := newWorkflowFixture(t)
	ctx := requestmeta.WithRequestID(context.Background(), "workflow-001")
	report := submitAndTriage(t, f)
	if report.Status != domain.ReportTriaged || report.Severity != domain.SeverityCritical || report.Version != 2 {
		t.Fatalf("triaged report mismatch: %#v", report)
	}

	f.clock.Advance(time.Minute)
	inspection, err := f.reports.Assign(ctx, f.supervisor, report.ID, f.inspector.UserID, report.Version)
	if err != nil {
		t.Fatalf("assign: %v", err)
	}
	if inspection.Status != domain.InspectionPlanned || inspection.Version != 1 || inspection.InspectorID != f.inspector.UserID {
		t.Fatalf("planned inspection mismatch: %#v", inspection)
	}

	f.clock.Advance(time.Minute)
	inspection, err = f.inspections.Start(ctx, f.inspector, inspection.ID, inspection.Version)
	if err != nil {
		t.Fatalf("start inspection: %v", err)
	}
	if inspection.Status != domain.InspectionInProgress || inspection.StartedAt == nil {
		t.Fatalf("started inspection mismatch: %#v", inspection)
	}

	f.clock.Advance(time.Minute)
	evidence, err := f.inspections.AddEvidence(ctx, f.inspector, domain.Evidence{
		InspectionID: inspection.ID,
		Kind:         "laboratory_sample",
		URI:          "evidence://samples/river-001",
		Digest:       "b1946ac92492d2347c6235b4d2611184",
		Notes:        "Sealed water sample delivered to the accredited laboratory.",
	})
	if err != nil {
		t.Fatalf("add evidence: %v", err)
	}
	if evidence.ID == 0 || evidence.CreatedBy != f.inspector.UserID {
		t.Fatalf("evidence mismatch: %#v", evidence)
	}

	f.clock.Advance(time.Minute)
	finding := "Laboratory results confirmed pollutant concentrations above the permitted discharge threshold."
	inspection, err = f.inspections.Complete(ctx, f.inspector, inspection.ID, inspection.Version, finding)
	if err != nil {
		t.Fatalf("complete inspection: %v", err)
	}
	if inspection.Status != domain.InspectionCompleted || inspection.Finding != finding {
		t.Fatalf("completed inspection mismatch: %#v", inspection)
	}
	currentReport, err := f.queries.Report(ctx, f.supervisor, report.ID)
	if err != nil || currentReport.Status != domain.ReportReviewed {
		t.Fatalf("report was not moved to review: %#v %v", currentReport, err)
	}

	f.clock.Advance(time.Minute)
	action, err := f.enforcement.Propose(ctx, f.inspector, ProposeAction{
		InspectionID: inspection.ID,
		ActionType:   "remediation_order",
		Rationale:    "The operator must stop the discharge and remediate contaminated sediment.",
		DueAt:        f.clock.Now().Add(14 * 24 * time.Hour),
	})
	if err != nil {
		t.Fatalf("propose enforcement: %v", err)
	}
	if action.Status != domain.EnforcementDraft || action.Version != 1 {
		t.Fatalf("draft enforcement mismatch: %#v", action)
	}

	f.clock.Advance(time.Minute)
	action, err = f.enforcement.Approve(ctx, f.supervisor, action.ID, action.Version)
	if err != nil {
		t.Fatalf("approve enforcement: %v", err)
	}
	if action.Status != domain.EnforcementApproved || action.ApprovedBy == nil || *action.ApprovedBy != f.supervisor.UserID {
		t.Fatalf("approved enforcement mismatch: %#v", action)
	}
	currentReport, err = f.queries.Report(ctx, f.supervisor, report.ID)
	if err != nil || currentReport.Status != domain.ReportResolved || currentReport.ResolvedAt == nil {
		t.Fatalf("report was not resolved: %#v %v", currentReport, err)
	}

	audits, err := f.store.ListAudit(ctx, report.ID, 20)
	if err != nil {
		t.Fatalf("list report audit events: %v", err)
	}
	if len(audits) < 3 {
		t.Fatalf("report audit history too short: %#v", audits)
	}
	for _, event := range audits {
		if event.RequestID == "" || event.ActorID == 0 || event.Result != "success" {
			t.Fatalf("incomplete audit event: %#v", event)
		}
	}
}

func TestSubmitIsIdempotentAndRejectsFingerprintReuse(t *testing.T) {
	t.Parallel()
	f := newWorkflowFixture(t)
	ctx := requestmeta.WithRequestID(context.Background(), "idempotency-001")
	input := validReportInput()
	first, replay, err := f.reports.Submit(ctx, f.reporter, "stable-key-0001", input)
	if err != nil || replay {
		t.Fatalf("first submit: %#v replay=%v err=%v", first, replay, err)
	}
	second, replay, err := f.reports.Submit(ctx, f.reporter, "stable-key-0001", input)
	if err != nil || !replay {
		t.Fatalf("replay submit: %#v replay=%v err=%v", second, replay, err)
	}
	if first.ID != second.ID || first.Version != second.Version {
		t.Fatalf("idempotent responses differ: %#v %#v", first, second)
	}
	changed := input
	changed.Location = "West river outlet"
	if _, _, err := f.reports.Submit(ctx, f.reporter, "stable-key-0001", changed); !errors.Is(err, domain.ErrIdempotency) {
		t.Fatalf("changed request error = %v", err)
	}
	page, err := f.queries.Reports(ctx, f.reporter, repository.ReportFilter{Limit: 20})
	if err != nil {
		t.Fatalf("list reports: %v", err)
	}
	if page.Total != 1 || len(page.Items) != 1 {
		t.Fatalf("idempotency created duplicates: %#v", page)
	}
}

func TestSubmitIsIdempotentAcrossAccounts(t *testing.T) {
	t.Parallel()
	f := newWorkflowFixture(t)
	ctx := requestmeta.WithRequestID(context.Background(), "idempotency-cross-account")
	input := validReportInput()
	sharedKey := "shared-key-0001"

	first, firstReplay, err := f.reports.Submit(ctx, f.reporter, sharedKey, input)
	if err != nil || firstReplay {
		t.Fatalf("first reporter submit: %#v replay=%v err=%v", first, firstReplay, err)
	}

	secondReporter, err := f.store.CreateUser(context.Background(), domain.User{Organization: f.reporter.Organization, Username: "second-reporter",
		DisplayName: "Second Reporter", PasswordHash: "unused", Role: domain.RoleReporter, Active: true,
		CreatedAt: f.clock.Now(), UpdatedAt: f.clock.Now()})
	if err != nil {
		t.Fatalf("create second reporter: %v", err)
	}
	secondPrincipal := domain.Principal{UserID: secondReporter.ID, Organization: secondReporter.Organization,
		Username: secondReporter.Username, DisplayName: secondReporter.DisplayName, Role: domain.RoleReporter}

	second, secondReplay, err := f.reports.Submit(ctx, secondPrincipal, sharedKey, input)
	if err != nil || secondReplay {
		t.Fatalf("second reporter submit: %#v replay=%v err=%v", second, secondReplay, err)
	}
	if second.ID == first.ID || second.ReporterID != secondPrincipal.UserID {
		t.Fatalf("second reporter leaked first reporter's report: first=%#v second=%#v", first, second)
	}

	replay, replayFlag, err := f.reports.Submit(ctx, f.reporter, sharedKey, input)
	if err != nil || !replayFlag || replay.ID != first.ID {
		t.Fatalf("first reporter replay broke: replay=%#v flag=%v err=%v", replay, replayFlag, err)
	}
	replay2, replay2Flag, err := f.reports.Submit(ctx, secondPrincipal, sharedKey, input)
	if err != nil || !replay2Flag || replay2.ID != second.ID {
		t.Fatalf("second reporter replay broke: replay=%#v flag=%v err=%v", replay2, replay2Flag, err)
	}

	page, err := f.queries.Reports(context.Background(), f.reporter, repository.ReportFilter{Limit: 10})
	if err != nil || page.Total != 1 || page.Items[0].ID != first.ID {
		t.Fatalf("first reporter list leaked: %#v %v", page, err)
	}
	secondPage, err := f.queries.Reports(context.Background(), secondPrincipal, repository.ReportFilter{Limit: 10})
	if err != nil || secondPage.Total != 1 || secondPage.Items[0].ID != second.ID {
		t.Fatalf("second reporter list leaked: %#v %v", secondPage, err)
	}
}

func TestSubmitValidatesRoleKeyAndBusinessFields(t *testing.T) {
	t.Parallel()
	f := newWorkflowFixture(t)
	ctx := context.Background()
	if _, _, err := f.reports.Submit(ctx, f.inspector, "valid-key-0001", validReportInput()); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("inspector submit error = %v", err)
	}
	if _, _, err := f.reports.Submit(ctx, f.reporter, "short", validReportInput()); !errors.Is(err, domain.ErrInvalid) {
		t.Fatalf("short key error = %v", err)
	}
	invalid := validReportInput()
	invalid.Description = "too short"
	if _, _, err := f.reports.Submit(ctx, f.reporter, "valid-key-0002", invalid); !errors.Is(err, domain.ErrInvalid) {
		t.Fatalf("invalid input error = %v", err)
	}
	page, err := f.queries.Reports(ctx, f.reporter, repository.ReportFilter{Limit: 20})
	if err != nil || page.Total != 0 {
		t.Fatalf("invalid requests persisted data: %#v %v", page, err)
	}
}

func TestTriageRejectsWrongRoleVersionAndIllegalState(t *testing.T) {
	t.Parallel()
	f := newWorkflowFixture(t)
	report, _, err := f.reports.Submit(context.Background(), f.reporter, "triage-key-0001", validReportInput())
	if err != nil {
		t.Fatalf("submit: %v", err)
	}
	if _, err := f.reports.Triage(context.Background(), f.reporter, report.ID, report.Version, domain.SeverityHigh, "Reporter cannot triage."); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("wrong role error = %v", err)
	}
	if _, err := f.reports.Triage(context.Background(), f.supervisor, report.ID, report.Version+1, domain.SeverityHigh, "Wrong version."); !errors.Is(err, domain.ErrVersion) {
		t.Fatalf("wrong version error = %v", err)
	}
	triaged, err := f.reports.Triage(context.Background(), f.supervisor, report.ID, report.Version, domain.SeverityHigh, "Validated for investigation.")
	if err != nil {
		t.Fatalf("triage: %v", err)
	}
	if _, err := f.reports.Triage(context.Background(), f.supervisor, triaged.ID, triaged.Version, domain.SeverityHigh, "Already triaged."); !errors.Is(err, domain.ErrInvalidState) {
		t.Fatalf("repeat triage error = %v", err)
	}
}

func TestAssignmentChecksInspectorEligibilityAndOrganization(t *testing.T) {
	t.Parallel()
	f := newWorkflowFixture(t)
	report := submitAndTriage(t, f)
	if _, err := f.reports.Assign(context.Background(), f.reporter, report.ID, f.inspector.UserID, report.Version); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("reporter assignment error = %v", err)
	}
	if _, err := f.reports.Assign(context.Background(), f.supervisor, report.ID, f.reporter.UserID, report.Version); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("non-inspector assignment error = %v", err)
	}
	otherOrg, err := f.store.CreateOrganization(context.Background(), domain.Organization{Name: "Mountain Office", Code: "MOUNTAIN", CreatedAt: f.clock.Now()})
	if err != nil {
		t.Fatalf("create other organization: %v", err)
	}
	otherInspector, err := f.store.CreateUser(context.Background(), domain.User{Organization: otherOrg.ID, Username: "external-inspector",
		DisplayName: "External Inspector", PasswordHash: "unused", Role: domain.RoleInspector, Active: true,
		CreatedAt: f.clock.Now(), UpdatedAt: f.clock.Now()})
	if err != nil {
		t.Fatalf("create other inspector: %v", err)
	}
	if _, err := f.reports.Assign(context.Background(), f.supervisor, report.ID, otherInspector.ID, report.Version); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("cross-organization assignment error = %v", err)
	}
}

func TestConcurrentAssignmentHasSingleBusinessWinner(t *testing.T) {
	f := newWorkflowFixture(t)
	report := submitAndTriage(t, f)
	start := make(chan struct{})
	results := make(chan error, 2)
	var wg sync.WaitGroup
	for _, inspectorID := range []int64{f.inspector.UserID, f.inspector2.UserID} {
		wg.Add(1)
		go func(id int64) {
			defer wg.Done()
			<-start
			_, err := f.reports.Assign(context.Background(), f.supervisor, report.ID, id, report.Version)
			results <- err
		}(inspectorID)
	}
	close(start)
	wg.Wait()
	close(results)
	successes := 0
	failures := 0
	for err := range results {
		if err == nil {
			successes++
			continue
		}
		if errors.Is(err, domain.ErrVersion) || errors.Is(err, domain.ErrConflict) || errors.Is(err, domain.ErrUnavailable) {
			failures++
			continue
		}
		t.Fatalf("unexpected concurrent assignment error: %v", err)
	}
	if successes != 1 || failures != 1 {
		t.Fatalf("successes=%d failures=%d", successes, failures)
	}
}

func TestInspectionOwnershipEvidenceAndCompletionRules(t *testing.T) {
	t.Parallel()
	f := newWorkflowFixture(t)
	report := submitAndTriage(t, f)
	inspection, err := f.reports.Assign(context.Background(), f.supervisor, report.ID, f.inspector.UserID, report.Version)
	if err != nil {
		t.Fatalf("assign: %v", err)
	}
	if _, err := f.inspections.Start(context.Background(), f.inspector2, inspection.ID, inspection.Version); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("wrong inspector start error = %v", err)
	}
	inspection, err = f.inspections.Start(context.Background(), f.inspector, inspection.ID, inspection.Version)
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	if _, err := f.inspections.Complete(context.Background(), f.inspector, inspection.ID, inspection.Version,
		"The field investigation found a documented environmental violation."); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("completion without evidence error = %v", err)
	}
	if _, err := f.inspections.AddEvidence(context.Background(), f.inspector2, domain.Evidence{InspectionID: inspection.ID, Kind: "photo",
		URI: "evidence://photo/wrong-owner", Digest: "aaaaaaaaaaaaaaaa", Notes: "wrong owner"}); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("wrong inspector evidence error = %v", err)
	}
	evidence, err := f.inspections.AddEvidence(context.Background(), f.inspector, domain.Evidence{InspectionID: inspection.ID, Kind: "photo",
		URI: "evidence://photo/correct-owner", Digest: "bbbbbbbbbbbbbbbb", Notes: "correct owner"})
	if err != nil || evidence.ID == 0 {
		t.Fatalf("valid evidence: %#v %v", evidence, err)
	}
	completed, err := f.inspections.Complete(context.Background(), f.inspector, inspection.ID, inspection.Version,
		"The field investigation found a documented environmental violation.")
	if err != nil {
		t.Fatalf("complete with evidence: %v", err)
	}
	if _, err := f.inspections.AddEvidence(context.Background(), f.inspector, domain.Evidence{InspectionID: inspection.ID, Kind: "photo",
		URI: "evidence://photo/late", Digest: "cccccccccccccccc", Notes: "late"}); !errors.Is(err, domain.ErrInvalidState) {
		t.Fatalf("late evidence error = %v", err)
	}
	if _, err := f.inspections.Complete(context.Background(), f.inspector, completed.ID, completed.Version,
		"A second completion must not be accepted by the state machine."); !errors.Is(err, domain.ErrInvalidState) {
		t.Fatalf("repeat completion error = %v", err)
	}
}

func TestEnforcementRequiresCompletedInspectionAndSeparateApprover(t *testing.T) {
	t.Parallel()
	f := newWorkflowFixture(t)
	report := submitAndTriage(t, f)
	inspection, err := f.reports.Assign(context.Background(), f.supervisor, report.ID, f.inspector.UserID, report.Version)
	if err != nil {
		t.Fatalf("assign: %v", err)
	}
	input := ProposeAction{InspectionID: inspection.ID, ActionType: "remediation_order",
		Rationale: "A sufficiently detailed rationale for a remediation action.", DueAt: f.clock.Now().Add(24 * time.Hour)}
	if _, err := f.enforcement.Propose(context.Background(), f.inspector, input); !errors.Is(err, domain.ErrInvalidState) {
		t.Fatalf("proposal before completion error = %v", err)
	}
	inspection, _ = f.inspections.Start(context.Background(), f.inspector, inspection.ID, inspection.Version)
	_, _ = f.inspections.AddEvidence(context.Background(), f.inspector, domain.Evidence{InspectionID: inspection.ID, Kind: "sample",
		URI: "evidence://sample/action", Digest: "dddddddddddddddd", Notes: "sample"})
	inspection, err = f.inspections.Complete(context.Background(), f.inspector, inspection.ID, inspection.Version,
		"The completed inspection supports a formal remediation action.")
	if err != nil {
		t.Fatalf("complete: %v", err)
	}
	input.InspectionID = inspection.ID
	action, err := f.enforcement.Propose(context.Background(), f.inspector, input)
	if err != nil {
		t.Fatalf("propose: %v", err)
	}
	inspectorSupervisor := f.inspector
	inspectorSupervisor.Role = domain.RoleSupervisor
	if _, err := f.enforcement.Approve(context.Background(), inspectorSupervisor, action.ID, action.Version); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("self approval error = %v", err)
	}
	if _, err := f.enforcement.Approve(context.Background(), f.supervisor, action.ID, action.Version+1); !errors.Is(err, domain.ErrVersion) {
		t.Fatalf("wrong version approval error = %v", err)
	}
}

func TestQueriesEnforceReporterAndOrganizationIsolation(t *testing.T) {
	t.Parallel()
	f := newWorkflowFixture(t)
	report, _, err := f.reports.Submit(context.Background(), f.reporter, "query-key-0001", validReportInput())
	if err != nil {
		t.Fatalf("submit: %v", err)
	}
	secondUser, err := f.store.CreateUser(context.Background(), domain.User{Organization: f.reporter.Organization, Username: "second-reporter",
		DisplayName: "Second Reporter", PasswordHash: "unused", Role: domain.RoleReporter, Active: true,
		CreatedAt: f.clock.Now(), UpdatedAt: f.clock.Now()})
	if err != nil {
		t.Fatalf("create second reporter: %v", err)
	}
	secondPrincipal := domain.Principal{UserID: secondUser.ID, Organization: secondUser.Organization, Role: domain.RoleReporter}
	if _, err := f.queries.Report(context.Background(), secondPrincipal, report.ID); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("other reporter read error = %v", err)
	}
	page, err := f.queries.Reports(context.Background(), secondPrincipal, repository.ReportFilter{Limit: 10})
	if err != nil || page.Total != 0 {
		t.Fatalf("other reporter list leaked report: %#v %v", page, err)
	}
	supervisorPage, err := f.queries.Reports(context.Background(), f.supervisor, repository.ReportFilter{Limit: 10})
	if err != nil || supervisorPage.Total != 1 || supervisorPage.Items[0].ID != report.ID {
		t.Fatalf("supervisor list mismatch: %#v %v", supervisorPage, err)
	}
	foreign := f.supervisor
	foreign.Organization = 999999
	if _, err := f.queries.Report(context.Background(), foreign, report.ID); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("foreign organization read error = %v", err)
	}
}

func TestCanceledContextDoesNotPersistReport(t *testing.T) {
	t.Parallel()
	f := newWorkflowFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, _, err := f.reports.Submit(ctx, f.reporter, "cancel-key-0001", validReportInput())
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("submit error = %v, want canceled", err)
	}
	page, listErr := f.queries.Reports(context.Background(), f.reporter, repository.ReportFilter{Limit: 10})
	if listErr != nil || page.Total != 0 {
		t.Fatalf("canceled submit persisted data: %#v %v", page, listErr)
	}
}

func TestReportListPaginationAndStatusFilters(t *testing.T) {
	t.Parallel()
	f := newWorkflowFixture(t)
	for index := 0; index < 5; index++ {
		input := validReportInput()
		input.Title = fmt.Sprintf("Pollution report number %d", index)
		if _, _, err := f.reports.Submit(context.Background(), f.reporter, fmt.Sprintf("page-key-%04d", index), input); err != nil {
			t.Fatalf("submit %d: %v", index, err)
		}
		f.clock.Advance(time.Minute)
	}
	page, err := f.queries.Reports(context.Background(), f.reporter, repository.ReportFilter{Statuses: []domain.ReportStatus{domain.ReportSubmitted}, Limit: 2, Offset: 2})
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if page.Total != 5 || len(page.Items) != 2 || page.Offset != 2 {
		t.Fatalf("page mismatch: %#v", page)
	}
	if !page.Items[0].SubmittedAt.After(page.Items[1].SubmittedAt) {
		t.Fatalf("page is not newest-first: %#v", page.Items)
	}
}
