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

// TestParseScript_ParenthesisAfterHeader: a `(` after a script's header opens
// a parameter list, a type list, or the first statement, as ANTLR reads the
// grammar of the bundled runescript 0.9.6 (parseScript). Every row is from a
// RUN of that compiler over the header followed by `mes("a");` on line 2
// (fixture vectors n-hdr-*, l-id-ret): what it accepts must parse here with
// the same numbers of parameters, return types and statements, and where it
// reports a syntax error the first one must be at the same line and column.
func TestParseScript_ParenthesisAfterHeader(t *testing.T) {
	for _, tc := range []struct {
		header                      string
		params, returns, statements int
	}{
		{"()", 0, 0, 1},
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
		{"()(0b1)", 2, 1}, // "missing ';' at 'mes'": `(0b1)` is a statement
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
