package main

// The traffic a real client produces on its own, modelled on the game loop
// of the revision-225 client (the reference Java client, client.java
// updateGame). The client runs 50 cycles a second — 30 to a server tick — and,
// in this order within a cycle:
//
//	ANTICHEAT_CYCLELOGIC2  written while DRAWING the previous frame, every
//	                       1803 frames (taken as one frame a cycle), so it
//	                       leaves at the head of this cycle's packets: p2
//	                       29711, p1 70, p1 random, p1 242, p1 186, p1 39,
//	                       p1 61, [p1 13], [p2 57856], p2 random — the two
//	                       bracketed parts each on a coin toss
//	REBUILD_GETMAPS        on a REBUILD_NORMAL: the land and loc files the
//	                       client does not have (p1 type, p1 mapsquare x, p1
//	                       mapsquare z each). Modelled as a client with an
//	                       empty cache: every file the packet lists.
//	EVENT_TRACKING         on a FINISH_TRACKING: what is left of the input
//	                       report (InputTracking.stop), if anything
//	EVENT_TRACKING         a full input report (InputTracking.flush): while
//	                       the server has tracking enabled (ENABLE_TRACKING)
//	                       the client records its mouse and key events and
//	                       hands over each buffer as it nears 500 bytes
//	ANTICHEAT_CYCLELOGIC6  every 1407 cycles (updatePlayers): p1 162, p1 22,
//	                       [p1 84], p2 31824, p2 13490, [p1 123], [p1 134],
//	                       p1 100, p1 94, p2 35521
//	ANTICHEAT_CYCLELOGIC5  every 86 cycles (updateMergeLocs)
//	EVENT_CAMERA_POSITION  while an arrow key is held, every 7th cycle: p2
//	                       pitch, p2 yaw, p1 minimap angle, p1 minimap zoom
//	ANTICHEAT_CYCLELOGIC3  every 128 cycles, p3(4991788)
//	<the click being played, if any — with the ANTICHEAT_OPLOGIC packet the
//	 client attaches to it, see clicks.go>
//	ANTICHEAT_CYCLELOGIC1  every 151 cycles, p1(43) (handleTabInput)
//	IDLE_TIMER             after 4500 cycles without input, then every 500
//	ANTICHEAT_CYCLELOGIC4  every 111 cycles, p4(0)
//	NO_TIMEOUT             when nothing has been sent for 50 cycles
//
// A session with realClient set gets this from harness.idle instead of the
// bare per-tick NO_TIMEOUT.
//
// The client's own random numbers (the scrambled CYCLELOGIC blocks) are a
// fixed sequence here, the same in both runs. The input report is modelled as
// a mouse that never stops: one small move every third cycle (the client
// records a move at most every 50 ms), three bytes each — type 5, the time
// since the last event in 10 ms units, the packed delta — so a 498-byte
// report every 498 cycles. The server does not read the events at this pin
// unless it is profiling the player (EventTrackingHandler.ts).
//
// This revision has no mouse-click, mouse-move or focus packets and no
// MAP_BUILD_COMPLETE (254 adds them).
type realClient struct {
	on          bool
	heartbeat   int
	cycleLogic1 int
	cycleLogic2 int
	cycleLogic3 int
	cycleLogic4 int
	cycleLogic5 int
	cycleLogic6 int
	drawn2      bool // a CYCLELOGIC2 written while drawing, not yet sent
	idleCycles  int
	cameraHeld  int // cycles left with an arrow key held
	cameraWrite int
	yaw         int
	sent        bool   // something went out this cycle
	rebuild     bool   // a REBUILD_NORMAL arrived
	mapRequest  []byte // the REBUILD_GETMAPS it calls for
	click       bool   // a click happened this cycle
	rnd         uint32 // the client's own Math.random

	oplogic [10]int // the ANTICHEAT_OPLOGIC counters, see clicks.go

	tracking   bool   // ENABLE_TRACKING arrived, FINISH_TRACKING has not
	trackStop  bool   // FINISH_TRACKING arrived
	trackBuf   []byte // InputTracking.outBuffer
	trackOld   []byte // InputTracking.oldBuffer: a full report to hand over
	trackMouse int    // cycles since the last recorded mouse move
	enabled    int    // ENABLE_TRACKING packets seen
	finished   int    // FINISH_TRACKING packets seen
}

// login is the client's reset at login: the op counters start again
// (client.java: oplogic1..9 = 0) and input tracking is off.
func (rc *realClient) login() {
	rc.oplogic = [10]int{}
	rc.tracking, rc.trackStop, rc.trackBuf, rc.trackOld = false, false, nil, nil
}

