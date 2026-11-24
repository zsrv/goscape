package rsbuf

import (
	"github.com/zsrv/goscape/pkg/coordgrid"
	"github.com/zsrv/goscape/pkg/io/packet"
)

// Renderer caches per-slot mask-payload byte slices for the current tick.
// ComputePlayers must run once per tick before any encoder reads.
type Renderer struct {
	highDef         [2048][]byte // CHAT stripped from header AND payload (consumed by writeLocalPlayer for self per info.rs:289-291)
	highDefWithChat [2048][]byte // CHAT preserved (consumed by writePlayers for tracked others)
	lowDefFull      [2048][]byte // includes forced APPEARANCE + FACE_COORD
	lowDefNoApp     [2048][]byte // forces FACE_COORD but NOT APPEARANCE

	// exact holds, per slot, what is needed to re-base the EXACT_MOVE
	// coordinates in a cached block for the observer it is being sent to.
	exact [2048]exactMoveCache

	npcHighDef [16384][]byte
	npcLowDef  [16384][]byte // forces FACE_COORD baseline
}

// playerBlockKind names the four per-slot cached player mask blocks.
type playerBlockKind int

const (
	blockHighDef         playerBlockKind = iota // self: CHAT stripped
	blockHighDefWithChat                        // tracked others
	blockLowDefFull                             // add leaf, with APPEARANCE
	blockLowDefNoApp                            // add leaf, appearance already known
	playerBlockKinds
)

// exactMoveCache records where the EXACT_MOVE payload sits in each cached
// block of one slot (off[kind], -1 = none) and the move's absolute
// coordinates, so writePlayerBlock can rewrite the four coordinate bytes
// relative to the observer's origin.
type exactMoveCache struct {
	off                        [playerBlockKinds]int
	startX, startZ, endX, endZ int
}

// NewRenderer returns an empty renderer.
func NewRenderer() *Renderer { return &Renderer{} }

// ComputePlayers builds the three per-slot caches for the current tick.
func (r *Renderer) ComputePlayers(players []PlayerSource) {
	for _, p := range players {
		slot := p.Slot()
		if slot < 1 || slot >= len(r.highDef) {
			continue
		}
		masks := p.Masks()

		// High-def carries only the player's live mask updates. When masks
		// is 0, leave highDef nil so the encoder takes the idle path with
		// no extend bit and no orphan mask-header byte leaking into the
		// packet (mirrors TS PlayerRenderer.computeInfo: `if masks === 0
		// return;`, renderer.ts:41-43).
		ex := &r.exact[slot]
		*ex = exactMoveCache{
			off:    [playerBlockKinds]int{-1, -1, -1, -1},
			startX: p.ExactStartX(), startZ: p.ExactStartZ(),
			endX: p.ExactEndX(), endZ: p.ExactEndZ(),
		}
		if masks == 0 {
			r.highDef[slot] = nil
			r.highDefWithChat[slot] = nil
		} else {
			r.highDef[slot], ex.off[blockHighDef] = buildPayload(p, masks, true)                  // CHAT stripped (self per info.rs:289-291)
			r.highDefWithChat[slot], ex.off[blockHighDefWithChat] = buildPayload(p, masks, false) // CHAT preserved (tracked others)
		}

		// Low-def carries baselines for newly-visible players (appearance
		// + face). Kept alive by EntityMask so a player with no live masks
		// but a persistent face-entity target is still fully describable
		// to new observers. CHAT is PRESERVED: Rust `lowdefinition`
		// (info.rs:296-346) never strips CHAT — the strip lives only in
		// `highdefinition` (info.rs:282-293) for the self-echo path. A
		// player becoming visible the same tick they chat must include
		// CHAT in the add block so new observers hear the line.
		if masks == 0 && p.EntityMask() == 0 {
			r.lowDefFull[slot] = nil
		} else {
			fullMasks := masks | MaskAppearance | MaskFaceCoord
			r.lowDefFull[slot], ex.off[blockLowDefFull] = buildPayload(p, fullMasks, false)
		}

		// lowDefNoApp always includes FACE_COORD so newly-visible players
		// whose appearance is cached client-side still get a face target.
		// CHAT preserved per Rust `lowdefinition` (same rationale as
		// lowDefFull above).
		noAppMasks := (masks | MaskFaceCoord) &^ MaskAppearance
		r.lowDefNoApp[slot], ex.off[blockLowDefNoApp] = buildPayload(p, noAppMasks, false)
	}
}

// HighDefOf returns the high-def mask payload bytes (nil if no masks).
func (r *Renderer) HighDefOf(slot int) []byte {
	if slot < 1 || slot >= len(r.highDef) {
		return nil
	}
	return r.highDef[slot]
}

// HighDefWithChatOf returns the high-def mask payload bytes with CHAT
// preserved (nil if no masks). Consumed by writePlayers for
// tracked-other reads — other players' chat is preserved per upstream
// info.rs::write_blocks (only self strips CHAT per info.rs:289-291).
func (r *Renderer) HighDefWithChatOf(slot int) []byte {
	if slot < 1 || slot >= len(r.highDefWithChat) {
		return nil
	}
	return r.highDefWithChat[slot]
}

// LowDefFullOf returns the low-def payload bytes including APPEARANCE.
func (r *Renderer) LowDefFullOf(slot int) []byte {
	if slot < 1 || slot >= len(r.lowDefFull) {
		return nil
	}
	return r.lowDefFull[slot]
}

