package developer

import (
	"database/sql"
	"errors"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/zsrv/goscape/pkg/apiaccess"
)

func (r *realm) requestOf(app string) (id string) {
	r.t.Helper()
	if err := r.db.QueryRowContext(r.t.Context(), r.db.Rebind(`SELECT r.public_id FROM developer_request r JOIN developer_app a ON a.id = r.app_id
		WHERE a.public_id = ?`), path.Base(app)).Scan(&id); err != nil {
		r.t.Fatal(err)
	}
	return id
}

func (r *realm) clientOf(app, env string) (id string) {
	r.t.Helper()
	if err := r.db.QueryRowContext(r.t.Context(), r.db.Rebind(`SELECT c.client_id FROM developer_client c JOIN developer_app a ON a.id = c.app_id
		WHERE a.public_id = ? AND c.environment = ?`), path.Base(app), env).Scan(&id); err != nil {
		r.t.Fatal(err)
	}
	return id
}

// The APIs are there to be read by anybody.
func TestAPIs_Pages(t *testing.T) {
	r := newRealm(t, nil)
	r.send("GET", "/", "", nil).has(t, 200, `<a href="/apis">APIs</a>`, "See what there is", "!No API is offered")
	r.send("GET", "/apis", "", nil).has(t, 200, `<a href="/apis/hiscores">Hiscores</a>`, "gets access at once", `<a href="/apis/feed">Event feed</a>`, "An administrator decides")
	r.send("GET", "/apis/hiscores", "", nil).has(t, 200, "http://account.example.test/oidc/token", "http://api.example.test/test/v1/players/Tester%20001",
		"<code>GET /v1/leaderboards/{skill}</code>", "<code>RateLimited</code>", `<td class="num">600</td>`, "press <em>Get access</em>", "!localhost", "!&lt;p&gt;", "Log in", "!curl -N")
	r.send("GET", "/apis/feed", "", nil).has(t, 200, "http://feed.example.test/test/v1/events?limit=5", "curl -N", "http://feed.example.test/test/v1/events/stream", "<code>GET /v1/events/stream</code>",
		"the name <code>end</code>", "<code>TooManyStreams</code>", `<td class="num">60</td>`, "ask for access on your", "!localhost", "!&lt;p&gt;")
	r.send("GET", "/apis/feed/openapi.yaml", "", nil).has(t, 200, `url: "http://feed.example.test/test"`, "!localhost")
	doc := r.send("GET", "/apis/hiscores/openapi.yaml", "", nil)
	doc.has(t, 200, "openapi: 3.0.3", `url: "http://api.example.test/test"`, "!localhost")
	if ct := doc.header.Get("Content-Type"); !strings.HasPrefix(ct, "application/yaml") {
		t.Errorf("Content-Type: %q", ct)
	}
	for _, p := range []string{"/apis/none", "/apis/none/openapi.yaml"} {
		r.send("GET", p, "", nil).has(t, 404, "There is no page")
	}

	r.send("GET", "/apis", "", nil).has(t, 200, `<a href="/apis/playerdata">Player data</a>`, "decides whether your app gets access, and each player whether it sees theirs.")
	r.send("GET", "/apis/playerdata", "", nil).has(t, 200, "http://account.example.test/.well-known/oauth-authorization-server", `"http://account.example.test/oidc/authorize?response_type=code&amp;client_id=$CLIENT_ID\
&amp;redirect_uri=`, "scope=experience:read&amp;state", "http://account.example.test/oidc/token</code>", `"http://players.example.test/test/v1/player/experience?interval=Day&amp;limit=5"`, "<code>ConsentMissing</code>", "<code>GET /v1/player</code>",
		`<td class="num">120</td>`, "!grant_type=client_credentials", "!localhost:80", "!&lt;p&gt;")
	r.send("GET", "/apis/hiscores", "", nil).has(t, 200, "grant_type=client_credentials", "!/oidc/authorize")

	t.Run("after a review", func(t *testing.T) {
		r := newRealm(t, func(c *Config) { c.APIs.Hiscores.Approval = approvalReview })
		r.send("GET", "/apis", "", nil).has(t, 200, "An administrator decides")
		r.send("GET", "/apis/hiscores", "", nil).has(t, 200, "ask for access on your")
		r.send("GET", "/apis", "", nil).has(t, 200, "!gets access at once")
	})
	t.Run("without an API", func(t *testing.T) {
		r := newRealm(t, func(c *Config) { c.APIs = APIsConfig{} })
		alice := r.enter("alice")
		r.send("GET", "/", "", nil).has(t, 200, "No API is offered here yet", `!href="/apis"`)
		r.send("GET", "/apis", "", nil).has(t, 200, "No API is offered here yet")
		alice.get(alice.app(alice.team("Team"), "App")).has(t, 200, "No API is offered here yet", "!Your app can use")
	})
}

