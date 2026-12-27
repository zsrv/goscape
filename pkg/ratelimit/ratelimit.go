// Package ratelimit is a fixed-window in-memory counter: cheap, per process,
// and good enough to keep one caller from wearing out a website's forms and
// pages. It is not a quota system.
package ratelimit

import (
	"sync"
	"time"
)

// Limiter counts by key. The zero value is not usable; see New.
type Limiter struct {
	mu      sync.Mutex
	windows map[string]*window
}

type window struct {
	start  time.Time
	count  int
	length time.Duration // the length this entry was created with, for eviction
}

// evictionThreshold bounds Limiter.windows: keys come from input an attacker
// controls (addresses, emails), so without a bound a sustained flood of
// distinct keys grows the map without limit. Once the map reaches this size,
// Allow sweeps every entry whose own window is over before it proceeds, which
// is cheap beside the flood it takes to keep the map above the threshold.
const evictionThreshold = 4096

func New() *Limiter {
	return &Limiter{windows: make(map[string]*window)}
}

// Forget drops a key's count: a limit on wrong codes counts the wrong ones
// in a row, so a right one clears it.
func (l *Limiter) Forget(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.windows, key)
}

// Allow counts one use of key and reports whether it is within limit for
// the current window of the given length.
func (l *Limiter) Allow(key string, limit int, length time.Duration) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	if len(l.windows) >= evictionThreshold {
		for k, w := range l.windows {
			if now.Sub(w.start) >= w.length {
				delete(l.windows, k)
			}
		}
	}
	w, ok := l.windows[key]
	if !ok || now.Sub(w.start) >= length {
		l.windows[key] = &window{start: now, count: 1, length: length}
		return true
	}
	w.count++
	return w.count <= limit
}
