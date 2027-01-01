package audio

import (
	"bytes"
	"maps"
	"os"
	"path/filepath"
	"testing"

	"github.com/zsrv/goscape/pkg/io/jagfile"
	"github.com/zsrv/goscape/pkg/midi"
	"github.com/zsrv/goscape/pkg/pack"
)

func writeFiles(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, content := range files {
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// unpacked reads the packed songs and jingles back, by "<directory>/<file>".
func unpacked(t *testing.T, outDir string) map[string]string {
	t.Helper()
	got := map[string]string{}
	for _, dir := range []string{"jingles", "songs"} {
		entries, err := os.ReadDir(filepath.Join(outDir, "client", dir))
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range entries {
			packed, err := os.ReadFile(filepath.Join(outDir, "client", dir, e.Name()))
			if err != nil {
				t.Fatal(err)
			}
			if n := int(packed[2])<<8 | int(packed[3]); packed[0] != 0 || packed[1] != 0 || n == 0 {
				t.Errorf("%s/%s starts with % x, want the length of the .mid file", dir, e.Name(), packed[:4])
			}
			data, err := jagfile.BZip2Decompress(packed, 0, true, true)
			if err != nil {
				t.Fatal(err)
			}
			got[dir+"/"+e.Name()] = string(data)
		}
	}
	return got
}

// TestPackMidi follows the client's music through three packs (TS packMidi,
// tools/pack/media/Midi.ts @ba0a2ae0): every .mid file is packed under its own
// name, one that changed is packed again, and one that is gone is removed.
func TestPackMidi(t *testing.T) {
	src, out := t.TempDir(), t.TempDir()
	writeFiles(t, src, map[string]string{
		"songs/scape main.mid":      "MThd one",
		"songs/readme.txt":          "not a song",
		"songs/dark2.mid":           "MThd two",
		"jingles/advance magic.mid": "MThd three",
		"pack/midi.pack":            "0=scape main\n1=dark2\n",
	})
	pack.ClearFsCache()
	if err := PackMidi(src, out); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"songs/scape main.mid":      "MThd one",
		"songs/dark2.mid":           "MThd two",
		"jingles/advance magic.mid": "MThd three",
	}
	if got := unpacked(t, out); !maps.Equal(got, want) {
		t.Errorf("packed %q, want %q", got, want)
	}

	if err := os.RemoveAll(filepath.Join(src, "jingles")); err != nil {
		t.Fatal(err)
	}
	delete(want, "jingles/advance magic.mid")
	out = t.TempDir()
	pack.ClearFsCache()
	if err := PackMidi(src, out); err != nil {
		t.Fatalf("a content tree without jingles: %v", err)
	}
	if got := unpacked(t, out); !maps.Equal(got, want) {
		t.Errorf("without jingles: packed %q, want %q", got, want)
	}
}

// TestPackMidi_TrackList: the world finds the tracks' names in the packed
// cache, so the content's list goes there as it is, if there is one.
func TestPackMidi_TrackList(t *testing.T) {
	src, out := t.TempDir(), t.TempDir()
	list := "0=scape main\n1=dark2\n"
	writeFiles(t, src, map[string]string{"pack/midi.pack": list})
	pack.ClearFsCache()
	if err := PackMidi(src, out); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(out, filepath.FromSlash(midi.PackFileName))
	if got, err := os.ReadFile(path); err != nil || !bytes.Equal(got, []byte(list)) {
		t.Errorf("packed list %q (%v), want %q", got, err, list)
	}
	if err := os.Remove(filepath.Join(src, "pack", "midi.pack")); err != nil {
		t.Fatal(err)
	}
	out = t.TempDir()
	pack.ClearFsCache()
	if err := PackMidi(src, out); err != nil {
		t.Errorf("a content tree without a list: %v", err)
	}
}
