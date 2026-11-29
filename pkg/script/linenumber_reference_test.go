package script

import (
	"encoding/hex"
	"fmt"
	"os"
	"strings"
	"testing"
)

// TestLineNumber_ReferenceVectors replays testdata/ts225_linenumber.txt: what
// `${script.lineNumber(pc)}` — the line a script error's backtrace prints
// (ScriptRunner.ts:195,200 @e1dea19f) — is for eleven line tables at twelve
// pcs each, RUN under bun at the pin by testdata/ts225gen/linenumber.mts on
// scripts the reference decoded from the blobs in the file. A missing line is
// "undefined" (an empty table, a first entry above the pc) and both columns
// of the table are signed. goscape printed 0 for the first and read both
// columns unsigned.
func TestLineNumber_ReferenceVectors(t *testing.T) {
	raw, err := os.ReadFile("testdata/ts225_linenumber.txt")
	if err != nil {
		t.Fatal(err)
	}
	checked := 0
	for line := range strings.Lines(string(raw)) {
		blobHex, results, ok := strings.Cut(strings.TrimSuffix(line, "\n"), "\t")
		if !ok {
			t.Fatalf("malformed vector %q", line)
		}
		blob, err := hex.DecodeString(blobHex)
		if err != nil {
			t.Fatal(err)
		}
		f, err := Decode(blob)
		if err != nil {
			t.Fatalf("Decode(%s): %v; the reference decodes it", blobHex, err)
		}
		for result := range strings.FieldsSeq(results) {
			pcText, want, _ := strings.Cut(result, "=")
			var pc int
			if _, err := fmt.Sscan(pcText, &pc); err != nil {
				t.Fatal(err)
			}
			if got := lineText(f, pc); got != want {
				t.Errorf("line table pcs=%v lines=%v, pc %d: %q, want %q", f.PCs, f.Lines, pc, got, want)
			}
			checked++
		}
	}
	if checked != 11*12 {
		t.Errorf("checked %d results, want %d", checked, 11*12)
	}
}
