package feed

import (
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"go.opentelemetry.io/otel/attribute"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"

	"github.com/zsrv/goscape/modules/hiscore"
	"github.com/zsrv/goscape/pkg/apiaccess"
	events "github.com/zsrv/goscape/pkg/feed"
	"github.com/zsrv/goscape/pkg/skill"
)

func TestList(t *testing.T) {
	w := newWorld(t, testDB(t), nil)
	if l := w.list("/v1/events"); len(l.Events) != 0 || l.NextCursor != "0" || l.HasMore {
		t.Errorf("before anything has happened: %+v", l)
	}
	if b := w.get("/v1/events").Body.String(); b != `{"events":[],"nextCursor":"0","hasMore":false}` {
		t.Error(b)
	}
	for i := range 5 {
		w.up(int64(i%2+1), 20+i)
	}
	for target, want := range map[string]string{
		"/v1/events":                                   "Zezima=20 Durial321=21 Zezima=22 Durial321=23 Zezima=24 |5 false",
		"/v1/events?limit=2":                           "Zezima=20 Durial321=21 |2 true",
		"/v1/events?limit=2&cursor=2":                  "Zezima=22 Durial321=23 |4 true",
		"/v1/events?limit=2&cursor=4":                  "Zezima=24 |5 false",
		"/v1/events?cursor=5":                          "|5 false",
		"/v1/events?cursor=":                           "Zezima=20 Durial321=21 Zezima=22 Durial321=23 Zezima=24 |5 false",
		"/v1/events?player=" + durial:                  "Durial321=21 Durial321=23 |5 false",
		"/v1/events?player=" + strings.ToUpper(durial): "Durial321=21 Durial321=23 |5 false",
		"/v1/events?player=" + durial + "&player=" + zezima + "&limit=1": "Zezima=20 |1 true",
		"/v1/events?type=PlayerDeleted":                                  "|5 false",
		"/v1/events?type=PlayerDeleted&type=LevelUp&limit=1":             "Zezima=20 |1 true",
		"/v1/events?something=else&limit=1":                              "Zezima=20 |1 true",
	} {
		l := w.list(target)
		if got := short(l.Events) + "|" + l.NextCursor + " " + strconv.FormatBool(l.HasMore); got != want {
			t.Errorf("%s: %q, want %q", target, got, want)
		}
	}
	if h := w.get("/v1/events").Header(); h.Get("Cache-Control") != "no-store" || h.Get("Content-Type") != "application/json; charset=utf-8" {
		t.Errorf("%v", h)
	}
}

func TestList_BadRequests(t *testing.T) {
	w := newWorld(t, testDB(t), nil)
	w.up(1, 20)
	many := strings.Repeat("&player="+zezima, maxPlayers)
	if r := w.get("/v1/events?limit=1" + many); r.Code != http.StatusOK {
		t.Errorf("as many players as there may be: %d %s", r.Code, r.Body)
	}
	for _, path := range []string{"/v1/events", "/v1/events/stream", "/test/v1/events", "/test/v1/events/stream"} {
		for _, q := range []string{
			"cursor=x", "cursor=-1", "cursor=%2B1", "cursor=01", "cursor=1.0", "cursor=99999999999999999999", "cursor=9223372036854775807",
			"type=levelup", "type=", "type=LevelUp&type=x",
			"player=zezima", "player=", "player=" + zezima + "&player=x", "player=" + zezima + many,
			"cursor=1;limit=1", "x=%zz",
		} {
			if r := w.get(path + "?" + q); r.Code != http.StatusBadRequest || code(t, r) != codeInvalidParameter {
				t.Errorf("%s?%.80s: %d %.200s", path, q, r.Code, r.Body)
			}
		}
	}
	for _, q := range []string{"limit=0", "limit=501", "limit=x", "limit=-1", "limit=1.5"} {
		if r := w.get("/v1/events?" + q); r.Code != http.StatusBadRequest || code(t, r) != codeInvalidParameter {
			t.Errorf("%s: %d %s", q, r.Code, r.Body)
		}
	}
	if r := w.get("/v1/events?limit=500"); r.Code != http.StatusOK {
		t.Errorf("the largest page: %d %s", r.Code, r.Body)
	}
	for _, target := range []string{"/", "/v1", "/v1/events/", "/v1/events/1", "/v2/events", "/test", "/test/", "/test/v1/x"} {
		if r := w.do(request(target, "")); r.Code != http.StatusNotFound || code(t, r) != codeEndpointNotFound {
			if target == "/test" && r.Code/100 == 3 {
				continue // the mux sends it to /test/
			}
			t.Errorf("%s: %d %s", target, r.Code, r.Body)
		}
	}
}

