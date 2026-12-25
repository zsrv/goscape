package maps

// Tests for the rev-244 observable deltas ported in this task:
//  1. Client m/l files compressed with gzip (not bzip2).
//  2. Server m/l files remain raw (not compressed).
//  3. cache.Write(4, mapPack.GetByName("m<XZ>"), on-disk gzip bytes, 1).
//  4. NPC/OBJ emission order (source order since the rev-274 pin; see TestPack_NpcObjSourceOrder).
//  5. Unknown NPC type → return error containing "NPC type does not exist".
//  6. modelFlags[model] |= 0x4 for each NpcType.Models/Heads entry.
//
// TS citations: tools/pack/map/Pack.js @ 9aadcec4.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zsrv/goscape/pkg/io/filestream"
	"github.com/zsrv/goscape/pkg/pack"
)

// writeFile244 creates parent directories and writes content to path.
func writeFile244(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("MkdirAll %q: %v", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("WriteFile %q: %v", path, err)
	}
}

// TestPack_ClientFilesAreGzip pins TS Pack.js:275,356 @ 9aadcec4:
//
//	fs.writeFileSync(mapFile, compressGz(data))   // land
//	fs.writeFileSync(locFile, compressGz(data))   // loc
//
// Client m/l files must start with gzip magic 0x1f 0x8b.
// Server m/l files must remain raw (not gzip-compressed).
func TestPack_ClientFilesAreGzip(t *testing.T) {
	tmp := t.TempDir()
	src := filepath.Join(tmp, "src")
	mapsDir := filepath.Join(src, "maps")
	if err := os.MkdirAll(mapsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile244(t, filepath.Join(mapsDir, "m5050.jm2"), strings.Join([]string{
		"==== MAP ====", "0 5 7: h10 o2 u3",
		"==== LOC ====", "0 5 7: 100",
	}, "\n"))

	out := filepath.Join(tmp, "out")
	if err := Pack(src, out, nil, nil, Checks{}); err != nil {
		t.Fatalf("Pack: %v", err)
	}

	// Client files must be gzip-compressed.
	for _, name := range []string{"m5050", "l5050"} {
		path := filepath.Join(out, "client", "maps", name)
		data, err := os.ReadFile(path)
		if err != nil {
			t.Errorf("client %q: %v", name, err)
			continue
		}
		if len(data) < 2 || data[0] != 0x1f || data[1] != 0x8b {
			t.Errorf("client %q: want gzip magic 0x1f 0x8b, got %#x", name, data[:min(2, len(data))])
		}
	}

	// Server files must NOT be gzip-compressed.
	for _, name := range []string{"m5050", "l5050"} {
		path := filepath.Join(out, "server", "maps", name)
		data, err := os.ReadFile(path)
		if err != nil {
			t.Errorf("server %q: %v", name, err)
			continue
		}
		if len(data) >= 2 && data[0] == 0x1f && data[1] == 0x8b {
			t.Errorf("server %q: must NOT be gzip-compressed", name)
		}
	}
}

// TestPack_CacheWritesArchive4 pins TS Pack.js:449-450 @ 9aadcec4:
//
//	cache.write(4, MapPack.getByName(`m${mapX}_${mapZ}`), fs.readFileSync(mapFile), 1)
//	cache.write(4, MapPack.getByName(`l${mapX}_${mapZ}`), fs.readFileSync(locFile), 1)
//
// The writes happen unconditionally at the end of the per-file loop.
// Written bytes are the on-disk client-file content (gzip).
func TestPack_CacheWritesArchive4(t *testing.T) {
	tmp := t.TempDir()
	src := filepath.Join(tmp, "src")
	mapsDir := filepath.Join(src, "maps")
	if err := os.MkdirAll(mapsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile244(t, filepath.Join(mapsDir, "m5050.jm2"), strings.Join([]string{
		"==== MAP ====", "0 5 7: h10 o2 u3",
		"==== LOC ====", "0 5 7: 100",
	}, "\n"))

	// MapPack: m5050 → id=0, l5050 → id=1.
	// The jm2 filename m5050.jm2 yields mapXZ="5050"; cache key is
	// mapPack.GetByName("m5050") = 0 and GetByName("l5050") = 1.
	mapPack := &pack.PackFile{
		SrcDir:   tmp,
		Type:     "map",
		Pack:     map[int]string{0: "m5050", 1: "l5050"},
		NameToID: map[string]int{"m5050": 0, "l5050": 1},
		Names:    map[string]struct{}{"m5050": {}, "l5050": {}},
		Max:      2,
	}

	cacheDir := t.TempDir()
	cache, err := filestream.New(cacheDir, true, false)
	if err != nil {
		t.Fatalf("filestream.New: %v", err)
	}
	defer cache.Close()

	out := filepath.Join(tmp, "out")
	if err := Pack(src, out, mapPack, cache, Checks{}); err != nil {
		t.Fatalf("Pack: %v", err)
	}

	// Both cache entries must contain gzip data (client file bytes).
	for _, tc := range []struct {
		archive, file int
		label         string
	}{
		{4, 0, "m5050"},
		{4, 1, "l5050"},
	} {
		data := cache.Read(tc.archive, tc.file, false)
		if len(data) < 2 {
			t.Errorf("cache(%d,%d) %s: empty or missing", tc.archive, tc.file, tc.label)
			continue
		}
		if data[0] != 0x1f || data[1] != 0x8b {
			t.Errorf("cache(%d,%d) %s: want gzip magic, got %#x %#x",
				tc.archive, tc.file, tc.label, data[0], data[1])
		}
	}
}

// TestPack_NpcObjSourceOrder pins map/Pack.js:436-459 @ 1d25566c: NPC and
// OBJ entries are emitted in the order their tile first appears in the
// source — TS iterates the JS Map that readMap filled. A tile that appears
// again later joins its first entry.
//
// This test used to be TestPack_NpcObjLevelXZOrder and pinned the
// rev-244..254 packer (nested level/x/z array walk, Pack.js:366-447 @
// 9aadcec4): coordinate order whatever the source order. The pin moved; the
// same source now packs in source order.
//
// Pos encoding: p2((level<<12)|(x<<6)|z).
// NPC output: p2(pos) p1(count) p2(id)...
// OBJ output: p2(pos) p1(count) [p2(id) p1(count)]...
func TestPack_NpcObjSourceOrder(t *testing.T) {
	tmp := t.TempDir()
	src := filepath.Join(tmp, "src")
	mapsDir := filepath.Join(src, "maps")
	if err := os.MkdirAll(mapsDir, 0o755); err != nil {
		t.Fatal(err)
	}

	// NPC tiles in source order (1,5,7), (0,3,4), then (1,5,7) again.
	// OBJ tiles in source order (2,10,5), (0,1,2).
	writeFile244(t, filepath.Join(mapsDir, "m5050.jm2"), strings.Join([]string{
		"==== NPC ====",
		"1 5 7: 42",
		"0 3 4: 7",
		"1 5 7: 43",
		"==== OBJ ====",
		"2 10 5: 99 3",
		"0 1 2: 11 1",
	}, "\n"))

	out := filepath.Join(tmp, "out")
	if err := Pack(src, out, nil, nil, Checks{}); err != nil {
		t.Fatalf("Pack: %v", err)
	}

	const (
		pos034  = (0 << 12) | (3 << 6) | 4  // 196  = 0x00C4
		pos157  = (1 << 12) | (5 << 6) | 7  // 4423 = 0x1147
		pos012  = (0 << 12) | (1 << 6) | 2  // 66   = 0x0042
		pos2105 = (2 << 12) | (10 << 6) | 5 // 8837 = 0x2285
	)

	// NPC file: (pos157, count=2, npc-ids 42 43), (pos034, count=1, npc-id=7).
	wantNpc := []byte{
		byte(pos157 >> 8), byte(pos157 & 0xFF), 0x02, 0x00, 0x2A, 0x00, 0x2B,
		byte(pos034 >> 8), byte(pos034 & 0xFF), 0x01, 0x00, 0x07,
	}
	// OBJ file: (pos2105, count=1, obj-id=99, stack=3), (pos012, count=1, obj-id=11, stack=1).
	wantObj := []byte{
		byte(pos2105 >> 8), byte(pos2105 & 0xFF), 0x01, 0x00, 0x63, 0x03,
		byte(pos012 >> 8), byte(pos012 & 0xFF), 0x01, 0x00, 0x0B, 0x01,
	}

	gotNpc, err := os.ReadFile(filepath.Join(out, "server", "maps", "n5050"))
	if err != nil {
		t.Fatalf("n5050: %v", err)
	}
	if string(gotNpc) != string(wantNpc) {
		t.Errorf("n5050:\n got  %v\n want %v", gotNpc, wantNpc)
	}

	gotObj, err := os.ReadFile(filepath.Join(out, "server", "maps", "o5050"))
	if err != nil {
		t.Fatalf("o5050: %v", err)
	}
	if string(gotObj) != string(wantObj) {
		t.Errorf("o5050:\n got  %v\n want %v", gotObj, wantObj)
	}
}
