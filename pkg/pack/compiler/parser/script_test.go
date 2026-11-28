package parser

import (
	"testing"
)

func TestParseScriptFile_EmptyHeaderOnly(t *testing.T) {
	p, cl := newTestParserCollecting(t, `[proc,foo]`)
	sf := p.ParseScriptFile()
	if sf == nil {
		t.Fatalf("ParseScriptFile() = nil; errors: %+v", cl.Errors)
	}
	if got, want := len(sf.Scripts), 1; got != want {
		t.Fatalf("len(Scripts) = %d, want %d", got, want)
	}
	s := sf.Scripts[0]
	if s.Trigger.Text != "proc" {
		t.Errorf("Trigger.Text = %q, want %q", s.Trigger.Text, "proc")
	}
	if s.Name.Text != "foo" {
		t.Errorf("Name.Text = %q, want %q", s.Name.Text, "foo")
	}
	if s.IsStar {
		t.Errorf("IsStar = true, want false")
	}
	if s.Parameters != nil {
		t.Errorf("Parameters = %+v, want nil", s.Parameters)
	}
	if s.ReturnTokens != nil {
		t.Errorf("ReturnTokens = %+v, want nil", s.ReturnTokens)
	}
}

func TestParseScriptFile_StarHeader(t *testing.T) {
	p, cl := newTestParserCollecting(t, `[proc,foo*]`)
	sf := p.ParseScriptFile()
	if sf == nil {
		t.Fatalf("ParseScriptFile() = nil; errors: %+v", cl.Errors)
	}
	s := sf.Scripts[0]
	if !s.IsStar {
		t.Fatal("IsStar should be true")
	}
	if got, want := s.NameString(), "foo*"; got != want {
		t.Errorf("NameString = %q, want %q", got, want)
	}
}

func TestParseScriptFile_HeaderWithParameters(t *testing.T) {
	p, cl := newTestParserCollecting(t, `[proc,foo](int $a, string $b)`)
	sf := p.ParseScriptFile()
	if sf == nil {
		t.Fatalf("ParseScriptFile() = nil; errors: %+v", cl.Errors)
	}
	s := sf.Scripts[0]
	if got, want := len(s.Parameters), 2; got != want {
		t.Fatalf("len(Parameters) = %d, want %d", got, want)
	}
	if s.Parameters[0].TypeToken.Text != "int" {
		t.Errorf("Parameters[0].TypeToken.Text = %q, want %q", s.Parameters[0].TypeToken.Text, "int")
	}
	if s.Parameters[0].Name.Text != "a" {
		t.Errorf("Parameters[0].Name.Text = %q, want %q", s.Parameters[0].Name.Text, "a")
	}
	if s.Parameters[1].TypeToken.Text != "string" {
		t.Errorf("Parameters[1].TypeToken.Text = %q, want %q", s.Parameters[1].TypeToken.Text, "string")
	}
}

func TestParseScriptFile_HeaderWithParametersAndReturns(t *testing.T) {
	p, cl := newTestParserCollecting(t, `[proc,foo](int $a)(int, string)`)
	sf := p.ParseScriptFile()
	if sf == nil {
		t.Fatalf("ParseScriptFile() = nil; errors: %+v", cl.Errors)
	}
	s := sf.Scripts[0]
	if got, want := len(s.Parameters), 1; got != want {
		t.Fatalf("len(Parameters) = %d, want %d", got, want)
	}
	if got, want := len(s.ReturnTokens), 2; got != want {
		t.Fatalf("len(ReturnTokens) = %d, want %d", got, want)
	}
	if s.ReturnTokens[0].Text != "int" {
		t.Errorf("ReturnTokens[0].Text = %q, want %q", s.ReturnTokens[0].Text, "int")
	}
	if s.ReturnTokens[1].Text != "string" {
		t.Errorf("ReturnTokens[1].Text = %q, want %q", s.ReturnTokens[1].Text, "string")
	}
}

