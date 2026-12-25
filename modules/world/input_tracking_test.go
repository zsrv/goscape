package world

import (
	"bytes"
	"net"
	"testing"

	isaac "github.com/zsrv/goscape/pkg/io/isaac"
	"github.com/zsrv/goscape/pkg/io/packet"
	gameserver "github.com/zsrv/goscape/pkg/io/protocol/game/server"
	"github.com/zsrv/goscape/pkg/util/random"
)

// inputTrackingTestSetup wires a Player with an empty InputTracking against a
// Server that records its bridge calls, and returns the client's end of the
// connection as well.
func inputTrackingTestSetup(t *testing.T) (*InputTracking, *Player, net.Conn, *recordingBridges) {
	t.Helper()
	s := newTestServer(t)
	p, conn := newTestPlayer(t)
	p.client.server = s
	p.client.encryptor = isaac.New([4]uint32{1, 2, 3, 4})
	rec := installRecordingBridges(s)
	p.input = &InputTracking{player: p}
	return p.input, p, conn, rec
}

func TestInputTrackingIsActive(t *testing.T) {
	cases := []struct {
		name    string
		tick    int
		waiting bool
		want    bool
	}{
		{"before the session", 99, false, false},
		{"its first tick", 100, false, true},
		{"in the middle", 150, false, true},
		{"its last tick", 200, false, true},
		{"after it", 201, false, false},
		{"after it, waiting for the last report", 201, true, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			in := &InputTracking{startTrackingAt: 100, endTrackingAt: 200, waitingForRemainingData: tc.waiting}
			if got := in.IsActive(tc.tick); got != tc.want {
				t.Errorf("IsActive(%d) = %v, want %v", tc.tick, got, tc.want)
			}
		})
	}
}

// TestInputTrackingSession walks one player through a whole session: the two
// packets the server sends and the ticks it sends them on
// (TS InputTracking.onCycle @6a3536c5).
func TestInputTrackingSession(t *testing.T) {
	in, p, conn, _ := inputTrackingTestSetup(t)
	p.client.server.cfg.NodeDebug = true // no logout for the missing report
	in.startTrackingAt, in.endTrackingAt = 200, 200+inputTrackingTime

	received := drainConn(t, conn)
	for tick := range 600 {
		in.OnCycle(tick)
		switch tick {
		case 199:
			if in.enabled {
				t.Error("tracking on before its tick")
			}
		case 200:
			if !in.enabled || in.endTrackingAt != 350 {
				t.Errorf("tick 200: enabled %v, end %d; want true, 350", in.enabled, in.endTrackingAt)
			}
		case 350:
			if in.enabled || !in.waitingForRemainingData || in.endTrackingAt != 350 {
				t.Errorf("tick 350: enabled %v waiting %v end %d", in.enabled, in.waitingForRemainingData, in.endTrackingAt)
			}
			lo, hi := 350+inputTrackingRate-inputTrackingJitterRange, 350+inputTrackingRate+inputTrackingJitterRange
			if in.startTrackingAt < lo || in.startTrackingAt > hi {
				t.Errorf("next session at %d, want within [%d, %d]", in.startTrackingAt, lo, hi)
			}
			in.startTrackingAt = 10_000 // one session is enough here
		case 350 + inputTrackingLeeway:
			if !in.waitingForRemainingData {
				t.Error("the wait for the last report ended a tick early")
			}
		case 350 + inputTrackingLeeway + 1:
			if in.waitingForRemainingData {
				t.Error("still waiting for the last report")
			}
		}
	}
	p.client.flushWrite()
	got := <-received

	enc := isaac.New([4]uint32{1, 2, 3, 4})
	want := []byte{
		byte(uint32(gameserver.OpEnableTracking.Opcode) + enc.GetNext()),
		byte(uint32(gameserver.OpFinishTracking.Opcode) + enc.GetNext()),
	}
	if !bytes.Equal(got, want) {
		t.Errorf("sent % x, want % x (ENABLE_TRACKING, FINISH_TRACKING)", got, want)
	}
}

func TestInputTrackingSubmitEvents(t *testing.T) {
	cases := []struct {
		name        string
		seen        bool
		submit      bool
		nodeDebug   bool
		reports     [][]byte
		want        []byte // submitted to the logger
		wantIdleOut bool
	}{
		// `recordedBlobs[0]`: the first report only.
		{name: "wanted", seen: true, submit: true, reports: [][]byte{{1, 2}, {3}}, want: []byte{1, 2}},
		{name: "not wanted", seen: true, reports: [][]byte{{1}}},
		{name: "no report", wantIdleOut: true},
		{name: "no report, debug world", nodeDebug: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			in, p, _, rec := inputTrackingTestSetup(t)
			s := p.client.server
			s.cfg.NodeDebug = tc.nodeDebug
			p.submitInput = tc.submit
			in.hasSeenReport, in.waitingForRemainingData = tc.seen, true
			for _, r := range tc.reports {
				in.Record(r)
			}

			in.submitEvents()

			switch {
			case tc.want == nil && len(rec.inputTracks) != 0:
				t.Errorf("submitted %v, want nothing", rec.inputTracks)
			case tc.want != nil && (len(rec.inputTracks) != 1 || !bytes.Equal(rec.inputTracks[0].buf, tc.want)):
				t.Errorf("submitted %v, want one recording % x", rec.inputTracks, tc.want)
			}
			if p.requestIdleLogout != tc.wantIdleOut {
				t.Errorf("requestIdleLogout = %v, want %v", p.requestIdleLogout, tc.wantIdleOut)
			}
			if logged := len(s.sessionLogs) == 1; logged != tc.wantIdleOut {
				t.Errorf("session logs: %v", s.sessionLogs)
			} else if logged && s.sessionLogs[0].Event != "Client did not submit an input tracking report" {
				t.Errorf("session log: %q", s.sessionLogs[0].Event)
			}
			if in.waitingForRemainingData || in.hasSeenReport || in.recordedBlobs != nil || in.recordedBlobsSizeTotal != 0 {
				t.Errorf("state after the session: %+v, want it cleared", in)
			}
		})
	}
}

