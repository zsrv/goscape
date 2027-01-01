package maps

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/zsrv/goscape/pkg/pack"
)

// TestMain stubs the packWorldmap seam for the whole package: the
// synthetic map trees in these unit tests carry no flo.dat / sprites /
// fonts / labels fixtures, so the real worldmap.Pack (invoked by Pack
// since 254 — TS Pack.js:383-385 @ 2e3bcf43) would fail on missing
// inputs. The wiring itself is pinned by TestPack_Worldmap below; full worldmap output parity is covered by the packall
// full-tree gate (mapview/worldmap.jag in ref289_manifest.txt).
func TestMain(m *testing.M) {
	packWorldmap = func(srcDir, outDir string) error {
		worldmapCalls++
		return nil
	}
	os.Exit(m.Run())
}

// worldmapCalls counts stubbed packWorldmap invocations.
var worldmapCalls int

// The world map is drawn after the maps, when there are any (TS Pack.js:383-385
// @ 2e3bcf43).
func TestPack_Worldmap(t *testing.T) {
	src, out := t.TempDir(), t.TempDir()
	if err := os.MkdirAll(filepath.Join(src, "maps"), 0o755); err != nil {
		t.Fatal(err)
	}
	pack.ClearFsCache()
	worldmapCalls = 0
	if err := Pack(src, out, nil, nil, Checks{}); err != nil {
		t.Fatal(err)
	}
	if worldmapCalls != 0 {
		t.Errorf("no maps: packWorldmap called %d times", worldmapCalls)
	}

	if err := os.WriteFile(filepath.Join(src, "maps", "m50_50.jm2"), []byte("==== MAP ====\n0 0 0: h1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for range 2 { // over an earlier pack too
		pack.ClearFsCache()
		worldmapCalls = 0
		if err := Pack(src, out, nil, nil, Checks{}); err != nil {
			t.Fatal(err)
		}
		if worldmapCalls != 1 {
			t.Errorf("packWorldmap called %d times, want 1", worldmapCalls)
		}
	}
}
