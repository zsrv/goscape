package script

import (
	_ "embed"
	"testing"
)

//go:embed testdata/ts274_locops_vectors.txt
var locOpsVectors string

func TestLocOps_ReferenceVectors(t *testing.T) {
	preps := vecEntityPreps(t)
	preps["zoned"] = func(fx *vecFixture, _ string) { vecRun(fx, OpLocFindAllZone, 0, vecX<<14|vecZ) }
	preps["findnext"] = func(fx *vecFixture, _ string) { vecRun(fx, OpLocFindNext, 0) }
	replayVectors(t, locOpsVectors, &vecOptions{
		rows:      720,
		preps:     preps,
		translate: vecEntityTranslate,
		setup:     vecEntitySetup,
	})
}
