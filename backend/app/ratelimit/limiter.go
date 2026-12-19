// Package ratelimit is an in-memory token-bucket limiter keyed by an arbitrary string.
//
// State lives in this process only. With more than one backend instance each keeps its own
// buckets, so the effective limit is the configured value times the instance count.
package ratelimit

import (
	"math"
	"sync"
	"time"
)

type bucket struct {
	tokens float64
	last   time.Time
}

// Limiter allows a burst of `limit` requests per key, refilled evenly over `window`.
type Limiter struct {
	mu        sync.Mutex
	limit     float64
	window    time.Duration
	buckets   map[string]*bucket
	lastSweep time.Time
	now       func() time.Time
}

// New returns a limiter allowing limit requests per window. limit must be positive.
func New(limit int, window time.Duration) *Limiter {
	return newWithClock(limit, window, time.Now)
}

func newWithClock(limit int, window time.Duration, now func() time.Time) *Limiter {
	return &Limiter{
		limit:   float64(limit),
		window:  window,
		buckets: make(map[string]*bucket),
		now:     now,
	}
}

// Allow spends one token for key. When none is left it returns false and how long until one is.
func (l *Limiter) Allow(key string) (bool, time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()

	now := l.now()
	l.sweep(now)

	rate := l.limit / float64(l.window) // tokens per nanosecond
	b, ok := l.buckets[key]
	if !ok {
		b = &bucket{tokens: l.limit, last: now}
		l.buckets[key] = b
	} else if elapsed := now.Sub(b.last); elapsed > 0 {
		b.tokens = math.Min(l.limit, b.tokens+float64(elapsed)*rate)
		b.last = now
	}

	if b.tokens >= 1 {
		b.tokens--
		return true, 0
	}
	return false, time.Duration((1 - b.tokens) / rate)
}

// sweep drops buckets idle for a full window: they would have refilled completely, so
// forgetting them changes nothing and keeps the map from growing with every key ever seen.
func (l *Limiter) sweep(now time.Time) {
	if now.Sub(l.lastSweep) < l.window {
		return
	}
	l.lastSweep = now
	for k, b := range l.buckets {
		if now.Sub(b.last) >= l.window {
			delete(l.buckets, k)
		}
	}
}

// size reports how many keys are tracked, for tests.
func (l *Limiter) size() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.buckets)
}
