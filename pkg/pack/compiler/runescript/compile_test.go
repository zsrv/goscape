// pkg/pack/compiler/runescript/compile_test.go
package runescript

import (
	"bytes"
	"encoding/binary"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/zsrv/goscape/pkg/pack/compiler/diagnostics"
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
// script with `case false :` / `case true :`. @lostcityrs/runescript 0.9.4,
// the compiler this pin runs, accepts the script up to its writer and throws
// there with `Unable to find id for 'false'.`; goscape fails the build with
// that message instead of panicking.
//
// As in TS — whose Jag sink writes only in close(), which the throw skips —
// nothing is written, so the pack that was there survives a failed build
// (see writePhase).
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
	if want := "write: [proc,flag] (b.rs2): Unable to find id for 'false'."; err.Error() != want {
		t.Errorf("error text: got %q, want %q", err.Error(), want)
	}
	for _, name := range []string{"script.dat", "script.idx"} {
		got, readErr := os.ReadFile(filepath.Join(packDir, name))
		if readErr != nil || !bytes.Equal(got, previous) {
			t.Errorf("%s after the failed build: %q (err %v); want the previous pack untouched", name, got, readErr)
		}
	}
}

// TestCompile_WriterThrowIsAnError: what the server writer cannot encode it
// throws in TS — `Not supported.` for a long constant
// (BinaryScriptWriter.writePushConstantLong), `Unsupported local variable
// type: ...` for a long local — and that Error leaves CompileServerScript for
// packAll's caller to report. RUN on the compiler this pin bundles
// (@lostcityrs/runescript 0.9.4, through tools/pack/Compiler.ts under bun):
// the sources below end in exactly these throws, text for text (fixture
// vectors t-long-ret, x-long-ret-var).
//
// Here the same thing arrives as an *InternalError from Compile. It used to be
// a Go panic, which exits goscape-cli with a stack trace and, in the
// in-process rebuild, would take the game server with it; then an
// *InternalError worded goscape's way.
func TestCompile_WriterThrowIsAnError(t *testing.T) {
	for name, tc := range map[string]struct{ src, want string }{
		// the default return of a long proc is a long constant
		"long constant": {"[proc,t]()(long)\n\n[proc,u]\nreturn;\n", "Not supported."},
		"long local":    {"[proc,t]\nreturn;\n\n[proc,u](long $l)(long)\nreturn($l);\n", "Unsupported local variable type: [object Object]."},
		"long assigned": {"[proc,t](long $l)\n$l = $l;\n", "Unsupported local variable type: [object Object]."},
	} {
		t.Run(name, func(t *testing.T) {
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
					"runescript": {Map: map[string]string{"0": "[proc,t]", "1": "[proc,u]"}},
				},
				Features: semantics.StrictFeatureLevel{},
				Writer:   WriterConfig{Jag: &JagWriterConfig{Output: packDir}},
			})
			internal, ok := errors.AsType[*InternalError](err)
			if !ok || internal.Value != tc.want {
				t.Fatalf("Compile: err = %v, want an *InternalError of %q", err, tc.want)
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

// TestCompile_SwitchKeyThrows: a switch case key the reference's writer
// cannot write ends its compile in a throw; goscape fails the build with the
// same text. Expected messages from a RUN of @lostcityrs/runescript 0.9.4
// (fixture vectors x-switch-31, z-switch-34, z-switch-35, z-switch-36,
// p-sym-switch-bool): a character key was "BinaryScriptWriter: unsupported
// switch key string" here, and a key from 1e21 up was printed without its
// exponent.
func TestCompile_SwitchKeyThrows(t *testing.T) {
	for _, tc := range []struct{ src, want string }{
		{"[proc,t](char $v)\nswitch_char ($v) {\n    case 'a' : return;\n    case default : return;\n}\n", "Unable to find id for 'a'."},
		{"[proc,t](boolean $v)\nswitch_boolean ($v) {\n    case true : return;\n}\n", "Unable to find id for 'true'."},
		{"[proc,t](int $v)\nswitch_int ($v) {\n    case 4294967297 : return;\n}\n",
			`The value of "value" is out of range. It must be >= -2147483648 and <= 2147483647. Received 4294967297`},
		{"[proc,t](int $v)\nswitch_int ($v) {\n    case 1000000000000000000000 : return;\n}\n",
			`The value of "value" is out of range. It must be >= -2147483648 and <= 2147483647. Received 1e+21`},
		{"[proc,t](int $v)\nswitch_int ($v) {\n    case 123456789012345678901234567890 : return;\n}\n",
			`The value of "value" is out of range. It must be >= -2147483648 and <= 2147483647. Received 1.2345678901234568e+29`},
		{"[proc,t](int $v)\nswitch_int ($v) {\n    case -1000000000000000000000 : return;\n}\n",
			`The value of "value" is out of range. It must be >= -2147483648 and <= 2147483647. Received -1e+21`},
	} {
		_, err := compileOneSource(t, tc.src, nil, nil)
		if want := "write: [proc,t] (t.rs2): " + tc.want; err == nil || err.Error() != want {
			t.Errorf("%q:\n  got  %v\n  want %s", tc.src, err, want)
		}
	}
}

// compileOneSource runs the whole pipeline over t.rs2 = src beside an
// engine.rs2 declaring the given commands, with the given symbols (the
// command and script tables are filled in), and returns Compile's error and
// the diagnostics it printed, each cut to `line:column: KIND: text`.
func compileOneSource(t *testing.T, src string, commands []string, symbols map[string]*CompilerTypeInfo) ([]string, error) {
	t.Helper()
	tmp := t.TempDir()
	scriptsDir := filepath.Join(tmp, "scripts")
	if err := os.MkdirAll(scriptsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	engine := ""
	cmds := &CompilerTypeInfo{Map: map[string]string{"0": "return"}, Require: map[string]string{"0": "active_player"}}
	for i, c := range commands {
		engine += c + "\n"
		name, _, _ := strings.Cut(strings.TrimPrefix(c, "[command,"), "]")
		cmds.Map[strconv.Itoa(i+1)] = name
	}
	scripts := &CompilerTypeInfo{Map: map[string]string{}}
	for i, m := range regexp.MustCompile(`(?m)^\[[^\]]*\]`).FindAllString(src, -1) {
		scripts.Map[strconv.Itoa(i)] = m
	}
	for name, body := range map[string]string{"engine.rs2": engine, "t.rs2": src} {
		if err := os.WriteFile(filepath.Join(scriptsDir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	all := map[string]*CompilerTypeInfo{"command": cmds, "runescript": scripts}
	maps.Copy(all, symbols)
	var printed bytes.Buffer
	err := Compile(Config{
		SourcePaths: []string{scriptsDir},
		Symbols:     all,
		Features:    semantics.StrictFeatureLevel{DisableLiteralHintConversion: true},
		Writer:      WriterConfig{Jag: &JagWriterConfig{Output: filepath.Join(tmp, "pack")}},
		Handler:     &diagnostics.BaseDiagnosticsHandler{Out: &printed},
	})
	var diags []string
	for _, m := range regexp.MustCompile(`(?m)^.*t\.rs2:(\d+:\d+: [A-Z_]+: .*)$`).FindAllStringSubmatch(printed.String(), -1) {
		diags = append(diags, m[1])
	}
	return diags, err
}

// TestCompile_ParamCommandDiagnostics: what a param command says of an
// argument that is no param, as @lostcityrs/runescript 0.9.4 says it. The
// expected diagnostics are from a RUN of that compiler over the same three
// sources (fixture vectors z-ocparam-param-15, z-npcparam-14,
// z-ocparam-param-00): an unresolved name is reported and then, at the call,
// "Param return type was not able to be found." (ParamCommandHandler.ts:42,
// which goscape left out); a name or literal of another type is a mismatch
// against `param<any>` (goscape printed `param`).
func TestCompile_ParamCommandDiagnostics(t *testing.T) {
	commands := []string{"[command,oc_param]", "[command,npc_param]"}
	symbols := map[string]*CompilerTypeInfo{"obj": {Map: map[string]string{"995": "coins"}}}
	for _, tc := range []struct {
		src  string
		want []string
	}{
		{"[proc,t]()(namedobj)\nreturn(oc_param(coins, foo));\n", []string{
			"2:24: ERROR: 'foo' could not be resolved to a symbol.",
			"2:8: ERROR: Param return type was not able to be found.",
		}},
		{"[proc,t]()(string)\nreturn(npc_param(coins));\n", []string{
			"2:8: ERROR: Type mismatch: 'namedobj' was given but 'param<any>' was expected.",
		}},
		{"[proc,t]()(namedobj)\nreturn(oc_param(coins, 0));\n", []string{
			"2:8: ERROR: Type mismatch: 'namedobj,int' was given but 'obj,param<any>' was expected.",
		}},
	} {
		got, err := compileOneSource(t, tc.src, commands, symbols)
		if err == nil || !slices.Equal(got, tc.want) {
			t.Errorf("%q:\n  err %v\n  got  %q\n  want %q", tc.src, err, got, tc.want)
		}
	}
}

// TestCompile_TypeCodeThrows: reading the character code of a type that has
// none, or writing one that does not fit, ends the compile in the reference
// with a thrown Error; here with an *InternalError of the same text. Every
// expected message is from a RUN of @lostcityrs/runescript 0.9.4 over the
// same source (fixture vectors d-dbrow-debugproc, d-long-debugproc,
// d-queue-debugproc, d-intarray-debugproc, u-queue-softtimer,
// u-varp-enumin). goscape compiled the first five — a debugproc's parameter
// code went in as the first UTF-8 byte or was skipped — and worded the
// last one its own way.
func TestCompile_TypeCodeThrows(t *testing.T) {
	commands := []string{"[command,mes](string $text)", "[command,softtimer]", "[command,enum]"}
	symbols := map[string]*CompilerTypeInfo{
		"enum": {Map: map[string]string{"0": "cocktail_guide_title"}},
		"varp": {Map: map[string]string{}},
	}
	for _, tc := range []struct{ src, want string }{
		{"[debugproc,d](dbrow $v)\nmes(\"a\");\n", `The value of "value" is out of range. It must be >= -128 and <= 127. Received 208`},
		{"[debugproc,d](long $v)\nmes(\"a\");\n", `The value of "value" is out of range. It must be >= -128 and <= 127. Received 207`},
		{"[debugproc,d](queue $v)\nmes(\"a\");\n", "MetaType has no character representation."},
		{"[debugproc,d](intarray $v)\nmes(\"a\");\n", "ArrayType has no character representation."},
		{"[proc,t](queue $v)\nsofttimer(st, 1, $v, $v);\n\n[softtimer,st](queue $a, queue $b)\n", "MetaType has no character representation."},
		{"[proc,t](varp $v)\nmes(enum(varp, string, cocktail_guide_title, $v));\n", "Type has chno code: [object Object]."},
	} {
		diags, err := compileOneSource(t, tc.src, commands, symbols)
		internal, ok := errors.AsType[*InternalError](err)
		if !ok || internal.Value != tc.want {
			t.Errorf("%q:\n  err %v (diagnostics %q)\n  want an *InternalError of %q", tc.src, err, diags, tc.want)
		}
	}
}

// TestCompile_FirstSyntaxErrorPosition: where the first syntax error of a
// string left open is reported. The positions are those of the bundled
// runescript 0.9.4, RUN on the same two sources (fixture vectors s-str-18,
// s-str-21); the wording is the parser generator's there and is not held.
//
//   - `mes("<");` — the `<` opens an expression, the second quote a string
//     inside it, and the line ends in that string: ANTLR's lexer reports the
//     character it cannot match, the newline, column 10. goscape reported the
//     start of the string's text, column 8.
//   - `mes("<5");` — the parser meets the quote where the expression should
//     close (column 8) before the lexer reaches the newline (column 11);
//     goscape lexes the whole file first and so reported the newline first.
//     The syntax errors of a file are now reported in source order.
func TestCompile_FirstSyntaxErrorPosition(t *testing.T) {
	commands := []string{"[command,mes](string $text)"}
	for _, tc := range []struct{ src, want string }{
		{"[proc,t](int $i)\nmes(\"<\");\n", "2:10: SYNTAX_ERROR: "},
		{"[proc,t](int $i)\nmes(\"<5\");\n", "2:8: SYNTAX_ERROR: "},
	} {
		diags, err := compileOneSource(t, tc.src, commands, nil)
		if err == nil || len(diags) == 0 || !strings.HasPrefix(diags[0], tc.want) {
			t.Errorf("%q:\n  err %v\n  diagnostics %q\n  want the first to begin %q", tc.src, err, diags, tc.want)
		}
	}
}

// TestCompile_EnumKeyWithoutInputType: the key of an `enum(...)` whose input
// type names no type is checked without a hint (EnumCommandHandler.typeCheck:
// `checkArgument(3, inputType)` with inputType undefined). The diagnostics
// are from a RUN of the bundled runescript 0.9.4 over the same sources
// (fixture vectors n-enum-01, n-enum-16, n-enum-15, n-enum2-16). goscape
// hinted the key `any`, under which the constant was typed and nothing
// reported for it.
func TestCompile_EnumKeyWithoutInputType(t *testing.T) {
	commands := []string{"[command,enum]"}
	symbols := map[string]*CompilerTypeInfo{
		"enum":     {Map: map[string]string{"0": "cocktail_guide_title"}},
		"constant": {Map: map[string]string{"myconst": "5"}},
	}
	for _, tc := range []struct {
		src  string
		want []string
	}{
		{"[proc,t]()(obj)\nreturn(enum(foo, obj, cocktail_guide_title, 1));\n", []string{
			"2:13: ERROR: 'foo' is not a valid type.",
		}},
		{"[proc,t]()(obj)\nreturn(enum(foo, obj, cocktail_guide_title, ^myconst));\n", []string{
			"2:13: ERROR: 'foo' is not a valid type.",
			"2:45: ERROR: Unable to infer type for '^myconst'.",
		}},
		{"[proc,t]()(obj)\nreturn(enum(foo, obj, cocktail_guide_title, foo));\n", []string{
			"2:13: ERROR: 'foo' is not a valid type.",
			"2:45: ERROR: 'foo' could not be resolved to a symbol.",
		}},
		{"[proc,t]()(obj)\nreturn(enum(5, foo, cocktail_guide_title, ^myconst));\n", []string{
			"2:13: ERROR: Type reference expected.",
			"2:16: ERROR: 'foo' is not a valid type.",
			"2:43: ERROR: Unable to infer type for '^myconst'.",
		}},
	} {
		got, err := compileOneSource(t, tc.src, commands, symbols)
		if err == nil || !slices.Equal(got, tc.want) {
			t.Errorf("%q:\n  err %v\n  got  %q\n  want %q", tc.src, err, got, tc.want)
		}
	}
}

// TestCompile_EnumExpectsTypeOfAny: the tuple an `enum(...)` expects names
// its type arguments `type<any>` where they name no type — runescript 0.9.4
// prints MetaType.Type with its inner type always (MetaType.ts:67). The
// diagnostics are from a RUN of the bundled compiler over the same sources
// (fixture vectors n-enum-nokey, n-enum-proc); goscape printed the bare
// `type` of the later versions.
func TestCompile_EnumExpectsTypeOfAny(t *testing.T) {
	commands := []string{"[command,enum]"}
	symbols := map[string]*CompilerTypeInfo{"enum": {Map: map[string]string{"0": "cocktail_guide_title"}}}
	for _, tc := range []struct {
		src  string
		want []string
	}{
		{"[proc,t]()(obj)\nreturn(enum(foo, obj, cocktail_guide_title));\n", []string{
			"2:13: ERROR: 'foo' is not a valid type.",
			"2:8: ERROR: Type mismatch: 'error,type<obj>,enum' was given but 'type<any>,type<obj>,enum,any' was expected.",
		}},
		{"[proc,t]()(obj)\nreturn(enum(foo, obj, cocktail_guide_title, ~two));\n\n[proc,two]()(int, int)\nreturn(1, 2);\n\n[proc,none]\n", []string{
			"2:13: ERROR: 'foo' is not a valid type.",
			"2:8: ERROR: Type mismatch: 'error,type<obj>,enum,int,int' was given but 'type<any>,type<obj>,enum,any' was expected.",
		}},
	} {
		got, err := compileOneSource(t, tc.src, commands, symbols)
		if err == nil || !slices.Equal(got, tc.want) {
			t.Errorf("%q:\n  err %v\n  got  %q\n  want %q", tc.src, err, got, tc.want)
		}
	}
}

// TestCompile_DiscardedValueIsNoWarning: a statement whose value is discarded
// compiles without a word. The warning "Value is discarded." came to the
// compiler after the 0.9.4 this pin bundles (TypeChecking.ts:430-433 there
// only visits the expression). RUN over the same sources (fixture vectors
// n-discard, n-hdr-04, n-hdr-44): the first two are accepted and nothing is
// printed; the third is rejected with its one error. goscape printed the
// warning for each discarded value.
func TestCompile_DiscardedValueIsNoWarning(t *testing.T) {
	commands := []string{"[command,map_clock]()(int)", "[command,mes](string $text)"}
	for _, tc := range []struct {
		src  string
		want []string
	}{
		{"[proc,t]\ncalc(1 + 1);\nmap_clock;\n(5);\n\"a\";\n~u;\n\n[proc,u]()(int)\nreturn(1);\n", nil},
		{"[proc,t]()(5);\nmes(\"a\");\n", nil},
		{"[proc,t](int $i)(foo)(1);\nmes(\"a\");\n", []string{"1:18: ERROR: 'foo' is not a valid type."}},
	} {
		got, err := compileOneSource(t, tc.src, commands, nil)
		if (err == nil) != (tc.want == nil) || !slices.Equal(got, tc.want) {
			t.Errorf("%q:\n  err %v\n  got  %q\n  want %q", tc.src, err, got, tc.want)
		}
	}
}

// TestCompile_CharactersOutsideASCII: positions and char literals around
// characters of more than one byte. From a RUN of the bundled runescript
// 0.9.4 over the same sources (fixture vectors n-str-col1, n-str-col2,
// n-chr-02, n-chr-03): a diagnostic's column counts characters; `'é'` is a
// char; `'😀'` — two UTF-16 units — ends the compile in AstBuilder's throw.
func TestCompile_CharactersOutsideASCII(t *testing.T) {
	commands := []string{"[command,mes](string $text)"}
	for _, src := range []string{"[proc,t]\nmes(\"é\");foo(1);\n", "[proc,t]\nmes(\"😀\");foo(1);\n"} {
		got, err := compileOneSource(t, src, commands, nil)
		if want := []string{"2:10: ERROR: 'foo' cannot be resolved to a command."}; err == nil || !slices.Equal(got, want) {
			t.Errorf("%q:\n  err %v\n  got  %q\n  want %q", src, err, got, want)
		}
	}
	if got, err := compileOneSource(t, "[proc,t]\ndef_char $c = 'é';\n", commands, nil); err != nil {
		t.Errorf("'é': %v %q, want it to compile", err, got)
	}
	_, err := compileOneSource(t, "[proc,t]\ndef_char $c = '😀';\n", commands, nil)
	if internal, ok := errors.AsType[*InternalError](err); !ok || internal.Value != "invalid character literal: text='😀', cleaned=😀" {
		t.Errorf("'😀': err %v, want the reference's throw", err)
	}
}

// TestCompile_InvalidStringEscape: a backslash in a string that begins none
// of `\\`, `\"`, `\<` is the first syntax error, at the backslash. The
// positions are those of the bundled runescript 0.9.4, RUN on the same
// sources (fixture vectors n-str-00, n-str-08, n-str-17, n-str-18,
// n-str-bsnl; the last source, which ends in the backslash, was run by
// hand); the wording is the parser generator's and is not held. goscape
// compiled the first, reported the line end before the backslash in the next
// three, and did not return from the last two.
func TestCompile_InvalidStringEscape(t *testing.T) {
	commands := []string{"[command,mes](string $text)"}
	for _, tc := range []struct{ src, want string }{
		{"[proc,t](int $i)\nmes(\"a\\'b\");\n", "2:7: SYNTAX_ERROR: "},
		{"[proc,t](int $i)\nmes(\"a\\);\n", "2:7: SYNTAX_ERROR: "},
		{"[proc,t](int $i)\nmes(\"a\\b<\");\n", "2:7: SYNTAX_ERROR: "},
		{"[proc,t](int $i)\nmes(\"\\);\n", "2:6: SYNTAX_ERROR: "},
		{"[proc,t](int $i)\nmes(\"a\\\nb\");\n", "2:7: SYNTAX_ERROR: "},
		{"[proc,t](int $i)\nmes(\"a\\", "2:7: SYNTAX_ERROR: "},
	} {
		diags, err := compileOneSource(t, tc.src, commands, nil)
		if err == nil || len(diags) == 0 || !strings.HasPrefix(diags[0], tc.want) {
			t.Errorf("%q:\n  err %v\n  diagnostics %q\n  want the first to begin %q", tc.src, err, diags, tc.want)
		}
	}
}

// TestCompile_SwitchTypeIsThePrePass: the diagnostics of a switch's type —
// a name that is no type, a type no switch may be over — are reported by the
// pass that registers the scripts, before anything the type checker says of
// any script, and a switch over no type has the type `error`: a constant as
// its case key is not "Unable to infer type". The diagnostics, in their
// order, are from a RUN of the bundled runescript 0.9.4 over the same
// sources (fixture vectors n-sw-ord1, n-sw-ord2, n-sw-19). goscape reported
// the type in the type checker, in source order, and the constant.
func TestCompile_SwitchTypeIsThePrePass(t *testing.T) {
	symbols := map[string]*CompilerTypeInfo{"constant": {Map: map[string]string{"myconst": "5"}}}
	for _, tc := range []struct {
		src  string
		want []string
	}{
		{"[proc,t](int $i)\ndef_int $x = \"a\";\nswitch_idk ($i) {\n    case default : return;\n}\n", []string{
			"3:1: ERROR: 'idk' is not a valid type.",
			"2:14: ERROR: Type mismatch: 'string' was given but 'int' was expected.",
		}},
		{"[proc,t](int $i)\ndef_int $x = \"a\";\n\n[proc,u](int $i)\nif ($i = 1) {\n    switch_idk ($i) {\n        case ^myconst :\n            switch_string ($i) {\n                case default : return;\n            }\n    }\n}\n$j = 1;\n", []string{
			"6:5: ERROR: 'idk' is not a valid type.",
			"8:13: ERROR: 'string' is not allowed within a switch statement.",
			"2:14: ERROR: Type mismatch: 'string' was given but 'int' was expected.",
			"8:28: ERROR: Type mismatch: 'int' was given but 'string' was expected.",
			"13:1: ERROR: '$j' cannot be resolved to a local variable.",
		}},
		{"[proc,t](int $i)\nswitch_idk ($nosuch) {\n    case ^myconst : return;\n}\n\n[proc,two]()(int, int)\nreturn(1, 2);\n\n[proc,none]\n", []string{
			"2:1: ERROR: 'idk' is not a valid type.",
			"2:13: ERROR: '$nosuch' cannot be resolved to a local variable.",
		}},
	} {
		got, err := compileOneSource(t, tc.src, nil, symbols)
		if err == nil || !slices.Equal(got, tc.want) {
			t.Errorf("%q:\n  err %v\n  got  %q\n  want %q", tc.src, err, got, tc.want)
		}
	}
}
