package playerdata

import (
	"math"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/zsrv/goscape/modules/hiscore"
	"github.com/zsrv/goscape/pkg/apiaccess"
	"github.com/zsrv/goscape/pkg/experience"
)

// at is a time of the day before clock's.
func at(hour, minute int) time.Time {
	return time.Date(2026, 12, 27, hour, minute, 0, 0, time.UTC)
}

// Each token opens the history of the one character that was picked.
func TestExperience(t *testing.T) {
	w := newWorld(t, testDB(t), nil)
	w.gain(1, "mining", at(9, 10), 175, 100175)
	w.gain(1, "mining", at(9, 50), 10, 100185)
	w.gain(1, "attack", at(9, 30), 40, 50000)
	w.gain(1, "mining", at(23, 59), 5, 100190)
	w.gain(1, "mining", clock, 30, 100220)
	w.gain(2, "magic", at(9, 0), 1000, 7000)

	h := w.history("Zezima", "")
	if h.Player != (player{zezima, "Zezima"}) || h.Profile != "main" || h.Interval != "Hour" || h.NextCursor != "" {
		t.Errorf("%+v", h)
	}
	if want := "27.09 attack +4=5000, 27.09 mining +18.5=10018, 27.23 mining +0.5=10019, 28.22 mining +3=10022"; h.short() != want {
		t.Errorf("by the hour: %q, want %q", h.short(), want)
	}
	if h.Entries[0].Level != 50 || h.Entries[0].Start.Location() != time.UTC {
		t.Errorf("%+v", h.Entries[0])
	}
	if h := w.history("Durial321", ""); h.short() != "27.09 magic +100=700" || h.Player.ID != durial {
		t.Errorf("the other character: %+v", h)
	}
	for query, want := range map[string]string{
		"?interval=Day": "27.00 attack +4=5000, 27.00 mining +19=10019, 28.00 mining +3=10022",
		"?interval=Day&skill=mining&to=2026-12-28T00:00:00Z": "27.00 mining +19=10019",
		"?skill=attack": "27.09 attack +4=5000",
		"?from=2026-12-27T10:00:00Z&to=2026-12-28T22:00:00Z":              "27.23 mining +0.5=10019",
		"?from=2026-12-27T09:00:00Z&to=2026-12-27T10:00:00Z":              "27.09 attack +4=5000, 27.09 mining +18.5=10018",
		"?from=2026-12-27T09:00:01Z&to=2026-12-27T23:00:00Z":              "", // an hour that has begun before is not whole
		"?from=2026-12-27T09:00:00Z&to=2026-12-27T09:00:01Z":              "27.09 attack +4=5000, 27.09 mining +18.5=10018",
		"?interval=Day&from=2026-12-27T01:00:00Z":                         "28.00 mining +3=10022",
		"?from=2026-12-27T11:00:00%2B02:00&to=2026-12-27T10:00:00Z":       "27.09 attack +4=5000, 27.09 mining +18.5=10018",
		"?from=2026-12-29T00:00:00Z":                                      "",
		"?from=2026-12-28T00:00:00Z&to=2026-12-27T00:00:00Z":              "",
		"?from=0001-01-01T00:00:00Z&to=9999-12-31T00:00:00Z&skill=attack": "27.09 attack +4=5000",
		"?profile=beta": "",
	} {
		if got := w.history("Zezima", query).short(); got != want {
			t.Errorf("%s: %q, want %q", query, got, want)
		}
	}
}

func TestExperience_Pages(t *testing.T) {
	w := newWorld(t, testDB(t), nil)
	for hour := range 5 {
		w.gain(1, "mining", at(hour, 0), 10, 1000)
		w.gain(1, "attack", at(hour, 0), 10, 1000)
	}
	for _, player := range []string{"Zezima", "Tester 060"} {
		for _, query := range []string{"?from=2026-12-20T00:00:00Z", "?interval=Day&from=2026-12-20T00:00:00Z"} {
			whole := w.history(player, query)
			var got []string
			cursor := ""
			for pages := 0; ; pages++ {
				h := w.history(player, query+"&limit=3"+cursor)
				if len(h.Entries) > 3 || (h.NextCursor != "" && len(h.Entries) != 3) || pages > 50 {
					t.Fatalf("%s %s: page of %d", player, query, len(h.Entries))
				}
				if len(h.Entries) > 0 {
					got = append(got, h.short())
				}
				if h.NextCursor == "" {
					break
				}
				cursor = "&cursor=" + h.NextCursor
			}
			if strings.Join(got, ", ") != whole.short() || whole.short() == "" {
				t.Errorf("%s %s: page by page %q, at once %q", player, query, got, whole.short())
			}
		}
	}
	if n := len(w.history("Tester 001", "").Entries); n != defaultLimit {
		t.Errorf("%d entries, want %d", n, defaultLimit)
	}
}