// Access that is given at once is there at once, for tokens too.
func TestAPIs_Automatic(t *testing.T) {
	r := newRealm(t, func(c *Config) { c.APIs.Feed, c.APIs.PlayerData = APIConfig{}, APIConfig{} })
	alice := r.enter("alice")
	app := alice.app(alice.team("Team"), "App")
	live := alice.secret(app, "production")
	issue := func() error {
		_, err := apiaccess.Issue(t.Context(), r.db, r.store.now(), r.clientOf(app, "production"), live, "")
		return err
	}
	if _, ok := errors.AsType[*apiaccess.ScopeError](issue()); !ok {
		t.Error("a token for an app without access")
	}
	alice.get(app).has(t, 200, "No access", "Get access", "!Ask for", "60 requests a minute", "Never used")
	alice.did(app+"/access", "api", "hiscores")
	if err := issue(); err != nil {
		t.Errorf("with access: %v", err)
	}
	alice.get(app).has(t, 200, "600 requests a minute, since", "!Get access", "Ask for a higher limit", "Last used")
	if n := r.number(`SELECT COUNT(*) FROM developer_grant WHERE per_minute = 600 AND reviewed = 0`); n != 1 {
		t.Error("the access is not as it should be")
	}
	alice.post(app+"/access", "api", "none").has(t, 404)

	// Pressing the button again asks for more than there is, and has nothing
	// to say what for.
	alice.post(app+"/access", "api", "hiscores").has(t, 422, "Say what your app does")
	for limit, want := range map[string]string{"600": "600 requests a minute already", "0": "from 1 to 100000", "100001": "from 1 to 100000", "many": "from 1 to 100000"} {
		alice.post(app+"/access", "api", "hiscores", "per_minute", limit, "purpose", "Kept & shown").has(t, 422, want, "Kept &amp; shown", "<details open>")
	}
	alice.post(app+"/access", "api", "hiscores", "per_minute", "900", "purpose", strings.Repeat("x", maxPurpose+1)).has(t, 422, "1000 characters")
	if n := r.number(`SELECT COUNT(*) FROM developer_request`); n != 0 {
		t.Errorf("%d requests", n)
	}
}

