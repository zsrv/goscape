package script

import (
	_ "embed"
	"testing"
)

var (
	//go:embed testdata/ts244_debugops_vectors.txt
	debugOpsVectors string
	//go:embed testdata/ts244_enumops_vectors.txt
	enumOpsVectors string
	//go:embed testdata/ts244_structops_vectors.txt
	structOpsVectors string
)

func TestDebugOps_ReferenceVectors(t *testing.T) {
	replayVectors(t, debugOpsVectors, &vecOptions{rows: 9})
}

func TestEnumOps_ReferenceVectors(t *testing.T) {
	replayVectors(t, enumOpsVectors, &vecOptions{rows: 20})
}

func TestStructOps_ReferenceVectors(t *testing.T) {
	replayVectors(t, structOpsVectors, &vecOptions{rows: 32})
}
