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

func TestParseScriptFile_ScriptNameMultiIdentifier(t *testing.T) {
	p, cl := newTestParserCollecting(t, `[label,my hud]`)
	sf := p.ParseScriptFile()
	if sf == nil {
		t.Fatalf("ParseScriptFile() = nil; errors: %+v", cl.Errors)
	}
	s := sf.Scripts[0]
	if s.Name.Text != "my hud" {
		t.Errorf("Name.Text = %q, want %q", s.Name.Text, "my hud")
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
