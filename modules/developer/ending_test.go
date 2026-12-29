package developer

import (
	"errors"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/zsrv/goscape/pkg/apiaccess"
	"github.com/zsrv/goscape/pkg/feed"
)

const useV2 = "Use version 2, at /v2."

// end has an administrator deprecate an API.
func (p *person) end(api, day string) {
	p.t.Helper()
	p.did("/admin/apis/"+api+"/deprecate", "ends", day, "instead", useV2, "confirm", api+" v1")
}

// card is what an app's page has about one API.
func card(a answer, name string) answer {
	_, c, _ := strings.Cut(a.body, ">"+name+"</a>")
	a.body, _, _ = strings.Cut(c, "</section>")
	return a
}

func (r *realm) audited(action string) (details string) {
	r.t.Helper()
	if err := r.db.QueryRowContext(r.t.Context(), r.db.Rebind(`SELECT target || ' ' || details FROM portal_audit_log WHERE action = ? ORDER BY id DESC LIMIT 1`), "developer."+action).Scan(&details); err != nil {
		r.t.Fatal(err)
	}
	return details
}

// An API is deprecated, ends, is let go on, ends again and is retired.
func TestEnding(t *testing.T) {
	r := newRealm(t, nil)
	alice, bob, root := r.enter("alice"), r.enter("bob"), r.enter("root")
	r.makeAdmin(root)
	team := alice.team("Team")
	bob.did(alice.invite(team, "member"))
	has, wants, late := alice.app(team, "Has It"), alice.app(team, "Wants It"), alice.app(team, "Late")
	alice.did(has+"/access", "api", "feed", "purpose", "x")
	root.did("/admin/requests/"+r.requestOf(has), "decision", "approved", "per_minute", "60")
	alice.did(has+"/access", "api", "feed", "purpose", "x", "per_minute", "100") // more than it has
	alice.did(wants+"/access", "api", "feed", "purpose", "x")
	before := alice.app(team, "Declined Before")
	alice.did(before+"/access", "api", "feed", "purpose", "x")
	root.did("/admin/requests/"+r.requestOf(before), "decision", "declined", "answer", "For another reason")
	use := func(env, permission, day string, requests, refused int) {
		r.exec(`INSERT INTO developer_usage (client_id, permission, day, requests, refused) VALUES (?, ?, ?, ?, ?)`, r.clientOf(has, env), permission, day, requests, refused)
	}
	use("production", "feed:read", "2026-12-28", 4321, 7)
	use("production", "feed:read", "2026-12-21", 1111, 0)
	use("production", "hiscores:read", "2026-12-28", 2222, 0)
	use("test", "feed:read", "2026-12-28", 3333, 0)

	const page = "/admin/apis/feed"
	root.get("/admin").has(t, 200, `<a href="/admin/apis/feed">Event feed</a></td><td>1</td><td>Active</td>`)
	root.get(page).has(t, 200, "<dd>Active</dd>", "Has It", ">4,321<", ">7<", "!Wants It", "!5,432", "Deprecate this version", `min="2027-01-28"`, `max="2028-12-27"`, `value="2027-03-28"`,
		"Type <strong>feed v1</strong>", "!Put the end off", "!Retire</h2>", "!answers without a token")
	root.get("/admin/apis/hiscores").has(t, 200, "answers without a token", "No app has access")
	root.get("/admin/apis/none").has(t, 404)

	for name, c := range map[string]struct{ ends, instead, confirm, says string }{
		"too soon":            {"2027-01-27", useV2, "feed v1", "a day from 28 January 2027 to 27 December 2028"},
		"in the wrong year":   {"2037-01-28", useV2, "feed v1", "a day from 28 January 2027"},
		"no day":              {"", useV2, "feed v1", "a day from"},
		"not a day":           {"2027-02-30", useV2, "feed v1", "a day from"},
		"nothing instead":     {"2027-03-28", " \n ", "feed v1", "Say what to use instead"},
		"too much of it":      {"2027-03-28", strings.Repeat("x", maxAnswer+1), "feed v1", "500 characters"},
		"another API":         {"2027-03-28", "Use <b>", "hiscores v1", "Type feed v1 to confirm. Nothing was done."},
		"without confirming":  {"2027-03-28", "Use <b>", "", "Type feed v1 to confirm"},
		"an API there is not": {"2027-03-28", useV2, "none v1", "404"},
	} {
		at, status := page, 422
		if c.says == "404" {
			at, status, c.says = "/admin/apis/none", 404, "no page"
		}
		a := root.post(at+"/deprecate", "ends", c.ends, "instead", c.instead, "confirm", c.confirm)
		if a.has(t, status, c.says); t.Failed() {
			t.Fatal(name)
		}
		if c.instead == "Use <b>" {
			a.has(t, status, "Use &lt;b&gt;</textarea>", `value="2027-03-28"`)
		}
	}
	for _, step := range []string{"/end", "/retire"} {
		root.post(page+step, "ends", "2027-03-28", "instead", useV2, "confirm", "feed v1").has(t, 409, "not deprecated")
	}
	if n := r.number(`SELECT COUNT(*) FROM api_ending`); n != 0 {
		t.Fatal("it is deprecated")
	}

	// Deprecated.
	root.did(page+"/deprecate", "ends", "2027-01-28", "instead", "Use version 2,\r\n at /v2.", "confirm", " feed  v1 ")
	root.post(page+"/deprecate", "ends", "2027-03-28", "instead", useV2, "confirm", "feed v1").has(t, 409, "meanwhile")
	root.post(page+"/deprecate", "ends", "", "instead", "").has(t, 409, "meanwhile")
	if got := r.audited("api_deprecate"); got != "developer_api:feed v1 ends=2027-01-28 declined=1" {
		t.Error(got)
	}
	if n := r.number(`SELECT COUNT(*) FROM api_ending WHERE api = 'feed' AND version = 1 AND instead = ? AND page = ?`, useV2, siteURL+"/apis/feed"); n != 1 {
		t.Error("not as it should be")
	}
	const until = `<time datetime="2027-01-28">28 January 2027</time>`
	root.get("/admin").has(t, 200, "Deprecated, ends "+until, "<td>Active</td>")
	root.get(page).has(t, 200, "Deprecated, ends "+until, "Put the end off", `min="2027-01-28"`, `value="2027-01-28"`, useV2+"</textarea>", "once it has answered nothing for 7 days", "!Deprecate this version", "!Type <strong>")
	r.send("GET", "/apis", "", nil).has(t, 200, "(Deprecated, ends "+until+")", "Version 1. No more apps get access. "+useV2, "gets access at once")
	r.send("GET", "/apis/feed", "", nil).has(t, 200, "Event feed API (Deprecated)", "is deprecated and ends on "+until, useV2, "which no more apps get", "!ask for access on your", "Start here")
	r.send("GET", "/apis/feed/openapi.yaml", "", nil).has(t, 200, "**This version is deprecated and ends on 28 January 2027.**", "      deprecated: true\n", useV2)
	r.send("GET", "/apis/hiscores/openapi.yaml", "", nil).has(t, 200, "!deprecated: true")
	r.send("GET", "/apis/hiscores", "", nil).has(t, 200, "!(Deprecated)", "press <em>Get access</em>")

	card(alice.get(has), "Event feed").has(t, 200, "(Deprecated, ends "+until, "60 requests a minute, since", "Have your software moved by then", useV2, "yet to answer")
	card(alice.get(wants), "Event feed").has(t, 200, "No access", "was declined", "The API ends on 28 January 2027, so no more apps get access to it. "+useV2, "No more apps get access.", "!Ask for access", "!<form")
	card(alice.get(before), "Event feed").has(t, 200, "For another reason", "!The API ends on")
	card(alice.get(late), "Event feed").has(t, 200, "No more apps get access.", "!Ask for access", "!<form")
	card(alice.get(late), "Hiscores").has(t, 200, "Get access", "!Deprecated")
	for _, app := range []string{wants, late} {
		alice.post(app+"/access", "api", "feed", "purpose", "x").has(t, 409, "The API ends on 28 January 2027, so no more apps get access to it. "+useV2)
	}
	for _, p := range []*person{alice, bob} {
		p.get("/").has(t, 200, "Version 1 of the Event feed API ends on "+until, `It is used by <a href="`+has+`">Has It</a>.`, `<a href="/apis/feed">What to do</a>`)
	}
	root.get("/").has(t, 200, "!Event feed API ends")

	// One with access goes on, a higher limit included.
	root.did("/admin/requests/"+r.requestOf(has), "decision", "approved", "per_minute", "100")
	alice.did(has+"/access", "api", "feed", "purpose", "x", "per_minute", "200")
	// A request from just before cannot be approved, only declined.
	r.exec(`UPDATE developer_request SET decision = '', answer = '', decided_at = NULL WHERE app_id = (SELECT id FROM developer_app WHERE public_id = ?)`, id(wants))
	root.post("/admin/requests/"+r.requestOf(wants), "decision", "approved", "per_minute", "60").has(t, 409, "no more apps get access")
	root.did("/admin/requests/"+r.requestOf(wants), "decision", "declined", "answer", "Too late")
	if n := r.number(`SELECT COUNT(*) FROM developer_grant`); n != 1 {
		t.Errorf("%d apps have access", n)
	}

	// Put off, and never brought forward.
	root.post(page+"/end", "ends", "2027-01-27", "instead", useV2).has(t, 422, "a day from 28 January 2027 to")
	root.did(page+"/end", "ends", "2027-02-10", "instead", useV2)
	root.post(page+"/end", "ends", "2027-02-09", "instead", useV2).has(t, 422, "a day from 10 February 2027 to")
	root.post(page+"/end", "ends", "2027-02-10", "instead", "").has(t, 422, "Say what to use")
	root.get(page).has(t, 200, `min="2027-02-10"`, `value="2027-02-10"`)
	if got := r.audited("api_ending"); got != "developer_api:feed v1 ends=2027-02-10" {
		t.Error(got)
	}
	root.post(page+"/retire", "confirm", "feed v1").has(t, 409, "7 days before it can be retired")

	// Over.
	r.pass(time.Date(2027, 2, 10, 0, 0, 0, 0, time.UTC).Sub(r.store.now()))
	const ended = `<time datetime="2027-02-10">10 February 2027</time>`
	use("production", "feed:read", "2027-02-10", 0, 55)
	root.get(page).has(t, 200, "Ended "+ended, "Let it go on", ">55<", "whoever still asks has not noticed", `This can be done from <time datetime="2027-02-17">`, "!Type <strong>")
	r.send("GET", "/apis", "", nil).has(t, 200, "(Ended "+ended+")")
	r.send("GET", "/apis/feed", "", nil).has(t, 200, "Event feed API (Ended)", "Version 1 ended on "+ended, "!Start here", "<code>GET /v1/events</code>")
	card(alice.get(has), "Event feed").has(t, 200, "answered with <code>410</code> now", useV2)
	alice.post(has+"/access", "api", "feed", "purpose", "x", "per_minute", "300").has(t, 409, "The API ended on 10 February 2027. "+useV2)
	alice.get("/").has(t, 200, "Event feed API ended on "+ended)

	// Somebody had not noticed, so it goes on for a while.
	root.post(page+"/end", "ends", "2027-02-10", "instead", "Use version 3.").has(t, 303) // the words alone
	r.pass(24 * time.Hour)
	root.post(page+"/end", "ends", "2027-02-11", "instead", useV2).has(t, 422, "still to come")
	root.did(page+"/end", "ends", "2027-02-12", "instead", useV2)
	r.send("GET", "/apis/feed", "", nil).has(t, 200, "(Deprecated)", "Start here")
	r.pass(24*time.Hour + apiaccess.QuietFor - time.Second)
	root.post(page+"/retire", "confirm", "feed v1").has(t, 409, "7 days before it can be retired")

	// Retired.
	r.pass(time.Second)
	root.get(page).has(t, 200, "Type <strong>feed v1</strong>", "and all webhooks", "!the consent of players")
	root.post(page+"/retire", "confirm", "feed").has(t, 422, "Type feed v1 to confirm. Nothing was done.")
	root.did(page+"/retire", "confirm", "feed v1")
	if got := r.audited("api_retire"); got != "developer_api:feed v1 deleted: access=1 requests=3 webhooks=0" {
		t.Error(got)
	}
	for _, step := range []string{"/end", "/retire"} {
		root.post(page+step, "ends", "2027-06-01", "instead", useV2, "confirm", "feed v1").has(t, 409, "it is retired already")
	}
	root.post(page+"/end", "ends", "", "instead", "").has(t, 409, "it is retired already")
	root.post(page+"/deprecate", "ends", "2027-06-01", "instead", useV2, "confirm", "feed v1").has(t, 409)
	root.get("/admin").has(t, 200, "<td>Retired</td>")
	root.get(page).has(t, 200, "<dd>Retired</dd>", "can be switched off now", "!<form class", "!Apps with access")
	r.send("GET", "/apis", "", nil).has(t, 200, "(Retired)")
	r.send("GET", "/apis/feed", "", nil).has(t, 200, "Event feed API (Retired)", "is not coming back", useV2, "!openapi.yaml", "!/v1/events")
	r.send("GET", "/apis/feed/openapi.yaml", "", nil).has(t, 410, "Version 1 of this API is retired. "+useV2)
	alice.get(has).has(t, 200, "!>Event feed</a>", ">Hiscores</a>", "!What your app does</")
	alice.post(late+"/access", "api", "feed", "purpose", "x").has(t, 409, "The API ended")
	alice.get("/").has(t, 200, "!Event feed API")
	alice.get(has+"/usage").has(t, 200, "Event feed", "55")
}

