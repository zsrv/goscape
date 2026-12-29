package developer

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path"
	"regexp"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/zsrv/goscape/pkg/apiaccess"
)

// TestPortal goes through what the portal is for: a team, somebody else in
// it, an app, and its credentials.
func TestPortal(t *testing.T) {
	r := newRealm(t, nil)
	alice, bob := r.enter("alice"), r.enter("bob")

	r.send("GET", "/", "", nil).has(t, 200, "Register your software", "Log in", "!Log out",
		`href="http://account.example.test/login?returnTo=http%3A%2F%2Fdevelopers.example.test%2F"`)
	alice.get("/").has(t, 200, "Personal team", "No apps yet", "Create a team", ">Alice</a>",
		`<form method="post" action="http://account.example.test/logout">`, `name="returnTo" value="http://developers.example.test/"`)

	team := alice.team("  The   Archivists ")
	alice.get(team).has(t, 200, "<h1>The Archivists</h1>", "Alice", "(you)", "Invite somebody", "Delete this team")
	alice.get(team+"?done=team-created").has(t, 200, "The team is there.")
	alice.get(team+"?done=Send+us+your+password").has(t, 200, "!Send us")

	link := alice.invite(team, "member")
	alice.get(team).has(t, 200, "Links not used yet", "4 January 2027", "by Alice")
	// Somebody who is not logged in is sent to do so and back to the link.
	if a := r.send("GET", link, "", nil); a.status != 303 || a.to != "http://account.example.test/login?returnTo="+url.QueryEscape(siteURL+link) {
		t.Errorf("%d to %s", a.status, a.to)
	}
	bob.get(link).has(t, 200, "Join The Archivists?", "Alice invites you", "as <strong>Bob</strong>")
	if got := bob.did(link); got != team {
		t.Errorf("after joining: %s, want %s", got, team)
	}
	bob.get(link).has(t, 404, "This invitation has been used")
	bob.get(team).has(t, 200, "Bob", "!Invite somebody", "!Delete this team", "!Links not used yet", "Leave")
	alice.get(team).has(t, 200, "Bob", "!Links not used yet", "Make a lead")

	app := bob.did(team+"/apps", "name", "Rank <b>Bot</b>", "description", "Says who is\r\nfirst.", "homepage", "https://bot.example.com/?a=1&b=2")
	page := alice.get(app)
	page.has(t, 200, "Rank &lt;b&gt;Bot&lt;/b&gt;", "Says who is\nfirst.", `href="https://bot.example.com/?a=1&amp;b=2" rel="noopener noreferrer nofollow"`, "by Bob", "No secrets yet")
	ids := regexp.MustCompile(`Client ID <code>([^<]+)</code>`).FindAllStringSubmatch(page.body, -1)
	if len(ids) != 2 || !strings.HasPrefix(ids[0][1], "goscape-test-") || !strings.HasPrefix(ids[1][1], "goscape-production-") {
		t.Errorf("client ids: %v", ids)
	}

	one, two := bob.secret(app, "test"), alice.secret(app, "test")
	prod := alice.secret(app, "production")
	if !strings.HasPrefix(one, "goscape_test_") || !strings.HasPrefix(prod, "goscape_production_") || one == two || len(one) < len("goscape_test_")+26 {
		t.Errorf("secrets: %q, %q, %q", one, two, prod)
	}
	page = bob.get(app)
	page.has(t, 200, "<code>"+one[len(one)-4:]+"</code>", "<code>"+two[len(two)-4:]+"</code>", "Two secrets is the most", "!"+one, "!"+two, "!"+prod)
	alice.post(app+"/secrets", "environment", "test").has(t, 409, "There are two secrets already")
	alice.post(app+"/secrets", "environment", "staging").has(t, 404)
	alice.get("/").has(t, 200, "3 secrets")

	// The database has nothing that would do instead of the secret, or of
	// an invitation's link.
	unused := alice.invite(team, "lead")
	for _, raw := range []string{one, two, prod, id(unused), id(link)} {
		for _, table := range []string{"developer_secret", "developer_invitation", "developer_client", "developer_app", "portal_audit_log"} {
			rows, err := r.db.QueryContext(t.Context(), `SELECT * FROM `+table)
			if err != nil {
				t.Fatal(err)
			}
			cols, _ := rows.Columns()
			for rows.Next() {
				vals := make([]any, len(cols))
				for i := range vals {
					vals[i] = new(any)
				}
				if err := rows.Scan(vals...); err != nil {
					t.Fatal(err)
				}
				for i := range vals {
					if v := fmt.Sprint(*vals[i].(*any)); strings.Contains(v, raw) {
						t.Errorf("%s.%s has %q in it", table, cols[i], raw)
					}
				}
			}
			rows.Close()
		}
	}
	if n := r.number(`SELECT COUNT(*) FROM developer_secret WHERE secret_hash = ?`, apiaccess.Hash(one)); n != 1 {
		t.Error("the secret's hash is not in the database: nobody could check it")
	}

	bob.did(app + "/secrets/" + r.secretID(apiaccess.Hash(one)) + "/delete")
	bob.get(app).has(t, 200, "!Two secrets is the most", "!<code>"+one[len(one)-4:]+"</code>", "<code>"+two[len(two)-4:]+"</code>")
	bob.secret(app, "test")

	// Its name does not say what an app is called to be deleted by.
	alice.post(app+"/delete", "confirm", "rank bot").has(t, 422, "That is not the name of the app", "Rank &lt;b&gt;Bot")
	if got := alice.did(app+"/delete", "confirm", "Rank <b>Bot</b> "); got != team {
		t.Errorf("after deleting the app: %s", got)
	}
	alice.get(app).has(t, 404)
	alice.post(team+"/delete", "confirm", "archivists").has(t, 422, "That is not the name of the team")
	alice.did(team+"/delete", "confirm", "The Archivists")
	bob.get(team).has(t, 404)
	for _, table := range []string{"developer_app", "developer_client", "developer_secret", "developer_invitation"} {
		if n := r.number(`SELECT COUNT(*) FROM ` + table); n != 0 {
			t.Errorf("%d rows left in %s", n, table)
		}
	}

	// All of it is on record, with who did it.
	var got []string
	rows, err := r.db.QueryContext(t.Context(), `SELECT actor_account_id, action, target FROM portal_audit_log ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var (
			actor          int64
			action, target string
		)
		if err := rows.Scan(&actor, &action, &target); err != nil {
			t.Fatal(err)
		}
		want := "developer_team:" + id(team)
		if strings.HasPrefix(action, "developer.app") || strings.HasPrefix(action, "developer.secret") {
			want = "developer_app:" + id(app)
		}
		if target != want {
			t.Errorf("%s is about %s, want %s", action, target, want)
		}
		got = append(got, map[int64]string{alice.id: "alice", bob.id: "bob"}[actor]+" "+strings.TrimPrefix(action, "developer."))
	}
	want := []string{"alice team_create", "alice invitation_create", "bob member_join", "bob app_create", "bob secret_create", "alice secret_create", "alice secret_create",
		"alice invitation_create", "bob secret_delete", "bob secret_create", "alice app_delete", "alice team_delete"}
	if !slices.Equal(got, want) {
		t.Errorf("on record:\n%q\nwant\n%q", got, want)
	}
}

func (r *realm) secretID(hash string) (id string) {
	r.t.Helper()
	if err := r.db.QueryRowContext(r.t.Context(), r.db.Rebind(`SELECT public_id FROM developer_secret WHERE secret_hash = ?`), hash).Scan(&id); err != nil {
		r.t.Fatal(err)
	}
	return id
}

func (r *realm) memberIn(team string, p *person) (id string) {
	r.t.Helper()
	if err := r.db.QueryRowContext(r.t.Context(), r.db.Rebind(`SELECT m.public_id FROM developer_member m JOIN developer_team t ON t.id = m.team_id
		WHERE m.account_id = ? AND t.public_id = ?`), p.id, path.Base(team)).Scan(&id); err != nil {
		r.t.Fatal(err)
	}
	return id
}

// everything is the state of the portal's tables, to see that nothing changed.
func (r *realm) everything() string {
	r.t.Helper()
	var b strings.Builder
	for _, q := range []string{
		`SELECT public_id || name FROM developer_team`, `SELECT public_id || role FROM developer_member`, `SELECT public_id FROM developer_invitation`,
		`SELECT public_id || name || description || pause_reason FROM developer_app`, `SELECT permission || CAST(per_minute AS TEXT) FROM developer_grant`,
		`SELECT public_id || decision FROM developer_request`, `SELECT public_id FROM developer_secret`, `SELECT public_id || uri FROM developer_redirect`,
		`SELECT public_id || url || secret || state || off_why FROM developer_webhook`,
		`SELECT api || instead || CAST(ends_at AS TEXT) || COALESCE(CAST(retired_at AS TEXT), '') FROM api_ending`,
	} {
		rows, err := r.db.QueryContext(r.t.Context(), q+` ORDER BY 1`)
		if err != nil {
			r.t.Fatal(err)
		}
		for rows.Next() {
			var s string
			if err := rows.Scan(&s); err != nil {
				r.t.Fatal(err)
			}
			b.WriteString(s + "\n")
		}
		rows.Close()
	}
	return b.String()
}

var routeRE = regexp.MustCompile(`mux\.Handle\("([A-Z]+ [^"]+)", s\.(?:member|admin)\(`)

// TestAccess tries every page and form as somebody who must not get at it. A
// route that is added has to be added here.
func TestAccess(t *testing.T) {
	r := newRealm(t, nil)
	lead, member, eve := r.enter("lead"), r.enter("member"), r.enter("eve")
	eve.get("/") // has a personal team of their own
	member.get("/")
	team := lead.team("Team")
	member.did(lead.invite(team, "member"))
	app := lead.app(team, "App")
	secret := lead.secret(app, "test")
	open := lead.invite(team, "member")
	lead.did(app+"/access", "api", "hiscores", "purpose", "Ranks")
	lead.did(app+"/access", "api", "hiscores", "purpose", "Ranks", "per_minute", "900")
	lead.did(app+"/addresses", "environment", "production", "address", "https://app.example.com/back")
	r.sendsWebhooks()
	hook := lead.hook(app, "test", "https://app.example.com/hook")
	request := r.requestOf(app)
	admin := "/admin" + app
	var invitation string
	if err := r.db.QueryRowContext(t.Context(), `SELECT public_id FROM developer_invitation`).Scan(&invitation); err != nil {
		t.Fatal(err)
	}

	// what a member of the team gets for it: 403 for what is a lead's
	routes := map[string]struct {
		path   string
		form   []string
		member int
		public bool // not about a team one has to be in
	}{
		"POST /teams":                                        {"/teams", []string{"name", "x"}, 422, true},
		"GET /teams/{team}":                                  {team, nil, 200, false},
		"POST /teams/{team}/rename":                          {team + "/rename", []string{"name", "Other"}, 403, false},
		"POST /teams/{team}/delete":                          {team + "/delete", []string{"confirm", "Team"}, 403, false},
		"POST /teams/{team}/invitations":                     {team + "/invitations", []string{"role", "lead"}, 403, false},
		"GET /invitations/{token}":                           {open, nil, 200, true},
		"POST /invitations/{token}":                          {open, nil, 409, true},
		"GET /teams/{team}/apps/new":                         {team + "/apps/new", nil, 200, false},
		"POST /teams/{team}/apps":                            {team + "/apps", []string{"name", "x"}, 422, false},
		"GET /apps/{app}":                                    {app, nil, 200, false},
		"GET /apps/{app}/edit":                               {app + "/edit", nil, 200, false},
		"POST /apps/{app}/edit":                              {app + "/edit", []string{"name", "x"}, 422, false},
		"POST /apps/{app}/delete":                            {app + "/delete", []string{"confirm", "App"}, 403, false},
		"POST /apps/{app}/secrets":                           {app + "/secrets", []string{"environment", "none"}, 404, false},
		"POST /apps/{app}/secrets/{secret}/delete":           {app + "/secrets/" + r.secretID(apiaccess.Hash(secret)) + "/delete", nil, 0, false}, // works; see TestPortal
		"POST /apps/{app}/addresses":                         {app + "/addresses", []string{"environment", "test", "address", "x"}, 422, false},
		"POST /apps/{app}/addresses/{address}/delete":        {app + "/addresses/" + r.addressOf(app) + "/delete", nil, 0, false}, // works; see TestAddresses
		"POST /apps/{app}/webhooks":                          {app + "/webhooks", []string{"environment", "test", "address", "x"}, 422, false},
		"GET /apps/{app}/webhooks/{webhook}":                 {hook, nil, 200, false},
		"POST /apps/{app}/webhooks/{webhook}/on":             {hook + "/on", nil, 0, false}, // these work; see TestWebhooks
		"POST /apps/{app}/webhooks/{webhook}/off":            {hook + "/off", nil, 0, false},
		"POST /apps/{app}/webhooks/{webhook}/secret":         {hook + "/secret", nil, 0, false},
		"POST /apps/{app}/webhooks/{webhook}/delete":         {hook + "/delete", nil, 0, false},
		"GET /apps/{app}/usage":                              {app + "/usage", nil, 200, false},
		"POST /apps/{app}/access":                            {app + "/access", []string{"api", "hiscores", "per_minute", "x"}, 422, false},
		"POST /apps/{app}/access/{request}/delete":           {app + "/access/" + request + "/delete", nil, 0, false}, // works; see TestAPIs_HigherLimit
		"GET /admin":                                         {"/admin", nil, 404, false},
		"POST /admin/requests/{request}":                     {"/admin/requests/" + request, []string{"decision", "approved", "per_minute", "900"}, 404, false},
		"GET /admin/apis/{api}":                              {"/admin/apis/feed", nil, 404, false},
		"POST /admin/apis/{api}/deprecate":                   {"/admin/apis/feed/deprecate", []string{"ends", "2027-06-01", "instead", "x", "confirm", "feed v1"}, 404, false},
		"POST /admin/apis/{api}/end":                         {"/admin/apis/hiscores/end", []string{"ends", "2027-06-01", "instead", "x"}, 404, false},
		"POST /admin/apis/{api}/retire":                      {"/admin/apis/hiscores/retire", []string{"confirm", "hiscores v1"}, 404, false},
		"GET /admin/apps/{app}":                              {admin, nil, 404, false},
		"POST /admin/apps/{app}/limit":                       {admin + "/limit", []string{"permission", "hiscores:read", "per_minute", "900"}, 404, false},
		"POST /admin/apps/{app}/pause":                       {admin + "/pause", []string{"reason", "x"}, 404, false},
		"POST /admin/apps/{app}/resume":                      {admin + "/resume", nil, 404, false},
		"POST /teams/{team}/invitations/{invitation}/delete": {team + "/invitations/" + invitation + "/delete", nil, 403, false},
		"POST /teams/{team}/members/{member}/role":           {team + "/members/" + r.memberIn(team, member) + "/role", []string{"role", "lead"}, 403, false},
		"POST /teams/{team}/members/{member}/delete":         {team + "/members/" + r.memberIn(team, lead) + "/delete", nil, 403, false},
	}
	src, err := os.ReadFile("pages.go")
	if err != nil {
		t.Fatal(err)
	}
	found := routeRE.FindAllStringSubmatch(string(src), -1)
	if len(found) != len(routes) {
		t.Errorf("%d routes in pages.go, %d here", len(found), len(routes))
	}
	// One that could be retired, were it for them to do.
	r.exec(`INSERT INTO api_ending (api, version, deprecated_at, ends_at, instead, page) VALUES ('hiscores', 1, ?, ?, 'x', 'x')`, r.store.now(), r.store.now().Add(-apiaccess.QuietFor))
	before := r.everything()
	for _, m := range found {
		rt, ok := routes[m[1]]
		if !ok {
			t.Errorf("%s is not tried here", m[1])
			continue
		}
		method, _, _ := strings.Cut(m[1], " ")
		t.Run(m[1], func(t *testing.T) {
			form := func(p *person) url.Values {
				if method == "GET" {
					return nil
				}
				f := url.Values{"csrf": {"csrf-of-" + p.name}}
				for i := 0; i < len(rt.form); i += 2 {
					f.Set(rt.form[i], rt.form[i+1])
				}
				return f
			}
			// Nobody.
			if a := r.send(method, rt.path, "", form(lead)); method == "GET" && (a.status != 303 || !strings.HasPrefix(a.to, "http://account.example.test/login?")) ||
				method == "POST" && (a.status != 403 || !strings.Contains(a.body, "not logged in any more")) {
				t.Errorf("nobody: %d to %q: %s", a.status, a.to, a.body)
			}
			// Somebody else.
			if !rt.public {
				if a := eve.send(method, rt.path, "eve", form(eve)); a.status != 404 {
					t.Errorf("a stranger: %d: %s", a.status, a.body)
				}
			}
			if rt.member != 0 {
				if a := member.send(method, rt.path, "member", form(member)); a.status != rt.member {
					t.Errorf("a member: %d, want %d: %s", a.status, rt.member, a.body)
				}
			}
			// What is an administrator's is not the lead's either.
			if strings.Contains(m[1], " /admin") {
				if a := lead.send(method, rt.path, "lead", form(lead)); a.status != 404 {
					t.Errorf("the lead: %d: %s", a.status, a.body)
				}
			}
			// The lead, from a form that is not ours.
			if method == "POST" {
				for name, a := range map[string]answer{
					"no token":        r.send(method, rt.path, "lead", url.Values{}),
					"another's token": r.send(method, rt.path, "lead", form(eve)),
					"in the address":  r.send(method, rt.path+"?csrf=csrf-of-lead", "lead", url.Values{}),
					"another site":    r.send(method, rt.path, "lead", form(lead), "Sec-Fetch-Site", "cross-site", "Origin", "https://evil.example"),
					"a sister site":   r.send(method, rt.path, "lead", form(lead), "Sec-Fetch-Site", "same-site", "Origin", "http://www.example.test"),
				} {
					if a.status != 403 || !strings.Contains(a.body, "not sent from this site") {
						t.Errorf("%s: %d: %s", name, a.status, a.body)
					}
				}
			}
			// The lead without what it takes.
			r.mu.Lock()
			acct := r.sessions["lead"]
			r.mu.Unlock()
			for field, weak := range map[string]any{"twoFactorMethod": "Mail", "emailVerified": false} {
				strong := acct[field]
				set := func(v any) { r.mu.Lock(); acct[field] = v; r.mu.Unlock() }
				set(weak)
				if a := r.send(method, rt.path, "lead", form(lead)); a.status != 403 || !strings.Contains(a.body, "Before you start") {
					t.Errorf("%s %v: %d: %s", field, weak, a.status, a.body)
				}
				set(strong)
			}
			if a := r.send(method, rt.path, "portal-down", form(lead)); a.status != 503 {
				t.Errorf("without the account portal: %d", a.status)
			}
			if now := r.everything(); now != before {
				t.Fatalf("something changed: from\n%s\nto\n%s", before, now)
			}
		})
	}
}

func TestPages_HeadersAndTheRest(t *testing.T) {
	r := newRealm(t, func(c *Config) { c.RequestLimit = 8 })
	alice := r.enter("alice")
	for _, a := range []answer{alice.get("/"), alice.get("/nowhere"), r.send("GET", "/", "", nil)} {
		for name, want := range map[string]string{
			"Content-Security-Policy": "default-src 'self'; form-action 'self' http://account.example.test; frame-ancestors 'none'; base-uri 'self'; object-src 'none'",
			"X-Content-Type-Options":  "nosniff",
			"Referrer-Policy":         "same-origin",
			"Cache-Control":           "private, no-store",
		} {
			if got := a.header.Get(name); got != want {
				t.Errorf("%s: %q, want %q", name, got, want)
			}
		}
	}
	alice.get("/nowhere").has(t, 404, "There is no page at this address")
	r.send("GET", "/static/style.css", "", nil).has(t, 200, "--ground")
	r.send("GET", "/templates/base.html", "alice", nil).has(t, 404)
	alice.post("/teams", "name", strings.Repeat("x", maxForm)).has(t, 400, "could not be read")
	for range 2 {
		alice.get("/")
	}
	if a := alice.get("/"); a.status != http.StatusTooManyRequests || a.header.Get("Retry-After") == "" {
		t.Errorf("the ninth request: %d", a.status)
	}
}

// A person without what the portal asks for sees what that is, and one with
// a session and no name is no trouble.
func TestHome_Before(t *testing.T) {
	r := newRealm(t, nil)
	r.enter("alice")
	r.sessions["alice"]["twoFactorMethod"] = "None"
	r.send("GET", "/", "alice", nil).has(t, 200, "Before you start", `href="http://account.example.test/settings/2fa"`, "!verified email")
	r.sessions["alice"]["emailVerified"] = false
	r.sessions["alice"]["displayName"] = ""
	r.send("GET", "/", "alice", nil).has(t, 200, "verified email", "Your account")
	if n := r.number(`SELECT COUNT(*) FROM developer_team`); n != 0 {
		t.Errorf("%d teams for somebody who cannot use the portal", n)
	}
}

func TestInvitations(t *testing.T) {
	r := newRealm(t, func(c *Config) { c.Limits.MembersPerTeam = 4 })
	alice, bob, carol, dave := r.enter("alice"), r.enter("bob"), r.enter("carol"), r.enter("dave")
	team := alice.team("Team")

	// Good for a week.
	link := alice.invite(team, "member")
	r.pass(invitationTTL - time.Second)
	bob.get(link).has(t, 200)
	r.pass(time.Second)
	bob.get(link).has(t, 404)
	bob.post(link).has(t, 404, "This invitation has been used, taken back or has run out")

	// For one, whoever is first.
	link = alice.invite(team, "lead")
	alice.post(link).has(t, 409, "You are in this team already")
	var in atomic.Int32
	people := []*person{bob, carol, dave}
	together(9, func(i int) {
		if a := people[i%3].post(link); a.status == 303 {
			in.Add(1)
		} else if a.status != 404 && a.status != 409 {
			t.Errorf("%d: %s", a.status, a.body)
		}
	})
	if n := r.number(`SELECT COUNT(*) FROM developer_member m JOIN developer_team t ON t.id = m.team_id WHERE t.personal_account_id IS NULL`); in.Load() != 1 || n != 2 {
		t.Fatalf("one link let %d in; %d are in the team", in.Load(), n)
	}

	// Taken back, it is no good, and taking it back twice is no trouble.
	link = alice.invite(team, "member")
	var id string
	if err := r.db.QueryRowContext(t.Context(), r.db.Rebind(`SELECT public_id FROM developer_invitation WHERE expires_at > ?`), r.clock).Scan(&id); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		alice.did(team + "/invitations/" + id + "/delete")
	}
	dave.get(link).has(t, 404)

	// Open invitations take up places: nobody is let in to find no room.
	alice.invite(team, "member")
	alice.invite(team, "member")
	alice.post(team+"/invitations").has(t, 409, "A team can have 4 people")
}

