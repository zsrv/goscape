package account

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"path/filepath"
	"testing"
	"time"

	"github.com/zsrv/goscape/pkg/dskit/services"
	"github.com/zsrv/goscape/pkg/gamedb"
	"github.com/zsrv/goscape/pkg/util/testport"
)

func TestAccountModule_StartServeStop(t *testing.T) {
	dir := t.TempDir()
	var dbCfg gamedb.Config
	dbCfg.Backend = gamedb.BackendSQLite
	dbCfg.SQLite.DSN = filepath.Join(dir, "test.db")

	// The database module migrates before dependents start; mirror that.
	db, err := gamedb.Open(dbCfg, slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	// Somebody who is to be told that an API ends: the module sends such mail
	// by itself, from its start on.
	now := time.Now().UTC()
	for _, q := range []string{
		`INSERT INTO portal_account (id, email, email_verified, password_hash, status, created_at, updated_at) VALUES (1, 'lead@example.com', 1, 'x', 'active', ?, ?)`,
		`INSERT INTO developer_team (id, public_id, name, created_at) SELECT 1, 't', 'Team', ? WHERE ? IS NOT NULL`,
		`INSERT INTO developer_member (public_id, team_id, account_id, role, joined_at) SELECT 'm', 1, 1, 'lead', ? WHERE ? IS NOT NULL`,
		`INSERT INTO developer_app (id, public_id, team_id, name, created_at) SELECT 1, 'a', 1, 'App', ? WHERE ? IS NOT NULL`,
		`INSERT INTO developer_grant (app_id, permission, per_minute, granted_at) SELECT 1, 'feed:read', 5, ? WHERE ? IS NOT NULL`,
		`INSERT INTO api_ending (api, version, deprecated_at, ends_at, instead, page) VALUES ('feed', 1, ?, ?, 'x', 'x')`,
	} {
		if _, err := db.ExecContext(t.Context(), q, now, now); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	db.Close()

	cfg := defaultConfig(t)
	cfg.Enable = true
	cfg.HTTPListenPort = testport.Free(t)
	cfg.GRPCListenPort = testport.Free(t)
	cfg.PublicURL = fmt.Sprintf("http://127.0.0.1:%d", cfg.HTTPListenPort)

	mails := make(chan string, 10)
	a, err := New(cfg, dbCfg, slog.New(mailLog(mails)))
	if err != nil {
		t.Fatal(err)
	}
	// StartAndAwaitRunning/StopAndAwaitTerminated are the dskit service
	// helpers; check pkg/dskit/services for the exact names in this port
	// before writing (grep 'func StartAndAwaitRunning').
	if err := services.StartAndAwaitRunning(t.Context(), a); err != nil {
		t.Fatalf("start: %v", err)
	}
	defer func() {
		if err := services.StopAndAwaitTerminated(t.Context(), a); err != nil {
			t.Fatalf("stop: %v", err)
		}
	}()

	select {
	case subject := <-mails:
		if subject != "Event feed API: version 1 has ended" {
			t.Errorf("mail about %q", subject)
		}
	case <-time.After(10 * time.Second):
		t.Error("nobody is told that an API ends")
	}

	// Portal answers.
	client := &http.Client{Timeout: 5 * time.Second}
	resp, err := client.Get(fmt.Sprintf("http://127.0.0.1:%d/healthz", cfg.HTTPListenPort))
	if err != nil {
		t.Fatalf("healthz: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("healthz status = %d", resp.StatusCode)
	}
}

// mailLog is a log that passes on the subjects of the mails in it: without a
// mail server that is where they go.
type mailLog chan string

func (mailLog) Enabled(context.Context, slog.Level) bool { return true }
func (m mailLog) WithAttrs([]slog.Attr) slog.Handler     { return m }
func (m mailLog) WithGroup(string) slog.Handler          { return m }
func (m mailLog) Handle(_ context.Context, r slog.Record) error {
	r.Attrs(func(a slog.Attr) bool {
		if a.Key == "subject" {
			m <- a.Value.String()
		}
		return true
	})
	return nil
}
