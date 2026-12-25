// Package world: InputTracking, the per-player recording of what a client's
// mouse and keyboard do. Port of TS engine/entity/tracking/InputTracking.ts
// @6a3536c5.
//
// The server asks for it: every two minutes or so it sends ENABLE_TRACKING,
// a minute and a half later FINISH_TRACKING, and the client uploads what it
// recorded in EVENT_TRACKING packets. A client that sends nothing at all is
// logged out. The recording itself is kept only for a player somebody has
// reported (Player.submitInput).
//
// (Until 6a3536c5 Engine-TS read the 254 client's four separate event packets
// instead — mouse click, mouse move, applet focus, camera position. The client
// still sends them, since the login reply tells it to; the server reads past
// them.)
package world

import (
	"github.com/zsrv/goscape/pkg/util/random"
)

// Timing constants (TS InputTracking.ts:9-13).
const (
	// inputTrackingRate is the number of ticks between two sessions, before
	// the jitter (120 seconds).
	inputTrackingRate = 200
	// inputTrackingTime is how long a session lasts (90 seconds).
	inputTrackingTime = 150
	// inputTrackingLeeway is how long the server waits for the last upload
	// after a session has ended (~10 seconds).
	inputTrackingLeeway = 16
	// inputTrackingJitterRange bounds the random offset of each session's
	// start: uniform over [-15, +15].
	inputTrackingJitterRange = 15
)

// Limits of one EVENT_TRACKING packet and of one session
// (TS EventTrackingHandler.ts:8,20).
const (
	inputTrackingMaxReport  = 500
	inputTrackingMaxSession = 50_000
)

// InputTracking is one player's tracking state. Everything runs on the tick
// goroutine.
type InputTracking struct {
	player *Player

	// hasSeenReport: at least one report arrived in this session.
	hasSeenReport bool
	// waitingForRemainingData: the session has ended and the client may still
	// be sending its last report.
	waitingForRemainingData bool
	// enabled: the client has been told to record.
	enabled bool

	// startTrackingAt / endTrackingAt are the ticks at which the current or
	// the next session starts and ends.
	startTrackingAt int
	endTrackingAt   int

	// recordedBlobs holds the reports of this session, for a player whose
	// input is to be submitted; recordedBlobsSizeTotal is their size.
	recordedBlobs          [][]byte
	recordedBlobsSizeTotal int
}

// NewInputTracking starts the tracking of a player who has just entered the
// world.
//
// TS draws the first session's jitter where the Player is constructed, which
// is when the login server's answer arrives and not on the tick;
// client.queueLogin draws it there, so that a seeded random stream is
// consumed in the same order. A player that did not come through a login
// (tests, the headless path) draws it here.
func NewInputTracking(player *Player, currentTick int) *InputTracking {
	t := &InputTracking{player: player}
	if player != nil && player.hasTrackingJitter {
		player.hasTrackingJitter = false
		t.startTrackingAt = currentTick + inputTrackingRate + player.trackingJitter
	} else {
		t.startTrackingAt = nextTrackingStart(currentTick)
	}
	t.endTrackingAt = t.startTrackingAt + inputTrackingTime
	return t
}

// nextTrackingStart is the tick at which the next session starts
// (TS nextScheduledTrackingStart).
func nextTrackingStart(currentTick int) int {
	return currentTick + inputTrackingRate + trackingOffset(inputTrackingJitterRange)
}

// trackingOffset returns a uniform random integer in [-n, +n] (TS offset).
func trackingOffset(n int) int {
	return random.IntN(n*2+1) - n
}

// OnCycle advances the tracking by one tick (TS onCycle).
func (t *InputTracking) OnCycle(currentTick int) {
	switch {
	case t.waitingForRemainingData:
		if t.endTrackingAt+inputTrackingLeeway < currentTick {
			t.submitEvents()
		}
	case currentTick >= t.startTrackingAt && !t.enabled:
		t.enable(currentTick)
	case currentTick >= t.endTrackingAt && t.enabled:
		t.disable(currentTick)
	}
}

// enable starts a session (TS enable).
func (t *InputTracking) enable(currentTick int) {
	t.enabled = true
	t.startTrackingAt = currentTick
	t.endTrackingAt = t.startTrackingAt + inputTrackingTime
	t.player.WriteEnableTracking()
}

// disable ends a session and starts the wait for the client's last report
// (TS disable).
func (t *InputTracking) disable(currentTick int) {
	t.enabled = false
	t.startTrackingAt = nextTrackingStart(currentTick)
	t.endTrackingAt = currentTick
	t.waitingForRemainingData = true
	t.player.WriteFinishTracking()
}

// IsActive reports whether a report from the client is expected: in a session
// or in the wait after it (TS isActive).
func (t *InputTracking) IsActive(currentTick int) bool {
	within := currentTick >= t.startTrackingAt && currentTick <= t.endTrackingAt
	return within || t.waitingForRemainingData
}

// Record keeps one report. It copies rawData, which may alias the read buffer
// (TS record).
func (t *InputTracking) Record(rawData []byte) {
	t.recordedBlobsSizeTotal += len(rawData)
	t.recordedBlobs = append(t.recordedBlobs, append([]byte(nil), rawData...))
}

// submitEvents closes a session (TS submitEvents): the FIRST report of a
// player whose input is wanted goes to the logger, and a client that sent none
// is logged out, unless node_debug is on.
//
// A player reported between their client's last report and this moment has no
// recorded report although one was seen. TS indexes the empty array and throws
// on it (`Buffer.from(undefined)`), which the player loop turns into a logout;
// the index panic below takes the same way out, through recoverPlayer.
func (t *InputTracking) submitEvents() {
	s := t.player.client.server
	if t.hasSeenReport {
		if t.player.submitInput {
			s.loggerBridge.SubmitInputTracking(t.player, t.recordedBlobs[0])
		}
	} else if !s.cfg.NodeDebug {
		// Either the player is avoiding the idle timer, or the connection is
		// so slow that the report never came in.
		t.player.AddSessionLog(LoggerEventTypeEngine, "Client did not submit an input tracking report")
		t.player.requestIdleLogout = true
		t.player.setCloseReason(closeReasonCodeTimeout)
	}

	t.waitingForRemainingData = false
	t.recordedBlobs = nil
	t.recordedBlobsSizeTotal = 0
	t.hasSeenReport = false
}
