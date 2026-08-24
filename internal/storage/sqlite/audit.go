package sqlite

import (
	"context"
	"fmt"

	"github.com/vance1852/enviro-report-hub/internal/domain"
)

func (t *transaction) CreateAudit(ctx context.Context, item domain.AuditEvent) error {
	_, err := t.tx.ExecContext(ctx, `INSERT INTO audit_events(
        actor_id, action, object_type, object_id, result, request_id, details, created_at
    ) VALUES(?,?,?,?,?,?,?,?)`, item.ActorID, item.Action, item.ObjectType, item.ObjectID, item.Result,
		item.RequestID, item.Details, formatTime(item.CreatedAt))
	if err != nil {
		return translate(fmt.Errorf("insert audit event: %w", err))
	}
	return nil
}

func (s *Store) ListAudit(ctx context.Context, objectID int64, limit int) ([]domain.AuditEvent, error) {
	if limit <= 0 || limit > 100 {
		limit = 50
	}
	rows, err := s.db.QueryContext(ctx, `SELECT id, actor_id, action, object_type, object_id, result, request_id, details, created_at
        FROM audit_events WHERE object_id=? ORDER BY created_at DESC, id DESC LIMIT ?`, objectID, limit)
	if err != nil {
		return nil, fmt.Errorf("list audit events: %w", err)
	}
	defer rows.Close()
	items := make([]domain.AuditEvent, 0, limit)
	for rows.Next() {
		var item domain.AuditEvent
		var created string
		if err := rows.Scan(&item.ID, &item.ActorID, &item.Action, &item.ObjectType, &item.ObjectID, &item.Result,
			&item.RequestID, &item.Details, &created); err != nil {
			return nil, fmt.Errorf("scan audit event: %w", err)
		}
		item.CreatedAt, err = parseTime(created)
		if err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}
