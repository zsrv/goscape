package rsbuf

import (
	"github.com/zsrv/goscape/pkg/coordgrid"
	"github.com/zsrv/goscape/pkg/io/packet"
)

// PlayerInfo encodes PLAYER_INFO payloads. One instance per *Buf; its two
// scratch buffers are reset and reused by every Encode call. At this pin that
// is PlayerInfo in the rsbuf crate (info.rs:13-412 on its 244 branch); the
// code was ported from the crate's later in-tree TypeScript form,
// PlayerInfoEncoder (rsbuf/info.ts:12-267 at the rev-274 pin) — see the note
// in buildarea.go.
type PlayerInfo struct {
	// buf is the bit-packed half of the packet: the observer's own
	// movement, one entry per tracked player, then the newly visible
	// players.
	buf *packet.Packet
	// updates collects the mask blocks those entries refer to, in the
	// same order. It is appended to buf at the end.
	updates *packet.Packet
}

// NewPlayerInfo allocates the scratch buffers (info.ts:18-19).
func NewPlayerInfo() *PlayerInfo {
	return &PlayerInfo{
		buf:     packet.NewPacket(make([]byte, 0, 5000)),
		updates: packet.NewPacket(make([]byte, 0, 5000)),
	}
}

// Sizes, in bits, of the entries fits() is asked about (info.ts:13-16).
const (
	playerBitsAdd    = 11 + 5 + 5 + 1 + 1 // 23
	playerBitsRun    = 1 + 2 + 3 + 3 + 1  // 10
	playerBitsWalk   = 1 + 2 + 3 + 1      // 7
	playerBitsExtend = 1 + 2              // 3

	// maxInfoBytes is the budget fits() holds a packet to (info.ts:265,469).
	maxInfoBytes = 4997
)

// Encode produces the PLAYER_INFO payload for the observer pid as a fresh
// []byte (no opcode or length prefix). TS PlayerInfoEncoder.encode
// (info.ts:21-49).
//
// pos is the write position of the client's output buffer when the packet
// is built (NetworkPlayer.ts:297 passes `this.client.out.pos`): the budget
// starts that many bytes down. dx and dz are how far the observer moved on
// each axis since the last tick and rebuild says it changed level; an
// observer that jumped further than it can see, or changed level, starts
// its tracked set over, and any other tick only lets the view distance
// adjust (info.ts:24-28).
//
// Returns nil if pid is out of range or the slot is empty.
func (pi *PlayerInfo) Encode(b *Buf, pos int, pid int32, dx, dz int, rebuild bool) []byte {
	if pid < 0 || int(pid) >= len(b.players) {
		return nil
	}
	player := b.players[pid]
	if player == nil {
		return nil
	}

	build := player.Build
	if rebuild || dx > build.ViewDistance || dz > build.ViewDistance {
		at := coordgrid.UnpackCoord(player.Coord)
		build.rebuildPlayers(&b.players, b.playerGrid, player.PID, at.X, at.Level, at.Z)
	} else {
		build.resize()
	}

	pi.buf.Reset()
	pi.updates.Reset()

	pi.buf.AccessBits()
	bytes1 := pi.writeLocalPlayer(b, player)
	bytes2 := pi.writePlayers(b, player, bytes1+pos)
	pi.writeNewPlayers(b, player, bytes2)

	if len(pi.updates.Data) > 0 {
		pi.buf.PBit(11, 2047)
		pi.buf.AccessBytes()
		pi.buf.PData(pi.updates.Data)
	} else {
		pi.buf.AccessBytes()
	}

	// A copy: pi.buf is reused by the next call.
	return append([]byte(nil), pi.buf.Data...)
}

// writeLocalPlayer writes the observer's own entry and returns the size of
// its update block, which opens the byte count the rest of the packet is
// budgeted against (info.ts:51-65).
func (pi *PlayerInfo) writeLocalPlayer(b *Buf, player *Player) int {
	length := b.playerRenderer.highs[player.PID]
	at := coordgrid.UnpackCoord(player.Coord)
	origin := coordgrid.UnpackCoord(player.Origin)
	switch {
	case player.Tele:
		pi.teleport(b, player, player,
			at.X-(((origin.X>>3)-6)<<3), at.Level, at.Z-(((origin.Z>>3)-6)<<3),
			player.Jump, length > 0)
	case player.RunDir != -1:
		pi.run(b, player, player, length > 0)
	case player.WalkDir != -1:
		pi.walk(b, player, player, length > 0)
	case length > 0:
		pi.extend(b, player, player)
	default:
		pi.idle()
	}
	return length
}

