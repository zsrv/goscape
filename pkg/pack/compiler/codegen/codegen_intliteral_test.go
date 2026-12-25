package codegen

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/zsrv/goscape/pkg/pack/compiler/diagnostics"
	"github.com/zsrv/goscape/pkg/pack/compiler/parser"
	"github.com/zsrv/goscape/pkg/pack/compiler/semantics"
	"github.com/zsrv/goscape/pkg/pack/compiler/symbol"
	"github.com/zsrv/goscape/pkg/pack/compiler/trigger"
	typ "github.com/zsrv/goscape/pkg/pack/compiler/type"
)

// compileSnippet parses, registers, type-checks and — when nothing was
// reported — generates src. It returns, per script, the constants pushed in
// order ("int:5", "string:1F", "long:5") and the formatted diagnostics.
func compileSnippet(t *testing.T, src string) (pushes map[string][]string, diags []string) {
	t.Helper()
	tm := typ.NewTypeManager()
	for _, p := range typ.PrimitiveAll {
		_ = tm.RegisterByRepresentation(p)
	}
	// Two of the compiler's core checkers (TS ScriptCompiler.ts:129-140):
	// equal types, and error on either side so one error is reported once.
	tm.AddTypeChecker(func(left, right typ.Type) bool { return left == typ.MetaError || right == typ.MetaError })
	tm.AddTypeChecker(func(left, right typ.Type) bool { return left == right })
	trm := trigger.NewTriggerManager()
	_ = trm.RegisterTrigger(makeProcTrigger())
	root := symbol.NewSymbolTable(nil)
	d := &diagnostics.Diagnostics{}

	p := parser.NewScriptFileParser(src, "test.rs2")
	p.AddErrorListener(diagnostics.NewParserErrorListener("test.rs2", d))
	sf := p.ParseScriptFile()
	if sf == nil {
		t.Fatalf("parse failed (nil ScriptFile)")
	}
	handlers := map[string]semantics.DynamicCommandHandler{}
	semantics.NewScriptRegistration(tm, trm, root, d, semantics.StrictFeatureLevel{}).Visit(sf)
	semantics.NewTypeChecker(tm, trm, root, handlers, d, semantics.StrictFeatureLevel{}).Visit(sf)

	pushes = map[string][]string{}
	if !d.HasErrors() {
		cg := NewCodeGenerator(root, handlers, d)
		cg.Visit(sf)
		for _, rs := range cg.Scripts() {
			for _, b := range rs.Blocks {
				for _, in := range b.Instructions {
					switch in.Opcode {
					case PushConstantInt:
						pushes[rs.FullName] = append(pushes[rs.FullName], fmt.Sprintf("int:%v", in.Operand))
					case PushConstantString:
						pushes[rs.FullName] = append(pushes[rs.FullName], fmt.Sprintf("string:%v", in.Operand))
					case PushConstantLong:
						pushes[rs.FullName] = append(pushes[rs.FullName], fmt.Sprintf("long:%v", in.Operand))
					}
				}
			}
		}
	}
	for _, diag := range d.List() {
		diags = append(diags, fmt.Sprintf("%d: %s", diag.SourceLocation.Line, fmt.Sprintf(diag.Message, diag.MessageArgs...)))
	}
	return pushes, diags
}

