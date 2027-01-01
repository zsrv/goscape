package feed

import (
	"encoding/json"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"testing"
	"time"

	"github.com/zsrv/goscape/pkg/apiaccess"
	events "github.com/zsrv/goscape/pkg/feed"
	"github.com/zsrv/goscape/pkg/gamedb"
	"github.com/zsrv/goscape/pkg/gamedb/gamedbtest"
	"github.com/zsrv/goscape/pkg/problem"
)

func noopLogger() *slog.Logger { return slog.New(slog.DiscardHandler) }

func defaultConfig() Config {
	var cfg Config
	cfg.RegisterFlagsAndApplyDefaults(flag.NewFlagSet("", flag.PanicOnError))
	cfg.Revision = 291
	return cfg
}

// testDB is an empty central database, the one of GOSCAPE_TEST_POSTGRES_DSN if
// there is one.
func testDB(t *testing.T) *gamedb.DB {
	t.Helper()
	if dsn := os.Getenv("GOSCAPE_TEST_POSTGRES_DSN"); dsn != "" {
		return gamedbtest.OpenTestSchema(t, dsn, t.Name(), noopLogger())
	}
	db, _ := memoryDB(t)
	return db
}

// memoryDB is one in memory, always: a real connection to a server cannot be
// used where the time is made up (testing/synctest).
func memoryDB(t *testing.T) (*gamedb.DB, gamedb.Config) {
	t.Helper()
	var cfg gamedb.Config
	cfg.RegisterFlagsAndApplyDefaults(flag.NewFlagSet("", flag.PanicOnError))
	cfg.SQLite.DSN = fmt.Sprintf("file:%s?mode=memory&cache=shared", url.PathEscape(t.Name()))
	db, err := gamedb.Open(cfg, noopLogger())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err := db.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	return db, cfg
}

// world is a feed of both environments, an app with a token for each, and
// players for something to happen to.
type world struct {
	t      *testing.T
	db     *gamedb.DB
	apis   map[apiaccess.Environment]*api
	mux    *http.ServeMux
	tokens map[apiaccess.Environment]string
	told   int
}

const (
	zezima = "6f1c0f7e-3a52-4d5b-9a35-1b0d5c2f8e41"
	durial = "0b9e6d1a-52c7-4f0e-8a44-93f3c6b1d2e7"
)

func newWorld(t *testing.T, db *gamedb.DB, edit func(*Config)) *world {
	t.Helper()
	w := &world{t: t, db: db, apis: map[apiaccess.Environment]*api{}, mux: http.NewServeMux(), tokens: map[apiaccess.Environment]string{}}
	cfg := defaultConfig()
	if edit != nil {
		edit(&cfg)
	}
	apis, err := newAPIs(cfg, database{db, time.Now}, newMadeUp(time.Now, cfg.Revision), apiaccess.NewGate(db, apiaccess.FeedV1, cfg.SharedAppRate, noopLogger()), noopLogger())
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	if err := events.Serving(t.Context(), db, now); err != nil {
		t.Fatal(err)
	}
	for i, p := range []struct{ name, id string }{{"zezima", zezima}, {"durial321", durial}} {
		w.exec(`INSERT INTO account (username, password, registration_ip, public_id) VALUES (?, 'x', '127.0.0.1', ?)`, p.name, p.id)
		var id int
		if err := db.QueryRowContext(t.Context(), db.Rebind(`SELECT id FROM account WHERE username = ?`), p.name).Scan(&id); err != nil || id != i+1 {
			t.Fatalf("account %d is %d (%v)", i+1, id, err)
		}
	}
	w.exec(`INSERT INTO portal_account (email, email_verified, password_hash, status, created_at, updated_at) VALUES ('a@example.com', 1, 'x', 'active', ?, ?)`, now, now)
	w.exec(`INSERT INTO developer_team (public_id, name, created_at) VALUES ('t', 'T', ?)`, now)
	w.exec(`INSERT INTO developer_member (public_id, team_id, account_id, role, joined_at) VALUES ('m', 1, 1, 'lead', ?)`, now)
	w.exec(`INSERT INTO developer_app (public_id, team_id, name, created_at) VALUES ('the-app', 1, 'A', ?)`, now)
	w.exec(`INSERT INTO developer_grant (app_id, permission, per_minute, granted_at) VALUES (1, ?, 1000, ?)`, apiaccess.FeedRead, now)
	for _, env := range apiaccess.Environments {
		w.exec(`INSERT INTO developer_client (client_id, app_id, environment) VALUES (?, 1, ?)`, string(env), string(env))
		w.exec(`INSERT INTO developer_secret (public_id, client_id, slot, secret_hash, hint, created_at) VALUES (?, ?, 1, ?, 'x', ?)`, string(env), string(env), apiaccess.Hash(string(env)), now)
		w.token(env)
	}
	for _, a := range apis {
		if err := a.hub.start(t.Context()); err != nil {
			t.Fatal(err)
		}
		a.register(w.mux)
		w.apis[a.env] = a
	}
	return w
}

