package gamedb_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zsrv/goscape/pkg/gamedb"
)

// 000023: what was counted before it, and the webhooks there were, are of
// version 1 of their API.
func TestMigration000023_APIVersions(t *testing.T) {
	apiVersions(t, openMigratedSQLite(t), "sqlite")
}

func TestPostgres_APIVersions(t *testing.T) {
	apiVersions(t, postgresTestDB(t), "postgres")
}

func apiVersions(t *testing.T, db *gamedb.DB, dialect string) {
	t.Helper()
	ctx := t.Context()
	exec := func(q string) {
		t.Helper()
		if _, err := db.ExecContext(ctx, q); err != nil {
			t.Fatalf("exec %q: %v", q, err)
		}
	}
	number := func(q string) (n int) {
		t.Helper()
		if err := db.QueryRowContext(ctx, q).Scan(&n); err != nil {
			t.Fatalf("query %q: %v", q, err)
		}
		return n
	}
	read := func(glob string) string {
		t.Helper()
		files, err := filepath.Glob("migrations/" + dialect + "/" + glob)
		if err != nil || len(files) != 1 {
			t.Fatalf("%s: %v %v", glob, files, err)
		}
		b, err := os.ReadFile(files[0])
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	// Back to the schema before it, with rows in it, and up again.
	_, table, ok := strings.Cut(read("000017_*.up.sql"), "CREATE TABLE developer_usage ")
	if !ok {
		t.Fatal("000017 does not create developer_usage")
	}
	for _, q := range []string{
		`DROP TABLE developer_usage`,
		`CREATE TABLE developer_usage ` + table,
		`ALTER TABLE developer_webhook DROP COLUMN version`,
		`INSERT INTO developer_team (id, public_id, name, created_at) VALUES (1, 't', 'Team', '2026-12-29 00:00:00')`,
		`INSERT INTO developer_app (id, public_id, team_id, name, created_at) VALUES (1, 'a', 1, 'App', '2026-12-29 00:00:00')`,
		`INSERT INTO developer_client (client_id, app_id, environment) VALUES ('live', 1, 'production')`,
		`INSERT INTO developer_usage (client_id, permission, day, requests, refused) VALUES ('live', 'hiscores:read', '2026-12-28', 5, 2), ('live', 'hiscores:read', '2026-12-29', 7, 0), ('live', 'feed:read', '2026-12-29', 11, 3)`,
		`INSERT INTO developer_webhook (public_id, client_id, url, types, secret, state, off_why, due_at, created_at) VALUES ('w', 'live', 'https://app.example/', '', 's', 'on', '', '2026-12-29 00:00:00', '2026-12-29 00:00:00')`,
	} {
		exec(q)
	}
	exec(read("000023_*.up.sql"))
	if rows, sum := number(`SELECT COUNT(*) FROM developer_usage WHERE version = 1`), number(`SELECT SUM(requests * 100 + refused) FROM developer_usage`); rows != 3 || sum != 2305 {
		t.Errorf("%d rows with a sum of %d, want 3 with 2305", rows, sum)
	}
	if n := number(`SELECT COUNT(*) FROM developer_webhook WHERE version = 1 AND state = 'on'`); n != 1 {
		t.Errorf("%d webhooks, want 1", n)
	}

	// A day has a row for each version, and one alone.
	exec(`INSERT INTO developer_usage (client_id, permission, version, day, requests, refused) VALUES ('live', 'feed:read', 2, '2026-12-29', 1, 0)`)
	if _, err := db.ExecContext(ctx, `INSERT INTO developer_usage (client_id, permission, version, day, requests, refused) VALUES ('live', 'feed:read', 2, '2026-12-29', 1, 0)`); err == nil {
		t.Error("two rows for one version on one day")
	}
	// They go with the app, as before.
	exec(`DELETE FROM developer_client`)
	if n := number(`SELECT (SELECT COUNT(*) FROM developer_usage) + (SELECT COUNT(*) FROM developer_webhook)`); n != 0 {
		t.Errorf("%d rows are left of an app that is gone", n)
	}
}
