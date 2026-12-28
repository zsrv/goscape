package gamedb_test

import (
	"fmt"
	"os"
	"testing"
	"uuid"

	"github.com/zsrv/goscape/pkg/gamedb"
)

// 000015: every character has a public id, given by the database: those that
// were there before the column, and those made since by whoever makes them.
func TestMigration000015_PublicCharacterID(t *testing.T) {
	publicCharacterID(t, openMigratedSQLite(t), "sqlite", `DROP TRIGGER account_public_id`)
}

func publicCharacterID(t *testing.T, db *gamedb.DB, dialect string, undo ...string) {
	t.Helper()
	ctx := t.Context()
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := db.ExecContext(ctx, db.Rebind(q), args...); err != nil {
			t.Fatalf("exec %q: %v", q, err)
		}
	}
	// Back to the schema before it, with characters in it, and up again.
	for _, q := range append(undo, `DROP INDEX idx_account_public_id`, `ALTER TABLE account DROP COLUMN public_id`) {
		exec(q)
	}
	const before, after = 300, 300
	for i := range before {
		exec(`INSERT INTO account (username, password) VALUES (?, 'x')`, fmt.Sprintf("old%d", i))
	}
	up, err := os.ReadFile("migrations/" + dialect + "/000015_public_character_id.up.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, string(up)); err != nil {
		t.Fatalf("000015: %v", err)
	}
	for i := range after {
		exec(`INSERT INTO account (username, password) VALUES (?, 'x')`, fmt.Sprintf("new%d", i))
	}

	rows, err := db.QueryContext(ctx, `SELECT username, public_id FROM account`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	ids := map[string]string{}
	variants := map[byte]bool{}
	for rows.Next() {
		var name, id string
		if err := rows.Scan(&name, &id); err != nil {
			t.Fatal(err)
		}
		u, err := uuid.Parse(id)
		if err != nil || u.String() != id {
			t.Fatalf("%s: %q is not a UUID in lower case", name, id)
		}
		// Version 4: random but for these two digits.
		if id[14] != '4' || (id[19] != '8' && id[19] != '9' && id[19] != 'a' && id[19] != 'b') {
			t.Errorf("%s: %q is not a random UUID", name, id)
		}
		variants[id[19]] = true
		if other, taken := ids[id]; taken {
			t.Errorf("%s and %s share the id %s", name, other, id)
		}
		ids[id] = name
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if len(ids) != before+after || len(variants) != 4 {
		t.Errorf("%d ids with %d variants, want %d with 4", len(ids), len(variants), before+after)
	}

	// Nobody is given an id that is somebody's.
	for id := range ids {
		if _, err := db.ExecContext(ctx, db.Rebind(`INSERT INTO account (username, password, public_id) VALUES ('twin', 'x', ?)`), id); err == nil {
			t.Error("two characters with one public id")
		}
		break
	}
}
