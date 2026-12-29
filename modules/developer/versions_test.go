package developer

import (
	"strings"
	"testing"
	"time"

	"github.com/zsrv/goscape/pkg/apiaccess"
)

// newRealmV2 is a portal where every API has a second version, which none has
// yet. Its document is that of the first.
func newRealmV2(t *testing.T, edit func(*Config)) *realm {
	t.Helper()
	for _, v := range apiaccess.Versions() {
		v.Major = 2
		t.Cleanup(apiaccess.Pretend(v))
	}
	return newRealmWith(t, edit, func(s *site) {
		for _, a := range s.apis {
			a.Version.Major = 2
			a.ID = a.Version.Slug()
			s.apis = append(s.apis, a)
		}
		label(s.apis)
	})
}

func (r *realm) uses(app, env, permission string, major, daysAgo, requests int) {
	r.t.Helper()
	r.exec(`INSERT INTO developer_usage (client_id, permission, version, day, requests, refused) VALUES (?, ?, ?, ?, ?, 0)`,
		r.clientOf(app, env), permission, major, r.store.now().AddDate(0, 0, -daysAgo).Format(time.DateOnly), requests)
}

// Whoever has access to a version has it to the next. The first is deprecated,
// ends and is retired, and the second goes on through all of it.
func TestVersions(t *testing.T) {
	r := newRealmV2(t, nil)
	alice, root := r.enter("alice"), r.enter("root")
	r.makeAdmin(root)
	team := alice.team("Team")
	stays, moves, waits, comes := alice.app(team, "Stays"), alice.app(team, "Moves"), alice.app(team, "Waits"), alice.app(team, "Comes")
	for _, app := range []string{stays, moves} {
		alice.did(app+"/access", "api", "hiscores", "purpose", "x")
	}
	alice.did(waits+"/access", "api", "feed-v2", "purpose", "x")
	r.exec(`UPDATE developer_grant SET per_minute = 60`)
	if n := r.number(`SELECT COUNT(*) FROM developer_grant`); n != 2 {
		t.Fatalf("%d have access", n)
	}

	// Nothing ends: each API is one, for an app.
	r.send("GET", "/apis", "", nil).has(t, 200, `<a href="/apis/hiscores">Hiscores v1</a>`, `<a href="/apis/hiscores-v2">Hiscores v2</a>`, "!Deprecated")
	r.send("GET", "/apis/hiscores-v2", "", nil).has(t, 200, "<h1>Hiscores v2 API</h1>")
	page := alice.get(stays)
	if n := strings.Count(page.body, ">Hiscores</a>"); n != 1 {
		t.Errorf("%d cards", n)
	}
	card(page, "Hiscores").has(t, 200, "60 requests a minute", `<a href="/apis/hiscores-v2">Version 2</a><br><a href="/apis/hiscores">Version 1</a>`, "Ask for a higher limit")
	card(alice.get(comes), "Hiscores").has(t, 200, "No access", "Get access", "!Versions")
	root.get("/admin/apis/hiscores").has(t, 200, "Apps that get access from now on get it to version 2 only.", "!No more apps get access", "unless their apps have moved on", "!has moved on)")

	// Whichever of them a form names, it is about the one card.
	card(alice.post(stays+"/access", "api", "hiscores", "purpose", "x", "per_minute", "none"), "Hiscores").has(t, 422, `role="alert"`)

	// Deprecated.
	for _, api := range []string{"hiscores", "feed"} {
		root.end(api, "2027-03-28")
	}
	if got := r.audited("api_deprecate"); got != "developer_api:feed v1 ends=2027-03-28" {
		t.Error(got)
	}
	const until = `<time datetime="2027-03-28">28 March 2027</time>`
	r.pass(time.Minute)
	card(alice.get(waits), "Event feed").has(t, 200, "yet to answer", "!declined", "!Deprecated")
	r.send("GET", "/apis", "", nil).has(t, 200, "Version 1. New apps get access to version 2 only. "+useV2, "!No more apps", "gets access at once")
	r.send("GET", "/apis/hiscores", "", nil).has(t, 200, "new ones get it to version 2 only", "from before this version was deprecated", "!no more get it", "!no more apps")
	r.send("GET", "/apis/hiscores-v2", "", nil).has(t, 200, "press <em>Get access</em>", "!Deprecated")
	card(alice.get(stays), "Hiscores").has(t, 200, `Version 1</a> <span class="standing">(Deprecated, ends `+until, "Have your software moved from version 1 by then", "every request to it is", useV2, "Ask for a higher limit")
	card(alice.get(comes), "Hiscores").has(t, 200, "Get access", "!Deprecated", "!No more apps")

	// It is given to the second alone, however it is asked for.
	alice.did(comes+"/access", "api", "hiscores-v2", "purpose", "x")
	root.did("/admin/requests/"+r.requestOf(waits), "decision", "approved", "per_minute", "60")
	card(alice.get(comes), "Hiscores").has(t, 200, "requests a minute, since", "!Version", "!Deprecated")
	root.get("/admin/apis/hiscores").has(t, 200, "Stays", "Moves", "!Comes", "!has moved on")
	root.get("/admin/apis/hiscores-v2").has(t, 200, "Stays", "Moves", "Comes")
	root.get("/admin/apis/feed").has(t, 200, "No app has access")

	// Who has moved on has nothing to do about it.
	r.uses(stays, "production", apiaccess.HiscoresRead, 1, 1, 111)
	r.uses(stays, "production", apiaccess.HiscoresRead, 2, 1, 222)
	r.uses(moves, "production", apiaccess.HiscoresRead, 1, 9, 333)
	r.uses(moves, "production", apiaccess.HiscoresRead, 2, 1, 444)
	alice.get("/").has(t, 200, "Version 1 of the Hiscores API ends on "+until, `It is used by <a href="`+stays+`">Stays</a>. <a href="/apis/hiscores">What to do</a>`, "!Event feed API")
	root.get("/admin/apis/hiscores").has(t, 200, ">111<", "!>222<", "!>333<", "!>444<", `Moves</a> <span class="muted">(has moved on)</span>`, `Stays</a></td>`, "Its team gets no mail")
	root.get("/admin/apis/hiscores-v2").has(t, 200, ">222<", ">444<", "!>111<")
	alice.get(stays+"/usage").has(t, 200, "Hiscores v1", "Hiscores v2", ">111<", ">222<")

	// Over, and retired.
	r.pass(91*24*time.Hour + apiaccess.QuietFor)
	card(alice.get(stays), "Hiscores").has(t, 200, "Every request to version 1 is answered with <code>410</code> now", "60 requests a minute", "Ask for a higher limit")
	root.get("/admin/apis/hiscores").has(t, 200, "Apps keep their access, which is good for version 2.", "!is deleted")
	root.did("/admin/apis/hiscores/retire", "confirm", "hiscores v1")
	if got := r.audited("api_retire"); got != "developer_api:hiscores v1 deleted: nothing; access stays, for hiscores v2" {
		t.Error(got)
	}
	if n := r.number(`SELECT COUNT(*) FROM developer_grant WHERE permission = ?`, apiaccess.HiscoresRead); n != 3 {
		t.Errorf("%d have access", n)
	}
	root.get("/admin/apis/hiscores").has(t, 200, "Apps have kept their access, which is good for version 2.", "!switched off")
	r.send("GET", "/apis", "", nil).has(t, 200, "(Retired)", "Hiscores v2")
	card(alice.get(stays), "Hiscores").has(t, 200, "60 requests a minute", "!Version", "!<code>410", "Ask for a higher limit")
	alice.did(waits+"/access", "api", "hiscores-v2", "purpose", "x")
	alice.get("/").has(t, 200, "!Hiscores API")
}

