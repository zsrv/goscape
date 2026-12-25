package rsbuf

import (
	"github.com/zsrv/goscape/pkg/coordgrid"
	"github.com/zsrv/goscape/pkg/io/packet"
)

// NpcTerminator is the 13-bit value that ends the newly visible npcs when
// update blocks follow (info.ts:294). It must never be a live nid.
const NpcTerminator = 8191

// NpcInfo encodes NPC_INFO payloads. One instance per *Buf; its two scratch
// buffers are reset and reused by every Encode call. At this pin that is
// NpcInfo in the rsbuf crate (info.rs:414-714 on its 244 branch); the code
// was ported from the crate's later in-tree TypeScript form, NpcInfoEncoder
// (rsbuf/info.ts:269-471 at the rev-274 pin) — see the note in buildarea.go.
type NpcInfo struct {
	buf     *packet.Packet // bit-packed entries
	updates *packet.Packet // the mask blocks they refer to
}

// NewNpcInfo allocates the scratch buffers (info.ts:275-276).
func NewNpcInfo() *NpcInfo {
	return &NpcInfo{
		buf:     packet.NewPacket(make([]byte, 0, 5000)),
		updates: packet.NewPacket(make([]byte, 0, 5000)),
	}
}

// Sizes, in bits, of the entries fits() is asked about (upstream info.rs
// NpcInfo::BITS_*). At this pin the entry that introduces an npc is 35 bits
// on the wire as well as in the budget (13-bit nid, info.rs:420 on the
// crate's 244 branch); the 14-bit nid is a 254 change and the jump bit a 274
// addition.
const (
	npcBitsAdd    = 13 + 11 + 5 + 5 + 1 // 35
	npcBitsRun    = 1 + 2 + 3 + 3 + 1   // 10
	npcBitsWalk   = 1 + 2 + 3 + 1       // 7
	npcBitsExtend = 1 + 2               // 3
)

// Encode produces the NPC_INFO payload for the observer pid as a fresh
// []byte (no opcode or length prefix). TS NpcInfoEncoder.encode
// (info.ts:278-302).
//
// pos, dx, dz and rebuild are as for PlayerInfo.Encode
// (NetworkPlayer.ts:301). An observer that moved further than the npc view
// distance on either axis, or changed level, drops every tracked npc
// before encoding (info.ts:280-282).
//
// Returns nil if pid is out of range or the slot is empty.
func (ni *NpcInfo) Encode(b *Buf, pos int, pid int32, dx, dz int, rebuild bool) []byte {
	if pid < 0 || int(pid) >= len(b.players) {
		return nil
	}
	player := b.players[pid]
	if player == nil {
		return nil
	}

	if rebuild || dx > preferredViewDistance || dz > preferredViewDistance {
		player.Build.rebuildNpcs()
	}

	ni.buf.Reset()
	ni.updates.Reset()

	ni.buf.AccessBits()
	bytes := ni.writeNpcs(b, player, pos)
	ni.writeNewNpcs(b, player, bytes)

	// The terminator is written here and nowhere else: only when blocks
	// follow, so the client knows where the entries stop.
	if len(ni.updates.Data) > 0 {
		ni.buf.PBit(13, NpcTerminator)
		ni.buf.AccessBytes()
		ni.buf.PData(ni.updates.Data)
	} else {
		ni.buf.AccessBytes()
	}

	// A copy: ni.buf is reused by the next call.
	return append([]byte(nil), ni.buf.Data...)
}

