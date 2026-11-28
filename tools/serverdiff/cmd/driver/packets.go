package main

import (
	"github.com/zsrv/goscape/pkg/io/packet"
	jstring "github.com/zsrv/goscape/pkg/util/jstring"
	"github.com/zsrv/goscape/pkg/wordenc/wordpack"
)

// Client packet payloads, laid out as the reference's decoders read them
// (src/network/game/client/codec/*Decoder.ts @9aadcec4).

func p2(v int) []byte { return []byte{byte(v >> 8), byte(v)} }

func cat(parts ...[]byte) []byte {
	var out []byte
	for _, p := range parts {
		out = append(out, p...)
	}
	return out
}

// cheat sends ::<text> (ClientCheatDecoder: gjstr).
func (s *session) cheat(text string) {
	s.send("CLIENT_CHEAT", append([]byte(text), 10))
}

// walk sends MOVE_GAMECLICK with a single waypoint (MoveClickDecoder: g1
// ctrl, g2 x, g2 z, then signed byte pairs relative to the first).
func (s *session) walk(x, z int, run bool) {
	ctrl := byte(0)
	if run {
		ctrl = 1
	}
	s.send("MOVE_GAMECLICK", cat([]byte{ctrl}, p2(x), p2(z)))
}

// walkPath sends MOVE_GAMECLICK with several waypoints; the first is
// absolute, the rest are sent as offsets from it.
func (s *session) walkPath(run bool, pts ...[2]int) {
	ctrl := byte(0)
	if run {
		ctrl = 1
	}
	b := cat([]byte{ctrl}, p2(pts[0][0]), p2(pts[0][1]))
	for _, p := range pts[1:] {
		b = append(b, byte(p[0]-pts[0][0]), byte(p[1]-pts[0][1]))
	}
	s.send("MOVE_GAMECLICK", b)
}

// ifButton sends IF_BUTTON (IfButtonDecoder: g2 com).
func (s *session) ifButton(com string) {
	s.send("IF_BUTTON", p2(s.h.names.id("interface", com)))
}

// opHeld sends OPHELD<op> (OpHeldDecoder: g2 obj, g2 slot, g2 com). A real
// client precedes OPHELD1 with ANTICHEAT_OPLOGIC3 once the obj ids it has
// clicked add up to 97, and OPHELD4 with ANTICHEAT_OPLOGIC5 from its 90th
// click on a slot that is a multiple of four (Client.java useMenuOption,
// actions 405 and 478).
func (s *session) opHeld(op int, obj string, slot int, com string) {
	switch op {
	case 1:
		s.oplogic(3, s.h.names.id("obj", obj), []byte{0xe4, 0x2d, 0x18}) // p3(14953816)
	case 4:
		s.oplogic(5, low2Clear(slot), nil)
	}
	s.send("OPHELD"+string(rune('0'+op)), cat(p2(s.h.names.id("obj", obj)), p2(slot), p2(s.h.names.id("interface", com))))
}

// invButton sends INV_BUTTON<op> (InvButtonDecoder: g2 obj, g2 slot, g2 com).
// A real client precedes INV_BUTTON5 with ANTICHEAT_OPLOGIC7 (counting
// component ids that are multiples of four, from 55) and INV_BUTTON4 with
// ANTICHEAT_OPLOGIC9 (slots that are multiples of four, from 130)
// (Client.java useMenuOption, actions 415 and 892).
func (s *session) invButton(op int, obj string, slot int, com string) {
	switch op {
	case 5:
		s.oplogic(7, low2Clear(s.h.names.id("interface", com)), []byte{0, 0, 0, 0})
	case 4:
		s.oplogic(9, low2Clear(slot), []byte{177})
	}
	s.send("INV_BUTTON"+string(rune('0'+op)), cat(p2(s.h.names.id("obj", obj)), p2(slot), p2(s.h.names.id("interface", com))))
}

// opObj sends OPOBJ<op> (OpObjDecoder: g2 x, g2 z, g2 obj).
func (s *session) opObj(op, x, z int, obj string) {
	s.send("OPOBJ"+string(rune('0'+op)), cat(p2(x), p2(z), p2(s.h.names.id("obj", obj))))
}

// opLoc sends OPLOC<op> (OpLocDecoder: g2 x, g2 z, g2 loc).
func (s *session) opLoc(op, x, z int, loc string) {
	s.send("OPLOC"+string(rune('0'+op)), cat(p2(x), p2(z), p2(s.h.names.id("loc", loc))))
}

// opNpc sends OPNPC<op> (OpNpcDecoder: g2 nid). A real client puts
// ANTICHEAT_OPLOGIC2 between the route and OPNPC3, and ANTICHEAT_OPLOGIC4
// between the route and OPNPC5, counting npc indexes that are multiples of
// four, from 124 and 85 (Client.java useMenuOption, actions 6 and 245).
func (s *session) opNpc(op, nid int) {
	switch op {
	case 3:
		s.oplogic(2, low2Clear(nid), []byte{0, 0, 0, 0})
	case 5:
		s.oplogic(4, low2Clear(nid), p2(39596))
	}
	s.send("OPNPC"+string(rune('0'+op)), p2(nid))
}