func (w *world) exec(query string, args ...any) {
	w.t.Helper()
	if _, err := w.db.ExecContext(w.t.Context(), w.db.Rebind(query), args...); err != nil {
		w.t.Fatalf("%s: %v", query, err)
	}
}

// token gets the app a new one, and keeps it.
func (w *world) token(env apiaccess.Environment) string {
	w.t.Helper()
	tok, err := apiaccess.Issue(w.t.Context(), w.db, time.Now(), string(env), string(env), "")
	if err != nil {
		w.t.Fatal(err)
	}
	w.tokens[env] = tok.Raw
	return tok.Raw
}

// up lets a player reach a level.
func (w *world) up(account int64, level int) {
	w.t.Helper()
	w.told++
	now := time.Now().UTC()
	if err := events.Publish(w.t.Context(), w.db, now, []events.Report{{
		ID: fmt.Sprintf("00000000-0000-4000-b000-%012d", w.told), AccountID: account, At: now,
		LevelUp: events.LevelUp{Profile: "main", Skill: "mining", Level: level, PreviousLevel: level - 1, TotalLevel: 500 + level},
	}}); err != nil {
		w.t.Fatal(err)
	}
}

// request is one for target with that token, or none.
func request(target, token string) *http.Request {
	r := httptest.NewRequest(http.MethodGet, target, nil)
	r.RemoteAddr = "192.0.2.1:1234"
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	return r
}

// get asks for target with the token of the environment it is in.
func (w *world) get(target string) *httptest.ResponseRecorder {
	env := apiaccess.Production
	if len(target) >= len(testPrefix) && target[:len(testPrefix)] == testPrefix {
		env = apiaccess.Test
	}
	return w.do(request(target, w.tokens[env]))
}

func (w *world) do(r *http.Request) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	w.mux.ServeHTTP(rec, r)
	return rec
}

// list gets a page, and fails the test unless there is one.
func (w *world) list(target string) (l eventList) {
	w.t.Helper()
	rec := w.get(target)
	if err := json.Unmarshal(rec.Body.Bytes(), &l); err != nil || rec.Code != http.StatusOK {
		w.t.Fatalf("GET %s: %d %s (%v)", target, rec.Code, rec.Body, err)
	}
	return l
}

func code(t *testing.T, r *httptest.ResponseRecorder) string {
	t.Helper()
	var p problem.Details
	if err := json.Unmarshal(r.Body.Bytes(), &p); err != nil || p.Status != r.Code {
		t.Fatalf("%d with %s (%v)", r.Code, r.Body, err)
	}
	return p.Code
}

// short is a page as text: the levels, and - for a player who was deleted.
func short(list []events.Event) (out string) {
	for _, e := range list {
		switch {
		case e.LevelUp != nil:
			out += fmt.Sprintf("%s=%d ", *e.Player.Name, e.LevelUp.Level)
		case e.Type == events.TypePlayerRenamed:
			out += *e.Player.Name + "! "
		default:
			out += "- "
		}
	}
	return out
}
