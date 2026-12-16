package scheduler

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"
)

type testLogger struct{ errs atomic.Int32 }

func (l *testLogger) Errorf(string, ...interface{}) { l.errs.Add(1) }

func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatal("condition not met in time")
}

func TestRunsImmediatelyThenRepeatsUntilCancelled(t *testing.T) {
	var runs atomic.Int32
	s := New(&testLogger{})
	if err := s.Register(Job{Name: "tick", Interval: 5 * time.Millisecond, Run: func(context.Context) error {
		runs.Add(1)
		return nil
	}}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	s.Start(ctx)
	waitFor(t, func() bool { return runs.Load() >= 3 })

	cancel()
	s.Wait()
	after := runs.Load()
	time.Sleep(30 * time.Millisecond)
	if runs.Load() != after {
		t.Fatal("job kept running after cancel")
	}
}

func TestPanicIsolatedAndRecordedWithoutStoppingOtherJobs(t *testing.T) {
	var good atomic.Int32
	log := &testLogger{}
	s := New(log)
	_ = s.Register(Job{Name: "bad", Interval: 5 * time.Millisecond, Run: func(context.Context) error { panic("boom") }})
	_ = s.Register(Job{Name: "good", Interval: 5 * time.Millisecond, Run: func(context.Context) error {
		good.Add(1)
		return nil
	}})
	ctx, cancel := context.WithCancel(context.Background())
	defer func() { cancel(); s.Wait() }()
	s.Start(ctx)

	waitFor(t, func() bool { return good.Load() >= 2 && log.errs.Load() >= 2 })
	st := s.Status()
	if st[0].Name != "bad" || st[0].LastError != "panic: boom" || st[0].LastRunAt.IsZero() {
		t.Fatalf("bad status = %+v", st[0])
	}
	if st[1].LastError != "" {
		t.Fatalf("good status = %+v", st[1])
	}
}

func TestStatusClearsErrorAfterRecovery(t *testing.T) {
	var calls atomic.Int32
	s := New(&testLogger{})
	_ = s.Register(Job{Name: "flaky", Interval: 5 * time.Millisecond, Run: func(context.Context) error {
		if calls.Add(1) == 1 {
			return errors.New("first run fails")
		}
		return nil
	}})
	ctx, cancel := context.WithCancel(context.Background())
	defer func() { cancel(); s.Wait() }()
	s.Start(ctx)

	waitFor(t, func() bool { return calls.Load() >= 3 && s.Status()[0].LastError == "" })
}

func TestStaleMeansNoRecentFinishedRun(t *testing.T) {
	now := time.Now()
	cases := map[string]struct {
		st    JobStatus
		stale bool
	}{
		"never ran":           {JobStatus{Interval: time.Minute}, true},
		"within three ticks":  {JobStatus{Interval: time.Minute, LastRunAt: now.Add(-2 * time.Minute)}, false},
		"missed three ticks":  {JobStatus{Interval: time.Minute, LastRunAt: now.Add(-4 * time.Minute)}, true},
		"failing but running": {JobStatus{Interval: time.Minute, LastRunAt: now, LastError: "x"}, false},
	}
	for name, tc := range cases {
		if got := tc.st.Stale(now); got != tc.stale {
			t.Errorf("%s: Stale = %v, want %v", name, got, tc.stale)
		}
	}
}

func TestRegisterValidation(t *testing.T) {
	s := New(&testLogger{})
	run := func(context.Context) error { return nil }
	for name, job := range map[string]Job{
		"no name":     {Interval: time.Second, Run: run},
		"no run":      {Name: "x", Interval: time.Second},
		"no interval": {Name: "x", Run: run},
	} {
		if err := s.Register(job); err == nil {
			t.Errorf("%s: expected error", name)
		}
	}
	if err := s.Register(Job{Name: "x", Interval: time.Second, Run: run}); err != nil {
		t.Fatal(err)
	}
	if err := s.Register(Job{Name: "x", Interval: time.Second, Run: run}); err == nil {
		t.Error("duplicate name accepted")
	}

	ctx, cancel := context.WithCancel(context.Background())
	s.Start(ctx)
	cancel()
	s.Wait()
	if err := s.Register(Job{Name: "late", Interval: time.Second, Run: run}); err == nil {
		t.Error("registered after Start")
	}
}
