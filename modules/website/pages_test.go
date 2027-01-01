package website

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/zsrv/goscape/pkg/portallogin"
	"github.com/zsrv/goscape/pkg/skill"
)

func TestPages(t *testing.T) {
	db := createTestDB(t)
	cfg := testConfig(t)
	cfg.Title = "Test & Realm"
	cfg.PlayURL = "https://play.example.test/"
	cfg.NewsDir = t.TempDir()
	for i := range 5 {
		writeNews(t, cfg.NewsDir, fmt.Sprintf("2026-12-1%d-item.md", i), fmt.Sprintf("# Item <%d>\n\nText %d.\n", i, i))
	}
	first := addPlayer(t, db, "zezima", 0, 2_000_000)
	addPlayer(t, db, "second_one", 0, 1_000)
	addPlayer(t, db, "mod_ash", 2, 9_000_000)
	exec(t, db, `INSERT INTO account_login (account_id, profile, node_id, logged_in) VALUES (?, 'main', 10, 1)`, first)

	_, srv := newTestSite(t, cfg, db)
	c := browser(t)
	for _, tc := range []struct {
		path   string
		status int
		want   []string
		not    []string
	}{
		{"/", 200, []string{"<title>Home — Test &amp; Realm</title>", "Item &lt;4&gt;", "Text 2.", "Older news", `<p class="figure">1</p>`, `href="/hiscores/player/zezima">Zezima`, `href="https://play.example.test/"`}, []string{"Text 1.", "Mod Ash", "Log in"}},
		{"/news", 200, []string{"Item &lt;0&gt;", "10 December 2026"}, []string{"Next"}},
		{"/news/2026-12-14-item", 200, []string{"<h1>Item &lt;4&gt;</h1>", "<p>Text 4.</p>"}, nil},
		{"/news/2026-12-15-item", 404, []string{"no such news item"}, nil},
		{"/news?page=2", 404, nil, nil},
		{"/news?page=x", 404, nil, nil},
		{"/hiscores", 200, []string{"Zezima", "2,000,000", "Second One", "Woodcutting"}, []string{"Mod Ash", "Next"}},
		{"/hiscores/attack", 200, []string{"Attack hiscores", "Zezima"}, nil},
		{"/hiscores/overall", 200, []string{"Zezima"}, nil},
		{"/hiscores/stat19", 404, []string{"no such skill"}, nil},
		{"/hiscores?page=2", 200, []string{"ends on an earlier page"}, nil},
		{"/hiscores?page=401", 404, []string{"end at rank 10,000"}, nil},
		{"/hiscores?page=0", 404, nil, nil},
		{"/hiscores/player/zezima", 200, []string{"<h1>Zezima</h1>", "2,000,000", "Not ranked"}, nil},
		{"/hiscores/player/Second%20One", 200, []string{"<h1>Second One</h1>"}, nil},
		{"/hiscores/player/mod_ash", 404, []string{"no player of that name"}, nil},
		{"/hiscores/player/nobody", 404, []string{"no player of that name"}, nil},
		{"/hiscores/player?name=+second+one+", 200, []string{"<h1>Second One</h1>"}, nil},
		{"/hiscores/player?name=", 200, []string{"<h1>Hiscores</h1>"}, nil},
		{"/nowhere", 404, []string{"no page at this address"}, nil},
		{"/static/style.css", 200, []string{"--ground"}, nil},
		{"/templates/base.html", 404, nil, nil},
	} {
		t.Run(tc.path, func(t *testing.T) {
			resp, body := get(t, c, srv.URL+tc.path)
			if resp.StatusCode != tc.status {
				t.Errorf("status %d, want %d", resp.StatusCode, tc.status)
			}
			for _, w := range tc.want {
				if !strings.Contains(body, w) {
					t.Errorf("no %q in %s", w, body)
				}
			}
			for _, w := range tc.not {
				if strings.Contains(body, w) {
					t.Errorf("%q in %s", w, body)
				}
			}
			for name, want := range map[string]string{
				"Content-Security-Policy": "default-src 'self'; form-action 'self'; frame-ancestors 'none'; base-uri 'self'; object-src 'none'",
				"X-Content-Type-Options":  "nosniff",
			} {
				if got := resp.Header.Get(name); got != want {
					t.Errorf("%s: %q, want %q", name, got, want)
				}
			}
		})
	}
	resp, err := c.Post(srv.URL+"/", "text/plain", strings.NewReader("x"))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusMethodNotAllowed {
		t.Errorf("POST /: %d, want 405", resp.StatusCode)
	}
}

