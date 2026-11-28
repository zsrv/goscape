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

// TestCompile_BooleanSwitchKey_FailsTheBuild runs the whole pipeline over a
// script with `case false :` / `case true :`. RuneScriptKt 26, the compiler
// this pin runs, accepts the script up to its writer and dies there with
// `java.lang.IllegalStateException: false`; goscape fails the build with that
// message instead of panicking.
//
// Unlike the jar — whose sink is closed on the way out and leaves a
// script.dat holding only the scripts written before the failing one —
// goscape writes nothing, so the pack that was there survives a failed
// build (deliberate; see writePhase).
func TestCompile_BooleanSwitchKey_FailsTheBuild(t *testing.T) {
	tmp := t.TempDir()
	scriptsDir := filepath.Join(tmp, "scripts")
	if err := os.MkdirAll(scriptsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	// a.rs2 sorts first and is written before the failing script.
	if err := os.WriteFile(filepath.Join(scriptsDir, "a.rs2"),
		[]byte("[proc,helper](int $n)(int)\nreturn(calc($n * 2));\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(scriptsDir, "b.rs2"),
		[]byte("[proc,flag](boolean $b)(int)\nswitch_boolean ($b) {\n    case false : return(0);\n    case true : return(1);\n}\nreturn(2);\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	packDir := filepath.Join(tmp, "pack")
	if err := os.MkdirAll(packDir, 0o755); err != nil {
		t.Fatal(err)
	}
	previous := []byte("the pack from the last good build")
	for _, name := range []string{"script.dat", "script.idx"} {
		if err := os.WriteFile(filepath.Join(packDir, name), previous, 0o644); err != nil {
			t.Fatal(err)
		}
	}

	err := Compile(Config{
		SourcePaths: []string{scriptsDir},
		Symbols: map[string]*CompilerTypeInfo{
			"command":    {Map: map[string]string{"0": "return"}, Require: map[string]string{"0": "active_player"}},
			"runescript": {Map: map[string]string{"0": "[proc,helper]", "1": "[proc,flag]"}},
		},
		Features: semantics.StrictFeatureLevel{},
		Writer:   WriterConfig{Jag: &JagWriterConfig{Output: packDir}},
	})

	var keyErr *UnsupportedSwitchKeyError
	if !errors.As(err, &keyErr) {
		t.Fatalf("Compile: got %v, want an UnsupportedSwitchKeyError", err)
	}
	if want := "write: [proc,flag] (b.rs2): java.lang.IllegalStateException: false"; err.Error() != want {
		t.Errorf("error text: got %q, want %q", err.Error(), want)
	}
	for _, name := range []string{"script.dat", "script.idx"} {
		got, readErr := os.ReadFile(filepath.Join(packDir, name))
		if readErr != nil || !bytes.Equal(got, previous) {
			t.Errorf("%s after the failed build: %q (err %v); want the previous pack untouched", name, got, readErr)
		}
	}
}

// TestCompile_WriterThrowIsAnError: what the code generator or the server
// writer cannot encode, the compiler this pin runs (RuneScriptCompiler.jar)
// throws: the JVM prints the exception and exits 1, no diagnostic. Every row
// was RUN through the jar (testdata/vectors244 t-long-ret, x-long-ret-var,
// t-varp-ret, t-varp-defnone, t-varp-def, t-varp-arr, z-dbg-4,
// e-d-queue-debugproc); the text is
// the JVM's `class: message`, with `@*` for the identity hash it prints for
// MetaType.Any.
//
// Here the same thing arrives as an *InternalError from Compile, carrying that
// text. It used to be a Go panic, which exits goscape-cli with a stack trace
// (exit 2) and, in the in-process rebuild, would take the game server with
// it. As with the boolean switch key above, nothing is written (the jar
// leaves an empty script.dat).
func TestCompile_WriterThrowIsAnError(t *testing.T) {
	const any = "me.filby.neptune.runescript.compiler.type.MetaType$Any@*"
	for _, tc := range []struct{ name, src, want string }{
		{"long return", "[proc,t]()(long)\n", "java.lang.IllegalStateException: Not supported."},
		{"long local", "[proc,t](long $l)(long)\nreturn($l);\n", "java.lang.IllegalStateException: LocalVariableSymbol(name=l, type=LONG)"},
		{"varp return", "[proc,t]()(varp)\nreturn(null);\n", "java.lang.IllegalStateException: Unsupported type in returns: VarPlayerType(inner=" + any + ")"},
		{"varp declared without a value", "[proc,t]\ndef_varp $v;\n", "java.lang.IllegalStateException: Unsupported default type: null"},
		{"varp local", "[proc,t]\ndef_varp $v = null;\n", "java.lang.IllegalStateException: LocalVariableSymbol(name=v, type=VarPlayerType(inner=" + any + "))"},
		{"varp array", "[proc,t]\ndef_varp $a(5);\n", "java.lang.IllegalStateException: Type has no char code: ArrayType{inner=VarPlayerType(inner=" + any + ")}"},
		{"debugproc array parameter", "[debugproc,t](intarray $a)\nreturn;\n", "java.lang.IllegalStateException: ArrayType has no character representation."},
		{"debugproc script-typed parameter", "[debugproc,t](queue $v)\nreturn;\n", "java.lang.IllegalStateException: MetaType has no character representation."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tmp := t.TempDir()
			scriptsDir := filepath.Join(tmp, "scripts")
			if err := os.MkdirAll(scriptsDir, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(scriptsDir, "t.rs2"), []byte(tc.src), 0o644); err != nil {
				t.Fatal(err)
			}
			packDir := filepath.Join(tmp, "pack")
			err := Compile(Config{
				SourcePaths: []string{scriptsDir},
				Symbols: map[string]*CompilerTypeInfo{
					"command":    {Map: map[string]string{"0": "return"}, Require: map[string]string{"0": "active_player"}},
					"runescript": {Map: map[string]string{"0": strings.SplitN(tc.src, "]", 2)[0] + "]"}},
				},
				Features: semantics.StrictFeatureLevel{},
				Writer:   WriterConfig{Jag: &JagWriterConfig{Output: packDir}},
			})
			var internal *InternalError
			if !errors.As(err, &internal) {
				t.Fatalf("Compile: err = %v, want an *InternalError", err)
			}
			if got := fmt.Sprint(internal.Value); got != tc.want {
				t.Errorf("thrown %q\n  the jar: %q", got, tc.want)
			}
			if len(internal.Stack) == 0 {
				t.Error("InternalError carries no stack")
			}
			if _, statErr := os.Stat(filepath.Join(packDir, "script.dat")); statErr == nil {
				t.Error("script.dat was written by a compile that failed")
			}
		})
	}
}