// What only a retired API needed is deleted, and nothing of another's.
func TestEnding_Retire(t *testing.T) {
	r := newRealm(t, nil)
	alice, root := r.enter("alice"), r.enter("root")
	r.makeAdmin(root)
	app := alice.app(alice.team("Team"), "App")
	r.sendsWebhooks()
	alice.hook(app, "test", "https://app.example.com/hook")
	now := r.store.now()
	for _, v := range apiaccess.Versions() {
		r.exec(`INSERT INTO developer_grant (app_id, permission, per_minute, granted_at) VALUES ((SELECT id FROM developer_app), ?, 5, ?)`, v.Permission, now)
		r.exec(`INSERT INTO developer_request (public_id, app_id, permission, per_minute, purpose, created_at) VALUES (?, (SELECT id FROM developer_app), ?, 9, 'x', ?)`, v.API, v.Permission, now)
	}
	r.exec(`INSERT INTO player_consent (client_id, account_id, player_id, scope, granted_at, last_used_at) VALUES (?, ?, 'x', 'experience:read', ?, ?)`, r.clientOf(app, "test"), alice.id, now, now)
	left := func() [4]int {
		return [4]int{r.number(`SELECT COUNT(*) FROM developer_grant`), r.number(`SELECT COUNT(*) FROM developer_request`), r.number(`SELECT COUNT(*) FROM player_consent`), r.number(`SELECT COUNT(*) FROM developer_webhook`)}
	}
	for _, api := range []string{"hiscores", "feed", "playerdata"} {
		root.end(api, "2027-03-28")
	}
	r.pass(90*24*time.Hour + apiaccess.QuietFor)
	if got := left(); got != [4]int{3, 3, 1, 1} {
		t.Errorf("an end alone deletes something: %v", got)
	}
	for _, c := range []struct {
		api  string
		left [4]int
	}{{"hiscores", [4]int{2, 2, 1, 1}}, {"playerdata", [4]int{1, 1, 0, 1}}, {"feed", [4]int{0, 0, 0, 0}}} {
		r.exec(`INSERT INTO api_ending_told (api, version, account_id, ends_at, notice) VALUES (?, 1, ?, ?, 0)`, c.api, alice.id, now)
		root.did("/admin/apis/"+c.api+"/retire", "confirm", c.api+" v1")
		if got := left(); got != c.left {
			t.Errorf("%s: %v, want %v", c.api, got, c.left)
		}
	}
	if n := r.number(`SELECT COUNT(*) FROM api_ending_told`); n != 0 {
		t.Errorf("%d are noted as told of what is over", n)
	}
	r.send("GET", "/apis", "", nil).has(t, 200, "(Retired)", "!No API is offered")
}

