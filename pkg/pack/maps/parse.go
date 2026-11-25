// Package maps ports tools/pack/map/Pack.js — the inline .jm2 text parser
// plus the four per-zone encoders (land, loc, npc, obj).
package maps

import (
	"strings"

	"github.com/zsrv/goscape/pkg/util/jsnum"
)

// packKey encodes (level, x, z) per TS map/Pack.js:13-15.
func packKey(level, x, z int) int {
	return (level << 12) | (x << 6) | z
}

type landTile struct {
	H, OverlayID, OverlayShape, OverlayRot, Flags, Underlay int
}

type locEntry struct {
	ID, Shape, Angle int
}

type objEntry struct {
	ID, Count int
}

type mapData struct {
	Land map[int]landTile
	Loc  map[int][]locEntry
	Npc  map[int][]int
	Obj  map[int][]objEntry

	// NpcOrder and ObjOrder list the Npc / Obj keys in the order each was
	// first seen in the source. TS holds both sections in a JS Map and the
	// encoders iterate it (map/Pack.js:348,362 @ 2e3bcf43), so the packed
	// spawn order is source order, not coordinate order.
	NpcOrder []int
	ObjOrder []int
}

// readMap parses TS map source lines into per-section maps. Ports
// map/Pack.js:17-105.
func readMap(lines []string) mapData {
	out := mapData{
		Land: map[int]landTile{},
		Loc:  map[int][]locEntry{},
		Npc:  map[int][]int{},
		Obj:  map[int][]objEntry{},
	}
	section := ""

	for _, line := range lines {
		if len(line) == 0 {
			continue
		}
		if line[0] == '/' {
			// Comment-line skip. The pre-restructure TS shape carried an
			// explicit `if (line[0] === '/') continue;` (map/Pack.js:31-34
			// @ 43e02957, MAP section). The restructured Map-based parser
			// at 2e3bcf43 DROPPED the explicit check — there a comment
			// line yields level = '/'-48 = -1 and a negative packKey,
			// whose Int16Array writes are silent no-ops in JS, so the
			// observable output is still "packs identically to none".
			// Go has no negative-index no-op to hide behind; the explicit
			// skip reproduces that observable behavior (and extends it to
			// LOC/NPC/OBJ sections where a '/' line would otherwise append
			// a garbage entry at a bogus key).
			continue
		}
		if line[0] == '=' {
			// TS: line.slice(4, -4).slice(1, 4) on "==== SEC ===="
			// yields the 3-char section name in caps.
			if len(line) < 12 {
				continue
			}
			section = line[5:8]
			continue
		}
		colon := strings.Index(line, ":")
		sp1 := strings.Index(line, " ")
		if sp1 < 0 || colon < 0 {
			continue
		}
		sp2off := strings.Index(line[sp1+1:], " ")
		if sp2off < 0 {
			continue
		}
		sp2 := sp1 + 1 + sp2off

		level := int(line[0] - '0')
		x := parseInt(line[sp1+1 : sp2])
		z := parseInt(line[sp2+1 : colon])
		key := packKey(level, x, z)
		data := line[colon+2:]

		switch section {
		case "MAP":
			out.Land[key] = parseMapTile(data)
		case "LOC":
			parts := strings.Split(data, " ")
			id := parseInt(parts[0])
			shape := 10
			angle := 0
			if len(parts) > 1 {
				shape = parseInt(parts[1])
			}
			if len(parts) > 2 {
				angle = parseInt(parts[2])
			}
			out.Loc[key] = append(out.Loc[key], locEntry{ID: id, Shape: shape, Angle: angle})
		case "NPC":
			id := parseInt(data)
			if _, seen := out.Npc[key]; !seen {
				out.NpcOrder = append(out.NpcOrder, key)
			}
			out.Npc[key] = append(out.Npc[key], id)
		case "OBJ":
			sp := strings.Index(data, " ")
			if sp < 0 {
				continue
			}
			id := parseInt(data[:sp])
			cnt := parseInt(data[sp+1:])
			if _, seen := out.Obj[key]; !seen {
				out.ObjOrder = append(out.ObjOrder, key)
			}
			out.Obj[key] = append(out.Obj[key], objEntry{ID: id, Count: cnt})
		}
	}
	return out
}

// parseMapTile parses a space-separated token stream:
//
//	h<int> o<id>;<shape>;<rot> f<flags> u<underlay>
func parseMapTile(data string) landTile {
	t := landTile{H: 0, OverlayID: -1, OverlayShape: -1, OverlayRot: -1, Flags: -1, Underlay: -1}
	for token := range strings.SplitSeq(data, " ") {
		if len(token) == 0 {
			continue
		}
		typ := token[0]
		info := token[1:]
		switch typ {
		case 'h':
			t.H = parseInt(info)
		case 'o':
			parts := strings.Split(info, ";")
			t.OverlayID = parseInt(parts[0])
			if len(parts) > 1 {
				t.OverlayShape = parseInt(parts[1])
			}
			if len(parts) > 2 {
				t.OverlayRot = parseInt(parts[2])
			}
		case 'f':
			t.Flags = parseInt(info)
		case 'u':
			t.Underlay = parseInt(info)
		}
	}
	return t
}

// parseInt ports the bare parseInt(x) calls of tools/pack/map/Pack.js for
// values that end up in a Packet write: the longest numeric prefix is read
// ("12 " is 12, "5abc" is 5) and a field with no number at all is NaN,
// which a write stores as 0.
func parseInt(s string) int {
	return jsnum.ToInt(jsnum.ParseInt(s))
}
