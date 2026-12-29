package feed

import (
	"net/http"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/zsrv/goscape/pkg/apiaccess"
	events "github.com/zsrv/goscape/pkg/feed"
	"github.com/zsrv/goscape/pkg/openapitest"
	"github.com/zsrv/goscape/pkg/problem"
)

func (w *world) end(at time.Time) {
	w.t.Helper()
	w.exec(`INSERT INTO api_ending (api, version, deprecated_at, ends_at, instead, page) VALUES ('feed', 1, ?, ?, 'Use version 2.', 'https://dev.test/apis/feed')`, time.Now().UTC(), at.UTC())
}

func TestEnding(t *testing.T) {
	doc := openapitest.Load(t, openAPISpec)
	for _, over := range []bool{false, true} {
		t.Run(map[bool]string{false: "announced", true: "over"}[over], func(t *testing.T) {
			w := newWorld(t, testDB(t), nil)
			ends := time.Now().UTC().Add(time.Hour)
			if over {
				ends = ends.Add(-2 * time.Hour)
			}
			w.end(ends)
			for _, path := range []string{"/v1/events", "/v1/events/stream", "/v1/openapi.yaml"} {
				if path == "/v1/events/stream" && !over {
					continue // it would not end; TestStream_Ending
				}
				for _, c := range []struct {
					target, token string
					status        int
				}{{path, w.tokens[apiaccess.Production], 200}, {testPrefix + path, w.tokens[apiaccess.Test], 200}, {path, "", 401}, {path, "x", 401}} {
					if path == "/v1/openapi.yaml" {
						c.status = http.StatusOK
					}
					if over {
						c.status = http.StatusGone
					}
					r := w.do(request(c.target, c.token))
					if r.Code != c.status || r.Header().Get("Sunset") != ends.Format(http.TimeFormat) || r.Header().Get("Deprecation") == "" || r.Header().Get("Link") == "" {
						t.Errorf("over %t, %s: %d %v", over, c.target, r.Code, r.Header())
						continue
					}
					if over {
						if code(t, r) != apiaccess.CodeVersionRetired {
							t.Errorf("%s: %s", c.target, r.Body)
						}
						doc.Validate(t, c.target, doc.Response(t, path, r.Code, problem.ContentType), openapitest.Decode(t, r.Body.Bytes()))
					} else if path == "/v1/openapi.yaml" && !strings.Contains(r.Body.String(), "      deprecated: true\n") {
						t.Errorf("the document says nothing of it")
					}
				}
			}
		})
	}
}

// Of a retired feed no more events are written.
func TestFeed_SaysNothingOnceRetired(t *testing.T) {
	w := newWorld(t, testDB(t), nil)
	w.exec(`UPDATE feed_state SET served_at = NULL`)
	w.end(time.Now())
	for _, retired := range []bool{true, false} { // one that is over may be let go on
		if retired {
			w.exec(`UPDATE api_ending SET retired_at = ?`, time.Now().UTC())
		} else {
			w.exec(`UPDATE api_ending SET retired_at = NULL`)
		}
		f := &Feed{log: noopLogger(), db: w.db, gate: apiaccess.NewGate(w.db, apiaccess.FeedV1, 0, noopLogger())}
		if err := f.sayServing(t.Context(), w.db); err != nil {
			t.Fatal(err)
		}
		if on, err := events.Served(t.Context(), w.db, time.Now()); err != nil || on == retired {
			t.Errorf("retired %t: said to be served %t (%v)", retired, on, err)
		}
	}
}

// A stream that is open when the version ends is told so, and ends.
func TestStream_Ending(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newLive(t, nil)
		l.end(time.Now().Add(10 * time.Minute))
		s := l.listen("/v1/events/stream", l.tokens[apiaccess.Production], "")
		if s.header.Get("Sunset") == "" || s.header.Get("Deprecation") == "" {
			t.Errorf("%v", s.header)
		}
		l.up(1, 21)
		l.look()
		time.Sleep(9 * time.Minute)
		s.want("Zezima=21 ")
		time.Sleep(time.Minute + 2*checkEvery + time.Second)
		s.want("end VersionRetired.")
		if s := l.listen("/v1/events/stream", l.tokens[apiaccess.Production], ""); s.status != http.StatusGone {
			t.Errorf("a new one: %d", s.status)
		}
	})
}
