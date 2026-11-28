package lexer

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

// TestLex_String_InvalidEscape: a backslash in a string that begins no
// StringEscapeSequence (`\\`, `\"`, `\<`) is reported by the lexer where it
// stands, and it and the character after it — of however many bytes, a
// newline included — are dropped; the lexer goes on inside the string. The
// positions are those of the jar this pin runs ("token recognition error at:
// '\b'"), from a RUN of it over these lines as line 2 of a source
// (testdata/vectors245.2 n-str-00, -05, -06, -10, -11, -14, -15, o-str-07,
// -08, -13, o-str-two).
//
// The last two also pin that the lexer ends: on a backslash at the line end
// it used not to advance, and looped until the process ran out of memory.
func TestLex_String_InvalidEscape(t *testing.T) {
	for _, tc := range []struct {
		src  string
		want []string // line:column of each escape error
		text string   // the string's text tokens, joined
	}{
		{`mes("a\'b");`, []string{"1:7"}, "ab"},
		{`mes("\b");`, []string{"1:6"}, ""},
		{`mes("a\b\c");`, []string{"1:7", "1:9"}, "a"},
		{`mes("ab\<cd\e");`, []string{"1:12"}, `ab\<cd`},
		{`mes("\<\b");`, []string{"1:8"}, `\<`},
		{`mes("a\ b");`, []string{"1:7"}, "ab"},
		{`mes("\\\b");`, []string{"1:8"}, `\\`},
		{`mes("\é");`, []string{"1:6"}, ""},
		{`mes("\😀x");`, []string{"1:6"}, "x"},
		{"mes(\"a\\b\");\nmes(\"c\\d\");", []string{"1:7", "2:7"}, "ac"},
		{"mes(\"a\\\nb\");", []string{"1:7"}, "ab"},
		{`mes("a\`, []string{"1:7"}, "a"},
	} {
		lx := NewLexer(tc.src, "t.rs2")
		cl := &CollectingErrorListener{}
		lx.AddErrorListener(cl)
		var text strings.Builder
		tokens := 0
		for tok := lx.NextToken(); tok.Type != EOF; tok = lx.NextToken() {
			if tok.Type == STRING_TEXT {
				text.WriteString(tok.Text)
			}
			if tokens++; tokens > 100 {
				t.Fatalf("%q: the lexer does not end", tc.src)
			}
		}
		var got []string
		for _, e := range cl.Errors {
			if strings.Contains(e.Msg, "escape") {
				got = append(got, fmt.Sprintf("%d:%d", e.Line, e.Column))
			}
		}
		if !slices.Equal(got, tc.want) || text.String() != tc.text {
			t.Errorf("%q: escape errors at %v, text %q; want %v, %q (all errors: %+v)", tc.src, got, text.String(), tc.want, tc.text, cl.Errors)
		}
	}
}
