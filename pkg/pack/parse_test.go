package pack

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestLoadFileMissing(t *testing.T) {
	got := LoadFile("/nonexistent/file.txt")
	if got != nil {
		t.Fatalf("expected nil, got %v", got)
	}
}

func TestLoadFileFullStripsSingleLineComment(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "f.rs2")
	if err := os.WriteFile(p, []byte("foo  // trailing\nbar"), 0o644); err != nil {
		t.Fatal(err)
	}
	ClearFsCache()
	lines, err := LoadFileFull(p)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"foo", "bar"}
	if !slices.Equal(lines, want) {
		t.Fatalf("got %q, want %q", lines, want)
	}
}

func TestLoadFileFullStripsSameLineMultiComment(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "f.rs2")
	if err := os.WriteFile(p, []byte("a/* in */b"), 0o644); err != nil {
		t.Fatal(err)
	}
	ClearFsCache()
	lines, err := LoadFileFull(p)
	if err != nil {
		t.Fatal(err)
	}
	// TS substring(0,1)+substring(idx+2) = "a" + "b" = "ab"
	want := []string{"ab"}
	if !slices.Equal(lines, want) {
		t.Fatalf("got %q, want %q", lines, want)
	}
}

func TestLoadFileFullStripsMultiLineComment(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "f.rs2")
	if err := os.WriteFile(p, []byte("first\n/* multi\nline */\nlast"), 0o644); err != nil {
		t.Fatal(err)
	}
	ClearFsCache()
	lines, err := LoadFileFull(p)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"first", "last"}
	if !slices.Equal(lines, want) {
		t.Fatalf("got %q, want %q", lines, want)
	}
}

func TestLoadFileFullTSQuirkDoubleStarOnOneLine(t *testing.T) {
	// TS-parity pin per spec §3.6: the outer block strips ONLY the
	// first /* */ pair; a trailing */ literal survives in the output
	// WITH its leading space (TS does no post-substring trim).
	//
	// Input:  "/* /* */ */"  (11 chars; first "*/" at idx 6)
	// TS:     line.substring(0,0) + line.substring(8) = "" + " */"
	// Result pushed verbatim: " */"
	dir := t.TempDir()
	p := filepath.Join(dir, "f.rs2")
	if err := os.WriteFile(p, []byte("/* /* */ */"), 0o644); err != nil {
		t.Fatal(err)
	}
	ClearFsCache()
	lines, err := LoadFileFull(p)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{" */"}
	if !slices.Equal(lines, want) {
		t.Fatalf("got %q, want %q", lines, want)
	}
}

func TestLoadFileFullUnclosedCommentErrors(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "f.rs2")
	if err := os.WriteFile(p, []byte("ok\n/* never closes\nstill open"), 0o644); err != nil {
		t.Fatal(err)
	}
	ClearFsCache()
	_, err := LoadFileFull(p)
	if err == nil {
		t.Fatal("expected error")
	}
	if !strings.Contains(err.Error(), "unclosed multi-line comment") {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.Contains(err.Error(), "line 2") {
		t.Fatalf("expected error to name line 2, got: %v", err)
	}
}

func TestReadConfigsAggregatesAcrossFiles(t *testing.T) {
	dir := t.TempDir()
	scripts := filepath.Join(dir, "scripts")
	if err := os.MkdirAll(scripts, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(scripts, "a.obj"),
		[]byte("[coins]\nmodel=coins_obj\n[bronze_dagger]\nmodel=bd"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(scripts, "b.obj"),
		[]byte("[oak_log]\nmodel=ol"), 0o644); err != nil {
		t.Fatal(err)
	}
	ClearFsCache()
	cfg, err := ReadConfigs(dir, ".obj")
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg) != 3 {
		t.Fatalf("got %d configs, want 3: %v", len(cfg), cfg)
	}
	if !slices.Equal(cfg["coins"], []string{"model=coins_obj"}) {
		t.Fatalf("coins=%v", cfg["coins"])
	}
}

