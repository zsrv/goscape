package playerdata

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/zsrv/goscape/pkg/apiaccess"
	"github.com/zsrv/goscape/pkg/openapitest"
	"github.com/zsrv/goscape/pkg/problem"
)

func TestEnding(t *testing.T) {
	doc := openapitest.Load(t, openAPISpec)
	for _, over := range []bool{false, true} {
		t.Run(map[bool]string{false: "announced", true: "over"}[over], func(t *testing.T) {
			db, _ := memoryDB(t)
			w := newWorld(t, db, nil)
			ends := time.Now().UTC().Add(time.Hour)
			if over {
				ends = ends.Add(-2 * time.Hour)
			}
			w.exec(`INSERT INTO api_ending (api, version, deprecated_at, ends_at, instead, page) VALUES ('playerdata', 1, ?, ?, 'Use version 2.', 'https://dev.test/apis/playerdata')`, ends, ends)
			for _, path := range []string{"/v1/player", "/v1/player/experience", "/v1/openapi.yaml"} {
				for _, c := range []struct {
					target, token string
					status        int
				}{{path, w.tokens["Zezima"], 200}, {testPrefix + path, w.tokens["Tester 001"], 200}, {path, "", 401}, {path, "x", 401}} {
					if path == "/v1/openapi.yaml" {
						c.status = http.StatusOK
					}
					if over {
						c.status = http.StatusGone
					}
					r := w.do(c.target, c.token)
					if r.Code != c.status || r.Header().Get("Sunset") != ends.Format(http.TimeFormat) || r.Header().Get("Deprecation") == "" || r.Header().Get("Link") == "" {
						t.Errorf("over %t, %s: %d %v", over, c.target, r.Code, r.Header())
						continue
					}
					if over {
						if code(t, r) != apiaccess.CodeVersionRetired {
							t.Errorf("%s: %s", c.target, r.Body)
						}
						doc.Validate(t, c.target, doc.Response(t, path, r.Code, problem.ContentType), openapitest.Decode(t, r.Body.Bytes()))
					} else if path == "/v1/openapi.yaml" && strings.Count(r.Body.String(), "      deprecated: true\n") != 3 {
						t.Errorf("the document says nothing of it")
					}
				}
			}
		})
	}
}

// What nobody can be shown again is not kept any longer.
func TestPlayerData_SaysNothingOnceRetired(t *testing.T) {
	db, _ := memoryDB(t)
	w := newWorld(t, db, nil)
	w.exec(`UPDATE experience_state SET served_at = NULL`)
	w.exec(`INSERT INTO api_ending (api, version, deprecated_at, ends_at, instead, page) VALUES ('playerdata', 1, ?, ?, 'x', 'x')`, clock, clock)
	served := func() (n int) {
		if err := db.QueryRowContext(t.Context(), `SELECT COUNT(served_at) FROM experience_state`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	for _, retired := range []bool{true, false} { // one that is over may be let go on
		if retired {
			w.exec(`UPDATE api_ending SET retired_at = ?`, clock)
		} else {
			w.exec(`UPDATE api_ending SET retired_at = NULL`)
		}
		p := &PlayerData{log: noopLogger(), db: db, gate: apiaccess.NewGate(db, apiaccess.PlayerDataV1, 0, noopLogger())}
		if err := p.sayServing(t.Context(), db); err != nil {
			t.Fatal(err)
		}
		if (served() == 0) != retired {
			t.Errorf("retired %t: said to be served %t", retired, served() != 0)
		}
	}
}