// Somebody who stops being a lead leaves no link behind that they made.
func TestInvitations_GoWithTheLead(t *testing.T) {
	for how, fields := range map[string][]string{"role": {"role", "member"}, "delete": nil} {
		t.Run(how, func(t *testing.T) {
			r := newRealm(t, nil)
			alice, bob, eve := r.enter("alice"), r.enter("bob"), r.enter("eve")
			team := alice.team("Team")
			bob.did(alice.invite(team, "lead"))
			mine, back := alice.invite(team, "member"), bob.invite(team, "lead")
			alice.did(team+"/members/"+r.memberIn(team, bob)+"/"+how, fields...)
			eve.post(back).has(t, 404)
			eve.did(mine)
		})
	}
}

func TestLeads(t *testing.T) {
	r := newRealm(t, nil)
	alice, bob := r.enter("alice"), r.enter("bob")
	team := alice.team("Team")
	bob.did(alice.invite(team, "member"))
	a, b := r.memberIn(team, alice), r.memberIn(team, bob)

	// A team is not left without one, whichever way it is tried.
	alice.post(team+"/members/"+a+"/role", "role", "member").has(t, 409, "A team needs a lead")
	alice.post(team+"/members/"+a+"/delete").has(t, 409, "A team needs a lead")
	alice.did(team+"/members/"+b+"/role", "role", "lead")
	bob.get(team).has(t, 200, "Invite somebody")
	// Not when both step down at the same moment either.
	together(8, func(i int) {
		p, m := alice, a
		if i%2 == 1 {
			p, m = bob, b
		}
		p.post(team+"/members/"+m+"/role", "role", "member")
	})
	if n := r.number(`SELECT COUNT(*) FROM developer_member WHERE role = 'lead'`); n != 1 {
		t.Fatalf("%d leads after both stepped down at once", n)
	}
	lead, other := alice, bob
	if r.number(`SELECT COUNT(*) FROM developer_member WHERE role = 'lead' AND account_id = ?`, bob.id) == 1 {
		lead, other = bob, alice
	}
	if got := other.did(team + "/members/" + r.memberIn(team, other) + "/delete"); got != "/" {
		t.Errorf("after leaving: %s", got)
	}
	other.get(team).has(t, 404)
	other.did(lead.invite(team, "member"))
	if got := lead.did(team + "/members/" + r.memberIn(team, other) + "/delete"); got != team {
		t.Errorf("after removing somebody: %s", got)
	}
	other.get(team).has(t, 404)
	// A member's id is good in their own team alone.
	theirs := other.team("Other")
	lead.post(team+"/members/"+r.memberIn(theirs, other)+"/delete").has(t, 404)
	other.get(theirs).has(t, 200)
	lead.did(team+"/rename", "name", "New name")
	lead.get(team).has(t, 200, "<h1>New name</h1>")
	lead.post(team+"/rename", "name", "a\u202eb").has(t, 422, "cannot be shown")
}

