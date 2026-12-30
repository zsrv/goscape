package feed_test

import (
	"database/sql"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/zsrv/goscape/pkg/feed"
	"github.com/zsrv/goscape/pkg/gamedb"
	"github.com/zsrv/goscape/pkg/gamedb/gamedbtest"
)

var clock = time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)

// testDB opens an empty central database: SQLite in memory, or a PostgreSQL
// schema of its own where GOSCAPE_TEST_POSTGRES_DSN names a server.
func testDB(t *testing.T) *gamedb.DB {
	t.Helper()
	log := slog.New(slog.DiscardHandler)
	if dsn := os.Getenv("GOSCAPE_TEST_POSTGRES_DSN"); dsn != "" {
		return gamedbtest.OpenTestSchema(t, dsn, t.Name(), log)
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
	return db
}

// world is a feed with players, at a time of the test's choosing.
type world struct {
	*testing.T
	db  *gamedb.DB
	now time.Time
	ids map[string]int64
	n   int
}

// newWorld has a feed that is being served and the named players.
func newWorld(t *testing.T, players ...string) *world {
	w := &world{T: t, db: testDB(t), now: clock, ids: map[string]int64{}}
	w.ok(feed.Serving(t.Context(), w.db, w.now))
	for _, name := range players {
		var id int64
		w.ok(w.db.QueryRowContext(t.Context(), w.db.Rebind(`INSERT INTO account (username, password) VALUES (?, 'x') RETURNING id`), name).Scan(&id))
		w.ids[name] = id
	}
	return w
}

func (w *world) ok(err error) {
	w.Helper()
	if err != nil {
		w.Fatal(err)
	}
}

func (w *world) exec(q string, args ...any) {
	w.Helper()
	_, err := w.db.ExecContext(w.Context(), w.db.Rebind(q), args...)
	w.ok(err)
}

func (w *world) tx(do func(tx *sql.Tx) error) {
	w.Helper()
	tx, err := w.db.BeginTx(w.Context(), nil)
	w.ok(err)
	defer tx.Rollback()
	w.ok(do(tx))
	w.ok(tx.Commit())
}

func (w *world) report(name string, level int) feed.Report {
	w.n++
	return feed.Report{ID: "r" + strconv.Itoa(w.n), AccountID: w.ids[name], At: w.now,
		LevelUp: feed.LevelUp{Profile: "main", Skill: "attack", Level: level, PreviousLevel: level - 1, TotalLevel: 100 + level}}
}

func (w *world) publish(reports ...feed.Report) {
	w.Helper()
	w.ok(feed.Publish(w.Context(), w.db, w.now, reports))
}

func (w *world) read(after int64, f feed.Filter, limit int) feed.Page {
	w.Helper()
	p, err := feed.Read(w.Context(), w.db, w.now, after, f, limit)
	w.ok(err)
	return p
}

// says is a page in short: "name level" for a level, "gone" for a deletion.
func says(p feed.Page) string {
	var out []string
	for _, e := range p.Events {
		if e.Type == feed.TypePlayerDeleted {
			out = append(out, "gone")
			continue
		}
		if e.Type == feed.TypePlayerRenamed {
			out = append(out, "now "+*e.Player.Name)
			continue
		}
		out = append(out, fmt.Sprintf("%s %d", *e.Player.Name, e.LevelUp.Level))
	}
	return strings.Join(out, ", ")
}

func (w *world) want(p feed.Page, want string) {
	w.Helper()
	if got := says(p); got != want {
		w.Errorf("the feed says %q, want %q", got, want)
	}
}

func TestPublishAndRead(t *testing.T) {
	w := newWorld(t, "zezima", "some_one")
	at := clock.Add(-3 * time.Second)
	first := w.report("zezima", 50)
	first.At = at.In(time.FixedZone("", 3600))
	w.publish(first, w.report("some_one", 15))
	w.publish(w.report("zezima", 51))

	p := w.read(0, feed.Filter{}, 10)
	w.want(p, "Zezima 50, Some One 15, Zezima 51")
	if p.More || p.Next != 3 {
		t.Errorf("next %d, more %v", p.Next, p.More)
	}
	var publicID string
	w.ok(w.db.QueryRowContext(t.Context(), `SELECT public_id FROM account WHERE username = 'zezima'`).Scan(&publicID))
	got, err := json.Marshal(p.Events[0])
	w.ok(err)
	want := `{"id":"1","type":"LevelUp","time":"2026-12-28T11:59:57Z","player":{"id":"` + publicID + `","name":"Zezima"},` +
		`"levelUp":{"profile":"main","skill":"attack","level":50,"previousLevel":49,"totalLevel":150}}`
	if string(got) != want {
		t.Errorf("event\n got %s\nwant %s", got, want)
	}

	// In parts, by type and by player.
	p = w.read(0, feed.Filter{}, 2)
	w.want(p, "Zezima 50, Some One 15")
	if !p.More || p.Next != 2 {
		t.Errorf("first part: next %d, more %v", p.Next, p.More)
	}
	p = w.read(p.Next, feed.Filter{}, 2)
	w.want(p, "Zezima 51")
	if p.More || p.Next != 3 {
		t.Errorf("last part: next %d, more %v", p.Next, p.More)
	}
	w.want(w.read(0, feed.Filter{Players: []string{publicID}}, 10), "Zezima 50, Zezima 51")
	w.want(w.read(0, feed.Filter{Types: []string{feed.TypeLevelUp}}, 10), "Zezima 50, Some One 15, Zezima 51")
	// A filter means the same in the database and beside it.
	for _, f := range []feed.Filter{{}, {Players: []string{publicID}}, {Players: []string{"x"}}, {Types: []string{feed.TypeLevelUp}}, {Types: []string{feed.TypePlayerDeleted}, Players: []string{publicID}}} {
		var want []feed.Event
		for _, e := range w.read(0, feed.Filter{}, 10).Events {
			if f.Match(e) {
				want = append(want, e)
			}
		}
		if got := w.read(0, f, 10).Events; len(got) != len(want) || len(got) > 0 && got[0].Seq != want[0].Seq {
			t.Errorf("%+v: %d events, want %d", f, len(got), len(want))
		}
	}
	// Nothing that was asked for, and yet it has got further.
	p = w.read(1, feed.Filter{Types: []string{feed.TypePlayerDeleted}, Players: []string{publicID, "x"}}, 10)
	if len(p.Events) != 0 || p.Next != 3 || p.More {
		t.Errorf("nothing found: %+v", p)
	}
	// A page that is just full and has nothing after it.
	if p = w.read(1, feed.Filter{}, 2); p.More || p.Next != 3 {
		t.Errorf("full last part: next %d, more %v", p.Next, p.More)
	}
	if _, err := feed.Read(t.Context(), w.db, w.now, 4, feed.Filter{}, 10); !errors.Is(err, feed.ErrAhead) {
		t.Errorf("a place not reached yet: %v", err)
	}
}

// A report that arrives twice is one event.
func TestPublishAgain(t *testing.T) {
	w := newWorld(t, "zezima")
	r := w.report("zezima", 50)
	w.publish(r)
	w.publish(r, w.report("zezima", 51))
	w.want(w.read(0, feed.Filter{}, 10), "Zezima 50, Zezima 51")
	// Whoever has read it does not get it once more under another number.
	w.want(w.read(1, feed.Filter{}, 10), "Zezima 51")
}

// Events are in the order in which they were written down, which is not
// always that in which they happened: a world may be late with its reports.
func TestReportedLate(t *testing.T) {
	w := newWorld(t, "zezima", "other")
	late := w.report("other", 60)
	late.At = w.now.Add(-time.Minute)
	w.publish(w.report("zezima", 50), late)
	p := w.read(0, feed.Filter{}, 1)
	w.want(p, "Zezima 50")
	w.want(w.read(p.Next, feed.Filter{}, 1), "Other 60")
}

// Nothing is written down unless a feed is served, and none is missed while
// it is restarted.
func TestOnlyForAFeed(t *testing.T) {
	w := newWorld(t, "zezima")
	w.exec(`UPDATE feed_state SET served_at = NULL`)
	served := func(want bool) {
		t.Helper()
		if got, err := feed.Served(t.Context(), w.db, w.now); err != nil || got != want {
			t.Errorf("served: %v (%v), want %v", got, err, want)
		}
	}
	served(false)
	w.publish(w.report("zezima", 50))
	w.ok(feed.Serving(t.Context(), w.db, w.now))
	served(true)
	w.now = w.now.Add(feed.Keep - time.Minute)
	served(true)
	w.publish(w.report("zezima", 51))
	w.now = w.now.Add(2 * time.Minute)
	served(false)
	w.publish(w.report("zezima", 52))
	w.want(w.read(0, feed.Filter{}, 10), "Zezima 51")
}

// Who is not on the hiscores is not in the feed either, and leaves no trace
// there: a number that is missing would be one.
func TestWhoIsLeftOut(t *testing.T) {
	w := newWorld(t, "plain", "helper", "admin", "banned", "was_banned", "hidden", "deleted", "beginner")
	w.exec(`UPDATE account SET staff_mod_level = 1 WHERE username = 'helper'`)
	w.exec(`UPDATE account SET staff_mod_level = 2 WHERE username = 'admin'`)
	w.exec(`UPDATE account SET banned_until = ? WHERE username = 'banned'`, clock.Add(time.Hour))
	w.exec(`UPDATE account SET banned_until = ? WHERE username = 'was_banned'`, clock.Add(-time.Hour))
	w.exec(`UPDATE account SET feed_hidden = 1 WHERE username = 'hidden'`)
	w.exec(`UPDATE account SET deleted_at = ? WHERE username = 'deleted'`, clock)
	w.ids["nobody"] = 1 << 40
	for _, name := range []string{"admin", "banned", "hidden", "deleted", "nobody"} {
		w.publish(w.report(name, 50))
	}
	w.publish(w.report("beginner", feed.MinLevel-1))
	w.publish(w.report("plain", 50), w.report("admin", 50), w.report("was_banned", 50), w.report("beginner", 14), w.report("helper", feed.MinLevel))
	p := w.read(0, feed.Filter{}, 10)
	w.want(p, "Plain 50, Was Banned 50, Helper 15")
	if p.Next != 3 {
		t.Errorf("the numbers go up to %d, want 3", p.Next)
	}
}

// What is in the feed already goes by the same rule each time it is read, and
// so does the name.
func TestReadGoesByTheRuleToo(t *testing.T) {
	for column, value := range map[string]any{"staff_mod_level": 2, "banned_until": clock.Add(time.Hour), "feed_hidden": 1, "deleted_at": clock} {
		t.Run(column, func(t *testing.T) {
			w := newWorld(t, "zezima", "other")
			w.publish(w.report("zezima", 50), w.report("other", 50))
			w.exec(`UPDATE account SET `+column+` = ? WHERE username = 'zezima'`, value)
			w.want(w.read(0, feed.Filter{}, 10), "Other 50")
		})
	}
	w := newWorld(t, "zezima")
	w.publish(w.report("zezima", 50))
	w.exec(`UPDATE account SET username = 'new_name' WHERE username = 'zezima'`)
	w.want(w.read(0, feed.Filter{}, 10), "New Name 50")
}

func TestHide(t *testing.T) {
	w := newWorld(t, "zezima", "other")
	hide := func(on bool) {
		t.Helper()
		w.tx(func(tx *sql.Tx) error { return feed.Hide(t.Context(), w.db, tx, w.ids["zezima"], on) })
	}
	w.publish(w.report("zezima", 50), w.report("other", 50))
	hide(true)
	w.publish(w.report("zezima", 51))
	w.want(w.read(0, feed.Filter{}, 10), "Other 50")
	hide(false)
	// What there was before stays out.
	w.want(w.read(0, feed.Filter{}, 10), "Other 50")
	w.publish(w.report("zezima", 52))
	w.want(w.read(0, feed.Filter{}, 10), "Other 50, Zezima 52")
}

// A week later an event is gone, and whoever was further back is told.
// That a player has another name is told, and what was told before is told by
// the new name from then on.
func TestRenamed(t *testing.T) {
	w := newWorld(t, "zezima", "some_one", "hidden", "banned", "staff")
	w.exec(`UPDATE account SET feed_hidden = 1 WHERE username = 'hidden'`)
	w.exec(`UPDATE account SET banned_until = ? WHERE username = 'banned'`, w.now.Add(time.Hour))
	w.exec(`UPDATE account SET staff_mod_level = 2 WHERE username = 'staff'`)
	w.publish(w.report("zezima", 50))
	rename := func(name, to string) {
		w.Helper()
		w.tx(func(tx *sql.Tx) error {
			if err := feed.Renamed(t.Context(), w.db, tx, w.ids[name], w.now); err != nil {
				return err
			}
			_, err := tx.ExecContext(t.Context(), w.db.Rebind(`UPDATE account SET username = ? WHERE id = ?`), to, w.ids[name])
			return err
		})
	}
	rename("hidden", "h2")
	rename("banned", "b2")
	rename("staff", "s2")
	rename("zezima", "bob_the_2nd")
	w.publish(w.report("some_one", 20))
	p := w.read(0, feed.Filter{}, 10)
	w.want(p, "Bob The 2nd 50, now Bob The 2nd, Some One 20")
	if e := p.Events[1]; e.Seq != 2 || p.Events[2].Seq != 3 || e.LevelUp != nil || !e.Time.Equal(w.now) || e.Player.ID != p.Events[0].Player.ID {
		t.Errorf("%+v", p.Events) // no number is missing, which would tell of the others
	}
	w.want(w.read(0, feed.Filter{Types: []string{feed.TypePlayerRenamed}}, 10), "now Bob The 2nd")
	// It goes by the rule when it is read, too.
	w.exec(`UPDATE account SET feed_hidden = 1 WHERE username = 'bob_the_2nd'`)
	w.want(w.read(0, feed.Filter{}, 10), "Some One 20")

	w.exec(`UPDATE feed_state SET served_at = NULL`)
	rename("some_one", "sum1")
	w.want(w.read(0, feed.Filter{}, 10), "Sum1 20")
}

func TestTidyDropsOldEvents(t *testing.T) {
	w := newWorld(t, "zezima")
	tidy := func() { t.Helper(); w.ok(feed.Tidy(t.Context(), w.db, w.now)) }
	w.publish(w.report("zezima", 50), w.report("zezima", 51))
	w.now = w.now.Add(time.Hour)
	w.publish(w.report("zezima", 52))
	w.now = clock.Add(feed.Keep - time.Second)
	tidy()
	w.want(w.read(0, feed.Filter{}, 10), "Zezima 50, Zezima 51, Zezima 52")
	w.now = clock.Add(feed.Keep)
	tidy()
	tidy()
	for _, after := range []int64{0, 1} {
		if _, err := feed.Read(t.Context(), w.db, w.now, after, feed.Filter{}, 10); !errors.Is(err, feed.ErrGone) {
			t.Errorf("from %d: %v, want ErrGone", after, err)
		}
	}
	w.want(w.read(2, feed.Filter{}, 10), "Zezima 52")
	w.want(w.read(feed.FromStart, feed.Filter{}, 10), "Zezima 52")
	if last, err := feed.Last(t.Context(), w.db); err != nil || last != 3 {
		t.Errorf("last: %d (%v)", last, err)
	}
	// All of it, and the numbers still go on.
	w.now = w.now.Add(feed.Keep)
	tidy()
	w.ok(feed.Serving(t.Context(), w.db, w.now))
	w.publish(w.report("zezima", 53))
	if p := w.read(3, feed.Filter{}, 10); says(p) != "Zezima 53" || p.Next != 4 {
		t.Errorf("after it was empty: %q, next %d", says(p), p.Next)
	}
}

// Of a character that is deleted nothing stays but the word that it is, which
// comes at a time of its own and without the name.
func TestDeleted(t *testing.T) {
	names := make([]string, 40)
	for i := range names {
		names[i] = fmt.Sprintf("char_%d", i)
	}
	w := newWorld(t, append(names, "other")...)
	w.publish(w.report("char_0", 50), w.report("other", 50))
	w.tx(func(tx *sql.Tx) error {
		for _, name := range names {
			if err := feed.Deleted(t.Context(), w.db, tx, w.ids[name], w.now); err != nil {
				return err
			}
		}
		return nil
	})
	// It is not only that they are no longer shown.
	var kept int
	w.ok(w.db.QueryRowContext(t.Context(), `SELECT COUNT(*) FROM feed_event`).Scan(&kept))
	if kept != 1 {
		t.Errorf("%d events are kept, want the other player's alone", kept)
	}
	w.exec(`UPDATE account SET deleted_at = ? WHERE username <> 'other'`, clock)
	w.want(w.read(0, feed.Filter{}, 10), "Other 50")

	told := map[string]time.Time{}
	perHour := map[time.Time]int{}
	next := int64(2)
	for range 73 {
		w.ok(feed.Tidy(t.Context(), w.db, w.now))
		p := w.read(next, feed.Filter{}, 100)
		next = p.Next
		for _, e := range p.Events {
			if e.Type != feed.TypePlayerDeleted || e.Player.Name != nil || e.LevelUp != nil || !e.Time.Equal(w.now) {
				t.Errorf("at %v: %+v", w.now, e)
			}
			if _, ok := told[e.Player.ID]; ok {
				t.Errorf("%s was announced twice", e.Player.ID)
			}
			told[e.Player.ID] = w.now
			perHour[w.now]++
		}
		w.now = w.now.Add(time.Hour)
	}
	if len(told) != len(names) {
		t.Errorf("%d announced, want %d", len(told), len(names))
	}
	// Forty over 72 hours; all in a handful of them would be no accident.
	if len(perHour) < 15 {
		t.Errorf("they were announced within %d different hours", len(perHour))
	}
	for id := range told {
		got, err := json.Marshal(w.read(0, feed.Filter{Players: []string{id}}, 1).Events[0])
		w.ok(err)
		if want := fmt.Sprintf(`"player":{"id":"%s","name":null},"levelUp":null}`, id); !strings.HasSuffix(string(got), want) {
			t.Errorf("event %s, want it to end in %s", got, want)
		}
		break
	}
}

// Nobody who reads up to some number can have missed an event before it, with
// several login services writing at once.
func TestNumbersComeInOrder(t *testing.T) {
	w := newWorld(t, "zezima")
	const writers, each = 8, 25
	var wg sync.WaitGroup
	errs := make(chan error, writers*each)
	for i := range writers {
		wg.Go(func() {
			for j := range each {
				r := feed.Report{ID: fmt.Sprintf("%d-%d", i, j), AccountID: w.ids["zezima"], At: clock, LevelUp: feed.LevelUp{Level: 20 + j}}
				errs <- feed.Publish(t.Context(), w.db, clock, []feed.Report{r})
			}
		})
	}
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	var seen []int64
	for after, over := int64(0), false; ; {
		select {
		case <-done:
			over = true
		default:
		}
		p := w.read(after, feed.Filter{}, 1000)
		for _, e := range p.Events {
			seen = append(seen, e.Seq)
		}
		after = p.Next
		if over {
			break
		}
	}
	close(errs)
	for err := range errs {
		w.ok(err)
	}
	if len(seen) != writers*each || !slices.IsSorted(seen) || seen[len(seen)-1] != writers*each {
		t.Errorf("saw %d events of %d: %v", len(seen), writers*each, seen)
	}
}

// One process at a time sends to webhooks.
func TestTake(t *testing.T) {
	w := newWorld(t)
	take := func(me string, want bool) {
		t.Helper()
		got, err := feed.Take(t.Context(), w.db, me, w.now, w.now.Add(30*time.Second))
		if w.ok(err); got != want {
			t.Errorf("%s: %t", me, got)
		}
	}
	sends := func(want bool) {
		t.Helper()
		got, err := feed.Sends(t.Context(), w.db, w.now)
		if w.ok(err); got != want {
			t.Errorf("somebody sends: %t", got)
		}
	}
	sends(false)
	take("a", true)
	sends(true)
	take("b", false)
	w.now = w.now.Add(20 * time.Second)
	take("a", true)
	w.now = w.now.Add(20 * time.Second)
	take("b", false)
	w.now = w.now.Add(10 * time.Second)
	take("b", true)
	take("a", false)

	// Whoever is not it any more has nothing to leave.
	w.ok(feed.Leave(t.Context(), w.db, "a", w.now))
	take("a", false)
	w.ok(feed.Leave(t.Context(), w.db, "b", w.now))
	take("a", true)

	// A restart is no reason to take it for gone, and an hour is.
	w.ok(feed.Leave(t.Context(), w.db, "a", w.now))
	w.now = w.now.Add(59 * time.Minute)
	sends(true)
	w.now = w.now.Add(time.Minute)
	sends(false)
}
