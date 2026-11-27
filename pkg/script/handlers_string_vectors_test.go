package script

import (
	_ "embed"
	"testing"
)

var (
	//go:embed testdata/ts254_stringops_vectors.txt
	stringOpsVectors string
)

func TestStringOps_ReferenceVectors(t *testing.T) {
	replayVectors(t, stringOpsVectors, &vecOptions{rows: 356,
		deviation: func(fx *vecFixture, got, want string) string {
			if fx.row.op == "APPEND_CHAR" && uint16(fx.row.ints[0]) > 0xff {
				return "latin1-string"
			}
			return ""
		},
		want: map[string]int{"latin1-string": 10},
		preps: map[string]func(*vecFixture, string){
			"split": func(fx *vecFixture, arg string) {
				fx.s.SplitMesanim = int32(fx.file.toks["MESANIM"])
				switch arg {
				case "two":
					fx.s.SplitPages = [][]string{{"a", "b"}, {"c"}}
				case "four":
					fx.s.SplitPages = [][]string{{"a", "b", "c", "d"}}
				case "emptypage":
					fx.s.SplitPages = [][]string{{}}
				default:
					fx.s.SplitPages = nil
					fx.s.SplitMesanim = -1
				}
			},
			"splitanim": func(fx *vecFixture, arg string) {
				fx.s.SplitMesanim = int32(fx.file.tok(fx.t, arg))
			},
		}})
}