// TestIntegerLiteral_ReferenceCompilerVectors: how @lostcityrs/runescript
// 0.9.7 — the compiler the rev-274 pin bundles — treats an integer literal
// (RuneScriptTS dfa9910: the parser keeps the text, type checking gives it a
// value). Every expectation below is what that compiler did when RUN, through
// Engine-TS's own tools/pack/Compiler.ts, over the same source: the constants
// are read back from the script.dat it wrote, the diagnostics are its output.
//
// goscape converted in the parser (runescript 0.9.6): a string-hinted literal
// pushed its decimal value ("31" for 0x1F, "7" for 007) and failed to parse
// when it did not fit an int; any literal equal to 0 or 1 passed as a boolean;
// an out-of-range literal was a syntax error that stopped the compile before
// type checking.
func TestIntegerLiteral_ReferenceCompilerVectors(t *testing.T) {
	const outOfRangeInt = "Integer value is out of range for type 'int'."
	const notBoolean = "Type mismatch: 'int' was given but 'boolean' was expected."
	for _, tc := range []struct {
		name   string
		src    string
		pushes []string // of [proc,t]
		diags  []string
	}{
		{
			name: "a string-hinted literal pushes its text as written",
			src: "[proc,t]\ndef_string $a = 0x1F;\ndef_string $b = 007;\ndef_string $c = -5;\ndef_string $d = 0b11;\n" +
				"def_string $e = 0XaB;\ndef_string $f = -0;\ndef_string $g = 99999999999999999999;\n",
			pushes: []string{"string:1F", "string:007", "string:-5", "string:11", "string:aB", "string:-0", "string:99999999999999999999"},
		},
		{
			name: "int values: decimal is signed, hex and binary are bit patterns",
			src: "[proc,t]\ndef_int $a = 2147483647;\ndef_int $b = -2147483648;\ndef_int $c = 0xffffffff;\ndef_int $d = 0X7fFFffFF;\n" +
				"def_int $e = 0b101;\ndef_int $f = 0b11111111111111111111111111111111;\ndef_int $g = 007;\ndef_int $h = -0;\n" +
				"def_int $i = 0x80000000;\ndef_int $j = 0x0;\n",
			pushes: []string{"int:2147483647", "int:-2147483648", "int:-1", "int:2147483647", "int:5", "int:-1", "int:7", "int:0", "int:-2147483648", "int:0"},
		},
		{
			name: "out of range is a type-checking error, reported with the others",
			src: "[proc,t]\ndef_int $a = 2147483648;\ndef_int $b = -2147483649;\ndef_int $c = 0x100000000;\n" +
				"def_int $d = 0b100000000000000000000000000000000;\ndef_boolean $e = 01;\ndef_int $f = 5;\n",
			diags: []string{"2: " + outOfRangeInt, "3: " + outOfRangeInt, "4: " + outOfRangeInt, "5: " + outOfRangeInt, "6: " + notBoolean},
		},
		{
			name:  "a literal of any length parses",
			src:   "[proc,t]\ndef_int $x = 99999999999999999999999999;\n",
			diags: []string{"2: " + outOfRangeInt},
		},
		{
			name:   "boolean: the decimal texts 0 and 1",
			src:    "[proc,t]\ndef_boolean $b = 1;\ndef_boolean $c = 0;\n",
			pushes: []string{"int:1", "int:0"},
		},
		{name: "boolean: not 0x1", src: "[proc,t]\ndef_boolean $b = 0x1;\n", diags: []string{"2: " + notBoolean}},
		{name: "boolean: not 0b0", src: "[proc,t]\ndef_boolean $b = 0b0;\n", diags: []string{"2: " + notBoolean}},
		{name: "boolean: not -0", src: "[proc,t]\ndef_boolean $b = -0;\n", diags: []string{"2: " + notBoolean}},
		{name: "boolean: not 2", src: "[proc,t]\ndef_boolean $b = 2;\n", diags: []string{"2: " + notBoolean}},
		{
			name:   "arithmetic operands",
			src:    "[proc,t]\ndef_int $y = calc(0x10 + 007 * -3);\n",
			pushes: []string{"int:16", "int:7", "int:-3"},
		},
		{
			// The reference stops here with `Not supported.`, thrown by its
			// server writer for the PushConstantLong the literal became.
			name:   "a long-hinted literal is a long constant",
			src:    "[proc,t]\n~u(5);\n\n[proc,u](long $l)\nreturn;\n",
			pushes: []string{"long:5"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pushes, diags := compileSnippet(t, tc.src)
			if !slices.Equal(diags, tc.diags) {
				t.Errorf("diagnostics:\n got  %q\n want %q", diags, tc.diags)
			}
			if got := pushes["[proc,t]"]; !slices.Equal(got, tc.pushes) {
				t.Errorf("constants pushed:\n got  %q\n want %q", got, tc.pushes)
			}
		})
	}
}

// TestIntegerLiteral_LongRange: a literal hinted long is checked against the
// long range, not the int one (TS parseNumericValue, TypeChecking.ts
// L1126-1146 @ runescript 0.9.7). RUN on the reference: `def_long $l =
// 9223372036854775808;` and `= 0x10000000000000000;` report "Integer value is
// out of range for type 'long'.", `= 9223372036854775807;` does not. (The
// reference also rejects every def_long — 'long' is not allowed to be declared
// in the server compiler — which this bare fixture does not model.)
func TestIntegerLiteral_LongRange(t *testing.T) {
	const outOfRangeLong = "2: Integer value is out of range for type 'long'."
	for src, wantErr := range map[string]bool{
		"9223372036854775808":  true,
		"0x10000000000000000":  true,
		"-9223372036854775809": true,
		"9223372036854775807":  false,
		"-9223372036854775808": false,
		"0xffffffffffffffff":   false,
	} {
		_, diags := compileSnippet(t, "[proc,t]\ndef_long $l = "+src+";\n")
		if got := slices.Contains(diags, outOfRangeLong); got != wantErr {
			t.Errorf("%s: out-of-range reported = %v, want %v (diagnostics %q)", src, got, wantErr, diags)
		}
	}
	pushes, diags := compileSnippet(t, "[proc,t]\ndef_long $a = 9223372036854775807;\ndef_long $b = 0xffffffffffffffff;\n")
	if want := []string{"long:9223372036854775807", "long:-1"}; len(diags) != 0 || !slices.Equal(pushes["[proc,t]"], want) {
		t.Errorf("got %q (diagnostics %q), want %q", pushes["[proc,t]"], diags, want)
	}
}

// TestDeclaration_LongDefaultsToZero: an uninitialised long starts at 0L
// (runescript 0.9.7, RuneScriptTS 88147d0; -1 before). By reading: the
// reference's server compiler rejects def_long outright, so nothing it can
// run reaches this.
func TestDeclaration_LongDefaultsToZero(t *testing.T) {
	pushes, diags := compileSnippet(t, "[proc,t]\ndef_long $l;\n")
	if want := []string{"long:0"}; len(diags) != 0 || !slices.Equal(pushes["[proc,t]"], want) {
		t.Errorf("got %q (diagnostics %q), want %q", pushes["[proc,t]"], strings.Join(diags, "; "), want)
	}
}
