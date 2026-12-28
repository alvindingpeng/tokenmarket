package task

import (
	"context"
	"sync/atomic"
	"testing"
	"time"
)

func TestStopAndWaitCancelsContextAndLeaderGuard(t *testing.T) {
	// Reset scheduler state cleanly for this test.
	tasksMu.Lock()
	tasks = make(map[string]*taskEntry)
	specs = make(map[string]Spec)
	running = true
	stopped.Store(false)
	stoppedCh = make(chan struct{})
	schedulerCtx, schedulerCancel = context.WithCancel(context.Background())
	tasksMu.Unlock()

	var skippedCalls atomic.Int32
	LeaderGuard = func() bool { return false }
	defer func() { LeaderGuard = nil }()

	e := &taskEntry{
		name:     "guarded",
		interval: time.Second,
		stopCh:   make(chan struct{}),
		updateCh: make(chan time.Duration, 1),
		spec: Spec{
			Name:     "guarded",
			Interval: func() time.Duration { return time.Second },
			Fn: func() error {
				skippedCalls.Add(1)
				return nil
			},
		},
	}
	startRun(e)
	time.Sleep(30 * time.Millisecond)
	if skippedCalls.Load() != 0 {
		t.Fatalf("expected LeaderGuard=false to skip execution, got %d", skippedCalls.Load())
	}

	LeaderGuard = func() bool { return true }
	ctx := Context()
	started := make(chan struct{})
	canceled := make(chan struct{})
	longEntry := &taskEntry{
		name:     "long-sleep",
		interval: time.Hour,
		stopCh:   make(chan struct{}),
		updateCh: make(chan time.Duration, 1),
		spec: Spec{
			Name:     "long-sleep",
			Interval: func() time.Duration { return time.Hour },
			Fn: func() error {
				close(started)
				<-ctx.Done()
				close(canceled)
				return ctx.Err()
			},
		},
	}
	startRun(longEntry)
	<-started

	t0 := time.Now()
	ok := StopAndWait(2 * time.Second)
	elapsed := time.Since(t0)
	if !ok {
		t.Fatalf("expected StopAndWait to drain quickly via context cancel")
	}
	select {
	case <-canceled:
	default:
		t.Fatalf("expected long-sleep task context to be canceled")
	}
	if elapsed > 500*time.Millisecond {
		t.Fatalf("expected fast cancellation (<500ms), got %v", elapsed)
	}
}
