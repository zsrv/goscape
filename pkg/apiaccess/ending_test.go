package apiaccess

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"
)

const instead = "Use version 2, which is at /v2."

// end announces that a version ends then.
func (w *world) end(v Version, at time.Time) {
	w.t.Helper()
	w.exec(`INSERT INTO api_ending (api, version, deprecated_at, ends_at, instead, page) VALUES (?, ?, ?, ?, ?, 'https://dev.test/apis/x')
		ON CONFLICT (api, version) DO UPDATE SET ends_at = excluded.ends_at`, v.API, v.Major, w.now, at, instead)
}

func (w *world) retire(v Version) {
	w.t.Helper()
	w.exec(`UPDATE api_ending SET retired_at = ? WHERE api = ? AND version = ?`, w.now, v.API, v.Major)
}

// Every reply says when the end is, and from then on it is the only one.
func TestGate_Ending(t *testing.T) {
	w := newWorld(t)
	w.grant("app", 2, true)
	g, ctx := w.gate(0), t.Context()
	live := w.token("app-production")
	announce := func() (http.Header, *Refusal) {
		h := http.Header{}
		over := g.Announce(ctx, h)
		return h, over
	}
	if h, over := announce(); len(h) != 0 || over != nil {
		t.Errorf("nobody is ending it: %v %v", h, over)
	}
	ends := time.Date(2027, 2, 1, 0, 0, 0, 0, time.UTC)
	w.end(HiscoresV1, ends)
	w.end(FeedV1, start) // another API's is of no matter
	if h, _ := announce(); len(h) != 0 {
		t.Errorf("what was read is good for a few seconds: %v", h)
	}
	w.now = w.now.Add(lookAgain)
	h, over := announce()
	if over != nil || h.Get("Deprecation") != "@1798501800" || h.Get("Sunset") != "Mon, 01 Feb 2027 00:00:00 GMT" || h.Get("Link") != `<https://dev.test/apis/x>; rel="deprecation"; type="text/html"` {
		t.Errorf("%v %v", h, over)
	}
	if got := code(t, g, live, Production); got != "" {
		t.Errorf("until then it is as before: %q", got)
	}

	// Exactly then, without looking again.
	w.now = ends.Add(-time.Second)
	live, test := w.token("app-production"), w.token("app-test")
	if got := code(t, g, live, Production); got != "" {
		t.Errorf("a second before: %q", got)
	}
	w.now = ends
	h, over = announce()
	if over == nil || over.Status != http.StatusGone || over.Code != CodeVersionRetired || over.RetryAfter != 0 || over.Detail != "Version 1 of the Hiscores API ended on 1 February 2027. "+instead || h.Get("Sunset") == "" {
		t.Errorf("%v %+v", h, over)
	}
	for name, c := range map[string]struct {
		token string
		env   Environment
	}{"production": {live, Production}, "test": {test, Test}, "the wrong environment": {test, Production}, "an unknown token": {"x", Production}} {
		if got := code(t, g, c.token, c.env); got != CodeVersionRetired {
			t.Errorf("%s: %q", name, got)
		}
	}
	if r, ok := errors.AsType[*Refusal](g.Still(ctx, live, Production)); !ok || r.Code != CodeVersionRetired {
		t.Errorf("what has been going on ends: %v", r)
	}
	// It is told which apps have not noticed, however often they ask.
	code(t, g, live, Production)
	code(t, g, live, Production)
	g.write(ctx)
	for query, want := range map[string]int{
		`SELECT COUNT(*) FROM developer_usage`: 4, // of the live app on three days, and of the test app
		`SELECT COALESCE(SUM(refused), 0) FROM developer_usage WHERE client_id = 'app-production' AND day = '2027-02-01'`:  3,
		`SELECT COALESCE(SUM(requests), 0) FROM developer_usage WHERE client_id = 'app-production' AND day = '2027-02-01'`: 0,
		`SELECT COALESCE(SUM(refused), 0) FROM developer_usage WHERE client_id = 'app-test'`:                               1,
	} {
		if n := w.count(query); n != want {
			t.Errorf("%s: %d, want %d", query, n, want)
		}
	}

	// The day is put off, and it goes on.
	w.end(HiscoresV1, ends.Add(24*time.Hour))
	w.now = w.now.Add(lookAgain)
	if got := code(t, g, live, Production); got != "" {
		t.Errorf("put off: %q", got)
	}
}

// An API is not to come back, or to end, because the database is away.
func TestGate_EndingUnknown(t *testing.T) {
	w := newWorld(t)
	w.end(HiscoresV1, start)
	g := w.gate(0)
	away, cancel := context.WithCancel(t.Context())
	cancel()
	if g.Ending(away).IsDeprecated() || !g.Ending(t.Context()).IsOver(w.now) {
		t.Error("somebody who goes away decides what the others get")
	}
	w.now = w.now.Add(time.Hour)
	w.db.Close()
	if !g.Ending(t.Context()).IsOver(w.now) {
		t.Error("it is back")
	}
	if g := w.gate(0); g.Announce(t.Context(), http.Header{}) != nil {
		t.Error("it has ended without anybody having said so")
	}
}