// A higher limit is asked for, and an administrator answers.
func TestAPIs_HigherLimit(t *testing.T) {
	r := newRealm(t, nil)
	alice, bob, root := r.enter("alice"), r.enter("bob"), r.enter("root")
	r.makeAdmin(root)
	team := alice.team("Team")
	bob.did(alice.invite(team, "member"))
	app := alice.app(team, "Rank Bot")
	alice.did(app+"/access", "api", "hiscores")
	root.get("/").has(t, 200, `<a href="/admin">Administration</a>`)
	alice.get("/").has(t, 200, "!/admin")

	ask := func(p *person, perMinute, purpose string) string {
		t.Helper()
		p.did(app+"/access", "api", "hiscores", "per_minute", perMinute, "purpose", purpose)
		return r.requestOf(app)
	}
	first := ask(bob, "900", "Ranks <b>everybody</b>\r\nevery hour")
	alice.get(app).has(t, 200, "Bob asked for 900 requests a minute", "yet to answer", "Take the request back", "!Ask for a higher limit")
	alice.post(app+"/access", "api", "hiscores", "per_minute", "1000", "purpose", "x").has(t, 409, "asked for this already")
	eve := r.enter("eve")
	eve.post(eve.app(eve.team("Other"), "Theirs")+"/access/"+first+"/delete").has(t, 409)
	if n := r.number(`SELECT COUNT(*) FROM developer_request`); n != 1 {
		t.Error("somebody took back the request of another team's app")
	}
	alice.did(app + "/access/" + first + "/delete")
	alice.post(app+"/access/"+first+"/delete").has(t, 409, "answered or taken back")
	alice.get(app).has(t, 200, "!asked for", "Ask for a higher limit")

	second := ask(bob, "2000", "Ranks <b>everybody</b>\r\nevery hour")
	root.get("/").has(t, 200, "Administration (1 waiting)")
	root.get("/admin").has(t, 200, "Rank Bot", "Hiscores, 2,000 requests a minute. It has 600 now", "Ranks &lt;b&gt;everybody&lt;/b&gt;\nevery hour", "by Bob", `value="2000"`)
	decide := "/admin/requests/" + second
	root.post(decide, "decision", "declined", "per_minute", "2000").has(t, 422, "Tell the team why")
	root.post(decide, "decision", "approved", "per_minute", "lots", "answer", "Kept").has(t, 422, "from 1 to 100000", ">Kept<")
	root.post(decide, "decision", "declined", "answer", strings.Repeat("x", maxAnswer+1)).has(t, 422, "500 characters")
	root.did(decide, "decision", "declined", "per_minute", "nothing", "answer", "Ask <i>once</i> an hour.")
	root.post(decide, "decision", "approved", "per_minute", "2000").has(t, 409, "answered or taken back")
	alice.get(app).has(t, 200, "2,000 requests a minute was declined", "Ask &lt;i&gt;once&lt;/i&gt; an hour.", "600 requests a minute, since", "Ask for a higher limit")
	alice.post(app+"/access/"+second+"/delete").has(t, 409)
	root.get("/").has(t, 200, "!waiting")

	// The next one takes its place, and an administrator may give less.
	third := ask(alice, "3000", "Ranks")
	if n := r.number(`SELECT COUNT(*) FROM developer_request`); n != 1 || third == second {
		t.Errorf("%d requests", n)
	}
	r.pass(24 * time.Hour)
	root.did("/admin/requests/"+third, "decision", "approved", "per_minute", "1500")
	alice.get(app).has(t, 200, "3,000 requests a minute was approved", "1,500 requests a minute, since", "28 December 2026", "!once", "!wrote")
	if n := r.number(`SELECT COUNT(*) FROM developer_grant WHERE per_minute = 1500 AND reviewed = 1`); n != 1 {
		t.Error("the grant is not what was approved")
	}

	var got []string
	rows, err := r.db.QueryContext(t.Context(), `SELECT action || ' ' || details FROM portal_audit_log WHERE action LIKE 'developer.access%' ORDER BY id`)
	list, err := collect(rows, err, func(rows *sql.Rows) (s string, err error) { err = rows.Scan(&s); return s, err })
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range list {
		got = append(got, strings.NewReplacer(first, "1", second, "2", third, "3", " permission=hiscores:read", "", "developer.access_", "").Replace(s))
	}
	want := []string{"automatic per_minute=600", "request request=1 per_minute=900", "withdraw request=1", "request request=2 per_minute=2000", "declined request=2",
		"request request=3 per_minute=3000", "approved request=3 per_minute=1500"}
	for i := range got {
		got[i] = strings.Join(strings.Fields(got[i]), " ")
	}
	if !slices.Equal(got, want) {
		t.Errorf("on record:\n%q\nwant\n%q", got, want)
	}
}

