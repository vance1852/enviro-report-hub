package sqlite

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/vance1852/enviro-report-hub/internal/domain"
	"github.com/vance1852/enviro-report-hub/internal/repository"
)

func (t *transaction) CreateJob(ctx context.Context, item domain.NotificationJob) (domain.NotificationJob, error) {
	result, err := t.tx.ExecContext(ctx, `INSERT INTO notification_jobs(
        topic, payload, status, attempts, available_at, lease_until, last_error, created_at, updated_at
    ) VALUES(?,?,?,?,?,?,?,?,?)`, item.Topic, item.Payload, item.Status, item.Attempts, formatTime(item.AvailableAt),
		nullableTime(item.LeaseUntil), item.LastError, formatTime(item.CreatedAt), formatTime(item.UpdatedAt))
	if err != nil {
		return domain.NotificationJob{}, translate(fmt.Errorf("insert notification job: %w", err))
	}
	item.ID, err = result.LastInsertId()
	if err != nil {
		return domain.NotificationJob{}, fmt.Errorf("notification job id: %w", err)
	}
	return item, nil
}

func (s *Store) LeaseJobs(ctx context.Context, request repository.LeaseRequest) ([]domain.NotificationJob, error) {
	return s.leaseJobs(ctx, request)
}

// LeaseJobsDetached leases jobs while ignoring the caller's context cancellation
// for the transaction itself: the lease must commit atomically so that the
// attempts increment is either fully applied or not at all, regardless of whether
// the caller's context has expired. Callers that observe cancellation after leasing
// are responsible for releasing jobs they will not deliver.
func (s *Store) LeaseJobsDetached(request repository.LeaseRequest) ([]domain.NotificationJob, error) {
	return s.leaseJobs(context.Background(), request)
}

func (s *Store) leaseJobs(ctx context.Context, request repository.LeaseRequest) ([]domain.NotificationJob, error) {
	if request.Limit <= 0 {
		request.Limit = 10
	}
	leaseUntil := request.Now.Add(request.LeaseFor)
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelSerializable})
	if err != nil {
		return nil, fmt.Errorf("begin lease transaction: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	rows, err := tx.QueryContext(ctx, `SELECT id FROM notification_jobs
        WHERE attempts < ? AND available_at <= ? AND (
            status = 'pending' OR (status = 'leased' AND lease_until <= ?)
        ) ORDER BY available_at, id LIMIT ?`, request.MaxTrials, formatTime(request.Now), formatTime(request.Now), request.Limit)
	if err != nil {
		return nil, fmt.Errorf("select lease candidates: %w", err)
	}
	ids := make([]int64, 0, request.Limit)
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			_ = rows.Close()
			return nil, fmt.Errorf("scan lease candidate: %w", err)
		}
		ids = append(ids, id)
	}
	if err := rows.Close(); err != nil {
		return nil, fmt.Errorf("close lease candidates: %w", err)
	}
	items := make([]domain.NotificationJob, 0, len(ids))
	for _, id := range ids {
		result, err := tx.ExecContext(ctx, `UPDATE notification_jobs SET status='leased', attempts=attempts+1, lease_until=?, updated_at=?
            WHERE id=? AND attempts < ? AND available_at <= ? AND (status='pending' OR (status='leased' AND lease_until <= ?))`,
			formatTime(leaseUntil), formatTime(request.Now), id, request.MaxTrials, formatTime(request.Now), formatTime(request.Now))
		if err != nil {
			return nil, fmt.Errorf("lease job %d: %w", id, err)
		}
		count, err := result.RowsAffected()
		if err != nil || count != 1 {
			continue
		}
		item, err := scanJob(tx.QueryRowContext(ctx, `SELECT id, topic, payload, status, attempts, available_at, lease_until, last_error, created_at, updated_at
            FROM notification_jobs WHERE id=?`, id))
		if err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit job leases: %w", err)
	}
	return items, nil
}

func scanJob(row scanner) (domain.NotificationJob, error) {
	var item domain.NotificationJob
	var status, available, created, updated string
	var lease sql.NullString
	err := row.Scan(&item.ID, &item.Topic, &item.Payload, &status, &item.Attempts, &available, &lease, &item.LastError, &created, &updated)
	if err != nil {
		return domain.NotificationJob{}, translate(err)
	}
	item.Status = domain.JobStatus(status)
	if item.AvailableAt, err = parseTime(available); err != nil {
		return domain.NotificationJob{}, err
	}
	if item.LeaseUntil, err = parseNullableTime(lease); err != nil {
		return domain.NotificationJob{}, err
	}
	if item.CreatedAt, err = parseTime(created); err != nil {
		return domain.NotificationJob{}, err
	}
	if item.UpdatedAt, err = parseTime(updated); err != nil {
		return domain.NotificationJob{}, err
	}
	return item, nil
}

// ReleaseJob returns a leased job to the pending queue without recording a
// delivery attempt. It reverts the attempts increment applied during lease so
// that a job interrupted before delivery remains fully recoverable.
func (s *Store) ReleaseJob(ctx context.Context, id int64) error {
	result, err := s.db.ExecContext(ctx, `UPDATE notification_jobs SET status='pending', attempts=attempts-1, lease_until=NULL, updated_at=?
        WHERE id=? AND status='leased'`, formatTime(time.Now().UTC()), id)
	if err != nil {
		return fmt.Errorf("release notification job: %w", err)
	}
	return requireChanged(result, domain.ErrConflict)
}

func (s *Store) CompleteJob(ctx context.Context, id int64, now time.Time) error {
	result, err := s.db.ExecContext(ctx, `UPDATE notification_jobs SET status='succeeded', lease_until=NULL, last_error='', updated_at=?
        WHERE id=? AND status='leased'`, formatTime(now), id)
	if err != nil {
		return fmt.Errorf("complete notification job: %w", err)
	}
	return requireChanged(result, domain.ErrConflict)
}

func (s *Store) RetryJob(ctx context.Context, request repository.RetryJobRequest) error {
	status := domain.JobPending
	if request.Permanent {
		status = domain.JobFailed
	}
	result, err := s.db.ExecContext(ctx, `UPDATE notification_jobs SET status=?, available_at=?, lease_until=NULL, last_error=?, updated_at=?
        WHERE id=? AND status='leased'`, status, formatTime(request.AvailableAt), request.LastError, formatTime(request.Now), request.ID)
	if err != nil {
		return fmt.Errorf("retry notification job: %w", err)
	}
	return requireChanged(result, domain.ErrConflict)
}
