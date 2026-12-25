package runescript

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/zsrv/goscape/pkg/pack/compiler/diagnostics"
	"github.com/zsrv/goscape/pkg/pack/compiler/semantics"
)

// The macro pass is held to the reference source by source in the compiler
// fixture (pkg/pack/compiler testdata, the vectors with a `+++ ….macro`
// file: the probes r-md-* and the generated x<seed>-*). The tests here are
// of what a vector does not show: the pass on its own, the bounds, the
// printed form of a diagnostic inside an expansion, the compiler's options.

// expandWith expands source with the macros of the macro file text and
// returns the text and the diagnostics as `file:line:column: text`.
func expandWith(t *testing.T, macros, source string) (string, []string) {
	t.Helper()
	dir := t.TempDir()
	d := &diagnostics.Diagnostics{}
	table := newMacroTable()
	if macros != "" {
		path := filepath.Join(dir, "m.macro")
		if err := os.WriteFile(path, []byte(macros), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := parseMacroFile(path, table, d); err != nil {
			t.Fatal(err)
		}
	}
	text, _ := newMacroExpander(table).expandFile(source, "t.rs2", d)
	var got []string
	for _, diag := range d.List() {
		if diag.Type != diagnostics.DiagnosticError {
			t.Errorf("a %s diagnostic, want ERROR", diag.Type)
		}
		got = append(got, fmt.Sprintf("%s:%d:%d: %s", filepath.Base(diag.SourceLocation.Name), diag.SourceLocation.Line, diag.SourceLocation.Column,
			fmt.Sprintf(diag.Message, diag.MessageArgs...)))
	}
	return text, got
}

// TestExpandMacros_NoDefinitions: which `#name` the macro pass reports in a
// tree without macro files, and where. The positions and the silences are
// from a RUN of the bundled runescript 0.9.7 (tools/compilerdiff probes
// r-mac-*, with a `[proc,t](int $i)` line before each body).
func TestExpandMacros_NoDefinitions(t *testing.T) {
	for _, tt := range []struct {
		body string
		want []string
	}{
		{"#foo;\n", []string{"t.rs2:2:1: Macro 'foo' is not defined."}},
		{"// #foo\nfoo(1);\n", nil},
		{"mes(\"#foo\");\n", nil},
		{"mes(\"<#foo>\");\n", nil},
		// a `<` in a string opens an expression only a `>` closes: the rest of the file is inside it
		{"mes(\"a<b\");\n#foo;\n", nil},
		{"mes(\"a<b\");\n#foo;\nmes(\">\");\n#bar;\n", []string{"t.rs2:5:1: Macro 'bar' is not defined."}},
		{"#foo(1, 2);\n", []string{"t.rs2:2:1: Macro 'foo' is not defined."}},
		{"#a.b:c+d;\n", []string{"t.rs2:2:1: Macro 'a.b:c+d' is not defined."}},
		// columns count UTF-16 units: one for é, two for an emoji
		{"mes(\"é\"); #foo;\n", []string{"t.rs2:2:11: Macro 'foo' is not defined."}},
		{"mes(\"😀\"); #foo;\n", []string{"t.rs2:2:12: Macro 'foo' is not defined."}},
		// a carriage return is no line end and no column
		{"foo(1);\r#foo;\n", []string{"t.rs2:2:8: Macro 'foo' is not defined."}},
		{"foo(1);\r\n#foo;\r\n\n", []string{"t.rs2:3:1: Macro 'foo' is not defined."}},
		// a string runs over line ends
		{"mes(\"a\n#foo\");\n#bar;\n", []string{"t.rs2:4:1: Macro 'bar' is not defined."}},
		{"//\r#foo;\n#bar;\n", []string{"t.rs2:3:1: Macro 'bar' is not defined."}},
		{"##foo;\n", []string{"t.rs2:2:2: Macro 'foo' is not defined."}},
	} {
		src := "[proc,t](int $i)\n" + tt.body
		out, got := expandWith(t, "", src)
		if !slices.Equal(got, tt.want) {
			t.Errorf("%q: reported %q, want %q", tt.body, got, tt.want)
		}
		// the text is the source, less the \r of each \r\n the pass sees
		// outside comments, strings and chars
		if strings.ReplaceAll(out, "\r", "") != strings.ReplaceAll(src, "\r", "") {
			t.Errorf("%q: the text changed: %q", tt.body, out)
		}
	}
	if out, _ := expandWith(t, "", "a\r\nb // #\r\n\"c\r\n\"\r\n"); out != "a\nb // #\r\n\"c\r\n\"\n" {
		t.Errorf("carriage returns: %q", out)
	}
	if out, _ := expandWith(t, "", "a\r\nb\r\n"); out != "a\r\nb\r\n" {
		t.Errorf("a source without # was changed: %q", out)
	}
}

// TestExpandMacros_Text: the text a use becomes — the body on one line, its
// `//` comments gone, the `;` after the use taken with it, the lines the use
// was written over gone. What the reference makes of each of these sources
// is in the fixture (r-md-use-*, r-md-body-*, r-md-param-*: the scripts and
// their line tables, RUN); the texts here are the pass's own, READ from
// MacroProcessor.expandSourceInternal and applyArgs.
func TestExpandMacros_Text(t *testing.T) {
	const macros = "#define hello,\nmes(\"a\");\n#enddef\n" +
		"#define two, x, y\nmes(x); // first\n\nmes(y);\n#enddef\n" +
		"#define inner,\n#hello #two(1, 2)\n#enddef\n" +
		"#define str, x\nmes(\"x <x>\"); 'x' /* x\n */ x x1 $x x.y\n#enddef\n" +
		"#define loop,\n#loop\n#enddef\n" +
		"#define nl,\n\"a<\nb>\" \"c\nd\"\n#enddef\n"
	for _, tt := range []struct {
		src, want string
		diags     []string
	}{
		{"#hello;\nx\n", "mes(\"a\");\nx\n", nil},
		{"#hello\n\n ;\nx\n", "mes(\"a\");\nx\n", nil},
		{"a #hello b\n", "a mes(\"a\"); b\n", nil},
		{"#two(1,\n 2)\nx\n", "mes(1);   mes(2);\nx\n", nil},
		{"#two (\"a, b\", f(1, 2)) ;x\n", "mes(\"a, b\");   mes(f(1, 2));x\n", nil},
		{"#two(1 /* , */, 2 // , 3\n)\n", "mes(1);   mes(2);\n", nil},
		{"#inner\n", "mes(\"a\"); mes(1);   mes(2);\n", nil},
		// a parameter is replaced where it is a whole name, outside strings, chars and comments
		{"#str(7)\n", "mes(\"x <x>\"); 'x' /* x  */ 7 x1 $7 x.y\n", nil},
		// a line end inside a string's `<…>` stays one
		{"#nl\nx\n", "\"a<\nb>\" \"c d\"\nx\n", nil},
		{"#two(1)\n", "mes(1);   mes();\n", []string{"t.rs2:1:1: Macro 'two' expects 2 argument(s) but got 1."}},
		{"#two(1, 2, 3)\n", "mes(1);   mes(2);\n", []string{"t.rs2:1:1: Macro 'two' expects 2 argument(s) but got 3."}},
		{"#two;\n", "#two;\n", []string{"t.rs2:1:1: Macro 'two' requires 2 argument(s)."}},
		{"#hello (1);\n", "#hello (1);\n", []string{"t.rs2:1:1: Macro 'hello' does not take arguments."}},
		{" #two (1, 2;\n", " #two (1, 2;\n", []string{"t.rs2:1:2: Macro 'two' is missing a closing ')'."}},
		// a macro's own diagnostics are at its file, the position in its body
		{"\n\n  #loop\n", "\n\n  #loop\n", []string{"m.macro:1:1: Macro expansion is cyclic: loop -> loop"}},
	} {
		out, diags := expandWith(t, macros, tt.src)
		if out != tt.want {
			t.Errorf("%q expanded to %q, want %q", tt.src, out, tt.want)
		}
		if !slices.Equal(diags, tt.diags) {
			t.Errorf("%q: reported %q, want %q", tt.src, diags, tt.diags)
		}
	}
}

// TestMacroSpans_Lookup: the place a position of the expanded text is
// printed at. Inside an expansion it is the use's, with the place in the
// macro's file counted off into the body — only on the expansion's first
// line; after an expansion it is the expanded text's own.
func TestMacroSpans_Lookup(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "m.macro")
	if err := os.WriteFile(path, []byte("// macros\n#define two, x, y\nmes(x);\n  mes(y);\n#enddef\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	table := newMacroTable()
	d := &diagnostics.Diagnostics{}
	if err := parseMacroFile(path, table, d); err != nil {
		t.Fatal(err)
	}
	// line 2 becomes `  mes("a");   mes("b"); z`, and line 4 line 3
	text, spans := newMacroExpander(table).expandFile("[proc,t]\n  #two(\"a\",\n\"b\") z\n#two(1, 2)\n", "t.rs2", d)
	if want := "[proc,t]\n  mes(\"a\");   mes(\"b\"); z\nmes(1);   mes(2);\n"; text != want {
		t.Fatalf("expanded to %q, want %q", text, want)
	}
	lookup := macroSpans{"t.rs2": spans}.lookup
	for _, tt := range []struct {
		line, column int
		want         *diagnostics.MacroExpansion
	}{
		{1, 1, nil},
		{2, 2, nil},
		{2, 3, &diagnostics.MacroExpansion{CallSiteLine: 2, CallSiteColumn: 3, Name: "two", File: path, Line: 3, Column: 1}},
		{2, 7, &diagnostics.MacroExpansion{CallSiteLine: 2, CallSiteColumn: 3, Name: "two", File: path, Line: 3, Column: 5}},
		// the body's line end is one character, and so is what it became
		{2, 15, &diagnostics.MacroExpansion{CallSiteLine: 2, CallSiteColumn: 3, Name: "two", File: path, Line: 4, Column: 3}},
		{2, 23, &diagnostics.MacroExpansion{CallSiteLine: 2, CallSiteColumn: 3, Name: "two", File: path, Line: 4, Column: 11}},
		{2, 24, nil},
		{3, 1, &diagnostics.MacroExpansion{CallSiteLine: 4, CallSiteColumn: 1, Name: "two", File: path, Line: 3, Column: 1}},
		{4, 1, nil},
	} {
		got := lookup("t.rs2", tt.line, tt.column)
		if (got == nil) != (tt.want == nil) || got != nil && *got != *tt.want {
			t.Errorf("lookup(%d, %d) = %+v, want %+v", tt.line, tt.column, got, tt.want)
		}
	}
	if got := lookup("u.rs2", 2, 3); got != nil {
		t.Errorf("another file's position is in an expansion: %+v", got)
	}
}

// chainOf is a macro file of n+1 macros m0 … mn, each but the last using the
// next `uses` times, the last being leaf.
func chainOf(n, uses int, sep, leaf string) string {
	var b strings.Builder
	for k := range n {
		fmt.Fprintf(&b, "#define m%d,\n%s\n#enddef\n", k, strings.TrimSuffix(strings.Repeat("#m"+strconv.Itoa(k+1)+sep, uses), sep))
	}
	fmt.Fprintf(&b, "#define m%d,\n%s\n#enddef\n", n, leaf)
	return b.String()
}

// panicOf returns what f panics with, as text, or "".
func panicOf(f func()) (text string) {
	defer func() {
		if r := recover(); r != nil {
			text = fmt.Sprint(r)
		}
	}()
	f()
	return ""
}

// TestExpandMacros_Bounds: where the reference gives up, goscape gives up
// with the same words — RUN on the bundled runescript 0.9.7, a fresh node
// process for each: macros nested 2314 deep compile and 2315 deep end in "Maximum call stack
// size exceeded"; 26 macros that each use the next twice, the last a
// 16-character comment, end in "Invalid string length" (2^25 * 17 UTF-16
// units, more than V8's longest string), with one macro less in "Invalid
// array length" (more code points than the lexer's input array takes); a
// text of exactly 2^27 code points compiles and one of 2^27 + 1 does not.
// None of them takes goscape the minutes it takes the reference: a use that
// was expanded before is not expanded again, and a text that ends the
// compile is counted, not made.
func TestExpandMacros_Bounds(t *testing.T) {
	expand := func(macros, source string) (text string, thrown string) {
		thrown = panicOf(func() { text, _ = expandWith(t, macros, source) })
		return text, thrown
	}
	if _, thrown := expand(chainOf(2313, 1, "", "mes(\"a\");"), "#m0\n"); thrown != "" {
		t.Errorf("2314 macros deep: %s", thrown)
	}
	if _, thrown := expand(chainOf(2314, 1, "", "mes(\"a\");"), "#m0\n"); thrown != "Maximum call stack size exceeded" {
		t.Errorf("2315 macros deep: %q", thrown)
	}
	// the depth counts whether or not the inner macros were expanded before
	if _, thrown := expand(chainOf(2314, 1, "", "mes(\"a\");"), "#m1\n#m0\n"); thrown != "Maximum call stack size exceeded" {
		t.Errorf("2315 macros deep, 2314 of them expanded before: %q", thrown)
	}
	if _, thrown := expand(chainOf(25, 2, " ", "/* 0123456789 */"), "#m0\n"); thrown != "Invalid string length" {
		t.Errorf("2^25 comments of 16 characters: %q", thrown)
	}
	if _, thrown := expand(chainOf(24, 2, " ", "/* 0123456789 */"), "#m0\n"); thrown != "Invalid array length" {
		t.Errorf("2^24 comments of 16 characters: %q", thrown)
	}
	if _, thrown := expand(chainOf(60, 2, " ", ""), "#m0\n"); thrown != "Invalid string length" {
		t.Errorf("2^60 - 1 spaces: %q", thrown)
	}
	// 2^60 uses that come to nothing come to nothing
	if text, thrown := expand(chainOf(60, 2, "", ""), "a#m0;b\n"); text != "ab\n" || thrown != "" {
		t.Errorf("2^60 empty uses: %q, %q", text, thrown)
	}
	// 2^10 * 16 characters: expanded once per macro, not once per use
	if text, thrown := expand(chainOf(10, 2, "", "0123456789abcdef"), "#m0\n"); text != strings.Repeat("0123456789abcdef", 1024)+"\n" || thrown != "" {
		t.Errorf("2^10 uses: %d characters, %q", len(text), thrown)
	}
	if testing.Short() {
		return
	}
	// a text of 2^27 code points, and of one more: the part the macros make
	// is 2^27 - 2^10 characters of comment
	var macros strings.Builder
	macros.WriteString("#define p10,\n/*" + strings.Repeat("x", 1020) + "*/\n#enddef\n")
	uses := ""
	for j := 11; j <= 26; j++ {
		fmt.Fprintf(&macros, "#define p%d,\n#p%d#p%d\n#enddef\n", j, j-1, j-1)
	}
	for j := 26; j >= 10; j-- {
		uses += "#p" + strconv.Itoa(j)
	}
	rest := 1<<10 - len("[proc,t]\n/**/\n")
	if text, thrown := expand(macros.String(), "[proc,t]\n"+uses+"/*"+strings.Repeat("y", rest)+"*/\n"); len(text) != 1<<27 || thrown != "" {
		t.Errorf("2^27 characters: %d, %q", len(text), thrown)
	}
	if _, thrown := expand(macros.String(), "[proc,t]\n"+uses+"/*"+strings.Repeat("y", rest+1)+"*/\n"); thrown != "Invalid array length" {
		t.Errorf("2^27 + 1 characters: %q", thrown)
	}
	// é is one code point and one UTF-16 unit, 😀 one code point and two units
	if _, thrown := expand(macros.String(), "[proc,t]\n"+uses+"/*"+strings.Repeat("é", rest)+"*/\n"); thrown != "" {
		t.Errorf("2^27 code points, some of two bytes: %q", thrown)
	}
	if _, thrown := expand(macros.String(), "[proc,t]\n"+uses+"/*"+strings.Repeat("😀", rest)+"*/\n"); thrown != "" {
		t.Errorf("2^27 code points, some of two UTF-16 units: %q", thrown)
	}
}

// TestExpandMacros_OwnBounds: the bounds that are goscape's own (DEVIATION,
// macro.go): expansions that are not repeats, and the length of a body with
// its arguments in place. On these the reference does not come back, or
// goes on to a text nothing can parse.
func TestExpandMacros_OwnBounds(t *testing.T) {
	// every use has arguments no other has: 2^21 expansions
	var macros strings.Builder
	for k := range 21 {
		fmt.Fprintf(&macros, "#define m%d, p\n#m%d(p a)#m%d(p b)\n#enddef\n", k, k+1, k+1)
	}
	macros.WriteString("#define m21, p\n\n#enddef\n")
	if thrown := panicOf(func() { expandWith(t, macros.String(), "#m0(x)\n") }); !strings.Contains(thrown, "takes more than 1048576 expansions") {
		t.Errorf("2^21 different uses: %q", thrown)
	}
	// uses that are reported are made each time: 2^21 diagnostics
	if thrown := panicOf(func() { expandWith(t, chainOf(21, 2, "", "#nosuch"), "#m0\n") }); !strings.Contains(thrown, "takes more than 1048576 expansions") {
		t.Errorf("2^21 uses with a diagnostic: %q", thrown)
	}
	// an argument that doubles 25 times
	macros.Reset()
	for k := range 25 {
		fmt.Fprintf(&macros, "#define m%d, p\n#m%d(p p)\n#enddef\n", k, k+1)
	}
	macros.WriteString("#define m25, p\n// p\n#enddef\n")
	if thrown := panicOf(func() { expandWith(t, macros.String(), "#m0(x)\n") }); !strings.Contains(thrown, "with its arguments in place is longer than 16777216 characters") {
		t.Errorf("an argument of 2^25 names: %q", thrown)
	}
}

// compileTree compiles the tree of the given files (name, text, …) below a
// scripts directory with a `mes` command and returns Compile's error and
// what the default handler printed, the directory cut from the paths.
func compileTree(t *testing.T, cfg Config, files ...string) (string, error) {
	t.Helper()
	dir := t.TempDir()
	scripts := filepath.Join(dir, "scripts")
	names := &CompilerTypeInfo{Map: map[string]string{}}
	files = append(files, "engine.rs2", "[command,mes](string $text)\n")
	for i := 0; i < len(files); i += 2 {
		path := filepath.Join(scripts, filepath.FromSlash(files[i]))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(files[i+1]), 0o644); err != nil {
			t.Fatal(err)
		}
		if strings.HasSuffix(files[i], ".rs2") && files[i] != "engine.rs2" {
			for line := range strings.Lines(files[i+1]) {
				if strings.HasPrefix(line, "[") {
					names.Map[strconv.Itoa(len(names.Map))] = strings.TrimSpace(line)
				}
			}
		}
	}
	var printed bytes.Buffer
	cfg.Symbols = map[string]*CompilerTypeInfo{
		"command":    {Map: map[string]string{"0": "return", "1": "mes"}, Require: map[string]string{"0": "active_player"}},
		"runescript": names,
	}
	if len(cfg.SourcePaths) == 0 {
		cfg.SourcePaths = []string{scripts}
	} else {
		for i, p := range cfg.SourcePaths {
			cfg.SourcePaths[i] = filepath.Join(scripts, p)
		}
		cfg.SourceRoots = []string{scripts}
	}
	cfg.Writer = WriterConfig{Jag: &JagWriterConfig{Output: filepath.Join(dir, "pack")}}
	cfg.Handler = &diagnostics.BaseDiagnosticsHandler{Out: &printed}
	_, err := Compile(cfg)
	return strings.ReplaceAll(printed.String(), scripts+string(filepath.Separator), ""), err
}

// TestCompile_MacroDiagnosticsPrinted: a diagnostic inside an expansion as
// the default handler prints it — at the use, with the use's line, and then
// the NOTE with the place in the macro's file and that line. The text is the
// bundled runescript 0.9.7's, RUN through Engine-TS's tools/pack/Compiler.ts
// on these two files (the paths cut to the names).
func TestCompile_MacroDiagnosticsPrinted(t *testing.T) {
	printed, err := compileTree(t, Config{},
		"t.rs2", "[proc,t]\nmes(\"a\");\n\t#bad mes(\"b\"); #late\n#warn\n",
		"m.macro", "// macros\n#define bad,\n\tdef_int $b = \"a\";\n#enddef\n#define late,\nmes(\"a\");\n\n  def_int $l = \"l\";\n#enddef\n#define warn,\ncalc(1 + 2);\n#enddef\n")
	if err == nil {
		t.Error("the compile succeeded")
	}
	const want = `t.rs2:3:2: ERROR: Type mismatch: 'string' was given but 'int' was expected.
    >     #bad mes("b"); #late
    >     ^
m.macro:3:15: NOTE: expanded from macro 'bad'
    >     def_int $b = "a";
    >                  ^
t.rs2:3:17: ERROR: Type mismatch: 'string' was given but 'int' was expected.
    >     #bad mes("b"); #late
    >                    ^
m.macro:8:16: NOTE: expanded from macro 'late'
    >   def_int $l = "l";
    >                ^
t.rs2:4:1: WARNING: Value is discarded.
    > #warn
    > ^
m.macro:11:1: NOTE: expanded from macro 'warn'
    > calc(1 + 2);
    > ^
`
	if printed != want {
		t.Errorf("printed\n%s\nwant\n%s", printed, want)
	}
}

// TestCompile_MacroFiles: the macro files are read before any source, in
// the order of the walk — depth first, by name — and their diagnostics come
// first; a macro's first definition is the one that counts. (RUN: fixture
// vectors r-md-files-*.) A file that is not `*.macro` defines nothing.
func TestCompile_MacroFiles(t *testing.T) {
	printed, err := compileTree(t, Config{},
		"a.rs2", "[proc,a]\n#m\n#n\n",
		"z.macro", "#define m,\nmes(\"z\");\n#enddef\n#enddef\n",
		"sub/a.macro", "\n#define m,\nmes(\"sub\");\n#enddef\n#define n,\n",
		"n.macro.txt", "#define n,\nmes(\"n\");\n#enddef\n")
	if err == nil {
		t.Error("the compile succeeded")
	}
	want := []string{
		"sub/a.macro:5:1: ERROR: Macro 'n' is missing a closing #enddef.",
		"z.macro:1:1: ERROR: Macro 'm' is already defined.",
		"z.macro:4:1: ERROR: Encountered #enddef without a matching #define.",
		"a.rs2:3:1: ERROR: Macro 'n' is not defined.",
		"a.rs2:3:1: SYNTAX_ERROR: unrecognized character: #",
	}
	var got []string
	for line := range strings.Lines(printed) {
		if !strings.HasPrefix(line, "    >") {
			got = append(got, strings.TrimSpace(line))
		}
	}
	if !slices.Equal(got[:min(len(got), len(want))], want) {
		t.Errorf("printed %q, want %q first", got, want)
	}
}

// TestCompile_MacrosOff: with the macros feature off no macro file is read
// and no source expanded — `#` is then a character the lexer does not know
// (ScriptCompiler.parse: `features.macros !== false`).
func TestCompile_MacrosOff(t *testing.T) {
	files := []string{"t.rs2", "[proc,t]\n#m\n", "m.macro", "#define m,\nmes(\"a\");\n#enddef\n#enddef\n"}
	printed, err := compileTree(t, Config{Features: semantics.StrictFeatureLevel{DisableMacros: true}}, files...)
	if err == nil || strings.Contains(printed, "acro") || !strings.Contains(printed, "t.rs2:2:1: SYNTAX_ERROR") {
		t.Errorf("macros off: %v, printed\n%s", err, printed)
	}
	if printed, err = compileTree(t, Config{}, files...); err == nil || !strings.HasPrefix(printed, "m.macro:4:1: ERROR: Encountered #enddef") {
		t.Errorf("macros on: %v, printed\n%s", err, printed)
	}
}

// TestCompile_MacrosOfTheWholeTree: a compile of one file or one directory
// of a tree (Config.SourceRoots; `goscape-cli compile <path>`) expands it
// with the macros of the whole tree, as a compile of the tree does — and
// reads no macro file twice.
func TestCompile_MacrosOfTheWholeTree(t *testing.T) {
	// (no command in them: the file that declares the commands is not compiled)
	files := []string{"a/t.rs2", "[proc,t]\n#m\n#n\n", "m.macro", "#define m,\nif (1 = 1) {\n    return;\n}\n#enddef\n", "a/n.macro", "#define n,\nreturn;\n#enddef\n",
		"b/u.rs2", "[proc,u]\n#nosuch\n"}
	for _, path := range []string{"a/t.rs2", "a"} {
		if printed, err := compileTree(t, Config{SourcePaths: []string{path}}, files...); err != nil || printed != "" {
			t.Errorf("compiling %s: %v, printed\n%s", path, err, printed)
		}
	}
	if printed, err := compileTree(t, Config{}, files...); err == nil || !strings.HasPrefix(printed, "b/u.rs2:2:1: ERROR: Macro 'nosuch' is not defined.") {
		t.Errorf("compiling the tree: %v, printed\n%s", err, printed)
	}
}

// TestCompile_MacroTokenBound: DEVIATION (macroMaxTokens) — a file that
// macros make more than 2^21 tokens of ends the compile, where the
// reference's parser goes on until it is out of memory.
func TestCompile_MacroTokenBound(t *testing.T) {
	if testing.Short() {
		t.Skip("lexes two million tokens")
	}
	_, err := compileTree(t, Config{}, "t.rs2", "[proc,t]\n#m0\n", "m.macro", chainOf(19, 2, " ", ";;;;"))
	if internal, ok := errors.AsType[*InternalError](err); !ok || !strings.Contains(fmt.Sprint(internal.Value), "t.rs2: with its macros expanded the file is more than 2097152 tokens") {
		t.Errorf("2^21 tokens made by macros: %v", err)
	}
	if _, err := compileTree(t, Config{}, "t.rs2", "[proc,t]\n#m0\n", "m.macro", chainOf(14, 2, " ", ";;;;")); err != nil {
		t.Errorf("2^16 tokens made by macros: %v", err)
	}
}
