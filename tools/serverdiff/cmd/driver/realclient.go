package main

// The traffic a real client produces on its own, modelled on the game loop
// of the revision-245.2 client (Client.java updateGame). The client runs 50
// cycles a second — 30 to a server tick — and, in this order within a cycle:
//
//	ANTICHEAT_CYCLELOGIC5  every 86 cycles (updateLocChanges)
//	EVENT_TRACKING         NOT modelled: the input-tracking report the client
//	                       flushes while the server has tracking enabled
//	ANTICHEAT_CYCLELOGIC3  every 128 cycles, p3(4991788)
//	<the click being played, if any>
//	ANTICHEAT_CYCLELOGIC1  every 151 cycles, p1(43) (handleTabInput)
//	IDLE_TIMER             after 4500 cycles without input, then every 500
//	ANTICHEAT_CYCLELOGIC4  every 111 cycles, p4(0)
//	NO_TIMEOUT             when nothing has been sent for 50 cycles
//
// A session with realClient set gets this from harness.idle instead of the
// bare per-tick NO_TIMEOUT. Not modelled: ANTICHEAT_CYCLELOGIC2 (drawn frames,
// every 1803) and ANTICHEAT_CYCLELOGIC6 (every 1407 cycles), whose payloads
// are scrambled blocks, and the ANTICHEAT_OPLOGIC* packets the client attaches
// to some clicks. This revision has no mouse-click, mouse-move, camera or
// focus packets and no MAP_BUILD_COMPLETE (254 adds them), so a click sends
// nothing but its own packets and holding a camera key sends nothing at all.
type realClient struct {
	on          bool
	heartbeat   int
	cycleLogic1 int
	cycleLogic3 int
	cycleLogic4 int
	cycleLogic5 int
	idleCycles  int
	sent        bool // something went out this cycle
	rebuild     bool // a REBUILD_NORMAL arrived (nothing is owed at this revision)
	click       bool // a click happened this cycle
}

const cyclesPerTick = 30

// emit sends a packet and notes that the cycle was not silent.
func (s *session) emit(name string, payload []byte) {
	s.send(name, payload)
	s.rc.sent = true
}

// clientTick plays the 30 client cycles that precede a server tick.
func (s *session) clientTick() { s.clientTickWith(nil) }

// clientTickWith is clientTick with a user action in the first cycle.
func (s *session) clientTickWith(action func()) {
	rc := &s.rc
	for cycle := range cyclesPerTick {
		rc.sent = false
		rc.rebuild = false
		rc.cycleLogic5++
		if rc.cycleLogic5 > 85 {
			rc.cycleLogic5 = 0
			s.emit("ANTICHEAT_CYCLELOGIC5", nil)
		}
		rc.cycleLogic3++
		if rc.cycleLogic3 > 127 {
			rc.cycleLogic3 = 0
			s.emit("ANTICHEAT_CYCLELOGIC3", []byte{0x4c, 0x2b, 0x2c}) // p3(4991788)
		}
		if rc.click {
			rc.click = false
			rc.idleCycles = 0
		}
		if cycle == 0 && action != nil {
			action()
			rc.sent = true
		}
		rc.cycleLogic1++
		if rc.cycleLogic1 > 150 {
			rc.cycleLogic1 = 0
			s.emit("ANTICHEAT_CYCLELOGIC1", []byte{43})
		}
		rc.idleCycles++
		if rc.idleCycles > 4500 {
			rc.idleCycles -= 500
			s.emit("IDLE_TIMER", nil)
		}
		rc.cycleLogic4++
		if rc.cycleLogic4 > 110 {
			rc.cycleLogic4 = 0
			s.emit("ANTICHEAT_CYCLELOGIC4", []byte{0, 0, 0, 0})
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

// act runs fn — a click and the packets it produces — at the start of the
// next client tick.
func (s *session) act(fn func()) {
	if !s.rc.on {
		fn()
		return
	}
	s.rc.click = true
	s.pendingAct = fn
}

// holdCamera holds an arrow key for the given number of client cycles. The
// revision-245.2 client reports nothing while the camera turns; kept so the
// "client" scenario reads the same as on later revisions.
func (s *session) holdCamera(cycles int) { _ = cycles }
