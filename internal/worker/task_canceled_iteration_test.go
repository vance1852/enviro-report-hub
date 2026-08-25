package worker

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/vance1852/enviro-report-hub/internal/repository"
)

func TestCanceledIterationDoesNotLeaseOrSend(t *testing.T) {
	store, current := workerStore(t)
	addJob(t, store, current.Now(), "inspection.assigned")
	sender := &scriptedSender{}
	notifier := NewNotifier(store, sender, current, testLogger(), time.Millisecond, time.Minute, 3)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := notifier.ProcessOnce(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled iteration error = %v, want context.Canceled", err)
	}
	if sender.calls != 0 {
		t.Fatalf("canceled iteration sent notifications: calls=%d", sender.calls)
	}
	jobs, err := store.LeaseJobs(context.Background(), repository.LeaseRequest{Now: current.Now(), LeaseFor: time.Minute, Limit: 10, MaxTrials: 3})
	if err != nil || len(jobs) != 1 {
		t.Fatalf("pending job was consumed after cancellation: jobs=%#v err=%v", jobs, err)
	}
}
