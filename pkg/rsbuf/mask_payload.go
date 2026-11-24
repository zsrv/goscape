package rsbuf

import "github.com/zsrv/goscape/pkg/io/packet"

// writeMaskHeader writes the 1- or 2-byte mask header. If mask value > 0xff,
// MaskBig is OR'd in and the header is IP2 (little-endian u16).
func writeMaskHeader(buf *packet.Packet, masks int) {
	if masks > 0xff {
		buf.IP2(uint16(masks | MaskBig))
	} else {
		buf.P1(uint8(masks))
	}
}

// writeMaskPayloads writes mask payloads in canonical rsbuf order
// (rsbuf 244 info.rs:362-404), matching Java client `getPlayerExtended` read order
// (client.java:10444-10559). Order is ascending bit-value:
// APPEARANCE -> ANIM -> FACE_ENTITY -> SAY -> DAMAGE -> FACE_COORD ->
// CHAT -> SPOT_ANIM -> EXACT_MOVE -> DAMAGE2 (LAST, info.rs:402-404).
//
// forceMasks is the effective mask set to write (may differ from p.Masks() for
// low-def variants). Callers requesting CHAT suppression must pre-strip
// MaskChat from forceMasks before calling (see buildPayload at renderer.go:122).
//
// Returns the offset within buf.Data of the EXACT_MOVE payload's first byte,
// or -1 when the block carries no EXACT_MOVE. The four coordinate bytes there
// are relative to the OBSERVER's build-area origin (see writeExactMove), so a
// cached block has to be patched per observer when it is copied out.
func writeMaskPayloads(buf *packet.Packet, p PlayerSource, forceMasks int) (exactOff int) {
	exactOff = -1
	if forceMasks&MaskAppearance != 0 {
		writeAppearance(buf, p)
	}
	if forceMasks&MaskAnim != 0 {
		writeAnim(buf, p)
	}
	if forceMasks&MaskFaceEntity != 0 {
		writeFaceEntity(buf, p)
	}
	if forceMasks&MaskSay != 0 {
		writeSay(buf, p)
	}
	if forceMasks&MaskDamage != 0 {
		writeDamage(buf, p)
	}
	if forceMasks&MaskFaceCoord != 0 {
		writeFaceCoord(buf, p)
	}
	if forceMasks&MaskChat != 0 {
		writeChat(buf, p)
	}
	if forceMasks&MaskSpotAnim != 0 {
		writeSpotAnim(buf, p)
	}
	if forceMasks&MaskExactMove != 0 {
		exactOff = len(buf.Data)
		writeExactMove(buf, p, p.OriginX(), p.OriginZ())
	}
	// DAMAGE2 is written LAST — appended after EXACT_MOVE in rsbuf 244 (info.rs:402-404).
	if forceMasks&MaskDamage2 != 0 {
		writeDamage2(buf, p)
	}
	return exactOff
}

func writeAnim(buf *packet.Packet, p PlayerSource) {
	buf.P2(uint16(p.AnimID()))
	buf.P1(uint8(p.AnimDelay()))
}

func writeSay(buf *packet.Packet, p PlayerSource) {
	for _, b := range p.SayText() {
		buf.P1(b)
	}
	buf.P1(10) // line-feed terminator
}

// exactMoveLocalBase is the south-west tile of the 104x104 scene of a client
// whose build-area origin is (originX, originZ): `((origin >> 3) - 6) << 3`.
func exactMoveLocalBase(origin int) int { return ((origin >> 3) - 6) << 3 }

// writeExactMove writes the EXACT_MOVE payload. Its start/end coordinates are
// scene-local to whoever RECEIVES the block — the rsbuf crate this pin uses
// (@2004scape/rsbuf 254.1.0, info.rs:386-398):
//
//	let x: i32 = (((player.origin.x() as i32) >> 3) - 6) << 3;   // player = the observer
//	let z: i32 = (((player.origin.z() as i32) >> 3) - 6) << 3;
//	renderer.writeExactmove(&mut self.updates, exactmove.start_x - x, ...);
//
// which is why TS never caches this block. originX/originZ are that
// observer's origin.
func writeExactMove(buf *packet.Packet, p PlayerSource, originX, originZ int) {
	localOrigin := exactMoveLocalBase(originX)
	localZOrigin := exactMoveLocalBase(originZ)
	buf.P1(uint8(p.ExactStartX() - localOrigin))
	buf.P1(uint8(p.ExactStartZ() - localZOrigin))
	buf.P1(uint8(p.ExactEndX() - localOrigin))
	buf.P1(uint8(p.ExactEndZ() - localZOrigin))
	buf.P2(uint16(p.ExactBegin()))
	buf.P2(uint16(p.ExactFinish()))
	buf.P1(uint8(p.ExactDir()))
}

func writeFaceEntity(buf *packet.Packet, p PlayerSource) {
	buf.P2(uint16(p.FaceEntity()))
}

func writeFaceCoord(buf *packet.Packet, p PlayerSource) {
	buf.P2(uint16(p.FaceSquareX()))
	buf.P2(uint16(p.FaceSquareZ()))
}

func writeSpotAnim(buf *packet.Packet, p PlayerSource) {
	buf.P2(uint16(p.SpotAnimID()))
	buf.P4(uint32(p.SpotAnimHeight())<<16 | uint32(p.SpotAnimDelay()))
}

func writeAppearance(buf *packet.Packet, p PlayerSource) {
	app := p.AppearanceBytes()
	buf.P1(uint8(len(app)))
	buf.PData(app)
}

func writeDamage(buf *packet.Packet, p PlayerSource) {
	buf.P1(uint8(p.DamageAmt()))
	buf.P1(uint8(p.DamageType()))
	buf.P1(uint8(p.CurHP()))
	buf.P1(uint8(p.BaseHP()))
}

// writeDamage2 writes the DAMAGE2 payload — same 4-byte shape as DAMAGE
// (rsbuf 244 renderer.rs PlayerInfoDamage::new with damage_taken2/damage_type2).
func writeDamage2(buf *packet.Packet, p PlayerSource) {
	buf.P1(uint8(p.Damage2Amt()))
	buf.P1(uint8(p.Damage2Type()))
	buf.P1(uint8(p.CurHP()))
	buf.P1(uint8(p.BaseHP()))
}

func writeChat(buf *packet.Packet, p PlayerSource) {
	buf.P1(uint8(p.ChatColour()))
	buf.P1(uint8(p.ChatEffect()))
	buf.P1(uint8(p.ChatRights()))
	buf.P1(uint8(len(p.ChatBytes())))
	buf.PData(p.ChatBytes())
}