// LowDefNoAppOf returns the low-def payload bytes WITHOUT APPEARANCE.
func (r *Renderer) LowDefNoAppOf(slot int) []byte {
	if slot < 1 || slot >= len(r.lowDefNoApp) {
		return nil
	}
	return r.lowDefNoApp[slot]
}

// ComputeNpcs builds per-nid NPC payload caches for the current tick.
func (r *Renderer) ComputeNpcs(npcs []NpcSource) {
	for _, n := range npcs {
		nid := n.Nid()
		if nid < 0 || nid >= len(r.npcHighDef) {
			continue
		}
		masks := n.Masks()
		// High-def carries only the NPC's live mask updates. When masks
		// is 0, leave highDef nil so the encoder takes the idle path with
		// no extend bit and no orphan mask-header byte leaking into the
		// packet (mirrors upstream NpcRenderer::compute_info early-return
		// at 2004scape/rsbuf/src/renderer.rs:258-260, and parallels the
		// PlayerInfo gate at renderer.go:34-40).
		//
		// NAI-116: a persistent FaceEntity (EntityMask != 0) on a tick
		// with masks==0 previously fell through to the else branch, writing
		// a single 0x00 mask header byte. The encoder's Walk/Run/Extend
		// leaves saw hdLen=1 and appended it to the wire, producing a
		// 4-byte NpcInfo payload [0x01, 0x9F, 0xFF, 0x00] (count + Extend
		// leaf + terminator + orphan 0x00) → Java client `Error: T2` on
		// opcode 1.
		if masks == 0 {
			r.npcHighDef[nid] = nil
		} else {
			buf := packet.NewPacket(nil)
			writeNpcMaskHeader(buf, masks)
			writeNpcMaskPayloads(buf, n, masks)
			r.npcHighDef[nid] = append([]byte(nil), buf.Data...)
		}
		// Low-def: always recomputed. lowMasks always includes
		// NpcMaskFaceCoord (line below), so the orphan-byte hazard
		// doesn't apply here — the cache always has at least the
		// FACE_COORD payload (4 bytes) behind its 1-byte mask header.
		lowMasks := masks | NpcMaskFaceCoord
		buf := packet.NewPacket(nil)
		writeNpcMaskHeader(buf, lowMasks)
		writeNpcMaskPayloads(buf, n, lowMasks)
		r.npcLowDef[nid] = append([]byte(nil), buf.Data...)
	}
}

// NpcHighDefOf returns cached NPC high-def bytes (nil if no masks).
func (r *Renderer) NpcHighDefOf(nid int) []byte {
	if nid < 0 || nid >= len(r.npcHighDef) {
		return nil
	}
	return r.npcHighDef[nid]
}

// NpcLowDefOf returns cached NPC low-def bytes (FACE_COORD always included).
func (r *Renderer) NpcLowDefOf(nid int) []byte {
	if nid < 0 || nid >= len(r.npcLowDef) {
		return nil
	}
	return r.npcLowDef[nid]
}

// buildPayload renders one mask block (header + payloads) for p. exactOff is
// the offset of the EXACT_MOVE payload in the returned bytes, or -1.
func buildPayload(p PlayerSource, masks int, suppressChat bool) (block []byte, exactOff int) {
	if suppressChat {
		masks &^= MaskChat // CHAT bit stripped per info.rs:289-291; header AND payload omit CHAT
	}
	buf := packet.NewPacket(nil)
	writeMaskHeader(buf, masks)
	exactOff = writeMaskPayloads(buf, p, masks)
	// packet.Packet writes append to Data; Pos is the read cursor and stays 0.
	return append([]byte(nil), buf.Data...), exactOff
}

// writePlayerBlock appends slot's cached block of the given kind to dst for
// an observer whose build-area origin is observerOrigin (packed coord), and
// returns the number of bytes written.
//
// Every mask payload is identical for all observers except EXACT_MOVE, whose
// coordinates are scene-local to the receiving client (see writeExactMove).
// The cache holds them relative to the MOVER's origin; here they are rewritten
// for this observer. Sending the cached bytes unchanged — what goscape used to
// do — showed forced movement (agility obstacles and the like) displaced by
// the difference between the two origins to anyone whose origin differed from
// the mover's, which is routine.
func (r *Renderer) writePlayerBlock(dst *packet.Packet, kind playerBlockKind, slot int, observerOrigin int) int {
	if slot < 1 || slot >= len(r.highDef) {
		return 0
	}
	var block []byte
	switch kind {
	case blockHighDef:
		block = r.highDef[slot]
	case blockHighDefWithChat:
		block = r.highDefWithChat[slot]
	case blockLowDefFull:
		block = r.lowDefFull[slot]
	case blockLowDefNoApp:
		block = r.lowDefNoApp[slot]
	}
	ex := &r.exact[slot]
	off := ex.off[kind]
	if off < 0 || off+4 > len(block) {
		for _, b := range block {
			dst.P1(b)
		}
		return len(block)
	}
	o := coordgrid.UnpackCoord(observerOrigin)
	baseX, baseZ := exactMoveLocalBase(o.X), exactMoveLocalBase(o.Z)
	coords := [4]uint8{
		uint8(ex.startX - baseX), uint8(ex.startZ - baseZ),
		uint8(ex.endX - baseX), uint8(ex.endZ - baseZ),
	}
	for i, b := range block {
		if i >= off && i < off+4 {
			b = coords[i-off]
		}
		dst.P1(b)
	}
	return len(block)
}
