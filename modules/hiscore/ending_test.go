package hiscore

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/zsrv/goscape/pkg/apiaccess"
	"github.com/zsrv/goscape/pkg/openapitest"
	"github.com/zsrv/goscape/pkg/problem"
)

// Everybody is told that the version ends, those without a token too, and
// from then on nobody gets anything else.
func TestEnding(t *testing.T) {
	doc := openapitest.Load(t, openAPISpec)
	for _, over := range []bool{false, true} {
		t.Run(map[bool]string{false: "announced", true: "over"}[over], func(t *testing.T) {
			b := newBoth(t, func(c *Config) { c.BackstopRate = 0 })
			b.exec(`UPDATE developer_grant SET per_minute = 100`)
			insertHiscore(t, b.db, "hiscore_large", insertAccount(t, b.db, "zezima", 0, nil), "main", 0, 1893, 130_344_310, testClock)
			ends := time.Now().UTC().Add(time.Hour)
			if over {
				ends = ends.Add(-2 * time.Hour)
			}
			b.exec(`INSERT INTO api_ending (api, version, deprecated_at, ends_at, instead, page) VALUES ('hiscores', 1, ?, ?, 'Use version 2.', 'https://dev.test/apis/hiscores')`, ends, ends)
			for path, target := range map[string]string{
				"/v1/skills": "/v1/skills", "/v1/players/{player}": "/v1/players/zezima", "/v1/leaderboards/{skill}": "/v1/leaderboards/overall", "/v1/openapi.yaml": "/v1/openapi.yaml",
			} {
				for _, c := range []struct{ target, token string }{
					{target, ""}, {target, b.tokens[apiaccess.Production]}, {target, "x"},
					{testPrefix + strings.Replace(target, "zezima", "Tester%20001", 1), b.tokens[apiaccess.Test]},
				} {
					w := b.get(c.target, c.token, "192.0.2.1")
					want := http.StatusOK
					if c.token == "x" {
						want = http.StatusUnauthorized
					}
					if over {
						want = http.StatusGone
					}
					if w.Code != want || w.Header().Get("Sunset") != ends.Format(http.TimeFormat) || !strings.HasPrefix(w.Header().Get("Deprecation"), "@") || !strings.Contains(w.Header().Get("Link"), "https://dev.test/apis/hiscores") {
						t.Errorf("over %t, %s: %d %v", over, c.target, w.Code, w.Header())
						continue
					}
					if over {
						if problemCode(t, w) != apiaccess.CodeVersionRetired {
							t.Errorf("%s: %s", c.target, w.Body)
						}
						doc.Validate(t, target, doc.Response(t, path, w.Code, problem.ContentType), openapitest.Decode(t, w.Body.Bytes()))
					} else if path == "/v1/openapi.yaml" && want == http.StatusOK {
						if op := openapitest.Load(t, w.Body.Bytes()).At(t, "paths", "/v1/skills", "get"); op["deprecated"] != true {
							t.Errorf("the document says nothing of it: %v", op)
						}
					}
				}
			}
		})
	}
}
