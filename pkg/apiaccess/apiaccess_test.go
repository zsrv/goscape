package apiaccess

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/zsrv/goscape/pkg/gamedb"
	"github.com/zsrv/goscape/pkg/gamedb/gamedbtest"
)

var start = time.Date(2026, 12, 28, 23, 50, 0, 0, time.UTC)

// world is a database with one team of one person and its app, which has a
// secret in each environment.
type world struct {
	t   *testing.T
	db  *gamedb.DB
	now time.Time
}

func newWorld(t *testing.T) *world {
	t.Helper()
	quiet := slog.New(slog.DiscardHandler)
	w := &world{t: t, now: start}
	if dsn := os.Getenv("GOSCAPE_TEST_POSTGRES_DSN"); dsn != "" {
		w.db = gamedbtest.OpenTestSchema(t, dsn, t.Name(), quiet)
	} else {
		var cfg gamedb.Config
		cfg.RegisterFlagsAndApplyDefaults(flag.NewFlagSet("", flag.PanicOnError))
		cfg.SQLite.DSN = "file:" + t.TempDir() + "/test.db"
		db, err := gamedb.Open(cfg, quiet)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { db.Close() })
		if err := db.Migrate(t.Context()); err != nil {
			t.Fatal(err)
		}
		w.db = db
	}
	// The database gives the ids, from 1 on.
	w.exec(`INSERT INTO portal_account (email, email_verified, password_hash, status, created_at, updated_at) VALUES ('a@example.com', 1, 'x', 'active', ?, ?)`, start, start)
	w.exec(`INSERT INTO developer_team (public_id, name, created_at) VALUES ('team', 'Team', ?)`, start)
	w.exec(`INSERT INTO developer_member (public_id, team_id, account_id, role, joined_at) VALUES ('m', 1, 1, 'lead', ?)`, start)
	w.addApp("app")
	return w
}

func (w *world) exec(query string, args ...any) {
	w.t.Helper()
	if _, err := w.db.ExecContext(w.t.Context(), w.db.Rebind(query), args...); err != nil {
		w.t.Fatalf("%s: %v", query, err)
	}
}

// addApp adds an app with the clients <name>-test and <name>-production,
// whose secrets are "s-" and the client ID.
func (w *world) addApp(name string) {
	w.t.Helper()
	w.exec(`INSERT INTO developer_app (public_id, team_id, name, created_at) VALUES (?, 1, ?, ?)`, name, name, start)
	for _, env := range Environments {
		id := name + "-" + string(env)
		w.exec(`INSERT INTO developer_client (client_id, app_id, environment) VALUES (?, (SELECT id FROM developer_app WHERE public_id = ?), ?)`, id, name, string(env))
		w.exec(`INSERT INTO developer_secret (public_id, client_id, slot, secret_hash, hint, created_at) VALUES (?, ?, 1, ?, 'x', ?)`, id, id, Hash("s-"+id), start)
	}
}

func (w *world) grant(app string, perMinute int, reviewed bool) {
	w.t.Helper()
	n := 0
	if reviewed {
		n = 1
	}
	w.exec(`DELETE FROM developer_grant WHERE app_id = (SELECT id FROM developer_app WHERE public_id = ?)`, app)
	w.exec(`INSERT INTO developer_grant (app_id, permission, per_minute, reviewed, granted_at) VALUES ((SELECT id FROM developer_app WHERE public_id = ?), ?, ?, ?, ?)`,
		app, HiscoresRead, perMinute, n, start)
}

func (w *world) issue(client, scope string) (*Token, error) {
	return Issue(w.t.Context(), w.db, w.now, client, "s-"+client, scope)
}

func (w *world) token(client string) string {
	w.t.Helper()
	t, err := w.issue(client, "")
	if err != nil {
		w.t.Fatalf("token for %s: %v", client, err)
	}
	return t.Raw
}

func (w *world) gate(shared int) *Gate {
	g := NewGate(w.db, HiscoresRead, shared, slog.New(slog.DiscardHandler))
	g.now = func() time.Time { return w.now }
	return g
}

func welcome() bool { return true }

// code is what a gate says to a request: "" when it is let in.
func code(t *testing.T, g *Gate, token string, env Environment) string {
	t.Helper()
	_, err := g.Admit(t.Context(), token, env, welcome)
	if err == nil {
		return ""
	}
	r, ok := errors.AsType[*Refusal](err)
	if !ok {
		t.Fatal(err)
	}
	return r.Code
}

