package sqlite

import (
	"context"
	"fmt"

	"github.com/vance1852/enviro-report-hub/internal/domain"
)

const enforcementColumns = `id, report_id, inspection_id, proposed_by, approved_by, action_type, rationale, due_at, status, version, created_at, updated_at`

func (s *Store) GetEnforcement(ctx context.Context, id int64) (domain.EnforcementAction, error) {
	return getEnforcement(ctx, s.db, id)
}

func (t *transaction) GetEnforcement(ctx context.Context, id int64) (domain.EnforcementAction, error) {
	return getEnforcement(ctx, t.tx, id)
}

func getEnforcement(ctx context.Context, q dbtx, id int64) (domain.EnforcementAction, error) {
	return scanEnforcement(q.QueryRowContext(ctx, `SELECT `+enforcementColumns+` FROM enforcement_actions WHERE id=?`, id))
}

func (t *transaction) CreateEnforcement(ctx context.Context, item domain.EnforcementAction) (domain.EnforcementAction, error) {
	result, err := t.tx.ExecContext(ctx, `INSERT INTO enforcement_actions(
        report_id, inspection_id, proposed_by, approved_by, action_type, rationale, due_at, status, version, created_at, updated_at
    ) VALUES(?,?,?,?,?,?,?,?,?,?,?)`, item.ReportID, item.InspectionID, item.ProposedBy, item.ApprovedBy, item.ActionType,
		item.Rationale, formatTime(item.DueAt), item.Status, item.Version, formatTime(item.CreatedAt), formatTime(item.UpdatedAt))
	if err != nil {
		return domain.EnforcementAction{}, translate(fmt.Errorf("insert enforcement: %w", err))
	}
	item.ID, err = result.LastInsertId()
	if err != nil {
		return domain.EnforcementAction{}, fmt.Errorf("enforcement id: %w", err)
	}
	return item, nil
}

func (t *transaction) UpdateEnforcement(ctx context.Context, item domain.EnforcementAction, expectedVersion int64) error {
	result, err := t.tx.ExecContext(ctx, `UPDATE enforcement_actions SET approved_by=?, status=?, version=?, updated_at=?
        WHERE id=? AND version=?`, item.ApprovedBy, item.Status, item.Version, formatTime(item.UpdatedAt), item.ID, expectedVersion)
	if err != nil {
		return translate(fmt.Errorf("update enforcement: %w", err))
	}
	return requireChanged(result, domain.ErrVersion)
}
