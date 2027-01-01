package world

import (
	"slices"

	"github.com/zsrv/goscape/pkg/colorconv"
	"github.com/zsrv/goscape/pkg/io/packet"
	gameserver "github.com/zsrv/goscape/pkg/io/protocol/game/server"
	"github.com/zsrv/goscape/pkg/objtype"
)

// This file wires Player to the 12 IF_SET* fire-and-forget wire emitters.
// Wire layouts are verified against LostCityRS/Engine-TS
// src/network/game/server/codec/IfSet*Encoder.ts. Each method builds a
// raw payload and calls writeOut, which handles opcode encryption and
// length prefixing. No server-side state is persisted.

// IfSetText emits IF_SETTEXT (com u16, text jstr). Dynamic payload size.
func (p *Player) IfSetText(com int, text string) {
	buf := packet.NewPacket(nil)
	buf.P2(uint16(com))
	buf.PJStrLF(text)
	p.writeOut(gameserver.OpIfSetText, buf.Bytes())
}

// IfSetModel emits IF_SETMODEL (com u16, modelID u16). 4-byte payload;
// TS encoder uses p2 for the model, not p4.
func (p *Player) IfSetModel(com, modelID int) {
	buf := packet.NewPacket(nil)
	buf.P2(uint16(com))
	buf.P2(uint16(modelID))
	p.writeOut(gameserver.OpIfSetModel, buf.Bytes())
}

// IfSetNpcHead emits IF_SETNPCHEAD (com u16, npcID u16). 4-byte payload.
func (p *Player) IfSetNpcHead(com, npcID int) {
	buf := packet.NewPacket(nil)
	buf.P2(uint16(com))
	buf.P2(uint16(npcID))
	p.writeOut(gameserver.OpIfSetNpcHead, buf.Bytes())
}

// IfSetPlayerHead emits IF_SETPLAYERHEAD (com u16). 2-byte payload.
func (p *Player) IfSetPlayerHead(com int) {
	buf := packet.NewPacket(nil)
	buf.P2(uint16(com))
	p.writeOut(gameserver.OpIfSetPlayerHead, buf.Bytes())
}

// IfSetAnim emits IF_SETANIM (com u16, seqID u16). 4-byte payload.
func (p *Player) IfSetAnim(com, seqID int) {
	buf := packet.NewPacket(nil)
	buf.P2(uint16(com))
	buf.P2(uint16(seqID))
	p.writeOut(gameserver.OpIfSetAnim, buf.Bytes())
}

// IfSetHide emits IF_SETHIDE (com u16, hide u8 as 0/1). 3-byte payload.
func (p *Player) IfSetHide(com int, hide bool) {
	buf := packet.NewPacket(nil)
	buf.P2(uint16(com))
	var v uint8
	if hide {
		v = 1
	}
	buf.P1(v)
	p.writeOut(gameserver.OpIfSetHide, buf.Bytes())
}

// IfSetTab emits IF_SETTAB (com u16, tab u8). 3-byte payload. Also
// writes p.tabs[tab] = com so IsComponentVisible's tab check sees the
// same set of root-layers the client sees. Mirrors TS Player.setTab
// (Player.ts:2042-2044) which performs the array write before writing
// the wire packet.
func (p *Player) IfSetTab(com, tab int) {
	if tab >= 0 && tab < len(p.tabs) {
		p.tabs[tab] = com
	}
	buf := packet.NewPacket(nil)
	buf.P2(uint16(com))
	buf.P1(uint8(tab))
	p.writeOut(gameserver.OpIfSetTab, buf.Bytes())
}

// IfSetObject emits IF_SETOBJECT (com u16, objID u16, scale u16). 6-byte
// payload; TS encoder uses p2 for all three fields.
func (p *Player) IfSetObject(com, objID, scale int) {
	buf := packet.NewPacket(nil)
	buf.P2(uint16(com))
	buf.P2(uint16(objID))
	buf.P2(uint16(scale))
	p.writeOut(gameserver.OpIfSetObject, buf.Bytes())
}

