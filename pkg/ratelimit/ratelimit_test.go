package ratelimit

import (
	"fmt"
	"testing"
	"time"
)

func TestLimiter(t *testing.T) {
	l := New()
	for i := range 3 {
		if !l.Allow("k", 3, time.Minute) {
			t.Fatalf("attempt %d must be allowed", i)
		}
	}
	if l.Allow("k", 3, time.Minute) {
		t.Fatal("4th attempt must be denied")
	}
	if !l.Allow("other", 3, time.Minute) {
		t.Fatal("different key must be independent")
	}
	l.Forget("k")
	if !l.Allow("k", 3, time.Minute) {
		t.Fatal("a forgotten key must start over")
	}
}

// TestLimiter_Eviction pins the unbounded-map fix: once the map
// crosses evictionThreshold, the next Allow call sweeps entries
// whose own window has already expired, so a flood of distinct
// attacker-controlled keys (IP/email on anonymous endpoints) doesn't
// grow the map without bound.
func TestLimiter_Eviction(t *testing.T) {
	l := New()
	// The window must comfortably outlast the insertion loop itself (a
	// few thousand map writes under one mutex), otherwise entries start
	// expiring — and getting swept — before the map ever exceeds the
	// threshold, which would make "before" below flaky.
	tiny := 200 * time.Millisecond
	for i := range evictionThreshold + 1 {
		l.Allow(fmt.Sprintf("evict-%d", i), 3, tiny)
	}
	before := len(l.windows)
	if before <= evictionThreshold {
		t.Fatalf("setup: expected map to exceed threshold, got %d", before)
	}
	time.Sleep(2 * tiny)
	l.Allow("trigger-sweep", 3, time.Minute)
	after := len(l.windows)
	if after >= before {
		t.Fatalf("expected eviction to shrink the map: before=%d after=%d", before, after)
	}
}
