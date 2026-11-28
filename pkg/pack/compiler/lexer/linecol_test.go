package lexer

import (
	"math/rand/v2"
	"testing"
)

// lineColFromStart is lineColAt as it was before it kept its scan: count
// from the first byte, every time.
func lineColFromStart(input string, at int) (line, col int) {
	if at < 0 {
		return 1, 0
	}
	line = 1
	for i := 0; i <= at && i < len(input); i++ {
		switch c := input[i]; c {
		case '\r':
			line++
			col = 0
			if i+1 < len(input) && input[i+1] == '\n' {
				i++
			}
		case '\n':
			line++
			col = 0
		default:
			if !isUTF8Continuation(c) {
				col++
			}
		}
	}
	if col > 0 {
		col--
	}
	return line, col
}

// TestLineColAt_ResumedScanIsTheScanFromTheStart: whatever order the offsets
// are asked in — ascending as the lexer asks them, repeated, or going back —
// the kept scan answers what a scan from the first byte does.
func TestLineColAt_ResumedScanIsTheScanFromTheStart(t *testing.T) {
	rng := rand.New(rand.NewPCG(1, 2))
	pieces := []string{"a", "b ", "\n", "\r", "\r\n", "é", "😀", "\t", "\n\n", "\r\r\n"}
	for range 200 {
		var input string
		for range rng.IntN(40) {
			input += pieces[rng.IntN(len(pieces))]
		}
		lx := NewLexer(input, "t")
		at := -1
		for range 60 {
			switch rng.IntN(10) {
			case 0: // anywhere, back included
				at = rng.IntN(len(input)+3) - 1
			case 1: // the same again
			default:
				at += rng.IntN(4)
			}
			line, col := lx.lineColAt(at)
			wantLine, wantCol := lineColFromStart(input, at)
			if line != wantLine || col != wantCol {
				t.Fatalf("%q at %d: %d:%d, from the start %d:%d", input, at, line, col, wantLine, wantCol)
			}
		}
	}
}
