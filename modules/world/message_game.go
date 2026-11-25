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

// MessageGame writes a MESSAGE_GAME packet (opcode 4) with a NUL-terminated
// JagString payload. Used by the MES script opcode.
func (p *Player) MessageGame(msg string) {
	buf := packet.NewPacket(nil)
	buf.PJStrLF(msg)
	p.writeOut(gameserver.OpMessageGame, buf.Bytes())
}

// wrappedMessageGame is TS Player.wrappedMessageGame (Player.ts:2152-2158
// @3c16994c):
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
