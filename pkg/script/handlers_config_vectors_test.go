package script

import (
	_ "embed"
	"testing"
)

var (
	//go:embed testdata/ts289_locconfigops_vectors.txt
	locConfigOpsVectors string
	//go:embed testdata/ts289_npcconfigops_vectors.txt
	npcConfigOpsVectors string
	//go:embed testdata/ts289_objconfigops_vectors.txt
	objConfigOpsVectors string
)

func TestLocConfigOps_ReferenceVectors(t *testing.T) {
	replayVectors(t, locConfigOpsVectors, &vecOptions{rows: 91})
}

func TestNpcConfigOps_ReferenceVectors(t *testing.T) {
	replayVectors(t, npcConfigOpsVectors, &vecOptions{rows: 161})
}

func TestObjConfigOps_ReferenceVectors(t *testing.T) {
	replayVectors(t, objConfigOpsVectors, &vecOptions{rows: 252})
}