// What a page asks the store for is asked for somebody: an app that is not
// theirs is not there, whatever the page looks at besides.
func TestStore_AppsOfOthers(t *testing.T) {
	r := newRealm(t, nil)
	alice, eve := r.enter("alice"), r.enter("eve")
	app := alice.app(alice.team("Team"), "App")
	raw := alice.secret(app, "test")
	theirs := eve.app(eve.team("Other"), "Theirs")

	if a, err := r.store.app(t.Context(), eve.id, id(app)); !errors.Is(err, errNotFound) {
		t.Errorf("somebody else's app: %+v, %v", a, err)
	}
	if apps, err := r.store.apps(t.Context(), eve.id); err != nil || len(apps) != 1 || apps[0].Name != "Theirs" {
		t.Errorf("apps of eve: %+v, %v", apps, err)
	}
	// Through an app of one's own there is no way to another's secret.
	eve.post(theirs + "/secrets/" + r.secretID(apiaccess.Hash(raw)) + "/delete")
	if n := r.number(`SELECT COUNT(*) FROM developer_secret`); n != 1 {
		t.Error("eve deleted a secret of alice's app")
	}
}

func TestPersonalTeam(t *testing.T) {
	r := newRealm(t, nil)
	alice := r.enter("alice")
	together(6, func(int) { alice.get("/").has(t, 200) })
	if n := r.number(`SELECT COUNT(*) FROM developer_member`); n != 1 {
		t.Fatalf("%d personal teams", n)
	}
	team := "/teams/" + r.find(alice.get("/"), `href="/teams/([^"/]+)">Personal team`)
	alice.get(team).has(t, 200, "<h1>Personal team</h1>", "Register an app", "!Invite somebody", "!Delete this team", "!People")
	var me string
	if err := r.db.QueryRowContext(t.Context(), `SELECT public_id FROM developer_member`).Scan(&me); err != nil {
		t.Fatal(err)
	}
	for path, field := range map[string][]string{
		"/rename": {"name", "Mine"}, "/delete": {"confirm", "Personal"}, "/invitations": {"role", "lead"}, "/members/" + me + "/delete": nil,
	} {
		alice.post(team+path, field...).has(t, 409, "Your personal team is yours alone")
	}
	app := alice.app(team, "Mine")
	alice.secret(app, "production")
}

