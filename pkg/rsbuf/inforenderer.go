package rsbuf

import "github.com/zsrv/goscape/pkg/io/packet"

// This file ports the two renderers of rsbuf: PlayerRenderer and NpcRenderer
// (renderer.rs:7-449 on the crate's 244 branch, which is what Engine-TS runs
// at this pin), from their later in-tree TypeScript form
// (src/network/rsbuf/renderer.ts at the rev-274 pin), which the renderer.ts
// line numbers below refer to. A renderer holds, per entity
// and per info mask, the encoded payload of that mask for the current tick,
// and two byte counts the encoders charge against the packet budget.
//
// The payloads are cached one mask at a time, not as assembled blocks,
// because the block an observer receives is put together when it is
// written: its own chat is left out, a newly visible entity gets its
// appearance and facing whether or not they changed this tick, and
// EXACT_MOVE is relative to the observer's own map origin.

// playerProtIndex maps a player info mask to its cache row. TS
// playerInfoProtIndex (rsbuf/prot.ts:15-38). BIG and EXACT_MOVE have no
// row: BIG is a header flag and EXACT_MOVE is never cached.
func playerProtIndex(prot int) int {
	switch prot {
	case MaskAppearance:
		return 0
	case MaskAnim:
		return 1
	case MaskFaceEntity:
		return 2
	case MaskSay:
		return 3
	case MaskDamage:
		return 4
	case MaskDamage2:
		return 5
	case MaskFaceCoord:
		return 6
	case MaskChat:
		return 7
	case MaskSpotAnim:
		return 8
	}
	panic("rsbuf: player info mask has no cache row")
}

// npcProtIndex maps an npc info mask to its cache row. TS npcInfoProtIndex
// (rsbuf/prot.ts:51-70).
func npcProtIndex(prot int) int {
	switch prot {
	case NpcMaskAnim:
		return 0
	case NpcMaskFaceEntity:
		return 1
	case NpcMaskSay:
		return 2
	case NpcMaskDamage:
		return 3
	case NpcMaskDamage2:
		return 4
	case NpcMaskChangeType:
		return 5
	case NpcMaskSpotAnim:
		return 6
	case NpcMaskFaceCoord:
		return 7
	}
	panic("rsbuf: npc info mask has no cache row")
}

// The message encoders below each return one mask's payload. Their lengths
// are what TS's InfoMessage.test() reports (rsbuf/messages.ts), which is
// what the renderers add up.

// msgAppearance: PlayerInfoAppearance (messages.ts:9-24).
func msgAppearance(appearance []byte) []byte {
	out := make([]byte, 0, 1+len(appearance))
	out = append(out, byte(len(appearance)))
	return append(out, appearance...)
}

// msgFaceEntity: PlayerInfoFaceEntity / NpcInfoFaceEntity
// (messages.ts:26-40, 206-220).
func msgFaceEntity(entity int32) []byte {
	return []byte{byte(entity >> 8), byte(entity)}
}

// msgFaceCoord: PlayerInfoFaceCoord / NpcInfoFaceCoord
// (messages.ts:42-60, 222-240).
func msgFaceCoord(x, z int32) []byte {
	return []byte{byte(x >> 8), byte(x), byte(z >> 8), byte(z)}
}

// msgAnim: PlayerInfoAnim / NpcInfoAnim (messages.ts:62-80, 242-260).
func msgAnim(anim, delay int32) []byte {
	return []byte{byte(anim >> 8), byte(anim), byte(delay)}
}

// msgSay: PlayerInfoSay / NpcInfoSay (messages.ts:82-96, 262-276), a
// newline-terminated string. TS writes one byte per character
// (`charCodeAt(i) & 0xff`, rsbuf/packet.ts:36-41), which is what
// packet.PJStr does for a Go string, whether it holds text or bytes read
// off the wire; see its doc comment.
func msgSay(say string) []byte {
	out := packet.NewPacket(make([]byte, 0, len(say)+1))
	out.PJStrLF(say)
	return out.Data
}

// msgDamage: PlayerInfoDamage / NpcInfoDamage (messages.ts:98-120,
// 278-300).
func msgDamage(damage, damageType, currentHitpoints, baseHitpoints int32) []byte {
	return []byte{byte(damage), byte(damageType), byte(currentHitpoints), byte(baseHitpoints)}
}

// msgChat: PlayerInfoChat (messages.ts:122-145).
func msgChat(chat *Chat) []byte {
	out := make([]byte, 0, 4+len(chat.Bytes))
	out = append(out, chat.Color, chat.Effect, chat.Ignored, byte(len(chat.Bytes)))
	return append(out, chat.Bytes...)
}

// msgSpotanim: PlayerInfoSpotanim / NpcInfoSpotanim (messages.ts:147-166,
// 318-337): the id, then height and delay packed into one int.
func msgSpotanim(id, height, delay int32) []byte {
	v := uint32(height<<16 | delay)
	return []byte{byte(id >> 8), byte(id), byte(v >> 24), byte(v >> 16), byte(v >> 8), byte(v)}
}

