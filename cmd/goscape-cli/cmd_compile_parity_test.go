package main

import (
	"bytes"
	"encoding/binary"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/zsrv/goscape/pkg/pack"
	"github.com/zsrv/goscape/pkg/packall"
)

// seedCompileParityTree is the minimal pack fixture plus two scripts the
// script index does not list yet, one of them in a sub-directory and calling
// the other two: the pack gives them ids before it compiles.
func seedCompileParityTree(t *testing.T, dir string) {
	t.Helper()
	seedMinimalPackFixture(t, dir)
	writeFile(t, filepath.Join(dir, "scripts", "second.rs2"), "[proc,second](int $n)(int)\nreturn(calc($n + 1));\n")
	writeFile(t, filepath.Join(dir, "scripts", "sub", "third.rs2"), "[proc,third]()(int)\n~helper;\nreturn(~second(41));\n")
}

// packedScripts packs a fresh copy of the tree and returns the script.dat and
// script.idx the pack's compile step wrote.
func packedScripts(t *testing.T) (dat, idx []byte) {
	t.Helper()
	dir := t.TempDir()
	seedCompileParityTree(t, dir)
	out := filepath.Join(dir, "out")
	rawDir := filepath.Join(dir, "raw")
	seedWordencRaw(t, rawDir)
	pack.ClearFsCache()
	if err := packall.PackAll(dir, out, out, rawDir, pack.NoVerify()); err != nil {
		t.Fatalf("PackAll: %v", err)
	}
	return readScripts(t, out)
}

func readScripts(t *testing.T, out string) (dat, idx []byte) {
	t.Helper()
	dat, err := os.ReadFile(filepath.Join(out, "server", "script.dat"))
	if err != nil {
		t.Fatal(err)
	}
	idx, err = os.ReadFile(filepath.Join(out, "server", "script.idx"))
	if err != nil {
		t.Fatal(err)
	}
	return dat, idx
}

// TestRunCompile_SameOutputAsThePack: `goscape-cli compile` on a tree writes
// the script.dat / script.idx that `goscape-cli pack` writes for it. The two
// run the same compiler over the same symbols; what used to differ was what
// surrounded it — which directory was walked and recorded, and whether the
// script index had been brought up to date first.
func TestRunCompile_SameOutputAsThePack(t *testing.T) {
	wantDat, wantIdx := packedScripts(t)

	for _, tc := range []struct {
		name string
		args func(dir string) []string // after the common flags
	}{
		{"no path given", func(dir string) []string { return nil }},
		{"the scripts directory", func(dir string) []string { return []string{filepath.Join(dir, "scripts")} }},
		{"the content root", func(dir string) []string { return []string{dir} }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// A second copy of the tree, packed for its config data only and
			// with its script index put back to what the fixture ships, so
			// the compile sees the tree as the pack first saw it.
			dir := t.TempDir()
			seedCompileParityTree(t, dir)
			data := filepath.Join(dir, "data")
			rawDir := filepath.Join(dir, "raw")
			seedWordencRaw(t, rawDir)
			pack.ClearFsCache()
			if err := packall.PackAll(dir, data, data, rawDir, pack.NoVerify()); err != nil {
				t.Fatalf("PackAll: %v", err)
			}
			writeFile(t, filepath.Join(dir, "pack", "script.pack"), "0=[proc,helper]\n")
			pack.ClearFsCache()

			out := filepath.Join(dir, "compiled")
			var stderr bytes.Buffer
			args := append([]string{"--src-dir", dir, "--datapack-dir", data, "--out-dir", out}, tc.args(dir)...)
			if code := runCompile(args, io.Discard, &stderr); code != 0 {
				t.Fatalf("runCompile returned %d; stderr=%s", code, stderr.String())
			}
			gotDat, gotIdx := readScripts(t, out)
			if !bytes.Equal(gotDat, wantDat) {
				t.Errorf("script.dat differs from the pack's (%d bytes, pack %d)\n got  %q\n want %q", len(gotDat), len(wantDat), gotDat, wantDat)
			}
			if !bytes.Equal(gotIdx, wantIdx) {
				t.Errorf("script.idx differs from the pack's: got % x, want % x", gotIdx, wantIdx)
			}
			// The index was brought up to date the way the pack does it.
			if got, err := os.ReadFile(filepath.Join(dir, "pack", "script.pack")); err != nil || string(got) != "0=[proc,helper]\n1=[proc,second]\n2=[proc,third]\n" {
				t.Errorf("pack/script.pack = %q (%v)", got, err)
			}
		})
	}
}

