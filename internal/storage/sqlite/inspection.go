package sqlite

import (
	"context"
	"fmt"

	"github.com/vance1852/enviro-report-hub/internal/domain"
)

const inspectionColumns = `id, report_id, inspector_id, status, finding, started_at, completed_at, version, created_at, updated_at`

func (s *Store) GetInspection(ctx context.Context, id int64) (domain.Inspection, error) {
	return getInspection(ctx, s.db, id)
}

func (t *transaction) GetInspection(ctx context.Context, id int64) (domain.Inspection, error) {
	return getInspection(ctx, t.tx, id)
}

func getInspection(ctx context.Context, q dbtx, id int64) (domain.Inspection, error) {
	return scanInspection(q.QueryRowContext(ctx, `SELECT `+inspectionColumns+` FROM inspections WHERE id=?`, id))
}

func (t *transaction) CreateInspection(ctx context.Context, item domain.Inspection) (domain.Inspection, error) {
	result, err := t.tx.ExecContext(ctx, `INSERT INTO inspections(
        report_id, inspector_id, status, finding, started_at, completed_at, version, created_at, updated_at
    ) VALUES(?,?,?,?,?,?,?,?,?)`, item.ReportID, item.InspectorID, item.Status, item.Finding,
		nullableTime(item.StartedAt), nullableTime(item.CompletedAt), item.Version, formatTime(item.CreatedAt), formatTime(item.UpdatedAt))
	if err != nil {
		return domain.Inspection{}, translate(fmt.Errorf("insert inspection: %w", err))
	}
	item.ID, err = result.LastInsertId()
	if err != nil {
		return domain.Inspection{}, fmt.Errorf("inspection id: %w", err)
	}
	return item, nil
}

func (t *transaction) UpdateInspection(ctx context.Context, item domain.Inspection, expectedVersion int64) error {
	result, err := t.tx.ExecContext(ctx, `UPDATE inspections SET status=?, finding=?, started_at=?, completed_at=?, version=?, updated_at=?
        WHERE id=? AND version=?`, item.Status, item.Finding, nullableTime(item.StartedAt), nullableTime(item.CompletedAt),
		item.Version, formatTime(item.UpdatedAt), item.ID, expectedVersion)
	if err != nil {
		return translate(fmt.Errorf("update inspection: %w", err))
	}
	return requireChanged(result, domain.ErrVersion)
}

func (t *transaction) CountEvidence(ctx context.Context, inspectionID int64) (int, error) {
	var count int
	if err := t.tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM evidence WHERE inspection_id=?`, inspectionID).Scan(&count); err != nil {
		return 0, fmt.Errorf("count evidence: %w", err)
	}
	return count, nil
}

func (t *transaction) CreateEvidence(ctx context.Context, item domain.Evidence) (domain.Evidence, error) {
	result, err := t.tx.ExecContext(ctx, `INSERT INTO evidence(inspection_id, kind, uri, digest, notes, created_by, created_at)
        VALUES(?,?,?,?,?,?,?)`, item.InspectionID, item.Kind, item.URI, item.Digest, item.Notes, item.CreatedBy, formatTime(item.CreatedAt))
	if err != nil {
		return domain.Evidence{}, translate(fmt.Errorf("insert evidence: %w", err))
	}
	item.ID, err = result.LastInsertId()
	if err != nil {
		return domain.Evidence{}, fmt.Errorf("evidence id: %w", err)
	}
	return item, nil
}

func (s *Store) EvidenceByDigest(ctx context.Context, inspectionID int64, digest string) (domain.Evidence, error) {
	var item domain.Evidence
	var created string
	err := s.db.QueryRowContext(ctx, `SELECT id, inspection_id, kind, uri, digest, notes, created_by, created_at
        FROM evidence WHERE inspection_id=? AND digest=?`, inspectionID, digest).Scan(
		&item.ID, &item.InspectionID, &item.Kind, &item.URI, &item.Digest, &item.Notes, &item.CreatedBy, &created)
	if err != nil {
		return domain.Evidence{}, translate(fmt.Errorf("get evidence by digest: %w", err))
	}
	item.CreatedAt, err = parseTime(created)
	if err != nil {
		return domain.Evidence{}, err
	}
	return item, nil
}

func (s *Store) ListEvidence(ctx context.Context, inspectionID int64) ([]domain.Evidence, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, inspection_id, kind, uri, digest, notes, created_by, created_at
        FROM evidence WHERE inspection_id=? ORDER BY id`, inspectionID)
	if err != nil {
		return nil, fmt.Errorf("list evidence: %w", err)
	}
	defer rows.Close()
	items := make([]domain.Evidence, 0)
	for rows.Next() {
		var item domain.Evidence
		var created string
		if err := rows.Scan(&item.ID, &item.InspectionID, &item.Kind, &item.URI, &item.Digest, &item.Notes, &item.CreatedBy, &created); err != nil {
			return nil, fmt.Errorf("scan evidence: %w", err)
		}
		item.CreatedAt, err = parseTime(created)
		if err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}
