package main

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zsrv/goscape/pkg/pack"
	"github.com/zsrv/goscape/pkg/packall"
)

// seedWordencRaw creates a synthetic wordenc blob at <rawDir>/wordenc.
// wordenc.Pack reads the blob as opaque bytes; any non-empty content works
// for tests that do not validate wordenc content.
func seedWordencRaw(t *testing.T, rawDir string) {
	t.Helper()
	if err := os.MkdirAll(rawDir, 0o755); err != nil {
		t.Fatalf("MkdirAll rawDir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(rawDir, "wordenc"), []byte{0x01, 0x02, 0x03, 0x04}, 0o644); err != nil {
		t.Fatalf("WriteFile wordenc: %v", err)
	}
}

// TestRunCompile_HappyPath_Check seeds the same minimal fixture pack
// uses (via the seedMinimalPackFixture helper in cmd_pack_test.go),
// then compiles helper.rs2 in --check mode. Expects exit 0 and
// "compile succeeded" in the captured stderr (logger output).
func TestRunCompile_HappyPath_Check(t *testing.T) {
	dir := t.TempDir()
	seedMinimalPackFixture(t, dir)
	// Deviation: LoadCompilerSymbols reads .dat files under
	// <datapack-dir>/server/, which the source-only fixture does not
	// create. Pack first so the cache exists; --datapack-dir then
	// points to a real packed dir.
	rawDir := filepath.Join(dir, "raw")
	seedWordencRaw(t, rawDir)
	seedWorldmapJagStub(t, dir) // 254: keep the packMaps worldmap gate closed
	if err := packall.PackAll(dir, dir, dir, rawDir, pack.NoVerify()); err != nil {
		t.Fatalf("PackAll seed: %v", err)
	}

	var stderr bytes.Buffer
	code := runCompile([]string{
		"--src-dir", dir,
		"--datapack-dir", dir,
		"--check",
		filepath.Join(dir, "scripts", "helper.rs2"),
	}, io.Discard, &stderr)

	if code != 0 {
		t.Fatalf("runCompile returned %d, want 0; stderr=%q", code, stderr.String())
	}
	if !strings.Contains(stderr.String(), "compile succeeded") {
		t.Errorf("stderr %q missing success log", stderr.String())
	}
}

// TestRunCompile_SourceError seeds the minimal fixture but replaces
// helper.rs2 with an invalid source. Expects exit 1.
func TestRunCompile_SourceError(t *testing.T) {
	dir := t.TempDir()
	seedMinimalPackFixture(t, dir)
	rawDir := filepath.Join(dir, "raw")
	seedWordencRaw(t, rawDir)
	seedWorldmapJagStub(t, dir) // 254: keep the packMaps worldmap gate closed
	if err := packall.PackAll(dir, dir, dir, rawDir, pack.NoVerify()); err != nil {
		t.Fatalf("PackAll seed: %v", err)
	}
	// Overwrite helper.rs2 with a clearly-broken source (unknown
	// command "not_a_command").
	writeFile(t, filepath.Join(dir, "scripts", "helper.rs2"),
		"[proc,helper]\nnot_a_command;\n")

	var stderr bytes.Buffer
	code := runCompile([]string{
		"--src-dir", dir,
		"--datapack-dir", dir,
		"--check",
		filepath.Join(dir, "scripts", "helper.rs2"),
	}, io.Discard, &stderr)

	if code != 1 {
		t.Fatalf("runCompile returned %d, want 1; stderr=%q", code, stderr.String())
	}
}

// TestRunCompile_TooManyPaths expects exit 2 for more than one positional
// argument. With none the tree's scripts directory is compiled (this test
// used to be TestRunCompile_MissingPath, when a path was mandatory; see
// TestRunCompile_SameOutputAsThePack).
func TestRunCompile_TooManyPaths(t *testing.T) {
	var stderr bytes.Buffer
	code := runCompile([]string{
		"--src-dir", "irrelevant", "a.rs2", "b.rs2",
	}, io.Discard, &stderr)
	if code != 2 {
		t.Fatalf("runCompile returned %d, want 2", code)
	}
	if !strings.Contains(stderr.String(), "at most one source path") {
		t.Errorf("stderr %q missing too-many-paths diagnostic", stderr.String())
	}
}
