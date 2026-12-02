package ratelimit

import (
	"testing"
	"time"
)

func TestSlidingWindow(t *testing.T) {
	now := time.UnixMilli(1_000_000_000)
	l := New()
	l.SetClock(func() time.Time { return now })
	for i := range 3 {
		if _, ok := l.Allow("k", 3, time.Hour); !ok {
			t.Fatalf("hit %d refused", i)
		}
		now = now.Add(time.Minute)
	}
	// Three hits at t0, t0+1m, t0+2m; now t0+3m: the oldest leaves at t0+60m.
	after, ok := l.Allow("k", 3, time.Hour)
	if ok || after != 57*60 {
		t.Fatalf("got %d %v, want 3420 false", after, ok)
	}
	if _, ok := l.Allow("other", 3, time.Hour); !ok {
		t.Error("keys are independent")
	}
	now = now.Add(57*time.Minute + time.Millisecond)
	if _, ok := l.Allow("k", 3, time.Hour); !ok {
		t.Error("the oldest hit left the window")
	}
	// Retry-After rounds up to whole seconds.
	l2 := New()
	base := time.UnixMilli(5000)
	l2.SetClock(func() time.Time { return base })
	l2.Allow("x", 1, 10*time.Second)
	base = base.Add(1500 * time.Millisecond)
	if after, _ := l2.Allow("x", 1, 10*time.Second); after != 9 {
		t.Errorf("ceil(8.5) = 9, got %d", after)
	}
}
