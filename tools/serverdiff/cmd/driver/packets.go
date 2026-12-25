package main

import (
	"github.com/zsrv/goscape/pkg/io/packet"
	jstring "github.com/zsrv/goscape/pkg/util/jstring"
	"github.com/zsrv/goscape/pkg/wordenc/wordpack"
)

// Client packet payloads, laid out as the reference's decoders read them
// (src/network/game/client/codec/*Decoder.ts @ba0a2ae0).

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

// opHeld sends OPHELD<op> (OpHeldDecoder: g2 obj, g2 slot, g2 com).
func (s *session) opHeld(op int, obj string, slot int, com string) {
	s.send("OPHELD"+string(rune('0'+op)), cat(p2(s.h.names.id("obj", obj)), p2(slot), p2(s.h.names.id("interface", com))))
}

// invButton sends INV_BUTTON<op> (InvButtonDecoder: g2 obj, g2 slot, g2 com).
func (s *session) invButton(op int, obj string, slot int, com string) {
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

// opNpc sends OPNPC<op> (OpNpcDecoder: g2 nid).
func (s *session) opNpc(op, nid int) {
	s.send("OPNPC"+string(rune('0'+op)), p2(nid))
}

// opPlayer sends OPPLAYER<op> (OpPlayerDecoder: g2 slot).
func (s *session) opPlayer(op, slot int) {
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

// design sends IDK_SAVEDESIGN with the default male look (IdkSaveDesignDecoder:
// g1 gender, 7 x g1 idkit, 5 x g1 colour).
func (s *session) design() {
	s.send("IDK_SAVEDESIGN", []byte{0, 0, 10, 18, 26, 33, 36, 42, 0, 0, 0, 0, 0})
}

func p4(v int) []byte { return []byte{byte(v >> 24), byte(v >> 16), byte(v >> 8), byte(v)} }

// opHeldU sends OPHELDU: one held item used on another (OpHeldUDecoder: g2
// obj, g2 slot, g2 com, g2 useObj, g2 useSlot, g2 useCom).
func (s *session) opHeldU(obj string, slot int, com string, useObj string, useSlot int, useCom string) {
	s.send("OPHELDU", cat(p2(s.h.names.id("obj", obj)), p2(slot), p2(s.h.names.id("interface", com)),
		p2(s.h.names.id("obj", useObj)), p2(useSlot), p2(s.h.names.id("interface", useCom))))
}

// opHeldT sends OPHELDT: a spell cast on a held item (OpHeldTDecoder: g2 obj,
// g2 slot, g2 com, g2 spellCom).
func (s *session) opHeldT(obj string, slot int, com, spell string) {
	s.send("OPHELDT", cat(p2(s.h.names.id("obj", obj)), p2(slot), p2(s.h.names.id("interface", com)), p2(s.h.names.id("interface", spell))))
}

// invButtonD sends INV_BUTTOND: an item dragged to another slot
// (InvButtonDDecoder: g2 com, g2 slot, g2 targetSlot).
func (s *session) invButtonD(com string, slot, target int) {
	s.send("INV_BUTTOND", cat(p2(s.h.names.id("interface", com)), p2(slot), p2(target)))
}

// chatSetMode sends CHAT_SETMODE (ChatSetModeDecoder: g1 public, g1 private,
// g1 trade).
func (s *session) chatSetMode(public, private, trade int) {
	s.send("CHAT_SETMODE", []byte{byte(public), byte(private), byte(trade)})
}

// reportAbuse sends REPORT_ABUSE (ReportAbuseDecoder: g8 name37, g1 reason,
// g1 mute).
func (s *session) reportAbuse(offender string, reason int, mute bool) {
	m := byte(0)
	if mute {
		m = 1
	}
	s.send("REPORT_ABUSE", cat(name37(offender), []byte{byte(reason), m}))
}

func (s *session) ignoreDel(name string) { s.send("IGNORELIST_DEL", name37(name)) }