// No webhook can be set up where nothing is sent any more.
func TestEnding_Webhooks(t *testing.T) {
	r := newRealm(t, nil)
	alice, root := r.enter("alice"), r.enter("root")
	r.makeAdmin(root)
	app := alice.app(alice.team("Team"), "App")
	root.end("feed", "2027-03-28")
	r.pass(90*24*time.Hour - 10*time.Hour) // half past eleven in the evening before
	r.sendsWebhooks()
	hook := alice.hook(app, "test", "https://app.example.com/hook")
	r.pass(30 * time.Minute)
	r.sendsWebhooks()
	if on, err := feed.Sends(t.Context(), r.db, r.store.now()); err != nil || !on {
		t.Fatalf("nobody sends: %v", err)
	}
	alice.post(app+"/webhooks", "environment", "test", "address", "https://app.example.com/other").has(t, 409, "Nothing is sent")
	alice.get(app).has(t, 200, "Nothing is sent to webhooks here at the moment")
	alice.get(hook).has(t, 200)
}

// Of two administrators, one is too late.
func TestEnding_AtOnce(t *testing.T) {
	r := newRealm(t, nil)
	root := r.enter("root")
	r.makeAdmin(root)
	days := []string{"2027-04-01", "2027-05-01", "2027-06-01", "2027-07-01"}
	together(len(days), func(i int) {
		if a := root.post("/admin/apis/hiscores/deprecate", "ends", days[i], "instead", useV2, "confirm", "hiscores v1"); a.status != 303 && a.status != 409 {
			t.Errorf("%d: %s", a.status, a.body)
		}
	})
	if n := r.number(`SELECT COUNT(*) FROM portal_audit_log WHERE action = 'developer.api_deprecate'`); n != 1 {
		t.Errorf("deprecated %d times", n)
	}
	root.did("/admin/apis/hiscores/end", "ends", "2027-08-01", "instead", useV2)
	// As two who both saw the page before would have it.
	ctx, v := t.Context(), apiaccess.HiscoresV1
	if err := r.store.moveEnding(ctx, root.id, v, time.Date(2027, 7, 15, 0, 0, 0, 0, time.UTC), useV2); !errors.Is(err, errSooner) {
		t.Errorf("brought forward: %v", err)
	}
	if err := r.store.moveEnding(ctx, root.id, apiaccess.FeedV1, time.Date(2029, 7, 15, 0, 0, 0, 0, time.UTC), useV2); !errors.Is(err, errNotEnding) {
		t.Errorf("one that is not ending: %v", err)
	}
	if err := r.store.deprecate(ctx, root.id, v, time.Date(2029, 7, 15, 0, 0, 0, 0, time.UTC), useV2, "x"); !errors.Is(err, errDeprecated) {
		t.Errorf("twice: %v", err)
	}
	r.exec(`UPDATE api_ending SET ends_at = ?`, r.store.now().Add(-apiaccess.QuietFor))
	together(3, func(int) {
		if a := root.post("/admin/apis/hiscores/retire", "confirm", "hiscores v1"); a.status != 303 && a.status != 409 {
			t.Errorf("%d: %s", a.status, a.body)
		}
	})
	if n := r.number(`SELECT COUNT(*) FROM portal_audit_log WHERE action = 'developer.api_retire'`); n != 1 {
		t.Errorf("retired %d times", n)
	}
}

// The first day is one that leaves everybody all of the 30 days.
func TestReadEndingForm(t *testing.T) {
	r := newRealm(t, nil)
	s := &site{store: r.store}
	if got := isoTime(s.firstEnd()); got != "2027-01-28T00:00:00Z" {
		t.Error(got)
	}
	r.pass(-(9*time.Hour + 30*time.Minute)) // midnight
	if got := isoTime(s.firstEnd()); got != "2027-01-27T00:00:00Z" {
		t.Error(got)
	}
	for day, ok := range map[string]bool{"2027-01-26": false, "2027-01-27": true, "2028-12-27": true, "2028-12-28": false} {
		if f := readEndingForm(url.Values{"ends": {day}, "instead": {"x"}}, s.firstEnd(), s.lastEnd()); (f.Problem == "") != ok {
			t.Errorf("%s: %q", day, f.Problem)
		}
	}
}