func TestExperience_BadParameters(t *testing.T) {
	w := newWorld(t, testDB(t), nil)
	for query, says := range map[string]string{
		"?interval=hour": "Hour or Day", "?interval=Week": "Hour or Day",
		"?skill=overall": "skill must be one of attack,", "?skill=stat18": "skill must be", "?skill=Mining": "skill must be",
		"?from=yesterday": "from must be a time", "?to=2026-12-28": "to must be a time", "?from=2026-12-27T11:00:00+02:00": "%2B",
		"?limit=0": "from 1 to 1000", "?limit=1001": "from 1 to 1000", "?limit=x": "from 1 to 1000",
		"?cursor=%21": "nextCursor", "?cursor=eA": "nextCursor", "?cursor=MSB4": "nextCursor", // "x" and "1 x"
		"?limit=1;skill=mining": "cannot be read", "?skill=%zz": "cannot be read",
	} {
		r := w.do("/v1/player/experience"+query, w.tokens["Zezima"])
		if r.Code != http.StatusBadRequest || code(t, r) != codeInvalidParameter || !strings.Contains(r.Body.String(), says) {
			t.Errorf("%s: %d %s", query, r.Code, r.Body)
		}
	}
}

func TestPlayer(t *testing.T) {
	w := newWorld(t, testDB(t), nil)
	r := w.do("/v1/player", w.tokens["Durial321"])
	if r.Code != http.StatusOK || r.Body.String() != `{"player":{"id":"`+durial+`","name":"Durial321"}}` {
		t.Errorf("%d %s", r.Code, r.Body)
	}
	if cc := r.Header().Get("Cache-Control"); cc != "private, no-store" {
		t.Errorf("Cache-Control %q", cc)
	}
	r = w.do("/test/v1/player", w.tokens["Tester 120"])
	if r.Code != http.StatusOK || r.Body.String() != `{"player":{"id":"00000000-0000-4000-8000-000000000120","name":"Tester 120"}}` {
		t.Errorf("%d %s", r.Code, r.Body)
	}
}

// Nothing here is for anybody without a player's consent.
func TestGuard(t *testing.T) {
	w := newWorld(t, testDB(t), func(c *Config) { c.BackstopRate = 5 })
	for name, c := range map[string]struct {
		target, token string
		status        int
		code          string
	}{
		"none":                      {"/v1/player", "", 401, apiaccess.CodeTokenRequired},
		"made up":                   {"/v1/player/experience", "x", 401, apiaccess.CodeInvalidToken},
		"the app's own":             {"/v1/player/experience", w.tokens[""], 403, apiaccess.CodeConsentMissing},
		"a real player's in test":   {"/test/v1/player", w.tokens["Zezima"], 403, apiaccess.CodeWrongEnvironment},
		"a made-up one's in ernest": {"/v1/player", w.tokens["Tester 001"], 403, apiaccess.CodeWrongEnvironment},
		"another address":           {"/v1/players", w.tokens["Zezima"], 404, codeEndpointNotFound},
		"another method":            {"/test/v2/player", w.tokens["Zezima"], 404, codeEndpointNotFound},
	} {
		if r := w.do(c.target, c.token); r.Code != c.status || code(t, r) != c.code {
			t.Errorf("%s: %d %s", name, r.Code, r.Body)
		}
	}
	// Five tokens that were not seen before are looked up for one address, and
	// one that was is good all the same.
	if r := w.do("/test/v1/player", w.tokens["Tester 001"]); r.Code != 200 {
		t.Errorf("seen before: %d %s", r.Code, r.Body)
	}
	for range 5 {
		w.do("/v1/player", "made up")
	}
	if r := w.do("/v1/player", "made up"); r.Code != 429 {
		t.Errorf("one too many: %d", r.Code)
	}
	if r := w.do("/test/v1/player", w.tokens["Tester 001"]); r.Code != 200 {
		t.Errorf("seen before: %d %s", r.Code, r.Body)
	}

	w.db.Close()
	if r := w.do("/v1/player/experience", w.tokens["Zezima"]); r.Code != 500 || strings.Contains(r.Body.String(), "sql") {
		t.Errorf("without a database: %d %s", r.Code, r.Body)
	}
}

