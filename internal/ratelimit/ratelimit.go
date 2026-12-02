// Package ratelimit is src/lib/ratelimit.ts: a sliding window of request
// times per key, in memory (one process per service, as in Node).
package ratelimit

import (
	"math"
	"sync"
	"time"
)

// Window is the default window of rateLimit(): one hour.
const Window = time.Hour

// Limiter holds the hits of every key.
type Limiter struct {
	mu   sync.Mutex
	hits map[string][]int64 // epoch ms, oldest first
	now  func() time.Time
}

// New returns an empty limiter.
func New() *Limiter { return &Limiter{hits: map[string][]int64{}, now: time.Now} }

// SetClock replaces the clock. For tests.
func (l *Limiter) SetClock(now func() time.Time) { l.now = now }

// Allow is rateLimit(key, limit, window): ok and the hit recorded, or not ok
// with the Retry-After seconds (until the oldest hit leaves the window). A
// refused request is not recorded.
func (l *Limiter) Allow(key string, limit int, window time.Duration) (retryAfter int64, ok bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now().UnixMilli()
	windowMs := window.Milliseconds()
	cutoff := now - windowMs
	var recent []int64
	for _, t := range l.hits[key] {
		if t > cutoff {
			recent = append(recent, t)
		}
	}
	if len(recent) >= limit {
		return int64(math.Ceil(float64(recent[0]+windowMs-now) / 1000)), false
	}
	recent = append(recent, now)
	l.hits[key] = recent
	if len(l.hits) > 10_000 {
		for k, values := range l.hits {
			if values[len(values)-1] <= cutoff {
				delete(l.hits, k)
			}
		}
	}
	return 0, true
}
