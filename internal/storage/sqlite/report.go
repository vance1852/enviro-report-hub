package sqlite

import (
	"context"
	"database/sql"
	"fmt"
	"strings"

	"github.com/vance1852/enviro-report-hub/internal/domain"
	"github.com/vance1852/enviro-report-hub/internal/repository"
)

const reportColumns = `id, organization_id, reporter_id, title, description, location, category, severity, status, version, submitted_at, updated_at, resolved_at`

func (s *Store) GetReport(ctx context.Context, id int64) (domain.Report, error) {
	return getReport(ctx, s.db, id)
}

func (t *transaction) GetReport(ctx context.Context, id int64) (domain.Report, error) {
	return getReport(ctx, t.tx, id)
}

func getReport(ctx context.Context, q dbtx, id int64) (domain.Report, error) {
	return scanReport(q.QueryRowContext(ctx, `SELECT `+reportColumns+` FROM reports WHERE id = ?`, id))
}

func (t *transaction) CreateReport(ctx context.Context, item domain.Report) (domain.Report, error) {
	result, err := t.tx.ExecContext(ctx, `INSERT INTO reports(
        organization_id, reporter_id, title, description, location, category, severity, status, version, submitted_at, updated_at, resolved_at
    ) VALUES(?,?,?,?,?,?,?,?,?,?,?,?)`, item.OrganizationID, item.ReporterID, item.Title, item.Description, item.Location,
		item.Category, item.Severity, item.Status, item.Version, formatTime(item.SubmittedAt), formatTime(item.UpdatedAt), nullableTime(item.ResolvedAt))
	if err != nil {
		return domain.Report{}, translate(fmt.Errorf("insert report: %w", err))
	}
	item.ID, err = result.LastInsertId()
	if err != nil {
		return domain.Report{}, fmt.Errorf("report id: %w", err)
	}
	return item, nil
}

func (t *transaction) UpdateReport(ctx context.Context, item domain.Report, expectedVersion int64) error {
	result, err := t.tx.ExecContext(ctx, `UPDATE reports SET status=?, version=?, updated_at=?, resolved_at=? WHERE id=? AND version=?`,
		item.Status, item.Version, formatTime(item.UpdatedAt), nullableTime(item.ResolvedAt), item.ID, expectedVersion)
	if err != nil {
		return translate(fmt.Errorf("update report: %w", err))
	}
	return requireChanged(result, domain.ErrVersion)
}

func (t *transaction) AddReportEvent(ctx context.Context, event domain.ReportEvent) error {
	_, err := t.tx.ExecContext(ctx, `INSERT INTO report_events(report_id, actor_id, from_status, to_status, note, created_at)
        VALUES(?,?,?,?,?,?)`, event.ReportID, event.ActorID, event.From, event.To, event.Note, formatTime(event.CreatedAt))
	if err != nil {
		return translate(fmt.Errorf("insert report event: %w", err))
	}
	return nil
}

func (t *transaction) CreateAssignment(ctx context.Context, assignment domain.Assignment) (domain.Assignment, error) {
	result, err := t.tx.ExecContext(ctx, `INSERT INTO assignments(report_id, inspector_id, assigned_by, assigned_at, released_at)
        VALUES(?,?,?,?,?)`, assignment.ReportID, assignment.InspectorID, assignment.AssignedBy, formatTime(assignment.AssignedAt), nullableTime(assignment.ReleasedAt))
	if err != nil {
		return domain.Assignment{}, translate(fmt.Errorf("insert assignment: %w", err))
	}
	assignment.ID, err = result.LastInsertId()
	if err != nil {
		return domain.Assignment{}, fmt.Errorf("assignment id: %w", err)
	}
	return assignment, nil
}

func (t *transaction) ActiveAssignment(ctx context.Context, reportID int64) (domain.Assignment, error) {
	var item domain.Assignment
	var assigned string
	var released sql.NullString
	err := t.tx.QueryRowContext(ctx, `SELECT id, report_id, inspector_id, assigned_by, assigned_at, released_at
        FROM assignments WHERE report_id=? AND released_at IS NULL`, reportID).Scan(&item.ID, &item.ReportID, &item.InspectorID, &item.AssignedBy, &assigned, &released)
	if err != nil {
		return domain.Assignment{}, translate(err)
	}
	if item.AssignedAt, err = parseTime(assigned); err != nil {
		return domain.Assignment{}, err
	}
	if item.ReleasedAt, err = parseNullableTime(released); err != nil {
		return domain.Assignment{}, err
	}
	return item, nil
}

