package website

import (
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/zsrv/goscape/pkg/gamedb"
	"github.com/zsrv/goscape/pkg/gamedb/gamedbtest"
)

func quiet() *slog.Logger { return slog.New(slog.DiscardHandler) }

// today is the clock of every test here.
var today = time.Date(2026, 12, 27, 9, 30, 0, 0, time.UTC)

func testConfig(t *testing.T) Config {
	t.Helper()
	var c Config
	c.RegisterFlagsAndApplyDefaults(flag.NewFlagSet("", flag.PanicOnError))
	c.Enable = true
	c.PublicURL = "http://www.example.test"
	c.Revision = 291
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
	cfg.SQLite.DSN = fmt.Sprintf("file:%s?mode=memory&cache=shared", url.PathEscape(t.Name()))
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

func exec(t *testing.T, db *gamedb.DB, query string, args ...any) {
	t.Helper()
	if _, err := db.ExecContext(t.Context(), db.Rebind(query), args...); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
}

// addPlayer inserts a character with an overall and an attack score.
func addPlayer(t *testing.T, db *gamedb.DB, name string, staff int, xp int64) int64 {
	t.Helper()
	var id int64
	if err := db.QueryRowContext(t.Context(), db.Rebind(
		`INSERT INTO account (username, password, staff_mod_level) VALUES (?, 'x', ?) RETURNING id`), name, staff).Scan(&id); err != nil {
		t.Fatal(err)
	}
	exec(t, db, `INSERT INTO hiscore_large (account_id, profile, type, level, value, date) VALUES (?, 'main', 0, 120, ?, ?)`, id, xp*10, today)
	exec(t, db, `INSERT INTO hiscore (account_id, profile, type, level, value, date) VALUES (?, 'main', 1, 40, ?, ?)`, id, xp*10, today)
	return id
}

// newTestSite serves a site over db.
func newTestSite(t *testing.T, cfg Config, db *gamedb.DB) (*site, *httptest.Server) {
	t.Helper()
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	s, err := newSite(cfg, db, quiet())
	if err != nil {
		t.Fatal(err)
	}
	clock := func() time.Time { return today }
	s.now, s.news.now, s.online.now = clock, clock, clock
	mux := http.NewServeMux()
	s.register(mux)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return s, srv
}

// browser keeps cookies and follows redirects.
func browser(t *testing.T) *http.Client {
	t.Helper()
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	return &http.Client{Jar: jar, Timeout: 10 * time.Second}
}

func get(t *testing.T, c *http.Client, url string) (*http.Response, string) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	return do(t, c, req)
}

func do(t *testing.T, c *http.Client, req *http.Request) (*http.Response, string) {
	t.Helper()
	resp, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp, string(b)
}

func writeNews(t *testing.T, dir, name, text string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}