func TestLimits(t *testing.T) {
	r := newRealm(t, func(c *Config) { c.Limits = LimitsConfig{TeamsPerPerson: 2, AppsPerTeam: 3, MembersPerTeam: 2} })
	alice := r.enter("alice")
	alice.get("/")
	count := func(what string, n int, want int, do func() answer) {
		t.Helper()
		var ok atomic.Int32
		together(n, func(int) {
			switch a := do(); a.status {
			case 200, 303:
				ok.Add(1)
			case 409:
			default:
				t.Errorf("%s: %d: %s", what, a.status, a.body)
			}
		})
		if int(ok.Load()) != want {
			t.Errorf("%s: %d of %d at once went through, want %d", what, ok.Load(), n, want)
		}
	}
	count("teams", 6, 2, func() answer { return alice.post("/teams", "name", "Team") })
	alice.post("/teams", "name", "Team").has(t, 409, "You lead 2 teams already")
	team := "/teams/" + r.find(alice.get("/"), `href="/teams/([^"/]+)">Team<`)
	count("apps", 7, 3, func() answer { return alice.post(team+"/apps", "name", "App") })
	alice.post(team+"/apps", "name", "App").has(t, 409, "The team has 3 apps already")
	alice.get(team).has(t, 200, "as many as a team can have", "!/apps/new")
	app := "/apps/" + r.find(alice.get(team), `href="/apps/([^"/]+)">App<`)
	count("secrets", 6, 2, func() answer { return alice.post(app+"/secrets", "environment", "test") })
	count("invitations", 5, 1, func() answer { return alice.post(team+"/invitations", "role", "member") })
}