// Where access is an administrator's to give, asking is all a team can do,
// and it asks once however many of them do.
func TestAPIs_Review(t *testing.T) {
	r := newRealm(t, func(c *Config) { c.APIs.Hiscores.Approval = approvalReview })
	alice, root := r.enter("alice"), r.enter("root")
	r.makeAdmin(root)
	app := alice.app(alice.team("Team"), "App")
	alice.get(app).has(t, 200, "No access", "Ask for access", "!Get access", "!Requests a minute</label>")
	alice.post(app+"/access", "api", "hiscores").has(t, 422, "Say what your app does")
	together(5, func(int) {
		// Asking for a limit of one's own is for those who have access.
		if a := alice.post(app+"/access", "api", "hiscores", "purpose", "Ranks", "per_minute", "90000"); a.status != 303 && a.status != 409 {
			t.Errorf("%d: %s", a.status, a.body)
		}
	})
	if n := r.number(`SELECT COUNT(*) FROM developer_request WHERE per_minute = 600`); n != 1 || r.number(`SELECT COUNT(*) FROM developer_grant`) != 0 {
		t.Errorf("%d requests", n)
	}
	root.get("/admin").has(t, 200, "Hiscores, 600 requests a minute", "!It has")
	id := r.requestOf(app)
	together(4, func(i int) {
		what := []string{"approved", "declined"}[i%2]
		if a := root.post("/admin/requests/"+id, "decision", what, "per_minute", "600", "answer", "x"); a.status != 303 && a.status != 409 {
			t.Errorf("%d: %s", a.status, a.body)
		}
	})
	yes := r.number(`SELECT COUNT(*) FROM developer_request WHERE decision = 'approved'`)
	if n := r.number(`SELECT COUNT(*) FROM developer_grant`); n != yes || r.number(`SELECT COUNT(*) FROM portal_audit_log WHERE action IN ('developer.access_approved', 'developer.access_declined')`) != 1 {
		t.Errorf("approved %d times, %d grants", yes, n)
	}
}

func (r *realm) addressOf(app string) (id string) {
	r.t.Helper()
	if err := r.db.QueryRowContext(r.t.Context(), r.db.Rebind(`SELECT d.public_id FROM developer_redirect d JOIN developer_client c ON c.client_id = d.client_id
		JOIN developer_app a ON a.id = c.app_id WHERE a.public_id = ? ORDER BY d.id`), path.Base(app)).Scan(&id); err != nil {
		r.t.Fatal(err)
	}
	return id
}

