package maps

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zsrv/goscape/pkg/io/packet"
	"github.com/zsrv/goscape/pkg/pack"
)

func mapSource(t *testing.T, lines ...string) string {
	t.Helper()
	src := filepath.Join(t.TempDir(), "src")
	writeFile244(t, filepath.Join(src, "maps", "m50_50.jm2"), strings.Join(lines, "\n"))
	return src
}

// TestPack_InvalidIDs: a map with an npc, a loc or an obj of an id no config
// can have is not packed (TS map/Maps.ts packMaps @fba2f4a3).
func TestPack_InvalidIDs(t *testing.T) {
	tables := Checks{Loc: &pack.PackFile{Max: 3}, Npc: &pack.PackFile{Max: 4}, Obj: &pack.PackFile{Max: 5}}
	for _, tt := range []struct {
		name, loc, npc, obj string
		want                string
	}{
		{"all known", "2 10", "3", "4 1", ""},
		{"loc", "3 10", "3", "4 1", "Invalid loc id 3"},
		{"npc", "2 10", "4", "4 1", "Invalid npc id 4"},
		{"obj", "2 10", "3", "5 1", "Invalid obj id 5"},
		{"below zero", "2 10", "-1", "4 1", "Invalid npc id -1"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			src := mapSource(t, "==== LOC ====", "0 5 7: "+tt.loc, "==== NPC ====", "0 5 7: "+tt.npc, "==== OBJ ====", "0 5 7: "+tt.obj)
			out := t.TempDir()
			err := Pack(src, out, nil, nil, tables)
			if tt.want == "" {
				if err != nil {
					t.Fatalf("Pack: %v", err)
				}
				return
			}
			if want := tt.want + " in " + filepath.ToSlash(filepath.Join(src, "maps", "m50_50.jm2")); err == nil || err.Error() != want {
				t.Fatalf("Pack: %v, want %q", err, want)
			}
			if _, err := os.Stat(filepath.Join(out, "server", "maps", "n50_50")); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("the map was packed all the same: %v", err)
			}
			if err := Pack(src, out, nil, nil, Checks{}); err != nil {
				t.Errorf("without the tables: %v", err)
			}
		})
	}
}

// TestPack_MapChecksums: with build verification on, the land and the scenery
// of the maps are the original's (TS map/Maps.ts packMaps @fba2f4a3).
func TestPack_MapChecksums(t *testing.T) {
	src := mapSource(t, "==== MAP ====", "0 5 7: h10 o2 u3", "==== LOC ====", "0 5 7: 2 10", "==== NPC ====", "0 5 7: 3")
	out := t.TempDir()
	if err := Pack(src, out, nil, nil, Checks{}); err != nil {
		t.Fatal(err)
	}
	sum := func(name string) int32 {
		data, err := os.ReadFile(filepath.Join(out, "server", "maps", name))
		if err != nil {
			t.Fatal(err)
		}
		return int32(packet.GetCRC(data, 0, len(data)))
	}
	land, locs := sum("m50_50"), sum("l50_50")

	for _, tt := range []struct {
		name, file string
		want       string // in the error, "" for none
		verify     bool   // the error is one build verification off avoids
	}{
		{"right", fmt.Sprintf("m50_50=%d\r\nl50_50=%d\r\n", land, locs), "", false},
		{"no such square", "m1_1=5\n", "", false},
		{"land", fmt.Sprintf("m50_50=%d\nl50_50=%d\n", land+1, locs), "Maps do not match the original cache: m50_50\n", true},
		{"both", fmt.Sprintf("m50_50=%d\nl50_50=%d", land+1, locs-1), "original cache: m50_50, l50_50\n", true},
		{"not a number", "m50_50=x\n", "not a map's checksum", false},
		{"not a square", "../../n50_50=1\n", "not a map's checksum", false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			raw := t.TempDir()
			writeFile244(t, filepath.Join(raw, "maps.crc"), tt.file)
			err := Pack(src, out, nil, nil, ChecksFor(&pack.Registry{}, raw, pack.DefaultVerify()))
			if tt.want == "" {
				if err != nil {
					t.Fatalf("Pack: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.want) || errors.Is(err, pack.ErrVerify) != tt.verify {
				t.Errorf("Pack: %v (a verify error: %v), want %q", err, errors.Is(err, pack.ErrVerify), tt.want)
			}
			if err := Pack(src, out, nil, nil, ChecksFor(&pack.Registry{}, raw, pack.NoVerify())); err != nil {
				t.Errorf("with verification off: %v", err)
			}
		})
	}

	if err := Pack(src, out, nil, nil, ChecksFor(&pack.Registry{}, t.TempDir(), pack.DefaultVerify())); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("without a maps.crc: %v", err)
	}
}