func TestParseScriptFile_HeaderWithEmptyParameterList(t *testing.T) {
	p, cl := newTestParserCollecting(t, `[proc,foo]()`)
	sf := p.ParseScriptFile()
	if sf == nil {
		t.Fatalf("ParseScriptFile() = nil; errors: %+v", cl.Errors)
	}
	s := sf.Scripts[0]
	if s.Parameters == nil {
		t.Fatalf("Parameters = nil, want non-nil empty slice")
	}
	if got, want := len(s.Parameters), 0; got != want {
		t.Fatalf("len(Parameters) = %d, want %d", got, want)
	}
}

func TestParseScriptFile_TwoScripts(t *testing.T) {
	src := "[proc,a]\n[proc,b]\n"
	p, cl := newTestParserCollecting(t, src)
	sf := p.ParseScriptFile()
	if sf == nil {
		t.Fatalf("ParseScriptFile() = nil; errors: %+v", cl.Errors)
	}
	if got, want := len(sf.Scripts), 2; got != want {
		t.Fatalf("len(Scripts) = %d, want %d", got, want)
	}
	if sf.Scripts[0].Name.Text != "a" || sf.Scripts[1].Name.Text != "b" {
		t.Errorf("names = %q,%q; want a,b", sf.Scripts[0].Name.Text, sf.Scripts[1].Name.Text)
	}
}

// TestParseScriptFile_ScriptNameIsOneIdentifier: a script's name is one
// identifier, as in the grammar of the runescript 0.9.4 this pin bundles
// (`name=identifier`). This test pinned the later compilers' names of
// several words (`[label,my hud]` -> "my hud"). RUN on 0.9.4, fixture vector
// r-syn-header-two: `[proc,a b]` is a syntax error at the second word,
// "extraneous input 'b' expecting {']', '*'}".
func TestParseScriptFile_ScriptNameIsOneIdentifier(t *testing.T) {
	p, cl := newTestParserCollecting(t, `[label,my hud]`)
	if sf := p.ParseScriptFile(); sf != nil {
		t.Fatalf("ParseScriptFile() = %+v, want nil", sf)
	}
	if len(cl.Errors) == 0 || cl.Errors[0].Line != 1 || cl.Errors[0].Column != 11 {
		t.Errorf("errors = %+v, want the first at 1:11 (the second word)", cl.Errors)
	}
}

func TestParseScriptFile_HeaderMissingRBrackReportsError(t *testing.T) {
	p, cl := newTestParserCollecting(t, `[proc,foo`)
	sf := p.ParseScriptFile()
	if sf != nil {
		t.Fatalf("ParseScriptFile() = %+v, want nil", sf)
	}
	if len(cl.Errors) == 0 {
		t.Fatal("expected at least one error")
	}
}

// TestParse_NamesOfTheBundledGrammar: what may stand after `$`, `%` and `^`
// is advancedIdentifier as the bundled runescript 0.9.4 has it — identifier,
// if, else, while, return, calc — without the INTEGER_LITERAL of the later
// grammar. Verdicts from a RUN of that compiler on `[proc,t](int $i)` with
// the statement as its body: the first list compiles, the second is a syntax
// error (e.g. "no viable alternative at input 'def_int $5'"). goscape took
// `$5` for a local named 5 and refused every `0b…` name.
func TestParse_NamesOfTheBundledGrammar(t *testing.T) {
	accept := []string{
		"def_int $0b1 = 5;\n$0b1 = 6;", "def_int $0x5g = 1;", "def_int $1_2_3 = 1;", "def_int $0_0_0_0_0 = 1;",
		"def_int $else = 1;", "def_int $while = 1;", "def_int $return = 1;", "def_int $default = 1;",
		"def_int $intarray = 1;", "def_int $switch_int = 1;", "def_int $if = 5;", "def_int $true = 5;", "def_int $calc = 5;",
	}
	reject := []string{
		"def_int $5 = 5;", "def_int $007 = 1;", "def_int $-5 = 1;", "$5 = 1;", "%5 = 1;", "def_int $v = ^5;",
		"def_int $v = $5;", "def_int $case = 1;", "def_intarray $v;", "def_array $v;",
	}
	for _, body := range accept {
		if nilResult, errs := parseNoPanic(t, "[proc,t](int $i)\n"+body+"\n\n[proc,0b1]\n"); nilResult || errs != 0 {
			t.Errorf("%q: %d syntax errors (nil result %v), want it parsed", body, errs, nilResult)
		}
	}
	for _, body := range reject {
		if _, errs := parseNoPanic(t, "[proc,t](int $i)\n"+body+"\n"); errs == 0 {
			t.Errorf("%q: parsed, want a syntax error", body)
		}
	}
}

