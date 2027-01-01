package hiscore

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"go.opentelemetry.io/otel/attribute"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"

	"github.com/zsrv/goscape/pkg/apiaccess"
	"github.com/zsrv/goscape/pkg/gamedb"
	"github.com/zsrv/goscape/pkg/openapitest"
	"github.com/zsrv/goscape/pkg/problem"
)

// both is the API with its two environments, and an app with a token for
// each.
type both struct {
	t      *testing.T
	a      *api
	db     *gamedb.DB
	mux    *http.ServeMux
	tokens map[apiaccess.Environment]string
}

func newBoth(t *testing.T, edit func(*Config)) *both {
	t.Helper()
	b := &both{t: t, db: createTestDB(t), mux: http.NewServeMux(), tokens: map[apiaccess.Environment]string{}}
	cfg := defaultConfig(t)
	if edit != nil {
		edit(&cfg)
	}
	var err error
	if b.a, err = newAPI(cfg, NewStore(b.db), noopLogger()); err != nil {
		t.Fatal(err)
	}
	made, err := newMadeUp(t.Context(), cfg.Profile, SkillsOf(cfg.Revision), noopLogger())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(made.close)
	b.a.register(b.mux)
	b.a.testEnvironment(made.store).register(b.mux)

	now := time.Now().UTC()
	b.exec(`INSERT INTO portal_account (email, email_verified, password_hash, status, created_at, updated_at) VALUES ('a@example.com', 1, 'x', 'active', ?, ?)`, now, now)
	b.exec(`INSERT INTO developer_team (public_id, name, created_at) VALUES ('t', 'T', ?)`, now)
	b.exec(`INSERT INTO developer_member (public_id, team_id, account_id, role, joined_at) VALUES ('m', 1, 1, 'lead', ?)`, now)
	b.exec(`INSERT INTO developer_app (public_id, team_id, name, created_at) VALUES ('the-app', 1, 'A', ?)`, now)
	b.exec(`INSERT INTO developer_grant (app_id, permission, per_minute, granted_at) VALUES (1, ?, 5, ?)`, apiaccess.HiscoresRead, now)
	for _, env := range apiaccess.Environments {
		b.exec(`INSERT INTO developer_client (client_id, app_id, environment) VALUES (?, 1, ?)`, string(env), string(env))
		b.exec(`INSERT INTO developer_secret (public_id, client_id, slot, secret_hash, hint, created_at) VALUES (?, ?, 1, ?, 'x', ?)`, string(env), string(env), apiaccess.Hash(string(env)), now)
		tok, err := apiaccess.Issue(t.Context(), b.db, now, string(env), string(env), "")
		if err != nil {
			t.Fatal(err)
		}
		b.tokens[env] = tok.Raw
	}
	return b
}

func (b *both) exec(query string, args ...any) {
	b.t.Helper()
	if _, err := b.db.ExecContext(b.t.Context(), b.db.Rebind(query), args...); err != nil {
		b.t.Fatalf("%s: %v", query, err)
	}
}

// get asks for target from addr, with a token unless it is "".
func (b *both) get(target, token, addr string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodGet, target, nil)
	r.RemoteAddr = addr + ":1"
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	w := httptest.NewRecorder()
	b.mux.ServeHTTP(w, r)
	return w
}

func problemCode(t *testing.T, w *httptest.ResponseRecorder) string {
	t.Helper()
	if w.Code < 400 {
		return ""
	}
	var d problem.Details
	if err := json.Unmarshal(w.Body.Bytes(), &d); err != nil {
		t.Fatalf("%d, not a problem: %s", w.Code, w.Body)
	}
	return d.Code
}

