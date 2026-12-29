package hiscore

import (
	"log/slog"
	"sync"
	"time"
)

// caller is who sent a request, for log lines and for the limit of callers
// without a token. Nothing is granted on the strength of it: what a token
// grants is decided by apiaccess.Gate.
type caller struct {
	App string // the registered app, "" without a token
	IP  string
}

// attrs is the caller in log lines that are worth it: a limit that was
// reached, an app that was refused, a failure of ours.
func (c caller) attrs() []any {
	return []any{slog.String("app", c.App), slog.String("ip", c.IP)}
}

// backstop is a coarse fixed-window limiter for callers without a token.
// Registered software has limits of its own (apiaccess.Gate). A fixed
// window (rather than a token bucket) is deliberate: it is cheap,
// allocation-free per request, and precise enough for a safety net.
type backstop struct {
	perMinute int

	mu      sync.Mutex
	windows map[string]*window
}

type window struct {
	start time.Time
	count int
}

func newBackstop(perMinute int) *backstop {
	return &backstop{perMinute: perMinute, windows: make(map[string]*window)}
}

// allow reports whether this request fits in the caller's current
// window. A perMinute of 0 disables the limiter entirely.
func (b *backstop) allow(key string, now time.Time) bool {
	if b.perMinute <= 0 {
		return true
	}

	b.mu.Lock()
	defer b.mu.Unlock()

	// Evict windows that rolled over, so a long-lived process does not
	// accumulate an entry per distinct caller forever.
	for k, w := range b.windows {
		if now.Sub(w.start) >= time.Minute {
			delete(b.windows, k)
		}
	}

	w, ok := b.windows[key]
	if !ok {
		b.windows[key] = &window{start: now, count: 1}
		return true
	}
	if w.count >= b.perMinute {
		return false
	}
	w.count++
	return true
}
