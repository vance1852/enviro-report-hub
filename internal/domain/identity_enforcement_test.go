package domain

import (
	"errors"
	"testing"
	"time"
)

func TestRolesAndPrincipalAuthorization(t *testing.T) {
	t.Parallel()
	roles := []Role{RoleReporter, RoleInspector, RoleSupervisor}
	for _, role := range roles {
		if !role.Valid() {
			t.Fatalf("expected role %s to be valid", role)
		}
		principal := Principal{UserID: 1, Role: role}
		if err := principal.Require(role); err != nil {
			t.Fatalf("require own role %s: %v", role, err)
		}
	}
	if Role("administrator").Valid() {
		t.Fatal("unexpected administrator role")
	}
	reporter := Principal{Role: RoleReporter}
	if err := reporter.Require(RoleInspector, RoleSupervisor); !errors.Is(err, ErrForbidden) {
		t.Fatalf("authorization error = %v", err)
	}
}

func TestUserValidation(t *testing.T) {
	t.Parallel()
	valid := User{Organization: 1, Username: "inspector", DisplayName: "Field Inspector", Role: RoleInspector, Active: true}
	tests := []struct {
		name   string
		mutate func(*User)
		field  string
	}{
		{"valid", func(*User) {}, ""},
		{"organization", func(v *User) { v.Organization = 0 }, "organization_id"},
		{"username", func(v *User) { v.Username = " " }, "username"},
		{"display name", func(v *User) { v.DisplayName = "" }, "display_name"},
		{"role", func(v *User) { v.Role = "admin" }, "role"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			user := valid
			test.mutate(&user)
			err := user.Validate()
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

func TestSessionActiveAtHonorsExpiryAndRevocation(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 8, 24, 14, 0, 0, 0, time.UTC)
	session := Session{ExpiresAt: now.Add(time.Hour)}
	if !session.ActiveAt(now) {
		t.Fatal("fresh session should be active")
	}
	if session.ActiveAt(now.Add(time.Hour)) {
		t.Fatal("session should be inactive at exact expiry")
	}
	revoked := now.Add(-time.Minute)
	session.RevokedAt = &revoked
	if session.ActiveAt(now) {
		t.Fatal("revoked session should be inactive")
	}
}

func TestEnforcementDraftValidation(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 8, 24, 15, 0, 0, 0, time.UTC)
	valid := EnforcementAction{ReportID: 1, InspectionID: 2, ActionType: "remediation_order",
		Rationale: "Discharge samples exceeded the permitted pollutant threshold.", DueAt: now.Add(24 * time.Hour)}
	tests := []struct {
		name   string
		mutate func(*EnforcementAction)
		want   error
	}{
		{"valid", func(*EnforcementAction) {}, nil},
		{"report required", func(v *EnforcementAction) { v.ReportID = 0 }, ErrInvalid},
		{"inspection required", func(v *EnforcementAction) { v.InspectionID = 0 }, ErrInvalid},
		{"action required", func(v *EnforcementAction) { v.ActionType = "" }, ErrInvalid},
		{"rationale required", func(v *EnforcementAction) { v.Rationale = "brief" }, ErrInvalid},
		{"future due date", func(v *EnforcementAction) { v.DueAt = now }, ErrInvalid},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			value := valid
			test.mutate(&value)
			err := value.ValidateDraft(now)
			if test.want == nil && err != nil {
				t.Fatalf("validate: %v", err)
			}
			if test.want != nil && !errors.Is(err, test.want) {
				t.Fatalf("error = %v, want %v", err, test.want)
			}
		})
	}
}

func TestEnforcementApprovalRequiresIndependentSupervisorAndVersion(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 8, 24, 16, 0, 0, 0, time.UTC)
	t.Run("approve", func(t *testing.T) {
		action := EnforcementAction{ProposedBy: 5, Status: EnforcementDraft, Version: 3, UpdatedAt: now.Add(-time.Hour)}
		if err := action.Approve(8, 3, now); err != nil {
			t.Fatalf("approve: %v", err)
		}
		if action.Status != EnforcementApproved || action.ApprovedBy == nil || *action.ApprovedBy != 8 {
			t.Fatalf("unexpected approved action: %#v", action)
		}
		if action.Version != 4 || !action.UpdatedAt.Equal(now) {
			t.Fatalf("version/time not advanced: %#v", action)
		}
	})
	t.Run("version conflict", func(t *testing.T) {
		action := EnforcementAction{ProposedBy: 5, Status: EnforcementDraft, Version: 3}
		if err := action.Approve(8, 2, now); !errors.Is(err, ErrVersion) {
			t.Fatalf("error = %v", err)
		}
	})
	t.Run("separation of duties", func(t *testing.T) {
		action := EnforcementAction{ProposedBy: 5, Status: EnforcementDraft, Version: 3}
		if err := action.Approve(5, 3, now); !errors.Is(err, ErrConflict) {
			t.Fatalf("error = %v", err)
		}
	})
	t.Run("wrong state", func(t *testing.T) {
		action := EnforcementAction{ProposedBy: 5, Status: EnforcementApproved, Version: 3}
		if err := action.Approve(8, 3, now); !errors.Is(err, ErrInvalidState) {
			t.Fatalf("error = %v", err)
		}
	})
}

func TestClientErrorClassification(t *testing.T) {
	t.Parallel()
	clientErrors := []error{ErrNotFound, ErrUnauthorized, ErrForbidden, ErrConflict, ErrInvalid, ErrExpired, ErrVersion, ErrInvalidState, ErrIdempotency}
	for _, err := range clientErrors {
		if !IsClientError(err) {
			t.Fatalf("expected client error: %v", err)
		}
	}
	if IsClientError(ErrUnavailable) {
		t.Fatal("unavailable should remain a server/dependency error")
	}
}
