package compiler

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// writeFile is a local test helper mirroring pkg/pack's writeFile.
// We can't import pkg/pack from pkg/pack/compiler (cycle), so it's
// duplicated here.
func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// TestRunServerCompilerCore_HappyPath_WritesJagOutput pins NAI-212 spec
// §7 RunServerCompiler test 1 (Mitigation A: test seam).
//
// Sets up a minimal scripts dir with one [proc,helper] body, seeds
// script.pack with the matching id, then invokes runServerCompilerCore.
// Asserts the Jag sink wrote both server-side outputs.
func TestRunServerCompilerCore_HappyPath_WritesJagOutput(t *testing.T) {
	tmp := t.TempDir()

	// scripts/helper.rs2 — a proc body that compiles cleanly.
	writeFile(t, filepath.Join(tmp, "scripts", "helper.rs2"),
		"[proc,helper]\nreturn;\n")

	// pack/script.pack — registers id 0 → [proc,helper] so the
	// SymbolMapper resolves the compiled script to a non-negative id.
	writeFile(t, filepath.Join(tmp, "pack", "script.pack"),
		"0=[proc,helper]\n")

	outDir := filepath.Join(tmp, "out")

	if err := runServerCompilerCore(tmp, outDir, emptyConfigLoaders()); err != nil {
		t.Fatalf("runServerCompilerCore: %v", err)
	}

	for _, name := range []string{"script.dat", "script.idx"} {
		p := filepath.Join(outDir, "server", name)
		fi, err := os.Stat(p)
		if err != nil {
			t.Fatalf("missing %s: %v", p, err)
		}
		if fi.Size() == 0 {
			t.Errorf("%s is empty (0 bytes)", p)
		}
	}
}

// TestRunServerCompilerCore_MissingScriptsDir pins NAI-212 spec §7
// RunServerCompiler test 2: tolerance of absent scripts/ dir.
//
// Plan premise (constants-walk error from buildSymbolsCore) did NOT hold:
// loadCompilerConstants returns an empty map (not an error) for a missing
// scripts/ dir (symbols.go:47-51), and filepath.Walk in parsePhase swallows
// ErrNotExist (server_script_compiler.go:152). So runServerCompilerCore
// returns nil and writes header-only Jag output, just like
// TestRunServerCompilerCore_EmptyScriptPack_HeaderOnly.
//
// This test pins the actual no-scripts-dir tolerance contract:
// runServerCompilerCore returns nil and script.dat exists (non-zero size
// since the Jag header always writes 8 bytes).
//
// NAI-212-D-MISSING-SCRIPTS-DIR-TOLERANT: TS
// ServerScriptCompilerApplication.ts would throw if sourcePaths points to a
// missing directory; goscape silently tolerates it (see parsePhase ErrNotExist
// swallow). Permanent deviation — consistent with runescript package contract.
func TestRunServerCompilerCore_MissingScriptsDir(t *testing.T) {
	tmp := t.TempDir()
	// Intentionally no scripts/ or pack/ subdir.
	outDir := filepath.Join(tmp, "out")

	if err := runServerCompilerCore(tmp, outDir, emptyConfigLoaders()); err != nil {
		t.Fatalf("want nil (missing-scripts-dir is tolerated), got: %v", err)
	}

	dat := filepath.Join(outDir, "server", "script.dat")
	fi, err := os.Stat(dat)
	if err != nil {
		t.Fatalf("missing %s: %v", dat, err)
	}
	if fi.Size() == 0 {
		t.Errorf("script.dat is empty (0 bytes); want at least 8 for the Jag header")
	}
}

// TestRunServerCompilerCore_EmptyScriptPack_Throws: no pack/script.pack on
// disk, so the one compiled proc has no id. The jar ends the compile there
// (SymbolMapper.kt: `scripts[name] ?: error("Unable to find id for
// $symbol")`; RUN with an empty runescript.sym, testdata/vectors245.2
// r-noid-*); so does goscape. It used to write a script.dat without the
// script and return nil.
func TestRunServerCompilerCore_EmptyScriptPack_Throws(t *testing.T) {
	tmp := t.TempDir()
	writeFile(t, filepath.Join(tmp, "scripts", "helper.rs2"),
		"[proc,helper]\nreturn;\n")

	err := runServerCompilerCore(tmp, filepath.Join(tmp, "out"), emptyConfigLoaders())
	const want = "java.lang.IllegalStateException: Unable to find id for ServerScriptSymbol(trigger=PROC, name=helper, " +
		"parameters=me.filby.neptune.runescript.compiler.type.MetaType$Unit@*, returns=me.filby.neptune.runescript.compiler.type.MetaType$Unit@*)"
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("runServerCompilerCore: %v, want the jar's %q", err, want)
	}
}