// writePlayers writes one entry per tracked player: a removal, or its
// movement and, room permitting, its update block (info.ts:67-92).
//
// bytes is the running count the budget is checked against. Every entry
// adds its block size plus two whether or not the block was written, so it
// runs ahead of the bytes actually produced.
func (pi *PlayerInfo) writePlayers(b *Buf, player *Player, bytesStart int) int {
	bytes := bytesStart
	pi.buf.PBit(8, player.Build.Players.Len())

	at := coordgrid.UnpackCoord(player.Coord)
	for _, pid := range player.Build.Players.Iter() {
		var other *Player
		if int(pid) < len(b.players) {
			other = b.players[pid]
		}
		if other == nil {
			pi.remove(player, pid)
			continue
		}
		otherAt := coordgrid.UnpackCoord(other.Coord)
		if other.PID == -1 || other.Tele || otherAt.Level != at.Level ||
			!withinDistanceSW(at.X, at.Z, otherAt.X, otherAt.Z, player.Build.ViewDistance) ||
			!other.Active || other.Visibility == VisibilityHard {
			pi.remove(player, pid)
			continue
		}
		// Not in TS, which hides only HARD (info.ts:73): a SOFT-hidden
		// player is dropped for observers below staff mod level 1. It
		// cannot fire today: Player.SetVisibility refuses SOFT, as TS does.
		if other.Visibility == VisibilitySoft && player.StaffModLevel < 1 {
			pi.remove(player, pid)
			continue
		}

		length := b.playerRenderer.highs[pid]
		switch {
		case other.RunDir != -1:
			pi.run(b, player, other, length > 0 && pi.fits(bytes+2, playerBitsRun, length))
		case other.WalkDir != -1:
			pi.walk(b, player, other, length > 0 && pi.fits(bytes+2, playerBitsWalk, length))
		case length > 0 && pi.fits(bytes+2, playerBitsExtend, length):
			pi.extend(b, player, other)
		default:
			pi.idle()
		}
		bytes += length + 2
	}

	return bytes
}

// writeNewPlayers introduces nearby players the observer does not track
// yet, until the tracked set is full or the next one would not fit
// (info.ts:94-117).
//
// What a candidate is charged is the renderer's allowance for introducing
// it plus its update block size, not the size of the block written.
func (pi *PlayerInfo) writeNewPlayers(b *Buf, player *Player, bytesStart int) {
	bytes := bytesStart
	at := coordgrid.UnpackCoord(player.Coord)
	for _, pid := range player.Build.GetNearbyPlayers(&b.players, b.playerGrid, b.zoneMap, player.PID, at.X, at.Level, at.Z) {
		if player.Build.Players.Contains(pid) {
			continue
		}
		if player.Build.Players.Len() >= preferredPlayers {
			return
		}

		other := b.players[pid]
		if other == nil || other.Visibility == VisibilityHard {
			continue
		}
		// Not in TS; see writePlayers.
		if other.Visibility == VisibilitySoft && player.StaffModLevel < 1 {
			continue
		}

		length := b.playerRenderer.lows[pid] + b.playerRenderer.highs[pid]
		if pi.introducesUnbuiltAppearance(b, player, other) {
			// DEVIATION RSBUF-D1: charge the appearance lowdefinition is
			// about to cache and write, which no allowance covers.
			length += 1 + len(other.Appearance)
		}
		if !pi.fits(bytes+2, playerBitsAdd, length) {
			return
		}

		otherAt := coordgrid.UnpackCoord(other.Coord)
		pi.add(b, player, other, other.PID, otherAt.X-at.X, otherAt.Z-at.Z, other.Jump)
		bytes += length + 2
	}
}

// add writes the entry that introduces other and starts tracking it
// (info.ts:119-127).
func (pi *PlayerInfo) add(b *Buf, player, other *Player, pid int32, x, z int, jump bool) {
	pi.buf.PBit(11, int(pid))
	pi.buf.PBit(5, x)
	pi.buf.PBit(5, z)
	pi.buf.PBit(1, bit(jump))
	pi.buf.PBit(1, 1)
	pi.lowdefinition(b, player, other)
	player.Build.Players.Insert(other.PID)
}

// remove writes the entry that drops a tracked player and stops tracking
// it (info.ts:129-133).
func (pi *PlayerInfo) remove(player *Player, other int32) {
	pi.buf.PBit(1, 1)
	pi.buf.PBit(2, 3)
	player.Build.Players.Remove(other)
}