// The limit is the app's, for all of its players together.
func TestGuard_Limit(t *testing.T) {
	w := newWorld(t, testDB(t), nil)
	w.exec(`UPDATE developer_grant SET per_minute = 3`)
	var got []int
	for _, name := range []string{"Zezima", "Durial321", "Zezima", "Durial321"} {
		got = append(got, w.do("/v1/player", w.tokens[name]).Code)
	}
	if !slices.Equal(got, []int{200, 200, 200, 429}) {
		t.Errorf("%v", got)
	}
}

// openapi.yaml tells of the made-up players, so they have to be as it says.
func TestMadeUp(t *testing.T) {
	w := newWorld(t, testDB(t), nil)
	day := w.history("Tester 001", "?from=2026-12-27T00:00:00Z&to=2026-12-28T00:00:00Z")
	seen := map[string]bool{}
	for _, e := range day.Entries {
		seen[e.Skill] = true
	}
	if len(day.Entries) != 24 || len(seen) != len(skills) {
		t.Errorf("the first in a day: %d hours, %d skills", len(day.Entries), len(seen))
	}
	week := w.history("Tester 060", "?from=2026-12-21T00:00:00Z")
	if len(week.Entries) != 8*4 {
		t.Errorf("the second in eight days: %d hours", len(week.Entries))
	}
	days := map[string]bool{}
	for i, e := range week.Entries {
		if h := e.Start.Hour(); h < 18 || h > 21 {
			t.Errorf("the second plays at %v", e.Start)
		}
		days[e.Start.Format("02 ")+e.Skill] = true
		if i > 0 && e.Skill == week.Entries[i-1].Skill && e.XP <= week.Entries[i-1].XP {
			t.Errorf("%+v after %+v", e, week.Entries[i-1])
		}
	}
	if len(days) != 8 {
		t.Errorf("the second in eight days: %v", days)
	}
	if h := w.history("Tester 120", ""); len(h.Entries) != 0 || h.Entries == nil {
		t.Errorf("the third: %+v", h)
	}
	// What is gained adds up to what they have.
	all := w.history("Tester 060", "?skill=mining&limit=1000&from=2026-01-01T00:00:00Z")
	sum := int64(secondHad)
	for _, e := range all.Entries {
		if sum += int64(math.Round(e.XPGained * 10)); sum/10 != e.XP {
			t.Fatalf("%+v, and %d tenths in all", e, sum)
		}
	}
	if first, last := all.Entries[0], all.Entries[len(all.Entries)-1]; first.Level != 50 || last.Level <= first.Level || first.Start.Before(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)) {
		t.Errorf("from %+v to %+v", first, last)
	}
	if h := w.history("Tester 001", "?profile=beta"); len(h.Entries) != 0 {
		t.Errorf("on another profile: %d", len(h.Entries))
	}
	// They are among the hiscores' and the feed's.
	testers := hiscore.Testers()
	for _, p := range apiaccess.MadeUpPlayers {
		if !slices.ContainsFunc(testers, func(h hiscore.Tester) bool { return h.ID == p.ID && h.Name == p.Name }) {
			t.Errorf("%+v is not in the hiscores", p)
		}
	}
}

// The history begins in the hour that is a year ago and one hour.
func TestHistoryQuery_Bounds(t *testing.T) {
	a := &api{cfg: defaultConfig(), now: func() time.Time { return clock }}
	_, q, problem := a.historyQuery(nil)
	now := experience.Hour(clock)
	if problem != "" || q.From != now-365*24+1 || q.To != now+1 || q.Limit != defaultLimit || q.Profile != "main" || q.After != nil || q.Daily {
		t.Errorf("%+v %s", q, problem)
	}
	// Whatever is asked for, no more than there can be is gone through.
	_, all, problem := a.historyQuery(url.Values{"from": {"0001-01-01T00:00:00Z"}, "to": {"9999-12-31T00:00:00Z"}})
	if problem != "" || all.From != q.From || all.To != q.To {
		t.Errorf("%+v %s", all, problem)
	}
}

func TestTenths(t *testing.T) {
	for n, want := range map[tenths]string{0: "0", 5: "0.5", 10: "1", 12345: "1234.5"} {
		if got, err := n.MarshalJSON(); err != nil || string(got) != want {
			t.Errorf("%d: %s %v", n, got, err)
		}
	}
}