// TestRunCompile_CheckWritesNothing: --check compiles for the diagnostics
// only. It leaves the script index as it found it and writes no script.dat.
func TestRunCompile_CheckWritesNothing(t *testing.T) {
	dir := t.TempDir()
	seedCompileParityTree(t, dir)
	data := filepath.Join(dir, "data")
	rawDir := filepath.Join(dir, "raw")
	seedWordencRaw(t, rawDir)
	pack.ClearFsCache()
	if err := packall.PackAll(dir, data, data, rawDir, pack.NoVerify()); err != nil {
		t.Fatalf("PackAll: %v", err)
	}
	writeFile(t, filepath.Join(dir, "pack", "script.pack"), "0=[proc,helper]\n")
	pack.ClearFsCache()

	out := filepath.Join(dir, "compiled")
	var stderr bytes.Buffer
	if code := runCompile([]string{"--src-dir", dir, "--datapack-dir", data, "--out-dir", out, "--check"}, io.Discard, &stderr); code != 0 {
		t.Fatalf("runCompile returned %d; stderr=%s", code, stderr.String())
	}
	if got, err := os.ReadFile(filepath.Join(dir, "pack", "script.pack")); err != nil || string(got) != "0=[proc,helper]\n" {
		t.Errorf("pack/script.pack = %q (%v), want it untouched", got, err)
	}
	if _, err := os.Stat(out); err == nil {
		t.Errorf("%s was created by a --check compile", out)
	}
}

// TestRunCompile_OnePathKeepsThePacksSourceName: compiling one file records
// the name the pack records for it — relative to <src-dir>/scripts — not one
// relative to the path given (which for a single file was ".").
func TestRunCompile_OnePathKeepsThePacksSourceName(t *testing.T) {
	dir := t.TempDir()
	seedCompileParityTree(t, dir)
	writeFile(t, filepath.Join(dir, "scripts", "sub", "alone.rs2"), "[proc,alone]()(int)\nreturn(7);\n")
	data := filepath.Join(dir, "data")
	rawDir := filepath.Join(dir, "raw")
	seedWordencRaw(t, rawDir)
	pack.ClearFsCache()
	if err := packall.PackAll(dir, data, data, rawDir, pack.NoVerify()); err != nil {
		t.Fatalf("PackAll: %v", err)
	}
	packedDat, packedIdx := readScripts(t, data)
	pack.ClearFsCache()

	out := filepath.Join(dir, "compiled")
	var stderr bytes.Buffer
	args := []string{"--src-dir", dir, "--datapack-dir", data, "--out-dir", out, filepath.Join(dir, "scripts", "sub", "alone.rs2")}
	if code := runCompile(args, io.Discard, &stderr); code != 0 {
		t.Fatalf("runCompile returned %d; stderr=%s", code, stderr.String())
	}
	dat, idx := readScripts(t, out)
	const header = "[proc,alone]\x00sub/alone.rs2\x00"
	got, want := scriptBlob(t, dat, idx, header), scriptBlob(t, packedDat, packedIdx, header)
	if got == nil || want == nil {
		t.Fatalf("no script starting %q: compile %v, pack %v\n compile's script.dat %q", header, got != nil, want != nil, dat)
	}
	if !bytes.Equal(got, want) {
		t.Errorf("[proc,alone] differs from the pack's:\n got  %q\n want %q", got, want)
	}
}

// scriptBlob returns the script in script.dat that starts with header, using
// the sizes in script.idx (both files: a count, then — dat — the compiler
// version and the scripts back to back, — idx — one size per id).
func scriptBlob(t *testing.T, dat, idx []byte, header string) []byte {
	t.Helper()
	pos := 8
	for i := 4; i+4 <= len(idx); i += 4 {
		size := int(binary.BigEndian.Uint32(idx[i:]))
		if pos+size > len(dat) {
			t.Fatalf("script.idx sizes run past script.dat (%d + %d > %d)", pos, size, len(dat))
		}
		if blob := dat[pos : pos+size]; bytes.HasPrefix(blob, []byte(header)) {
			return blob
		}
		pos += size
	}
	return nil
}

// TestRunCompile_CheckOfAPathOutsideTheTree: --check of a file that is not
// below <src-dir>/scripts. The script index covers the tree's scripts only,
// and a script without an id ends a compile (as in the jar); a --check must
// not fail for that — it writes no index and no script.dat — so it numbers
// the path's own headers after the tree's.
func TestRunCompile_CheckOfAPathOutsideTheTree(t *testing.T) {
	dir := t.TempDir()
	seedCompileParityTree(t, dir)
	data := filepath.Join(dir, "data")
	rawDir := filepath.Join(dir, "raw")
	seedWordencRaw(t, rawDir)
	pack.ClearFsCache()
	if err := packall.PackAll(dir, data, data, rawDir, pack.NoVerify()); err != nil {
		t.Fatalf("PackAll: %v", err)
	}
	outside := filepath.Join(t.TempDir(), "elsewhere")
	writeFile(t, filepath.Join(outside, "x.rs2"), "[proc,outside](int $x)(int)\nreturn($x);\n")
	pack.ClearFsCache()

	var stderr bytes.Buffer
	if code := runCompile([]string{"--src-dir", dir, "--datapack-dir", data, "--check", outside}, io.Discard, &stderr); code != 0 {
		t.Fatalf("runCompile returned %d; stderr=%s", code, stderr.String())
	}
}
