package compiler

import (
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
)

// TestReferenceContent_ScriptsButForTheSourcePath: goscape compiles the whole
// reference content to the scripts the reference pack holds
// (<engine>/data/pack/server/script.dat, written by the bundled compiler when
// the content was packed): the same number, each with the same bytes — but
// for the source path, which in the reference's is goscape's with one
// directory in front (BinaryScriptWriter.SourceRoots). Needs
// GOSCAPE_REF225_DIR (the reference `engine` directory).
func TestReferenceContent_ScriptsButForTheSourcePath(t *testing.T) {
	ref := os.Getenv("GOSCAPE_REF225_DIR")
	if ref == "" {
		t.Skip("GOSCAPE_REF225_DIR not set")
	}
	out := t.TempDir()
	if err := RunServerCompiler(filepath.Join(ref, "..", "content"), out, filepath.Join(ref, "data", "pack")); err != nil {
		t.Fatal(err)
	}
	scripts := func(dir string) (header []byte, list [][]byte) {
		dat, err := os.ReadFile(filepath.Join(dir, "script.dat"))
		if err != nil {
			t.Fatal(err)
		}
		idx, err := os.ReadFile(filepath.Join(dir, "script.idx"))
		if err != nil {
			t.Fatal(err)
		}
		n, pos := int(binary.BigEndian.Uint32(dat)), 8
		if len(idx) != 4+4*n || !bytes.Equal(idx[:4], dat[:4]) {
			t.Fatalf("%s: script.idx is %d bytes for %d entries", dir, len(idx), n)
		}
		for i := range n {
			size := int(binary.BigEndian.Uint32(idx[4+4*i:]))
			list = append(list, dat[pos:pos+size])
			pos += size
		}
		if pos != len(dat) {
			t.Fatalf("%s: script.dat is %d bytes, its entries end at %d", dir, len(dat), pos)
		}
		return dat[:8], list
	}
	wantHeader, want := scripts(filepath.Join(ref, "data", "pack", "server"))
	gotHeader, got := scripts(filepath.Join(out, "server"))
	if !bytes.Equal(gotHeader, wantHeader) || len(got) != len(want) {
		t.Fatalf("header %x and %d entries, the reference pack: %x and %d", gotHeader, len(got), wantHeader, len(want))
	}
	// name NUL path NUL rest
	split := func(b []byte) (name, path, rest []byte) {
		i := bytes.IndexByte(b, 0)
		j := i + 1 + bytes.IndexByte(b[i+1:], 0)
		return b[:i], b[i+1 : j], b[j:]
	}
	prefix, differ := "", 0
	for i := range want {
		if len(want[i]) == 0 && len(got[i]) == 0 {
			continue
		}
		wantName, wantPath, wantRest := split(want[i])
		gotName, gotPath, gotRest := split(got[i])
		if !bytes.Equal(gotName, wantName) || !bytes.Equal(gotRest, wantRest) {
			if differ++; differ <= 5 {
				t.Errorf("script %d %s: bytes differ beyond the source path", i, wantName)
			}
			continue
		}
		if !bytes.HasSuffix(wantPath, gotPath) {
			t.Errorf("script %d %s: source path %q, the reference's %q does not end in it", i, wantName, gotPath, wantPath)
			continue
		}
		p := string(wantPath[:len(wantPath)-len(gotPath)])
		if prefix == "" {
			prefix = p
		} else if p != prefix {
			t.Errorf("script %d %s: the reference's path has %q in front, others %q", i, wantName, p, prefix)
		}
	}
	if differ > 0 {
		t.Errorf("%d of %d scripts differ beyond the source path", differ, len(want))
	}
	if filepath.Base(prefix) != "scripts" {
		t.Errorf("what the reference has in front of a source path is %q, want its scripts directory", prefix)
	}
}
