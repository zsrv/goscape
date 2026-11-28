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
// identifier; a second word is a syntax error at that word, as in the jar
// (RUN: testdata/vectors245.2 r-hdr2-00, `[proc,a\tb]` -> 1:9). The parser
// used to join the words ("my hud"), as the later TypeScript compiler does.
func TestParseScriptFile_ScriptNameIsOneIdentifier(t *testing.T) {
	p, cl := newTestParserCollecting(t, `[label,my hud]`)
	if sf := p.ParseScriptFile(); sf != nil && len(cl.Errors) == 0 {
		t.Fatalf("ParseScriptFile() parsed %+v without an error", sf.Scripts[0].Name)
	}
	if len(cl.Errors) == 0 || cl.Errors[0].Line != 1 || cl.Errors[0].Column != 11 {
		t.Errorf("errors = %+v, want the first at 1:11", cl.Errors)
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

// TestParseScriptFile_SecondParenthesisIsATypeListOnlyBeforeAType: after the
// parameter list a `(` opens the return types only when `)` or an IDENTIFIER
// follows; otherwise it opens the first statement. The positions are the
// first syntax error of the jar this pin runs, RUN (testdata/vectors245.2
// t-intarray-ret, t-null-ret, t-intarray-def, t-intarray-switch): the jar says
// "missing ';' at 'return'" at 2:1 for the first two — `(intarray)` and
// `(null)` were expression statements — and "missing ';' at '$'" / "... at
// '{'" for a TYPE_ARRAY token where a statement keyword was meant.
func TestParseScriptFile_SecondParenthesisIsATypeListOnlyBeforeAType(t *testing.T) {
	for _, tc := range []struct {
		src       string
		line, col int
	}{
		{"[proc,t]()(intarray)\nreturn(null);\n", 2, 1},
		{"[proc,t]()(null)\nreturn(null);\n", 2, 1},
		{"[proc,t]\ndef_intarray $v = null;\n", 2, 14},
		{"[proc,t](int $v)\nswitch_intarray ($v) {\n    case default : return;\n}\n", 2, 22},
	} {
		p, cl := newTestParserCollecting(t, tc.src)
		p.ParseScriptFile()
		if len(cl.Errors) == 0 {
			t.Errorf("%q: no syntax error", tc.src)
			continue
		}
		if e := cl.Errors[0]; e.Line != tc.line || e.Column != tc.col {
			t.Errorf("%q: first syntax error at %d:%d (%s), want %d:%d", tc.src, e.Line, e.Column, e.Msg, tc.line, tc.col)
		}
	}
	// and a real type list still is one
	p, cl := newTestParserCollecting(t, "[proc,t]()(int, string)\nreturn(1, \"a\");\n")
	sf := p.ParseScriptFile()
	if len(cl.Errors) != 0 || sf == nil || len(sf.Scripts[0].ReturnTokens) != 2 {
		t.Errorf("`()(int, string)`: errors %+v", cl.Errors)
	}
}

// TestParseScriptFile_ANumberIsNoVariableName: after `$`, `%` or `^` an
// INTEGER_LITERAL is not a name. The positions are the first syntax error of
// the jar this pin runs, RUN (testdata/vectors245.2 e-l-tok-29, e-l-id-08,
// e-l-id-09, e-l-id-param): "no viable alternative at input 'def_int $5'",
// "... at input '%5'", "mismatched input '5' expecting {...}" — each at the 5.
func TestParseScriptFile_ANumberIsNoVariableName(t *testing.T) {
	for _, tc := range []struct {
		src       string
		line, col int
	}{
		{"[proc,t]\ndef_int $5 = 5;\n", 2, 10},
		{"[proc,t]\n%5 = 1;\n", 2, 2},
		{"[proc,t]\ndef_int $v = ^5;\n", 2, 15},
		{"[proc,t](int $5)\nmes(\"a\");\n", 1, 15},
	} {
		p, cl := newTestParserCollecting(t, tc.src)
		p.ParseScriptFile()
		if len(cl.Errors) == 0 {
			t.Errorf("%q: no syntax error", tc.src)
			continue
		}
		if e := cl.Errors[0]; e.Line != tc.line || e.Column != tc.col {
			t.Errorf("%q: first syntax error at %d:%d (%s), want %d:%d", tc.src, e.Line, e.Column, e.Msg, tc.line, tc.col)
		}
	}
}
