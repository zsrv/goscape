package charname_test

import (
	"context"
	"database/sql"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/zsrv/goscape/pkg/charname"
	"github.com/zsrv/goscape/pkg/gamedb"
	"github.com/zsrv/goscape/pkg/gamedb/gamedbtest"
)

var clock = time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)

const hold = 90 * 24 * time.Hour

// world is an empty central database, SQLite in memory, or a PostgreSQL schema
// of its own where GOSCAPE_TEST_POSTGRES_DSN names a server, at a time of the
// test's choosing.
type world struct {
	*testing.T
	db  *gamedb.DB
	now time.Time
}

func newWorld(t *testing.T) *world {
	t.Helper()
	log := slog.New(slog.DiscardHandler)
	if dsn := os.Getenv("GOSCAPE_TEST_POSTGRES_DSN"); dsn != "" {
		return &world{t, gamedbtest.OpenTestSchema(t, dsn, t.Name(), log), clock}
	}
	var cfg gamedb.Config
	cfg.RegisterFlagsAndApplyDefaults(flag.NewFlagSet("", flag.PanicOnError))
	cfg.SQLite.DSN = fmt.Sprintf("file:%s?mode=memory&cache=shared", url.PathEscape(t.Name()))
	db, err := gamedb.Open(cfg, log)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err := db.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	return &world{t, db, clock}
}

func (w *world) exec(q string, args ...any) {
	w.Helper()
	if _, err := w.db.ExecContext(w.Context(), w.db.Rebind(q), args...); err != nil {
		w.Fatal(err)
	}
}

func inTx(ctx context.Context, db *gamedb.DB, do func(tx *sql.Tx) error) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err := do(tx); err != nil {
		return err
	}
	return tx.Commit()
}

// create adds a character, as the portal and the login service do.
func (w *world) create(name string) (id int64, err error) {
	err = inTx(w.Context(), w.db, func(tx *sql.Tx) error {
		if err := tx.QueryRowContext(w.Context(), w.db.Rebind(`INSERT INTO account (username, password) VALUES (?, 'x') RETURNING id`), name).Scan(&id); err != nil {
			return err
		}
		return charname.Created(w.Context(), w.db, tx, id, w.now)
	})
	return id, err
}

func (w *world) new(name string) int64 {
	w.Helper()
	id, err := w.create(name)
	if err != nil {
		w.Fatal(err)
	}
	return id
}

func (w *world) rename(id int64, name string) error {
	return w.renameHeld(id, name, w.now.Add(hold))
}

func (w *world) renameHeld(id int64, name string, until time.Time) error {
	return inTx(w.Context(), w.db, func(tx *sql.Tx) error {
		_, err := charname.Rename(w.Context(), w.db, tx, id, name, w.now, until)
		return err
	})
}

// want checks what a character is called, and its save.
func (w *world) want(id int64, name, save string) {
	w.Helper()
	var gotName, gotSave, public string
	if err := w.db.QueryRowContext(w.Context(), w.db.Rebind(`SELECT a.username, `+charname.SaveName+`, a.public_id FROM account a WHERE a.id = ?`), id).Scan(&gotName, &gotSave, &public); err != nil {
		w.Fatal(err)
	}
	if save == "its id" {
		save = public
	}
	if gotName != name || gotSave != save {
		w.Errorf("it is called %q and its save %q, want %q and %q", gotName, gotSave, name, save)
	}
}

func (w *world) is(err, want error) {
	w.Helper()
	if !errors.Is(err, want) {
		w.Errorf("got %v, want %v", err, want)
	}
}

// find checks whose name it is: "" for nobody's.
func (w *world) find(name string, wantID int64, want string) {
	w.Helper()
	id, now, err := charname.Find(w.Context(), w.db, name, w.now)
	if want == "" {
		w.is(err, charname.ErrNotFound)
		return
	}
	if err != nil || id != wantID || now != want {
		w.Errorf("%s is %d %q %v, want %d %q", name, id, now, err, wantID, want)
	}
}

func TestRename(t *testing.T) {
	w := newWorld(t)
	alice, bob := w.new("alice"), w.new("bob")
	w.want(alice, "alice", "alice")

	w.is(w.rename(alice, "alice"), charname.ErrSame)
	w.is(w.rename(alice, "bob"), charname.ErrTaken)
	w.is(w.rename(12345, "carol"), charname.ErrNotFound)
	w.want(alice, "alice", "alice")
	w.find("carol", 0, "")

	if err := w.rename(alice, "carol"); err != nil {
		t.Fatal(err)
	}
	w.want(alice, "carol", "alice")
	w.find("carol", alice, "carol")
	w.find("alice", alice, "carol")

	// Held for her, whoever wants it.
	w.is(w.rename(bob, "alice"), charname.ErrTaken)
	if _, err := w.create("alice"); !errors.Is(err, charname.ErrTaken) {
		t.Errorf("a new character with a name that is held: %v", err)
	}
	w.want(bob, "bob", "bob")

	// She can have it back, or go on to a third.
	if err := w.rename(alice, "alice"); err != nil {
		t.Fatal(err)
	}
	w.want(alice, "alice", "alice")
	w.find("carol", alice, "alice")
	if err := w.rename(alice, "dave"); err != nil {
		t.Fatal(err)
	}
	w.want(alice, "dave", "alice")

	// When the time is up they are anybody's. Her save goes by its name still,
	// so a new character's has to have another.
	w.now = w.now.Add(hold)
	w.find("alice", 0, "")
	another := w.new("alice")
	w.want(another, "alice", "its id")
	w.find("alice", another, "alice")
	if err := w.rename(bob, "carol"); err != nil {
		t.Fatal(err)
	}
	w.want(bob, "carol", "bob")
	w.want(alice, "dave", "alice")
	// The new one's save keeps its name too, and the old name goes on being
	// nobody's to write to.
	if err := w.rename(another, "erin"); err != nil {
		t.Fatal(err)
	}
	w.want(another, "erin", "its id")
	w.now = w.now.Add(hold)
	w.want(w.new("alice"), "alice", "its id")

	// Two have had this name, one after the other. It is the later one's.
	if err := w.rename(bob, "frank"); err != nil {
		t.Fatal(err)
	}
	w.find("carol", bob, "frank")

	w.exec(`UPDATE account SET deleted_at = ? WHERE id = ?`, w.now, bob)
	w.is(w.rename(bob, "grace"), charname.ErrNotFound)
}

