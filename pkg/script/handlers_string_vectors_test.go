package script

import (
	_ "embed"
	"testing"
)

var (
	//go:embed testdata/ts244_stringops_vectors.txt
	stringOpsVectors string
)

func TestStringOps_ReferenceVectors(t *testing.T) {
	replayVectors(t, stringOpsVectors, &vecOptions{rows: 164,
		deviation: func(fx *vecFixture, got, want string) string {
			if fx.row.op == "APPEND_CHAR" && uint16(fx.row.ints[0]) > 0xff {
				return "latin1-string"
			}
			return ""
		},
		want: map[string]int{"latin1-string": 10},
	})
}
