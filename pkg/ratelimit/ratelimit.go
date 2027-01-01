// Package ratelimit is a fixed-window in-memory counter: cheap, per process,
// and good enough to keep one caller from wearing out a website's forms and
// pages. It is not a quota system.
package ratelimit

import (
	"crypto/sha256"
	"sync"
	"time"
)

// Limiter counts by key. The zero value is not usable; see New.
//
// Keys come from whoever calls (addresses, emails), and a flood is when a limit
// is needed, so what a call costs does not depend on how many keys there are,
// and neither their number nor their length is without a bound.
type Limiter struct {
	mu      sync.Mutex
	windows map[string]window
	sweep   time.Time // when to look for windows that are over
}

type window struct {
	end   time.Time
	count int
}

const (
	// maxWindows is how many keys are counted at once. Once there are more,
	// some other key's count is given up for each that is new.
	maxWindows = 100_000
	// sweepEvery is how often windows that are over are removed.
	sweepEvery = 30 * time.Second
	// maxKey is how long a key is at most that is kept as it is.
	maxKey = 64
)

func New() *Limiter {
	return &Limiter{windows: make(map[string]window)}
}

// Forget drops a key's count: a limit on wrong codes counts the wrong ones
// in a row, so a right one clears it.
func (l *Limiter) Forget(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.windows, short(key))
}

// Allow counts one use of key and reports whether it is within limit for
// the current window of the given length.
func (l *Limiter) Allow(key string, limit int, length time.Duration) bool {
	key = short(key)
	now := time.Now()
	l.mu.Lock()
	defer l.mu.Unlock()
	if now.After(l.sweep) {
		for k, w := range l.windows {
			if !now.Before(w.end) {
				delete(l.windows, k)
			}
		}
		l.sweep = now.Add(sweepEvery)
	}
	w, ok := l.windows[key]
	if !ok && len(l.windows) >= maxWindows {
		for k := range l.windows { // whichever comes first, which is another each time
			delete(l.windows, k)
			break
		}
	}
	if !ok || !now.Before(w.end) {
		w = window{end: now.Add(length)}
	}
	w.count++
	l.windows[key] = w
	return w.count <= limit
}

func short(key string) string {
	if len(key) <= maxKey {
		return key
	}
	sum := sha256.Sum256([]byte(key))
	return string(sum[:])
}
