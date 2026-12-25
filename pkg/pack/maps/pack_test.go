package maps

import (
	"bytes"
	"compress/bzip2"
	"encoding/binary"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestPack_BytePinned ports a minimal .jm2 input through Pack and
// asserts the four output files exist with non-zero sizes.
func TestPack_BytePinned(t *testing.T) {
	tmp := t.TempDir()
	src := filepath.Join(tmp, "src")
	mapsDir := filepath.Join(src, "maps")
	if err := os.MkdirAll(mapsDir, 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	// Filename per TS map/Pack.js:122-124: m<XZ>.jm2 — basename minus
	// extension minus first char, so "m5050.jm2" → mapXZ = "5050".
	// Pack writes outputs as m5050, l5050, n5050, o5050.
	body := strings.Join([]string{
		"==== MAP ====",
		"0 5 7: h10 o2 u3",
		"==== LOC ====",
		"0 5 7: 100",
		"==== NPC ====",
		"0 5 7: 42",
		"==== OBJ ====",
		"0 5 7: 99 10",
	}, "\n")
	if err := os.WriteFile(filepath.Join(mapsDir, "m5050.jm2"), []byte(body), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	out := filepath.Join(tmp, "out")
	// No checks: any id goes.
	if err := Pack(src, out, Checks{}); err != nil {
		t.Fatalf("Pack: %v", err)
	}

	for _, name := range []string{"m5050", "l5050", "n5050", "o5050"} {
		dest := filepath.Join(out, "server", "maps", name)
		info, err := os.Stat(dest)
		if err != nil {
			t.Errorf("Stat %q: %v", dest, err)
			continue
		}
		if info.Size() == 0 {
			t.Errorf("%q is empty", dest)
		}
	}

	// Client-side compressed maps should also exist for m/l.
	for _, name := range []string{"m5050", "l5050"} {
		dest := filepath.Join(out, "client", "maps", name)
		if _, err := os.Stat(dest); err != nil {
			t.Errorf("Stat client %q: %v", dest, err)
		}
	}
}

// TestPackServerMaps_ServerBytesMatchPack pins that PackServerMaps produces
// byte-identical server m/l/n/o streams to the full Pack (it reuses the same
// encoders) and copies the CSVs — without needing a packed npc.dat, config
// artifacts, or a worldmap rebuild. This is the server-maps source the
// runtime GameMap reads; tests use it to restore a loose server/maps/ layout
// from a Content tree whose reference cache stores maps in a .cache zip.
func TestPackServerMaps_ServerBytesMatchPack(t *testing.T) {
	tmp := t.TempDir()
	src := filepath.Join(tmp, "src")
	mapsDir := filepath.Join(src, "maps")
	if err := os.MkdirAll(mapsDir, 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	body := strings.Join([]string{
		"==== MAP ====",
		"0 5 7: h10 o2 u3",
		"==== LOC ====",
		"0 5 7: 100",
		"==== NPC ====",
		"0 5 7: 42",
		"==== OBJ ====",
		"0 5 7: 99 10",
	}, "\n")
	if err := os.WriteFile(filepath.Join(mapsDir, "m5050.jm2"), []byte(body), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	if err := os.WriteFile(filepath.Join(mapsDir, "multiway.csv"), []byte("0_46_61_40_8\n"), 0o644); err != nil {
		t.Fatalf("WriteFile multiway: %v", err)
	}

	// Full Pack reference output (package TestMain stubs the worldmap seam).
	refOut := filepath.Join(tmp, "ref")
	if err := Pack(src, refOut, Checks{}); err != nil {
		t.Fatalf("Pack: %v", err)
	}

	out := filepath.Join(tmp, "out")
	if err := PackServerMaps(src, out); err != nil {
		t.Fatalf("PackServerMaps: %v", err)
	}

	for _, name := range []string{"m5050", "l5050", "n5050", "o5050", "multiway.csv"} {
		want, err := os.ReadFile(filepath.Join(refOut, "server", "maps", name))
		if err != nil {
			t.Fatalf("read ref %q: %v", name, err)
		}
		got, err := os.ReadFile(filepath.Join(out, "server", "maps", name))
		if err != nil {
			t.Errorf("read PackServerMaps %q: %v", name, err)
			continue
		}
		if !bytes.Equal(got, want) {
			t.Errorf("server stream %q differs from Pack output (len got=%d want=%d)", name, len(got), len(want))
		}
	}
}

// TestPackServerMaps_MissingMapsDirNoOp pins the no-op when <srcDir>/maps
// doesn't exist.
func TestPackServerMaps_MissingMapsDirNoOp(t *testing.T) {
	tmp := t.TempDir()
	if err := PackServerMaps(filepath.Join(tmp, "src"), filepath.Join(tmp, "out")); err != nil {
		t.Errorf("PackServerMaps: %v, want nil", err)
	}
}

// TestPack_MissingMapsDirNoOp pins the freshness-gated no-op when
// <srcDir>/maps doesn't exist.
func TestPack_MissingMapsDirNoOp(t *testing.T) {
	tmp := t.TempDir()
	if err := Pack(filepath.Join(tmp, "src"), filepath.Join(tmp, "out"), Checks{}); err != nil {
		t.Errorf("Pack: %v, want nil", err)
	}
}

// TestPack_CopiesMultiwayAndFree2play pins that the multiway.csv /
// free2play.csv source files are copied verbatim into <out>/server/maps/,
// where the runtime GameMap (gamemap.Init → loadCsvMap) reads them. Without
// the copy the runtime maps stay empty and multi-combat + F2P gating are dead.
func TestPack_CopiesMultiwayAndFree2play(t *testing.T) {
	tmp := t.TempDir()
	src := filepath.Join(tmp, "src")
	mapsDir := filepath.Join(src, "maps")
	if err := os.MkdirAll(mapsDir, 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	multiBody := "// header\n0_46_61_40_8\n"
	if err := os.WriteFile(filepath.Join(mapsDir, "multiway.csv"), []byte(multiBody), 0o644); err != nil {
		t.Fatalf("WriteFile multiway: %v", err)
	}
	if err := os.WriteFile(filepath.Join(mapsDir, "free2play.csv"), []byte("0_47_47_32_32\n"), 0o644); err != nil {
		t.Fatalf("WriteFile free2play: %v", err)
	}

	out := filepath.Join(tmp, "out")
	if err := Pack(src, out, Checks{}); err != nil {
		t.Fatalf("Pack: %v", err)
	}

	got, err := os.ReadFile(filepath.Join(out, "server", "maps", "multiway.csv"))
	if err != nil {
		t.Fatalf("read copied multiway.csv: %v", err)
	}
	if string(got) != multiBody {
		t.Errorf("copied multiway.csv = %q, want %q", got, multiBody)
	}
	if _, err := os.Stat(filepath.Join(out, "server", "maps", "free2play.csv")); err != nil {
		t.Errorf("free2play.csv not copied: %v", err)
	}
}

// TestPack_ClientFilesAreBzip2: the client's land and scenery are the server's
// in bzip2, without the signature and with the length in front. TS packMaps,
// tools/pack/map/Maps.ts @ba0a2ae0.
func TestPack_ClientFilesAreBzip2(t *testing.T) {
	src, out := t.TempDir(), t.TempDir()
	writeFile(t, filepath.Join(src, "maps", "m5050.jm2"), strings.Join([]string{
		"==== MAP ====", "0 5 7: h10 o2 u3",
		"==== LOC ====", "0 5 7: 100",
	}, "\n"))
	if err := Pack(src, out, Checks{}); err != nil {
		t.Fatalf("Pack: %v", err)
	}

	for _, name := range []string{"m5050", "l5050"} {
		server, err := os.ReadFile(filepath.Join(out, "server", "maps", name))
		if err != nil {
			t.Fatal(err)
		}
		client, err := os.ReadFile(filepath.Join(out, "client", "maps", name))
		if err != nil {
			t.Fatal(err)
		}
		if n := binary.BigEndian.Uint32(client); int(n) != len(server) {
			t.Errorf("%s: length %d in front, want %d", name, n, len(server))
		}
		got, err := io.ReadAll(bzip2.NewReader(io.MultiReader(strings.NewReader("BZh1"), bytes.NewReader(client[4:]))))
		if err != nil {
			t.Errorf("%s: %v", name, err)
		}
		if !bytes.Equal(got, server) {
			t.Errorf("%s: the client has %d bytes, unlike the server's %d", name, len(got), len(server))
		}
	}
}

// TestPack_NpcObjSourceOrder: npcs and objs are written in the order their tile
// first appears in the source, as the JS Map has them that TS fills (packNpc
// and packObj, tools/pack/map/Maps.ts @ba0a2ae0). A tile that appears again
// later joins its first entry.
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
	writeFile(t, filepath.Join(mapsDir, "m5050.jm2"), strings.Join([]string{
		"==== NPC ====",
		"1 5 7: 42",
		"0 3 4: 7",
		"1 5 7: 43",
		"==== OBJ ====",
		"2 10 5: 99 3",
		"0 1 2: 11 1",
	}, "\n"))

	out := filepath.Join(tmp, "out")
	if err := Pack(src, out, Checks{}); err != nil {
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

// writeFile creates parent directories and writes content to path.
func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("MkdirAll %q: %v", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("WriteFile %q: %v", path, err)
	}
}