// writeNpcs writes one entry per tracked npc: a removal, or its movement
// and, room permitting, its update block (info.ts:304-332).
//
// bytes is the running count the budget is checked against; every entry
// adds its block size plus one whether or not the block was written.
func (ni *NpcInfo) writeNpcs(b *Buf, player *Player, bytesStart int) int {
	bytes := bytesStart
	ni.buf.PBit(8, player.Build.Npcs.Len())

	at := coordgrid.UnpackCoord(player.Coord)
	for _, nid := range player.Build.Npcs.Iter() {
		var other *Npc
		if int(nid) < len(b.npcs) {
			other = b.npcs[nid]
		}
		if other == nil {
			ni.remove(player, nid)
			continue
		}
		otherAt := coordgrid.UnpackCoord(other.Coord)
		if other.NID == -1 || other.Tele || otherAt.Level != at.Level ||
			!withinDistanceSW(at.X, at.Z, otherAt.X, otherAt.Z, preferredViewDistance) ||
			!other.Active {
			ni.remove(player, nid)
			other.Observers = max(other.Observers-1, 0)
			continue
		}

		length := b.npcRenderer.highs[nid]
		switch {
		case other.RunDir != -1:
			ni.run(b, other, length > 0 && ni.fits(bytes+1, npcBitsRun, length))
		case other.WalkDir != -1:
			ni.walk(b, other, length > 0 && ni.fits(bytes+1, npcBitsWalk, length))
		case length > 0 && ni.fits(bytes+1, npcBitsExtend, length):
			ni.extend(b, other)
		default:
			ni.idle()
		}
		bytes += length + 1
	}

	return bytes
}

// writeNewNpcs introduces nearby npcs the observer does not track yet,
// until the tracked set is full or the next one would not fit
// (info.ts:334-358). When it stops for the budget it simply stops: the
// terminator belongs to Encode.
func (ni *NpcInfo) writeNewNpcs(b *Buf, player *Player, bytesStart int) {
	bytes := bytesStart
	at := coordgrid.UnpackCoord(player.Coord)
	for _, nid := range player.Build.GetNearbyNpcs(&b.npcs, b.zoneMap, at.X, at.Level, at.Z) {
		if player.Build.Npcs.Contains(nid) {
			continue
		}
		if player.Build.Npcs.Len() >= preferredNpcs {
			return
		}

		other := b.npcs[nid]
		if other == nil {
			continue
		}

		length := b.npcRenderer.lows[nid] + b.npcRenderer.highs[nid]
		if !ni.fits(bytes+1, npcBitsAdd, length) {
			return
		}

		otherAt := coordgrid.UnpackCoord(other.Coord)
		ni.add(b, player, other, other.NID, other.NType, otherAt.X-at.X, otherAt.Z-at.Z)
		other.Observers++
		bytes += length + 1
	}
}

// add writes the entry that introduces other and starts tracking it
// (info.ts:360-369).
func (ni *NpcInfo) add(b *Buf, player *Player, other *Npc, nid, ntype int32, x, z int) {
	ni.buf.PBit(13, int(nid))
	ni.buf.PBit(11, int(ntype))
	ni.buf.PBit(5, x)
	ni.buf.PBit(5, z)
	ni.buf.PBit(1, 1) // extend
	ni.lowdefinition(b, other)
	player.Build.Npcs.Insert(other.NID)
}

// remove writes the entry that drops a tracked npc and stops tracking it
// (info.ts:371-375).
func (ni *NpcInfo) remove(player *Player, other int32) {
	ni.buf.PBit(1, 1)
	ni.buf.PBit(2, 3)
	player.Build.Npcs.Remove(other)
}

// run writes a two-step movement entry (info.ts:377-388).
func (ni *NpcInfo) run(b *Buf, other *Npc, extend bool) {
	ni.buf.PBit(1, 1)
	ni.buf.PBit(2, 2)
	ni.buf.PBit(3, int(other.WalkDir))
	ni.buf.PBit(3, int(other.RunDir))
	if extend {
		ni.buf.PBit(1, 1)
		ni.highdefinition(b, other)
	} else {
		ni.buf.PBit(1, 0)
	}
}

// walk writes a one-step movement entry (info.ts:390-400).
func (ni *NpcInfo) walk(b *Buf, other *Npc, extend bool) {
	ni.buf.PBit(1, 1)
	ni.buf.PBit(2, 1)
	ni.buf.PBit(3, int(other.WalkDir))
	if extend {
		ni.buf.PBit(1, 1)
		ni.highdefinition(b, other)
	} else {
		ni.buf.PBit(1, 0)
	}
}

