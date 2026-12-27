package gamedb_test

import (
	"log/slog"
	"path/filepath"
	"testing"

	"github.com/zsrv/goscape/pkg/gamedb"
)

// openMigratedSQLite mirrors the existing migrate_test.go helper style:
// fresh file DB in t.TempDir(), full lineage applied.
func openMigratedSQLite(t *testing.T) *gamedb.DB {
	t.Helper()
	var cfg gamedb.Config
	cfg.Backend = gamedb.BackendSQLite
	cfg.SQLite.DSN = filepath.Join(t.TempDir(), "test.db")
	db, err := gamedb.Open(cfg, slog.Default())
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	if err := db.Migrate(t.Context()); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return db
}

// 000006: the per-account limit on password guessing keeps one counter per
// (account, scope) and one row per network an account has logged in from;
// both go with the account.
func TestMigration000006_LoginThrottleTables(t *testing.T) {
	db := openMigratedSQLite(t)
	ctx := t.Context()
	mustExec := func(q string, args ...any) {
		t.Helper()
		if _, err := db.ExecContext(ctx, db.Rebind(q), args...); err != nil {
			t.Fatalf("exec %q: %v", q, err)
		}
	}
	mustExec(`INSERT INTO portal_account (email, email_verified, password_hash, status, created_at, updated_at)
	          VALUES ('a@example.com', 1, 'x', 'active', '2026-12-23 00:00:00', '2026-12-23 00:00:00')`)
	mustExec(`INSERT INTO portal_login_throttle (account_id, scope, failures, last_failure_at)
	          VALUES (1, '', 3, '2026-12-23 00:00:00')`)
	mustExec(`INSERT INTO portal_login_throttle (account_id, scope, failures, last_failure_at, locked_until)
	          VALUES (1, '203.0.113.0/24', 5, '2026-12-23 00:00:00', '2026-12-23 00:00:30')`)
	mustExec(`INSERT INTO portal_known_network (account_id, network, first_seen_at, last_seen_at)
	          VALUES (1, '203.0.113.0/24', '2026-12-23 00:00:00', '2026-12-23 00:00:00')`)

	// One counter per (account, scope); one row per (account, network).
	if _, err := db.ExecContext(ctx, `INSERT INTO portal_login_throttle (account_id, scope, failures, last_failure_at)
	          VALUES (1, '', 1, '2026-12-23 00:00:00')`); err == nil {
		t.Fatal("a second counter for the same (account, scope) must violate the primary key")
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO portal_known_network (account_id, network, first_seen_at, last_seen_at)
	          VALUES (1, '203.0.113.0/24', '2026-12-23 00:00:00', '2026-12-23 00:00:00')`); err == nil {
		t.Fatal("a second row for the same (account, network) must violate the primary key")
	}
	// Neither may name an account that does not exist.
	if _, err := db.ExecContext(ctx, `INSERT INTO portal_login_throttle (account_id, scope, failures, last_failure_at)
	          VALUES (999, '', 1, '2026-12-23 00:00:00')`); err == nil {
		t.Fatal("a counter for a missing account must violate the foreign key")
	}
	// Both go when the account goes.
	mustExec(`DELETE FROM portal_account WHERE id = 1`)
	for _, table := range []string{"portal_login_throttle", "portal_known_network"} {
		var n int
		if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM "+table).Scan(&n); err != nil || n != 0 {
			t.Errorf("%s after the account was deleted: n=%d err=%v", table, n, err)
		}
	}
}

// 000007: one unconfirmed change of address per account, found by the hash
// of its mailed token, gone with the account.
func TestMigration000007_EmailChangeTable(t *testing.T) {
	db := openMigratedSQLite(t)
	ctx := t.Context()
	mustExec := func(q string, args ...any) {
		t.Helper()
		if _, err := db.ExecContext(ctx, db.Rebind(q), args...); err != nil {
			t.Fatalf("exec %q: %v", q, err)
		}
	}
	for _, email := range []string{"a@example.com", "b@example.com"} {
		mustExec(`INSERT INTO portal_account (email, email_verified, password_hash, status, created_at, updated_at)
		          VALUES (?, 1, 'x', 'active', '2026-12-23 00:00:00', '2026-12-23 00:00:00')`, email)
	}
	mustExec(`INSERT INTO portal_email_change (account_id, new_email, token_hash, expires_at, created_at)
	          VALUES (1, 'new@example.com', 'h1', '2026-12-23 01:00:00', '2026-12-23 00:00:00')`)
	if _, err := db.ExecContext(ctx, `INSERT INTO portal_email_change (account_id, new_email, token_hash, expires_at, created_at)
	          VALUES (1, 'other@example.com', 'h2', '2026-12-23 01:00:00', '2026-12-23 00:00:00')`); err == nil {
		t.Fatal("a second pending change for one account must violate the primary key")
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO portal_email_change (account_id, new_email, token_hash, expires_at, created_at)
	          VALUES (2, 'other@example.com', 'h1', '2026-12-23 01:00:00', '2026-12-23 00:00:00')`); err == nil {
		t.Fatal("two requests with one token hash must violate UNIQUE")
	}
	mustExec(`DELETE FROM portal_account WHERE id = 1`)
	var n int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM portal_email_change`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("after the account was deleted: n=%d err=%v", n, err)
	}
}

// 000008: the networks an account's game logins are approved for, and the
// logins that wait for approval. One row per (account, network) in each; a
// mailed token names one request; both go with the account.
func TestMigration000008_GameLoginApprovalTables(t *testing.T) {
	db := openMigratedSQLite(t)
	ctx := t.Context()
	mustExec := func(q string, args ...any) {
		t.Helper()
		if _, err := db.ExecContext(ctx, db.Rebind(q), args...); err != nil {
			t.Fatalf("exec %q: %v", q, err)
		}
	}
	mustFail := func(why, q string) {
		t.Helper()
		if _, err := db.ExecContext(ctx, q); err == nil {
			t.Fatal(why)
		}
	}
	for _, email := range []string{"a@example.com", "b@example.com"} {
		mustExec(`INSERT INTO portal_account (email, email_verified, password_hash, status, created_at, updated_at)
		          VALUES (?, 1, 'x', 'active', '2026-12-23 00:00:00', '2026-12-23 00:00:00')`, email)
	}
	const trust = `INSERT INTO portal_trusted_network (account_id, network, approved_at, approved_via, last_used_at) VALUES `
	mustExec(trust + `(1, '203.0.113.0/24', '2026-12-23 00:00:00', 'dashboard', '2026-12-23 00:00:00')`)
	mustExec(trust + `(2, '203.0.113.0/24', '2026-12-23 00:00:00', 'email', '2026-12-23 00:00:00')`)
	mustFail("one network approved twice for one account must violate the primary key",
		trust+`(1, '203.0.113.0/24', '2026-12-23 00:00:00', 'email', '2026-12-23 00:00:00')`)

	const wait = `INSERT INTO portal_login_approval (account_id, network, address, character_name, token_hash, created_at, last_attempt_at, expires_at) VALUES `
	const times = `'2026-12-23 00:00:00', '2026-12-23 00:00:00', '2026-12-23 01:00:00')`
	// No link mailed yet: token_hash is NULL, and any number of rows may be.
	mustExec(wait + `(1, '198.51.100.0/24', '198.51.100.7', 'zezima', NULL, ` + times)
	mustExec(wait + `(2, '198.51.100.0/24', '198.51.100.7', 'durial', NULL, ` + times)
	mustExec(wait + `(1, '192.0.2.0/24', '192.0.2.1', 'zezima', 'h1', ` + times)
	mustFail("two requests of one account for one network must violate the primary key",
		wait+`(1, '198.51.100.0/24', '198.51.100.9', 'zezima', NULL, `+times)
	mustFail("two requests with one token hash must violate UNIQUE",
		wait+`(2, '192.0.2.0/24', '192.0.2.1', 'durial', 'h1', `+times)

	mustExec(`DELETE FROM portal_account WHERE id = 1`)
	for table, want := range map[string]int{"portal_trusted_network": 1, "portal_login_approval": 1} {
		var n int
		if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM `+table).Scan(&n); err != nil || n != want {
			t.Fatalf("%s after the account was deleted: n=%d err=%v, want %d", table, n, err, want)
		}
	}
}

// 000009: when a website session was last used. A session from before the
// migration has none.
func TestMigration000009_SessionLastUsed(t *testing.T) {
	db := openMigratedSQLite(t)
	ctx := t.Context()
	for _, q := range []string{
		`INSERT INTO portal_account (email, email_verified, password_hash, status, created_at, updated_at)
		 VALUES ('a@example.com', 1, 'x', 'active', '2026-12-25 00:00:00', '2026-12-25 00:00:00')`,
		`INSERT INTO portal_session (token_hash, account_id, created_at, expires_at)
		 VALUES ('before', 1, '2026-12-25 00:00:00', '2027-01-01 00:00:00')`,
		`INSERT INTO portal_session (token_hash, account_id, created_at, expires_at, last_used_at)
		 VALUES ('after', 1, '2026-12-25 00:00:00', '2027-01-01 00:00:00', '2026-12-25 01:00:00')`,
	} {
		if _, err := db.ExecContext(ctx, q); err != nil {
			t.Fatalf("exec %q: %v", q, err)
		}
	}
	var n int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM portal_session WHERE last_used_at IS NULL`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("sessions without a last use: n=%d err=%v, want 1", n, err)
	}
}

func TestMigration000003_PortalTables(t *testing.T) {
	db := openMigratedSQLite(t)
	ctx := t.Context()

	for _, table := range []string{
		"portal_account", "portal_identity", "portal_character",
		"portal_group", "portal_group_member", "portal_session",
		"portal_token", "portal_audit_log",
	} {
		if _, err := db.ExecContext(ctx, "SELECT * FROM "+table+" WHERE 1=0"); err != nil {
			t.Errorf("table %s missing: %v", table, err)
		}
	}

	// Seeded groups.
	var n int
	err := db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM portal_group WHERE name IN ('manually_approved', 'admin')`).Scan(&n)
	if err != nil || n != 2 {
		t.Fatalf("seeded groups: n=%d err=%v", n, err)
	}

	// One third-party identity can vouch for at most one portal account.
	mustExec := func(q string, args ...any) {
		t.Helper()
		if _, err := db.ExecContext(ctx, db.Rebind(q), args...); err != nil {
			t.Fatalf("exec %q: %v", q, err)
		}
	}
	mustExec(`INSERT INTO portal_account (email, email_verified, password_hash, status, created_at, updated_at)
	          VALUES ('a@example.com', 1, 'x', 'active', '2026-07-19 00:00:00', '2026-07-19 00:00:00')`)
	mustExec(`INSERT INTO portal_account (email, email_verified, password_hash, status, created_at, updated_at)
	          VALUES ('b@example.com', 1, 'x', 'active', '2026-07-19 00:00:00', '2026-07-19 00:00:00')`)
	mustExec(`INSERT INTO portal_identity (account_id, provider, provider_user_id, provider_username, linked_at)
	          VALUES (1, 'discord', 'D1', 'alice', '2026-07-19 00:00:00')`)
	if _, err := db.ExecContext(ctx, db.Rebind(
		`INSERT INTO portal_identity (account_id, provider, provider_user_id, provider_username, linked_at)
		 VALUES (?, 'discord', 'D1', 'mallory', '2026-07-19 00:00:00')`), 2); err == nil {
		t.Fatal("duplicate (provider, provider_user_id) must violate UNIQUE")
	}
}

// 000010: a request to delete an account goes with the account; what the
// account leaves behind (the hash of an identity, the mark on a character's
// row) does not.
func TestMigration000010_AccountDeletion(t *testing.T) {
	db := openMigratedSQLite(t)
	ctx := t.Context()
	for _, q := range []string{
		`INSERT INTO portal_account (email, email_verified, password_hash, status, created_at, updated_at)
		 VALUES ('a@example.com', 1, 'x', 'active', '2026-12-27 00:00:00', '2026-12-27 00:00:00')`,
		`INSERT INTO portal_account_deletion (account_id, requested_at, due_at) VALUES (1, '2026-12-27 00:00:00', '2027-01-26 00:00:00')`,
		`INSERT INTO portal_burned_identity (provider, user_hash, burned_at) VALUES ('discord', 'h', '2026-12-27 00:00:00')`,
		`INSERT INTO account (username, password) VALUES ('zezima', 'x')`,
		`UPDATE account SET deleted_at = '2026-12-27 00:00:00' WHERE username = 'zezima'`,
	} {
		if _, err := db.ExecContext(ctx, q); err != nil {
			t.Fatalf("exec %q: %v", q, err)
		}
	}
	for _, q := range []string{
		`INSERT INTO portal_account_deletion (account_id, requested_at, due_at) VALUES (1, '2026-12-27 00:00:00', '2027-01-26 00:00:00')`,
		`INSERT INTO portal_account_deletion (account_id, requested_at, due_at) VALUES (999, '2026-12-27 00:00:00', '2027-01-26 00:00:00')`,
		`INSERT INTO portal_burned_identity (provider, user_hash, burned_at) VALUES ('discord', 'h', '2026-12-27 00:00:00')`,
	} {
		if _, err := db.ExecContext(ctx, q); err == nil {
			t.Errorf("accepted: %s", q)
		}
	}
	if _, err := db.ExecContext(ctx, `DELETE FROM portal_account WHERE id = 1`); err != nil {
		t.Fatal(err)
	}
	for table, want := range map[string]int{"portal_account_deletion": 0, "portal_burned_identity": 1, "account": 1} {
		var n int
		if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM "+table).Scan(&n); err != nil || n != want {
			t.Errorf("%s after the account was deleted: n=%d err=%v, want %d", table, n, err, want)
		}
	}
}

func TestHasTable(t *testing.T) {
	hasTable(t, openMigratedSQLite(t))
}

func hasTable(t *testing.T, db *gamedb.DB) {
	t.Helper()
	for name, want := range map[string]bool{"portal_account": true, "no_such_table": false, "": false} {
		if got, err := db.HasTable(t.Context(), name); got != want || err != nil {
			t.Errorf("HasTable(%q) = %v, %v; want %v", name, got, err, want)
		}
	}
}