// A name can be taken out of use, for the character that had it too.
func TestBlockedName(t *testing.T) {
	w := newWorld(t)
	alice := w.new("rude")
	if err := w.renameHeld(alice, "alice", time.Time{}); err != nil {
		t.Fatal(err)
	}
	w.now = w.now.AddDate(50, 0, 0)
	w.is(w.rename(alice, "rude"), charname.ErrTaken)
	if _, err := w.create("rude"); !errors.Is(err, charname.ErrTaken) {
		t.Error(err)
	}
	w.want(alice, "alice", "rude")
	w.find("rude", alice, "alice")
}

// The world goes on using the name a character came with.
func TestRename_NotInTheGame(t *testing.T) {
	w := newWorld(t)
	alice := w.new("alice")
	w.exec(`INSERT INTO account_login (account_id, profile, node_id, logged_in) VALUES (?, 'main', 1, 0), (?, 'other', 1, 1)`, alice, alice)
	w.is(w.rename(alice, "carol"), charname.ErrInGame)
	w.want(alice, "alice", "alice")
	w.exec(`UPDATE account_login SET logged_in = 0`)
	if err := w.rename(alice, "carol"); err != nil {
		t.Error(err)
	}

	playing := func(name string) (ok bool) {
		t.Helper()
		if err := inTx(t.Context(), w.db, func(tx *sql.Tx) (err error) {
			ok, err = charname.Playing(t.Context(), w.db, tx, alice, name)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		return ok
	}
	if playing("alice") || !playing("carol") {
		t.Error("she logs in with the name she has, and with no other")
	}
}

// Whoever ignores a character goes on ignoring it.
func TestRename_IgnoreLists(t *testing.T) {
	w := newWorld(t)
	alice, bob, dave := w.new("alice"), w.new("bob"), w.new("dave")
	for _, r := range []struct {
		profile string
		id      int64
		names   string
	}{{"main", bob, "alice carol"}, {"other", bob, "alice"}, {"main", dave, "bob"}, {"other", dave, "carol"}} {
		for _, n := range strings.Fields(r.names) {
			w.exec(`INSERT INTO ignorelist (profile, account_id, value) VALUES (?, ?, ?)`, r.profile, r.id, n)
		}
	}
	if err := w.rename(alice, "carol"); err != nil {
		t.Fatal(err)
	}
	rows, err := w.db.QueryContext(t.Context(), `SELECT profile, account_id, value FROM ignorelist ORDER BY account_id, profile, value`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var got string
	for rows.Next() {
		var profile, value string
		var id int64
		if err := rows.Scan(&profile, &id, &value); err != nil {
			t.Fatal(err)
		}
		got += fmt.Sprintf("%s %s %s, ", map[int64]string{bob: "bob", dave: "dave"}[id], profile, value)
	}
	if want := "bob main carol, bob other carol, dave main bob, dave other carol, "; got != want {
		t.Errorf("%s\nwant %s", got, want)
	}
}

// Things that happen at the same time come out as if they had not: a name is
// never two characters', and nobody is in the game under a name that is not
// theirs. On SQLite one waits for the other anyway; this is for PostgreSQL.
func TestAtOnce(t *testing.T) {
	w := newWorld(t)
	for i := range 30 {
		a, b, c := fmt.Sprintf("a%d", i), fmt.Sprintf("b%d", i), fmt.Sprintf("c%d", i)
		alice, bob := w.new(a), w.new(b)
		login := func() error {
			return inTx(t.Context(), w.db, func(tx *sql.Tx) error {
				ok, err := charname.Playing(t.Context(), w.db, tx, alice, a)
				if err != nil || !ok {
					return errors.Join(err, errRefused)
				}
				_, err = tx.ExecContext(t.Context(), w.db.Rebind(`INSERT INTO account_login (account_id, profile, node_id, logged_in) VALUES (?, 'main', 1, 1)`), alice)
				return err
			})
		}
		var errs [4]error
		var wg sync.WaitGroup
		for n, do := range []func() error{
			login,
			func() error { return w.rename(alice, c) },
			func() error { return w.rename(bob, a) },           // wants the name alice gives up
			func() error { _, err := w.create(c); return err }, // wants the name alice wants
		} {
			wg.Go(func() { errs[n] = do() })
		}
		wg.Wait()
		in, renamed, robbed, created := errs[0] == nil, errs[1] == nil, errs[2] == nil, errs[3] == nil
		if in && renamed || robbed || renamed == created && !in {
			t.Fatalf("round %d: %v", i, errs)
		}
		for n, err := range errs {
			if err != nil && !errors.Is(err, errRefused) && !errors.Is(err, charname.ErrTaken) && !errors.Is(err, charname.ErrInGame) && !gamedb.IsUniqueViolation(err) {
				t.Errorf("round %d, %d: %v", i, n, err)
			}
		}
	}
}

var errRefused = errors.New("refused")
