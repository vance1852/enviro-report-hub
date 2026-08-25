package worker

import (
	"context"
	"testing"
	"time"
)

func TestNotifierCompletesEachLeasedJobByIdentity(t *testing.T) {
	store, current := workerStore(t)
	addJob(t, store, current.Now(), "report.status.changed")
	addJob(t, store, current.Now(), "report.status.changed")
	sender := &scriptedSender{}
	notifier := NewNotifier(store, sender, current, testLogger(), time.Millisecond, time.Minute, 3)
	if err := notifier.ProcessOnce(context.Background()); err != nil {
		t.Fatalf("deliver initial batch: %v", err)
	}
	if sender.calls != 2 {
		t.Fatalf("initial delivery count = %d, want 2", sender.calls)
	}
	current.Advance(2 * time.Minute)
	if err := notifier.ProcessOnce(context.Background()); err != nil {
		t.Fatalf("process after lease recovery window: %v", err)
	}
	if sender.calls != 2 {
		t.Fatalf("successfully delivered job was sent again after recovery: calls=%d", sender.calls)
	}
}
