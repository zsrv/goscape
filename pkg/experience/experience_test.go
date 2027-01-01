package experience_test

import (
	"flag"
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/zsrv/goscape/pkg/experience"
	"github.com/zsrv/goscape/pkg/gamedb"
	"github.com/zsrv/goscape/pkg/gamedb/gamedbtest"
)

// clock is half past an hour, the hour number noon.
var (
	clock = time.Date(2026, 12, 28, 12, 30, 0, 0, time.UTC)
	noon  = experience.Hour(clock)
)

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

// world has a history that is being served, and two players, 1 and 2.
type world struct {
	*testing.T
	db    *gamedb.DB
	now   time.Time
	batch int64
}

func newWorld(t *testing.T) *world {
	w := &world{T: t, db: testDB(t), now: clock}
	w.ok(experience.Serving(t.Context(), w.db, w.now))
	for _, name := range []string{"zezima", "other"} {
		w.exec(`INSERT INTO account (username, password) VALUES (?, 'x')`, name)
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

// gain is ten points in a skill, at a time.
func gain(account int64, skill string, at time.Time, total int64) experience.Gain {
	return experience.Gain{AccountID: account, Skill: skill, Hour: experience.Hour(at), Gained: 100, Total: total, Level: int(total / 1000), At: at}
}

func (w *world) record(gains ...experience.Gain) {
	w.Helper()
	w.batch++
	w.ok(experience.Record(w.Context(), w.db, w.now, experience.Report{Source: "world", Batch: w.batch, Profile: "main", Gains: gains}))
}

// read is what Read returns in short: "hour skill gained total level", with
// hours from noon.
func (w *world) read(q experience.Query) string {
	w.Helper()
	if q.AccountID == 0 {
		q.AccountID = 1
	}
	if q.Profile == "" {
		q.Profile = "main"
	}
	if q.To == 0 {
		q.To = noon + 1000
	}
	if q.Limit == 0 {
		q.Limit = 100
	}
	list, more, err := experience.Read(w.Context(), w.db, q)
	w.ok(err)
	var out []string
	for _, i := range list {
		out = append(out, fmt.Sprintf("%d %s %d %d %d", i.Hour-noon, i.Skill, i.Gained, i.Total, i.Level))
	}
	if more {
		out = append(out, "more")
	}
	return strings.Join(out, ", ")
}

func (w *world) want(what string, q experience.Query, want string) {
	w.Helper()
	if got := w.read(q); got != want {
		w.Errorf("%s: %q, want %q", what, got, want)
	}
}

func TestRecord(t *testing.T) {
	w := newWorld(t)
	w.record(gain(1, "mining", clock, 5000), gain(1, "attack", clock, 3000), gain(2, "mining", clock, 9000))
	w.want("one report", experience.Query{}, "0 attack 100 3000 3, 0 mining 100 5000 5")
	later := clock.Add(time.Minute)
	w.record(gain(1, "mining", later, 6000), gain(1, "mining", clock.Add(time.Hour), 7000))
	w.want("what follows is added", experience.Query{}, "0 attack 100 3000 3, 0 mining 200 6000 6, 1 mining 100 7000 7")
	// Another world's report from before comes late: it counts, and does not
	// say what the player has now.
	w.ok(experience.Record(t.Context(), w.db, w.now, experience.Report{Source: "another", Batch: 1, Profile: "main", Gains: []experience.Gain{gain(1, "mining", clock.Add(-time.Minute), 4000)}}))
	w.want("out of order", experience.Query{Skill: "mining", To: noon + 1}, "0 mining 300 6000 6")
	w.want("another profile", experience.Query{Profile: "beta"}, "")
	w.want("another player", experience.Query{AccountID: 2}, "0 mining 100 9000 9")
}

// A report that comes again, because the answer to the first time was lost,
// counts once; so does one that comes after a later one.
func TestRecord_Once(t *testing.T) {
	w := newWorld(t)
	r := experience.Report{Source: "world", Batch: 1, Profile: "main", Gains: []experience.Gain{gain(1, "mining", clock, 5000)}}
	for range 3 {
		w.ok(experience.Record(t.Context(), w.db, w.now, r))
	}
	w.want("three times", experience.Query{}, "0 mining 100 5000 5")
	r.Batch = 2
	w.ok(experience.Record(t.Context(), w.db, w.now, r))
	r.Batch = 1
	w.ok(experience.Record(t.Context(), w.db, w.now, r))
	w.want("the next, and the first again", experience.Query{}, "0 mining 200 5000 5")
	r.Source = "the same world, started again"
	w.ok(experience.Record(t.Context(), w.db, w.now, r))
	w.want("another run", experience.Query{}, "0 mining 300 5000 5")

	// At the same moment.
	var wg sync.WaitGroup
	r.Source = "both at once"
	errs := make(chan error, 8)
	for range cap(errs) {
		wg.Go(func() { errs <- experience.Record(t.Context(), w.db, w.now, r) })
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		w.ok(err)
	}
	w.want("eight at once", experience.Query{}, "0 mining 400 5000 5")
}

func TestRecord_NotOf(t *testing.T) {
	w := newWorld(t)
	w.exec(`UPDATE account SET staff_mod_level = 2 WHERE id = 2`)
	w.record(gain(2, "mining", clock, 5000), gain(1, "mining", clock, 5000), gain(99, "mining", clock, 5000))
	w.want("staff", experience.Query{AccountID: 2}, "")
	w.want("the rest of the report", experience.Query{}, "0 mining 100 5000 5")
	w.exec(`UPDATE account SET deleted_at = ? WHERE id = 1`, w.now.Add(-24*time.Hour))
	w.record(gain(1, "attack", clock, 5000))
	w.want("deleted", experience.Query{Skill: "attack"}, "")
	w.exec(`UPDATE account SET deleted_at = NULL WHERE id = 1`)
	old := clock.Add(-experience.Keep)
	w.record(gain(1, "ranged", old, 1000), gain(1, "ranged", old.Add(time.Hour), 2000))
	w.want("older than a year", experience.Query{Skill: "ranged"}, fmt.Sprintf("%d ranged 100 2000 2", 1-365*24))
}

// Nothing is written down while nobody serves the history.
func TestRecord_OnlyWhileServed(t *testing.T) {
	w := newWorld(t)
	w.now = clock.Add(7*24*time.Hour - time.Second)
	w.record(gain(1, "mining", w.now, 1000))
	w.now = clock.Add(7 * 24 * time.Hour)
	w.record(gain(1, "attack", w.now, 1000))
	w.want("a week later", experience.Query{}, "168 mining 100 1000 1")
	w.ok(experience.Serving(t.Context(), w.db, w.now))
	w.record(gain(1, "attack", w.now, 1000))
	w.want("served again", experience.Query{Skill: "attack"}, "168 attack 100 1000 1")
	w.exec(`UPDATE experience_state SET served_at = NULL`)
	w.record(gain(1, "magic", w.now, 1000))
	w.want("never served", experience.Query{Skill: "magic"}, "")
}

func TestRead_Pages(t *testing.T) {
	w := newWorld(t)
	for h := range 3 {
		at := clock.Add(time.Duration(h) * time.Hour)
		w.record(gain(1, "mining", at, 5000), gain(1, "attack", at, 3000))
	}
	w.want("bounds", experience.Query{From: noon + 1, To: noon + 2}, "1 attack 100 3000 3, 1 mining 100 5000 5")
	w.want("as many as there are", experience.Query{From: noon + 1, To: noon + 2, Limit: 2}, "1 attack 100 3000 3, 1 mining 100 5000 5")
	for _, daily := range []bool{false, true} {
		for _, skill := range []string{"", "mining"} {
			whole := w.read(experience.Query{Daily: daily, Skill: skill, From: noon - 12})
			var pages []string
			var after *experience.Place
			for {
				list, more, err := experience.Read(t.Context(), w.db, experience.Query{AccountID: 1, Profile: "main", Daily: daily, Skill: skill, From: noon - 12, To: noon + 1000, After: after, Limit: 1})
				w.ok(err)
				for _, i := range list {
					pages = append(pages, fmt.Sprintf("%d %s %d %d %d", i.Hour-noon, i.Skill, i.Gained, i.Total, i.Level))
				}
				if !more {
					break
				}
				after = &list[0].Place
			}
			if got := strings.Join(pages, ", "); got != whole || got == "" {
				t.Errorf("daily %v, %q: page by page %q, at once %q", daily, skill, got, whole)
			}
		}
	}
}

// A day is the sum of its hours, and what the player had at its end.
func TestRead_Daily(t *testing.T) {
	w := newWorld(t)
	day := time.Date(2026, 12, 28, 0, 0, 0, 0, time.UTC)
	for _, g := range []struct {
		after time.Duration
		total int64
	}{{0, 1000}, {13 * time.Hour, 9000}, {23*time.Hour + 59*time.Minute, 2000}, {24 * time.Hour, 3000}} {
		w.record(gain(1, "mining", day.Add(g.after), g.total))
	}
	w.record(gain(1, "attack", day.Add(5*time.Hour), 4000))
	from := experience.Hour(day)
	w.want("days", experience.Query{Daily: true, From: from}, "-12 attack 100 4000 4, -12 mining 300 2000 2, 12 mining 100 3000 3")
	w.want("one of them", experience.Query{Daily: true, From: from, To: from + 24, Skill: "mining"}, "-12 mining 300 2000 2")
}

func TestTidy(t *testing.T) {
	w := newWorld(t)
	w.record(gain(1, "mining", clock, 1000), gain(1, "mining", clock.Add(time.Hour), 2000), gain(2, "mining", clock.Add(time.Hour), 2000))
	rows := func(table string) (n int) {
		t.Helper()
		w.ok(w.db.QueryRowContext(t.Context(), `SELECT COUNT(*) FROM `+table).Scan(&n))
		return n
	}
	w.now = clock.Add(7*24*time.Hour - time.Second)
	w.ok(experience.Tidy(t.Context(), w.db, w.now))
	if h, s := rows("experience_hour"), rows("experience_source"); h != 3 || s != 1 {
		t.Errorf("within a week: %d hours, %d sources", h, s)
	}
	w.now = clock.Add(experience.Keep)
	w.ok(experience.Tidy(t.Context(), w.db, w.now))
	if h, s := rows("experience_hour"), rows("experience_source"); h != 2 || s != 0 {
		t.Errorf("a year later: %d hours, %d sources", h, s)
	}
	w.exec(`UPDATE account SET deleted_at = ? WHERE id = 1`, w.now.Add(-24*time.Hour))
	w.ok(experience.Tidy(t.Context(), w.db, w.now))
	w.want("deleted", experience.Query{}, "")
	w.want("the other", experience.Query{AccountID: 2}, "1 mining 100 2000 2")
}

func TestHour(t *testing.T) {
	if got := experience.HourStart(noon); !got.Equal(clock.Add(-30*time.Minute)) || got.Location() != time.UTC {
		t.Errorf("%v", got)
	}
}