func TestVersions(t *testing.T) {
	var got []string
	for _, v := range Versions() {
		got = append(got, v.String()+": "+v.Title())
		if !Known(v.Permission) {
			t.Errorf("%s: %s", v, v.Permission)
		}
	}
	if want := []string{"hiscores v1: version 1 of the Hiscores API", "feed v1: version 1 of the Event feed API", "playerdata v1: version 1 of the Player data API"}; !slices.Equal(got, want) {
		t.Errorf("%q", got)
	}
}

func TestEndings(t *testing.T) {
	w := newWorld(t)
	w.end(FeedV1, start.Add(time.Hour))
	w.retire(FeedV1)
	w.exec(`INSERT INTO api_ending (api, version, deprecated_at, ends_at, instead, page) VALUES ('gone', 7, ?, ?, 'x', 'x'), ('hiscores', 2, ?, ?, 'x', 'x')`, start, start, start, start)
	got, err := Endings(t.Context(), w.db)
	e := got[FeedV1]
	if err != nil || len(got) != 1 || !e.Deprecated.Equal(start) || !e.Ends.Equal(start.Add(time.Hour)) || !e.IsRetired() || e.Instead != instead || e.Page != "https://dev.test/apis/x" {
		t.Errorf("%+v %v", got, err)
	}
}

func TestEnding_Document(t *testing.T) {
	const doc = "info:\n  description: |\n    What it is.\npaths:\n  /v1/x:\n    get:\n      operationId: getX\n      tags: [x]\n  /v1/y:\n    get:\n      operationId: getY\ncomponents:\n  description: |\n    Another.\n"
	if got := string(Ending{}.Document([]byte(doc))); got != doc {
		t.Errorf("one that nobody is ending: %s", got)
	}
	got := string(Ending{Deprecated: start, Ends: start, Instead: "Use\nversion 2."}.Document([]byte(doc)))
	if strings.Count(got, "      deprecated: true\n") != 2 || !strings.Contains(got, "operationId: getX\n      deprecated: true\n      tags") || strings.Count(got, "is deprecated") != 1 ||
		!strings.Contains(got, "  description: |\n    **This version is deprecated and ends on 28 December 2026.** From then on it answers\n    nothing but `410`. Use version 2.\n\n    What it is.\n") {
		t.Errorf("%s", got)
	}
}

// Nothing is sent once the version is over, the check of an address included.
func TestWebhooks_Ending(t *testing.T) {
	w := newWorld(t)
	w.allowFeed("app", 100)
	w.hook("live", "app-production", start, WebhookOn)
	w.hook("test", "app-test", start, WebhookChecking)
	w.end(HiscoresV1, start)
	w.end(FeedV1, start.Add(time.Second))
	if n := len(w.webhooks()); n != 2 {
		t.Errorf("before the end: %d", n)
	}
	w.now = start.Add(time.Second)
	if n := len(w.webhooks()); n != 0 {
		t.Errorf("after it: %d", n)
	}
	w.end(FeedV1, start.Add(time.Hour))
	if n := len(w.webhooks()); n != 2 {
		t.Errorf("put off: %d", n)
	}
}

// Players can agree until the end, and are not asked for nothing after it.
func TestApply_Ending(t *testing.T) {
	w := newPlayers(t)
	w.end(PlayerDataV1, w.now.Add(time.Hour))
	w.end(FeedV1, w.now)
	w.connect("app-production", 1, playerID(2))
	w.now = w.now.Add(time.Hour)
	for _, client := range []string{"app-production", "app-test"} {
		a, err := Apply(t.Context(), w.db, w.now, client, callback)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := a.Scope(ExperienceRead); err == nil {
			t.Errorf("%s: a player is asked for what is no more", client)
		}
	}
}

// warn sends what is due, as modules/account does, and says to whom.
func (w *world) warn() (out []string) {
	w.t.Helper()
	list, err := Warnings(w.t.Context(), w.db, w.now)
	if err != nil {
		w.t.Fatal(err)
	}
	for _, x := range list {
		if ok, err := x.Claim(w.t.Context(), w.db); err != nil || !ok {
			w.t.Errorf("not claimed: %t %v", ok, err)
		}
		if again, err := x.Claim(w.t.Context(), w.db); err != nil || again {
			w.t.Errorf("claimed twice: %v", err)
		}
		moved := ""
		if x.Moved {
			moved = " moved"
		}
		out = append(out, x.Email+" "+x.Version.API+" "+strings.Join(x.Apps, ",")+" "+[]string{"deprecated", "month", "week", "over"}[x.Notice]+moved)
	}
	return out
}

