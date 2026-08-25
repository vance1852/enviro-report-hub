package worker

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"time"

	"github.com/vance1852/enviro-report-hub/internal/clock"
	"github.com/vance1852/enviro-report-hub/internal/domain"
	"github.com/vance1852/enviro-report-hub/internal/repository"
)

type Sender interface {
	Send(context.Context, string, string) error
}

type PermanentError struct {
	Err error
}

func (e PermanentError) Error() string { return "permanent notification failure: " + e.Err.Error() }
func (e PermanentError) Unwrap() error { return e.Err }

type Notifier struct {
	store       repository.Store
	sender      Sender
	clock       clock.Clock
	logger      *slog.Logger
	poll        time.Duration
	lease       time.Duration
	maxAttempts int
	batchSize   int
}

func NewNotifier(store repository.Store, sender Sender, current clock.Clock, logger *slog.Logger, poll, lease time.Duration, maxAttempts int) *Notifier {
	return &Notifier{store: store, sender: sender, clock: current, logger: logger, poll: poll, lease: lease, maxAttempts: maxAttempts, batchSize: 10}
}

func (n *Notifier) Run(ctx context.Context) error {
	ticker := time.NewTicker(n.poll)
	defer ticker.Stop()
	for {
		if err := n.ProcessOnce(ctx); err != nil && !errors.Is(err, context.Canceled) {
			n.logger.ErrorContext(ctx, "notification worker iteration failed", "error", err)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}

func (n *Notifier) ProcessOnce(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	now := n.clock.Now()
	jobs, err := n.store.LeaseJobsDetached(repository.LeaseRequest{Now: now, LeaseFor: n.lease, Limit: n.batchSize, MaxTrials: n.maxAttempts})
	if err != nil {
		return fmt.Errorf("lease notification jobs: %w", err)
	}
	var failures []error
	for _, job := range jobs {
		if err := n.process(ctx, job); err != nil {
			failures = append(failures, err)
		}
	}
	return errors.Join(failures...)
}

func (n *Notifier) process(ctx context.Context, job domain.NotificationJob) error {
	// Honor cancellation before delivery. A job leased while the worker was
	// still alive must not be sent once the process is shutting down; releasing
	// it returns the job to pending and reverts the lease's attempts bump so it
	// stays fully recoverable.
	if err := ctx.Err(); err != nil {
		return n.releaseJob(ctx, job.ID, err)
	}

	err := n.sender.Send(ctx, job.Topic, job.Payload)
	// If the worker was cancelled mid-flight, the delivery outcome is
	// untrustworthy: the sender may have produced a side effect it cannot
	// confirm, or may have returned a spurious success. Do not persist a
	// completion or retry; release the lease so the job is reprocessed later.
	if ctxErr := ctx.Err(); ctxErr != nil {
		return n.releaseJob(ctx, job.ID, ctxErr)
	}
	now := n.clock.Now()
	if err == nil {
		if completeErr := n.store.CompleteJob(ctx, job.ID, now); completeErr != nil {
			return fmt.Errorf("complete job %d: %w", job.ID, completeErr)
		}
		n.logger.InfoContext(ctx, "notification delivered", "job_id", job.ID, "topic", job.Topic, "attempt", job.Attempts)
		return nil
	}
	var permanent PermanentError
	isPermanent := errors.As(err, &permanent) || job.Attempts >= n.maxAttempts
	backoff := retryBackoff(job.Attempts)
	retryErr := n.store.RetryJob(ctx, repository.RetryJobRequest{
		ID: job.ID, Now: now, AvailableAt: now.Add(backoff), LastError: err.Error(), Permanent: isPermanent,
	})
	if retryErr != nil {
		return errors.Join(fmt.Errorf("send job %d: %w", job.ID, err), fmt.Errorf("persist retry: %w", retryErr))
	}
	if isPermanent {
		n.logger.ErrorContext(ctx, "notification permanently failed", "job_id", job.ID, "attempts", job.Attempts, "error", err)
	} else {
		n.logger.WarnContext(ctx, "notification scheduled for retry", "job_id", job.ID, "attempt", job.Attempts, "retry_at", now.Add(backoff), "error", err)
	}
	return fmt.Errorf("send job %d: %w", job.ID, err)
}

// releaseJob returns a leased job to the pending queue without consuming a
// delivery attempt. If the release itself fails (for example because the lease
// already expired and was reclaimed), the original cancellation error is still
// surfaced so the caller stops cleanly.
func (n *Notifier) releaseJob(ctx context.Context, jobID int64, cause error) error {
	if releaseErr := n.store.ReleaseJob(context.Background(), jobID); releaseErr != nil {
		n.logger.WarnContext(ctx, "notification job release failed", "job_id", jobID, "error", releaseErr)
	}
	return cause
}

func retryBackoff(attempt int) time.Duration {
	if attempt < 1 {
		attempt = 1
	}
	exponent := math.Min(float64(attempt-1), 6)
	return time.Duration(math.Pow(2, exponent)) * time.Second
}

type LogSender struct {
	Logger *slog.Logger
}

func (s LogSender) Send(ctx context.Context, topic, payload string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s.Logger.InfoContext(ctx, "notification emitted", "topic", topic, "payload_bytes", len(payload))
	return nil
}
