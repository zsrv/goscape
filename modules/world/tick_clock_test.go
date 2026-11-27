package world

import (
	"testing"
	"time"
)

// testStepClock runs one tick per value sent on step and reports each
// finished tick on ran.
type testStepClock struct {
	step chan struct{}
	ran  chan int
}

func (c *testStepClock) Wait(quit <-chan struct{}) bool {
	select {
	case <-c.step:
		return true
	case <-quit:
		return false
	}
}

func (c *testStepClock) Ran(tick int) { c.ran <- tick }

// With a TickClock the loop runs exactly one tick per Wait, reports each
// tick's number to Ran, and never ticks on its own — not at the 600 ms rate
// and not at the rate handed to runTickLoopWithRate.
func TestTickLoopRunsOnlyWhenTheClockSaysSo(t *testing.T) {
	s := newTestServer(t)
	clock := &testStepClock{step: make(chan struct{}), ran: make(chan int)}
	s.cfg.TickClock = clock
	bodies := 0
	s.tickBodyFn = func() { bodies++ }

	done := make(chan struct{})
	go func() {
		defer close(done)
		s.runTickLoopWithRate(time.Millisecond)
	}()

	// Nothing runs until the first step: at a 1 ms rate an unclocked loop
	// would have run dozens of ticks by now.
	select {
	case tick := <-clock.ran:
		t.Fatalf("tick %d ran before the clock allowed any", tick)
	case <-time.After(40 * time.Millisecond):
	}

	for want := range 5 {
		clock.step <- struct{}{}
		select {
		case got := <-clock.ran:
			if got != want {
				t.Fatalf("Ran(%d), want Ran(%d)", got, want)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("tick %d did not run after a step", want)
		}
	}

	close(s.quit)
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("tick loop did not stop when quit closed while waiting on the clock")
	}
	if bodies != 5 || s.currentTick != 5 {
		t.Fatalf("after 5 steps: %d tick bodies, currentTick %d; want 5 and 5", bodies, s.currentTick)
	}
}
