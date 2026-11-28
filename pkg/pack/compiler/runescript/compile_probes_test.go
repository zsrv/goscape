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
	"time"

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
	return compileProbeIn(t, t.TempDir(), src, commands, symbols)
}

// compileProbeIn is compileProbe in the given directory: the sources go to
// tmp/scripts, script.dat and script.idx to tmp/pack.
func compileProbeIn(t *testing.T, tmp, src string, commands []string, symbols map[string]*CompilerTypeInfo) ([]string, error) {
	t.Helper()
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
		// the feature level every compile of the server runs with
		// (compiler.ServerFeatures: the jar's)
		Features: semantics.StrictFeatureLevel{DisableOverlayInterfaceProtection: true, DisableStaticLabelArgPropagation: true},
		Writer:   WriterConfig{Jag: &JagWriterConfig{Output: filepath.Join(tmp, "pack")}},
		Handler:  &diagnostics.BaseDiagnosticsHandler{Out: &printed},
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

// TestProbe_SwitchOverNoType: `switch_<name>` where the name is no type is a
// diagnostic in the jar, "'<name>' is not a valid type." — not an exception
// (the later TypeScript compilers die there with a TypeError). It is reported
// by the first pass (PreTypeChecking.visitSwitchStatement), so it stands
// before every diagnostic of the type checker, whatever the line; and the
// switch then has the type `error`, with which the condition and every key
// are hinted: a constant reference under it is `error` without a word, even
// one that names no constant. goscape reported in the type checker, in
// statement order, and hinted nothing ("Unable to infer type for '^name'.").
// Vectors n-sw-00, -02, -05, -19, -20, -23, n-sw-two, n-sw-nested,
// n-sw-string, o-sw-00, -02, -03, -04, -09, -11, -16, o-sw-order.
func TestProbe_SwitchOverNoType(t *testing.T) {
	const (
		idk    = "2:1: ERROR: 'idk' is not a valid type."
		nosuch = "2:13: ERROR: '$nosuch' cannot be resolved to a local variable."
	)
	sw := func(cond, body string) string {
		return "[proc,t](int $i)\nswitch_idk (" + cond + ") {\n    " + body + "\n}\n"
	}
	checkProbes(t, []probeCase{
		{sw("$nosuch", "case default : return;"), []string{idk, nosuch}},
		{sw("$nosuch", "case foo : return;"), []string{idk, nosuch, "3:10: ERROR: 'foo' could not be resolved to a symbol."}},
		{sw("$nosuch", "case $i : return;\n    case 1 : return;"), []string{idk, nosuch, "3:10: ERROR: Switch case value is not a constant expression."}},
		{sw("$nosuch", "case ^myconst : return;"), []string{idk, nosuch}},
		{sw("$nosuch", "case ^nosuch : return;"), []string{idk, nosuch}},
		{sw("$nosuch", "case default : return;\n    case default : return;"), []string{idk, nosuch, "4:5: ERROR: Duplicate default label."}},
		{sw("^myconst", "case default : return;"), []string{idk}},
		{sw("$i", `case 1, ^myconst, "a", coins, ^nosuch : return;`), []string{idk}},
		{sw("$i", "case foo : return;\n    case ^mystr : return;\n    case ^mybig : return;"), []string{idk, "3:10: ERROR: 'foo' could not be resolved to a symbol."}},
		{sw("(^myconst)", "case (^myconst) : return;"), []string{idk, "3:10: ERROR: Switch case value is not a constant expression."}},
		{"[proc,t](int $i)\nswitch_idk ($i) {\n    case default : return;\n}\nswitch_foo ($i) {\n    case default : return;\n}\n", []string{
			idk, "5:1: ERROR: 'foo' is not a valid type.",
		}},
		{"[proc,t](int $i)\nswitch_int ($i) {\n    case ^myconst :\n        switch_idk (^myconst) {\n            case ^nosuch : return;\n        }\n}\n", []string{
			"4:9: ERROR: 'idk' is not a valid type.",
		}},
		{"[proc,t](string $s)\nswitch_string ($s) {\n    case \"a\" : return;\n}\n", []string{
			"2:1: ERROR: 'string' is not allowed within a switch statement.",
		}},
		// the first pass reports before the type checker does
		{"[proc,t](int $i)\ndef_int $x = \"a\";\nswitch_idk ($i) {\n    case default : return;\n}\ndef_int $y = \"b\";\n", []string{
			"3:1: ERROR: 'idk' is not a valid type.",
			"2:14: ERROR: Type mismatch: 'string' was given but 'int' was expected.",
			"6:14: ERROR: Type mismatch: 'string' was given but 'int' was expected.",
		}},
		{"[proc,t](int $i)\ndef_idk $v = ^myconst;\nswitch_idk ($v) {\n    case default : return;\n}\n", []string{
			"3:1: ERROR: 'idk' is not a valid type.",
			"2:1: ERROR: 'idk' is not a valid type.",
		}},
		{"[proc,t](int $i)\ndef_int $x = \"a\";\n\n[proc,u](int $i)\nswitch_idk ($i) {\n    case default : return;\n}\n\n[proc,v](int $i)\ndef_int $x = \"a\";\n", []string{
			"5:1: ERROR: 'idk' is not a valid type.",
			"2:14: ERROR: Type mismatch: 'string' was given but 'int' was expected.",
			"10:14: ERROR: Type mismatch: 'string' was given but 'int' was expected.",
		}},
	}, nil, probeSymbols())
}

// TestProbe_ParenthesisAfterHeader: a `(` after a script's header opens the
// parameter list only as `()` or before `type $`, and a second `(` opens the
// return-type list only as `()` or before an IDENTIFIER followed by `,` or
// `)`; otherwise it is the script's first statement, an expression in
// parentheses (the jar's grammar is `('(' parameterList? ')' ('(' typeList?
// ')')?)? statement*`, and ANTLR looks ahead until one reading is left).
// goscape took `(` + a type token for a parameter list and a second `(` + an
// IDENTIFIER for a type list. Each source is the header followed by
// `mes("a");` on line 2. Vectors n-hdr-00 … n-hdr-47, o-hdr-00 … o-hdr-22.
func TestProbe_ParenthesisAfterHeader(t *testing.T) {
	var cases []probeCase
	for _, tc := range []struct {
		header string
		want   []string
	}{
		// a statement in parentheses: the script compiles
		{"()(5);", nil},
		{`()("a");`, nil},
		{"(int $i)(tostring($i));", nil},
		{"()(~u);", nil},
		{"()(calc(1));", nil},
		{"()(null);", nil},
		{`("a");`, nil},
		{"(1);", nil},
		{"(int $i)(int)(5);", nil},
		// a parameter list, a type list
		{"()()", nil},
		{"()(int)", nil},
		{"()(int);", nil},
		{"(int $i);", nil},
		{"(int $if)", nil},
		{"()(foo);", []string{"1:12: ERROR: 'foo' is not a valid type."}},
		{"()(foo)", []string{"1:12: ERROR: 'foo' is not a valid type."}},
		// a statement the type checker refuses
		{"(foo);", []string{"1:10: ERROR: 'foo' could not be resolved to a symbol."}},
		{"(foo(1));", []string{"1:10: ERROR: 'foo' cannot be resolved to a command."}},
		{"()(foo(1));", []string{"1:12: ERROR: 'foo' cannot be resolved to a command."}},
		{"()(.foo(1));", []string{"1:12: ERROR: '.foo' cannot be resolved to a command."}},
		{"()($i);", []string{"1:12: ERROR: '$i' cannot be resolved to a local variable."}},
		{"()(^myconst);", []string{"1:12: ERROR: Unable to infer type for '^myconst'."}},
		// a statement without its `;`: the first error is on line 2
		{"(5)", []string{"2:1: SYNTAX_ERROR: missing ';' at 'mes'"}},
		{"(foo)", []string{"2:1: SYNTAX_ERROR: missing ';' at 'mes'"}},
		{"(int)", []string{"2:1: SYNTAX_ERROR: missing ';' at 'mes'"}},
		{"(intarray)", []string{"2:1: SYNTAX_ERROR: missing ';' at 'mes'"}},
		{"(foo(1))", []string{"2:1: SYNTAX_ERROR: missing ';' at 'mes'"}},
		{"()(intarray)", []string{"2:1: SYNTAX_ERROR: missing ';' at 'mes'"}},
		{"()(true)", []string{"2:1: SYNTAX_ERROR: missing ';' at 'mes'"}},
		{"()(int)(int)", []string{"2:1: SYNTAX_ERROR: missing ';' at 'mes'"}},
		{"(foo)(5);", []string{"1:14: SYNTAX_ERROR: missing ';' at '('"}},
		// lists cut short or broken
		{"(int, int)", []string{"1:13: SYNTAX_ERROR: no viable alternative at input '(int,'"}},
		{"(int $i, 5)", []string{"1:18: SYNTAX_ERROR: mismatched input '5' expecting {TYPE_ARRAY, IDENTIFIER}"}},
		{"()(int, 5)", []string{"1:17: SYNTAX_ERROR: mismatched input '5' expecting IDENTIFIER"}},
		{"()(int $i)", []string{"1:16: SYNTAX_ERROR: no viable alternative at input '(int $'"}},
		{"()(int, foo(1));", []string{"1:20: SYNTAX_ERROR: missing ')' at '('"}},
		{"(int $)", []string{"1:15: SYNTAX_ERROR: extraneous input ')' expecting {'if', 'else', 'while', 'default', 'return', 'calc', TYPE_ARRAY, DEF_TYPE, SWITCH_TYPE, HEX_LITERAL, COORD_LITERAL, MAPZONE_LITERAL, BOOLEAN_LITERAL, 'null', IDENTIFIER}"}},
		{"()(intarray, int)", []string{"1:20: SYNTAX_ERROR: mismatched input ',' expecting ')'"}},
		{"()(int))", []string{"1:16: SYNTAX_ERROR: extraneous input ')' expecting {<EOF>, '['}"}},
	} {
		cases = append(cases, probeCase{"[proc,t]" + tc.header + "\nmes(\"a\");\n\n[proc,u]\n", tc.want})
	}
	checkProbes(t, cases, []string{"[command,mes](string $text)", "[command,tostring](int $n)(string)"}, probeSymbols())
}

// TestProbe_NoWarningForAnUnusedValue: the jar has no "Value is discarded."
// warning — its TypeChecking.visitExpressionStatement only visits the
// expression — so a source the jar rejects for another reason prints that
// reason alone. goscape printed the warning of the later TypeScript compilers
// beside it. Vectors n-hdr-44, o-disc-00 … o-disc-07.
func TestProbe_NoWarningForAnUnusedValue(t *testing.T) {
	const mismatch = "3:14: ERROR: Type mismatch: 'string' was given but 'int' was expected."
	var cases []probeCase
	for _, st := range []string{"5;", "(5);", `"a";`, "$i;", "coins;", "calc(1 + 1);", "~foo(1);", "null;"} {
		cases = append(cases, probeCase{"[proc,t](int $i)\n" + st + "\ndef_int $x = \"a\";\n\n[proc,foo](int $x)(int)\nreturn($x);\n", []string{mismatch}})
	}
	cases = append(cases, probeCase{"[proc,t](int $i)(foo)(1);\n", []string{"1:18: ERROR: 'foo' is not a valid type."}})
	checkProbes(t, cases, nil, probeSymbols())
}

// TestProbe_JumpInsideAProcHasNoType: the jar refuses a jump inside a proc
// ("Unable to jump to labels from within a proc.") and returns without giving
// the expression a type; a type that was never set throws when read. So only
// a jump that is a statement of its own is refused with the diagnostic — any
// other use ends the compile in the IllegalStateException below, and nothing
// is printed. goscape reported the diagnostic for every one of them. Vectors
// n-hdr-51, o-hdr-13, o-hdr-14, o-sw-13, o-jump-00 … o-jump-14.
func TestProbe_JumpInsideAProcHasNoType(t *testing.T) {
	const (
		refused = "ERROR: Unable to jump to labels from within a proc."
		thrown  = "throw: java.lang.IllegalStateException: Property 'type' should be initialized before get."
	)
	var cases []probeCase
	for _, tc := range []struct{ stmt, want string }{
		{"@l;", "2:1: " + refused},
		{"@l(1);", "2:1: " + refused},
		{"@nosuch;", "2:1: " + refused},
		{"(@l);", thrown},
		{"((@l));", thrown},
		{"(@l(1));", thrown},
		{"(@nosuch);", thrown},
		{"def_int $x = @l;", thrown},
		{"mes(@l);", thrown},
		{"return(@l);", thrown},
		{"if (@l = 1) {\n    return;\n}", thrown},
		{"def_int $x = calc(@l + 1);", thrown},
		{`mes("<@l>");`, thrown},
		{"~foo(@l);", thrown},
		{"$i = @l;", thrown},
		{"switch_idk (@l) {\n    case default : return;\n}", thrown},
	} {
		cases = append(cases, probeCase{"[proc,t](int $i)\n" + tc.stmt + "\n\n[proc,foo](int $x)(int)\nreturn($x);\n\n[label,l]\n", []string{tc.want}})
	}
	// as the first statement, in parentheses right after the header
	cases = append(cases,
		probeCase{"[proc,t]()(@l);\nmes(\"a\");\n\n[label,l]\n", []string{thrown}},
		probeCase{"[proc,t](@l);\nmes(\"a\");\n\n[label,l]\n", []string{thrown}},
	)
	checkProbes(t, cases, []string{"[command,mes](string $text)"}, probeSymbols())
}

// TestProbe_IntegerTooLong: an integer literal too long for the number type
// is not printed in any form by the jar: its AstBuilder reads the text with
// String.toInt (decimal) or toLong(16) (hex) and the compile ends in the
// java.lang.NumberFormatException — wherever the literal stands, and whether
// its text is 20 digits or 400. (The TypeScript compilers of the later pins
// read it as a double and print "Infinity"; that is not carried here.) But
// the tree is built only for a source the parser accepts: beside a syntax
// error the source is refused with its diagnostics and nothing is thrown.
// goscape threw at the literal while parsing, whatever came after it.
// Vectors n-inf-mes, o-inf-5-case, o-inf-6-calc, o-inf-7-str, o-prec-2, -3.
func TestProbe_IntegerTooLong(t *testing.T) {
	const big = "999999999999999999999999999999"
	nfe := func(text, radix string) []string {
		return []string{`throw: java.lang.NumberFormatException: For input string: "` + text + `"` + radix}
	}
	checkProbes(t, []probeCase{
		{"[proc,t]\nmes(" + big + ");\n", nfe(big, "")},
		{"[proc,t]\nmes(-" + big + ");\n", nfe("-"+big, "")},
		{"[proc,t](int $i)\nswitch_int ($i) {\n    case 99999999999999999999 : return;\n}\n", nfe("99999999999999999999", "")},
		{"[proc,t]\ndef_int $x = calc(9999999999999999999 + 1);\n", nfe("9999999999999999999", "")},
		{"[proc,t]\ndef_string $s = 0xfffffffffffffffff;\n", nfe("fffffffffffffffff", " under radix 16")},
		{"[proc,t]\ndef_coord $c = 0_" + big + "_50_0_0;\n", nfe(big, "")},
		// beside a syntax error of the parser nothing is thrown (the token set
		// ANTLR lists is cut short here; a syntax error is held to its
		// position)
		{"[proc,t]\nmes(" + big + ");\nfoo(;\n", []string{"3:5: SYNTAX_ERROR: mismatched input ';' expecting {'(', ')', '.%', …}"}},
		{"[proc,t]\nfoo(;\nmes(" + big + ");\n", []string{"2:5: SYNTAX_ERROR: extraneous input ';' expecting {'(', ')', '.%', …}"}},
	}, []string{"[command,mes](string $text)"}, probeSymbols())
}

// TestProbe_ColumnsCountCharacters: a column in a diagnostic of the jar
// counts characters (code points; ANTLR lexes a CodePointCharStream), not
// bytes: after "é" (2 bytes), "€" (3) or "😀" (4) the next token is one
// column on, a tab is one column, a combining mark one more, and a character
// no token rule matches is reported once. goscape counted bytes. Vectors
// n-str-col1 … -col3, n-str-03, -04, o-col-00 … o-col-12.
func TestProbe_ColumnsCountCharacters(t *testing.T) {
	foo := func(col string) []string {
		return []string{col + ": ERROR: 'foo' cannot be resolved to a command."}
	}
	var cases []probeCase
	for _, tc := range []struct {
		body string
		want []string
	}{
		{`mes("é");foo(1);`, foo("2:10")},
		{`mes("€");foo(1);`, foo("2:10")},
		{`mes("😀");foo(1);`, foo("2:10")},
		{"\tmes(\"é\");\tfoo(1);", foo("2:12")},
		{"mes(\"e\u0301\");foo(1);", foo("2:11")},
		{`/* é😀 */ foo(1);`, foo("2:10")},
		{"/* é\n é😀 */ foo(1);", foo("3:8")},
		{`mes("é"); def_int $i = "x";`, []string{"2:24: ERROR: Type mismatch: 'string' was given but 'int' was expected."}},
		{`mes("é<tostring(foo)>");`, []string{"2:17: ERROR: 'foo' could not be resolved to a symbol."}},
		{`mes("😀<$nosuch>😀<$nosuch>");`, []string{
			"2:8: ERROR: '$nosuch' cannot be resolved to a local variable.",
			"2:18: ERROR: '$nosuch' cannot be resolved to a local variable.",
		}},
		{`mes("a"); 😀 foo(1);`, []string{"2:11: SYNTAX_ERROR: token recognition error at: '😀'"}},
		{`mes("é") é;`, []string{"2:10: SYNTAX_ERROR: token recognition error at: 'é'"}},
		{`mes("é);`, []string{"2:9: SYNTAX_ERROR: token recognition error at: '\\n'"}},
	} {
		cases = append(cases, probeCase{"[proc,t]\n" + tc.body + "\n", tc.want})
	}
	checkProbes(t, cases, []string{"[command,mes](string $text)", "[command,tostring](int $n)(string)"}, probeSymbols())
}

// TestProbe_CharLiteralOutsideASCII: a char literal holds one character of
// however many bytes — `'é'`, `'€'` and U+FFFF compile in the jar — and one
// outside the BMP, which is two UTF-16 units, ends the compile in the
// IllegalStateException of the jar's tree builder; beside a syntax error of
// the parser nothing is thrown (see TestProbe_IntegerTooLong). goscape read a
// char literal's character as one byte: three syntax errors. Vectors
// n-chr-02, -03, o-chr-00, -06, -09, -10, o-chr-mes, o-chr-two, o-prec-0, -6
// (and o-chr-case in the fixture: a switch over char with such keys ends in
// the writer's throw, as an ASCII key does).
func TestProbe_CharLiteralOutsideASCII(t *testing.T) {
	thrown := func(c string) []string {
		return []string{"throw: java.lang.IllegalStateException: invalid character literal: text='" + c + "', cleaned=" + c}
	}
	checkProbes(t, []probeCase{
		{"[proc,t]\ndef_char $c = 'é';\n", nil},
		{"[proc,t]\ndef_char $c = '€';\n", nil},
		{"[proc,t]\ndef_char $c = '\uffff';\n", nil},
		{"[proc,t]\ndef_char $c = '😀';\n", thrown("😀")},
		{"[proc,t]\ndef_char $c = '\U00010000';\n", thrown("\U00010000")},
		{"[proc,t]\nmes('😀');\n", thrown("😀")},
		{"[proc,t]\ndef_char $c = 'é';\ndef_char $d = '😀';\ndef_int $x = \"a\";\n", thrown("😀")},
		{"[proc,t]\ndef_char $c = 'é'é;\n", []string{"2:18: SYNTAX_ERROR: token recognition error at: 'é'"}},
		{"[proc,t]\ndef_char $c = '😀';\nfoo(;\n", []string{"3:5: SYNTAX_ERROR: mismatched input ';' expecting {'(', ')', '.%', …}"}},
		{"[proc,t]\ndef_char $c = '😀';\n\n[proc,u]\nfoo(;\n", []string{"5:5: SYNTAX_ERROR: mismatched input ';' expecting {'(', ')', '.%', …}"}},
	}, []string{"[command,mes](string $text)"}, probeSymbols())
}

// TestProbe_StringEscapes: the escapes of a string are `\\`, `\"` and `\<`.
// Any other backslash — before `'`, a letter, a blank, a character outside
// ASCII, the line end — is an error of the jar's lexer at the backslash,
// which is the first error even when the string then runs into the line end;
// the lexer drops the two characters and goes on, so a string whose line ends
// in a backslash continues on the next line. Being an error of the lexer, it
// does not keep the tree builder from throwing (see TestProbe_IntegerTooLong).
// goscape accepted `\'`, reported the others from its parser — after the
// lexer's own errors — and hung on a backslash at the line end. Vectors
// n-str-00 … n-str-18, o-str-00 … o-str-25, o-str-two, o-str-then, o-prec-4,
// -5.
func TestProbe_StringEscapes(t *testing.T) {
	bad := func(pos, text string) []string {
		return []string{pos + ": SYNTAX_ERROR: token recognition error at: '" + text + "'"}
	}
	var cases []probeCase
	for _, tc := range []struct {
		body string
		want []string
	}{
		{`mes("\\");`, nil},
		{`mes("\"");`, nil},
		{`mes("\<");`, nil},
		{`mes("\<br>");`, nil},
		{`mes("<col=\b>");`, nil}, // inside a tag nothing is an escape
		{`mes("a\'b");`, bad("2:7", `\'`)},
		{`mes("\b");`, bad("2:6", `\b`)},
		{`mes("a\b\c");`, bad("2:7", `\b`)},
		{`mes("\t");`, bad("2:6", `\t`)},
		{`mes("\>");`, bad("2:6", `\>`)},
		{`mes("\n");`, bad("2:6", `\n`)},
		{`mes("\` + `u0041");`, bad("2:6", `\`+"u")},
		{`mes("a\ b");`, bad("2:7", `\ `)},
		{`mes("\é");`, bad("2:6", `\é`)},
		{`mes("\😀");`, bad("2:6", `\😀`)},
		{`mes("\\\b");`, bad("2:8", `\b`)},
		{`mes("ab\<cd\e");`, bad("2:12", `\e`)},
		{`mes("<tostring(5)>\b");`, bad("2:19", `\b`)},
		{`mes("a\qb"); def_int $x = "a";`, bad("2:7", `\q`)},
		// the string is left open after it: the escape is still the first error
		{`mes("a\);`, bad("2:7", `\)`)},
		{`mes("a\b<");`, bad("2:7", `\b`)},
		{`mes("\);`, bad("2:6", `\)`)},
		// a backslash at the line end
		{"mes(\"a\\\nb\");", bad("2:7", `\\n`)},
		{"mes(\"a\\\n\"););", bad("2:7", `\\n`)},
		// a lexer error does not stop the tree builder
		{"mes(999999999999999999999999999999);\nmes(\"a\\b\");", []string{`throw: java.lang.NumberFormatException: For input string: "999999999999999999999999999999"`}},
		{"def_char $c = '😀';\nmes(\"a\\b\");", []string{"throw: java.lang.IllegalStateException: invalid character literal: text='😀', cleaned=😀"}},
	} {
		cases = append(cases, probeCase{"[proc,t](int $i)\n" + tc.body + "\n", tc.want})
	}
	checkProbes(t, cases, []string{"[command,mes](string $text)", "[command,tostring](int $n)(string)"}, probeSymbols())
}

// TestProbe_StarCommand: `name*(…)` is a star command — `identifier '*' '('
// expressionList? ')' '(' expressionList? ')'` — when the jar's parser
// (ANTLR) can still read it as one at the token where the other reading, an
// identifier followed by the `*` of an arithmetic, has failed: with the `(`
// of the second list after the first, or with a `,` or nothing inside the
// first. Otherwise the name is an identifier and the `*` is the operator
// inside calc and a syntax error elsewhere, reported at the `*`. goscape
// took every `name*(` for a star command and reported the missing second
// list after the first. `foo` is a proc here, so a star command that parses
// is "'foo' cannot be resolved to a command.". Vectors n-star-00 … -12,
// o-star-00 … -32, o-star2-00 … -23.
func TestProbe_StarCommand(t *testing.T) {
	const (
		command = "ERROR: 'foo' cannot be resolved to a command."
		times   = "ERROR: Operator '*' cannot be applied to 'proc', 'int'."
	)
	syntax := func(pos string) []string { return []string{pos + ": SYNTAX_ERROR"} }
	var cases []probeCase
	for _, tc := range []struct {
		body string
		want []string
	}{
		// a star command
		{"foo*(1)(2);", []string{"2:1: " + command}},
		{"foo*()(1);", []string{"2:1: " + command}},
		{"foo*(1)();", []string{"2:1: " + command}},
		{"foo* (1) (2);", []string{"2:1: " + command}},
		{"foo*(1)\n(2);", []string{"2:1: " + command}},
		{"foo*(1, 2)(3);", []string{"2:1: " + command}},
		{"def_int $x = foo*(1)(2);", []string{"2:14: " + command}},
		{"def_int $x = calc(foo*(1)(2) + 1);", []string{"2:19: " + command}},
		{"def_int $x = calc(1 + foo*(2)(3));", []string{"2:23: " + command}},
		{"foo*(foo*(1)(2))(3);", []string{"2:1: " + command, "2:6: " + command}},
		{`mes*("a")("b");`, nil},
		// a star command, broken further on
		{"foo*(1)(2)(3);", syntax("2:11")},
		{"foo*(1)(2 3);", syntax("2:11")},
		{"foo*(1)(;", syntax("2:9")},
		{"foo*(1,)(3);", syntax("2:8")},
		{"def_int $x = calc(foo*(1, 2));", syntax("2:29")},
		{"def_int $x = calc(foo*());", syntax("2:25")},
		// an identifier and a `*`: an operator inside calc
		{"def_int $x = calc(foo*(1));", []string{"2:22: " + times}},
		{"def_int $x = calc(foo*(1)*(2));", []string{"2:22: " + times}},
		{"def_int $x = calc(foo*(1) + 2)(3);", syntax("2:31")},
		{"def_int $x = calc(foo*(1)) + foo*(1);", syntax("2:28")},
		// … and a syntax error elsewhere, at the `*`
		{"foo*(1);", syntax("2:4")},
		{"def_int $x = foo*(1);", syntax("2:17")},
		{"mes(foo*(1));", syntax("2:8")},
		{"if (foo*(1) = 1) {\n    return;\n}", syntax("2:8")},
		{`mes*("a");`, syntax("2:4")},
		{"foo*(1 2)(3);", syntax("2:4")},
		{"foo*((1)(3);", syntax("2:4")},
		{"foo*(foo*(1))(2);", syntax("2:4")},
		{"foo*(foo*(1), 2)(3);", syntax("2:4")},
		{"foo*(foo*(1,))(3);", syntax("2:4")},
		{"foo*(calc(1 + ))(2);", syntax("2:4")},
		{"foo*(1", syntax("2:4")},
		{"foo*;", syntax("2:4")},
		{"~foo*(1)(2);", syntax("2:5")},
	} {
		cases = append(cases, probeCase{"[proc,t](int $i)\n" + tc.body + "\n\n[proc,foo](int $x)(int)\nreturn($x);\n", tc.want})
	}
	// in parentheses, as the first statement after a header
	cases = append(cases,
		probeCase{"[proc,t]\n(foo*(1)(2));\n", []string{"2:2: ERROR: 'foo' cannot be resolved to a command."}},
		probeCase{"[proc,t]\n(foo*(1));\n", syntax("2:5")},
		probeCase{"[proc,t]()(foo*(1));\n", syntax("1:15")},
		probeCase{"[proc,t](foo*(1));\n", syntax("1:13")},
	)
	checkProbes(t, cases, []string{"[command,mes](string $text)"}, probeSymbols())
}

// TestProbe_BackslashAtEndOfLineOrFile: a string whose line, or whose file,
// ends in a backslash. The jar reports one syntax error at the backslash
// ("token recognition error at: '\\n'", or '\' at the end of the file,
// where the open string is a second error); the expected positions are from
// a RUN of it over these files (the last three end without a line end, which
// the fixture's format cannot hold; they were run by hand).
//
// goscape's lexer did not advance on such a backslash: `goscape-cli compile`
// allocated tokens until the process was killed for memory (RUN: "fatal
// error: out of memory" on each of the four strings; the char literal cut
// off the same way never hung and is here for its position). Each compile
// here is therefore given ten seconds; a lexer that loops fails the test
// instead of exhausting the machine: the looping goroutine cannot be stopped,
// so the test binary is ended right there.
func TestProbe_BackslashAtEndOfLineOrFile(t *testing.T) {
	for _, tc := range []probeCase{
		{"[proc,t]\nmes(\"a\\\nb\");\n", []string{"2:7: SYNTAX_ERROR: token recognition error at: '\\\\n'"}},
		{"[proc,t]\nmes(\"a\\\r\nb\");\r\n", []string{"2:7: SYNTAX_ERROR: token recognition error at: '\\\\r'"}},
		{"[proc,t]\nmes(\"a\\", []string{"2:7: SYNTAX_ERROR: token recognition error at: '\\'"}},
		{"[proc,t]\nmes(\"\\", []string{"2:6: SYNTAX_ERROR: token recognition error at: '\\'"}},
		{"[proc,t]\ndef_char $c = '\\", []string{"2:15: SYNTAX_ERROR: token recognition error at: ''\\'"}},
	} {
		done := make(chan struct{})
		go func() {
			defer close(done)
			checkProbes(t, []probeCase{tc}, []string{"[command,mes](string $text)"}, probeSymbols())
		}()
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			panic(fmt.Sprintf("the compile of %q did not end within ten seconds", tc.src))
		}
	}
}
