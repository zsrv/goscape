package account

import (
	"context"
	"fmt"
	"log/slog"
	"maps"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/zsrv/goscape/pkg/apiaccess"
	"github.com/zsrv/goscape/pkg/dskit/services"
	"github.com/zsrv/goscape/pkg/gamedb"
	"github.com/zsrv/goscape/pkg/util/testport"
)

// seedLiveAndExpired writes, to every table that runs out, rows for an
// account that are over at now and rows that are not, and returns the live
// ones: what is left once the others are deleted.
func seedLiveAndExpired(t *testing.T, db *gamedb.DB, cfg Config, now time.Time) map[string]string {
	t.Helper()
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := db.ExecContext(t.Context(), db.Rebind(q), args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	// The database gives the ids, 1 and 2: PostgreSQL takes no others here.
	exec(`INSERT INTO portal_account (email, email_verified, password_hash, status, created_at, updated_at) VALUES ('a@example.com', 1, 'x', 'active', ?, ?)`, now, now)
	exec(`INSERT INTO portal_account (email, email_verified, password_hash, status, created_at, updated_at) VALUES ('b@example.com', 1, 'x', 'active', ?, ?)`, now, now)
	const before, after = -time.Minute, time.Minute

	session := `INSERT INTO portal_session (account_id, token_hash, created_at, expires_at) VALUES (1, ?, ?, ?)`
	exec(session, "live", now.Add(-time.Hour), now.Add(after))
	exec(session, "idle", now.Add(-time.Hour), now.Add(before))
	exec(session, "too old", now.Add(-cfg.Session.AbsoluteTTL+before), now.Add(after))

	token := `INSERT INTO portal_token (account_id, purpose, token_hash, created_at, expires_at, used_at) VALUES (1, 'x', ?, ?, ?, ?)`
	exec(token, "live", now, now.Add(after), nil)
	exec(token, "used, not over", now, now.Add(after), now)
	exec(token, "over", now, now.Add(before), nil)
	exec(token, "used and over", now, now.Add(before), now)

	change := `INSERT INTO portal_email_change (account_id, new_email, token_hash, created_at, expires_at) VALUES (?, 'c@example.com', ?, ?, ?)`
	exec(change, 1, "live", now, now.Add(after))
	exec(change, 2, "over", now, now.Add(before))

	approval := `INSERT INTO portal_login_approval (account_id, network, address, character_name, created_at, last_attempt_at, expires_at) VALUES (1, ?, 'a', 'c', ?, ?, ?)`
	exec(approval, "live", now, now, now.Add(after))
	exec(approval, "over", now, now, now.Add(before))

	throttle := `INSERT INTO portal_login_throttle (account_id, scope, failures, last_failure_at, locked_until) VALUES (1, ?, 9, ?, ?)`
	over := now.Add(-cfg.LoginThrottle.ResetAfter)
	exec(throttle, "recent", over.Add(after), nil)
	exec(throttle, "old", over.Add(before), nil)
	exec(throttle, "old, waited out", over.Add(before), now.Add(before))
	exec(throttle, "old, still waiting", over.Add(before), now.Add(after))

	trust := `INSERT INTO portal_trusted_network (account_id, network, approved_at, approved_via, last_used_at) VALUES (1, ?, ?, 'x', ?)`
	lapsed := now.Add(-cfg.GameLogin.TrustTTL)
	exec(trust, "live", lapsed.Add(before), lapsed.Add(after))
	exec(trust, "lapsed", lapsed.Add(before), lapsed.Add(before))

	audit := `INSERT INTO portal_audit_log (action, created_at) VALUES (?, ?)`
	year := now.Add(-cfg.Retention.AuditLog)
	exec(audit, "in time", year.Add(after))
	exec(audit, "over", year.Add(before))

	// How long ago it was first seen does not matter, only the last login.
	known := `INSERT INTO portal_known_network (account_id, network, first_seen_at, last_seen_at) VALUES (1, ?, ?, ?)`
	unused := now.Add(-cfg.Retention.KnownNetworks)
	exec(known, "in use", unused.Add(before), unused.Add(after))
	exec(known, "unused", unused.Add(before), unused.Add(before))
	mailCode := `INSERT INTO portal_mail_code (account_id, code_hash, expires_at) VALUES (?, ?, ?)`
	exec(mailCode, 1, "live", now.Add(after))
	exec(mailCode, 2, "over", now.Add(before))

	// A used code is kept until what it gave out is over too.
	oidcCode := `INSERT INTO portal_oidc_code (code_hash, account_id, client_id, redirect_uri, scope, nonce, code_challenge, auth_time, expires_at)
		VALUES (?, 1, 'c', 'r', 's', '', '', ?, ?)`
	exec(oidcCode, "over, token not", now, now.Add(-oidcTokenTTL+after))
	exec(oidcCode, "over", now, now.Add(-oidcTokenTTL+before))
	oidcToken := `INSERT INTO portal_oidc_token (token_hash, account_id, client_id, scope, code_hash, expires_at) VALUES (?, 1, 'c', 's', 'x', ?)`
	exec(oidcToken, "live", now.Add(after))
	exec(oidcToken, "over", now.Add(before))

	exec(`INSERT INTO developer_team (public_id, name, created_at) VALUES ('t', 'T', ?)`, now)
	exec(`INSERT INTO developer_app (public_id, team_id, name, created_at) VALUES ('a', 1, 'A', ?)`, now)
	exec(`INSERT INTO developer_client (client_id, app_id, environment) VALUES ('c', 1, 'test')`)
	exec(`INSERT INTO developer_secret (public_id, client_id, slot, secret_hash, hint, created_at) VALUES ('s', 'c', 1, 'h', 'x', ?)`, now)
	appToken := `INSERT INTO developer_token (token_hash, secret_id, scope, expires_at) VALUES (?, 1, 's', ?)`
	exec(appToken, "live", now.Add(after))
	exec(appToken, "over", now.Add(before))
	consent := `INSERT INTO player_consent (client_id, account_id, player_id, scope, granted_at, last_used_at) VALUES ('c', 1, ?, 's', ?, ?)`
	unusedFor := now.Add(-apiaccess.ConsentLapses)
	exec(consent, "in use", unusedFor.Add(before), unusedFor.Add(after))
	exec(consent, "unused", unusedFor.Add(before), unusedFor.Add(before))
	consentCode := `INSERT INTO player_consent_code (code_hash, consent_id, redirect_uri, scope, code_challenge, expires_at) VALUES (?, 1, 'r', 's', '', ?)`
	exec(consentCode, "still known", now.Add(-24*time.Hour+after))
	exec(consentCode, "over", now.Add(-24*time.Hour+before))
	return map[string]string{
		"developer_token":        "live",
		"player_consent":         "in use",
		"player_consent_code":    "still known",
		"portal_mail_code":       "live",
		"portal_oidc_code":       "over, token not",
		"portal_oidc_token":      "live",
		"portal_session":         "live",
		"portal_token":           "live|used, not over",
		"portal_email_change":    "live",
		"portal_login_approval":  "live",
		"portal_login_throttle":  "old, still waiting|recent",
		"portal_trusted_network": "live",
		"portal_audit_log":       "in time",
		"portal_known_network":   "in use",
		"portal_account":         "a@example.com|b@example.com",
	}
}

// rowsLeft reads which of the rows seedLiveAndExpired wrote are there, by the
// column each is told apart by.
func rowsLeft(t *testing.T, db *gamedb.DB) map[string]string {
	t.Helper()
	got := map[string]string{}
	for table, column := range map[string]string{
		"portal_session": "token_hash", "portal_token": "token_hash", "portal_email_change": "token_hash",
		"portal_mail_code": "code_hash", "portal_oidc_code": "code_hash", "portal_oidc_token": "token_hash",
		"portal_login_approval": "network", "portal_login_throttle": "scope", "portal_trusted_network": "network",
		"portal_audit_log": "action", "portal_known_network": "network",
		"portal_account": "email", "developer_token": "token_hash",
		"player_consent": "player_id", "player_consent_code": "code_hash",
	} {
		rows, err := db.QueryContext(t.Context(), `SELECT `+column+` FROM `+table+` ORDER BY `+column)
		if err != nil {
			t.Fatal(err)
		}
		var names []string
		for rows.Next() {
			var name string
			if err := rows.Scan(&name); err != nil {
				t.Fatal(err)
			}
			names = append(names, name)
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		rows.Close()
		got[table] = strings.Join(names, "|")
	}
	return got
}

func TestDeleteExpired(t *testing.T) {
	s := openTestStore(t)
	cfg := defaultConfig(t)
	now := time.Now().UTC()
	want := seedLiveAndExpired(t, s.db, cfg, now)

	// With no end to approved places, the audit log and the known networks,
	// the oldest ones stay.
	forever := cfg
	forever.GameLogin.TrustTTL = 0
	forever.Retention = RetentionConfig{}
	gone, err := s.DeleteExpired(t.Context(), forever, now)
	if err != nil {
		t.Fatal(err)
	}
	for table, both := range map[string]string{
		"portal_trusted_network": "lapsed|live", "portal_audit_log": "in time|over", "portal_known_network": "in use|unused",
	} {
		if left := rowsLeft(t, s.db)[table]; left != both {
			t.Errorf("no end set: left in %s: %s, want %s", table, left, both)
		}
	}
	if want := map[string]int64{"portal_session": 2, "portal_token": 2, "portal_email_change": 1, "portal_login_approval": 1, "portal_login_throttle": 2,
		"portal_mail_code": 1, "portal_oidc_code": 1, "portal_oidc_token": 1, "developer_token": 1, "player_consent": 1, "player_consent_code": 1}; !maps.Equal(gone, want) {
		t.Errorf("reported %v, want %v", gone, want)
	}

	if gone, err = s.DeleteExpired(t.Context(), cfg, now); err != nil || !maps.Equal(gone, map[string]int64{"portal_trusted_network": 1, "portal_audit_log": 1, "portal_known_network": 1}) {
		t.Errorf("second pass: %v %v", gone, err)
	}
	if got := rowsLeft(t, s.db); !maps.Equal(got, want) {
		t.Errorf("left %v, want %v", got, want)
	}
}

// One table that cannot be cleaned is reported and does not keep the rest
// from being.
func TestDeleteExpired_GoesOnAfterAnError(t *testing.T) {
	s := openTestStore(t)
	cfg := defaultConfig(t)
	now := time.Now().UTC()
	want := seedLiveAndExpired(t, s.db, cfg, now)
	if _, err := s.db.ExecContext(t.Context(), `ALTER TABLE portal_token RENAME TO portal_token_away`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DeleteExpired(t.Context(), cfg, now); err == nil {
		t.Error("the missing table is not reported")
	}
	if _, err := s.db.ExecContext(t.Context(), `ALTER TABLE portal_token_away RENAME TO portal_token`); err != nil {
		t.Fatal(err)
	}
	want["portal_token"] = "live|over|used and over|used, not over"
	if got := rowsLeft(t, s.db); !maps.Equal(got, want) {
		t.Errorf("left %v, want %v", got, want)
	}
}

// It keeps going round, and ends with its context.
func TestHousekeeping_Repeats(t *testing.T) {
	s := openTestStore(t)
	cfg := defaultConfig(t)
	ctx, stop := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { housekeeping(ctx, s, cfg, testLogger(t), time.Millisecond); close(done) }()
	id, _ := s.CreateAccount(t.Context(), "a@example.com", "x")
	for i := range 3 {
		if err := s.CreateToken(t.Context(), id, "x", fmt.Sprint(i), -time.Minute); err != nil {
			t.Fatal(err)
		}
		eventually(t, "an expired link is deleted", func() bool {
			return rowsLeft(t, s.db)["portal_token"] == ""
		})
	}
	stop()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("still going after its context ended")
	}
}

// The running module does it.
func TestAccountModule_DeletesExpired(t *testing.T) {
	var dbCfg gamedb.Config
	dbCfg.Backend = gamedb.BackendSQLite
	dbCfg.SQLite.DSN = filepath.Join(t.TempDir(), "test.db")
	db, err := gamedb.Open(dbCfg, slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	cfg := defaultConfig(t)
	cfg.Enable = true
	cfg.HTTPListenPort, cfg.GRPCListenPort = testport.Free(t), testport.Free(t)
	cfg.PublicURL = fmt.Sprintf("http://127.0.0.1:%d", cfg.HTTPListenPort)
	want := seedLiveAndExpired(t, db, cfg, time.Now().UTC())
	a, err := New(cfg, dbCfg, slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	if err := services.StartAndAwaitRunning(t.Context(), a); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the running module deletes what has run out", func() bool {
		return maps.Equal(rowsLeft(t, db), want)
	})
	if err := services.StopAndAwaitTerminated(t.Context(), a); err != nil {
		t.Fatal(err)
	}
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); !ok(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("never: %s", what)
		}
	}
}
