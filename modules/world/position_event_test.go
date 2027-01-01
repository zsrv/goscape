package world

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/goscape/goscape-services/pkg/telemetry"
)

func (c *captureEmitter) positions() (n int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, e := range c.worldEnvs {
		if e.GetTilePosition() != nil {
			n++
		}
	}
	return n
}

// Where a player is is told when they come, when they move, and once a minute
// while they stand still: whoever counts the time that somebody was there has
// something to count.
func TestPositionEvent_WhenMovedAndOnceAMinute(t *testing.T) {
	s, p, cap := logoutRig(t)
	tick := func(n int) {
		for range n {
			s.currentTick++
			s.emitPosition(p)
		}
	}
	tick(1)
	if got := cap.positions(); got != 1 {
		t.Fatalf("%d events as the player came, want 1", got)
	}
	tick(positionEvery - 1)
	if got := cap.positions(); got != 1 {
		t.Fatalf("%d events of a player who stands still, want 1", got)
	}
	tick(1)
	if got := cap.positions(); got != 2 {
		t.Fatalf("%d events after a minute, want 2", got)
	}
	for i, move := range []func(){func() { p.x++ }, func() { p.z-- }, func() { p.level++ }} {
		move()
		tick(3)
		if got := cap.positions(); got != 3+i {
			t.Fatalf("%d events after move %d, want %d", got, i+1, 3+i)
		}
	}
}

// Nothing is made of an event that nobody takes: a world makes thousands in a
// second.
func TestEvents_AreOnlyMadeForSomebody(t *testing.T) {
	s, p, _ := logoutRig(t)
	telemetry.Reset()
	if n := testing.AllocsPerRun(20, func() { s.emitPosition(p); s.emitLogout(p) }); n != 0 {
		t.Errorf("%v allocations with nobody to take the events, want none", n)
	}

	for _, pattern := range []string{"*.go", "../../pkg/script/*.go"} {
		files, err := filepath.Glob(pattern)
		if err != nil {
			t.Fatal(err)
		}
		for _, name := range files {
			if strings.HasSuffix(name, "_test.go") {
				continue
			}
			text, err := os.ReadFile(name)
			if err != nil {
				t.Fatal(err)
			}
			for f := range strings.SplitSeq(string(text), "\nfunc ") {
				before, _, found := strings.Cut(f, "telemetry.Get().Emit")
				if found && !strings.Contains(before, "telemetry.Enabled()") {
					t.Errorf("%s: %s makes an event without asking telemetry.Enabled()", name, strings.SplitN(f, "(", 2)[0])
				}
			}
		}
	}
}
