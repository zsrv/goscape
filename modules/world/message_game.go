package world

import (
	"github.com/zsrv/goscape/pkg/fonttype"
	"github.com/zsrv/goscape/pkg/io/packet"
	gameserver "github.com/zsrv/goscape/pkg/io/protocol/game/server"
	"github.com/zsrv/goscape/pkg/script"
)

// Compile-time check: *Player implements script.ActivePlayer. Breaks the
// build if either side drifts.
var _ script.ActivePlayer = (*Player)(nil)

// messageGameMax is the longest text a MESSAGE_GAME can carry: its length is
// one byte, and the string's terminator takes one of the 255.
const messageGameMax = 254

// MessageGame writes a MESSAGE_GAME packet with a newline-terminated
// JagString payload. Used by the MES script opcode.
//
// DEVIATION MSG-D1 (deliberate, the client's packet stream): a text of more
// than 254 characters is cut to 254. Engine-TS writes the length modulo 256
// (Packet.psize1 is a setUint8, Packet.ts:364-366 @1d25566c; RUN: 255 characters,
// length byte 0) and then the whole text, so the client reads the rest of the
// text as packets and its stream is lost. wrappedMessageGame does not prevent
// it: FontType.split breaks at spaces only, and a word wider than the chat
// box goes out whole.
func (p *Player) MessageGame(msg string) {
	if len(msg) > messageGameMax {
		msg = msg[:messageGameMax]
	}
	buf := packet.NewPacket(nil)
	buf.PJStrLF(msg)
	p.writeOut(gameserver.OpMessageGame, buf.Bytes())
}

// wrappedMessageGame is TS Player.wrappedMessageGame (Player.ts:2231-2237
// @1d25566c):
//
//	const font = FontType.get(1);
//	const lines = font.split(mes, 456);
//	for (const line of lines) {
//	    this.messageGame(line);
//	}
//
// One MESSAGE_GAME per line of mes as font 1 (p12) breaks it at the chat
// box's 456 pixels. Used for script errors and broadcasts. When the font
// cache did not load (tests, a misconfigured server) the message is sent
// unwrapped rather than dropped.
func (p *Player) wrappedMessageGame(mes string) {
	var font *fonttype.FontType
	if p.client != nil && p.client.server != nil && len(p.client.server.fontTypes) > 1 {
		font = p.client.server.fontTypes[1]
	}
	if font == nil {
		p.MessageGame(mes)
		return
	}
	for _, line := range font.Split(mes, 456) {
		p.MessageGame(line)
	}
}

// Username returns the player's account name. Used by the NAME script opcode.
func (p *Player) Username() string {
	return p.username
}

// DisplayName returns the player's titlecased, underscore-replaced
// display name. Used by the DISPLAYNAME script opcode. Set once at
// newPlayer construction (TS Player.ts:417).
func (p *Player) DisplayName() string {
	return p.displayName
}
