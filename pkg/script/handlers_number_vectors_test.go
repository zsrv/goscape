package script

import (
	_ "embed"
	"math"
	"testing"
)

var (
	//go:embed testdata/ts254_numberops_vectors.txt
	numberOpsVectors string
)

func TestNumberOps_ReferenceVectors(t *testing.T) {
	replayVectors(t, numberOpsVectors, &vecOptions{
		rows: 1322,
		deviation: func(fx *vecFixture, got, want string) string {
			if fx.row.op == "POW" && math.Abs(math.Pow(float64(fx.row.ints[0]), float64(fx.row.ints[1]))) >= 1<<53 {
				return "pow-libm"
			}
			return ""
		},
		want: map[string]int{"pow-libm": 5},
	})
}