// msgChangeType: NpcInfoChangeType (messages.ts:302-316).
func msgChangeType(ntype int32) []byte {
	return []byte{byte(ntype >> 8), byte(ntype)}
}

// exactMoveLen is the EXACT_MOVE payload size (PlayerInfoExactMove.test,
// messages.ts:193-195).
const exactMoveLen = 9

// maskHeaderLen is the size of the mask header that precedes a block: two
// bytes when the masks do not fit in one. TS PlayerRenderer.header /
// NpcRenderer.header (renderer.ts:141-147, 245-251).
func maskHeaderLen(masks uint32) int {
	if masks > 0xff {
		return 2
	}
	return 1
}

// playerRenderer is TS PlayerRenderer (renderer.ts:32-148).
type playerRenderer struct {
	// caches[row][pid] is the payload of one mask for pid, nil when it has
	// not been encoded. APPEARANCE lives until the player is removed; the
	// other rows are emptied every tick.
	caches [9][2048][]byte

	// highs[pid] is the size of pid's update block this tick: every
	// payload its masks call for plus the mask header. Zero on a tick with
	// no masks.
	highs [2048]int

	// lows[pid] is what introducing pid to a new observer is taken to
	// cost on top of highs: a mask header, the cached appearance, a face
	// entity and a face coord. It is an allowance, not a measurement (the
	// block actually written depends on the observer), and it is only
	// refreshed on a tick when pid's own masks include one of those three,
	// so it stays zero until then.
	lows [2048]int
}

// computeInfo encodes the payloads p's masks call for and totals them. TS
// PlayerRenderer.computeInfo (renderer.ts:37-94).
func (r *playerRenderer) computeInfo(p *Player) {
	masks := p.Masks
	pid := p.PID

	if pid == -1 || masks == 0 {
		return
	}

	highs := 0
	lows := 0

	if masks&MaskAppearance != 0 {
		length := r.cache(pid, MaskAppearance, true, msgAppearance(p.Appearance))
		highs += length
		lows += length
	}
	if masks&MaskAnim != 0 {
		highs += r.cache(pid, MaskAnim, false, msgAnim(p.AnimID, p.AnimDelay))
	}
	if masks&MaskFaceEntity != 0 {
		length := r.cache(pid, MaskFaceEntity, false, msgFaceEntity(p.FaceEntity))
		highs += length
		lows += length
	}
	if masks&MaskSay != 0 && p.Say != nil {
		highs += r.cache(pid, MaskSay, false, msgSay(*p.Say))
	}
	if masks&MaskDamage != 0 {
		highs += r.cache(pid, MaskDamage, false, msgDamage(p.DamageTaken, p.DamageType, p.CurrentHitpoints, p.BaseHitpoints))
	}
	if masks&MaskDamage2 != 0 {
		highs += r.cache(pid, MaskDamage2, false, msgDamage(p.DamageTaken2, p.DamageType2, p.CurrentHitpoints, p.BaseHitpoints))
	}
	if masks&MaskFaceCoord != 0 {
		length := r.cache(pid, MaskFaceCoord, false, msgFaceCoord(p.FaceX, p.FaceZ))
		highs += length
		lows += length
	}
	if masks&MaskChat != 0 && p.Chat != nil {
		highs += r.cache(pid, MaskChat, false, msgChat(p.Chat))
	}
	if masks&MaskSpotAnim != 0 {
		highs += r.cache(pid, MaskSpotAnim, false, msgSpotanim(p.GraphicID, p.GraphicHeight, p.GraphicDelay))
	}
	if masks&MaskExactMove != 0 {
		highs += exactMoveLen
	}

	if highs > 0 {
		r.highs[pid] = highs + maskHeaderLen(masks)
	}

	if lows > 0 {
		header := maskHeaderLen(MaskAppearance + MaskFaceEntity + MaskFaceCoord)
		appearance := len(r.caches[playerProtIndex(MaskAppearance)][pid])
		r.lows[pid] = header + appearance + 2 + 4
	}
}

// cache stores msg as id's payload for prot and returns its length. A
// payload that is already cached is kept, and 0 returned, unless it
// persists: the first encoding of the tick wins. TS PlayerRenderer.cache
// (renderer.ts:100-106); only APPEARANCE persists (messages.ts:21-23).
func (r *playerRenderer) cache(id int32, prot int, persists bool, msg []byte) int {
	slot := &r.caches[playerProtIndex(prot)][id]
	if *slot != nil && !persists {
		return 0
	}
	*slot = msg
	return len(msg)
}

// write appends id's cached payload for prot to dst. TS
// PlayerRenderer.write (renderer.ts:108-114) throws when nothing is
// cached, which ends that observer's session (World.ts:1102-1107); there
// is nothing to catch a panic in goscape's client-out pass, so this writes
// nothing instead. It cannot happen while masks and their data are set
// together, as the world does.
func (r *playerRenderer) write(dst *packet.Packet, id int32, prot int) {
	if msg := r.caches[playerProtIndex(prot)][id]; msg != nil {
		dst.PData(msg)
	}
}