// An app names the addresses that players come back to, for each environment.
func TestAddresses(t *testing.T) {
	r := newRealm(t, nil)
	alice, eve := r.enter("alice"), r.enter("eve")
	app, theirs := alice.app(alice.team("Team"), "App"), eve.app(eve.team("Other"), "Theirs")
	add := func(env, uri string) answer {
		return alice.post(app+"/addresses", "environment", env, "address", uri)
	}
	alice.get(app).has(t, 200, "Where players come back to", "<code>http://localhost:3000/callback</code> will do here", "!http://localhost:3000/callback</code>\n      <form")
	const local, live = "http://localhost:3000/callback", "https://app.example.com/back?a=1&b=2"
	for range 2 { // twice is once
		if a := add("test", local); a.to != app+"?done=address-added" {
			t.Errorf("%d to %s: %s", a.status, a.to, a.body)
		}
	}
	add("production", " "+live+" ")
	add("production", local).has(t, 422, "must begin with https://", `value="`+local+`"`, `id="address-production-problem"`, "!address-test-problem")
	add("test", "https://a.example/<b>").has(t, 422, "do not belong in an address", `value="https://a.example/&lt;b&gt;"`, `id="address-test-problem"`)
	add("staging", live).has(t, 404)
	alice.get(app).has(t, 200, "<code>"+local+"</code>\n      <form", "<code>https://app.example.com/back?a=1&amp;b=2</code>")

	// The account portal goes by what is there, and by nothing else.
	apply := func(env, uri string) error {
		_, err := apiaccess.Apply(t.Context(), r.db, r.store.now(), r.clientOf(app, env), uri)
		return err
	}
	for _, c := range []struct {
		env, uri string
		want     error
	}{{"test", local, nil}, {"production", live, nil}, {"production", local, apiaccess.ErrRedirect}, {"test", live, apiaccess.ErrRedirect}} {
		if err := apply(c.env, c.uri); !errors.Is(err, c.want) {
			t.Errorf("%s, %s: %v, want %v", c.env, c.uri, err, c.want)
		}
	}
	first := r.addressOf(app)
	eve.did(theirs + "/addresses/" + first + "/delete") // of their own app, where it is not
	if err := apply("test", local); err != nil {
		t.Errorf("somebody deleted the address of another team's app: %v", err)
	}
	alice.did(app + "/addresses/" + first + "/delete")
	alice.did(app + "/addresses/" + first + "/delete")
	if err := apply("test", local); !errors.Is(err, apiaccess.ErrRedirect) {
		t.Errorf("a deleted address: %v", err)
	}

	together(14, func(i int) {
		if a := add("test", "https://app.example.com/"+strings.Repeat("x", i+1)); a.status != 303 && a.status != 409 {
			t.Errorf("%d: %s", a.status, a.body)
		}
	})
	if n := r.number(`SELECT COUNT(*) FROM developer_redirect`); n != addressesPerClient+1 {
		t.Errorf("%d addresses", n)
	}
	add("test", "https://app.example.com/more").has(t, 409, "There are 10 addresses already")
	add("production", "https://app.example.com/more")
	if n := r.number(`SELECT COUNT(*) FROM portal_audit_log WHERE action = 'developer.address_add'`); n != addressesPerClient+3 {
		t.Errorf("%d additions on record", n)
	}
	if n := r.number(`SELECT COUNT(*) FROM portal_audit_log WHERE action = 'developer.address_delete'`); n != 1 {
		t.Errorf("%d deletions on record", n)
	}

	t.Run("where nothing asks a player", func(t *testing.T) {
		r := newRealm(t, func(c *Config) { c.APIs.PlayerData = APIConfig{} })
		alice := r.enter("alice")
		alice.get(alice.app(alice.team("Team"), "App")).has(t, 200, "!come back to")
	})
}