func TestBoard_Pages(t *testing.T) {
	db := createTestDB(t)
	for i := range boardPerPage + 1 {
		addPlayer(t, db, fmt.Sprintf("p%d", i), 0, int64(1000-i))
	}
	_, srv := newTestSite(t, testConfig(t), db)
	c := browser(t)
	_, one := get(t, c, srv.URL+"/hiscores")
	if !strings.Contains(one, `href="?page=2"`) || strings.Contains(one, "Previous") || strings.Contains(one, ">P25<") {
		t.Errorf("first page: %s", one)
	}
	_, two := get(t, c, srv.URL+"/hiscores?page=2")
	if !strings.Contains(two, `<td class="num">26</td>`) || !strings.Contains(two, ">P25<") || strings.Contains(two, "Next") || !strings.Contains(two, `href="?page=1"`) {
		t.Errorf("second page: %s", two)
	}
}

func TestPlayersOnline(t *testing.T) {
	db := createTestDB(t)
	for i, w := range []struct {
		profile  string
		node, in int
	}{{"main", 10, 1}, {"main", 10, 1}, {"main", 11, 1}, {"main", 11, 0}, {"other", 10, 1}} {
		id := addPlayer(t, db, fmt.Sprintf("p%d", i), 0, 1)
		exec(t, db, `INSERT INTO account_login (account_id, profile, node_id, logged_in) VALUES (?, ?, ?, ?)`, id, w.profile, w.node, w.in)
	}
	s, srv := newTestSite(t, testConfig(t), db)
	now := today
	s.online.now = func() time.Time { return now }
	c := browser(t)
	page := func() string { _, b := get(t, c, srv.URL+"/"); return b }
	if b := page(); !strings.Contains(b, `<p class="figure">3</p>`) || !strings.Contains(b, "World 1: 2") || !strings.Contains(b, "World 2: 1") {
		t.Errorf("front page: %s", b)
	}
	exec(t, db, `UPDATE account_login SET logged_in = 0`)
	if b := page(); !strings.Contains(b, `<p class="figure">3</p>`) {
		t.Error("the players were counted again at once")
	}
	now = now.Add(onlineReload)
	if b := page(); !strings.Contains(b, `<p class="figure">0</p>`) || strings.Contains(b, "World 1") {
		t.Errorf("after everybody left: %s", b)
	}
	// Without the database the page is there and does not say 0.
	db.Close()
	now = now.Add(onlineReload)
	if b := page(); !strings.Contains(b, "Not known right now") || strings.Contains(b, `class="figure"`) {
		t.Errorf("without the database: %s", b)
	}
	if resp, b := get(t, c, srv.URL+"/hiscores"); resp.StatusCode != http.StatusInternalServerError || strings.Contains(b, "sql") {
		t.Errorf("hiscores without the database: %d %s", resp.StatusCode, b)
	}
}

func TestRequestLimit(t *testing.T) {
	cfg := testConfig(t)
	cfg.RequestLimit = 3
	cfg.TrustedProxies = []string{"127.0.0.0/8"}
	_, srv := newTestSite(t, cfg, createTestDB(t))
	c := browser(t)
	ask := func(client, path string) int {
		req, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, srv.URL+path, nil)
		req.Header.Set("X-Forwarded-For", client)
		resp, _ := do(t, c, req)
		return resp.StatusCode
	}
	for i := range 3 {
		if got := ask("203.0.113.1", "/news"); got != 200 {
			t.Fatalf("page %d: %d", i+1, got)
		}
	}
	if got := ask("203.0.113.1", "/news"); got != http.StatusTooManyRequests {
		t.Errorf("page over the limit: %d, want 429", got)
	}
	if got := ask("203.0.113.1", "/static/style.css"); got != 200 {
		t.Errorf("the style sheet counts against the limit: %d", got)
	}
	if got := ask("203.0.113.2", "/news"); got != 200 {
		t.Errorf("another visitor behind the same proxy: %d", got)
	}
}

// fakePortal answers the session call as reply says and counts the calls.
func fakePortal(t *testing.T, reply http.HandlerFunc) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.URL.Path != "/api/v1/session" {
			t.Errorf("the portal was asked for %s", r.URL.Path)
		}
		reply(w, r)
	}))
	t.Cleanup(srv.Close)
	return srv, &calls
}