// A place whose events are gone is not one to go on from without a word.
func TestList_Expired(t *testing.T) {
	w := newWorld(t, testDB(t), nil)
	for i := range 3 {
		w.up(1, 20+i)
	}
	w.exec(`UPDATE feed_event SET stored_at = ? WHERE seq <= 2`, time.Now().UTC().Add(-events.Keep-time.Hour))
	if err := events.Tidy(t.Context(), w.db, time.Now()); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/v1/events?cursor=1", "/v1/events/stream?cursor=1", "/test/v1/events?cursor=1"} {
		if r := w.get(path); r.Code != http.StatusBadRequest || code(t, r) != codeCursorExpired {
			t.Errorf("%s: %d %s", path, r.Code, r.Body)
		}
	}
	if l := w.list("/v1/events?cursor=2"); short(l.Events) != "Zezima=22 " {
		t.Errorf("the oldest place that will do: %+v", l)
	}
	if l := w.list("/v1/events"); short(l.Events) != "Zezima=22 " {
		t.Errorf("from the beginning: %+v", l)
	}
}

func TestTokens(t *testing.T) {
	w := newWorld(t, testDB(t), func(c *Config) { c.BackstopRate = 3 })
	prod, test := w.tokens[apiaccess.Production], w.tokens[apiaccess.Test]
	for _, c := range []struct {
		target, token string
		status        int
		code          string
	}{
		{"/v1/events", "", 401, "TokenRequired"},
		{"/v1/events/stream", "", 401, "TokenRequired"},
		{"/test/v1/events", "", 401, "TokenRequired"},
		{"/v1/events", test, 403, "WrongEnvironment"},
		{"/test/v1/events", prod, 403, "WrongEnvironment"},
		{"/v1/events", "x", 401, "InvalidToken"},
		{"/v1/events/stream", "y", 429, "RateLimited"}, // the fourth that was not known
		{"/v1/events", prod, 200, ""},
		{"/test/v1/events", test, 200, ""},
		{"/v1/openapi.yaml", "", 200, ""},
		{"/test/v1/openapi.yaml", "", 200, ""},
	} {
		r := w.do(request(c.target, c.token))
		if r.Code != c.status || c.code != "" && code(t, r) != c.code {
			t.Errorf("%s with %.20s: %d %.200s, want %d %s", c.target, c.token, r.Code, r.Body, c.status, c.code)
		}
		if c.code != "" && r.Header().Get("Cache-Control") != "no-store" {
			t.Errorf("%s: %v", c.target, r.Header())
		}
		if c.code == "TokenRequired" && r.Header().Get("WWW-Authenticate") != `Bearer realm="goscape", scope="feed:read"` {
			t.Errorf("%s: %v", c.target, r.Header())
		}
	}
	w.exec(`DELETE FROM developer_grant`)
	w.token(apiaccess.Test)
	if r := w.get("/test/v1/events"); r.Code != 429 { // still the address's
		t.Errorf("another token: %d %s", r.Code, r.Body)
	}
}

// The test environment is the one its description tells of.
func TestMadeUp(t *testing.T) {
	for _, revision := range skill.Revisions {
		t.Run(fmt.Sprint(revision), func(t *testing.T) { testMadeUp(t, revision) })
	}
}

