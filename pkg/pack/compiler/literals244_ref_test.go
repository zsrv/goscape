package compiler

import (
	"bytes"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/zsrv/goscape/pkg/pack/compiler/diagnostics"
	"github.com/zsrv/goscape/pkg/pack/compiler/runescript"
)

// The literal-typing fixture, testdata/literals244.
//
// This revision's scripts are compiled by the Kotlin RuneScriptCompiler.jar
// that Engine-TS 9aadcec4 ships (version 26), not by the TypeScript compiler
// later revisions bundle, and the two type their literals differently: the
// later compiler lets the type hint retype an integer or boolean literal and
// turns an identifier under a string hint into a string; the jar does none
// of that. The fixture is what the jar itself says, RUN over these sources:
//
//	scripts/accept.rs2   every proc compiles
//	scripts/reject.rs2   every proc holds statements the jar refuses
//	jar_diagnostics.txt  the jar's diagnostics for the whole directory
//	                     (all of them are in reject.rs2)
//	jar_script.dat/.idx  what the jar writes for the directory without
//	                     reject.rs2 — with the absolute source directory
//	                     taken out of each script's recorded file name (the
//	                     jar records the path it was given, goscape the path
//	                     below the scripts directory) and the sizes in
//	                     script.idx reduced by its length
//
// To regenerate: run the jar with a neptune.toml naming a copy of scripts/
// as `sources` and, as `symbols`, the reference tree's data/symbols with
// constant.sym written from scripts/literals.constant ("name<TAB>value") and
// runescript.sym from pack/script.pack ("id<TAB>[proc,name]").
const literals244 = "testdata/literals244"

// compileLiterals244 compiles the fixture's scripts — reject.rs2 included
// or not — and returns the diagnostics printed, the output directory and
// the compile's error.
func compileLiterals244(t *testing.T, withReject bool) (string, string, error) {
	t.Helper()
	tmp := t.TempDir()
	files := []string{"scripts/engine.rs2", "scripts/accept.rs2", "scripts/literals.constant", "pack/obj.pack", "pack/script.pack"}
	if withReject {
		files = append(files, "scripts/reject.rs2")
	}
	for _, f := range files {
		b, err := os.ReadFile(filepath.Join(literals244, f))
		if err != nil {
			t.Fatal(err)
		}
		writeFile(t, filepath.Join(tmp, f), string(b))
	}
	symbols, err := bridgedSymbolsCore(tmp, emptyConfigLoaders())
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	outDir := filepath.Join(tmp, "out")
	err = runescript.Compile(runescript.Config{
		SourcePaths: []string{filepath.Join(tmp, "scripts")},
		Symbols:     symbols,
		Features:    ServerFeatures(),
		Writer:      runescript.WriterConfig{Jag: &runescript.JagWriterConfig{Output: outDir}},
		Handler:     &diagnostics.BaseDiagnosticsHandler{Out: &out},
	})
	return out.String(), outDir, err
}

// TestLiteralTyping_PinnedCompiler: goscape refuses exactly the statements
// the pinned jar refuses, each at the jar's line and column, and nothing in
// accept.rs2. The wording of a diagnostic is not compared.
func TestLiteralTyping_PinnedCompiler(t *testing.T) {
	position := regexp.MustCompile(`(?m)([a-z]+\.rs2:\d+:\d+): `)
	positions := func(s string) []string {
		var out []string
		for _, m := range position.FindAllStringSubmatch(s, -1) {
			out = append(out, m[1])
		}
		slices.Sort(out)
		return out
	}
	jar, err := os.ReadFile(filepath.Join(literals244, "jar_diagnostics.txt"))
	if err != nil {
		t.Fatal(err)
	}
	want := positions(string(jar))
	if len(want) != 90 {
		t.Fatalf("jar_diagnostics.txt holds %d diagnostics, want 90", len(want))
	}

	printed, _, err := compileLiterals244(t, true)
	if err == nil {
		t.Error("the compile succeeded; the jar exits 1")
	}
	got := positions(printed)
	for _, p := range got {
		if !strings.HasPrefix(p, "reject.rs2:") {
			t.Errorf("diagnostic outside reject.rs2: %s", p)
		}
	}
	if !slices.Equal(got, want) {
		var onlyJar, onlyGo []string
		for _, p := range want {
			if !slices.Contains(got, p) {
				onlyJar = append(onlyJar, p)
			}
		}
		for _, p := range got {
			if !slices.Contains(want, p) {
				onlyGo = append(onlyGo, p)
			}
		}
		t.Errorf("diagnostics differ from the jar's (%d against %d)\n  only the jar: %v\n  only goscape: %v", len(got), len(want), onlyJar, onlyGo)
	}
}

// TestLiteralTyping_PinnedCompilerOutput: what the jar accepts compiles to
// the jar's bytes — instructions and line tables. The line tables are where
// a string-typed null shows: the jar pushes it without a line entry
// (codegen visitNullLiteral).
func TestLiteralTyping_PinnedCompilerOutput(t *testing.T) {
	printed, outDir, err := compileLiterals244(t, false)
	if err != nil || printed != "" {
		t.Fatalf("compile of what the jar accepts: %v\n%s", err, printed)
	}
	for _, name := range []string{"script.dat", "script.idx"} {
		got, err := os.ReadFile(filepath.Join(outDir, name))
		if err != nil {
			t.Fatal(err)
		}
		want, err := os.ReadFile(filepath.Join(literals244, "jar_"+name))
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got, want) {
			t.Errorf("%s differs from the jar's (%d bytes against %d)", name, len(got), len(want))
		}
	}
}
