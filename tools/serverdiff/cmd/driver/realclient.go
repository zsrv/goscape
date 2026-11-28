package main

// The traffic a real client produces on its own, modelled on the game loop
// of the revision-245.2 client (Client.java updateGame). The client runs 50
// cycles a second — 30 to a server tick — and, in this order within a cycle:
//
//	<answers to the packets read this cycle>: the last EVENT_TRACKING report
//	                       when FINISH_TRACKING is read (Client.java readPacket)
//	ANTICHEAT_CYCLELOGIC5  every 86 cycles (updateLocChanges)
//	EVENT_TRACKING         a full report (just under 500 bytes of recorded
//	                       input), while the server has tracking enabled
//	ANTICHEAT_CYCLELOGIC6  every 1407 cycles, a scrambled block (updatePlayers)
//	ANTICHEAT_CYCLELOGIC3  every 128 cycles, p3(4991788)
//	<the click being played, if any — with the ANTICHEAT_OPLOGIC packet the
//	 client attaches to it, see oplogic below>
//	ANTICHEAT_CYCLELOGIC1  every 151 cycles, p1(43) (handleTabInput)
//	IDLE_TIMER             after 4500 cycles without input, then every 500
//	ANTICHEAT_CYCLELOGIC4  every 111 cycles, p4(0)
//	NO_TIMEOUT             when nothing has been sent for 50 cycles
//	ANTICHEAT_CYCLELOGIC2  every 1803 drawn frames, a scrambled block; written
//	                       while drawing, so it leaves with the next cycle
//
// A session with realClient set gets this from harness.idle instead of the
// bare per-tick NO_TIMEOUT. This revision has no mouse-click, mouse-move,
// camera or focus packets and no MAP_BUILD_COMPLETE (254 adds them), so a
// click sends nothing but its own packets and holding a camera key sends
// nothing at all.
//
// The scrambled blocks of ANTICHEAT_CYCLELOGIC2/6 contain bytes the client
// takes from Math.random; the driver takes them from a generator of its own
// (rcRand), seeded from the connection name, so both servers are sent the
// same bytes.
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

	cycleLogic2 int
	cycleLogic6 int
	drawn       bool   // ANTICHEAT_CYCLELOGIC2 was written while drawing the last cycle
	rnd         uint32 // rcRand state

	// The ANTICHEAT_OPLOGIC counters (Client.java useMenuOption). Each counts
	// some property of one kind of click since the login and, from the click
	// that takes it to its threshold on, EVERY click of that kind is preceded
	// by the packet: the client never resets them before the next login.
	oplogic [10]int // [1..9]

	// Input tracking (InputTracking.java). ENABLE_TRACKING starts a recording
	// of mouse and key events; whenever the buffer would reach 500 bytes it is
	// set aside and sent as EVENT_TRACKING on the next cycle; FINISH_TRACKING
	// sends what is left (nothing at all, if no input was recorded).
	trackOn     bool
	trackEnable bool   // ENABLE_TRACKING arrived with the last tick
	trackFinish bool   // FINISH_TRACKING arrived with the last tick
	trackOut    []byte // InputTracking.outBuffer
	trackOld    []byte // InputTracking.oldBuffer
	mouse       bool   // the user is moving the mouse: an event every third cycle
	mouseCycle  int
	mouseX      int
	mouseY      int
}

// oplogicLimit is the value from which a counter's packet is sent
// (Client.java: `if (oplogicN >= limit)`).
var oplogicLimit = [10]int{0, 99, 124, 97, 85, 90, 92, 55, 90, 130}

// age puts every ANTICHEAT_OPLOGIC counter at its threshold: the client of a
// player some hours into a session, which attaches the packet to every click
// of the nine kinds.
func (rc *realClient) age() { rc.oplogic = oplogicLimit }

// rcRand is the driver's stand-in for the client's Math.random.
func (rc *realClient) rcRand(n int) int {
	rc.rnd = rc.rnd*1103515245 + 12345
	return int(rc.rnd>>16) % n
}