// teleport writes the observer's own placement on its map (info.ts:135-148).
func (pi *PlayerInfo) teleport(b *Buf, player, other *Player, x, y, z int, jump, extend bool) {
	pi.buf.PBit(1, 1)
	pi.buf.PBit(2, 3)
	pi.buf.PBit(2, y)
	pi.buf.PBit(7, x)
	pi.buf.PBit(7, z)
	pi.buf.PBit(1, bit(jump))
	if extend {
		pi.buf.PBit(1, 1)
		pi.highdefinition(b, player, other)
	} else {
		pi.buf.PBit(1, 0)
	}
}

// run writes a two-step movement entry (info.ts:150-161).
func (pi *PlayerInfo) run(b *Buf, player, other *Player, extend bool) {
	pi.buf.PBit(1, 1)
	pi.buf.PBit(2, 2)
	pi.buf.PBit(3, int(other.WalkDir))
	pi.buf.PBit(3, int(other.RunDir))
	if extend {
		pi.buf.PBit(1, 1)
		pi.highdefinition(b, player, other)
	} else {
		pi.buf.PBit(1, 0)
	}
}

// walk writes a one-step movement entry (info.ts:163-173).
func (pi *PlayerInfo) walk(b *Buf, player, other *Player, extend bool) {
	pi.buf.PBit(1, 1)
	pi.buf.PBit(2, 1)
	pi.buf.PBit(3, int(other.WalkDir))
	if extend {
		pi.buf.PBit(1, 1)
		pi.highdefinition(b, player, other)
	} else {
		pi.buf.PBit(1, 0)
	}
}

// extend writes an entry for a player that did not move but has an update
// block (info.ts:175-179).
func (pi *PlayerInfo) extend(b *Buf, player, other *Player) {
	pi.buf.PBit(1, 1)
	pi.buf.PBit(2, 0)
	pi.highdefinition(b, player, other)
}

// idle writes the entry for a player with nothing to report (info.ts:181-183).
func (pi *PlayerInfo) idle() {
	pi.buf.PBit(1, 0)
}

// highdefinition writes other's update block for this tick. An observer is
// not sent its own chat (info.ts:185-191).
func (pi *PlayerInfo) highdefinition(b *Buf, player, other *Player) {
	masks := other.Masks
	if player.PID == other.PID {
		masks &^= MaskChat
	}
	pi.writeBlocks(b, player, other, masks)
}

// lowdefinition writes the block that introduces other to an observer: its
// masks for this tick plus what a client meeting it for the first time
// needs (info.ts:193-222).
//
//   - Appearance, when the observer has not been sent other's current one.
//     Otherwise the bit is cleared even if other's masks carry it.
//   - The entity other is facing, if any. This is only forced by the first
//     observer to meet other in a tick: forcing it caches the payload, and
//     TS skips the whole step once a payload is cached (info.ts:204), so a
//     second observer in the same tick gets the facing only when other's
//     own masks carry it. Kept as it is in TS.
//   - A face coord, always: this tick's if other turned, else its resting
//     orientation, else its own tile. The first one cached in a tick is the
//     one every observer gets.
func (pi *PlayerInfo) lowdefinition(b *Buf, player, other *Player) {
	renderer := b.playerRenderer
	pid := other.PID
	masks := other.Masks

	if pi.introducesUnbuiltAppearance(b, player, other) {
		renderer.cache(pid, MaskAppearance, true, msgAppearance(other.Appearance))
	}
	if other.LastAppearance != -1 && !player.Build.HasAppearance(pid, uint32(other.LastAppearance)) && renderer.has(pid, MaskAppearance) {
		player.Build.SaveAppearance(pid, uint32(other.LastAppearance))
		masks |= MaskAppearance
	} else {
		masks &^= MaskAppearance
	}

	if other.FaceEntity != -1 && !renderer.has(pid, MaskFaceEntity) {
		renderer.cache(pid, MaskFaceEntity, false, msgFaceEntity(other.FaceEntity))
		masks |= MaskFaceEntity
	}

	if !renderer.has(pid, MaskFaceCoord) {
		switch {
		case other.FaceX != -1:
			renderer.cache(pid, MaskFaceCoord, false, msgFaceCoord(other.FaceX, other.FaceZ))
		case other.OrientationX != -1:
			renderer.cache(pid, MaskFaceCoord, false, msgFaceCoord(other.OrientationX, other.OrientationZ))
		default:
			at := coordgrid.UnpackCoord(other.Coord)
			renderer.cache(pid, MaskFaceCoord, false, msgFaceCoord(int32(coordgrid.Fine(at.X, 1)), int32(coordgrid.Fine(at.Z, 1))))
		}
	}

	masks |= MaskFaceCoord
	pi.writeBlocks(b, player, other, masks)
}

