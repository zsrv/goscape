package maps

import "testing"

// TestPackKey pins (level << 12) | (x << 6) | z encoding from TS
// map/Pack.js:13-15.
func TestPackKey(t *testing.T) {
	tests := []struct {
		level, x, z int
		want        int
	}{
		{0, 0, 0, 0},
		{1, 0, 0, 4096},
		{0, 1, 0, 64},
		{0, 0, 1, 1},
		{3, 0x3f, 0x3f, (3 << 12) | (0x3f << 6) | 0x3f},
	}
	for _, tc := range tests {
		got := packKey(tc.level, tc.x, tc.z)
		if got != tc.want {
			t.Errorf("packKey(%d,%d,%d) = %d, want %d", tc.level, tc.x, tc.z, got, tc.want)
		}
	}
}

// TestReadMap_MapSection pins the MAP-section parser. Single tile
// at (level=0, x=5, z=7): height=10, overlayId=2 with shape=4 rot=1,
// flags=8, underlay=3.
func TestReadMap_MapSection(t *testing.T) {
	lines := []string{
		"==== MAP ====",
		"0 5 7: h10 o2;4;1 f8 u3",
	}
	got := readMap(lines)
	key := packKey(0, 5, 7)
	tile, ok := got.Land[key]
	if !ok {
		t.Fatalf("Land[%d] missing", key)
	}
	want := landTile{H: 10, OverlayID: 2, OverlayShape: 4, OverlayRot: 1, Flags: 8, Underlay: 3}
	if tile != want {
		t.Errorf("tile = %+v, want %+v", tile, want)
	}
}

// TestReadMap_LocSection pins the LOC parser with defaulted optional
// fields (shape=10, angle=0).
func TestReadMap_LocSection(t *testing.T) {
	lines := []string{"==== LOC ====", "1 4 4: 100", "1 4 4: 200 5 2"}
	got := readMap(lines)
	key := packKey(1, 4, 4)
	entries, ok := got.Loc[key]
	if !ok || len(entries) != 2 {
		t.Fatalf("Loc[%d] = %v, want 2 entries", key, entries)
	}
	want0 := locEntry{ID: 100, Shape: 10, Angle: 0}
	want1 := locEntry{ID: 200, Shape: 5, Angle: 2}
	if entries[0] != want0 || entries[1] != want1 {
		t.Errorf("entries = %+v, want [%+v %+v]", entries, want0, want1)
	}
}

// TestReadMap_NpcAndObj pins NPC + OBJ sections.
func TestReadMap_NpcAndObj(t *testing.T) {
	lines := []string{
		"==== NPC ====",
		"0 1 2: 42",
		"==== OBJ ====",
		"0 3 4: 99 10",
	}
	got := readMap(lines)
	if ids, ok := got.Npc[packKey(0, 1, 2)]; !ok || len(ids) != 1 || ids[0] != 42 {
		t.Errorf("Npc = %v, want [42]", ids)
	}
	if objs, ok := got.Obj[packKey(0, 3, 4)]; !ok || len(objs) != 1 || objs[0] != (objEntry{ID: 99, Count: 10}) {
		t.Errorf("Obj = %v, want [{99 10}]", objs)
	}
}

// TestReadMap_NumericTextAsPackJsReadsIt pins how this pin's
// tools/pack/map/Pack.js (@9aadcec4) turns map-source text into numbers.
// It is not one rule: tile fields, a loc's shape and angle and an npc id go
// through Number() (the whole text must be a number, NaN is written as 0);
// an obj spawn's id and count go through parseInt (the longest numeric
// prefix); and level, x and z are used as array keys, so only a
// canonical index is ever read back. The JavaScript values were checked
// under bun: Number("12 ") = 12, Number("5abc") = NaN, Number("0x10") = 16,
// Number("") = 0, parseInt("5abc") = 5, and a["07"] / a[" 3"] / a["3x"] set
// named properties that a 0..63 loop does not visit.
func TestReadMap_NumericTextAsPackJsReadsIt(t *testing.T) {
	m := readMap([]string{
		"==== MAP ====",
		"0 1 2: h12  o0x10;5abc f u7",
		"0 07 2: h99",
		"0 3x 2: h99",
		"0 64 2: h99",
		"4 1 2: h99",
		"==== LOC ====",
		"0 1 2: 5 0x10 3x",
		"==== NPC ====",
		"0 1 2: 12 ",
		"0 1 3: 7x",
		"==== OBJ ====",
		"0 1 2: 5abc 12 ",
	})
	if len(m.Land) != 1 {
		t.Fatalf("land tiles: got %d, want 1 (non-canonical or out-of-range coordinates are dropped)", len(m.Land))
	}
	// "h12" = 12; the empty token between the two spaces is skipped;
	// "o0x10;5abc" = overlay 16, shape NaN -> 0; "f" = Number("") = 0; "u7".
	want := landTile{H: 12, OverlayID: 16, OverlayShape: 0, OverlayRot: -1, Flags: 0, Underlay: 7}
	if got := m.Land[packKey(0, 1, 2)]; got != want {
		t.Errorf("tile: got %+v, want %+v", got, want)
	}
	if got, want := m.Loc[packKey(0, 1, 2)], (locEntry{ID: 5, Shape: 16, Angle: 0}); len(got) != 1 || got[0] != want {
		t.Errorf("loc: got %+v, want [%+v] (shape and angle Number: 16 and NaN -> 0)", got, want)
	}
	if got := m.Npc[packKey(0, 1, 2)]; len(got) != 1 || got[0] != 12 {
		t.Errorf("npc \"12 \": got %v, want [12]", got)
	}
	if got := m.Npc[packKey(0, 1, 3)]; len(got) != 1 || got[0] != 0 {
		t.Errorf("npc \"7x\": got %v, want [0] (Number gives NaN, written as 0)", got)
	}
	if got, want := m.Obj[packKey(0, 1, 2)], (objEntry{ID: 5, Count: 12}); len(got) != 1 || got[0] != want {
		t.Errorf("obj: got %+v, want [%+v] (parseInt)", got, want)
	}
}
