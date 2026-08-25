package worker

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/vance1852/enviro-report-hub/internal/clock"
	"github.com/vance1852/enviro-report-hub/internal/domain"
	"github.com/vance1852/enviro-report-hub/internal/repository"
	"github.com/vance1852/enviro-report-hub/internal/storage/sqlite"
)

type scriptedSender struct {
	mu       sync.Mutex
	results  []error
	calls    int
	topics   []string
	payloads []string
}

func (s *scriptedSender) Send(ctx context.Context, topic, payload string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls++
	s.topics = append(s.topics, topic)
	s.payloads = append(s.payloads, payload)
	if len(s.results) == 0 {
		return nil
	}
	result := s.results[0]
	s.results = s.results[1:]
	return result
}

func workerStore(t *testing.T) (*sqlite.Store, *clock.Fixed) {
	t.Helper()
	store, err := sqlite.Open(context.Background(), filepath.Join(t.TempDir(), "worker.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	current := &clock.Fixed{Value: time.Date(2026, 8, 24, 10, 0, 0, 0, time.UTC)}
	return store, current
}

func addJob(t *testing.T, store repository.Store, now time.Time, topic string) domain.NotificationJob {
	t.Helper()
	var job domain.NotificationJob
	err := store.WithTx(context.Background(), func(tx repository.Tx) error {
		var err error
		job, err = tx.CreateJob(context.Background(), domain.NotificationJob{Topic: topic, Payload: `{"resource_id":42}`,
			Status: domain.JobPending, AvailableAt: now, CreatedAt: now, UpdatedAt: now})
		return err
	})
	if err != nil {
		t.Fatalf("create job: %v", err)
	}
	return job
}

func testLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func TestNotifierCompletesSuccessfulJob(t *testing.T) {
	t.Parallel()
	store, current := workerStore(t)
	job := addJob(t, store, current.Now(), "report.submitted")
	sender := &scriptedSender{}
	notifier := NewNotifier(store, sender, current, testLogger(), time.Millisecond, time.Minute, 3)
	if err := notifier.ProcessOnce(context.Background()); err != nil {
		t.Fatalf("process once: %v", err)
	}
	if sender.calls != 1 || sender.topics[0] != "report.submitted" {
		t.Fatalf("sender calls = %#v", sender)
	}
	jobs, err := store.LeaseJobs(context.Background(), repository.LeaseRequest{Now: current.Now().Add(time.Hour), LeaseFor: time.Minute, Limit: 10, MaxTrials: 3})
	if err != nil {
		t.Fatalf("lease after completion: %v", err)
	}
	if len(jobs) != 0 {
		t.Fatalf("completed job %d was leased again: %#v", job.ID, jobs)
	}
}

func TestNotifierRetriesTransientFailureWithBackoff(t *testing.T) {
	t.Parallel()
	store, current := workerStore(t)
	addJob(t, store, current.Now(), "inspection.assigned")
	sender := &scriptedSender{results: []error{errors.New("temporary transport outage"), nil}}
	notifier := NewNotifier(store, sender, current, testLogger(), time.Millisecond, time.Minute, 3)
	if err := notifier.ProcessOnce(context.Background()); err == nil {
		t.Fatal("expected transient send error")
	}
	if sender.calls != 1 {
		t.Fatalf("calls after first iteration = %d", sender.calls)
	}
	if err := notifier.ProcessOnce(context.Background()); err != nil {
		t.Fatalf("job should not be available before backoff: %v", err)
	}
	if sender.calls != 1 {
		t.Fatalf("job retried before backoff, calls=%d", sender.calls)
	}
	current.Advance(time.Second)
	if err := notifier.ProcessOnce(context.Background()); err != nil {
		t.Fatalf("retry iteration: %v", err)
	}
	if sender.calls != 2 {
		t.Fatalf("calls after retry = %d", sender.calls)
	}
}

func TestNotifierStopsRetryingPermanentFailure(t *testing.T) {
	t.Parallel()
	store, current := workerStore(t)
	addJob(t, store, current.Now(), "enforcement.approved")
	sender := &scriptedSender{results: []error{PermanentError{Err: errors.New("recipient rejected")}}}
	notifier := NewNotifier(store, sender, current, testLogger(), time.Millisecond, time.Minute, 5)
	if err := notifier.ProcessOnce(context.Background()); err == nil {
		t.Fatal("expected permanent send error")
	}
	current.Advance(24 * time.Hour)
	if err := notifier.ProcessOnce(context.Background()); err != nil {
		t.Fatalf("permanently failed job should no longer run: %v", err)
	}
	if sender.calls != 1 {
		t.Fatalf("permanent failure retried, calls=%d", sender.calls)
	}
}

func TestNotifierMarksFailurePermanentAtAttemptLimit(t *testing.T) {
	t.Parallel()
	store, current := workerStore(t)
	addJob(t, store, current.Now(), "report.submitted")
	sender := &scriptedSender{results: []error{errors.New("first"), errors.New("second")}}
	notifier := NewNotifier(store, sender, current, testLogger(), time.Millisecond, time.Minute, 2)
	if err := notifier.ProcessOnce(context.Background()); err == nil {
		t.Fatal("expected first failure")
	}
	current.Advance(time.Second)
	if err := notifier.ProcessOnce(context.Background()); err == nil {
		t.Fatal("expected second failure")
	}
	current.Advance(time.Hour)
	if err := notifier.ProcessOnce(context.Background()); err != nil {
		t.Fatalf("attempt-limited job should be terminal: %v", err)
	}
	if sender.calls != 2 {
		t.Fatalf("calls = %d, want 2", sender.calls)
	}
}

func TestNotifierRunHonorsCancellation(t *testing.T) {
	t.Parallel()
	store, current := workerStore(t)
	sender := &scriptedSender{}
	notifier := NewNotifier(store, sender, current, testLogger(), time.Millisecond, time.Minute, 3)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- notifier.Run(ctx) }()
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("run error = %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("worker did not stop after cancellation")
	}
}

func TestNotifierCancelledMidFlightReleasesJobForRecovery(t *testing.T) {
	t.Parallel()
	store, current := workerStore(t)
	addJob(t, store, current.Now(), "inspection.assigned")
	sender := &scriptedSender{}
	notifier := NewNotifier(store, sender, current, testLogger(), time.Millisecond, time.Minute, 3)

	// Lease the batch on a still-alive context, then cancel before delivery.
	leaseCtx, cancel := context.WithCancel(context.Background())
	jobs, err := store.LeaseJobs(leaseCtx, repository.LeaseRequest{Now: current.Now(), LeaseFor: time.Minute, Limit: 10, MaxTrials: 3})
	if err != nil || len(jobs) != 1 {
		t.Fatalf("lease jobs: %#v %v", jobs, err)
	}
	cancel()

	for _, job := range jobs {
		if err := notifier.process(leaseCtx, job); !errors.Is(err, context.Canceled) {
			t.Fatalf("process error = %v, want canceled", err)
		}
	}
	if sender.calls != 0 {
		t.Fatalf("sender invoked during shutdown, calls=%d", sender.calls)
	}

	// The job must be re-leasable at full attempt budget: cancellation must not
	// consume the attempt or persist a completion.
	again, err := store.LeaseJobs(context.Background(), repository.LeaseRequest{Now: current.Now(), LeaseFor: time.Minute, Limit: 10, MaxTrials: 3})
	if err != nil || len(again) != 1 || again[0].Attempts != 1 || again[0].Status != domain.JobLeased {
		t.Fatalf("released job not fully recoverable: %#v %v", again, err)
	}
}

func TestProcessOnceSkipsLeasingWhenCancelled(t *testing.T) {
	t.Parallel()
	store, current := workerStore(t)
	addJob(t, store, current.Now(), "inspection.assigned")
	sender := &scriptedSender{}
	notifier := NewNotifier(store, sender, current, testLogger(), time.Millisecond, time.Minute, 3)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := notifier.ProcessOnce(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("process once error = %v, want canceled", err)
	}
	if sender.calls != 0 {
		t.Fatalf("sender invoked despite cancellation, calls=%d", sender.calls)
	}
	// No lease consumed: the job is still pending and immediately deliverable.
	leased, err := store.LeaseJobs(context.Background(), repository.LeaseRequest{Now: current.Now(), LeaseFor: time.Minute, Limit: 10, MaxTrials: 3})
	if err != nil || len(leased) != 1 || leased[0].Attempts != 1 {
		t.Fatalf("job consumed during shutdown: %#v %v", leased, err)
	}
}

func TestRetryBackoffIsBounded(t *testing.T) {
	t.Parallel()
	tests := []struct {
		attempt int
		want    time.Duration
	}{
		{0, time.Second},
		{1, time.Second},
		{2, 2 * time.Second},
		{3, 4 * time.Second},
		{7, 64 * time.Second},
		{20, 64 * time.Second},
	}
	for _, test := range tests {
		if got := retryBackoff(test.attempt); got != test.want {
			t.Errorf("retryBackoff(%d) = %s, want %s", test.attempt, got, test.want)
		}
	}
}
