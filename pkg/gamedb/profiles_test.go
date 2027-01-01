package gamedb

import (
	"bytes"
	"log/slog"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestProfiles(t *testing.T) {
	db, err := Open(Config{Backend: BackendSQLite, SQLite: SQLiteConfig{DSN: filepath.Join(t.TempDir(), "p.db")}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err := db.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	said := func(profile string) string {
		var out bytes.Buffer
		db.CheckProfile(t.Context(), slog.New(slog.NewTextHandler(&out, nil)), "hiscore.profile", profile)
		return out.String()
	}
	if got := said("main"); got != "" {
		t.Errorf("in a new database: %s", got)
	}
	for _, q := range []string{
		`INSERT INTO account (id, username, password) VALUES (1, 'a', ''), (2, 'b', '')`,
		`INSERT INTO account_login (account_id, profile) VALUES (1, 'main'), (2, 'main'), (2, 'beta')`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	if got, err := db.Profiles(t.Context()); err != nil || !slices.Equal(got, []string{"beta", "main"}) {
		t.Errorf("Profiles = %q, %v", got, err)
	}
	if got := said("main"); got != "" {
		t.Errorf("a profile that there is: %s", got)
	}
	if got := said("mian"); !strings.Contains(got, `profile=mian played_in="beta, main"`) || !strings.Contains(got, "hiscore.profile") {
		t.Errorf("a misspelled profile: %q", got)
	}
}
