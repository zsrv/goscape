package playerdata

import (
	"encoding/json"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/zsrv/goscape/pkg/apiaccess"
	"github.com/zsrv/goscape/pkg/experience"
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

const (
	zezima   = "6f1c0f7e-3a52-4d5b-9a35-1b0d5c2f8e41"
	durial   = "0b9e6d1a-52c7-4f0e-8a44-93f3c6b1d2e7"
	callback = "https://app.test/cb"
)

// clock is when the tests are: a quarter past ten in the evening, so that the
// second of the made-up players has finished for the day.
var clock = time.Date(2026, 12, 28, 22, 15, 0, 0, time.UTC)

// world is the API of both environments, and an app that players have agreed
// to: Zezima and Durial321, who belong to one person, and the made-up ones.
type world struct {
	t      *testing.T
	db     *gamedb.DB
	mux    *http.ServeMux
	tokens map[string]string // by the player's name; "" is the app's own
	batch  int64
}

func newWorld(t *testing.T, db *gamedb.DB, edit func(*Config)) *world {
	t.Helper()
	w := &world{t: t, db: db, mux: http.NewServeMux(), tokens: map[string]string{}}
	cfg := defaultConfig()
	if edit != nil {
		edit(&cfg)
	}
	apis, err := newAPIs(cfg, db, apiaccess.NewGate(db, apiaccess.PlayerDataV1, 0, noopLogger()), func() time.Time { return clock }, noopLogger())
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range apis {
		a.register(w.mux)
	}
	now := time.Now().UTC()
	if err := experience.Serving(t.Context(), db, clock); err != nil {
		t.Fatal(err)
	}
	w.exec(`INSERT INTO portal_account (email, email_verified, password_hash, status, created_at, updated_at) VALUES ('a@example.com', 1, 'x', 'active', ?, ?)`, now, now)
	for i, p := range []struct{ name, id string }{{"zezima", zezima}, {"durial321", durial}} {
		w.exec(`INSERT INTO account (username, password, public_id) VALUES (?, 'x', ?)`, p.name, p.id)
		w.exec(`INSERT INTO portal_character (account_id, username, game_account_id, created_at) VALUES (1, ?, ?, ?)`, p.name, i+1, now)
	}
	w.exec(`INSERT INTO developer_team (public_id, name, created_at) VALUES ('t', 'T', ?)`, now)
	w.exec(`INSERT INTO developer_member (public_id, team_id, account_id, role, joined_at) VALUES ('m', 1, 1, 'lead', ?)`, now)
	w.exec(`INSERT INTO developer_app (public_id, team_id, name, created_at) VALUES ('the-app', 1, 'A', ?)`, now)
	for _, permission := range []string{apiaccess.ExperienceRead, apiaccess.FeedRead} {
		w.exec(`INSERT INTO developer_grant (app_id, permission, per_minute, reviewed, granted_at) VALUES (1, ?, 1000, 1, ?)`, permission, now)
	}
	for _, env := range apiaccess.Environments {
		w.exec(`INSERT INTO developer_client (client_id, app_id, environment) VALUES (?, 1, ?)`, string(env), string(env))
		w.exec(`INSERT INTO developer_secret (public_id, client_id, slot, secret_hash, hint, created_at) VALUES (?, ?, 1, ?, 'x', ?)`, string(env), string(env), apiaccess.Hash(string(env)), now)
		w.exec(`INSERT INTO developer_redirect (public_id, client_id, uri, created_at) VALUES (?, ?, ?, ?)`, string(env), string(env), callback, now)
		players, err := apiaccess.Players(t.Context(), db, env, 1)
		if err != nil {
			t.Fatal(err)
		}
		for _, p := range players {
			w.connect(env, p)
		}
	}
	own, err := apiaccess.Issue(t.Context(), db, now, "production", "production", "")
	if err != nil {
		t.Fatal(err)
	}
	w.tokens[""] = own.Raw
	return w
}

// connect has the owner agree for a character, and keeps the app's token.
func (w *world) connect(env apiaccess.Environment, p apiaccess.Player) {
	w.t.Helper()
	const verifier = "x"
	ctx, now := w.t.Context(), time.Now()
	a, err := apiaccess.Apply(ctx, w.db, time.Now(), string(env), callback)
	if err != nil {
		w.t.Fatal(err)
	}
	code, _, err := apiaccess.Agree(ctx, w.db, now, a, 1, p.ID, apiaccess.ExperienceRead, apiaccess.Challenge(verifier))
	if err != nil {
		w.t.Fatal(err)
	}
	tok, err := apiaccess.Redeem(ctx, w.db, now, string(env), string(env), code, callback, verifier)
	if err != nil {
		w.t.Fatal(err)
	}
	w.tokens[p.Name] = tok.Raw
}

func (w *world) exec(query string, args ...any) {
	w.t.Helper()
	if _, err := w.db.ExecContext(w.t.Context(), w.db.Rebind(query), args...); err != nil {
		w.t.Fatalf("%s: %v", query, err)
	}
}

// gain notes that a player (1 Zezima, 2 Durial321) gained something, in tenths.
func (w *world) gain(account int64, skill string, at time.Time, gained, total int64) {
	w.t.Helper()
	w.batch++
	if err := experience.Record(w.t.Context(), w.db, clock, experience.Report{Source: "w", Batch: w.batch, Profile: "main", Gains: []experience.Gain{
		{AccountID: account, Skill: skill, Hour: experience.Hour(at), Gained: gained, Total: total, Level: 50, At: at}}}); err != nil {
		w.t.Fatal(err)
	}
}

func (w *world) do(target, token string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodGet, target, nil)
	r.RemoteAddr = "192.0.2.1:1234"
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	w.mux.ServeHTTP(rec, r)
	return rec
}

// history gets a page as the player, and fails the test unless there is one.
func (w *world) history(player, query string) (h historyAnswer) {
	w.t.Helper()
	target := "/v1/player/experience" + query
	if strings.HasPrefix(player, "Tester") {
		target = testPrefix + target
	}
	rec := w.do(target, w.tokens[player])
	if err := json.Unmarshal(rec.Body.Bytes(), &h); err != nil || rec.Code != http.StatusOK {
		w.t.Fatalf("GET %s: %d %s (%v)", target, rec.Code, rec.Body, err)
	}
	return h
}

// historyAnswer is historyResponse as whoever asks reads it.
type historyAnswer struct {
	Player     player
	Profile    string
	Interval   string
	NextCursor string
	Entries    []struct {
		Start    time.Time
		Skill    string
		XPGained float64
		XP       int64
		Level    int
	}
}

// short is the entries as text: "day.hour skill +gained=xp".
func (h historyAnswer) short() string {
	var out []string
	for _, e := range h.Entries {
		out = append(out, fmt.Sprintf("%s %s +%g=%d", e.Start.Format("02.15"), e.Skill, e.XPGained, e.XP))
	}
	return strings.Join(out, ", ")
}

func code(t *testing.T, r *httptest.ResponseRecorder) string {
	t.Helper()
	if r.Code == http.StatusOK {
		return ""
	}
	var p problem.Details
	if err := json.Unmarshal(r.Body.Bytes(), &p); err != nil || p.Status != r.Code {
		t.Fatalf("%d with %s (%v)", r.Code, r.Body, err)
	}
	return p.Code
}
