package ratelimit

import (
	"testing"
	"time"
)

type fakeClock struct{ t time.Time }

func (f *fakeClock) now() time.Time { return f.t }

func TestAllowsBurstThenDenies(t *testing.T) {
	clk := &fakeClock{t: time.Unix(1000, 0)}
	l := newWithClock(3, time.Minute, clk.now)

	for i := 0; i < 3; i++ {
		if ok, _ := l.Allow("a"); !ok {
			t.Fatalf("request %d denied inside the burst", i+1)
		}
	}
	ok, wait := l.Allow("a")
	if ok {
		t.Fatal("4th request allowed, want denied")
	}
	// 3 per minute refills one token every 20s.
	if wait != 20*time.Second {
		t.Fatalf("retry after = %v, want 20s", wait)
	}
}

func TestRefillsOverTime(t *testing.T) {
	clk := &fakeClock{t: time.Unix(1000, 0)}
	l := newWithClock(3, time.Minute, clk.now)
	for i := 0; i < 3; i++ {
		l.Allow("a")
	}

	clk.t = clk.t.Add(19 * time.Second)
	if ok, _ := l.Allow("a"); ok {
		t.Fatal("allowed before a token had refilled")
	}
	clk.t = clk.t.Add(1 * time.Second)
	if ok, _ := l.Allow("a"); !ok {
		t.Fatal("denied after a token refilled")
	}
}

func TestRefillIsCappedAtLimit(t *testing.T) {
	clk := &fakeClock{t: time.Unix(1000, 0)}
	l := newWithClock(2, time.Minute, clk.now)
	l.Allow("a")

	clk.t = clk.t.Add(time.Hour)
	for i := 0; i < 2; i++ {
		if ok, _ := l.Allow("a"); !ok {
			t.Fatalf("request %d denied after a long idle", i+1)
		}
	}
	if ok, _ := l.Allow("a"); ok {
		t.Fatal("idle time banked more than one full burst")
	}
}

func TestKeysAreIndependent(t *testing.T) {
	clk := &fakeClock{t: time.Unix(1000, 0)}
	l := newWithClock(1, time.Minute, clk.now)
	l.Allow("a")
	if ok, _ := l.Allow("a"); ok {
		t.Fatal("second request for a allowed")
	}
	if ok, _ := l.Allow("b"); !ok {
		t.Fatal("b was limited by a's traffic")
	}
}

func TestIdleKeysAreForgotten(t *testing.T) {
	clk := &fakeClock{t: time.Unix(1000, 0)}
	l := newWithClock(5, time.Minute, clk.now)
	for _, k := range []string{"a", "b", "c"} {
		l.Allow(k)
	}
	if got := l.size(); got != 3 {
		t.Fatalf("size = %d, want 3", got)
	}

	clk.t = clk.t.Add(2 * time.Minute)
	l.Allow("d")
	if got := l.size(); got != 1 {
		t.Fatalf("size = %d after sweep, want 1", got)
	}
}
