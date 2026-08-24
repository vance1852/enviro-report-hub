package sqlite

import (
	"database/sql"
	"fmt"
	"time"

	"github.com/vance1852/enviro-report-hub/internal/domain"
)

const timeLayout = time.RFC3339Nano

func formatTime(value time.Time) string { return value.UTC().Format(timeLayout) }

func nullableTime(value *time.Time) any {
	if value == nil {
		return nil
	}
	return formatTime(*value)
}

func parseTime(raw string) (time.Time, error) {
	value, err := time.Parse(timeLayout, raw)
	if err != nil {
		return time.Time{}, fmt.Errorf("parse stored time %q: %w", raw, err)
	}
	return value.UTC(), nil
}

func parseNullableTime(raw sql.NullString) (*time.Time, error) {
	if !raw.Valid {
		return nil, nil
	}
	value, err := parseTime(raw.String)
	if err != nil {
		return nil, err
	}
	return &value, nil
}

type scanner interface {
	Scan(...any) error
}

func scanUser(row scanner) (domain.User, error) {
	var user domain.User
	var role string
	var active int
	var created, updated string
	err := row.Scan(&user.ID, &user.Organization, &user.Username, &user.DisplayName, &user.PasswordHash, &role, &active, &created, &updated)
	if err != nil {
		return domain.User{}, translate(err)
	}
	user.Role = domain.Role(role)
	user.Active = active == 1
	if user.CreatedAt, err = parseTime(created); err != nil {
		return domain.User{}, err
	}
	if user.UpdatedAt, err = parseTime(updated); err != nil {
		return domain.User{}, err
	}
	return user, nil
}

func scanReport(row scanner) (domain.Report, error) {
	var item domain.Report
	var severity, status string
	var submitted, updated string
	var resolved sql.NullString
	err := row.Scan(&item.ID, &item.OrganizationID, &item.ReporterID, &item.Title, &item.Description, &item.Location,
		&item.Category, &severity, &status, &item.Version, &submitted, &updated, &resolved)
	if err != nil {
		return domain.Report{}, translate(err)
	}
	item.Severity = domain.Severity(severity)
	item.Status = domain.ReportStatus(status)
	if item.SubmittedAt, err = parseTime(submitted); err != nil {
		return domain.Report{}, err
	}
	if item.UpdatedAt, err = parseTime(updated); err != nil {
		return domain.Report{}, err
	}
	if item.ResolvedAt, err = parseNullableTime(resolved); err != nil {
		return domain.Report{}, err
	}
	return item, nil
}

func scanInspection(row scanner) (domain.Inspection, error) {
	var item domain.Inspection
	var status, created, updated string
	var started, completed sql.NullString
	err := row.Scan(&item.ID, &item.ReportID, &item.InspectorID, &status, &item.Finding, &started, &completed, &item.Version, &created, &updated)
	if err != nil {
		return domain.Inspection{}, translate(err)
	}
	item.Status = domain.InspectionStatus(status)
	if item.StartedAt, err = parseNullableTime(started); err != nil {
		return domain.Inspection{}, err
	}
	if item.CompletedAt, err = parseNullableTime(completed); err != nil {
		return domain.Inspection{}, err
	}
	if item.CreatedAt, err = parseTime(created); err != nil {
		return domain.Inspection{}, err
	}
	if item.UpdatedAt, err = parseTime(updated); err != nil {
		return domain.Inspection{}, err
	}
	return item, nil
}

func scanEnforcement(row scanner) (domain.EnforcementAction, error) {
	var item domain.EnforcementAction
	var approved sql.NullInt64
	var status, due, created, updated string
	err := row.Scan(&item.ID, &item.ReportID, &item.InspectionID, &item.ProposedBy, &approved, &item.ActionType,
		&item.Rationale, &due, &status, &item.Version, &created, &updated)
	if err != nil {
		return domain.EnforcementAction{}, translate(err)
	}
	if approved.Valid {
		value := approved.Int64
		item.ApprovedBy = &value
	}
	item.Status = domain.EnforcementStatus(status)
	if item.DueAt, err = parseTime(due); err != nil {
		return domain.EnforcementAction{}, err
	}
	if item.CreatedAt, err = parseTime(created); err != nil {
		return domain.EnforcementAction{}, err
	}
	if item.UpdatedAt, err = parseTime(updated); err != nil {
		return domain.EnforcementAction{}, err
	}
	return item, nil
}