// IfSetColour emits IF_SETCOLOUR (com u16, colour u16). 4-byte payload.
func (p *Player) IfSetColour(com, colour int) {
	buf := packet.NewPacket(nil)
	buf.P2(uint16(com))
	buf.P2(uint16(colorconv.Rgb24to15(colour)))
	p.writeOut(gameserver.OpIfSetColour, buf.Bytes())
}

// IfSetPosition emits IF_SETPOSITION (com u16, x u16, y u16). 6-byte payload.
func (p *Player) IfSetPosition(com, x, y int) {
	buf := packet.NewPacket(nil)
	buf.P2(uint16(com))
	buf.P2(uint16(x))
	buf.P2(uint16(y))
	p.writeOut(gameserver.OpIfSetPosition, buf.Bytes())
}

// IfSetScrollPos emits IF_SETSCROLLPOS (com u16, y u16). 4-byte payload.
// TS IfSetScrollPosEncoder.ts @3c16994c: p2(component) p2(y).
func (p *Player) IfSetScrollPos(com, y int) {
	buf := packet.NewPacket(nil)
	buf.P2(uint16(com))
	buf.P2(uint16(y))
	p.writeOut(gameserver.OpIfSetScrollPos, buf.Bytes())
}

// SetPlayerOp emits SET_PLAYER_OP (index u8, primary u8, text jstr) —
// sets right-click player-menu entry index (1-8) to text with primary
// state. Dynamic payload size. TS SetPlayerOpEncoder.ts @43e02957:
// p1(op) p1(primary) pjstr(value).
func (p *Player) SetPlayerOp(index int, text string, primary int) {
	buf := packet.NewPacket(nil)
	buf.P1(uint8(index))
	buf.P1(uint8(primary))
	buf.PJStrLF(text)
	p.writeOut(gameserver.OpSetPlayerOp, buf.Bytes())
}

// IfSetTabActive emits IF_SETTABACTIVE (tab u8). 1-byte payload.
func (p *Player) IfSetTabActive(tab int) {
	buf := packet.NewPacket(nil)
	buf.P1(uint8(tab))
	p.writeOut(gameserver.OpIfSetTabActive, buf.Bytes())
}

// WriteEnableTracking tells the client to record its input (0-byte payload).
// Called by InputTracking.enable only.
func (p *Player) WriteEnableTracking() {
	p.writeOut(gameserver.OpEnableTracking, nil)
}

// WriteFinishTracking tells the client to stop recording and to upload the
// rest (0-byte payload). Called by InputTracking.disable only.
func (p *Player) WriteFinishTracking() {
	p.writeOut(gameserver.OpFinishTracking, nil)
}

// IsComponentVisible reports whether the given component's rootLayer
// is currently in any of the player's visible-modal slots. Mirrors TS
// Player.isComponentVisible (Player.ts:2047-2049).
//
// Literal port of TS Player.isComponentVisible (Player.ts:2124-2126
// @1d25566c):
//
//	return this.modalMain === com.rootLayer || this.modalChat === com.rootLayer ||
//	    this.modalSide === com.rootLayer ||
//	    this.tabs.findIndex(l => l === com.rootLayer) !== -1 ||
//	    this.modalTutorial === com.rootLayer;
//
// The slots are compared directly; modalState is NOT consulted. That
// matters because openChatModal and openSideModal clear the wrong slot when
// they displace another modal (see OpenChat), leaving the displaced
// interface's id behind in its slot — and its components visible, so its
// buttons are still accepted — until closeModal runs. goscape gated each
// comparison on the modalState bit, which hid that.
func (p *Player) IsComponentVisible(com *objtype.ComponentType) bool {
	if com == nil {
		return false
	}
	if com.RootLayer == p.modalMain || com.RootLayer == p.modalChat || com.RootLayer == p.modalSide {
		return true
	}
	if slices.Contains(p.tabs[:], com.RootLayer) {
		return true
	}
	return com.RootLayer == p.modalTutorial
}
