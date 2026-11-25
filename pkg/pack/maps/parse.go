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

		// TS Pack.js:31-33 @9aadcec4: `let [level, x, z] =
		// parts[0].split(' ')` and then `land[level][x][z] = data` — the
		// three fields are used AS STRINGS to index arrays, and the pack
		// loops read them back with level 0..3 and x, z 0..63. Only a
		// canonical index ("7", not "07", " 7" or "7x") in that range is
		// ever read back; anything else lands on a named property and the
		// line is dropped.
		zField, _, _ := strings.Cut(line[sp2+1:colon], " ")
		level, okL := arrayIndex(line[:sp1])
		x, okX := arrayIndex(line[sp1+1 : sp2])
		z, okZ := arrayIndex(zField)
		if !okL || !okX || !okZ || level > 3 || x > 63 || z > 63 {
			continue
		}
		key := packKey(level, x, z)
		data := line[colon+2:]

		switch section {
		case "MAP":
			out.Land[key] = parseMapTile(data)
		case "LOC":
			parts := strings.Split(data, " ")
			// Pack.js:303-321, 327-329: the id is an object key that is
			// read back with parseInt; shape and angle go through Number().
			id := parseInt(parts[0])
			shape := 10
			angle := 0
			if len(parts) > 1 {
				shape = number(parts[1])
			}
			if len(parts) > 2 {
				angle = number(parts[2])
			}
			out.Loc[key] = append(out.Loc[key], locEntry{ID: id, Shape: shape, Angle: angle})
		case "NPC":
			// Pack.js:388: `out.p2(npcs[i])` with the id still a string;
			// the DataView write converts it with Number().
			id := number(data)
			out.Npc[key] = append(out.Npc[key], id)
		case "OBJ":
			sp := strings.Index(data, " ")
			if sp < 0 {
				continue
			}
			id := parseInt(data[:sp])
			cnt := parseInt(data[sp+1:])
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
		// Pack.js:200-217 @9aadcec4: every tile field is Number(text).
		case 'h':
			t.H = number(info)
		case 'o':
			parts := strings.Split(info, ";")
			t.OverlayID = number(parts[0])
			if len(parts) > 1 {
				t.OverlayShape = number(parts[1])
			}
			if len(parts) > 2 {
				t.OverlayRot = number(parts[2])
			}
		case 'f':
			t.Flags = number(info)
		case 'u':
			t.Underlay = number(info)
		}
	}
	return t
}

// parseInt ports the bare parseInt(x) calls of tools/pack/map/Pack.js
// (the loc id, Pack.js:328; an obj spawn's id and count, Pack.js:438-439) for
// values that end up in a Packet write: the longest numeric prefix is read
// ("12 " is 12, "5abc" is 5) and a field with no number at all is NaN,
// which a write stores as 0.
func parseInt(s string) int {
	return jsnum.ToInt(jsnum.ParseInt(s))
}

// number ports Number(x) as this pin's Pack.js applies it to the tile
// fields, a loc's shape and angle, and (through the DataView write) an npc
// spawn's id: the whole text must be a number ("12 " is 12, "0x10" is 16,
// "" is 0, "5abc" is NaN), and NaN is stored as 0.
func number(s string) int {
	return jsnum.ToInt(jsnum.Number(s))
}

// arrayIndex reports whether s is a canonical JavaScript array index — the
// decimal digits of a non-negative integer with no sign, padding or leading
// zero — and returns it. Any other string used as `arr[s]` names an ordinary
// property that an index loop never visits.
func arrayIndex(s string) (int, bool) {
	if s == "" || len(s) > 9 || (len(s) > 1 && s[0] == '0') {
		return 0, false
	}
	n := 0
	for i := range len(s) {
		c := s[i]
		if c < '0' || c > '9' {
			return 0, false
		}
		n = n*10 + int(c-'0')
	}
	return n, true
}
