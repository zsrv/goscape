package main

import (
	"fmt"
	"strings"
)

// A minimal reader for the bit section of NPC_INFO. At this pin the writer is
// the @2004scape/rsbuf 244.1.0 crate, outside the Engine-TS tree; the layout
// here is that of goscape's port of it (pkg/rsbuf/npcinfo.go, playerinfo.go),
// which is held to the crate by pkg/rsbuf's parity fixture: enough to
// know which npcs a connection currently has in view, so a scenario can pick
// one by type instead of by a hard-coded nid.

type bitReader struct {
	data []byte
	pos  int // in bits
}

func (b *bitReader) get(n int) int {
	v := 0
	for range n {
		byteIdx := b.pos >> 3
		bit := 0
		if byteIdx < len(b.data) {
			bit = int(b.data[byteIdx]>>(7-uint(b.pos&7))) & 1
		}
		v = v<<1 | bit
		b.pos++
	}
	return v
}

type seenNpc struct {
	nid, typ int
	x, z     int // absolute tile, kept current from the walk/run directions
}

// step deltas for a 3-bit direction (the client's table).
var dirX = [8]int{-1, 0, 1, -1, 1, -1, 0, 1}
var dirZ = [8]int{1, 1, 1, 0, 0, -1, -1, -1}

// trackRebuild notes the build-area origin from REBUILD_NORMAL (g2 zone x,
// g2 zone z): local coordinates in PLAYER_INFO are relative to it.
func (s *session) trackRebuild(payload []byte) string {
	if len(payload) < 4 {
		return ""
	}
	zx := int(payload[0])<<8 | int(payload[1])
	zz := int(payload[2])<<8 | int(payload[3])
	s.baseX, s.baseZ = (zx-6)<<3, (zz-6)<<3
	return ""
}

// trackPlayerInfo follows the local player's own position (first entry of
// the bit section: 2-bit level, 7-bit local x and z on a teleport).
func (s *session) trackPlayerInfo(payload []byte) string {
	br := &bitReader{data: payload}
	if br.get(1) == 0 {
		return ""
	}
	switch br.get(2) {
	case 1:
		d := br.get(3)
		s.px, s.pz = s.px+dirX[d], s.pz+dirZ[d]
	case 2:
		d := br.get(3)
		s.px, s.pz = s.px+dirX[d], s.pz+dirZ[d]
		d = br.get(3)
		s.px, s.pz = s.px+dirX[d], s.pz+dirZ[d]
	case 3:
		s.level = br.get(2)
		s.px = s.baseX + br.get(7)
		s.pz = s.baseZ + br.get(7)
		if s.level != 0 {
			return fmt.Sprintf("  [self at %d,%d level %d]", s.px, s.pz, s.level)
		}
		return fmt.Sprintf("  [self at %d,%d]", s.px, s.pz)
	}
	return ""
}

// trackNpcInfo updates s.npcs from one NPC_INFO payload and returns a short
// description of what was added and removed.
func (s *session) trackNpcInfo(payload []byte) string {
	br := &bitReader{data: payload}
	count := br.get(8)
	if count > len(s.npcs) {
		return fmt.Sprintf("  [npc list out of step: packet says %d, tracked %d]", count, len(s.npcs))
	}
	var kept []seenNpc
	var removed []string
	// a shorter count drops the tail of the list (the client does the same)
	for _, n := range s.npcs[count:] {
		removed = append(removed, fmt.Sprint(n.nid))
	}
	s.npcs = s.npcs[:count]
	for _, n := range s.npcs {
		if br.get(1) == 0 {
			kept = append(kept, n)
			continue
		}
		switch br.get(2) {
		case 0: // masks only
			kept = append(kept, n)
		case 1: // walk
			d := br.get(3)
			n.x, n.z = n.x+dirX[d], n.z+dirZ[d]
			br.get(1)
			kept = append(kept, n)
		case 2: // run
			d := br.get(3)
			n.x, n.z = n.x+dirX[d], n.z+dirZ[d]
			d = br.get(3)
			n.x, n.z = n.x+dirX[d], n.z+dirZ[d]
			br.get(1)
			kept = append(kept, n)
		case 3:
			removed = append(removed, fmt.Sprint(n.nid))
		}
	}
	var added []string
	// 13-bit nid (8191 ends the list), 11-bit type, two 5-bit signed
	// offsets, one "has masks" bit.
	for br.pos+13 <= len(payload)*8 {
		nid := br.get(13)
		if nid == 8191 {
			break
		}
		typ := br.get(11)
		dx := br.get(5)
		dz := br.get(5)
		if dx > 15 {
			dx -= 32
		}
		if dz > 15 {
			dz -= 32
		}
		br.get(1) // has masks
		kept = append(kept, seenNpc{nid: nid, typ: typ, x: s.px + dx, z: s.pz + dz})
		added = append(added, fmt.Sprintf("%d:%s@%d,%d", nid, s.h.names.name("npc", typ), dx, dz))
	}
	s.npcs = kept
	var out []string
	if len(added) > 0 {
		out = append(out, "+"+strings.Join(added, " +"))
	}
	if len(removed) > 0 {
		out = append(out, "-"+strings.Join(removed, " -"))
	}
	if len(out) == 0 {
		return ""
	}
	return "  [" + strings.Join(out, " ") + "]"
}

// npcOfType returns the npc of the named type in view that is nearest to the
// viewer now.
func (s *session) npcOfType(typeName string) seenNpc {
	want := s.h.names.id("npc", typeName)
	best, bestDist := seenNpc{nid: -1}, 1<<30
	for _, n := range s.npcs {
		if n.typ != want {
			continue
		}
		d := max(abs(n.x-s.px), abs(n.z-s.pz))
		if d < bestDist {
			best, bestDist = n, d
		}
	}
	if best.nid < 0 {
		panic("no npc of type " + typeName + " in view of " + s.name)
	}
	return best
}

// nearestNpc returns the npc in view that is nearest to the viewer now,
// whatever it is.
func (s *session) nearestNpc() seenNpc {
	best, bestDist := seenNpc{nid: -1}, 1<<30
	for _, n := range s.npcs {
		if d := max(abs(n.x-s.px), abs(n.z-s.pz)); d < bestDist {
			best, bestDist = n, d
		}
	}
	if best.nid < 0 {
		panic("no npc in view of " + s.name)
	}
	return best
}

// npc returns the tracked state of nid.
func (s *session) npc(nid int) (seenNpc, bool) {
	for _, n := range s.npcs {
		if n.nid == nid {
			return n, true
		}
	}
	return seenNpc{}, false
}

func abs(v int) int {
	if v < 0 {
		return -v
	}
	return v
}
