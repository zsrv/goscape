package main

// The ANTICHEAT_* packets of the reference client (Client.java of
// LostCityRS/Client-Java, branch 274-GOSCAPE: otherOverlays, interactWithLoc,
// addProjectiles, doAction, minimapDraw, addPlayers, handleInputKey). None has a
// decoder in Engine-TS: the server must read exactly the packet's length and
// carry on with the next one. Two of them have a random length.
//
// Drawn-frame counters (static fields: they survive a logout, so a session
// may start with them anywhere):
//
//	cyclelogic1  addProjectiles, every frame; > 1174: opcode 12, size byte,
//	             [p2 11499]? p2 10548 [p1 139]? [p1 94]? p2 51693 p1 16
//	             p2 15036 [p1 65]? p1 random p2 22990 — each [..]? on a coin flip
//	cyclelogic3  minimapDraw, every frame; > 112: opcode 52, p1 50
//	cyclelogic5  otherOverlays, every frame with crossMode 2; > 57: opcode 100
//	cyclelogic6  addPlayers, on reaching the minimap flag; > 122: opcode 188, p1 62
//
// Click counters (oplogic1..9 are reset by a login; a counter that has
// passed its threshold stays there, so every later click of that kind
// carries the packet):
//
//	cyclelogic2  interactWithLoc, every loc click; > 1086, BEFORE the route:
//	             opcode 149, size byte, [p2 16791]? p1 254 p2 random p2 16128
//	             p2 52610 p2 random p2 55420 [p2 35025]? p2 46628 p1 random
//	oplogic1     OPLOC2: += the loc's local z; >= 139: opcode 219, p4 0, BEFORE the route
//	oplogic2     OPLOC3: ++; >= 124: opcode 201, p2 37954, BEFORE the route
//	oplogic3     OPOBJ5: += the build area's base z; >= 118: opcode 41, p4 0, after the route
//	oplogic4     OPPLAYER1: ++; >= 52: opcode 80, p1 131, after the route
//	oplogic5     OPPLAYER4: += the player's index; >= 66: opcode 235, p1 154, after the route
//	oplogic6     INV_BUTTON1: ++ when (obj & 3) == 0; >= 133: opcode 250, p2 6118
//	oplogic7     OPOBJ1: ++ when (local x & 3) == 0; >= 123: opcode 25, p4 0, after the route
//	oplogic8     OPOBJ4: += the obj's local z; >= 75: opcode 0, p1 19, after the route
//	oplogic9     OPHELD4: ++; >= 116: opcode 24, p3 13018169
//
// "after the route" = between MOVE_OPCLICK and the op packet.

// random is the client's Math.random(): a private xorshift stream, so that
// both servers are sent the same bytes.
func (rc *realClient) random(n int) int {
	if rc.rnd == 0 {
		rc.rnd = 0x9e3779b9
	}
	rc.rnd ^= rc.rnd << 13
	rc.rnd ^= rc.rnd >> 17
	rc.rnd ^= rc.rnd << 5
	return int(rc.rnd>>8) % n
}

func (rc *realClient) coin() bool { return rc.random(2) == 0 }

// cycleLogic1 is the payload of ANTICHEAT_CYCLELOGIC1 (10..15 bytes).
func (rc *realClient) cycleLogic1() []byte {
	var b []byte
	if rc.coin() {
		b = append(b, p2(11499)...)
	}
	b = append(b, p2(10548)...)
	if rc.coin() {
		b = append(b, 139)
	}
	if rc.coin() {
		b = append(b, 94)
	}
	b = append(b, p2(51693)...)
	b = append(b, 16)
	b = append(b, p2(15036)...)
	if rc.coin() {
		b = append(b, 65)
	}
	b = append(b, byte(rc.random(256)))
	return append(b, p2(22990)...)
}

// cycleLogic2 is the payload of ANTICHEAT_CYCLELOGIC2 (14..18 bytes).
func (rc *realClient) cycleLogic2() []byte {
	var b []byte
	if rc.coin() {
		b = append(b, p2(16791)...)
	}
	b = append(b, 254)
	b = append(b, p2(rc.random(65536))...)
	b = append(b, p2(16128)...)
	b = append(b, p2(52610)...)
	b = append(b, p2(rc.random(65536))...)
	b = append(b, p2(55420)...)
	if rc.coin() {
		b = append(b, p2(35025)...)
	}
	b = append(b, p2(46628)...)
	return append(b, byte(rc.random(256)))
}

// drawFrame is what drawing one frame writes (Client.java drawScene ->
// addPlayers, addProjectiles; otherOverlays; minimapDraw).
func (s *session) drawFrame() {
	rc := &s.rc
	if rc.flagSet && s.px == rc.flagX && s.pz == rc.flagZ {
		rc.flagSet = false
		rc.cycleLogic[6]++
		if rc.cycleLogic[6] > 122 {
			rc.cycleLogic[6] = 0
			s.emit("ANTICHEAT_CYCLELOGIC6", []byte{62})
		}
	}
	rc.cycleLogic[1]++
	if rc.cycleLogic[1] > 1174 {
		rc.cycleLogic[1] = 0
		s.emit("ANTICHEAT_CYCLELOGIC1", rc.cycleLogic1())
	}
	if rc.crossFrames > 0 {
		rc.crossFrames--
		rc.cycleLogic[5]++
		if rc.cycleLogic[5] > 57 {
			rc.cycleLogic[5] = 0
			s.emit("ANTICHEAT_CYCLELOGIC5", nil)
		}
	}
	rc.cycleLogic[3]++
	if rc.cycleLogic[3] > 112 {
		rc.cycleLogic[3] = 0
		s.emit("ANTICHEAT_CYCLELOGIC3", []byte{50})
	}
}

// opCross is what every op click that draws the red cross does (crossMode =
// 2, crossCycle = 0; the cross lasts 20 cycles).
func (s *session) opCross() { s.rc.crossFrames = 20 }

// setFlag notes the destination of a route the client just sent.
func (s *session) setFlag(x, z int) {
	s.rc.flagSet, s.rc.flagX, s.rc.flagZ = true, x, z
}

// opLogic bumps counter n by add and, once it has reached limit, sends the
// packet (the counter is never reset within a session).
func (s *session) opLogic(n, add, limit int, name string, payload []byte) {
	if !s.rc.on {
		return
	}
	s.rc.opLogic[n] += add
	if s.rc.opLogic[n] >= limit {
		s.send(name, payload)
	}
}

// locClicked is the head of interactWithLoc: cyclelogic2.
func (s *session) locClicked() {
	rc := &s.rc
	if !rc.on {
		return
	}
	rc.cycleLogic[2]++
	if rc.cycleLogic[2] > 1086 {
		rc.cycleLogic[2] = 0
		s.send("ANTICHEAT_CYCLELOGIC2", rc.cycleLogic2())
	}
}