func TestReadConfigsDuplicateErrors(t *testing.T) {
	dir := t.TempDir()
	scripts := filepath.Join(dir, "scripts")
	if err := os.MkdirAll(scripts, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(scripts, "dup.obj"),
		[]byte("[coins]\nmodel=a\n[coins]\nmodel=b"), 0o644); err != nil {
		t.Fatal(err)
	}
	ClearFsCache()
	_, err := ReadConfigs(dir, ".obj")
	if err == nil {
		t.Fatal("expected duplicate error")
	}
	if !strings.Contains(err.Error(), "duplicate config") || !strings.Contains(err.Error(), "coins") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestLoadDirExtFullPropagatesUnclosedCommentError(t *testing.T) {
	dir := t.TempDir()
	scripts := filepath.Join(dir, "scripts")
	if err := os.MkdirAll(scripts, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(scripts, "bad.obj"),
		[]byte("[ok]\n/* never closes\nstill open"), 0o644); err != nil {
		t.Fatal(err)
	}
	ClearFsCache()
	err := LoadDirExtFull(scripts, ".obj", func(_ []string, _ string) {
		t.Fatal("callback should not run after error")
	})
	if err == nil {
		t.Fatal("expected error")
	}
	if !strings.Contains(err.Error(), "unclosed multi-line comment") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestListFilesExtFiltersByExtension(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"a.obj", "b.npc", "c.obj", "d.txt"} {
		if err := os.WriteFile(filepath.Join(dir, name), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	ClearFsCache()
	got := ListFilesExt(dir, ".obj")
	want := []string{dir + "/a.obj", dir + "/c.obj"}
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

// TestLoadFile_LineSplit pins loadFile at the rev-274 pin (Parse.ts:7-13 @
// 2e3bcf43): fs.readFileSync(path, 'utf8').split(/\r?\n/). Only \n and \r\n separate
// lines; a \r anywhere else is line content. (The rev-244 pin stripped
// every \r first, and this test used to pin that: "x\ry\nz" → ["xy","z"].)
func TestLoadFile_LineSplit(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "cr.txt")
	if err := os.WriteFile(p, []byte("x\ry\r\nz\n\rw\r"), 0o644); err != nil {
		t.Fatal(err)
	}
	ClearFsCache()
	got := LoadFile(p)
	want := []string{"x\ry", "z", "\rw\r"}
	if !slices.Equal(got, want) {
		t.Fatalf("LoadFile = %q, want %q", got, want)
	}
}

// TestSplitLinesReadline pins the node:readline line split that drives
// readConfigs (PackShared.ts:147): a lone \r, U+2028 and U+2029 end a line
// as \n and \r\n do, and a trailing terminator adds no empty last line.
// Expectation produced with readline.createInterface under Node 24.
func TestSplitLinesReadline(t *testing.T) {
	got := splitLinesReadline("a=1\rb=2\r\nc=3\u2028d=4\n\re=5\u0085f=6")
	want := []string{"a=1", "b=2", "c=3", "d=4", "", "e=5\u0085f=6"}
	if !slices.Equal(got, want) {
		t.Fatalf("got %q, want %q", got, want)
	}
	for in, want := range map[string][]string{
		"":         {},
		"a":        {"a"},
		"a\n":      {"a"},
		"a\n\n":    {"a", ""},
		"a\r\n\rb": {"a", "", "b"},
	} {
		if got := splitLinesReadline(in); !slices.Equal(got, want) {
			t.Errorf("splitLinesReadline(%q) = %q, want %q", in, got, want)
		}
	}
}

// TestDecodeASCII pins Node's 'ascii' decoding (bit 7 cleared per byte),
// which NameMap.ts passes for .if, .order, .pack and .constant files.
func TestDecodeASCII(t *testing.T) {
	if got, want := decodeASCII([]byte("caf\xc3\xa9=\x80\xff")), "cafC)=\x00\x7f"; got != want {
		t.Fatalf("decodeASCII = %q, want %q", got, want)
	}
}
