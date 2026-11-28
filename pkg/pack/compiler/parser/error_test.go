package parser

import (
	"strings"
	"testing"
)

func TestError_MissingSemicolon(t *testing.T) {
	p, cl := newTestParserCollecting(t, "[proc,t] return")
	sf := p.ParseScriptFile()
	if sf != nil {
		t.Fatalf("ParseScriptFile() = %+v, want nil", sf)
	}
	if len(cl.Errors) == 0 {
		t.Fatal("expected at least one error")
	}
	found := false
	for _, e := range cl.Errors {
		if strings.Contains(e.Msg, "SEMICOLON") {
			found = true
			break
		}
	}
	if !found {
		t.Errorf("expected SEMICOLON error; got: %+v", cl.Errors)
	}
}

func TestError_UnexpectedTokenAtStatementStart(t *testing.T) {
	// '*' alone is not a valid statement-start. Parser reports and syncs.
	p, cl := newTestParserCollecting(t, "[proc,t] * ;")
	sf := p.ParseScriptFile()
	if sf != nil {
		t.Fatalf("ParseScriptFile() = %+v, want nil", sf)
	}
	if len(cl.Errors) == 0 {
		t.Fatal("expected at least one error")
	}
}

func TestError_UnterminatedSwitch(t *testing.T) {
	p, cl := newTestParserCollecting(t, "[proc,t] switch_int (1) { case 1 : ;")
	sf := p.ParseScriptFile()
	if sf != nil {
		t.Fatalf("ParseScriptFile() = %+v, want nil", sf)
	}
	if len(cl.Errors) == 0 {
		t.Fatal("expected at least one error")
	}
}

// TestError_InvalidEscapeInString: a backslash that begins no string escape
// (`\\`, `\"`, `\<`) is an error of the lexer, at the backslash, and the
// string is lexed on without it — the reference reports "token recognition
// error at: '\n'" there and its parser still sees a string (RUN against the
// bundled runescript 0.9.4: `mes("a\b");` on line 2 is one error, at 2:7,
// fixture vector s-str-13; `"a\'b"` likewise, n-str-00). The test used to
// hold that the parser refused the file and that `\'` was an escape.
func TestError_InvalidEscapeInString(t *testing.T) {
	for _, src := range []string{`[proc,t] "bad\n";`, `[proc,t] "bad\'";`} {
		p, cl := newTestParserCollecting(t, src)
		if sf := p.ParseScriptFile(); sf == nil {
			t.Fatalf("%s: ParseScriptFile() = nil, want the file", src)
		}
		if len(cl.Errors) != 1 || cl.Errors[0].Line != 1 || cl.Errors[0].Column != 14 {
			t.Fatalf("%s: errors %+v, want one at 1:14", src, cl.Errors)
		}
	}
	p, cl := newTestParserCollecting(t, `[proc,t] "bad\n";`)
	p.ParseScriptFile()
	found := false
	for _, e := range cl.Errors {
		if strings.Contains(e.Msg, "escape") {
			found = true
			break
		}
	}
	if !found {
		t.Errorf("expected escape error; got: %+v", cl.Errors)
	}
}

func TestClientScript_BareName(t *testing.T) {
	p, cl := newTestParserCollecting(t, "some_handler")
	c := p.ParseClientScript()
	if c == nil {
		t.Fatalf("ParseClientScript() = nil; errors: %+v", cl.Errors)
	}
	if c.Name.Text != "some_handler" {
		t.Errorf("Name = %q, want %q", c.Name.Text, "some_handler")
	}
	if got, want := len(c.Arguments), 0; got != want {
		t.Errorf("len(Arguments) = %d, want %d", got, want)
	}
	if got, want := len(c.TransmitList), 0; got != want {
		t.Errorf("len(TransmitList) = %d, want %d", got, want)
	}
}

func TestClientScript_WithArgsAndTriggers(t *testing.T) {
	p, cl := newTestParserCollecting(t, "some_handler(1, 2){var1}")
	c := p.ParseClientScript()
	if c == nil {
		t.Fatalf("ParseClientScript() = nil; errors: %+v", cl.Errors)
	}
	if got, want := len(c.Arguments), 2; got != want {
		t.Errorf("len(Arguments) = %d, want %d", got, want)
	}
	if got, want := len(c.TransmitList), 1; got != want {
		t.Errorf("len(TransmitList) = %d, want %d", got, want)
	}
}

func TestClientScript_WithOnlyTriggers(t *testing.T) {
	p, cl := newTestParserCollecting(t, "some_handler{var1, var2}")
	c := p.ParseClientScript()
	if c == nil {
		t.Fatalf("ParseClientScript() = nil; errors: %+v", cl.Errors)
	}
	if got, want := len(c.Arguments), 0; got != want {
		t.Errorf("len(Arguments) = %d, want %d", got, want)
	}
	if got, want := len(c.TransmitList), 2; got != want {
		t.Errorf("len(TransmitList) = %d, want %d", got, want)
	}
}
