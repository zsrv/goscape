package world

import "testing"

// The tick uses a connection as soon as its player is in the list of new
// players, on its own goroutine, so everything about it has to be set by
// then.
func TestQueueLogin_TheTickSeesItLast(t *testing.T) {
	s := newTestServer(t)
	c, _ := newTestClient(t)
	c.server = s
	started := false
	c.tap = &recordingTapper{started: func(string) {
		started = true
		if c.player == nil || c.state != ClientStateGame || c.sessionID == "" {
			t.Errorf("player %v, state %v, session %q when the recording starts", c.player, c.state, c.sessionID)
		}
		if len(s.newPlayers) != 0 {
			t.Error("the tick has the player before the connection is ready")
		}
	}}
	if err := c.queueLogin(); err != nil {
		t.Fatal(err)
	}
	if !started {
		t.Fatal("no recording was started")
	}
	if len(s.newPlayers) != 1 {
		t.Errorf("%d new players, want 1", len(s.newPlayers))
	}
}
