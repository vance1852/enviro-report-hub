package domain

import (
	"errors"
	"testing"
	"time"
)

func TestInspectionLifecycle(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 8, 24, 8, 0, 0, 0, time.UTC)
	inspection := Inspection{ID: 5, Status: InspectionPlanned, Version: 1, CreatedAt: now, UpdatedAt: now}
	if err := inspection.Start(now.Add(time.Hour)); err != nil {
		t.Fatalf("start: %v", err)
	}
	if inspection.Status != InspectionInProgress || inspection.StartedAt == nil {
		t.Fatalf("unexpected started inspection: %#v", inspection)
	}
	if inspection.Version != 2 {
		t.Fatalf("version after start = %d, want 2", inspection.Version)
	}
	finding := "The outfall was active and exceeded the documented discharge threshold."
	if err := inspection.Complete(finding, 2, now.Add(2*time.Hour)); err != nil {
		t.Fatalf("complete: %v", err)
	}
	if inspection.Status != InspectionCompleted || inspection.CompletedAt == nil {
		t.Fatalf("unexpected completed inspection: %#v", inspection)
	}
	if inspection.Finding != finding {
		t.Fatalf("finding = %q", inspection.Finding)
	}
	if inspection.Version != 3 {
		t.Fatalf("version after completion = %d, want 3", inspection.Version)
	}
}

func TestInspectionCompletionRequiresFindingAndEvidence(t *testing.T) {
	t.Parallel()
	now := time.Now().UTC()
	tests := []struct {
		name     string
		finding  string
		evidence int
		want     error
	}{
		{"missing finding", "short", 1, ErrInvalid},
		{"missing evidence", "A sufficiently detailed environmental inspection finding.", 0, ErrConflict},
		{"valid", "A sufficiently detailed environmental inspection finding.", 1, nil},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			inspection := Inspection{Status: InspectionInProgress, Version: 4, UpdatedAt: now}
			err := inspection.Complete(test.finding, test.evidence, now.Add(time.Minute))
			if test.want == nil {
				if err != nil {
					t.Fatalf("complete: %v", err)
				}
				return
			}
			if !errors.Is(err, test.want) {
				t.Fatalf("error = %v, want chain %v", err, test.want)
			}
			if inspection.Status != InspectionInProgress || inspection.Version != 4 {
				t.Fatalf("invalid completion mutated inspection: %#v", inspection)
			}
		})
	}
}

func TestInspectionCannotRestartOrCompleteTwice(t *testing.T) {
	t.Parallel()
	now := time.Now().UTC()
	completed := Inspection{Status: InspectionCompleted, Version: 3, UpdatedAt: now}
	if err := completed.Start(now.Add(time.Minute)); !errors.Is(err, ErrInvalidState) {
		t.Fatalf("restart error = %v", err)
	}
	if err := completed.Complete("A complete finding that is long enough for validation.", 1, now.Add(time.Minute)); !errors.Is(err, ErrInvalidState) {
		t.Fatalf("repeat completion error = %v", err)
	}
	cancelled := Inspection{Status: InspectionCancelled, Version: 2, UpdatedAt: now}
	if err := cancelled.Start(now.Add(time.Minute)); !errors.Is(err, ErrInvalidState) {
		t.Fatalf("cancelled start error = %v", err)
	}
}

func TestEvidenceValidation(t *testing.T) {
	t.Parallel()
	valid := Evidence{InspectionID: 4, Kind: "photo", URI: "evidence://photo/42", Digest: "1234567890abcdef", CreatedBy: 8}
	tests := []struct {
		name   string
		mutate func(*Evidence)
		field  string
	}{
		{"valid", func(*Evidence) {}, ""},
		{"missing inspection", func(v *Evidence) { v.InspectionID = 0 }, "inspection_id"},
		{"missing kind", func(v *Evidence) { v.Kind = "" }, "kind"},
		{"missing uri", func(v *Evidence) { v.URI = " " }, "uri"},
		{"short digest", func(v *Evidence) { v.Digest = "abc" }, "digest"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			value := valid
			test.mutate(&value)
			err := value.Validate()
			if test.field == "" {
				if err != nil {
					t.Fatalf("validate: %v", err)
				}
				return
			}
			var fieldErr FieldError
			if !errors.As(err, &fieldErr) || fieldErr.Field != test.field {
				t.Fatalf("error = %v, want field %s", err, test.field)
			}
		})
	}
}
