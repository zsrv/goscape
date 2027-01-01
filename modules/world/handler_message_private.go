package world

import (
	"time"

	util "github.com/goscape/goscape-services/pkg/util/jstring"
	"github.com/zsrv/goscape/pkg/coordgrid"
	"github.com/zsrv/goscape/pkg/io/packet"
	"github.com/zsrv/goscape/pkg/wordenc/wordpack"
)

// handleMessagePrivate handles client opcode 170 (MESSAGE_PRIVATE),
// dynamic 1-byte length. Wire: G8 target(base37) + word-packed input
// bytes (variable length, payload tail). NAI-158.
//
// Mirrors TS MessagePrivateHandler.ts:10-35. Gate order (no protect-set
// on any early return):
//  1. socialProtect || len(input) > 100 → return.
//  2. mutedUntil active → return.
//  3. invalid_name base37 → automated 48h ban; return.
//  4. WordPack.Unpack; friendsBridge.PrivateMessage; socialProtect=true.
//
// Friends-server propagation: grpcFriendsBridge.PrivateMessage
// (bridges.go) fans the call out as a friendspb.PrivateMessageRequest;
// wired by NewServer at server.go:277 via defaultFriendsBridge.
// LoginBridgeMod.NotifyPlayerBan ships loginGRPCBridgeMod as of NAI-214
// (matches handler_reportabuse.go:50).
func handleMessagePrivate(p *Player, payload []byte) (bool, error) {
	if p.client == nil || p.client.server == nil {
		// goscape defensive; TS reaches via static accessor.
		return false, nil
	}
	// DEVIATION U08-D2 (see gameHandler): TS MessagePrivateDecoder.ts:10
	// reads the 8-byte recipient whatever the length, i.e. partly out of the
	// previous packet's bytes when this one has fewer than eight. (Before
	// this guard a short packet reached G8 and panicked: the tick recovered
	// it as a server fault and disconnected the player.)
	if len(payload) < 8 {
		return false, nil
	}
	pk := packet.NewPacket(payload)
	target := pk.G8()
	inputLen := len(payload) - 8
	if p.socialProtect || inputLen > 100 {
		return false, nil
	}
	// CLK-1: snapshot time.Now() once so gate check + ban-issue timestamp
	// stay consistent under a backward NTP jump (defense-in-depth).
	now := time.Now()
	if !p.mutedUntil.IsZero() && now.Before(p.mutedUntil) {
		return false, nil
	}
	s := p.client.server
	if util.FromBase37(target) == "invalid_name" {
		s.notifyPlayerBan("automated", p.username, now.Add(48*time.Hour))
		return false, nil
	}
	msg := wordpack.Unpack(pk, inputLen)
	coord := coordgrid.PackCoord(p.level, p.x, p.z)
	s.friendsBridge.PrivateMessage(p.username, p.staffModLevel, s.nextPmId(), target, msg, coord)
	p.socialProtect = true
	return true, nil
}