// enableTracking is InputTracking.setEnabled.
func (rc *realClient) enableTracking() {
	rc.tracking, rc.trackBuf, rc.trackOld, rc.trackMouse = true, nil, nil, 0
	rc.enabled++
}

// random is the client's Math.random() * n, truncated.
func (rc *realClient) random(n int) int {
	rc.rnd = rc.rnd*1664525 + 1013904223
	return int(uint64(rc.rnd) * uint64(n) >> 32)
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
		if rc.drawn2 {
			rc.drawn2 = false
			b := cat(p2(29711), []byte{70, byte(rc.random(256)), 242, 186, 39, 61})
			if rc.random(2) == 0 {
				b = append(b, 13)
			}
			if rc.random(2) == 0 {
				b = append(b, p2(57856)...)
			}
			s.emit("ANTICHEAT_CYCLELOGIC2", append(b, p2(rc.random(65536))...))
		}
		if rc.rebuild {
			rc.rebuild = false
			s.emit("REBUILD_GETMAPS", rc.mapRequest)
		}
		if rc.trackStop {
			// InputTracking.stop: the rest of the report, then tracking is off
			rc.trackStop = false
			rc.finished++
			if rc.tracking && len(rc.trackBuf) > 0 {
				s.emit("EVENT_TRACKING", rc.trackBuf)
			}
			rc.tracking, rc.trackBuf, rc.trackOld = false, nil, nil
		}
		if rc.tracking {
			rc.trackMouse++
			if rc.trackMouse >= 3 {
				// mouseMoved: a move of (+1, 0) pixels 60 ms after the last event
				rc.trackMouse = 0
				if len(rc.trackBuf)+3 >= 500 { // ensureCapacity(3)
					rc.trackOld, rc.trackBuf = rc.trackBuf, nil
				}
				rc.trackBuf = append(rc.trackBuf, 5, 6, 1+8+(0+8)<<4)
			}
			if rc.trackOld != nil { // InputTracking.flush
				s.emit("EVENT_TRACKING", rc.trackOld)
				rc.trackOld = nil
			}
		}
		rc.cycleLogic6++
		if rc.cycleLogic6 > 1406 {
			rc.cycleLogic6 = 0
			b := []byte{162, 22}
			if rc.random(2) == 0 {
				b = append(b, 84)
			}
			b = append(b, cat(p2(31824), p2(13490))...)
			if rc.random(2) == 0 {
				b = append(b, 123)
			}
			if rc.random(2) == 0 {
				b = append(b, 134)
			}
			s.emit("ANTICHEAT_CYCLELOGIC6", append(b, cat([]byte{100, 94}, p2(35521))...))
		}
		rc.cycleLogic5++
		if rc.cycleLogic5 > 85 {
			rc.cycleLogic5 = 0
			s.emit("ANTICHEAT_CYCLELOGIC5", nil)
		}
		if rc.cameraHeld > 0 {
			rc.cameraHeld--
			rc.yaw = (rc.yaw + 24) & 0x7ff
			rc.idleCycles = 0
			rc.cameraWrite++
			if rc.cameraWrite > 6 { // `cameraMovedWrite++ > 5`
				rc.cameraWrite = 0
				s.emit("EVENT_CAMERA_POSITION", cat(p2(128), p2(rc.yaw), []byte{0, 0}))
			}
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
		// the frame drawn after this cycle
		rc.cycleLogic2++
		if rc.cycleLogic2 > 1802 {
			rc.cycleLogic2 = 0
			rc.drawn2 = true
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

// holdCamera holds an arrow key for the given number of client cycles.
func (s *session) holdCamera(cycles int) { s.rc.cameraHeld = cycles }

// mapRequestFor builds the REBUILD_GETMAPS a client with an empty cache sends
// for a REBUILD_NORMAL payload (g2 zone x, g2 zone z, then per mapsquare g1 x,
// g1 z, g4 land crc, g4 loc crc): a land entry (type 0) for every non-zero
// land crc and a loc entry (type 1) for every non-zero loc crc, in the
// packet's order.
func mapRequestFor(payload []byte) []byte {
	var out []byte
	for i := 4; i+10 <= len(payload); i += 10 {
		x, z := payload[i], payload[i+1]
		if payload[i+2]|payload[i+3]|payload[i+4]|payload[i+5] != 0 {
			out = append(out, 0, x, z)
		}
		if payload[i+6]|payload[i+7]|payload[i+8]|payload[i+9] != 0 {
			out = append(out, 1, x, z)
		}
	}
	return out
}
