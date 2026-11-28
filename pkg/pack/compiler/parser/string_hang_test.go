package parser

import (
	"testing"
	"time"

	"github.com/zsrv/goscape/pkg/pack/compiler/lexer"
)

// TestError_BackslashBeforeLineEndInStringTerminates pins that a string whose
// backslash is followed by a line end, or by the end of the file, is a syntax
// error at the backslash and that the parse RETURNS. Before the string-escape
// rule was ported the lexer reported the bad escape without consuming it and
// produced empty tokens forever: `goscape-cli compile` on either source ran
// until it was out of memory.
func TestError_BackslashBeforeLineEndInStringTerminates(t *testing.T) {
	for _, tc := range []struct{ name, src string }{
		{"line end", "[proc,t](int $i)\nmes(\"a\\\nb\");\n"},
		{"end of file", "[proc,t](int $i)\nmes(\"a\\"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			done := make(chan []lexer.SyntaxError, 1)
			go func() {
				p := NewScriptFileParser(tc.src, "<test>")
				cl := &lexer.CollectingErrorListener{}
				p.AddErrorListener(cl)
				p.ParseScriptFile()
				done <- cl.Errors
			}()
			select {
			case errs := <-done:
				if len(errs) == 0 || errs[0].Line != 2 || errs[0].Column != 7 {
					t.Fatalf("errors %+v, want the first at 2:7 (the backslash)", errs)
				}
			case <-time.After(10 * time.Second):
				t.Fatal("the parse did not return within 10 s")
			}
		})
	}
}
