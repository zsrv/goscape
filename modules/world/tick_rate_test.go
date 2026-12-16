package world

import (
	"testing"
	"testing/synctest"
	"time"
)

// TestTickLoopHonoursFieldRate pins NAI-188: a change of s.tickRate takes
// effect with the next sleep. The change is made from the tick body, which is
// where ::speed makes it (the tick goroutine, so no lock), and the loop runs
// on synctest's fake clock, so the intervals are exact whatever the machine
// is doing.
func TestTickLoopHonoursFieldRate(t *testing.T) {
	const fast, slow = 3 * time.Millisecond, 30 * time.Millisecond
	const change, last = 10, 14 // the tick that changes the rate; the last one

	synctest.Test(t, func(t *testing.T) {
		s := newTestServer(t)
		start := time.Now()
		var at []time.Duration
		s.tickBodyFn = func() {
			at = append(at, time.Since(start))
			switch len(at) - 1 {
			case change:
				s.tickRate = slow
			case last:
				close(s.quit)
			}
		}
		s.runTickLoopWithRate(fast)

		if len(at) != last+1 {
			t.Fatalf("the loop ran %d ticks, want %d", len(at), last+1)
		}
		for i := 1; i < len(at); i++ {
			want := fast
			if i > change {
				want = slow
			}
			if got := at[i] - at[i-1]; got != want {
				t.Errorf("tick %d came %v after tick %d, want %v (the rate changes in tick %d)", i, got, i-1, want, change)
			}
		}
	})
}
