package parser

import (
	"testing"

	"github.com/zsrv/goscape/pkg/pack/compiler/lexer"
)

// TestBuilderThrow: a char literal of a character outside the BMP is what
// the reference's tree builder throws on, and the builder only runs on a file
// whose parser reported no syntax error; the lexer's errors do not stop it.
// Verdicts RUN against the bundled compiler (fixture vectors r-tree-*).
func TestBuilderThrow(t *testing.T) {
	const bad = "def_char $c = '😀';\n"
	for _, tt := range []struct {
		name, src   string
		throws      bool // a throw is noted
		parserError bool // … but the tree is not built
	}{
		{"alone", "[proc,t]\n" + bad, true, false},
		{"a parser error before", "[proc,t]\nfoo(;\n" + bad, true, true},
		{"a parser error after", "[proc,t]\n" + bad + "foo(;\n", true, true},
		{"a lexer error only", "[proc,t]\nmes(\"a\"); `\n" + bad, true, false},
		{"both", "[proc,t]\nfoo(; `\n" + bad, true, true},
		{"a parser error in another script", "[proc,t]\n" + bad + "\n[proc,u]\nfoo(;\n", true, true},
		{"no such literal", "[proc,t]\ndef_char $c = 'é';\n", false, false},
	} {
		p := NewScriptFileParser(tt.src, "t.rs2")
		p.AddErrorListener(lexer.DiscardErrorListener{})
		p.ParseScriptFile()
		if got := p.BuilderThrow() != ""; got != tt.throws {
			t.Errorf("%s: BuilderThrow() = %q", tt.name, p.BuilderThrow())
		}
		if got := p.HasParserSyntaxError(); got != tt.parserError {
			t.Errorf("%s: HasParserSyntaxError() = %v, want %v", tt.name, got, tt.parserError)
		}
	}
	p := NewScriptFileParser("[proc,t]\n"+bad, "t.rs2")
	p.ParseScriptFile()
	if want := "invalid character literal: text='😀', cleaned=😀"; p.BuilderThrow() != want {
		t.Errorf("BuilderThrow() = %q, want %q", p.BuilderThrow(), want)
	}
}
