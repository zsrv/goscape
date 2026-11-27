package script

import (
	_ "embed"
	"testing"
)

var (
	//go:embed testdata/ts245_numberops_vectors.txt
	numberOpsVectors string
)

// TestNumberOps_ReferenceVectors replays NumberOps.ts as RUN at the pin under
// bun. No row is excused: rev-274's "pow-libm" difference (POW of 2^53 and
// more, which V8 takes from the host's libm) does not show here — the 22 such
// rows in the file come out of bun's Math.pow as they come out of math.Pow.
func TestNumberOps_ReferenceVectors(t *testing.T) {
	replayVectors(t, numberOpsVectors, &vecOptions{rows: 1320})
}