func (s *Store) ListReports(ctx context.Context, filter repository.ReportFilter) (repository.ReportPage, error) {
	if filter.Limit <= 0 {
		filter.Limit = 25
	}
	if filter.Limit > 100 {
		filter.Limit = 100
	}
	if filter.Offset < 0 {
		filter.Offset = 0
	}
	where := []string{"organization_id = ?"}
	args := []any{filter.OrganizationID}
	if filter.CallerRole == domain.RoleReporter {
		where = append(where, "reporter_id = ?")
		args = append(args, filter.CallerID)
	}
	if len(filter.Statuses) > 0 {
		marks := make([]string, len(filter.Statuses))
		for i, status := range filter.Statuses {
			marks[i] = "?"
			args = append(args, status)
		}
		where = append(where, "status IN ("+strings.Join(marks, ",")+")")
	}
	if filter.SubmittedAfter != nil {
		where = append(where, "submitted_at >= ?")
		args = append(args, formatTime(*filter.SubmittedAfter))
	}
	clause := strings.Join(where, " AND ")
	countClause := clause
	countArgs := args
	if filter.UnfilteredTotal && len(filter.Statuses) > 0 {
		countClause = "organization_id = ?"
		countArgs = []any{filter.OrganizationID}
		if filter.CallerRole == domain.RoleReporter {
			countClause += " AND reporter_id = ?"
			countArgs = append(countArgs, filter.CallerID)
		}
	}
	var total int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM reports WHERE `+countClause, countArgs...).Scan(&total); err != nil {
		return repository.ReportPage{}, fmt.Errorf("count reports: %w", err)
	}
	queryArgs := append(append([]any{}, args...), filter.Limit, filter.Offset)
	rows, err := s.db.QueryContext(ctx, `SELECT `+reportColumns+` FROM reports WHERE `+clause+` ORDER BY submitted_at DESC, id DESC LIMIT ? OFFSET ?`, queryArgs...)
	if err != nil {
		return repository.ReportPage{}, fmt.Errorf("list reports: %w", err)
	}
	defer rows.Close()
	items := make([]domain.Report, 0, filter.Limit)
	for rows.Next() {
		item, scanErr := scanReport(rows)
		if scanErr != nil {
			return repository.ReportPage{}, scanErr
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return repository.ReportPage{}, fmt.Errorf("iterate reports: %w", err)
	}
	return repository.ReportPage{Items: items, Total: total, Limit: filter.Limit, Offset: filter.Offset}, nil
}

func requireChanged(result sql.Result, fallback error) error {
	count, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("read affected rows: %w", err)
	}
	if count != 1 {
		return fallback
	}
	return nil
}

func (t *transaction) GetIdempotency(ctx context.Context, actorID int64, key string) (repository.IdempotencyRecord, error) {
	var item repository.IdempotencyRecord
	var created string
	err := t.tx.QueryRowContext(ctx, `SELECT actor_id, idempotency_key, fingerprint, resource_type, resource_id, created_at
        FROM idempotency_keys WHERE actor_id=? AND idempotency_key=?`, actorID, key).Scan(&item.ActorID, &item.Key,
		&item.Fingerprint, &item.Resource, &item.ResourceID, &created)
	if err != nil {
		return repository.IdempotencyRecord{}, translate(err)
	}
	item.CreatedAt, err = parseTime(created)
	return item, err
}

func (t *transaction) PutIdempotency(ctx context.Context, item repository.IdempotencyRecord) error {
	_, err := t.tx.ExecContext(ctx, `INSERT INTO idempotency_keys(actor_id, idempotency_key, fingerprint, resource_type, resource_id, created_at)
        VALUES(?,?,?,?,?,?)`, item.ActorID, item.Key, item.Fingerprint, item.Resource, item.ResourceID, formatTime(item.CreatedAt))
	if err != nil {
		return translate(fmt.Errorf("insert idempotency record: %w", err))
	}
	return nil
}