func TestIssue(t *testing.T) {
	w := newWorld(t)
	if _, err := w.issue("app-production", ""); err == nil || !strings.Contains(err.Error(), "no access in production yet") {
		t.Errorf("without access: %v", err)
	}
	if tok, err := w.issue("app-test", ""); err != nil || tok.Scope != FeedRead+" "+HiscoresRead {
		t.Errorf("the test environment is open to every app: %+v %v", tok, err)
	}
	w.grant("app", 100, false)
	for scope, want := range map[string]string{"": HiscoresRead, HiscoresRead: HiscoresRead, " " + HiscoresRead + "  " + HiscoresRead: HiscoresRead} {
		if tok, err := w.issue("app-production", scope); err != nil || tok.Scope != want || tok.TTL != TokenTTL {
			t.Errorf("scope %q: %+v %v", scope, tok, err)
		}
	}
	if e, ok := errors.AsType[*ScopeError](func() error { _, err := w.issue("app-production", HiscoresRead+" players:write"); return err }()); !ok || e.Permission != "players:write" || !strings.Contains(e.Error(), "no such scope") {
		t.Errorf("a scope that does not exist: %v", e)
	}
	for name, pair := range map[string][2]string{
		"wrong secret": {"app-production", "s-app-test"}, "unknown client": {"nobody", "s-app-test"}, "no secret": {"app-production", ""},
	} {
		if _, err := Issue(t.Context(), w.db, w.now, pair[0], pair[1], ""); !errors.Is(err, ErrClient) {
			t.Errorf("%s: %v", name, err)
		}
	}
	// What is kept is no token, and says when it was given out.
	var n int
	if err := w.db.QueryRowContext(t.Context(), `SELECT COUNT(*) FROM developer_token WHERE token_hash LIKE 'goscape%'`).Scan(&n); err != nil || n != 0 {
		t.Errorf("%d tokens stored in the clear (%v)", n, err)
	}
	used := func() (at time.Time) {
		if err := w.db.QueryRowContext(t.Context(), `SELECT last_used_at FROM developer_secret WHERE client_id = 'app-production'`).Scan(&at); err != nil {
			t.Fatal(err)
		}
		return at
	}
	if !used().Equal(start) {
		t.Errorf("last used %v", used())
	}
	for _, step := range []struct{ pass, want time.Duration }{{30 * time.Second, 0}, {time.Minute, 90 * time.Second}} {
		w.now = w.now.Add(step.pass)
		w.token("app-production")
		if got := used().Sub(start); got != step.want {
			t.Errorf("last used after %v, want %v", got, step.want)
		}
	}
}

// An app stops when an administrator pauses it, and when nobody who looks
// after it has an account in use: at the counter and at the door.
func TestStopped(t *testing.T) {
	w := newWorld(t)
	w.exec(`INSERT INTO portal_account (email, email_verified, password_hash, status, created_at, updated_at) VALUES ('b@example.com', 1, 'x', 'active', ?, ?)`, start, start)
	w.grant("app", 100, false)
	tok, g := w.token("app-production"), w.gate(0)
	check := func(when string, stopped bool) {
		t.Helper()
		w.now = w.now.Add(lookAgain)
		if _, err := w.issue("app-production", ""); errors.Is(err, ErrOff) != stopped {
			t.Errorf("%s: a new token: %v", when, err)
		}
		if got := code(t, g, tok, Production); (got == CodeAppPaused) != stopped {
			t.Errorf("%s: its token: %q", when, got)
		}
	}
	check("at first", false)
	w.exec(`UPDATE developer_app SET paused_at = ?`, start)
	check("paused", true)
	w.exec(`UPDATE developer_app SET paused_at = NULL`)
	check("goes on", false)
	w.exec(`UPDATE portal_account SET status = 'disabled' WHERE id = 1`)
	check("its only person is disabled", true)
	w.exec(`INSERT INTO developer_member (public_id, team_id, account_id, role, joined_at) VALUES ('m2', 1, 2, 'member', ?)`, start)
	check("somebody else is there", false)
}