// oplogic plays one ANTICHEAT_OPLOGIC counter: add to it, and send the packet
// if it has reached its threshold. A session that is not a real client sends
// nothing.
func (s *session) oplogic(n, add int, payload []byte) {
	if !s.rc.on {
		return
	}
	s.rc.oplogic[n] += add
	if s.rc.oplogic[n] >= oplogicLimit[n] {
		s.emit("ANTICHEAT_OPLOGIC"+string(rune('0'+n)), payload)
	}
}

// low2Clear is the client's `if ((v & 0x3) == 0) counter++`.
func low2Clear(v int) int {
	if v&3 == 0 {
		return 1
	}
	return 0
}

// track records one input event of n bytes (InputTracking.ensureCapacity:
// a buffer that would reach 500 bytes is set aside for the next cycle).
func (rc *realClient) track(ev ...byte) {
	if !rc.trackOn {
		return
	}
	if len(rc.trackOut)+len(ev) >= 500 {
		rc.trackOld = rc.trackOut
		rc.trackOut = nil
	}
	rc.trackOut = append(rc.trackOut, ev...)
}

// trackClick records a left click (InputTracking.mousePressed, then
// mouseReleased two cycles later).
func (rc *realClient) trackClick() {
	rc.mouseX, rc.mouseY = (rc.mouseX+97)%765, (rc.mouseY+53)%503
	v := rc.mouseY<<10 + rc.mouseX
	rc.track(2, 6, byte(v>>16), byte(v>>8), byte(v))
	rc.track(4, 4)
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
		rc.sent = rc.drawn
		rc.drawn = false
		rc.rebuild = false
		if cycle == 0 {
			// the packets of the last tick are read first (readPacket)
			if rc.trackEnable {
				rc.trackEnable = false
				rc.trackOn, rc.trackOut, rc.trackOld = true, nil, nil
			}
			if rc.trackFinish {
				rc.trackFinish = false
				if rc.trackOn && len(rc.trackOut) > 0 {
					s.emit("EVENT_TRACKING", rc.trackOut)
				}
				rc.trackOn, rc.trackOut, rc.trackOld = false, nil, nil
			}
		}
		rc.cycleLogic5++
		if rc.cycleLogic5 > 85 {
			rc.cycleLogic5 = 0
			s.emit("ANTICHEAT_CYCLELOGIC5", nil)
		}
		if rc.trackOld != nil {
			if rc.trackOn {
				s.emit("EVENT_TRACKING", rc.trackOld)
			}
			rc.trackOld = nil
		}
		rc.cycleLogic6++
		if rc.cycleLogic6 > 1406 {
			rc.cycleLogic6 = 0
			b := []byte{162, 22}
			if rc.rcRand(2) == 0 {
				b = append(b, 84)
			}
			b = append(b, p2(31824)...)
			b = append(b, p2(13490)...)
			if rc.rcRand(2) == 0 {
				b = append(b, 123)
			}
			if rc.rcRand(2) == 0 {
				b = append(b, 134)
			}
			b = append(b, 100, 94)
			b = append(b, p2(35521)...)
			s.emit("ANTICHEAT_CYCLELOGIC6", b)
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
			rc.trackClick()
			action()
			rc.sent = true
		}
		if rc.mouse {
			// GameShell.mouseMoved: at most one event every 50 ms, and any
			// movement is input (idleCycles = 0)
			rc.mouseCycle++
			if rc.mouseCycle%3 == 0 {
				rc.idleCycles = 0
				rc.track(5, 6, byte((rc.mouseCycle/3%15+1)<<4|(rc.mouseCycle/3%13+2)))
			}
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
		// drawing the frame (Client.java drawScene)
		rc.cycleLogic2++
		if rc.cycleLogic2 > 1802 {
			rc.cycleLogic2 = 0
			b := cat(p2(29711), []byte{70, byte(rc.rcRand(256)), 242, 186, 39, 61})
			if rc.rcRand(2) == 0 {
				b = append(b, 13)
			}
			if rc.rcRand(2) == 0 {
				b = append(b, p2(57856)...)
			}
			b = append(b, p2(rc.rcRand(65536))...)
			s.send("ANTICHEAT_CYCLELOGIC2", b)
			rc.drawn = true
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