func testMadeUp(t *testing.T, revision uint32) {
	now := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)
	m := newMadeUp(func() time.Time { return now }, revision)
	last, _ := m.last(t.Context())
	read := func(after int64, f events.Filter, limit int) events.Page {
		t.Helper()
		p, err := m.read(t.Context(), after, f, limit)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	levels := map[string]map[string]int{}
	for _, p := range hiscore.Testers(revision) {
		levels[p.ID] = p.Levels
	}
	all := read(events.FromStart, events.Filter{}, 1_000_000)
	var testers, gone, open, renamed int
	leavers := map[string]bool{}
	seen := map[string]bool{}
	for i, e := range all.Events {
		if i > 0 && e.Seq <= all.Events[i-1].Seq || e.ID != strconv.FormatInt(e.Seq, 10) || e.Time.After(now) || e.Time.Before(now.Add(-events.Keep)) {
			t.Fatalf("event %d: %+v after %+v", i, e, all.Events[max(i, 1)-1])
		}
		switch up, tester := e.LevelUp, levels[e.Player.ID]; {
		case tester != nil:
			testers++
			seen[e.Player.ID+up.Skill] = true
			if up.Level != tester[up.Skill] || up.PreviousLevel != up.Level-1 || up.Level < events.MinLevel || !strings.HasPrefix(*e.Player.Name, "Tester ") {
				t.Fatalf("%+v %+v", e, up)
			}
		case e.Type == events.TypeLevelUp:
			open++
			leavers[e.Player.ID] = true
		case e.Type == events.TypePlayerRenamed && up == nil && strings.HasPrefix(*e.Player.Name, "Renamed "):
			renamed++
			leavers[e.Player.ID] = true
		case e.Type == events.TypePlayerDeleted && up == nil && e.Player.Name == nil:
			gone++
			if leavers[e.Player.ID] {
				t.Fatalf("%s was deleted and is still told of", e.Player.ID)
			}
		default:
			t.Fatalf("%+v", e)
		}
	}
	if len(seen) != len(m.ups) || gone != 7*24*12 || open > 1 || renamed > open || testers != 57*7*24*12 || all.Next != last || all.More {
		t.Errorf("%d of %d levels, %d deleted, %d about to be, %d levels in all, up to %d of %d", len(seen), len(m.ups), gone, open, testers, all.Next, last)
	}
	// Somebody is there, and then is not.
	now = madeUpSince.Add(leaverCycle*100_000*madeUpEvery + leaverLevels*madeUpEvery)
	last, _ = m.last(t.Context())
	who := read(last-1, events.Filter{}, 10).Events[0]
	if who.Player.Name == nil || *who.Player.Name != "Leaver 000" {
		t.Errorf("%+v", who)
	}
	one := events.Filter{Players: []string{who.Player.ID}}
	if p := read(events.FromStart, one, 10); short(p.Events) != "Leaver 000=20 " {
		t.Errorf("%+v", p)
	}
	now = now.Add(75 * time.Second)
	if p := read(events.FromStart, one, 10); short(p.Events) != "Renamed 000=20 Renamed 000! " {
		t.Errorf("%+v", p)
	}
	now = now.Add(75 * time.Second)
	if p := read(events.FromStart, one, 10); short(p.Events) != "- " {
		t.Errorf("%+v", p)
	}

	// What a filter lets through is what it would of the whole.
	last, _ = m.last(t.Context())
	first := last - int64(events.Keep/madeUpEvery)
	all = read(events.FromStart, events.Filter{}, 1_000_000)
	tester := all.Events[0].Player.ID
	for _, f := range []events.Filter{one, {Types: []string{events.TypePlayerDeleted}}, {Types: []string{events.TypePlayerRenamed}}, {Types: []string{events.TypeLevelUp}, Players: []string{tester}}, {Players: []string{tester, who.Player.ID}}} {
		var want []events.Event
		for _, e := range all.Events {
			if f.Match(e) {
				want = append(want, e)
			}
		}
		got := read(events.FromStart, f, 1_000_000)
		if len(got.Events) != len(want) || short(got.Events) != short(want) {
			t.Errorf("%+v: %d events, want %d", f, len(got.Events), len(want))
		}
	}
	if p := read(events.FromStart, events.Filter{Players: []string{zezima}}, 10); len(p.Events) != 0 || p.Next != last {
		t.Errorf("a player who is not there: %+v", p)
	}
	// Page by page it is the same.
	var paged string
	for p := (events.Page{Next: last - 25, More: true}); p.More; {
		p = read(p.Next, events.Filter{}, 10)
		paged += short(p.Events)
	}
	if want := short(read(last-25, events.Filter{}, 1000).Events); paged != want {
		t.Errorf("%q, want %q", paged, want)
	}
	if _, err := m.read(t.Context(), first-1, events.Filter{}, 1); err != events.ErrGone {
		t.Errorf("too old: %v", err)
	}
	if p := read(first, events.Filter{}, 1); p.Events[0].Seq != first+1 {
		t.Errorf("the oldest: %+v", p)
	}
	if _, err := m.read(t.Context(), last+1, events.Filter{}, 1); err != events.ErrAhead {
		t.Errorf("not yet: %v", err)
	}
}

