package script

import (
	_ "embed"
	"testing"
)

var (
	//go:embed testdata/ts225_numberops_vectors.txt
	numberOpsVectors string
)

// At this pin the vectors were produced under bun (JavaScriptCore), the
// runtime Engine-TS e1dea19f runs on. Its Math.pow agrees with Go's math.Pow
// on every POW row, the five of 2^53 and more included — the rows rev-274,
// generated under node (V8), has to set aside as "pow-libm". Nothing is set
// aside here.
func TestNumberOps_ReferenceVectors(t *testing.T) {
	replayVectors(t, numberOpsVectors, &vecOptions{rows: 1320})
}