// What is a player's own takes an administrator's yes, whatever is asked, and
// then the player's.
func TestAPIs_PlayerData(t *testing.T) {
	r := newRealm(t, nil)
	alice, root := r.enter("alice"), r.enter("root")
	r.makeAdmin(root)
	app := alice.app(alice.team("Team"), "App")
	alice.did(app+"/addresses", "environment", "production", "address", "https://app.example.com/back")
	_, card, _ := strings.Cut(alice.get(app).body, ">Player data</a>")
	card, _, _ = strings.Cut(card, "</section>")
	for _, want := range []string{"No access", "Ask for access", "what you keep of a player", "each player is asked as well"} {
		if !strings.Contains(card, want) {
			t.Errorf("no %q in %s", want, card)
		}
	}
	alice.did(app+"/access", "api", "playerdata", "purpose", "Charts")
	root.get("/admin").has(t, 200, "Player data, 120 requests a minute", "This is a player's own data", "sees the app's name and website")
	root.get("/admin"+app).has(t, 200, "Player data: no access", "Players come back to</dt><dd>https://app.example.com/back</dd>")
	root.did("/admin/requests/"+r.requestOf(app), "decision", "approved", "per_minute", "120")
	alice.get(app).has(t, 200, "None has agreed yet")

	// The access alone opens nothing.
	secret := alice.secret(app, "production")
	if _, err := apiaccess.Issue(t.Context(), r.db, r.store.now(), r.clientOf(app, "production"), secret, ""); err == nil {
		t.Error("a token of the app's own, when all it may see is what players let it")
	}
	// Two characters, one of them somebody's who has stopped using it.
	agree := func(p *person, name, player string, last time.Time) {
		r.exec(`INSERT INTO account (username, password, public_id) VALUES (?, 'x', ?)`, name, player)
		r.exec(`INSERT INTO portal_character (account_id, username, game_account_id, created_at) VALUES (?, ?, (SELECT id FROM account WHERE username = ?), ?)`, p.id, name, name, last)
		r.exec(`INSERT INTO player_consent (client_id, account_id, player_id, scope, granted_at, last_used_at) VALUES (?, ?, ?, 'experience:read', ?, ?)`, r.clientOf(app, "production"), p.id, player, last, last)
	}
	agree(alice, "zezima", "6f1c0f7e-3a52-4d5b-9a35-1b0d5c2f8e41", r.store.now())
	alice.get(app).has(t, 200, "1 character, whose player agreed")
	agree(root, "durial321", "0b9e6d1a-52c7-4f0e-8a44-93f3c6b1d2e7", r.store.now())
	agree(root, "bluerose13x", "7c0e4b52-0d1c-4f7e-9b0a-5d2f1c3e4a68", r.store.now().Add(-apiaccess.ConsentLapses))
	alice.get(app).has(t, 200, "2 characters, whose players agreed", "!Zezima", "!Durial")
	root.get("/admin"+app).has(t, 200, "sees 2 characters, whose players agreed", "!Zezima", "!Durial")
}