func TestLonger(t *testing.T) {
	v := func(major int, ends string) offered {
		var o offered
		o.Version.Major = major
		if ends != "" {
			at, err := time.Parse(time.DateOnly, ends)
			if err != nil {
				t.Fatal(err)
			}
			o.Ending = apiaccess.Ending{Deprecated: at.AddDate(0, 0, -30), Ends: at}
		}
		return o
	}
	for name, c := range map[string]struct{ stays, goes offered }{
		"the newer":            {v(2, ""), v(1, "")},
		"the one without end":  {v(1, ""), v(2, "2027-03-28")},
		"the newer, no end":    {v(2, ""), v(1, "2027-03-28")},
		"the newer, later end": {v(2, "2027-03-29"), v(1, "2027-03-28")},
		"the older, later end": {v(1, "2027-03-29"), v(2, "2027-03-28")},
	} {
		if !longer(c.stays, c.goes) || longer(c.goes, c.stays) {
			t.Errorf("%s: not so", name)
		}
	}
}

// The last version of an API ends as an only one does.
func TestVersions_Last(t *testing.T) {
	r := newRealmV2(t, func(c *Config) { c.APIs.Hiscores.Approval = approvalReview })
	alice, root := r.enter("alice"), r.enter("root")
	r.makeAdmin(root)
	team := alice.team("Team")
	has, wants := alice.app(team, "Has It"), alice.app(team, "Wants It")
	alice.did(has+"/access", "api", "hiscores-v2", "purpose", "x")
	root.did("/admin/requests/"+r.requestOf(has), "decision", "approved", "per_minute", "60")
	alice.did(wants+"/access", "api", "hiscores-v2", "purpose", "x")

	// The first one's end is the later: it is what access is good for.
	root.end("hiscores", "2027-05-01")
	root.did("/admin/apis/hiscores-v2/deprecate", "ends", "2027-03-28", "instead", "Use nothing.", "confirm", "hiscores v2")
	if got := r.audited("api_deprecate"); got != "developer_api:hiscores v2 ends=2027-03-28 declined=1" {
		t.Error(got)
	}
	card(alice.get(wants), "Hiscores").has(t, 200, "was declined", "The API ends on 1 May 2027, so no more apps get access to it. "+useV2, "!Ask for access")
	alice.post(wants+"/access", "api", "hiscores", "purpose", "x").has(t, 409, "The API ends on 1 May 2027")
	r.send("GET", "/apis", "", nil).has(t, 200, "Version 1. No more apps get access.", "Version 2. No more apps get access.")
	card(alice.get(has), "Hiscores").has(t, 200, "Have your software moved from version 1 by then", "Have your software moved from version 2 by then", "Use nothing.")

	r.pass(time.Date(2027, 4, 10, 0, 0, 0, 0, time.UTC).Sub(r.store.now()))
	root.did("/admin/apis/hiscores-v2/retire", "confirm", "hiscores v2")
	root.get("/admin/apis/hiscores-v2").has(t, 200, "Apps have kept their access, which is good for version 1.")
	alice.did(has+"/access", "api", "hiscores", "purpose", "x", "per_minute", "100") // it has it still
	r.pass(time.Date(2027, 5, 9, 0, 0, 0, 0, time.UTC).Sub(r.store.now()))
	alice.post(has+"/access", "api", "hiscores", "purpose", "x", "per_minute", "200").has(t, 409, "The API ended on 1 May 2027. "+useV2)
	root.get("/admin/apis/hiscores").has(t, 200, "The access of apps to this API is deleted")
	root.did("/admin/apis/hiscores/retire", "confirm", "hiscores v1")
	if got := r.audited("api_retire"); got != "developer_api:hiscores v1 deleted: access=1 requests=2" {
		t.Error(got)
	}
	if n := r.number(`SELECT COUNT(*) FROM developer_grant`) + r.number(`SELECT COUNT(*) FROM developer_request`); n != 0 {
		t.Errorf("%d are left", n)
	}
}