func (w *world) addLead(account int64, role string) {
	w.t.Helper()
	w.exec(`INSERT INTO portal_account (email, email_verified, password_hash, status, created_at, updated_at) VALUES (?, 1, 'x', 'active', ?, ?)`, string(rune('a'+account-1))+"@example.com", start, start)
	w.exec(`INSERT INTO developer_member (public_id, team_id, account_id, role, joined_at) VALUES (?, 1, ?, ?, ?)`, "m"+role+string(rune('0'+account)), account, role, start)
}

// Each lead hears of each step once, and again when the day is moved.
func TestWarnings(t *testing.T) {
	w := newWorld(t)
	is := func(when string, want ...string) {
		t.Helper()
		if got := w.warn(); !slices.Equal(got, want) {
			t.Errorf("%s: %q, want %q", when, got, want)
		}
		if got := w.warn(); len(got) != 0 {
			t.Errorf("%s, again: %q", when, got)
		}
	}
	day := 24 * time.Hour
	w.addLead(2, "member")
	w.addApp("Bpp")
	w.addApp("without")
	w.grant("app", 100, false)
	w.grant("Bpp", 100, false)
	w.allowFeed("without", 5)
	is("nothing ends")
	ends := start.Add(100 * day)
	w.end(HiscoresV1, ends)
	is("announced", "a@example.com hiscores app,Bpp deprecated")
	w.now = ends.Add(-30*day - time.Second)
	is("a month and a second")
	w.now = ends.Add(-30 * day)
	is("a month", "a@example.com hiscores app,Bpp month")

	// Somebody who becomes a lead late hears of it late.
	w.exec(`UPDATE developer_member SET role = 'lead' WHERE account_id = 2`)
	w.now = ends.Add(-7*day - time.Second)
	is("a new lead", "b@example.com hiscores app,Bpp month")
	w.now = ends.Add(-7 * day)
	is("a week", "a@example.com hiscores app,Bpp week", "b@example.com hiscores app,Bpp week")

	// Those who cannot be reached, or have nothing to do with it any more.
	w.now = ends
	w.exec(`UPDATE portal_account SET email_verified = 0 WHERE id = 2`)
	is("over", "a@example.com hiscores app,Bpp over")
	w.exec(`UPDATE portal_account SET email_verified = 1, status = 'disabled' WHERE id = 2`)
	is("over, to a disabled account")
	w.exec(`UPDATE portal_account SET status = 'active' WHERE id = 2`)

	w.end(HiscoresV1, ends.Add(60*day))
	w.exec(`DELETE FROM developer_grant WHERE app_id = 1`)
	is("moved", "a@example.com hiscores Bpp deprecated moved", "b@example.com hiscores Bpp deprecated moved")
	w.now = ends.Add(53 * day)
	is("a week before the new day", "a@example.com hiscores Bpp week", "b@example.com hiscores Bpp week")
	w.now = ends.Add(60 * day)
	w.retire(HiscoresV1)
	is("retired")

	// One that ends in a month from the first gets one mail about it.
	w.end(FeedV1, w.now.Add(30*day))
	is("another API", "a@example.com feed without month", "b@example.com feed without month")
}

// One that could not be sent is due again, as it was.
func TestWarning_Unclaim(t *testing.T) {
	w := newWorld(t)
	w.grant("app", 100, false)
	w.end(HiscoresV1, start.Add(40*24*time.Hour))
	for _, notice := range []Notice{NoticeDeprecated, NoticeWeek} {
		if notice == NoticeWeek {
			w.warn()
			w.now = start.Add(34 * 24 * time.Hour)
			w.end(HiscoresV1, start.Add(41*24*time.Hour))
		}
		list, err := Warnings(t.Context(), w.db, w.now)
		if err != nil || len(list) != 1 || list[0].Notice != notice {
			t.Fatalf("%+v %v", list, err)
		}
		if ok, err := list[0].Claim(t.Context(), w.db); !ok || err != nil {
			t.Fatal(ok, err)
		}
		if err := list[0].Unclaim(t.Context(), w.db); err != nil {
			t.Fatal(err)
		}
		again, err := Warnings(t.Context(), w.db, w.now)
		if err != nil || len(again) != 1 || again[0].Notice != notice || again[0].Moved != (notice == NoticeWeek) {
			t.Errorf("%+v %v", again, err)
		}
	}
	list, err := Warnings(t.Context(), w.db, w.now)
	if err != nil {
		t.Fatal(err)
	}
	w.exec(`DELETE FROM portal_account WHERE id = 1`)
	if ok, err := list[0].Claim(t.Context(), w.db); ok || err != nil {
		t.Errorf("an account that was deleted meanwhile: %t %v", ok, err)
	}
}

func TestRefusal_VersionRetired(t *testing.T) {
	rec := httptest.NewRecorder()
	if err := (Ending{Deprecated: start, Ends: start, Instead: instead}).refusal(FeedV1).Write(rec); err != nil {
		t.Fatal(err)
	}
	if rec.Code != http.StatusGone || !strings.Contains(rec.Body.String(), `"retryable":false`) || rec.Header().Get("WWW-Authenticate") != "" {
		t.Errorf("%d %v %s", rec.Code, rec.Header(), rec.Body)
	}
}
