package lexer

import (
	"slices"
	"strings"
	"testing"
)

// TestLex_ErrorListener_FiresOnce_UnrecognizedChar pins that an
// unrecognized character (like `?`) fires SyntaxError exactly once
// with correct 1-based line/column.
func TestLex_ErrorListener_FiresOnce_UnrecognizedChar(t *testing.T) {
	l := NewLexer("?", "x.rs2")
	c := &CollectingErrorListener{}
	l.AddErrorListener(c)
	_ = l.NextToken() // recovery emits some token (or EOF)
	if len(c.Errors) != 1 {
		t.Fatalf("got %d errors, want 1", len(c.Errors))
	}
	e := c.Errors[0]
	if e.Line != 1 || e.Column != 1 {
		t.Errorf("error location = (%d,%d), want (1,1)", e.Line, e.Column)
	}
	if !strings.Contains(e.Msg, "?") {
		t.Errorf("error msg = %q, expected to mention '?'", e.Msg)
	}
}

func TestLex_ErrorListener_RemoveListeners(t *testing.T) {
	l := NewLexer("?", "x.rs2")
	c := &CollectingErrorListener{}
	l.AddErrorListener(c)
	l.RemoveErrorListeners()
	_ = l.NextToken()
	if len(c.Errors) != 0 {
		t.Errorf("got %d errors after Remove, want 0", len(c.Errors))
	}
}

func TestLex_ErrorListener_MultipleListeners(t *testing.T) {
	l := NewLexer("?", "x.rs2")
	c1 := &CollectingErrorListener{}
	c2 := &CollectingErrorListener{}
	l.AddErrorListener(c1)
	l.AddErrorListener(c2)
	_ = l.NextToken()
	if len(c1.Errors) != 1 || len(c2.Errors) != 1 {
		t.Errorf("c1=%d, c2=%d, want 1 each", len(c1.Errors), len(c2.Errors))
	}
}

// TestLex_BlockComment_Unterminated: a `/*` that is never closed is no
// comment and no error — BLOCK_COMMENT ('/*' .*? '*/') does not match, and
// the jar's lexer takes DIV and then MUL. This test pinned goscape's own
// recovery (one error, the rest of the input as a partial comment). RUN,
// testdata vectors r-cmt-*: `$a = calc(1 /* 2);` is the parser's error at
// the `*`, with no error of the lexer.
func TestLex_BlockComment_Unterminated(t *testing.T) {
	l := NewLexer("/* foo */ /* bar /*x", "bcu.rs2")
	c := &CollectingErrorListener{}
	l.AddErrorListener(c)
	var got []TokenType
	for tok := l.NextToken(); tok.Type != EOF; tok = l.NextToken() {
		if tok.Type != WHITESPACE {
			got = append(got, tok.Type)
		}
	}
	want := []TokenType{BLOCK_COMMENT, DIV, MUL, IDENTIFIER, DIV, MUL, IDENTIFIER}
	if !slices.Equal(got, want) {
		t.Errorf("tokens = %v, want %v", got, want)
	}
	if len(c.Errors) != 0 {
		t.Errorf("got errors %v, want none", c.Errors)
	}
}

func TestLex_String_Unterminated_Newline(t *testing.T) {
	l := NewLexer("\"foo\nbar", "su.rs2")
	c := &CollectingErrorListener{}
	l.AddErrorListener(c)
	tokens := drainTokens(t, l)
	if len(c.Errors) == 0 {
		t.Errorf("no errors fired, want ≥1")
	}
	if l.currentMode() != modeDefault {
		t.Errorf("mode after recovery != modeDefault")
	}
	if tokens[0].Type != QUOTE_OPEN {
		t.Errorf("first token = %s, want QUOTE_OPEN", tokens[0].Type)
	}
	for _, tok := range tokens {
		if tok.Type == QUOTE_CLOSE {
			t.Errorf("unexpected QUOTE_CLOSE in unterminated string")
		}
	}
}

// TestLex_String_Unterminated_Newline_Position: the error is at the line end
// the string runs into. RUN against the jar this pin runs: for
// `mes("<");` its lexer reports "token recognition error at: '\n'" at column
// 10 of the line, the newline — the string in question opens at the second
// quote, column 7, and its text at column 8, where goscape placed the error.
func TestLex_String_Unterminated_Newline_Position(t *testing.T) {
	l := NewLexer("mes(\"<\");\nx", "su.rs2")
	c := &CollectingErrorListener{}
	l.AddErrorListener(c)
	drainTokens(t, l)
	if len(c.Errors) == 0 {
		t.Fatal("no errors fired, want ≥1")
	}
	if e := c.Errors[0]; e.Line != 1 || e.Column != 10 {
		t.Errorf("first error at %d:%d, want 1:10", e.Line, e.Column)
	}
}

func TestLex_String_Unterminated_EOF(t *testing.T) {
	l := NewLexer("\"foo", "se.rs2")
	c := &CollectingErrorListener{}
	l.AddErrorListener(c)
	_ = drainTokens(t, l)
	if len(c.Errors) == 0 {
		t.Errorf("no errors fired")
	}
}

func TestLex_CharLiteral_Unterminated(t *testing.T) {
	l := NewLexer("'a", "cu.rs2")
	c := &CollectingErrorListener{}
	l.AddErrorListener(c)
	_ = drainTokens(t, l)
	if len(c.Errors) == 0 {
		t.Errorf("no errors fired")
	}
}
