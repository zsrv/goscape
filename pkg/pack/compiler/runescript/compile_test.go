// pkg/pack/compiler/runescript/compile_test.go
package runescript

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zsrv/goscape/pkg/pack/compiler/semantics"
)

// TestCompile_MissingCoreSymbols_ReturnsError pins TS L16-18: error when
// command or runescript symbol info is missing.
func TestCompile_MissingCoreSymbols_ReturnsError(t *testing.T) {
	cases := []struct {
		name    string
		symbols map[string]*CompilerTypeInfo
	}{
		{"nil map", nil},
		{"command only", map[string]*CompilerTypeInfo{"command": {Map: map[string]string{}}}},
		{"runescript only", map[string]*CompilerTypeInfo{"runescript": {Map: map[string]string{}}}},
		{"empty map", map[string]*CompilerTypeInfo{}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := Compile(Config{Symbols: c.symbols})
			if err == nil {
				t.Errorf("Compile %s: want error, got nil", c.name)
			}
		})
	}
}

// TestCompile_JagWriter_PinsScriptHeader runs the full Compile() pipeline
// against a single-proc fixture, then asserts deterministic header bytes
// in the produced script.dat + script.idx files. Replaces the prior
// header-only smoke; the [proc,helper] body exercises codegen
// (PushLocalVar + PushConstantInt + Multiply + Return) so writePhase
// emits a non-empty blob.
//
// Closes NAI-210 follow-up #1 (RICHER-DRIVER-SMOKE) for the Jag sink.
//
// Two driver-only deviations from the codegen smoke test fixture:
//
//   - The runescript CompilerTypeInfo Map registers id 0 → "[proc,helper]"
//     so the SymbolMapper resolves the compiled script to a non-negative
//     id (otherwise IdProvider.Get returns -1, lastID = -1, and the
//     written header bytes collapse to zero).
//   - The sourceName slot in the blob carries the absolute path that
//     filepath.Walk hands to the parser, not the basename. We therefore
//     locate the NUL terminator dynamically and pin only that the slot
//     ends with "helper.rs2".
func TestCompile_JagWriter_PinsScriptHeader(t *testing.T) {
	tmp := t.TempDir()
	scriptsDir := filepath.Join(tmp, "scripts")
	if err := os.MkdirAll(scriptsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(scriptsDir, "helper.rs2"),
		[]byte("[proc,helper](int $n)(int)\nreturn(calc($n * 2));\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	packDir := filepath.Join(tmp, "pack")

	cfg := Config{
		SourcePaths: []string{scriptsDir},
		Symbols: map[string]*CompilerTypeInfo{
			"command":    {Map: map[string]string{"0": "return"}, Require: map[string]string{"0": "active_player"}},
			"runescript": {Map: map[string]string{"0": "[proc,helper]"}},
		},
		Features: semantics.StrictFeatureLevel{},
		Writer:   WriterConfig{Jag: &JagWriterConfig{Output: packDir}},
	}
	if err := Compile(cfg); err != nil {
		t.Fatalf("Compile: %v", err)
	}

	dat, err := os.ReadFile(filepath.Join(packDir, "script.dat"))
	if err != nil {
		t.Fatalf("read script.dat: %v", err)
	}
	idx, err := os.ReadFile(filepath.Join(packDir, "script.idx"))
	if err != nil {
		t.Fatalf("read script.idx: %v", err)
	}

	// script.dat: BE32(lastID+1) + BE32(jagFileVersion=26) + helper blob.
	if got := binary.BigEndian.Uint32(dat[0:4]); got != 1 {
		t.Errorf("script.dat[0:4] lastID+1 = %d, want 1", got)
	}
	if got := binary.BigEndian.Uint32(dat[4:8]); got != 26 {
		t.Errorf("script.dat[4:8] jagFileVersion = %d, want 26", got)
	}
	// Helper blob starts at offset 8.
	if got := string(dat[8:21]); got != "[proc,helper]" {
		t.Errorf("script.dat[8:21] fullName = %q, want %q", got, "[proc,helper]")
	}
	if dat[21] != 0 {
		t.Errorf("script.dat[21] fullName NUL = %#x, want 0", dat[21])
	}
	// sourceName: variable-length absolute path terminated by NUL. Locate
	// the terminator dynamically and pin the basename + NUL position.
	sourceStart := 22
	nulIdx := bytes.IndexByte(dat[sourceStart:], 0)
	if nulIdx < 0 {
		t.Fatalf("script.dat sourceName: no NUL terminator after offset %d", sourceStart)
	}
	sourceName := string(dat[sourceStart : sourceStart+nulIdx])
	if !strings.HasSuffix(sourceName, "helper.rs2") {
		t.Errorf("script.dat sourceName = %q, want suffix %q", sourceName, "helper.rs2")
	}
	lookupOff := sourceStart + nulIdx + 1
	if lookupOff+4 > len(dat) {
		t.Fatalf("script.dat: lookupKey offset %d out of bounds (len=%d)", lookupOff, len(dat))
	}
	if got := int32(binary.BigEndian.Uint32(dat[lookupOff : lookupOff+4])); got != -1 {
		t.Errorf("script.dat[%d:%d] lookupKey = %d, want -1 (ModeName)", lookupOff, lookupOff+4, got)
	}
	debugOff := lookupOff + 4
	if debugOff >= len(dat) {
		t.Fatalf("script.dat: debugproc-zero offset %d out of bounds (len=%d)", debugOff, len(dat))
	}
	if dat[debugOff] != 0 {
		t.Errorf("script.dat[%d] debugproc-zero = %#x, want 0", debugOff, dat[debugOff])
	}
	if len(dat) <= 50 {
		t.Errorf("script.dat len = %d, want > 50 (non-empty opcode stream)", len(dat))
	}

	// script.idx: BE32(lastID+1) + BE32(blobLen).
	if got := binary.BigEndian.Uint32(idx[0:4]); got != 1 {
		t.Errorf("script.idx[0:4] lastID+1 = %d, want 1", got)
	}
	if got := binary.BigEndian.Uint32(idx[4:8]); got <= 30 {
		t.Errorf("script.idx[4:8] blobLen = %d, want > 30", got)
	}
}

// TestCompile_Js5Writer_PinsScriptHeader runs the full Compile() pipeline
// against a single-proc fixture, then asserts deterministic envelope bytes
// in the produced .js5 file. Replaces the prior header-only smoke. The
// gzip OS byte pin re-asserts NAI-210-D-GZIP-OS-BYTE-ZEROED at the driver
// level (the per-writer pin lives in js5_pack_writer_test.go).
//
// Closes NAI-210 follow-up #1 (RICHER-DRIVER-SMOKE) for the Js5 sink.
//
// Note: as in TestCompile_JagWriter_PinsScriptHeader, the runescript
// CompilerTypeInfo Map registers id 0 → "[proc,helper]" so the
// SymbolMapper resolves the compiled script to a non-negative id.
func TestCompile_Js5Writer_PinsScriptHeader(t *testing.T) {
	tmp := t.TempDir()
	scriptsDir := filepath.Join(tmp, "scripts")
	if err := os.MkdirAll(scriptsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(scriptsDir, "helper.rs2"),
		[]byte("[proc,helper](int $n)(int)\nreturn(calc($n * 2));\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	js5Out := filepath.Join(tmp, "pack", "scripts.js5")

	cfg := Config{
		SourcePaths: []string{scriptsDir},
		Symbols: map[string]*CompilerTypeInfo{
			"command":    {Map: map[string]string{"0": "return"}, Require: map[string]string{"0": "active_player"}},
			"runescript": {Map: map[string]string{"0": "[proc,helper]"}},
		},
		Features: semantics.StrictFeatureLevel{},
		Writer:   WriterConfig{Js5: &Js5WriterConfig{Output: js5Out}},
	}
	if err := Compile(cfg); err != nil {
		t.Fatalf("Compile: %v", err)
	}

	data, err := os.ReadFile(js5Out)
	if err != nil {
		t.Fatalf("read %s: %v", js5Out, err)
	}

	// packedIndex envelope: P1(type=2 gzip) + P4(compLen) + P4(origLen) +
	// gzip stream. Gzip stream starts at file offset 9.
	if data[0] != 0x02 {
		t.Errorf("data[0] compressionType = %#x, want 0x02 (gzip)", data[0])
	}
	if got := binary.BigEndian.Uint32(data[1:5]); got == 0 {
		t.Errorf("data[1:5] compressedLen = 0, want > 0")
	}
	if got := binary.BigEndian.Uint32(data[5:9]); got == 0 {
		t.Errorf("data[5:9] origLen = 0, want > 0")
	}
	if data[9] != 0x1f || data[10] != 0x8b {
		t.Errorf("data[9:11] gzip magic = %#x %#x, want 0x1f 0x8b", data[9], data[10])
	}
	// NAI-210-D-GZIP-OS-BYTE-ZEROED: gzip OS byte = stream byte 9, at
	// file offset 9 (envelope: P1+P4+P4) + 9 (stream offset) = 18.
	if data[18] != 0 {
		t.Errorf("data[18] gzip OS byte = %#x, want 0 (NAI-210-D-GZIP-OS-BYTE-ZEROED)", data[18])
	}
	if len(data) <= 50 {
		t.Errorf("js5 file len = %d, want > 50 (envelope + packedGroup + lengths)", len(data))
	}
}

// TestCompile_HandlerInjectionUsedDuringRun pins that Config.Handler is
// threaded into the constructed ServerScriptCompiler and receives the
// phase callbacks. Uses an empty SourcePaths + non-empty Symbols to
// reach Run without doing any real work.
func TestCompile_HandlerInjectionUsedDuringRun(t *testing.T) {
	tmpDir := t.TempDir()
	rh := newRecordingHandler()

	// Minimal Symbols sufficient to pass Compile's required-symbols check.
	syms := map[string]*CompilerTypeInfo{
		"command":    {Map: map[string]string{}},
		"runescript": {Map: map[string]string{}},
	}

	err := Compile(Config{
		SourcePaths: []string{tmpDir}, // empty dir → parsePhase walks zero files
		Symbols:     syms,
		Writer:      WriterConfig{Jag: &JagWriterConfig{Output: filepath.Join(tmpDir, "out")}},
		Handler:     rh,
	})
	// CommandPointers stays empty after LoadSpecialSymbols on these empty
	// CompilerTypeInfo maps; HandlePointerChecking is NOT called per
	// NAI-210-D-EMPTYPOINTERS-RETURNS-FALSE.
	if err != nil {
		t.Fatalf("Compile: %v", err)
	}
	want := []string{"HandleParse", "HandleTypeChecking", "HandleCodeGeneration"}
	if !equalStrings(rh.calls, want) {
		t.Errorf("Compile dispatch order: got %v, want %v", rh.calls, want)
	}
}

// TestCompile_NilHandlerDefaultsToBase pins that a nil Config.Handler is
// replaced with *BaseDiagnosticsHandler before Run() is invoked. Asserts
// no panic + completion; the printed output goes to BaseDiagnosticsHandler's
// default os.Stdout (acceptable for this test — there will be zero
// diagnostics from an empty SourcePaths).
func TestCompile_NilHandlerDefaultsToBase(t *testing.T) {
	tmpDir := t.TempDir()
	syms := map[string]*CompilerTypeInfo{
		"command":    {Map: map[string]string{}},
		"runescript": {Map: map[string]string{}},
	}
	err := Compile(Config{
		SourcePaths: []string{tmpDir},
		Symbols:     syms,
		Writer:      WriterConfig{Jag: &JagWriterConfig{Output: filepath.Join(tmpDir, "out")}},
		Handler:     nil,
	})
	if err != nil {
		t.Fatalf("Compile with nil Handler: %v", err)
	}
}

// TestCompile_BooleanCaseKey_FailsInTheWriter pins what a boolean switch
// case key does at this pin. The compiler Engine-TS @3c16994c runs is
// RuneScriptCompiler.jar (RuneScriptKt release 26, tools/pack/PackAll.ts:51).
// Run on
//
//	switch_boolean ($b) { case false : ...; case true : ...; }
//
// it gets through parsing, type checking and code generation and dies in the
// writer — BinaryScriptWriter.findCaseKeyValue has no boolean arm — with
// `java.lang.IllegalStateException: false` (the first boolean key it meets;
// `true` when that comes first) and exit status 1. goscape's writer used to
// panic with a Go runtime message; it is now the build's error, naming the
// script and the key.
//
// Where goscape differs on purpose: the jar leaves script.dat / script.idx
// empty or holding only the scripts written before the failure. goscape
// writes nothing, so a pack already on disk survives the failed build.
func TestCompile_BooleanCaseKey_FailsInTheWriter(t *testing.T) {
	for _, tc := range []struct{ name, cases, wantKey string }{
		{"true first", "  case true : return(1);\n  case false : return(0);\n", "true"},
		{"false first", "  case false : return(0);\n  case true : return(1);\n", "false"},
		{"two keys on one case", "  case true, false : return(1);\n", "true"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tmp := t.TempDir()
			scriptsDir := filepath.Join(tmp, "scripts")
			if err := os.MkdirAll(scriptsDir, 0o755); err != nil {
				t.Fatal(err)
			}
			src := "[proc,helper](boolean $b)(int)\nswitch_boolean ($b) {\n" + tc.cases + "}\nreturn(2);\n"
			if err := os.WriteFile(filepath.Join(scriptsDir, "helper.rs2"), []byte(src), 0o644); err != nil {
				t.Fatal(err)
			}
			// A pack from an earlier, successful build.
			packDir := filepath.Join(tmp, "pack")
			if err := os.MkdirAll(packDir, 0o755); err != nil {
				t.Fatal(err)
			}
			before := map[string][]byte{"script.dat": []byte("previous dat"), "script.idx": []byte("previous idx")}
			for name, data := range before {
				if err := os.WriteFile(filepath.Join(packDir, name), data, 0o644); err != nil {
					t.Fatal(err)
				}
			}

			err := Compile(Config{
				SourcePaths: []string{scriptsDir},
				Symbols: map[string]*CompilerTypeInfo{
					"command":    {Map: map[string]string{"0": "return"}, Require: map[string]string{"0": "active_player"}},
					"runescript": {Map: map[string]string{"0": "[proc,helper]"}},
				},
				Features: semantics.StrictFeatureLevel{},
				Writer:   WriterConfig{Jag: &JagWriterConfig{Output: packDir}},
			})
			if err == nil {
				t.Fatal("Compile succeeded; want the writer's boolean case key error")
			}
			var keyErr *UnsupportedCaseKeyError
			if !errors.As(err, &keyErr) {
				t.Fatalf("Compile error = %v (%T), want *UnsupportedCaseKeyError", err, err)
			}
			if keyErr.Script != "[proc,helper]" || !strings.HasSuffix(keyErr.Source, "helper.rs2") {
				t.Errorf("error names %q in %q, want [proc,helper] in .../helper.rs2", keyErr.Script, keyErr.Source)
			}
			if want := "java.lang.IllegalStateException: " + tc.wantKey; !strings.Contains(err.Error(), want) {
				t.Errorf("error %q does not carry the jar's %q", err, want)
			}
			for name, want := range before {
				got, readErr := os.ReadFile(filepath.Join(packDir, name))
				if readErr != nil || !bytes.Equal(got, want) {
					t.Errorf("%s after the failed build: %q (err %v), want it untouched", name, got, readErr)
				}
			}
		})
	}
}

// TestCompile_WriterThrowIsAnError: what the server writer cannot encode ends
// the compile with an error, not a Go panic.
//
// The compiler Engine-TS @3c16994c runs is RuneScriptCompiler.jar, a separate
// process (tools/pack/PackAll.ts:50-57). RUN on `[proc,t]()(long)` it gets
// to the writer — the default return of a long proc is a long constant — and
// dies there with `java.lang.IllegalStateException: Not supported.`, exit
// status 1, script.dat and script.idx left at 0 bytes. PackAll's catch then
// rethrows "Failed to compile scripts." in the dev-mode worker and swallows
// it elsewhere; either way the engine process is not touched.
//
// goscape compiles in-process and ported that throw as a panic, which
// nothing recovered: goscape-cli died with a stack trace, and the same panic
// on the rebuild worker would take the game server with it. It is now an
// *InternalError from Compile. As for the boolean case key above, nothing is
// written, so the pack on disk survives (the jar empties it).
//
// The two sources that reach the writer with a long at rev-274 do not get
// that far here: the jar (RUN) and goscape both stop them in the type
// checker — "Type mismatch: 'int' was given but 'long' was expected." and
// "Operator '=' cannot be applied to 'long', 'int'." — which the second
// sub-test pins.
func TestCompile_WriterThrowIsAnError(t *testing.T) {
	compile := func(t *testing.T, src string) (error, string) {
		t.Helper()
		tmp := t.TempDir()
		scriptsDir := filepath.Join(tmp, "scripts")
		if err := os.MkdirAll(scriptsDir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(scriptsDir, "t.rs2"), []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
		packDir := filepath.Join(tmp, "pack")
		return Compile(Config{
			SourcePaths: []string{scriptsDir},
			Symbols: map[string]*CompilerTypeInfo{
				"command":    {Map: map[string]string{"0": "return"}, Require: map[string]string{"0": "active_player"}},
				"runescript": {Map: map[string]string{"0": "[proc,t]", "1": "[proc,u]", "2": "[debugproc,t]"}},
			},
			Features: semantics.StrictFeatureLevel{},
			Writer:   WriterConfig{Jag: &JagWriterConfig{Output: packDir}},
		}), packDir
	}

	t.Run("default return of a long proc", func(t *testing.T) {
		err, packDir := compile(t, "[proc,t]()(long)\n")
		var internal *InternalError
		if !errors.As(err, &internal) || fmt.Sprint(internal.Value) != "java.lang.IllegalStateException: Not supported." {
			t.Fatalf("Compile: err = %v, want an *InternalError carrying the jar's %q", err, "java.lang.IllegalStateException: Not supported.")
		}
		if len(internal.Stack) == 0 {
			t.Error("InternalError carries no stack")
		}
		if _, statErr := os.Stat(filepath.Join(packDir, "script.dat")); statErr == nil {
			t.Error("script.dat was written by a compile that failed")
		}
	})

	t.Run("an int literal for a long is a type error at this pin", func(t *testing.T) {
		for _, src := range []string{
			"[proc,t]\n~u(5);\n\n[proc,u](long $l)\nreturn;\n",
			"[proc,t]\nreturn;\n\n[proc,u](long $l)\nif ($l = 5) {\n    return;\n}\n",
		} {
			err, _ := compile(t, src)
			var internal *InternalError
			if err == nil || errors.As(err, &internal) {
				t.Errorf("Compile(%q): err = %v, want the type checker's error", src, err)
			}
		}
	})

	// What else the jar's code generator and writer throw on, each RUN through
	// the jar (testdata/vectors245.2 x-long-ret-var, t-varp-ret, t-varp-defnone,
	// t-varp-def, t-varp-arr, z-dbg-4); the text is the JVM's `class: message`,
	// with `@*` for the identity hash it prints for MetaType.Any.
	t.Run("the jar's exception text", func(t *testing.T) {
		const any = "me.filby.neptune.runescript.compiler.type.MetaType$Any@*"
		for _, tc := range []struct{ src, want string }{
			{"[proc,t](long $l)(long)\nreturn($l);\n", "java.lang.IllegalStateException: LocalVariableSymbol(name=l, type=LONG)"},
			{"[proc,t]()(varp)\nreturn(null);\n", "java.lang.IllegalStateException: Unsupported type in returns: VarPlayerType(inner=" + any + ")"},
			{"[proc,t]\ndef_varp $v;\n", "java.lang.IllegalStateException: Unsupported default type: null"},
			{"[proc,t]\ndef_varp $v = null;\n", "java.lang.IllegalStateException: LocalVariableSymbol(name=v, type=VarPlayerType(inner=" + any + "))"},
			{"[proc,t]\ndef_varp $a(5);\n", "java.lang.IllegalStateException: Type has no char code: ArrayType{inner=VarPlayerType(inner=" + any + ")}"},
			{"[debugproc,t](intarray $a)\nreturn;\n", "java.lang.IllegalStateException: ArrayType has no character representation."},
			{"[debugproc,t](queue $v)\nreturn;\n", "java.lang.IllegalStateException: MetaType has no character representation."},
		} {
			err, _ := compile(t, tc.src)
			var internal *InternalError
			if !errors.As(err, &internal) {
				t.Errorf("Compile(%q): err = %v, want an *InternalError", tc.src, err)
				continue
			}
			if got := fmt.Sprint(internal.Value); got != tc.want {
				t.Errorf("Compile(%q): thrown %q\n  the jar: %q", tc.src, got, tc.want)
			}
		}
	})
}
