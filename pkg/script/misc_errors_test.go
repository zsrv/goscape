package script

import (
	_ "embed"
	"strings"
	"testing"
)

//go:embed testdata/ts245_misc_errors.txt
var miscErrorVectors string

// miscErrorMessage is the message testdata/ts245_misc_errors.txt records for
// command provoked the given way (testdata/ts245gen/misc.mts).
func miscErrorMessage(t *testing.T, command, how string) string {
	t.Helper()
	for line := range strings.SplitSeq(strings.TrimSpace(miscErrorVectors), "\n") {
		f := strings.Split(line, "\t")
		if len(f) == 3 && f[0] == command && strings.HasPrefix(f[1], how) {
			return f[2]
		}
	}
	t.Fatalf("no recorded message for %s (%s)", command, how)
	return ""
}

// TestErrEntityListFull_ReferenceMessage: the error WorldVars.AddNpcAt returns
// for a full npc list carries what NPC_ADD throws in the reference then.
func TestErrEntityListFull_ReferenceMessage(t *testing.T) {
	if got, want := ErrEntityListFull.Error(), miscErrorMessage(t, "NPC_ADD", "every npc id taken"); got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}