// has reports whether id has a payload cached for prot (renderer.ts:116-118).
func (r *playerRenderer) has(id int32, prot int) bool {
	return r.caches[playerProtIndex(prot)][id] != nil
}

// removeTemporary forgets everything that lasts one tick: the update block
// sizes and every payload but the appearances. TS
// PlayerRenderer.removeTemporary (renderer.ts:128-133). lows is kept.
func (r *playerRenderer) removeTemporary() {
	clear(r.highs[:])
	for _, prot := range [...]int{MaskAnim, MaskFaceEntity, MaskSay, MaskDamage, MaskDamage2, MaskFaceCoord, MaskChat, MaskSpotAnim} {
		clear(r.caches[playerProtIndex(prot)][:])
	}
}

// removePermanent forgets what outlives a tick for id, when the player
// leaves. TS PlayerRenderer.removePermanent (renderer.ts:135-139).
func (r *playerRenderer) removePermanent(id int32) {
	r.highs[id] = 0
	r.lows[id] = 0
	r.caches[playerProtIndex(MaskAppearance)][id] = nil
}

// npcRenderer is TS NpcRenderer (renderer.ts:150-252). It works as
// playerRenderer does; npcs have no appearance, so nothing in caches
// outlives a tick.
type npcRenderer struct {
	caches [8][8192][]byte
	highs  [8192]int
	lows   [8192]int
}

// computeInfo encodes the payloads n's masks call for and totals them. TS
// NpcRenderer.computeInfo (renderer.ts:155-203).
func (r *npcRenderer) computeInfo(n *Npc) {
	masks := n.Masks
	nid := n.NID

	if nid == -1 || masks == 0 {
		return
	}

	highs := 0
	lows := 0

	if masks&NpcMaskAnim != 0 {
		highs += r.cache(nid, NpcMaskAnim, msgAnim(n.AnimID, n.AnimDelay))
	}
	if masks&NpcMaskFaceEntity != 0 {
		length := r.cache(nid, NpcMaskFaceEntity, msgFaceEntity(n.FaceEntity))
		highs += length
		lows += length
	}
	if masks&NpcMaskSay != 0 && n.Say != nil {
		highs += r.cache(nid, NpcMaskSay, msgSay(*n.Say))
	}
	if masks&NpcMaskDamage != 0 {
		highs += r.cache(nid, NpcMaskDamage, msgDamage(n.DamageTaken, n.DamageType, n.CurrentHitpoints, n.BaseHitpoints))
	}
	if masks&NpcMaskDamage2 != 0 {
		highs += r.cache(nid, NpcMaskDamage2, msgDamage(n.DamageTaken2, n.DamageType2, n.CurrentHitpoints, n.BaseHitpoints))
	}
	if masks&NpcMaskChangeType != 0 {
		highs += r.cache(nid, NpcMaskChangeType, msgChangeType(n.NType))
	}
	if masks&NpcMaskSpotAnim != 0 {
		highs += r.cache(nid, NpcMaskSpotAnim, msgSpotanim(n.GraphicID, n.GraphicHeight, n.GraphicDelay))
	}
	if masks&NpcMaskFaceCoord != 0 {
		length := r.cache(nid, NpcMaskFaceCoord, msgFaceCoord(n.FaceX, n.FaceZ))
		highs += length
		lows += length
	}

	if highs > 0 {
		r.highs[nid] = highs + maskHeaderLen(masks)
	}

	if lows > 0 {
		header := maskHeaderLen(NpcMaskFaceEntity + NpcMaskFaceCoord)
		r.lows[nid] = header + 2 + 4
	}
}

// cache stores msg as id's payload for prot unless one is already cached,
// and returns the length stored. TS NpcRenderer.cache (renderer.ts:205-211);
// no npc message persists.
func (r *npcRenderer) cache(id int32, prot int, msg []byte) int {
	slot := &r.caches[npcProtIndex(prot)][id]
	if *slot != nil {
		return 0
	}
	*slot = msg
	return len(msg)
}

// write appends id's cached payload for prot to dst, or nothing when none
// is cached; see playerRenderer.write. TS NpcRenderer.write
// (renderer.ts:213-219).
func (r *npcRenderer) write(dst *packet.Packet, id int32, prot int) {
	if msg := r.caches[npcProtIndex(prot)][id]; msg != nil {
		dst.PData(msg)
	}
}

// has reports whether id has a payload cached for prot (renderer.ts:221-223).
func (r *npcRenderer) has(id int32, prot int) bool {
	return r.caches[npcProtIndex(prot)][id] != nil
}

// removeTemporary forgets the update block sizes and every payload. TS
// NpcRenderer.removeTemporary (renderer.ts:233-238). lows is kept.
func (r *npcRenderer) removeTemporary() {
	clear(r.highs[:])
	for i := range r.caches {
		clear(r.caches[i][:])
	}
}

// removePermanent forgets id's sizes when the npc is removed. TS
// NpcRenderer.removePermanent (renderer.ts:240-243).
func (r *npcRenderer) removePermanent(id int32) {
	r.highs[id] = 0
	r.lows[id] = 0
}
