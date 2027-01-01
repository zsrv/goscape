package gamedb_test

import (
	"database/sql"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zsrv/goscape/pkg/gamedb"
)

// What is asked often, or about one account among many, must not read a whole
// table for it. The statements are those of the modules, shortened to what
// decides how they are carried out.
var indexed = []struct{ index, statement string }{
	{"idx_portal_audit_target", `SELECT id FROM portal_audit_log WHERE target = 'zezima' ORDER BY id DESC LIMIT 20`},
	{"idx_portal_audit_target", `UPDATE portal_audit_log SET details = '' WHERE target = 'zezima'`},
	{"idx_portal_audit_actor", `UPDATE portal_audit_log SET actor_account_id = NULL WHERE actor_account_id = 1`},
	{"idx_account_login_playing", `UPDATE account_login SET logged_in = 0 WHERE node_id = 1 AND profile = 'main' AND logged_in = 1`},
	{"idx_account_login_playing", `SELECT COUNT(*) FROM account_login WHERE profile = 'main' AND logged_in = 1`},
	{"idx_account_deleted", `SELECT id FROM account WHERE deleted_at > '2026-01-01 00:00:00'`},
	{"idx_session_login_time", `DELETE FROM session WHERE login_time <= '2026-01-01 00:00:00'`},
}

func TestIndexes_SQLite(t *testing.T) {
	db, err := gamedb.Open(gamedb.Config{Backend: gamedb.BackendSQLite, SQLite: gamedb.SQLiteConfig{DSN: filepath.Join(t.TempDir(), "i.db")}},
		noopLogger())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err := db.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	for _, c := range indexed {
		if plan := explain(t, db, `EXPLAIN QUERY PLAN `, c.statement, 4); !strings.Contains(plan, c.index) {
			t.Errorf("%s\ndoes not use %s:\n%s", c.statement, c.index, plan)
		}
	}
}

func TestPostgres_Indexes(t *testing.T) {
	db := postgresTestDB(t)
	tx, err := db.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = tx.Rollback() })
	// The tables are empty, and reading all of an empty table costs nothing.
	if _, err := tx.Exec(`SET LOCAL enable_seqscan = off`); err != nil {
		t.Fatal(err)
	}
	for _, c := range indexed {
		if plan := explain(t, tx, `EXPLAIN `, c.statement, 1); !strings.Contains(plan, c.index) {
			t.Errorf("%s\ndoes not use %s:\n%s", c.statement, c.index, plan)
		}
	}
}

// explain returns how a statement would be carried out: the last of the n
// columns that the database answers with, line by line.
func explain(t *testing.T, db interface {
	Query(string, ...any) (*sql.Rows, error)
}, how, statement string, n int) string {
	t.Helper()
	rows, err := db.Query(how + statement)
	if err != nil {
		t.Fatalf("%s: %v", statement, err)
	}
	defer rows.Close()
	var plan strings.Builder
	for rows.Next() {
		row := make([]any, n)
		for i := range row {
			row[i] = new(any)
		}
		if err := rows.Scan(row...); err != nil {
			t.Fatal(err)
		}
		fmt.Fprintln(&plan, *row[n-1].(*any))
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return plan.String()
}