// extend writes an entry for an npc that did not move but has an update
// block (info.ts:402-406).
func (ni *NpcInfo) extend(b *Buf, other *Npc) {
	ni.buf.PBit(1, 1)
	ni.buf.PBit(2, 0)
	ni.highdefinition(b, other)
}

// idle writes the entry for an npc with nothing to report (info.ts:408-410).
func (ni *NpcInfo) idle() {
	ni.buf.PBit(1, 0)
}

// highdefinition writes other's update block for this tick (info.ts:412-414).
func (ni *NpcInfo) highdefinition(b *Buf, other *Npc) {
	ni.writeBlocks(b, other.NID, other.Masks)
}

// lowdefinition writes the block that introduces other to an observer: its
// masks for this tick, the entity it is facing if any, and always a face
// coord (info.ts:416-437). The facing rules, including that only the first
// observer in a tick has the face entity forced, are those of
// PlayerInfo.lowdefinition.
func (ni *NpcInfo) lowdefinition(b *Buf, other *Npc) {
	renderer := b.npcRenderer
	nid := other.NID
	masks := other.Masks

	if other.FaceEntity != -1 && !renderer.has(nid, NpcMaskFaceEntity) {
		renderer.cache(nid, NpcMaskFaceEntity, msgFaceEntity(other.FaceEntity))
		masks |= NpcMaskFaceEntity
	}

	if !renderer.has(nid, NpcMaskFaceCoord) {
		switch {
		case other.FaceX != -1:
			renderer.cache(nid, NpcMaskFaceCoord, msgFaceCoord(other.FaceX, other.FaceZ))
		case other.OrientationX != -1:
			renderer.cache(nid, NpcMaskFaceCoord, msgFaceCoord(other.OrientationX, other.OrientationZ))
		default:
			at := coordgrid.UnpackCoord(other.Coord)
			renderer.cache(nid, NpcMaskFaceCoord, msgFaceCoord(int32(coordgrid.Fine(at.X, 1)), int32(coordgrid.Fine(at.Z, 1))))
		}
	}

	masks |= NpcMaskFaceCoord
	ni.writeBlocks(b, nid, masks)
}

// writeBlocks appends a one-byte mask header and the payloads it names to
// updates, in the order the client reads them (info.ts:439-466).
func (ni *NpcInfo) writeBlocks(b *Buf, nid int32, masks uint32) {
	renderer := b.npcRenderer
	ni.updates.P1(uint8(masks))

	if masks&NpcMaskDamage2 != 0 {
		renderer.write(ni.updates, nid, NpcMaskDamage2)
	}
	if masks&NpcMaskAnim != 0 {
		renderer.write(ni.updates, nid, NpcMaskAnim)
	}
	if masks&NpcMaskFaceEntity != 0 {
		renderer.write(ni.updates, nid, NpcMaskFaceEntity)
	}
	if masks&NpcMaskSay != 0 {
		renderer.write(ni.updates, nid, NpcMaskSay)
	}
	if masks&NpcMaskDamage != 0 {
		renderer.write(ni.updates, nid, NpcMaskDamage)
	}
	if masks&NpcMaskChangeType != 0 {
		renderer.write(ni.updates, nid, NpcMaskChangeType)
	}
	if masks&NpcMaskSpotAnim != 0 {
		renderer.write(ni.updates, nid, NpcMaskSpotAnim)
	}
	if masks&NpcMaskFaceCoord != 0 {
		renderer.write(ni.updates, nid, NpcMaskFaceCoord)
	}
}

// fits reports whether an entry of bitsToAdd bits with a block of
// bytesToAdd bytes still fits, given that bytes are already spoken for
// (info.ts:468-470).
func (ni *NpcInfo) fits(bytes, bitsToAdd, bytesToAdd int) bool {
	return ((ni.buf.BitPos+bitsToAdd+7)>>3)+bytes+bytesToAdd <= maxInfoBytes
}
