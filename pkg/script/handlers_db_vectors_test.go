package script

import (
	_ "embed"
	"strings"
	"testing"
)

var (
	//go:embed testdata/ts244_dbops_vectors.txt
	dbOpsVectors string
)

func TestDbOps_ReferenceVectors(t *testing.T) {
	replayVectors(t, dbOpsVectors, &vecOptions{rows: 744,
		deviation: func(fx *vecFixture, got, want string) string {
			if fx.row.op == "DB_FIND_REFINE" && strings.Contains(got, "find_db pointer not set") && len(fx.row.prep) == 0 {
				return "SYNC289-D5 find_db"
			}
			return ""
		},
		want: map[string]int{"SYNC289-D5 find_db": 10},
		preps: map[string]func(*vecFixture, string){
			"db": func(fx *vecFixture, arg string) {
				table := fx.file.cfg.dbTables[fx.file.toks["TINT"]]
				fx.s.DbTable = table
				fx.s.Pointers |= PtrFindDb
				fx.s.DbRow = -1
				if arg == "mid" {
					fx.s.DbRow = 0
				}
				switch arg {
				case "empty":
					fx.s.DbRowQuery = []int{}
				case "badrow":
					fx.s.DbRowQuery = []int{fx.file.toks["DBROWCOUNT"] + 5}
				default:
					fx.s.DbRowQuery = fx.file.cfg.DbRowsInTable(table.ID)[:3]
				}
			},
		}})
}