// TestParseScript_ParenthesisAfterHeader: a `(` after a script's header opens
// a parameter list, a type list, or the first statement, as ANTLR reads the
// grammar of the bundled runescript 0.9.4 (parseScript). Every row is from a
// RUN of that compiler over the header followed by `mes("a");` on line 2
// (fixture vectors n-hdr-*): what it accepts must parse here with
// the same numbers of parameters, return types and statements, and where it
// reports a syntax error the first one must be at the same line and column.
func TestParseScript_ParenthesisAfterHeader(t *testing.T) {
	for _, tc := range []struct {
		header                      string
		params, returns, statements int
	}{
		{"()()", 0, 0, 1},
		{"()(int)", 0, 1, 1},
		{"()(int);", 0, 1, 2}, // a type list, then an empty statement
		{"(int $i)(int)(5);", 1, 1, 2},
		{"(foo);", 0, 0, 2}, // no parameter list: the statement `(foo);`
		{"(foo(1));", 0, 0, 2},
		{"()(5);", 0, 0, 2}, // no type list: the statement `(5);`
		{"()(\"a\");", 0, 0, 2},
		{"()(foo(1));", 0, 0, 2},
		{"(int $i)(tostring($i));", 1, 0, 2},
		{"()(~u);", 0, 0, 2},
		{"()(calc(1));", 0, 0, 2},
		{"()(null);", 0, 0, 2},
		{"()($i);", 0, 0, 2},
	} {
		p, cl := newTestParserCollecting(t, "[proc,t]"+tc.header+"\nmes(\"a\");\n")
		sf := p.ParseScriptFile()
		if len(cl.Errors) != 0 || sf == nil || len(sf.Scripts) != 1 {
			t.Errorf("%s: errors %+v", tc.header, cl.Errors)
			continue
		}
		s := sf.Scripts[0]
		if len(s.Parameters) != tc.params || len(s.ReturnTokens) != tc.returns || len(s.Statements) != tc.statements {
			t.Errorf("%s: %d parameters, %d return types, %d statements; want %d, %d, %d", tc.header,
				len(s.Parameters), len(s.ReturnTokens), len(s.Statements), tc.params, tc.returns, tc.statements)
		}
	}
	for _, tc := range []struct {
		header       string
		line, column int
	}{
		{"()(0x5)", 2, 1}, // "missing ';' at 'mes'": `(0x5)` is a statement
		{"()(def_int)", 2, 1},
		{"(foo)", 2, 1},
		{"(int)", 2, 1},
		{"()(5)", 2, 1},
		{"()(true)", 2, 1},
		{"()(intarray)", 2, 1},
		{"(foo(1))", 2, 1},
		{"(int, int)", 1, 13},
		{"()(int $i)", 1, 16},
		{"()(,)", 1, 12},
		{"()(int, 5)", 1, 17},
		{"(int $i, 5)", 1, 18},
	} {
		p, cl := newTestParserCollecting(t, "[proc,t]"+tc.header+"\nmes(\"a\");\n")
		p.ParseScriptFile()
		if len(cl.Errors) == 0 || cl.Errors[0].Line != tc.line || cl.Errors[0].Column != tc.column {
			t.Errorf("%s: errors %+v, want the first at %d:%d", tc.header, cl.Errors, tc.line, tc.column)
		}
	}
}
