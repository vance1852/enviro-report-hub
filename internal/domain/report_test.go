package domain

import (
	"errors"
	"testing"
	"time"
)

func TestNewReportValidation(t *testing.T) {
	t.Parallel()
	valid := NewReport{
		Title:       "Illegal wastewater discharge",
		Description: "Dark wastewater is flowing from an industrial drain into the public canal.",
		Location:    "North canal gate",
		Category:    "water",
		Severity:    SeverityHigh,
	}
	tests := []struct {
		name   string
		mutate func(*NewReport)
		field  string
	}{
		{"valid", func(*NewReport) {}, ""},
		{"short title", func(v *NewReport) { v.Title = "bad" }, "title"},
		{"long title", func(v *NewReport) { v.Title = string(make([]byte, 161)) }, "title"},
		{"short description", func(v *NewReport) { v.Description = "too short" }, "description"},
		{"missing location", func(v *NewReport) { v.Location = "  " }, "location"},
		{"missing category", func(v *NewReport) { v.Category = "" }, "category"},
		{"invalid severity", func(v *NewReport) { v.Severity = "urgent" }, "severity"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			input := valid
			test.mutate(&input)
			err := input.Validate()
			if test.field == "" {
				if err != nil {
					t.Fatalf("expected valid report, got %v", err)
				}
				return
			}
			var fieldErr FieldError
			if !errors.As(err, &fieldErr) {
				t.Fatalf("expected FieldError, got %T %v", err, err)
			}
			if fieldErr.Field != test.field {
				t.Fatalf("field = %q, want %q", fieldErr.Field, test.field)
			}
			if !errors.Is(err, ErrInvalid) {
				t.Fatalf("expected ErrInvalid in chain: %v", err)
			}
		})
	}
}

func TestReportStateMachineAllowsDocumentedLifecycle(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 8, 24, 9, 0, 0, 0, time.UTC)
	report := Report{ID: 10, Status: ReportSubmitted, Version: 1, SubmittedAt: now, UpdatedAt: now}
	steps := []ReportStatus{ReportTriaged, ReportAssigned, ReportInspecting, ReportReviewed, ReportResolved}
	for index, next := range steps {
		now = now.Add(time.Minute)
		if err := report.Transition(next, now); err != nil {
			t.Fatalf("transition %d to %s: %v", index, next, err)
		}
		if report.Status != next {
			t.Fatalf("status = %s, want %s", report.Status, next)
		}
		if report.Version != int64(index+2) {
			t.Fatalf("version = %d, want %d", report.Version, index+2)
		}
		if !report.UpdatedAt.Equal(now) {
			t.Fatalf("updated at = %s, want %s", report.UpdatedAt, now)
		}
	}
	if report.ResolvedAt == nil || !report.ResolvedAt.Equal(now) {
		t.Fatalf("resolved time was not recorded: %#v", report.ResolvedAt)
	}
}

func TestReportStateMachineRejectsIllegalTransitionsWithoutMutation(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 8, 24, 10, 0, 0, 0, time.UTC)
	tests := []struct {
		from ReportStatus
		to   ReportStatus
	}{
		{ReportSubmitted, ReportAssigned},
		{ReportTriaged, ReportReviewed},
		{ReportAssigned, ReportResolved},
		{ReportInspecting, ReportResolved},
		{ReportReviewed, ReportAssigned},
		{ReportResolved, ReportTriaged},
		{ReportRejected, ReportSubmitted},
	}
	for _, test := range tests {
		t.Run(string(test.from)+"_to_"+string(test.to), func(t *testing.T) {
			report := Report{ID: 1, Status: test.from, Version: 7, UpdatedAt: now}
			err := report.Transition(test.to, now.Add(time.Hour))
			if !errors.Is(err, ErrInvalidState) {
				t.Fatalf("expected invalid state, got %v", err)
			}
			if report.Status != test.from || report.Version != 7 || !report.UpdatedAt.Equal(now) {
				t.Fatalf("failed transition mutated report: %#v", report)
			}
		})
	}
}

func TestReportMayReturnFromReviewToInspection(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 8, 24, 11, 0, 0, 0, time.UTC)
	report := Report{Status: ReportReviewed, Version: 4, UpdatedAt: now}
	if err := report.Transition(ReportInspecting, now.Add(time.Minute)); err != nil {
		t.Fatalf("return to inspection: %v", err)
	}
	if report.Status != ReportInspecting || report.Version != 5 {
		t.Fatalf("unexpected report after return: %#v", report)
	}
}

func TestRejectedReportRecordsResolutionTime(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 8, 24, 12, 0, 0, 0, time.UTC)
	report := Report{Status: ReportSubmitted, Version: 1, UpdatedAt: now.Add(-time.Hour)}
	if err := report.Transition(ReportRejected, now); err != nil {
		t.Fatalf("reject report: %v", err)
	}
	if report.ResolvedAt == nil || !report.ResolvedAt.Equal(now) {
		t.Fatalf("rejection did not store resolution time: %#v", report.ResolvedAt)
	}
}