func TestForms(t *testing.T) {
	for _, tc := range []struct{ raw, want, problem string }{
		{"  Rank \t Bot ", "Rank Bot", ""},
		{"Zürich Bot 2.0 (β) 🏆", "Zürich Bot 2.0 (β) 🏆", ""},
		{"x", "", "2 to 40"},
		{"   ", "", "2 to 40"},
		{strings.Repeat("ü", 40), strings.Repeat("ü", 40), ""},
		{strings.Repeat("ü", 41), "", "2 to 40"},
		{"Bot\u200b", "", "cannot be shown"},   // takes no space
		{"\u202etoB", "", "cannot be shown"},   // turns the text around
		{"Bot\x00", "", "cannot be shown"},     // PostgreSQL would refuse it
		{"Bot\xff\xfe", "", "cannot be shown"}, // and this
	} {
		got, problem := cleanName(tc.raw)
		if tc.problem == "" && (problem != "" || got != tc.want) || tc.problem != "" && !strings.Contains(problem, tc.problem) {
			t.Errorf("%q: %q, %q", tc.raw, got, problem)
		}
	}
	for _, tc := range []struct{ description, homepage, problem string }{
		{"", "", ""},
		{"Two\r\nlines", "https://example.com/a?b=c", ""},
		{"", "http://example.com", ""},
		{strings.Repeat("x", 501), "", "500 characters"},
		{"a\x07b", "", "cannot be shown"},
		{"", "javascript:alert(1)", "must be an address"},
		{"", "javascript://example.com/%0aalert(1)", "must be an address"},
		{"", "example.com", "must be an address"},
		{"", "https://", "must be an address"},
		{"", "https://user:pass@example.com", "must be an address"},
		{"", "https://example.com/" + strings.Repeat("a", 200), "must be an address"},
	} {
		f, problem := readAppForm(url.Values{"name": {"App"}, "description": {tc.description}, "homepage": {tc.homepage}})
		if (problem == "") != (tc.problem == "") || !strings.Contains(problem, tc.problem) || strings.Contains(f.Description, "\r") {
			t.Errorf("%q, %q: %q", tc.description, tc.homepage, problem)
		}
	}
	// What was typed is still there when it was no good.
	r := newRealm(t, nil)
	alice := r.enter("alice")
	team := alice.team("Team")
	alice.post(team+"/apps", "name", "App", "description", "Kept & shown", "homepage", "nowhere").has(t, 422, "must be an address", "Kept &amp; shown", `value="nowhere"`)
	app := alice.app(team, "App")
	alice.post(app+"/edit", "name", "", "description", "Kept").has(t, 422, "2 to 40", ">Kept<", "Edit app")
	alice.did(app+"/edit", "name", "Other", "description", "New")
	if n := r.number(`SELECT COUNT(*) FROM portal_audit_log WHERE action = 'developer.app_update' AND details = 'name="Other" homepage=""'`); n != 1 {
		t.Errorf("%d rows of the audit log say what the app is called now", n)
	}
	alice.get(app).has(t, 200, "<h1>Other</h1>", "New")
	alice.post("/teams", "name", "x").has(t, 422, "2 to 40", `value="x"`)
}