func TestGate_Tokens(t *testing.T) {
	w := newWorld(t)
	w.grant("app", 100, false)
	g := w.gate(0)
	live, test := w.token("app-production"), w.token("app-test")
	for name, c := range map[string]struct {
		token string
		env   Environment
		want  string
	}{
		"production":                  {live, Production, ""},
		"test":                        {test, Test, ""},
		"production's in test":        {live, Test, CodeWrongEnvironment},
		"test's in production":        {test, Production, CodeWrongEnvironment},
		"made up":                     {"goscape_token_X", Production, CodeInvalidToken},
		"empty":                       {"", Production, CodeInvalidToken},
		"the hash that is stored":     {Hash(live), Production, CodeInvalidToken},
		"a secret instead of a token": {"s-app-production", Production, CodeInvalidToken},
	} {
		if got := code(t, g, c.token, c.env); got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
	app, err := g.Admit(t.Context(), live, Production, welcome)
	if err != nil || *app != (App{ID: "app", ClientID: "app-production", Environment: Production, PerMinute: 100}) {
		t.Errorf("%+v %v", app, err)
	}

	// Losing the access, or the secret, ends what a token is good for.
	w.exec(`DELETE FROM developer_grant`)
	if got := code(t, g, live, Production); got != "" {
		t.Errorf("before looking again: %q", got)
	}
	w.now = w.now.Add(lookAgain)
	if got := code(t, g, live, Production); got != CodePermissionMissing {
		t.Errorf("without access: %q", got)
	}
	w.exec(`DELETE FROM developer_secret WHERE client_id = 'app-test'`)
	w.now = w.now.Add(lookAgain)
	if got := code(t, g, test, Test); got != CodeInvalidToken {
		t.Errorf("after its secret was deleted: %q", got)
	}

	// A token of another API is no good here.
	w.grant("app", 100, false)
	w.exec(`UPDATE developer_token SET scope = 'feed:read'`)
	w.now = w.now.Add(lookAgain)
	if got := code(t, g, live, Production); got != CodePermissionMissing {
		t.Errorf("token for something else: %q", got)
	}
}

// A token is good for an hour and no longer, however lately it was seen.
func TestGate_TokenRunsOut(t *testing.T) {
	w := newWorld(t)
	w.grant("app", 100, false)
	g, tok := w.gate(0), w.token("app-production")
	w.now = start.Add(TokenTTL - time.Second)
	if got := code(t, g, tok, Production); got != "" {
		t.Errorf("a second before: %q", got)
	}
	w.now = start.Add(TokenTTL)
	if got := code(t, g, tok, Production); got != CodeInvalidToken {
		t.Errorf("when it is over: %q", got)
	}
}

// What goes on for a long time is asked about again, and that is not a request.
func TestGate_Still(t *testing.T) {
	w := newWorld(t)
	w.grant("app", 1, false)
	g, tok := w.gate(0), w.token("app-production")
	still := func(want string) {
		t.Helper()
		var got string
		if err := g.Still(t.Context(), tok, Production); err != nil {
			r, ok := errors.AsType[*Refusal](err)
			if !ok {
				t.Fatal(err)
			}
			got = r.Code
		}
		if got != want {
			t.Errorf("%q, want %q", got, want)
		}
	}
	for range 3 {
		still("")
	}
	if got := code(t, g, tok, Production); got != "" {
		t.Errorf("the one request it may make: %q", got)
	}
	if got := code(t, g, tok, Production); got != CodeRateLimited {
		t.Errorf("one more: %q", got)
	}
	still("") // the limit is on requests
	w.exec(`UPDATE developer_app SET paused_at = ?`, start)
	still("")
	w.now = w.now.Add(lookAgain)
	still(CodeAppPaused)
	w.exec(`UPDATE developer_app SET paused_at = NULL`)
	w.now = start.Add(TokenTTL)
	still(CodeInvalidToken)
	g.write(t.Context())
	if got := w.used(); got != "app-production hiscores:read 2026-12-28 1+1" {
		t.Errorf("counted %q", got)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := g.Still(ctx, tok, Production); err == nil {
		t.Error("no error although the database did not answer")
	} else if r, ok := errors.AsType[*Refusal](err); ok {
		t.Errorf("blamed on the caller: %v", r)
	}
}

func TestGate_Required(t *testing.T) {
	r := httptest.NewRecorder()
	if err := newWorld(t).gate(0).Required().Write(r); err != nil {
		t.Fatal(err)
	}
	if h := r.Header().Get("WWW-Authenticate"); r.Code != http.StatusUnauthorized || h != `Bearer realm="goscape", scope="hiscores:read"` || !strings.Contains(r.Body.String(), `"code":"TokenRequired"`) {
		t.Errorf("%d %s %s", r.Code, h, r.Body)
	}
}

// Looking a token up is asked about first, and only once in a while.
func TestGate_Strangers(t *testing.T) {
	w := newWorld(t)
	g, tok := w.gate(0), w.token("app-test")
	asked := 0
	admit := func(token string, may bool) error {
		_, err := g.Admit(t.Context(), token, Test, func() bool { asked++; return may })
		return err
	}
	if r, ok := errors.AsType[*Refusal](admit(tok, false)); !ok || r.Status != http.StatusTooManyRequests || r.RetryAfter == 0 {
		t.Errorf("not allowed to be looked up: %v", r)
	}
	for range 5 {
		if err := admit(tok, true); err != nil {
			t.Fatal(err)
		}
	}
	if asked != 2 {
		t.Errorf("asked %d times, want 2", asked)
	}
	for range 3 {
		_ = admit("made up", true)
	}
	if asked != 5 || len(g.seen) != 1 {
		t.Errorf("made up tokens: asked %d times in all, %d tokens remembered", asked, len(g.seen))
	}
	// One that was given out is looked up again without asking, or an app with
	// a token for each of many players would soon be a stranger.
	w.now = w.now.Add(lookAgain)
	if err := admit(tok, false); err != nil || asked != 5 {
		t.Errorf("seen before: asked %d times, %v", asked, err)
	}
	w.now = w.now.Add(lookAgain)
	g.write(t.Context())
	if err := admit(tok, false); err != nil || asked != 5 {
		t.Errorf("seen before the last tidying up: asked %d times, %v", asked, err)
	}
	w.now = w.now.Add(TokenTTL)
	g.write(t.Context())
	if len(g.seen) != 0 {
		t.Errorf("%d tokens remembered that have run out", len(g.seen))
	}
	tok = w.token("app-test")
	// The database has to answer for anybody to be let in.
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := g.Admit(ctx, tok, Test, welcome); err == nil {
		t.Error("let in without a look at the database")
	} else if r, ok := errors.AsType[*Refusal](err); ok {
		t.Errorf("blamed on the caller: %v", r)
	}
}

func TestGate_Limits(t *testing.T) {
	w := newWorld(t)
	for _, name := range []string{"second", "partner"} {
		w.addApp(name)
	}
	w.grant("app", 3, false)
	w.grant("second", 3, false)
	w.grant("partner", 6, true)
	g := w.gate(5)
	tokens := map[string]string{}
	for _, name := range []string{"app", "second", "partner"} {
		tokens[name] = w.token(name + "-production")
	}
	// through is how many of ten requests get through.
	through := func(token string, env Environment) (n int) {
		t.Helper()
		for range 10 {
			if _, err := g.Admit(t.Context(), token, env, welcome); err == nil {
				n++
			} else if r, ok := errors.AsType[*Refusal](err); !ok || r.Code != CodeRateLimited || r.RetryAfter != 45*time.Second {
				t.Fatalf("%v", err)
			}
		}
		return n
	}
	if err := func() error { _, err := g.Admit(t.Context(), tokens["app"], Production, welcome); return err }(); err != nil {
		t.Fatal(err)
	}
	if err := func() error { _, err := g.Admit(t.Context(), tokens["second"], Production, welcome); return err }(); err != nil {
		t.Fatal(err)
	}
	if err := func() error { _, err := g.Admit(t.Context(), tokens["partner"], Production, welcome); return err }(); err != nil {
		t.Fatal(err)
	}
	w.now = w.now.Add(15 * time.Second)
	if n := through(tokens["app"], Production); n != 2 {
		t.Errorf("app: %d more, want 2: three a minute", n)
	}
	if n := through(tokens["second"], Production); n != 1 {
		t.Errorf("second: %d more, want 1: five a minute between the two", n)
	}
	if n := through(tokens["partner"], Production); n != 5 {
		t.Errorf("partner: %d more, want 5: it does not share", n)
	}
	w.now = w.now.Add(45 * time.Second)
	if err := func() error { _, err := g.Admit(t.Context(), tokens["app"], Production, welcome); return err }(); err != nil {
		t.Errorf("a minute later: %v", err)
	}
	// The test environment has a limit of its own, and takes nothing from
	// what production apps share.
	test := w.token("app-test")
	n := 0
	for range TestPerMinute + 5 {
		if _, err := g.Admit(t.Context(), test, Test, welcome); err == nil {
			n++
		}
	}
	if n != TestPerMinute || g.windows[""].count != 1 {
		t.Errorf("test: %d, want %d; %d shared", n, TestPerMinute, g.windows[""].count)
	}
}

func (w *world) used() string {
	w.t.Helper()
	rows, err := w.db.QueryContext(w.t.Context(), `SELECT client_id, permission, day, requests, refused FROM developer_usage ORDER BY day, client_id`)
	if err != nil {
		w.t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var c, p, d string
		var n, r int
		if err := rows.Scan(&c, &p, &d, &n, &r); err != nil {
			w.t.Fatal(err)
		}
		out = append(out, fmt.Sprintf("%s %s %s %d+%d", c, p, d, n, r))
	}
	if err := rows.Err(); err != nil {
		w.t.Fatal(err)
	}
	return strings.Join(out, "\n")
}

func TestGate_Usage(t *testing.T) {
	w := newWorld(t)
	w.addApp("gone")
	w.grant("app", 2, false)
	g, other := w.gate(0), w.gate(0)
	tok, gone := w.token("app-production"), w.token("gone-test")
	ask := func(g *Gate, token string, env Environment, times int) {
		for range times {
			_, _ = g.Admit(t.Context(), token, env, welcome)
		}
	}
	ask(g, tok, Production, 5)
	ask(g, tok, Test, 5) // refused before there is anything to count
	ask(other, tok, Production, 1)
	ask(g, gone, Test, 1)
	w.exec(`DELETE FROM developer_app WHERE public_id = 'gone'`)
	// Nothing is lost when the database does not take it.
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	g.write(ctx)
	if got := w.used(); got != "" {
		t.Errorf("written with the database away: %s", got)
	}
	w.now = w.now.Add(15 * time.Minute) // another day
	ask(g, tok, Production, 1)
	g.write(t.Context())
	g.write(t.Context())
	other.write(t.Context())
	want := "app-production hiscores:read 2026-12-28 3+3\napp-production hiscores:read 2026-12-29 1+0"
	if got := w.used(); got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
	// What is counted last is written when the gate ends.
	w.now = w.now.Add(time.Minute)
	ask(g, tok, Production, 1)
	ctx, cancel = context.WithCancel(t.Context())
	cancel()
	g.Run(ctx)
	if got := w.used(); !strings.HasSuffix(got, "2026-12-29 2+0") {
		t.Errorf("at the end:\n%s", got)
	}
}

// Requests come in side by side, and so do the writes.
func TestGate_AtOnce(t *testing.T) {
	w := newWorld(t)
	w.grant("app", 50, false)
	g, tok := w.gate(0), w.token("app-production")
	var wg sync.WaitGroup
	var mu sync.Mutex
	in := 0
	for range 8 {
		wg.Go(func() {
			for range 20 {
				if _, err := g.Admit(t.Context(), tok, Production, welcome); err == nil {
					mu.Lock()
					in++
					mu.Unlock()
				}
			}
			g.write(t.Context())
		})
	}
	wg.Wait()
	g.write(t.Context())
	if got := w.used(); in != 50 || !strings.HasSuffix(got, " 50+110") {
		t.Errorf("%d let in, written %q", in, got)
	}
}

func TestBearer(t *testing.T) {
	for header, want := range map[string]string{"Bearer abc": "abc", "bearer  abc ": "abc", "Bearer": "", "Basic abc": "-", "": "-"} {
		r := httptest.NewRequest(http.MethodGet, "/", nil)
		r.Header.Set("Authorization", header)
		got, ok := Bearer(r)
		if !ok {
			got = "-"
		}
		if got != want {
			t.Errorf("%q: %q, want %q", header, got, want)
		}
	}
}

func TestRefusal_Write(t *testing.T) {
	w := httptest.NewRecorder()
	if err := (&Refusal{Status: 429, Code: CodeRateLimited, Detail: "d", Challenge: "c", RetryAfter: 1200 * time.Millisecond}).Write(w); err != nil {
		t.Fatal(err)
	}
	h := w.Header()
	if w.Code != 429 || h.Get("Retry-After") != "2" || h.Get("WWW-Authenticate") != "c" || !strings.Contains(w.Body.String(), `"retryable":true`) {
		t.Errorf("%d %v %s", w.Code, h, w.Body)
	}
}