// TestInputTrackingReportedAfterTheLastReport: a player whose input becomes
// wanted after the client's last report has a report seen and none recorded.
// TS indexes the empty array, throws and logs the player out; so do we.
func TestInputTrackingReportedAfterTheLastReport(t *testing.T) {
	in, p, conn, rec := inputTrackingTestSetup(t)
	drainConn(t, conn)
	s := p.client.server
	p.client.state = ClientStateGame
	in.hasSeenReport, in.waitingForRemainingData = true, true
	in.endTrackingAt = 100
	p.submitInput = true

	func() {
		defer recoverPlayer(p, "processIn", s.log)
		p.processIn(100 + inputTrackingLeeway + 1)
	}()

	if len(rec.inputTracks) != 0 {
		t.Errorf("submitted %v, want nothing", rec.inputTracks)
	}
	if p.client.connected() {
		t.Error("the player is still connected")
	}
}

// TestInputTrackingJitterIsDrawnAtLogin: TS draws the jitter of the first
// session when the Player object is built from the login thread's answer,
// between ticks, and not when the player enters the world on the tick. Seen by
// RUNNING both servers on one seeded stream (tools/serverdiff, login-new):
// with the draw in processLogins, after the npcs, every npc of that tick got
// the next number along.
func TestInputTrackingJitterIsDrawnAtLogin(t *testing.T) {
	t.Cleanup(func() { random.SetSource(nil) })
	// The stream: 0.5, then zeros.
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
	if want := 100 + inputTrackingRate; in.startTrackingAt != want || in.endTrackingAt != want+inputTrackingTime {
		t.Errorf("session [%d, %d], want [%d, %d]", in.startTrackingAt, in.endTrackingAt, want, want+inputTrackingTime)
	}
	// A player that did not come through a login draws its own.
	before = random.Draws()
	NewInputTracking(&Player{}, 100)
	if got := random.Draws() - before; got != 1 {
		t.Errorf("NewInputTracking for a player with no login drew %d numbers, want 1", got)
	}
}

func TestHandleEventTracking(t *testing.T) {
	report := func(n int) []byte { return bytes.Repeat([]byte{0xAA}, n) }
	cases := []struct {
		name     string
		payload  []byte
		inactive bool
		submit   bool
		total    int // recorded in this session already
		want     bool
		wantSeen bool
		wantKept int
	}{
		{name: "empty", payload: nil, submit: true},
		{name: "too long", payload: report(501), submit: true},
		{name: "outside a session", payload: report(3), inactive: true, submit: true},
		{name: "input not wanted", payload: report(3), want: true, wantSeen: true},
		{name: "kept", payload: report(500), submit: true, want: true, wantSeen: true, wantKept: 1},
		{name: "session at its limit", payload: report(3), submit: true, total: 50_000, want: true, wantSeen: true, wantKept: 1},
		{name: "session over its limit", payload: report(3), submit: true, total: 50_001, wantSeen: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			in, p, _, _ := inputTrackingTestSetup(t)
			in.endTrackingAt = 1000
			if tc.inactive {
				in.startTrackingAt = 1
			}
			in.recordedBlobsSizeTotal = tc.total
			p.submitInput = tc.submit

			got, err := handleEventTracking(p, tc.payload)
			if err != nil {
				t.Fatal(err)
			}
			if got != tc.want || in.hasSeenReport != tc.wantSeen || len(in.recordedBlobs) != tc.wantKept {
				t.Errorf("= %v, seen %v, kept %d; want %v, %v, %d",
					got, in.hasSeenReport, len(in.recordedBlobs), tc.want, tc.wantSeen, tc.wantKept)
			}
		})
	}
}

// TestInputTrackingRecordCopies: the payload is a view into the read buffer.
func TestInputTrackingRecordCopies(t *testing.T) {
	in := &InputTracking{}
	buf := packet.NewPacket([]byte{1, 2, 3})
	in.Record(buf.Bytes())
	buf.Bytes()[0] = 9
	if !bytes.Equal(in.recordedBlobs[0], []byte{1, 2, 3}) || in.recordedBlobsSizeTotal != 3 {
		t.Errorf("recorded % x (%d bytes), want 01 02 03", in.recordedBlobs[0], in.recordedBlobsSizeTotal)
	}
}