func TestMetrics(t *testing.T) {
	reader := sdkmetric.NewManualReader()
	w := newWorld(t, testDB(t), func(c *Config) { c.Meter = sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader)).Meter("test") })
	w.get("/v1/events")
	w.get("/test/v1/events")
	w.get("/test/v1/events")
	w.do(request("/v1/events", ""))
	w.do(request("/v1/events", "x"))
	app := &apiaccess.App{ClientID: "c", Environment: apiaccess.Test}
	s := w.apis[apiaccess.Test].streams
	done, _ := s.add(t.Context(), app)
	if _, r := s.add(t.Context(), app); r != nil {
		t.Fatal(r)
	}
	done()

	var rm metricdata.ResourceMetrics
	if err := reader.Collect(t.Context(), &rm); err != nil {
		t.Fatal(err)
	}
	got := map[string]int64{}
	for _, m := range rm.ScopeMetrics[0].Metrics {
		for _, p := range m.Data.(metricdata.Sum[int64]).DataPoints {
			key := m.Name
			for _, k := range []attribute.Key{"goscape.api.name", "goscape.api.environment", "goscape.api.caller", "goscape.api.result"} {
				if v, ok := p.Attributes.Value(k); ok {
					key += " " + v.AsString()
				}
			}
			got[key] = p.Value
		}
	}
	want := map[string]int64{
		"goscape.api.requests feed production app admitted":      1,
		"goscape.api.requests feed production app refused":       1,
		"goscape.api.requests feed production anonymous refused": 1,
		"goscape.api.requests feed test app admitted":            2,
		"goscape.api.streams feed test":                          1,
	}
	for k, n := range want {
		if got[k] != n {
			t.Errorf("%s: %d, want %d", k, got[k], n)
		}
	}
	if len(got) != len(want) {
		t.Errorf("%v", got)
	}
}

func TestConfig_Validate(t *testing.T) {
	cfg := defaultConfig()
	if err := cfg.Validate(); err != nil || cfg.Enable || cfg.Webhooks.Enable || cfg.Server.HTTPListenPort != 8086 {
		t.Errorf("the defaults: %+v (%v)", cfg, err)
	}
	for name, edit := range map[string]func(*Config){
		"streams_per_app": func(c *Config) { c.StreamsPerApp = -1 },
		"max_streams":     func(c *Config) { c.MaxStreams = -1 },
		"backstop_rate":   func(c *Config) { c.BackstopRate = -1 },
		"shared_app_rate": func(c *Config) { c.SharedAppRate = -1 },
		"trusted_proxies": func(c *Config) { c.TrustedProxies = []string{"10.0.0.1"} },
		"allow_networks":  func(c *Config) { c.Webhooks.AllowNetworks = []string{"10.0.0.0/8", "10.0.0.1"} },
	} {
		cfg := defaultConfig()
		edit(&cfg)
		if err := cfg.Validate(); err == nil || !strings.Contains(err.Error(), name) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// The limit on tokens that are not known holds whatever headers the requests
// have, unless they come from a proxy that the config names: then it is each
// caller's own.
func TestBackstop_WhoseAddress(t *testing.T) {
	const proxy, caller = "10.42.0.7", "198.51.100.7"
	w := newWorld(t, testDB(t), func(c *Config) { c.BackstopRate, c.TrustedProxies = 1, []string{"10.42.0.0/16"} })
	for _, c := range []struct {
		name, peer, header string
		values             []string // of the header, one for each request
		want               []int
	}{
		{"Forwarded by the caller", "198.51.100.1", "Forwarded", []string{"for=192.0.2.1", "for=192.0.2.2"}, []int{401, 429}},
		{"X-Real-IP by the caller", "198.51.100.2", "X-Real-IP", []string{"192.0.2.1", "192.0.2.2"}, []int{401, 429}},
		{"X-Forwarded-For by the caller", "198.51.100.3", "X-Forwarded-For", []string{"192.0.2.1", "192.0.2.2"}, []int{401, 429}},
		{"through the proxy", proxy, "X-Forwarded-For", []string{"192.0.2.1, " + caller, "192.0.2.2, " + caller, "198.51.100.8"}, []int{401, 429, 401}},
	} {
		var got []int
		for _, v := range c.values {
			r := request("/v1/events", "made up")
			r.RemoteAddr = c.peer + ":1"
			r.Header.Set(c.header, v)
			got = append(got, w.do(r).Code)
		}
		if !slices.Equal(got, c.want) {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}