func TestTidy(t *testing.T) {
	r := newRealm(t, nil)
	alice, bob, carol := r.enter("alice"), r.enter("bob"), r.enter("carol")
	shared, alone, fine := alice.team("Shared"), alice.team("Alone"), carol.team("Fine")
	bob.did(alice.invite(shared, "member"))
	carol.did(alice.invite(shared, "member"))
	bobs := bob.app(shared, "App")
	secret := bob.secret(bobs, "production")
	alice.app(alone, "Goes")
	// Who leads a team that has a lead is not the site's to decide, and that
	// is not always who has been in it longest.
	bob.did(carol.invite(fine, "lead"))
	bob.did(fine+"/members/"+r.memberIn(fine, carol)+"/role", "role", "member")
	bob.invite(fine, "member")
	alice.get("/")
	client := r.clientOf(bobs, "production")
	for _, day := range []string{"2026-10-06", "2026-10-07"} { // 90 days and a week later
		r.exec(`INSERT INTO developer_usage (client_id, permission, day, requests, refused) VALUES (?, 'hiscores:read', ?, 1, 0)`, client, day)
	}

	// Alice deletes their account (modules/account, Store.DeleteAccount).
	r.exec(`DELETE FROM portal_account WHERE id = ?`, alice.id)
	r.pass(invitationTTL)
	for range 2 {
		if err := r.store.tidy(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	if n := r.number(`SELECT COUNT(*) FROM developer_team`); n != 2 {
		t.Errorf("%d teams, want the two that still have somebody", n)
	}
	if n := r.number(`SELECT COUNT(*) FROM developer_invitation`); n != 0 {
		t.Errorf("%d invitations that have run out", n)
	}
	if n := r.number(`SELECT COUNT(*) FROM developer_usage WHERE day = '2026-10-06'`); n != 1 || r.number(`SELECT COUNT(*) FROM developer_usage`) != 2 {
		t.Error("usage from less than 90 days ago is gone")
	}
	r.pass(24 * time.Hour)
	if err := r.store.tidy(t.Context()); err != nil {
		t.Fatal(err)
	}
	if n := r.number(`SELECT COUNT(*) FROM developer_usage`); n != 1 {
		t.Errorf("%d days of usage, want the one that is not too old", n)
	}
	// Bob has been in it longest.
	bob.get(shared).has(t, 200, "Invite somebody", "App", "!Alice")
	carol.get(shared).has(t, 200, "!Invite somebody")
	bob.get(fine).has(t, 200, "Invite somebody")
	carol.get(fine).has(t, 200, "!Invite somebody")
	if n := r.number(`SELECT COUNT(*) FROM developer_secret WHERE secret_hash = ?`, apiaccess.Hash(secret)); n != 1 {
		t.Error("the app that stays lost its secret")
	}
	// What bob made is there without their name once they are gone too.
	carol.get(bobs).has(t, 200, "by Bob")
	r.exec(`DELETE FROM portal_account WHERE id = ?`, bob.id)
	carol.get(bobs).has(t, 200, "!Bob", "Registered <time")
}

// The server's own errors say nothing about themselves.
func TestProblem_OfTheServer(t *testing.T) {
	r := newRealm(t, nil)
	alice := r.enter("alice")
	r.exec(`ALTER TABLE developer_app RENAME TO gone`)
	alice.get("/").has(t, 500, "Something went wrong", "!developer_app", "!gone")
}