func TestAdmin_Apps(t *testing.T) {
	r := newRealm(t, nil)
	alice, bob, root := r.enter("alice"), r.enter("bob"), r.enter("root")
	r.makeAdmin(root)
	bob.get("/")
	quiet, busy := alice.app(alice.team("Team <x>"), "100% Quiet"), bob.app("/teams/"+r.find(bob.get("/"), `href="/teams/([^"/]+)">Personal team`), "Busy_Bot")
	bob.did(busy+"/access", "api", "hiscores")
	secret := bob.secret(busy, "test")
	use := func(app, env, day string, requests, refused int) {
		r.exec(`INSERT INTO developer_usage (client_id, permission, day, requests, refused) VALUES (?, 'hiscores:read', ?, ?, ?)`, r.clientOf(app, env), day, requests, refused)
	}
	use(busy, "production", "2026-12-28", 1234567, 89)
	use(busy, "test", "2026-12-28", 4321, 0)
	use(busy, "production", "2026-12-22", 1000, 1)
	use(busy, "production", "2026-12-21", 77777, 0) // more than seven days
	use(busy, "test", "2026-11-28", 55555, 0)       // more than thirty
	use(quiet, "test", "2026-12-28", 99999999, 0)   // not production

	list := root.get("/admin")
	list.has(t, 200, "There are none", "Busy_Bot", "100% Quiet", "1,235,567", ">90<", "Personal team of Bob", "Team &lt;x&gt;", "!99,999,999", "!Only 100")
	if strings.Index(list.body, "Busy_Bot") > strings.Index(list.body, "100% Quiet") {
		t.Error("the busiest is not first")
	}
	for query, want := range map[string][]string{
		"busy": {"Busy_Bot", "!100% Quiet"}, "%": {"100% Quiet", "!Busy_Bot"}, "_": {"Busy_Bot", "!100% Quiet"}, `\`: {"No app has this name"},
		"nobody's": {"No app has this name", "nobody&#39;s"}, r.clientOf(quiet, "test"): {"100% Quiet", "!Busy_Bot"},
	} {
		root.get("/admin?q="+url.QueryEscape(query)).has(t, 200, want...)
	}

	// By the day and the API, and by the permission of one that there is no more.
	r.exec(`INSERT INTO developer_usage (client_id, permission, day, requests, refused) VALUES (?, 'feed:read', '2026-12-28', 606, 7), (?, 'old:read', '2026-12-22', 505, 6)`, r.clientOf(busy, "test"), r.clientOf(busy, "test"))
	usage := bob.get(busy + "/usage")
	usage.has(t, 200, "2026-12-28", "1,234,567", ">89<", "4,321", "2026-12-21", "77,777", "!55,555", "!2026-11-28", "!No requests")
	var days []string
	for _, row := range regexp.MustCompile(`(?s)<tr><td>(.*?)</td></tr>`).FindAllStringSubmatch(usage.body, -1) {
		days = append(days, strings.Join(strings.Fields(regexp.MustCompile(`<[^>]*>`).ReplaceAllString(row[1], " ")), " "))
	}
	if want := []string{"2026-12-28 Event feed 0 0 606 7", "2026-12-28 Hiscores 1,234,567 89 4,321 0", "2026-12-22 Hiscores 1,000 1 0 0", "2026-12-22 old:read 0 0 505 6", "2026-12-21 Hiscores 77,777 0 0 0"}; !slices.Equal(days, want) {
		t.Errorf("%q", days)
	}
	alice.get(alice.app(alice.team("Other"), "New")+"/usage").has(t, 200, "No requests in the last 30 days")

	page := "/admin" + busy
	root.get(page).has(t, 200, "Bob (lead)", "1,234,567", `value="600"`, "Pause the app", "!"+secret)
	root.get("/admin/apps/none").has(t, 404)
	root.did(page+"/limit", "permission", "hiscores:read", "per_minute", "50")
	bob.get(busy).has(t, 200, "50 requests a minute, since")
	if n := r.number(`SELECT COUNT(*) FROM developer_grant WHERE per_minute = 50 AND reviewed = 1`); n != 1 {
		t.Error("a limit an administrator set is not marked as theirs")
	}
	root.post(page+"/limit", "permission", "hiscores:read", "per_minute", "-1").has(t, 422, "from 1 to 100000")
	root.post(page+"/limit", "permission", "other", "per_minute", "5").has(t, 404)
	root.post("/admin"+quiet+"/limit", "permission", "hiscores:read", "per_minute", "5").has(t, 404)

	root.post(page+"/pause", "reason", " ").has(t, 422, "Tell the team why")
	root.did(page+"/pause", "reason", "Too <b>many</b>\nrequests")
	bob.get(busy).has(t, 200, "An administrator paused this app", "Too &lt;b&gt;many&lt;/b&gt;\nrequests")
	root.get("/admin").has(t, 200, "(paused)")
	root.get(page).has(t, 200, "Paused since", "End the pause", "!Pause the app")
	if _, err := apiaccess.Issue(t.Context(), r.db, r.store.now(), r.clientOf(busy, "test"), secret, ""); !errors.Is(err, apiaccess.ErrOff) {
		t.Errorf("a token for a paused app: %v", err)
	}
	root.did(page + "/resume")
	bob.get(busy).has(t, 200, "!paused", "50 requests a minute, since")
	if _, err := apiaccess.Issue(t.Context(), r.db, r.store.now(), r.clientOf(busy, "test"), secret, ""); err != nil {
		t.Errorf("a token once it may go on: %v", err)
	}
	for _, p := range []string{"/pause", "/resume"} {
		root.post("/admin/apps/none"+p, "reason", "x").has(t, 404)
	}
}

func TestGrouped(t *testing.T) {
	for n, want := range map[int]string{0: "0", 999: "999", 1000: "1,000", 123456: "123,456", 1234567: "1,234,567"} {
		if got := grouped(n); got != want {
			t.Errorf("%d: %s", n, got)
		}
	}
}
