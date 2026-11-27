package world

import (
	"testing"

	"github.com/zsrv/goscape/pkg/util/random"
)

// TestInputTrackingJitterIsDrawnAtLogin: TS draws the tracking-start jitter
// when the Player object is built from the login thread's answer (World.ts:1930
// → Player.ts:427 → InputTracking.ts:30,48,164 @9aadcec4), between ticks, and
// not when the player enters the world on the tick. Seen by RUNNING both
// servers on one seeded stream (tools/serverdiff, login-new): Engine-TS's
// draw trace reads login seed, login seed, tracking offset, then the tick's
// npc wander rolls; goscape drew the offset in processLogins, after the
// npcs — so every npc of that tick got the next number along, and a
// survival instructor on tutorial island took a step on Engine-TS that it
// did not take here.
func TestInputTrackingJitterIsDrawnAtLogin(t *testing.T) {
	t.Cleanup(func() { random.SetSource(nil) })
	// The stream: 0.5 for the jitter, then zeros. (Nothing on this branch
	// draws before it: the source is installed first, the server is built
	// without a draw.)
	vals := []float64{0.5}
	i := 0
	random.SetSource(func() float64 {
		if i < len(vals) {
			i++
			return vals[i-1]
		}
		return 0
	})
	s := newTestServer(t)
	c, _ := newTestClient(t)
	c.server = s
	c.username = "jitter"
	before := random.Draws()
	if err := c.queueLogin(); err != nil {
		t.Fatal(err)
	}
	if got := random.Draws() - before; got != 1 {
		t.Fatalf("queueLogin took %d numbers from the stream, want 1 (the tracking jitter)", got)
	}
	p := c.player
	if p == nil || !p.hasTrackingJitter {
		t.Fatal("no tracking jitter recorded on the queued player")
	}
	// floor(0.5 * 31) - 15 = 0
	before = random.Draws()
	in := NewInputTracking(p, 100)
	if got := random.Draws() - before; got != 0 {
		t.Errorf("NewInputTracking took %d numbers, want 0 (it uses the one drawn at login)", got)
	}
	if want := 100 + inputTrackingRate + 0; in.startTrackingAt != want {
		t.Errorf("startTrackingAt = %d, want %d", in.startTrackingAt, want)
	}
	// A player that did not come through a login draws its own.
	before = random.Draws()
	NewInputTracking(&Player{}, 100)
	if got := random.Draws() - before; got != 1 {
		t.Errorf("NewInputTracking for a player with no login drew %d numbers, want 1", got)
	}
}
