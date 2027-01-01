package world

import (
	"testing"
	"uuid"
)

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

// A recording is stored under the id that the login service gave the login.
// The events of the session carry the same one, and that is how somebody
// gets from an event to the recording.
func TestQueueLogin_SessionID(t *testing.T) {
	const given = "0b0e7a34-0d5c-4f6e-9a59-0f5d1c2b3a4d"
	for name, tc := range map[string]struct{ sessionUUID, want string }{
		"from the login service": {given, given},
		"without one":            {"", ""},
	} {
		t.Run(name, func(t *testing.T) {
			s := newTestServer(t)
			c, _ := newTestClient(t)
			c.server = s
			c.sessionUUID = tc.sessionUUID
			var got string
			c.tap = &recordingTapper{started: func(id string) { got = id }}
			if err := c.queueLogin(); err != nil {
				t.Fatal(err)
			}
			if tc.want != "" && got != tc.want {
				t.Errorf("recorded under %q, want %q", got, tc.want)
			}
			if _, err := uuid.Parse(got); err != nil {
				t.Errorf("recorded under %q: %v", got, err)
			}
			if tc.want != "" && c.player.sessionOrHeadless() != got {
				t.Errorf("events say %q, the recording is %q", c.player.sessionOrHeadless(), got)
			}
		})
	}
}