// introducesUnbuiltAppearance reports whether introducing other to player
// calls for an appearance that was never cached.
//
// DEVIATION RSBUF-D1 (crash): the appearance payload is cached only on a tick
// when the player's APPEARANCE mask is set (computeInfo), and the block that
// introduces a player carries it whenever the observer has not been sent the
// player's current one. A player whose mask was never set — its [login]
// script ran no BUILDAPPEARANCE — still has a current appearance (the world
// generates one for every player, World.ts:1017), so the block calls for a
// payload that does not exist. In the reference that is a trap:
// `wasm.playerInfo` dies with "RuntimeError: unreachable", Engine-TS catches
// it in processClientsOut and logs the observer out. RUN at 3c16994c: two
// players in view of each other on a world with no scripts are both logged
// out on the tick the second arrives, and are not when buildAppearance is
// called for each first. The port wrote the mask bit and no payload — a
// PLAYER_INFO the client cannot parse.
//
// goscape caches the appearance the world handed it at that moment and writes
// a well-formed block; with no appearance at all it leaves the bit out. A
// player's OWN block is untouched: without the mask it is not sent its
// appearance, as in the reference.
func (pi *PlayerInfo) introducesUnbuiltAppearance(b *Buf, player, other *Player) bool {
	return other.LastAppearance != -1 && other.Appearance != nil &&
		!player.Build.HasAppearance(other.PID, uint32(other.LastAppearance)) &&
		!b.playerRenderer.has(other.PID, MaskAppearance)
}

// writeBlocks appends a mask header and the payloads it names to updates,
// in the order the client reads them (info.ts:224-263).
func (pi *PlayerInfo) writeBlocks(b *Buf, player, other *Player, masks uint32) {
	renderer := b.playerRenderer
	if masks > 0xff {
		pi.updates.IP2(uint16(masks | MaskBig))
	} else {
		pi.updates.P1(uint8(masks))
	}

	if masks&MaskAppearance != 0 {
		renderer.write(pi.updates, other.PID, MaskAppearance)
	}
	if masks&MaskAnim != 0 {
		renderer.write(pi.updates, other.PID, MaskAnim)
	}
	if masks&MaskFaceEntity != 0 {
		renderer.write(pi.updates, other.PID, MaskFaceEntity)
	}
	if masks&MaskSay != 0 {
		renderer.write(pi.updates, other.PID, MaskSay)
	}
	if masks&MaskDamage != 0 {
		renderer.write(pi.updates, other.PID, MaskDamage)
	}
	if masks&MaskFaceCoord != 0 {
		renderer.write(pi.updates, other.PID, MaskFaceCoord)
	}
	if masks&MaskChat != 0 {
		renderer.write(pi.updates, other.PID, MaskChat)
	}
	if masks&MaskSpotAnim != 0 {
		renderer.write(pi.updates, other.PID, MaskSpotAnim)
	}
	if masks&MaskExactMove != 0 && other.ExactMove != nil {
		// Scene-local to the observer, so written per observer and never
		// cached (info.ts:255-259).
		origin := coordgrid.UnpackCoord(player.Origin)
		x := int32(((origin.X >> 3) - 6) << 3)
		z := int32(((origin.Z >> 3) - 6) << 3)
		move := other.ExactMove
		pi.updates.P1(uint8(move.StartX - x))
		pi.updates.P1(uint8(move.StartZ - z))
		pi.updates.P1(uint8(move.EndX - x))
		pi.updates.P1(uint8(move.EndZ - z))
		pi.updates.P2(uint16(move.Begin))
		pi.updates.P2(uint16(move.Finish))
		pi.updates.P1(uint8(move.Dir))
	}
	if masks&MaskDamage2 != 0 {
		renderer.write(pi.updates, other.PID, MaskDamage2)
	}
}

// fits reports whether an entry of bitsToAdd bits with a block of
// bytesToAdd bytes still fits, given that bytes are already spoken for
// (info.ts:264-266). Only the bit-packed half is measured; everything else
// is the caller's running count.
func (pi *PlayerInfo) fits(bytes, bitsToAdd, bytesToAdd int) bool {
	return ((pi.buf.BitPos+bitsToAdd+7)>>3)+bytes+bytesToAdd <= maxInfoBytes
}

func bit(v bool) int {
	if v {
		return 1
	}
	return 0
}
