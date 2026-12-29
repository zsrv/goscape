package developer

import (
	"encoding/json"
	"flag"
	"html"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/zsrv/goscape/pkg/gamedb"
	"github.com/zsrv/goscape/pkg/gamedb/gamedbtest"
)

func quiet() *slog.Logger { return slog.New(slog.DiscardHandler) }

const siteURL = "http://developers.example.test"

func testConfig(t *testing.T) Config {
	t.Helper()
	var c Config
	c.RegisterFlagsAndApplyDefaults(flag.NewFlagSet("", flag.PanicOnError))
	c.Enable = true
	c.PublicURL = siteURL
	c.Portal.URL = "http://account.example.test"
	c.RequestLimit = 0
	c.APIs.Hiscores.URL = "http://api.example.test"
	c.APIs.Feed.URL = "http://feed.example.test"
	c.APIs.PlayerData.URL = "http://players.example.test"
	return c
}

// createTestDB opens an isolated, migrated central database; see
// modules/hiscore/testing_test.go.
func createTestDB(t *testing.T) *gamedb.DB {
	t.Helper()
	if dsn := os.Getenv("GOSCAPE_TEST_POSTGRES_DSN"); dsn != "" {
		return gamedbtest.OpenTestSchema(t, dsn, t.Name(), quiet())
	}
	db, _ := sqliteDB(t)
	return db
}

func sqliteDB(t *testing.T) (*gamedb.DB, gamedb.Config) {
	t.Helper()
	var cfg gamedb.Config
	cfg.RegisterFlagsAndApplyDefaults(flag.NewFlagSet("", flag.PanicOnError))
	cfg.SQLite.DSN = "file:" + t.TempDir() + "/test.db?_pragma=journal_mode(WAL)"
	db, err := gamedb.Open(cfg, quiet())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err := db.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	return db, cfg
}

// realm is a developer portal with a stand-in for the account portal, and
// the people who are logged in there.
type realm struct {
	t     *testing.T
	db    *gamedb.DB
	store *store
	srv   *httptest.Server

	mu       sync.Mutex
	clock    time.Time
	sessions map[string]map[string]any // cookie -> the portal's "account"
}

type person struct {
	*realm
	name string // also their session cookie
	id   int64
}

func newRealm(t *testing.T, edit func(*Config)) *realm {
	t.Helper()
	return newRealmWith(t, edit, func(*site) {})
}

// newRealmWith also changes the portal itself, before anybody can use it.
func newRealmWith(t *testing.T, edit func(*Config), change func(*site)) *realm {
	t.Helper()
	r := &realm{t: t, db: createTestDB(t), clock: time.Date(2026, 12, 28, 9, 30, 0, 0, time.UTC), sessions: map[string]map[string]any{}}
	portal := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		c, err := req.Cookie("goscape_session")
		if err != nil || req.URL.Path != "/api/v1/session" {
			t.Errorf("the portal was asked for %s (%v)", req.URL.Path, err)
			return
		}
		r.mu.Lock()
		defer r.mu.Unlock()
		if c.Value == "portal-down" {
			http.Error(w, "x", http.StatusInternalServerError)
			return
		}
		acct := r.sessions[c.Value]
		_ = json.NewEncoder(w).Encode(map[string]any{"authenticated": acct != nil, "account": acct, "csrfToken": "csrf-of-" + c.Value})
	}))
	t.Cleanup(portal.Close)
	cfg := testConfig(t)
	cfg.Portal.InternalURL = portal.URL
	if edit != nil {
		edit(&cfg)
	}
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	r.store = &store{db: r.db, limits: cfg.Limits, now: func() time.Time {
		r.mu.Lock()
		defer r.mu.Unlock()
		return r.clock
	}}
	s, err := newSite(cfg, r.store, quiet())
	if err != nil {
		t.Fatal(err)
	}
	change(s)
	mux := http.NewServeMux()
	s.register(mux)
	r.srv = httptest.NewServer(mux)
	t.Cleanup(r.srv.Close)
	return r
}

func (r *realm) pass(d time.Duration) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.clock = r.clock.Add(d)
}

func (r *realm) exec(query string, args ...any) {
	r.t.Helper()
	if _, err := r.db.ExecContext(r.t.Context(), r.db.Rebind(query), args...); err != nil {
		r.t.Fatalf("%s: %v", query, err)
	}
}

func (r *realm) number(query string, args ...any) (n int) {
	r.t.Helper()
	if err := r.db.QueryRowContext(r.t.Context(), r.db.Rebind(query), args...).Scan(&n); err != nil {
		r.t.Fatalf("%s: %v", query, err)
	}
	return n
}

// enter adds somebody who is logged in and may use the portal. They go by
// name, which is a character of theirs.
func (r *realm) enter(name string) *person {
	r.t.Helper()
	now := r.store.now()
	p := &person{realm: r, name: name}
	insert := func(query string, args ...any) (id int64) {
		r.t.Helper()
		if err := r.db.QueryRowContext(r.t.Context(), r.db.Rebind(query+` RETURNING id`), args...).Scan(&id); err != nil {
			r.t.Fatalf("%s: %v", query, err)
		}
		return id
	}
	p.id = insert(`INSERT INTO portal_account (email, email_verified, password_hash, status, created_at, updated_at) VALUES (?, 1, 'x', 'active', ?, ?)`, name+"@example.com", now, now)
	game := insert(`INSERT INTO account (username, password) VALUES (?, 'x')`, name)
	char := insert(`INSERT INTO portal_character (account_id, game_account_id, username, created_at) VALUES (?, ?, ?, ?)`, p.id, game, name, now)
	r.exec(`INSERT INTO portal_display_name (account_id, character_id, chosen_at) VALUES (?, ?, ?)`, p.id, char, now)
	r.mu.Lock()
	defer r.mu.Unlock()
	r.sessions[name] = map[string]any{"id": p.id, "emailVerified": true, "twoFactorMethod": "App", "displayName": strings.ToUpper(name[:1]) + name[1:]}
	return p
}

