// pkg/pack/compiler/runescript/compile_test.go
package runescript

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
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

	// script.dat: BE32(lastID+1) + BE32(jagFileVersion=27) + helper blob.
	if got := binary.BigEndian.Uint32(dat[0:4]); got != 1 {
		t.Errorf("script.dat[0:4] lastID+1 = %d, want 1", got)
	}
	if got := binary.BigEndian.Uint32(dat[4:8]); got != 27 {
		t.Errorf("script.dat[4:8] jagFileVersion = %d, want 27", got)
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

// TestCompile_WriterThrowIsAnError: what the server writer cannot encode it
// throws in TS — `Not supported.` for a long constant
// (BinaryScriptWriter.writePushConstantLong), `Unsupported local variable
// type: [object Object].` for a long local — and that Error leaves
// CompileServerScript for packAll's caller to report. RUN on the compiler
// this pin bundles (@lostcityrs/runescript 0.9.6, through
// tools/pack/Compiler.ts @2e3bcf43): the sources below end in exactly these
// throws, text for text, with no script.dat written (fixture vectors
// t-long-ret, z-long-02). (At 0.9.6 an integer literal is always an int, so
// a literal cannot reach the writer as a long; the default return of a long
// proc does.)
//
// Here the same thing arrives as an *InternalError from Compile. It used to be
// a Go panic, which exits goscape-cli with a stack trace and, in the
// in-process rebuild, would take the game server with it; then an
// *InternalError worded goscape's way for the two long throws.
func TestCompile_WriterThrowIsAnError(t *testing.T) {
	for name, tc := range map[string]struct{ src, want string }{
		"long constant": {"[proc,t]()(long)\n\n[proc,u]\nreturn;\n", "Not supported."},
		"long local":    {"[proc,t](long $l)\n~u($l);\n\n[proc,u](long $l)\nreturn;\n", "Unsupported local variable type: [object Object]."},
		// A switch case key the writer cannot encode: an integer literal
		// outside the int range (the reference's range-checked
		// switchBuffer.writeInt32BE; an operand would be wrapped) and a key
		// that is neither a number nor a symbol (idProvider.get). RUN, same
		// compiler, same texts — testdata/literals254 p-int-switch-big,
		// x-switch-12, x-switch-25, x-switch-31.
		"switch key out of range":     {"[proc,t](int $i)\nswitch_int ($i) {\n  case 4294967297 : return;\n}\n\n[proc,u]\nreturn;\n", `The value of "value" is out of range. It must be >= -2147483648 and <= 2147483647. Received 4294967297`},
		"switch key hex out of range": {"[proc,t](int $i)\nswitch_int ($i) {\n  case 0x80000000 : return;\n}\n\n[proc,u]\nreturn;\n", `The value of "value" is out of range. It must be >= -2147483648 and <= 2147483647. Received 2147483648`},
		"switch key boolean":          {"[proc,t](boolean $b)\nswitch_boolean ($b) {\n  case true : return;\n}\n\n[proc,u]\nreturn;\n", "Unable to find id for 'true'."},
		"switch key char":             {"[proc,t](char $c)\nswitch_char ($c) {\n  case 'a' : return;\n}\n\n[proc,u]\nreturn;\n", "Unable to find id for 'a'."},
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
			if !ok || fmt.Sprint(internal.Value) != tc.want {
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
		Features:    semantics.StrictFeatureLevel{},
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
// argument that resolves to no param, as the bundled @lostcityrs/runescript
// 0.9.6 says it. The expected diagnostics are from a RUN of that compiler
// over the same sources (fixture vectors z-ocparam-param-15, z-npcparam-00,
// z-ocparam-param-09): the unresolved name is reported and then, at the
// call, "Param return type was not able to be found."
// (ParamCommandHandler.typeCheck), which goscape left out; an argument of
// another type is a mismatch and nothing more.
func TestCompile_ParamCommandDiagnostics(t *testing.T) {
	commands := []string{"[command,oc_param](obj $obj, param $param)(any)", "[command,npc_param](param $param)(any)"}
	symbols := map[string]*CompilerTypeInfo{"obj": {Map: map[string]string{"995": "coins"}}}
	for _, tc := range []struct {
		src  string
		want []string
	}{
		{"[proc,t]()(namedobj)\nreturn(oc_param(coins, foo));\n", []string{
			"2:24: ERROR: 'foo' could not be resolved to a symbol.",
			"2:8: ERROR: Param return type was not able to be found.",
		}},
		{"[proc,t]()(string)\nreturn(npc_param(0));\n", []string{
			"2:18: ERROR: '0' could not be resolved to a symbol.",
			"2:8: ERROR: Param return type was not able to be found.",
		}},
		{"[proc,t]()(namedobj)\nreturn(oc_param(coins, true));\n", []string{
			"2:8: ERROR: Type mismatch: 'namedobj,boolean' was given but 'obj,param' was expected.",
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
// expected message is from a RUN of @lostcityrs/runescript 0.9.6 over the
// same source (fixture vectors d-dbrow-debugproc, d-long-debugproc,
// d-queue-debugproc, d-intarray-debugproc, u-queue-softtimer,
// u-param-enumin). goscape compiled the first five — a debugproc's parameter
// code went in as the first UTF-8 byte or was skipped — and worded the
// last one its own way.
func TestCompile_TypeCodeThrows(t *testing.T) {
	commands := []string{"[command,mes](string $text)", "[command,softtimer]", "[command,enum]"}
	symbols := map[string]*CompilerTypeInfo{
		"enum": {Map: map[string]string{"0": "cocktail_guide_title"}},
	}
	for _, tc := range []struct{ src, want string }{
		{"[debugproc,d](dbrow $v)\nmes(\"a\");\n", `The value of "value" is out of range. It must be >= -128 and <= 127. Received 208`},
		{"[debugproc,d](long $v)\nmes(\"a\");\n", `The value of "value" is out of range. It must be >= -128 and <= 127. Received 207`},
		{"[debugproc,d](queue $v)\nmes(\"a\");\n", "MetaType has no character representation."},
		{"[debugproc,d](intarray $v)\nmes(\"a\");\n", "ArrayType has no character representation."},
		{"[proc,t](queue $v)\nsofttimer(st, 1, $v, $v);\n\n[softtimer,st](queue $a, queue $b)\n", "MetaType has no character representation."},
		{"[proc,t](param $v)\nmes(enum(param, string, cocktail_guide_title, $v));\n", "Type has chno code: [object Object]."},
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
// runescript 0.9.6, RUN on the same two sources (fixture vectors s-str-18,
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

// TestCompile_SwitchOverNoType: `switch_<name>` where the name is no type.
// The bundled runescript 0.9.6 reports "'<name>' is not a valid type." and
// then checks the condition and every case key against the null it found for
// the type, which ends in a TypeError unless what is checked is itself an
// error (semantics.checkTypeMatchNoType). Every row is from a RUN of that
// compiler under bun over the same source (fixture vectors t-idk-switch,
// n-sw-03, n-sw-01, n-sw-00, n-sw-02): the thrown text, or the diagnostics.
// goscape reported "'idk' is not a valid type." for all of them.
func TestCompile_SwitchOverNoType(t *testing.T) {
	const two = "\n[proc,two]()(int, int)\nreturn(1, 2);\n"
	for _, tc := range []struct {
		src   string
		throw string
		diags []string
	}{
		{src: "[proc,t](int $i)\nswitch_idk ($i) {\n    case default : return;\n}\n", throw: semantics.NoSwitchTypeInError},
		{src: "[proc,t](int $i)\nswitch_idk (~two) {\n    case default : return;\n}\n" + two, throw: semantics.NoSwitchTypeRepresentationError},
		// the condition is an error, the key is not
		{src: "[proc,t](int $i)\nswitch_idk ($nosuch) {\n    case 1 : return;\n}\n", throw: semantics.NoSwitchTypeInError},
		{src: "[proc,t](int $i)\nswitch_idk ($nosuch) {\n    case default : return;\n}\n", diags: []string{
			"2:1: ERROR: 'idk' is not a valid type.",
			"2:13: ERROR: '$nosuch' cannot be resolved to a local variable.",
		}},
		{src: "[proc,t](int $i)\nswitch_idk ($nosuch) {\n    case foo : return;\n}\n", diags: []string{
			"2:1: ERROR: 'idk' is not a valid type.",
			"2:13: ERROR: '$nosuch' cannot be resolved to a local variable.",
			"3:10: ERROR: 'foo' could not be resolved to a symbol.",
		}},
	} {
		diags, err := compileOneSource(t, tc.src, nil, nil)
		if tc.throw != "" {
			if internal, ok := errors.AsType[*InternalError](err); !ok || internal.Value != tc.throw {
				t.Errorf("%q:\n  err %v (diagnostics %q)\n  want an *InternalError of %q", tc.src, err, diags, tc.throw)
			}
		} else if err == nil || !slices.Equal(diags, tc.diags) {
			t.Errorf("%q:\n  err %v\n  got  %q\n  want %q", tc.src, err, diags, tc.diags)
		}
	}
}

// TestCompile_EnumKeyWithoutInputType: the key of an `enum(...)` whose input
// type names no type is checked without a hint (EnumCommandHandler.typeCheck:
// `checkArgument(3, inputType)` with inputType undefined). The diagnostics
// are from a RUN of the bundled runescript 0.9.6 over the same sources
// (fixture vectors z-enum-in-15, n-enum-16, n-enum-15). goscape hinted the
// key `any`, under which the constant of the second was typed and nothing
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
	} {
		got, err := compileOneSource(t, tc.src, commands, symbols)
		if err == nil || !slices.Equal(got, tc.want) {
			t.Errorf("%q:\n  err %v\n  got  %q\n  want %q", tc.src, err, got, tc.want)
		}
	}
}

// TestCompile_CharactersOutsideASCII: positions and char literals around
// characters of more than one byte. From a RUN of the bundled runescript
// 0.9.6 over the same sources (fixture vectors n-str-col1, n-str-col2,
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