// Every route takes a token of its own environment, refuses any other, and
// answers without one; the refusals are what the document says.
func TestApps_EveryRoute(t *testing.T) {
	doc := openapitest.Load(t, openAPISpec)
	b := newBoth(t, func(c *Config) { c.BackstopRate = 0 })
	b.exec(`UPDATE developer_grant SET per_minute = 100`)
	id := insertAccount(t, b.db, "zezima", 0, nil)
	insertHiscore(t, b.db, "hiscore_large", id, "main", 0, 1893, 130_344_310, testClock)
	insertHiscore(t, b.db, "hiscore", id, "main", 1, 99, 130_344_310, testClock)
	documented := doc.At(t, "paths")
	targets := map[string]string{"/v1/skills": "/v1/skills", "/v1/leaderboards/{skill}": "/v1/leaderboards/attack", "/v1/openapi.yaml": "/v1/openapi.yaml"}
	for path := range documented {
		for _, env := range apiaccess.Environments {
			target := targets[path]
			if path == "/v1/players/{player}" {
				target = map[apiaccess.Environment]string{apiaccess.Test: "/v1/players/Tester%20001", apiaccess.Production: "/v1/players/Zezima"}[env]
			}
			if target == "" {
				t.Fatalf("nothing to ask for %s", path)
			}
			other := apiaccess.Production
			if env == other {
				other = apiaccess.Test
			} else {
				target = testPrefix + target
			}
			for _, c := range []struct {
				token  string
				status int
				code   string
			}{
				{"", 200, ""}, {b.tokens[env], 200, ""}, {"made up", 401, apiaccess.CodeInvalidToken}, {b.tokens[other], 403, apiaccess.CodeWrongEnvironment},
			} {
				w := b.get(target, c.token, "192.0.2.1")
				if w.Code != c.status || problemCode(t, w) != c.code {
					t.Errorf("GET %s with %q: %d %s", target, c.token, w.Code, w.Body)
					continue
				}
				if c.status >= 400 {
					doc.Validate(t, target, doc.Response(t, path, c.status, problem.ContentType), openapitest.Decode(t, w.Body.Bytes()))
					if w.Header().Get("WWW-Authenticate") == "" || w.Header().Get("Cache-Control") != "no-store" {
						t.Errorf("GET %s %d: %v", target, c.status, w.Header())
					}
				}
			}
		}
	}
	// Neither environment has the other's players, or an address that is
	// not in the document.
	for target, want := range map[string]string{
		"/v1/players/Tester%20001": codePlayerNotFound, "/test/v1/players/Zezima": codePlayerNotFound, "/test/v1/x": codeEndpointNotFound, "/test/": codeEndpointNotFound,
	} {
		if got := problemCode(t, b.get(target, "", "192.0.2.1")); got != want {
			t.Errorf("GET %s: %q, want %q", target, got, want)
		}
	}
}

// An app has its own limit, whatever its address asks for besides; and
// tokens that are not known count for the address.
func TestApps_Limits(t *testing.T) {
	b := newBoth(t, func(c *Config) { c.BackstopRate = 3 })
	const home, away = "192.0.2.1", "192.0.2.2"
	live := b.tokens[apiaccess.Production]
	statuses := func(token, addr string, n int) (out []int) {
		for range n {
			out = append(out, b.get("/v1/skills", token, addr).Code)
		}
		return out
	}
	if got := statuses(live, home, 7); !slices.Equal(got, []int{200, 200, 200, 200, 200, 429, 429}) {
		t.Errorf("an app that may ask five times: %v", got)
	}
	if got := statuses("", home, 3); !slices.Equal(got, []int{200, 200, 429}) {
		t.Errorf("its address without a token, after it looked one up: %v", got)
	}
	if got := statuses("made up", away, 4); !slices.Equal(got, []int{401, 401, 401, 429}) {
		t.Errorf("tokens that do not exist: %v", got)
	}
	w := b.get("/v1/skills", live, away)
	if w.Code != 429 || w.Header().Get("Retry-After") == "" {
		t.Errorf("the app from somewhere else: %d %v", w.Code, w.Header())
	}
}

// Somebody else's Authorization header is no token.
func TestApps_OtherSchemesAreIgnored(t *testing.T) {
	b := newBoth(t, nil)
	r := httptest.NewRequest(http.MethodGet, "/v1/skills", nil)
	r.SetBasicAuth("gateway", "x")
	w := httptest.NewRecorder()
	b.mux.ServeHTTP(w, r)
	if w.Code != http.StatusOK {
		t.Errorf("%d %s", w.Code, w.Body)
	}
}

func TestApps_DatabaseAway(t *testing.T) {
	b := newBoth(t, nil)
	if err := b.db.Close(); err != nil {
		t.Fatal(err)
	}
	if w := b.get("/v1/skills", b.tokens[apiaccess.Production], "192.0.2.1"); w.Code != 500 || problemCode(t, w) != codeInternalError {
		t.Errorf("%d %s", w.Code, w.Body)
	}
}

