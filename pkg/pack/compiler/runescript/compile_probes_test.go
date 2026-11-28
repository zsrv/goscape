package runescript

import (
	"bytes"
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

// The tests of this file each hold one class of source to what the compiler
// this pin runs — the Kotlin RuneScriptCompiler.jar — made of it. Every
// expected diagnostic, column and exception text is from a RUN of that jar
// over the same source (the probe vectors n-* and o-* of the literal
// fixture, see ../literal_vectors_ref_test.go), not from reading it.

var (
	probeHeader     = regexp.MustCompile(`(?m)^\[[^\]\n]*\]`)
	probeDiagnostic = regexp.MustCompile(`(?m)^.*t\.rs2:(\d+:\d+: [A-Z_]+: .*)$`)
	probeSyntaxPos  = regexp.MustCompile(`^\d+:\d+: SYNTAX_ERROR`)
)

// compileProbe runs the whole pipeline over t.rs2 = src beside an engine.rs2
// declaring the given commands, with the given symbols (the command and
// script tables are filled in), and returns the diagnostics it printed, each
// cut to `line:column: KIND: text`, and Compile's error.
func compileProbe(t *testing.T, src string, commands []string, symbols map[string]*CompilerTypeInfo) ([]string, error) {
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
	for _, m := range probeHeader.FindAllString(src, -1) {
		if !slices.Contains(slices.Collect(maps.Values(scripts.Map)), m) {
			scripts.Map[strconv.Itoa(len(scripts.Map))] = m
		}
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
	for _, m := range probeDiagnostic.FindAllStringSubmatch(printed.String(), -1) {
		diags = append(diags, m[1])
	}
	return diags, err
}

// probeCase is one source and what the jar made of it: `want` holds its
// diagnostics (a rejected source), or the one line `throw: <class: message>`
// (the JVM died with that exception), or nothing (it compiled).
type probeCase struct {
	src  string
	want []string
}

// checkProbes compiles each case and holds goscape to the jar's verdict and
// diagnostics — for a syntax error to the position of the first one only,
// the wording being ANTLR's.
func checkProbes(t *testing.T, cases []probeCase, commands []string, symbols map[string]*CompilerTypeInfo) {
	t.Helper()
	for _, tc := range cases {
		got, err := compileProbe(t, tc.src, commands, symbols)
		if internal, ok := errors.AsType[*InternalError](err); ok {
			got = []string{"throw: " + fmt.Sprint(internal.Value)}
		} else if err == nil {
			got = nil
		}
		ok := slices.Equal(got, tc.want)
		if !ok && len(tc.want) > 0 && len(got) > 0 && probeSyntaxPos.MatchString(tc.want[0]) {
			ok = probeSyntaxPos.FindString(got[0]) == probeSyntaxPos.FindString(tc.want[0])
		}
		if !ok {
			t.Errorf("%q (err %v)\n  goscape: %q\n  the jar: %q", tc.src, err, got, tc.want)
		}
	}
}

// probeSymbols: the symbols the probe sources name, as the 245.2 content has
// them.
func probeSymbols() map[string]*CompilerTypeInfo {
	return map[string]*CompilerTypeInfo{
		"enum":     {Map: map[string]string{"0": "cocktail_guide_title"}},
		"obj":      {Map: map[string]string{"995": "coins"}},
		"constant": {Map: map[string]string{"myconst": "5", "mybig": "4294967298", "mystr": "hi"}},
	}
}

// TestProbe_EnumKeyWithoutInputType: the key of an `enum(...)` whose input
// type names no type is visited with no hint at all (the jar's
// EnumCommandHandler.typeCheck: `checkArgument(3, inputType)`, inputType
// null); only the tuple the arguments are then checked against falls back to
// `any`. goscape hinted the key `any`: a constant was parsed and typed under
// it — nothing reported for `^myconst`, "'hi' could not be resolved to a
// symbol." for `^mystr`, and a java.lang.NumberFormatException for `^mybig`
// — and `calc(...)` as the key was a type mismatch. Vectors n-enum-01, -15,
// -16, -19, -20, n-enum2-16, o-enum-00, -03, -04, -05.
func TestProbe_EnumKeyWithoutInputType(t *testing.T) {
	const foo = "2:13: ERROR: 'foo' is not a valid type."
	checkProbes(t, []probeCase{
		{"[proc,t]()(obj)\nreturn(enum(foo, obj, cocktail_guide_title, 1));\n", []string{foo}},
		{"[proc,t]()(obj)\nreturn(enum(foo, obj, cocktail_guide_title, foo));\n", []string{foo, "2:45: ERROR: 'foo' could not be resolved to a symbol."}},
		{"[proc,t]()(obj)\nreturn(enum(foo, obj, cocktail_guide_title, ^myconst));\n", []string{foo, "2:45: ERROR: Unable to infer type for '^myconst'."}},
		{"[proc,t]()(obj)\nreturn(enum(foo, obj, cocktail_guide_title, ^mybig));\n", []string{foo, "2:45: ERROR: Unable to infer type for '^mybig'."}},
		{"[proc,t]()(obj)\nreturn(enum(foo, obj, cocktail_guide_title, ^mystr));\n", []string{foo, "2:45: ERROR: Unable to infer type for '^mystr'."}},
		{"[proc,t]()(obj)\nreturn(enum(foo, obj, cocktail_guide_title, ^nosuch));\n", []string{foo, "2:45: ERROR: Unable to infer type for '^nosuch'."}},
		{"[proc,t]()(obj)\nreturn(enum(foo, obj, cocktail_guide_title, calc(^myconst + 1)));\n", []string{foo}},
		{"[proc,t]()(obj)\nreturn(enum(foo, obj, cocktail_guide_title, \"a<^myconst>\"));\n", []string{foo}},
		{"[proc,t]()(obj)\nreturn(enum(5, foo, cocktail_guide_title, ^myconst));\n", []string{
			"2:13: ERROR: Type reference expected.",
			"2:16: ERROR: 'foo' is not a valid type.",
			"2:43: ERROR: Unable to infer type for '^myconst'.",
		}},
		// the input type resolves: the key is hinted with it
		{"[proc,t]()(obj)\nreturn(enum(int, foo, cocktail_guide_title, ^myconst));\n", []string{"2:18: ERROR: 'foo' is not a valid type."}},
	}, []string{"[command,enum]"}, probeSymbols())
}

// TestProbe_TypeOfAnyPrintsItsInner: the wrapper of `any` — what an enum
// call's type arguments are checked against when they name no type — prints
// as "type<any>" in the jar (MetaType$Type builds "type<${inner}>"
// unconditionally). goscape printed "type", as the later TypeScript compilers
// do. Vectors n-enum-nokey, n-enum-proc.
func TestProbe_TypeOfAnyPrintsItsInner(t *testing.T) {
	checkProbes(t, []probeCase{
		{"[proc,t]()(obj)\nreturn(enum(foo, obj, cocktail_guide_title));\n", []string{
			"2:13: ERROR: 'foo' is not a valid type.",
			"2:8: ERROR: Type mismatch: 'error,type<obj>,enum' was given but 'type<any>,type<obj>,enum,any' was expected.",
		}},
		{"[proc,t]()(obj)\nreturn(enum(foo, obj, cocktail_guide_title, ~two));\n\n[proc,two]()(int, int)\nreturn(1, 2);\n", []string{
			"2:13: ERROR: 'foo' is not a valid type.",
			"2:8: ERROR: Type mismatch: 'error,type<obj>,enum,int,int' was given but 'type<any>,type<obj>,enum,any' was expected.",
		}},
	}, []string{"[command,enum]"}, probeSymbols())
}