// opPlayer sends OPPLAYER<op> (OpPlayerDecoder: g2 slot). A real client puts
// ANTICHEAT_OPLOGIC8 between the route and its 90th and later OPPLAYER2
// (Client.java useMenuOption, action 151).
func (s *session) opPlayer(op, slot int) {
	if op == 2 {
		s.oplogic(8, 1, p2(31114))
	}
	s.send("OPPLAYER"+string(rune('0'+op)), p2(slot))
}

// say sends MESSAGE_PUBLIC (MessagePublicDecoder: g1 colour, g1 effect,
// word-packed text).
func (s *session) say(colour, effect int, text string) {
	pk := packet.NewPacket(nil)
	wordpack.Pack(pk, text)
	s.send("MESSAGE_PUBLIC", cat([]byte{byte(colour), byte(effect)}, pk.Bytes()))
}

func name37(name string) []byte {
	v := jstring.ToBase37(name)
	b := make([]byte, 8)
	for i := range 8 {
		b[i] = byte(v >> (56 - 8*i))
	}
	return b
}

// pm sends MESSAGE_PRIVATE (MessagePrivateDecoder: g8 name37, word-packed text).
func (s *session) pm(to, text string) {
	pk := packet.NewPacket(nil)
	wordpack.Pack(pk, text)
	s.send("MESSAGE_PRIVATE", cat(name37(to), pk.Bytes()))
}

func (s *session) friendAdd(name string) { s.send("FRIENDLIST_ADD", name37(name)) }
func (s *session) friendDel(name string) { s.send("FRIENDLIST_DEL", name37(name)) }
func (s *session) ignoreAdd(name string) { s.send("IGNORELIST_ADD", name37(name)) }

// design sends IF_PLAYERDESIGN with the default male look (IfPlayerDesignDecoder:
// g1 gender, 7 x g1 idkit, 5 x g1 colour).
func (s *session) design() {
	s.send("IF_PLAYERDESIGN", []byte{0, 0, 10, 18, 26, 33, 36, 42, 0, 0, 0, 0, 0})
}

// invButtonD sends INV_BUTTOND, an item dragged onto another slot of the
// same inventory (InvButtonDDecoder: g2 com, g2 slot, g2 target slot, g1
// mode — 0 swaps, 1 inserts).
func (s *session) invButtonD(com string, slot, target, mode int) {
	s.send("INV_BUTTOND", cat(p2(s.h.names.id("interface", com)), p2(slot), p2(target), []byte{byte(mode)}))
}

// opHeldU sends OPHELDU, one held item used on another (OpHeldUDecoder: g2
// obj, g2 slot, g2 com, then the same three for the item being used).
func (s *session) opHeldU(obj string, slot int, com, useObj string, useSlot int, useCom string) {
	s.send("OPHELDU", cat(p2(s.h.names.id("obj", obj)), p2(slot), p2(s.h.names.id("interface", com)),
		p2(s.h.names.id("obj", useObj)), p2(useSlot), p2(s.h.names.id("interface", useCom))))
}

// opHeldT sends OPHELDT, a spell cast on a held item (OpHeldTDecoder: g2
// obj, g2 slot, g2 com, g2 spell component).
func (s *session) opHeldT(obj string, slot int, com, spell string) {
	s.send("OPHELDT", cat(p2(s.h.names.id("obj", obj)), p2(slot), p2(s.h.names.id("interface", com)), p2(s.h.names.id("interface", spell))))
}

// chatSetMode sends CHAT_SETMODE (ChatSetModeDecoder: g1 public, g1 private,
// g1 trade).
func (s *session) chatSetMode(public, private, trade int) {
	s.send("CHAT_SETMODE", []byte{byte(public), byte(private), byte(trade)})
}

// reportAbuse sends REPORT_ABUSE (ReportAbuseDecoder: g8 name37, g1 reason,
// g1 mute).
func (s *session) reportAbuse(name string, reason int, mute bool) {
	m := byte(0)
	if mute {
		m = 1
	}
	s.send("REPORT_ABUSE", cat(name37(name), []byte{byte(reason), m}))
}

// resumeCount sends RESUME_P_COUNTDIALOG, the number typed into an "Enter
// amount" box (ResumePCountDialogDecoder: g4s).
func (s *session) resumeCount(v int) {
	s.send("RESUME_P_COUNTDIALOG", []byte{byte(v >> 24), byte(v >> 16), byte(v >> 8), byte(v)})
}

func (s *session) ignoreDel(name string) { s.send("IGNORELIST_DEL", name37(name)) }
