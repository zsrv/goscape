package main

// The traffic a real client produces on its own, modelled on the game loop
// of the revision-225 client (the reference Java client, client.java
// updateGame). The client runs 50 cycles a second — 30 to a server tick — and,
// in this order within a cycle:
//
//	REBUILD_GETMAPS        on a REBUILD_NORMAL: the land and loc files the
//	                       client does not have (p1 type, p1 mapsquare x, p1
//	                       mapsquare z each). Modelled as a client with an
//	                       empty cache: every file the packet lists.
//	ANTICHEAT_CYCLELOGIC5  every 86 cycles (updateLocChanges)
//	EVENT_TRACKING         NOT modelled: the input-tracking report the client
//	                       flushes while the server has tracking enabled
//	EVENT_CAMERA_POSITION  while an arrow key is held, every 7th cycle: p2
//	                       pitch, p2 yaw, p1 minimap angle, p1 minimap zoom
//	ANTICHEAT_CYCLELOGIC3  every 128 cycles, p3(4991788)
//	<the click being played, if any>
//	ANTICHEAT_CYCLELOGIC1  every 151 cycles, p1(43) (handleTabInput)
//	IDLE_TIMER             after 4500 cycles without input, then every 500
//	ANTICHEAT_CYCLELOGIC4  every 111 cycles, p4(0)
//	NO_TIMEOUT             when nothing has been sent for 50 cycles
//
// A session with realClient set gets this from harness.idle instead of the
// bare per-tick NO_TIMEOUT. Not modelled: ANTICHEAT_CYCLELOGIC2 (drawn frames,
// every 1803) and ANTICHEAT_CYCLELOGIC6, whose payloads are scrambled blocks,
// and the ANTICHEAT_OPLOGIC* packets the client attaches to some clicks. This
// revision has no mouse-click, mouse-move or focus packets and no
// MAP_BUILD_COMPLETE (254 adds them).
type realClient struct {
	on          bool
	heartbeat   int
	cycleLogic1 int
	cycleLogic3 int
	cycleLogic4 int
	cycleLogic5 int
	idleCycles  int
	cameraHeld  int // cycles left with an arrow key held
	cameraWrite int
	yaw         int
	sent        bool   // something went out this cycle
	rebuild     bool   // a REBUILD_NORMAL arrived
	mapRequest  []byte // the REBUILD_GETMAPS it calls for
	click       bool   // a click happened this cycle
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
		if rc.rebuild {
			rc.rebuild = false
			s.emit("REBUILD_GETMAPS", rc.mapRequest)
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
