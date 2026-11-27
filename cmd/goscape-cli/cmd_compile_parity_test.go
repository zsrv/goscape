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
//
// labelarg.rs2 is a script only the pack's feature set compiles: a label
// that needs active_player is handed, as an argument, to a proc called from
// a trigger that has no player. The @lostcityrs/runescript 0.9.4 this pin
// bundles does not follow a label argument when it checks pointers — RUN
// through tools/pack/Compiler.ts on this very source: exit 0, three scripts
// — and the pack's compile step matches it (compiler.ServerFeatures).
// `goscape-cli compile` ran the stricter checker of later runescript
// versions and failed with "Attempt to access uninitialized pointer
// active_player".
func seedCompileParityTree(t *testing.T, dir string) {
	t.Helper()
	seedMinimalPackFixture(t, dir)
	writeFile(t, filepath.Join(dir, "scripts", "second.rs2"), "[proc,second](int $n)(int)\nreturn(calc($n + 1));\n")
	writeFile(t, filepath.Join(dir, "scripts", "sub", "third.rs2"), "[proc,third]()(int)\n~helper;\nreturn(~second(41));\n")
	writeFile(t, filepath.Join(dir, "scripts", "engine.rs2"), "[command,jump](label $label)\n\n[command,mes](string $text)\n")
	writeFile(t, filepath.Join(dir, "scripts", "labelarg.rs2"),
		"[ai_timer,_]\n~consumer(lab);\n\n[label,lab]\nmes(\"x\");\n\n[proc,consumer](label $l)\njump($l);\n")
}

// packedScripts packs a fresh copy of the tree and returns the script.dat and
// script.idx the pack's compile step wrote.
func packedScripts(t *testing.T) (dat, idx []byte) {
	t.Helper()
	dir := t.TempDir()
	seedCompileParityTree(t, dir)
	out := filepath.Join(dir, "out")
	pack.ClearFsCache()
	if err := packall.PackAll(dir, out, out, pack.NoVerify()); err != nil {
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
			pack.ClearFsCache()
			if err := packall.PackAll(dir, data, data, pack.NoVerify()); err != nil {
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
			// The index was brought up to date the way the pack does it (and
			// as TS packAll's regenScriptPack leaves it, RUN on this tree).
			if got, err := os.ReadFile(filepath.Join(dir, "pack", "script.pack")); err != nil || string(got) != "0=[proc,helper]\n1=[ai_timer,_]\n2=[label,lab]\n3=[proc,consumer]\n4=[proc,second]\n5=[proc,third]\n" {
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
	pack.ClearFsCache()
	if err := packall.PackAll(dir, data, data, pack.NoVerify()); err != nil {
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
	pack.ClearFsCache()
	if err := packall.PackAll(dir, data, data, pack.NoVerify()); err != nil {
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

// TestRunCompile_Ref225ContentCompiles: `compile --check` over the content
// tree Engine-TS pins at this revision reports nothing, as the pinned TS
// compiler does (RUN: tools/pack/Compiler.ts under bun, exit 0, 8032
// scripts). Without the pack's feature set it stopped on two pointer errors
// (legends_guard.rs2, auto_cast.rs2) that only the checker of later
// runescript versions raises.
//
// Reference-gated: GOSCAPE_REF225_DIR names the engine directory, with the
// content checkout beside it and its packed cache under data/pack. Nothing is
// written to either.
func TestRunCompile_Ref225ContentCompiles(t *testing.T) {
	ref := os.Getenv("GOSCAPE_REF225_DIR")
	if ref == "" {
		t.Skip("GOSCAPE_REF225_DIR not set")
	}
	content := filepath.Join(filepath.Dir(filepath.Clean(ref)), "content")
	if _, err := os.Stat(filepath.Join(content, "scripts")); err != nil {
		t.Skipf("reference content unavailable: %v", err)
	}
	pack.ClearFsCache()
	var stderr bytes.Buffer
	args := []string{"--check", "--log.level", "error", "--src-dir", content, "--datapack-dir", filepath.Join(ref, "data", "pack")}
	if code := runCompile(args, io.Discard, &stderr); code != 0 {
		t.Fatalf("runCompile returned %d; stderr=%s", code, stderr.String())
	}
}