// makeAdmin puts somebody in the account portal's admin group.
func (r *realm) makeAdmin(p *person) {
	r.t.Helper()
	r.exec(`INSERT INTO portal_group_member (group_id, account_id, added_at) VALUES ((SELECT id FROM portal_group WHERE name = 'admin'), ?, ?)`, p.id, r.store.now())
}

// browser does not follow redirects: where they lead is part of the answer.
var browser = &http.Client{Timeout: 20 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

type answer struct {
	status int
	to     string // where it redirects
	body   string
	header http.Header
}

func (r *realm) send(method, path, cookie string, form url.Values, header ...string) answer {
	r.t.Helper()
	var body io.Reader
	if form != nil {
		body = strings.NewReader(form.Encode())
	}
	req, err := http.NewRequestWithContext(r.t.Context(), method, r.srv.URL+path, body)
	if err != nil {
		r.t.Fatal(err)
	}
	if cookie != "" {
		req.Header.Set("Cookie", "goscape_session="+cookie)
	}
	if form != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	for i := 0; i < len(header); i += 2 {
		req.Header.Set(header[i], header[i+1])
	}
	resp, err := browser.Do(req)
	if err != nil {
		r.t.Error(err)
		return answer{}
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		r.t.Error(err)
	}
	return answer{resp.StatusCode, resp.Header.Get("Location"), string(b), resp.Header}
}

func (p *person) get(path string) answer {
	p.t.Helper()
	return p.send(http.MethodGet, path, p.name, nil)
}

// post sends a form as the site's own pages do; fields are names and values
// in turn.
func (p *person) post(path string, fields ...string) answer {
	p.t.Helper()
	form := url.Values{"csrf": {"csrf-of-" + p.name}}
	for i := 0; i < len(fields); i += 2 {
		form.Add(fields[i], fields[i+1])
	}
	return p.send(http.MethodPost, path, p.name, form)
}

// did posts a form that has to work, and returns the page it leads to,
// without what it says was done.
func (p *person) did(path string, fields ...string) string {
	p.t.Helper()
	a := p.post(path, fields...)
	if a.status != http.StatusSeeOther {
		p.t.Fatalf("%s: POST %s: %d %s", p.name, path, a.status, a.body)
	}
	to, notice, _ := strings.Cut(a.to, "?done=")
	if _, ok := notices[notice]; !ok && !strings.HasSuffix(path, "/on") { // where the page itself says it
		p.t.Errorf("POST %s leads to %q, which says nothing", path, a.to)
	}
	return to
}

func (p *person) team(name string) (path string) {
	p.t.Helper()
	return p.did("/teams", "name", name)
}

func (p *person) app(team, name string) (path string) {
	p.t.Helper()
	return p.did(team+"/apps", "name", name)
}

// invite makes an invitation and returns the path of its link.
func (p *person) invite(team, role string) string {
	p.t.Helper()
	a := p.post(team+"/invitations", "role", role)
	return p.find(a, regexp.QuoteMeta(siteURL)+`(/invitations/[^<]+)<`)
}

func (p *person) secret(app, env string) string {
	p.t.Helper()
	return p.find(p.post(app+"/secrets", "environment", env), `<dt>Secret</dt><dd><code>([^<]+)</code>`)
}

// sendsWebhooks has it look as if a feed were sending to them.
func (r *realm) sendsWebhooks() {
	r.t.Helper()
	r.exec(`UPDATE feed_state SET sender = 'x', sender_until = ?`, r.store.now())
}

// hook sets up a webhook and returns the path of its page.
func (p *person) hook(app, env, address string, types ...string) string {
	p.t.Helper()
	fields := []string{"environment", env, "address", address}
	for _, t := range types {
		fields = append(fields, "type", t)
	}
	a := p.post(app+"/webhooks", fields...)
	a.has(p.t, 200, "Copy the secret now")
	return p.find(a, `href="(/apps/[^"]+/webhooks/[^"]+)">I have copied it`)
}

// find is the first group of re in a page that is there.
func (r *realm) find(a answer, re string) string {
	r.t.Helper()
	m := regexp.MustCompile(re).FindStringSubmatch(a.body)
	if a.status != http.StatusOK || m == nil {
		r.t.Fatalf("%d, no %s in %s", a.status, re, a.body)
	}
	return html.UnescapeString(m[1])
}

func (a answer) has(t *testing.T, status int, wants ...string) {
	t.Helper()
	if a.status != status {
		t.Errorf("status %d, want %d: %s", a.status, status, a.body)
	}
	for _, w := range wants {
		if w, not := strings.CutPrefix(w, "!"); strings.Contains(a.body, w) == not {
			t.Errorf("%q in the page is %v: %s", w, !not, a.body)
		}
	}
}

// together runs do n times at once.
func together(n int, do func(i int)) {
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := range n {
		wg.Go(func() { <-start; do(i) })
	}
	close(start)
	wg.Wait()
}

func id(path string) string { return path[strings.LastIndex(path, "/")+1:] }
