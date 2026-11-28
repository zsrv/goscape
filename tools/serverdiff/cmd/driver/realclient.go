package main

// The traffic a real client produces on its own, modelled on the reference
// client's game loop (Client.java updateGame; goscape-client
// pkg/jagex2/client/client.go GameLoop; constants checked against the 254 client). The client runs 50 cycles a
// second — 30 to a server tick — and, in this order within a cycle:
//
//	EVENT_MOUSE_MOVE       when 40 samples of the 50 ms mouse sampler have
//	                       accumulated, or on a click (mouse tracking is
//	                       switched on by the third byte of the login reply,
//	                       which Engine-TS always sends as 1)
//	EVENT_MOUSE_CLICK      on a click
//	EVENT_CAMERA_POSITION  while an arrow key is held, at most every 20 cycles
//	EVENT_APPLET_FOCUS     when the window gains or loses focus
//	ANTICHEAT_CYCLELOGIC7  every 63 cycles
//	ANTICHEAT_CYCLELOGIC4  every 193 cycles (handleInputKey)
//	IDLE_TIMER             after 4500 cycles without input, then every 500
//	NO_TIMEOUT             when nothing has been sent for 50 cycles
//	NO_TIMEOUT x 4, MAP_BUILD_COMPLETE
//	                       once the scene a REBUILD_NORMAL asked for is built
//	                       (buildScene writes four keep-alives while it works)
//
// and, written while the frame is DRAWN (so they leave with the next cycle's
// packets, ahead of them; the model draws one frame per cycle):
//
//	ANTICHEAT_CYCLELOGIC6  every 123rd arrival on the minimap flag (addPlayers)
//	ANTICHEAT_CYCLELOGIC1  every 1175 frames (addProjectiles) — random length
//	ANTICHEAT_CYCLELOGIC5  every 58 frames drawn with the red click cross up,
//	                       20 frames per op click (otherOverlays)
//	ANTICHEAT_CYCLELOGIC3  every 113 frames (minimapDraw)
//
// The click-attached ones (ANTICHEAT_OPLOGIC1..9 and the random-length
// ANTICHEAT_CYCLELOGIC2) are in anticheat.go, with the click helpers that
// send them.
//
// A session with realClient set gets this from harness.idle instead of the
// bare per-tick NO_TIMEOUT.
type realClient struct {
	on          bool
	heartbeat   int
	cycleLogic7 int
	idleCycles  int
	focused     bool
	samples     int // mouse samples waiting to be flushed
	sampleClock int
	mouseX      int
	mouseY      int
	trackedX    int
	trackedY    int
	cameraHeld  int // cycles left with an arrow key held
	cameraDelay int
	yaw         int
	sent        bool // something went out this cycle
	rebuild     bool // a REBUILD_NORMAL arrived: MAP_BUILD_COMPLETE is owed
	click       bool // a click happened this cycle

	// anticheat state, see anticheat.go
	cycleLogic  [7]int // cyclelogic1..6 at [1..6]
	opLogic     [10]int
	crossFrames int  // frames left with the op-click cross drawn (crossMode 2)
	flagSet     bool // a route's destination flag is up on the minimap
	flagX       int
	flagZ       int
	rnd         uint32 // the client's Math.random, a private stream
}

const cyclesPerTick = 30

// emit sends a packet and notes that the cycle was not silent.
func (s *session) emit(name string, payload []byte) {
	s.send(name, payload)
	s.rc.sent = true
}

// clientTick plays the 30 client cycles that precede a server tick.
func (s *session) clientTick() { s.clientTickWith(nil) }

// clientTickWith is clientTick with a user action in the first cycle: its
// packets go out after that cycle's mouse packets, as in the client, where
// input is handled after the mouse flush.
func (s *session) clientTickWith(action func()) {
	rc := &s.rc
	for cycle := range cyclesPerTick {
		rc.sent = false
		s.drawFrame() // the previous cycle's frame
		if rc.rebuild {
			rc.rebuild = false
			for range 4 {
				s.emit("NO_TIMEOUT", nil)
			}
			s.emit("MAP_BUILD_COMPLETE", nil)
		}
		// the mouse sampler: one sample every 2.5 cycles, drifting diagonally
		rc.sampleClock += 2
		if rc.sampleClock >= 5 {
			rc.sampleClock -= 5
			rc.samples++
		}
		if rc.click || rc.samples >= 40 {
			s.emit("EVENT_MOUSE_MOVE", s.mouseMoves(rc.samples))
			rc.samples = 0
		}
		if rc.click {
			rc.click = false
			pos := rc.mouseY*765 + rc.mouseX
			v := 3<<20 | pos // 150 ms since the previous click, left button
			s.emit("EVENT_MOUSE_CLICK", []byte{byte(v >> 24), byte(v >> 16), byte(v >> 8), byte(v)})
			rc.idleCycles = 0
		}
		if rc.cameraDelay > 0 {
			rc.cameraDelay--
		}
		if rc.cameraHeld > 0 {
			rc.cameraHeld--
			rc.yaw = (rc.yaw + 24) & 0x7ff
			rc.idleCycles = 0
			if rc.cameraDelay <= 0 {
				rc.cameraDelay = 20
				s.emit("EVENT_CAMERA_POSITION", cat(p2(128), p2(rc.yaw)))
			}
		}
		if !rc.focused {
			rc.focused = true
			s.emit("EVENT_APPLET_FOCUS", []byte{1})
		}
		if cycle == 0 && action != nil {
			action()
			rc.sent = true
		}
		rc.cycleLogic7++
		if rc.cycleLogic7 > 62 {
			rc.cycleLogic7 = 0
			s.emit("ANTICHEAT_CYCLELOGIC7", nil)
		}
		rc.cycleLogic[4]++
		if rc.cycleLogic[4] > 192 {
			rc.cycleLogic[4] = 0
			s.emit("ANTICHEAT_CYCLELOGIC4", []byte{232})
		}
		rc.idleCycles++
		if rc.idleCycles > 4500 {
			rc.idleCycles -= 500
			s.emit("IDLE_TIMER", nil)
		}
		rc.heartbeat++
		if rc.heartbeat > 50 {
			s.emit("NO_TIMEOUT", nil)
		}
		if rc.sent {
			rc.heartbeat = 0
		}
	}
}

// mouseMoves encodes n sampler readings as the client does: a reading that
// moved a little is two bytes (4-bit count of idle readings before it, two
// 6-bit signed deltas).
func (s *session) mouseMoves(n int) []byte {
	rc := &s.rc
	var out []byte
	for range n {
		rc.mouseX = (rc.mouseX + 7) % 760
		rc.mouseY = (rc.mouseY + 3) % 500
		dx, dy := rc.mouseX-rc.trackedX, rc.mouseY-rc.trackedY
		rc.trackedX, rc.trackedY = rc.mouseX, rc.mouseY
		if dx >= -32 && dx <= 31 && dy >= -32 && dy <= 31 {
			v := (dx+32)<<6 | (dy + 32)
			out = append(out, byte(v>>8), byte(v))
			continue
		}
		v := 1<<23 | (rc.mouseY*765 + rc.mouseX)
		out = append(out, byte(v>>16), byte(v>>8), byte(v))
	}
	return out
}

// act runs fn — a click and the packets it produces — at the start of the
// next client tick, after the mouse packets that a click flushes.
func (s *session) act(fn func()) {
	if !s.rc.on {
		fn()
		return
	}
	s.rc.click = true
	s.pendingAct = fn
}

// holdCamera holds an arrow key for the given number of client cycles.
func (s *session) holdCamera(cycles int) { s.rc.cameraHeld = cycles }