// The made-up players are what openapi.yaml says of them.
func TestMadeUp(t *testing.T) {
	b := newBoth(t, func(c *Config) { c.BackstopRate = 0 })
	board := func(skill, query string) (out leaderboardResponse) {
		t.Helper()
		w := b.get("/test/v1/leaderboards/"+skill+"?"+query, "", "192.0.2.1")
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil || w.Code != 200 {
			t.Fatalf("%s: %d %s", skill, w.Code, w.Body)
		}
		return out
	}
	boards := []string{SkillOverall}
	for _, s := range SkillsOf(testRevision).All() {
		boards = append(boards, s.Name)
	}
	short := 0
	for _, skill := range boards {
		var all []boardEntry
		for cursor := ""; ; {
			page := board(skill, "limit=50&cursor="+url.QueryEscape(cursor))
			all = append(all, page.Entries...)
			if cursor = page.NextCursor; cursor == "" {
				break
			}
		}
		if len(all) < 60 || len(all) > madeUpPlayers || (skill == SkillOverall) != (len(all) == madeUpPlayers) {
			t.Errorf("%s: %d players", skill, len(all))
		}
		if len(all) < madeUpPlayers {
			short++
		}
		if first := all[0].Player; first.Name != "Tester 001" || first.ID != "00000000-0000-4000-8000-000000000001" {
			t.Errorf("%s: %+v is first", skill, first)
		}
		at := map[string]int{}
		for i, e := range all {
			at[e.Player.Name] = i
			if e.Rank != int64(i+1) || e.XP < 0 || (skill != SkillOverall && (e.Level < minBoardLevel || e.Level > 99)) {
				t.Errorf("%s: place %d is %+v", skill, i+1, e)
			}
		}
		ahead, behind := at[fmt.Sprintf("Tester %03d", tieAhead)], at[fmt.Sprintf("Tester %03d", tieBehind)]
		if ahead+1 != behind || all[ahead].XP != all[behind].XP || all[ahead].Level != all[behind].Level {
			t.Errorf("%s: the two who are equal: %+v and %+v", skill, all[ahead], all[behind])
		}
	}
	if short == 0 {
		t.Error("everybody is on every board")
	}
	w := b.get("/test/v1/players/Tester%20120", "", "192.0.2.1")
	var last playerResponse
	if err := json.Unmarshal(w.Body.Bytes(), &last); err != nil || last.Overall == nil || slices.ContainsFunc(last.Skills, func(e skillEntry) bool { return e.Ranked }) {
		t.Errorf("the last one, on overall alone: %s", w.Body)
	}
	// Other APIs' test environments have the same players.
	testers := Testers(testRevision)
	if len(testers) != madeUpPlayers {
		t.Errorf("%d testers", len(testers))
	}
	for _, n := range []int{1, tieAhead, tieBehind, 77, madeUpPlayers} {
		who := testers[n-1]
		var card playerResponse
		if w := b.get("/test/v1/players/"+who.ID, "", "192.0.2.1"); json.Unmarshal(w.Body.Bytes(), &card) != nil || card.Player != (player{who.ID, who.Name}) || *card.Overall.Level != who.Total {
			t.Errorf("tester %d: %+v here, %s there", n, who, w.Body)
			continue
		}
		on := 0
		for _, e := range card.Skills {
			if e.Ranked {
				on++
			}
			if e.Ranked != (who.Levels[e.Name] != 0) || e.Ranked && *e.Level != who.Levels[e.Name] {
				t.Errorf("tester %d, %s: %d here, %+v there", n, e.Name, who.Levels[e.Name], e)
			}
		}
		if on != len(who.Levels) {
			t.Errorf("tester %d: on %d boards, %d here", n, on, len(who.Levels))
		}
	}
	// They are the same the next time, down to what a cache goes by.
	made, err := newMadeUp(t.Context(), b.a.cfg.Profile, b.a.skills, noopLogger())
	if err != nil {
		t.Fatal(err)
	}
	defer made.close()
	again := http.NewServeMux()
	b.a.testEnvironment(made.store).register(again)
	for _, target := range []string{"/test/v1/players/Tester%20077", "/test/v1/leaderboards/overall?limit=100"} {
		w := httptest.NewRecorder()
		again.ServeHTTP(w, httptest.NewRequest(http.MethodGet, target, nil))
		if x, y := b.get(target, "", "a").Header().Get("ETag"), w.Header().Get("ETag"); x == "" || x != y {
			t.Errorf("%s: ETags %q and %q", target, x, y)
		}
	}
}

// What is measured has a name for each kind of request and none for an app.
func TestMetrics(t *testing.T) {
	reader := sdkmetric.NewManualReader()
	b := newBoth(t, func(c *Config) {
		c.BackstopRate = 2
		c.Meter = sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader)).Meter("test")
	})
	b.get("/v1/skills", b.tokens[apiaccess.Production], "a")
	b.get("/v1/skills", b.tokens[apiaccess.Test], "b")
	b.get("/test/v1/skills", b.tokens[apiaccess.Test], "b")
	for range 3 {
		b.get("/v1/skills", "", "c")
	}
	var rm metricdata.ResourceMetrics
	if err := reader.Collect(t.Context(), &rm); err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, p := range rm.ScopeMetrics[0].Metrics[0].Data.(metricdata.Sum[int64]).DataPoints {
		var labels []string
		for _, k := range []attribute.Key{"goscape.api.name", "goscape.api.environment", "goscape.api.caller", "goscape.api.result"} {
			v, _ := p.Attributes.Value(k)
			labels = append(labels, v.AsString())
		}
		if p.Attributes.Len() != len(labels) {
			t.Errorf("other attributes: %v", p.Attributes)
		}
		got = append(got, fmt.Sprintf("%s %d", strings.Join(labels, " "), p.Value))
	}
	slices.Sort(got)
	want := []string{
		"hiscores production anonymous admitted 2", "hiscores production anonymous refused 1",
		"hiscores production app admitted 1", "hiscores production app refused 1", "hiscores test app admitted 1",
	}
	if !slices.Equal(got, want) {
		t.Errorf("got %q\nwant %q", got, want)
	}
}