func TestVisitor(t *testing.T) {
	const loggedIn = `{"authenticated":true,"csrfToken":"t0ken\"","characters":[{"name":"some_one"}]}`
	portal, calls := fakePortal(t, func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Cookie"); got != "goscape_session=good" {
			t.Errorf("the portal was sent the cookies %q, want the session alone", got)
		}
		fmt.Fprint(w, loggedIn)
	})
	cfg := testConfig(t)
	cfg.Portal = portallogin.Config{URL: "https://account.example.test", InternalURL: portal.URL}
	_, srv := newTestSite(t, cfg, createTestDB(t))
	c := browser(t)

	resp, body := get(t, c, srv.URL+"/news?page=1")
	if calls.Load() != 0 {
		t.Error("a visitor without a session cost a call to the portal")
	}
	if want := `href="https://account.example.test/login?returnTo=http%3A%2F%2Fwww.example.test%2Fnews%3Fpage%3D1"`; !strings.Contains(body, want) {
		t.Errorf("no way to log in and come back: %s", body)
	}
	if got := resp.Header.Get("Cache-Control"); got != "private, no-cache" {
		t.Errorf("Cache-Control %q", got)
	}
	if got := resp.Header.Get("Content-Security-Policy"); !strings.Contains(got, "form-action 'self' https://account.example.test;") {
		t.Errorf("the policy keeps the logout form from the portal: %s", got)
	}

	req, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, srv.URL+"/", nil)
	req.Header.Set("Cookie", "other=1; goscape_session=good")
	resp, body = do(t, c, req)
	for _, want := range []string{
		`<form method="post" action="https://account.example.test/logout">`,
		`name="csrf" value="t0ken&#34;"`,
		`name="returnTo" value="http://www.example.test/"`,
		`<a href="/hiscores/player/some_one">Some One</a>`,
		`href="https://account.example.test/dashboard"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("no %s in %s", want, body)
		}
	}
	if strings.Contains(body, "Log in") {
		t.Error("somebody logged in is asked to log in")
	}
	if got := resp.Header.Get("Cache-Control"); got != "private, no-store" {
		t.Errorf("a page with somebody's name on it: Cache-Control %q", got)
	}
}

// TestVisitor_PortalDoesNotSay: the site does not depend on the portal.
func TestVisitor_PortalDoesNotSay(t *testing.T) {
	var elsewhere atomic.Int32
	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { elsewhere.Add(1) }))
	defer other.Close()
	for name, reply := range map[string]http.HandlerFunc{
		"nobody":     func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, `{"authenticated":false,"characters":[]}`) },
		"error":      func(w http.ResponseWriter, _ *http.Request) { http.Error(w, "x", 500) },
		"no JSON":    func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, "<html>") },
		"redirected": func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, other.URL, http.StatusFound) },
		"hangs up":   func(http.ResponseWriter, *http.Request) { panic(http.ErrAbortHandler) },
	} {
		t.Run(name, func(t *testing.T) {
			portal, calls := fakePortal(t, reply)
			cfg := testConfig(t)
			cfg.Portal = portallogin.Config{URL: portal.URL}
			_, srv := newTestSite(t, cfg, createTestDB(t))
			req, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, srv.URL+"/", nil)
			req.Header.Set("Cookie", "goscape_session=good")
			resp, body := do(t, browser(t), req)
			if resp.StatusCode != 200 || !strings.Contains(body, "Log in") {
				t.Errorf("status %d: %s", resp.StatusCode, body)
			}
			if calls.Load() == 0 {
				t.Error("the portal was not asked")
			}
		})
	}
	if elsewhere.Load() != 0 {
		t.Error("the session was taken along to where the portal redirected")
	}
}

func TestCommas(t *testing.T) {
	for in, want := range map[int64]string{0: "0", 999: "999", 1000: "1,000", 1234567: "1,234,567", -1000: "-1,000", -100: "-100"} {
		if got := commas(in); got != want {
			t.Errorf("commas(%d) = %q, want %q", in, got, want)
		}
	}
}

// The hiscores have the skills of the revision that is played.
func TestHiscores_EveryRevision(t *testing.T) {
	db := createTestDB(t)
	addPlayer(t, db, "zezima", 0, 2_000_000)
	for _, revision := range skill.Revisions {
		cfg := testConfig(t)
		cfg.Revision = revision
		_, srv := newTestSite(t, cfg, db)
		c, slayer := browser(t), revision >= 291
		if resp, _ := get(t, c, srv.URL+"/hiscores/slayer"); (resp.StatusCode == 200) != slayer {
			t.Errorf("%d: the slayer hiscores: %d", revision, resp.StatusCode)
		}
		for _, path := range []string{"/hiscores", "/hiscores/player/zezima"} {
			if resp, body := get(t, c, srv.URL+path); resp.StatusCode != 200 || !strings.Contains(body, "Runecraft") || strings.Contains(body, "Slayer") != slayer {
				t.Errorf("%d: %s: %d, slayer %v", revision, path, resp.StatusCode, strings.Contains(body, "Slayer"))
			}
		}
	}
}
