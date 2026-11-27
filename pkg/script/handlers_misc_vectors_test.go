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
)

func TestDebugOps_ReferenceVectors(t *testing.T) {
	replayVectors(t, debugOpsVectors, &vecOptions{rows: 35,
		preps: map[string]func(*vecFixture, string){
			"production": func(fx *vecFixture, arg string) {
				fx.world.mapProduction = 0
				if arg != "0" {
					fx.world.mapProduction = 1
				}
			},
			"cyclestats": func(fx *vecFixture, _ string) {
				for i := range fx.world.lastCycleStats {
					fx.world.lastCycleStats[i] = 1000 + i
				}
			},
		}})
}

func TestEnumOps_ReferenceVectors(t *testing.T) {
	replayVectors(t, enumOpsVectors, &vecOptions{rows: 20})
}