// Players are not asked again, and webhooks end with the version they are of.
func TestVersions_Retire(t *testing.T) {
	r := newRealmV2(t, nil)
	alice, root := r.enter("alice"), r.enter("root")
	r.makeAdmin(root)
	app := alice.app(alice.team("Team"), "App")
	r.sendsWebhooks()
	alice.hook(app, "test", "https://app.example.com/hook")
	alice.hook(app, "test", "https://app.example.com/hook2")
	r.exec(`UPDATE developer_webhook SET version = 2 WHERE url LIKE '%2'`)
	now := r.store.now()
	r.exec(`INSERT INTO player_consent (client_id, account_id, player_id, scope, granted_at, last_used_at) VALUES (?, ?, 'x', 'experience:read', ?, ?)`, r.clientOf(app, "test"), alice.id, now, now)
	for _, api := range []string{"feed", "playerdata"} {
		root.end(api, "2027-03-28")
	}
	r.pass(91*24*time.Hour + apiaccess.QuietFor)
	root.get("/admin/apis/feed").has(t, 200, "All webhooks of this version are deleted.")
	root.did("/admin/apis/feed/retire", "confirm", "feed v1")
	if got := r.audited("api_retire"); got != "developer_api:feed v1 deleted: webhooks=1; access stays, for feed v2" {
		t.Error(got)
	}
	root.did("/admin/apis/playerdata/retire", "confirm", "playerdata v1")
	if got := r.audited("api_retire"); got != "developer_api:playerdata v1 deleted: nothing; access stays, for playerdata v2" {
		t.Error(got)
	}
	if hooks, consents := r.number(`SELECT COUNT(*) FROM developer_webhook WHERE version = 2`), r.number(`SELECT COUNT(*) FROM player_consent`); hooks != 1 || consents != 1 {
		t.Errorf("%d webhooks and %d consents are left", hooks, consents)
	}
}

// Webhooks are of version 1, so access from after its deprecation does not do.
func TestVersions_Webhooks(t *testing.T) {
	r := newRealmV2(t, func(c *Config) { c.APIs.Feed.Approval = approvalAutomatic })
	alice, root := r.enter("alice"), r.enter("root")
	r.makeAdmin(root)
	r.sendsWebhooks()
	team := alice.team("Team")
	early, late := alice.app(team, "Early"), alice.app(team, "Late")
	alice.did(early+"/access", "api", "feed", "purpose", "x")
	r.pass(time.Second)
	root.end("feed", "2027-03-28")
	r.pass(time.Second)
	alice.did(late+"/access", "api", "feed-v2", "purpose", "x")
	r.sendsWebhooks()
	alice.did(alice.hook(early, "production", "https://app.example.com/early") + "/on")
	hook := alice.hook(late, "production", "https://app.example.com/late")
	alice.post(hook+"/on").has(t, 409, "no access to the event feed in production")
	alice.get(late).has(t, 200, "Your app needs access to the event feed first")
	alice.get(early).has(t, 200, "!Your app needs access to the event feed first")
	alice.did(alice.hook(late, "test", "https://app.example.com/test") + "/on")
}
