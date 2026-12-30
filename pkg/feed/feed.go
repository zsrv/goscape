// Package feed is the public event feed: what other software is told about
// the game as it happens. It is in one place because four programs have a
// part in it. A world reports what happens to its players to the login service
// (modules/world, modules/login), which writes down here what may be known;
// modules/feed serves it; and the account portal is where an owner keeps a
// character out of it (modules/account).
//
// The feed is not the stream of events that goscape's own services send to
// Kafka (pkg/eventspb), and has nothing from it: that one knows where players
// are and what they say. Something gets into this one by being added here, a
// type at a time, and says no more than the hiscores do: which skill, which
// level, and the player's public id and name. Where they are, on which world,
// by which script, and whose other characters are whose is never in it.
//
// Who may be in it is decided twice, when an event is written and again each
// time it is read (visible), so that a ban, a deletion or an owner's choice
// works on what is in the feed already.
package feed

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"slices"
	"strconv"
	"strings"
	"time"
	"uuid"

	"github.com/zsrv/goscape/pkg/gamedb"
	jstring "github.com/zsrv/goscape/pkg/util/jstring"
)

const (
	// Keep is how long an event can be read. Software that was away for
	// longer has missed something, and is told so (ErrGone).
	Keep = 7 * 24 * time.Hour
	// MinLevel is the lowest level that is told: the one at which the game
	// puts a player on a skill's board. Below it the hiscores say nothing, so
	// this does not either.
	MinLevel = 15
	// wantedFor is how long after a feed was last seen serving events are
	// still written down, so that one that is restarted has missed nothing.
	wantedFor = Keep
	// farewellWithin is how long it may take until it is said that a
	// character was deleted.
	farewellWithin = 72 * time.Hour
)

// The types of events. They are part of the contract (modules/feed/openapi.yaml).
const (
	TypeLevelUp       = "LevelUp"
	TypePlayerRenamed = "PlayerRenamed"
	TypePlayerDeleted = "PlayerDeleted"
)

// Types lists them.
var Types = []string{TypeLevelUp, TypePlayerRenamed, TypePlayerDeleted}

// Event is one of them as it is served. Of the members that belong to one
// type, those of the others are nil.
type Event struct {
	Seq     int64     `json:"-"`
	ID      string    `json:"id"` // Seq, as a string
	Type    string    `json:"type"`
	Time    time.Time `json:"time"`
	Player  Player    `json:"player"`
	LevelUp *LevelUp  `json:"levelUp"`
}

// Player names who the event is about, by the name they have when the event is
// read. A player who was deleted has no name any more.
type Player struct {
	ID   string  `json:"id"`
	Name *string `json:"name"`
}

// LevelUp is what an event of that type is about.
type LevelUp struct {
	Profile       string `json:"profile"`
	Skill         string `json:"skill"`
	Level         int    `json:"level"`
	PreviousLevel int    `json:"previousLevel"`
	TotalLevel    int    `json:"totalLevel"`
}

// Report is something that happened to a player, from the world it happened
// in. ID is the world's own for it; a report that comes twice counts once.
type Report struct {
	ID        string
	AccountID int64
	At        time.Time
	LevelUp   LevelUp
}

// visible is whether a character may be in the feed: the rule of the hiscores
// (modules/hiscore), and the owner's choice. The query it is part of has
// account as a, and the time now for its parameter.
const visible = `(a.deleted_at IS NULL AND a.feed_hidden = 0 AND a.staff_mod_level <= 1 AND (a.banned_until IS NULL OR a.banned_until < ?))`

// inTx runs do in a transaction. What do does first has to be a write: it is
// what makes others wait on both databases.
func inTx(ctx context.Context, db *gamedb.DB, do func(tx *sql.Tx) error) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("feed: begin: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	if err := do(tx); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("feed: commit: %w", err)
	}
	return nil
}

func exec(ctx context.Context, db *gamedb.DB, tx *sql.Tx, what, q string, args ...any) (int64, error) {
	res, err := tx.ExecContext(ctx, db.Rebind(q), args...)
	if err != nil {
		return 0, fmt.Errorf("feed: %s: %w", what, err)
	}
	n, _ := res.RowsAffected()
	return n, nil
}

// take takes n numbers for events that are added in tx, and returns the one
// before the first. ok is false while nobody serves a feed: then there is
// nothing to add. The row it changes stays locked until tx is over, so events
// come to light in the order of their numbers, and whoever has read up to one
// has not missed any before it.
func take(ctx context.Context, db *gamedb.DB, tx *sql.Tx, now time.Time, n int) (before int64, ok bool, err error) {
	changed, err := exec(ctx, db, tx, "take numbers", `UPDATE feed_state SET last_seq = last_seq + ? WHERE id = 1 AND served_at > ?`, n, now.Add(-wantedFor))
	if err != nil || changed == 0 {
		return 0, false, err
	}
	var last int64
	if err := tx.QueryRowContext(ctx, `SELECT last_seq FROM feed_state WHERE id = 1`).Scan(&last); err != nil {
		return 0, false, fmt.Errorf("feed: take numbers: %w", err)
	}
	return last - int64(n), true, nil
}

func add(ctx context.Context, db *gamedb.DB, tx *sql.Tx, now time.Time, seq int64, origin, typ string, accountID int64, at time.Time, data any) error {
	body, err := json.Marshal(data)
	if err != nil {
		return fmt.Errorf("feed: add event: %w", err)
	}
	_, err = exec(ctx, db, tx, "add event", `INSERT INTO feed_event (seq, origin_id, type, account_id, at, stored_at, data) VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (origin_id) DO NOTHING`, seq, origin, typ, accountID, at.UTC(), now, string(body))
	return err
}

// mayBeIn is visible for one character.
func mayBeIn(ctx context.Context, db *gamedb.DB, q interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}, accountID int64, now time.Time) (bool, error) {
	var n int
	if err := q.QueryRowContext(ctx, db.Rebind(`SELECT COUNT(*) FROM account a WHERE a.id = ? AND `+visible), accountID, now).Scan(&n); err != nil {
		return false, fmt.Errorf("feed: look up player: %w", err)
	}
	return n > 0, nil
}

// Publish writes down what a world reports, as far as it may be known.
func Publish(ctx context.Context, db *gamedb.DB, now time.Time, reports []Report) error {
	now = now.UTC()
	// Before any number is taken: one that stays unused would tell that there
	// was something to hide.
	var told []Report
	for _, r := range reports {
		if r.LevelUp.Level < MinLevel {
			continue
		}
		if ok, err := mayBeIn(ctx, db, db, r.AccountID, now); err != nil {
			return err
		} else if ok {
			told = append(told, r)
		}
	}
	if len(told) == 0 {
		return nil
	}
	return inTx(ctx, db, func(tx *sql.Tx) error {
		seq, ok, err := take(ctx, db, tx, now, len(told))
		if err != nil || !ok {
			return err
		}
		for _, r := range told {
			seq++
			if err := add(ctx, db, tx, now, seq, r.ID, TypeLevelUp, r.AccountID, r.At, r.LevelUp); err != nil {
				return err
			}
		}
		return nil
	})
}

// Hide keeps a character out of the feed, what is in it already included, or
// lets it in again. It is part of the caller's transaction.
func Hide(ctx context.Context, db *gamedb.DB, tx *sql.Tx, accountID int64, hide bool) error {
	hidden := 0
	if hide {
		hidden = 1
		if _, err := exec(ctx, db, tx, "take events out", `DELETE FROM feed_event WHERE account_id = ?`, accountID); err != nil {
			return err
		}
	}
	_, err := exec(ctx, db, tx, "hide", `UPDATE account SET feed_hidden = ? WHERE id = ?`, hidden, accountID)
	return err
}

// Renamed has the feed say that a character has another name, as part of the
// transaction that gives it one, and before it does (see the callers). The
// event does not say which name it had: whoever knows the player by the id has
// no need to be told, and for anybody else it is nothing to know.
func Renamed(ctx context.Context, db *gamedb.DB, tx *sql.Tx, accountID int64, now time.Time) error {
	now = now.UTC()
	if ok, err := mayBeIn(ctx, db, tx, accountID, now); err != nil || !ok {
		return err
	}
	before, ok, err := take(ctx, db, tx, now, 1)
	if err != nil || !ok {
		return err
	}
	return add(ctx, db, tx, now, before+1, uuid.New().String(), TypePlayerRenamed, accountID, now, struct{}{})
}

// Deleted takes a character that is being deleted out of the feed, and has the
// feed say so later (Tidy): software that has remembered the player can then
// forget them. When that is, is left to chance for each character. Those that
// are deleted together are one person's, which is not to be learned from here.
func Deleted(ctx context.Context, db *gamedb.DB, tx *sql.Tx, accountID int64, now time.Time) error {
	if _, err := exec(ctx, db, tx, "take events out", `DELETE FROM feed_event WHERE account_id = ?`, accountID); err != nil {
		return err
	}
	_, err := exec(ctx, db, tx, "farewell", `INSERT INTO feed_farewell (account_id, due_at) VALUES (?, ?) ON CONFLICT (account_id) DO NOTHING`,
		accountID, now.UTC().Add(rand.N(farewellWithin)))
	return err
}

// Tidy says that characters were deleted whose turn it is, and drops the
// events that are no longer kept. The login services do it every so often.
func Tidy(ctx context.Context, db *gamedb.DB, now time.Time) error {
	now = now.UTC()
	rows, err := db.QueryContext(ctx, db.Rebind(`SELECT account_id FROM feed_farewell WHERE due_at <= ? ORDER BY due_at`), now)
	if err != nil {
		return fmt.Errorf("feed: farewells: %w", err)
	}
	defer rows.Close()
	var due []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return fmt.Errorf("feed: farewells: %w", err)
		}
		due = append(due, id)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return fmt.Errorf("feed: farewells: %w", err)
	}
	for _, id := range due {
		if err := inTx(ctx, db, func(tx *sql.Tx) error {
			// Of several login services one gets the row.
			if n, err := exec(ctx, db, tx, "farewell", `DELETE FROM feed_farewell WHERE account_id = ?`, id); err != nil || n == 0 {
				return err
			}
			before, ok, err := take(ctx, db, tx, now, 1)
			if err != nil || !ok {
				return err
			}
			// The time is that of the announcement, on purpose.
			return add(ctx, db, tx, now, before+1, uuid.New().String(), TypePlayerDeleted, id, now, struct{}{})
		}); err != nil {
			return err
		}
	}
	return inTx(ctx, db, func(tx *sql.Tx) error {
		if _, err := exec(ctx, db, tx, "drop old events", `UPDATE feed_state SET dropped_seq = COALESCE((SELECT MAX(seq) FROM feed_event WHERE stored_at <= ?), dropped_seq) WHERE id = 1`,
			now.Add(-Keep)); err != nil {
			return err
		}
		_, err := exec(ctx, db, tx, "drop old events", `DELETE FROM feed_event WHERE seq <= (SELECT dropped_seq FROM feed_state WHERE id = 1)`)
		return err
	})
}

// Serving notes that a feed is being served. A feed says so when it starts and
// every so often.
func Serving(ctx context.Context, db *gamedb.DB, now time.Time) error {
	if _, err := db.ExecContext(ctx, db.Rebind(`UPDATE feed_state SET served_at = ? WHERE id = 1`), now.UTC()); err != nil {
		return fmt.Errorf("feed: serving: %w", err)
	}
	return nil
}

// Served is whether there is a feed that players' events get into.
func Served(ctx context.Context, db *gamedb.DB, now time.Time) (bool, error) {
	var n int
	if err := db.QueryRowContext(ctx, db.Rebind(`SELECT COUNT(*) FROM feed_state WHERE served_at > ?`), now.UTC().Add(-wantedFor)).Scan(&n); err != nil {
		return false, fmt.Errorf("feed: served: %w", err)
	}
	return n > 0, nil
}

// Take makes the process that calls itself me the one that sends the feed to
// webhooks, until then. It is false while another one is. Whoever is it says
// so again before the time is over.
func Take(ctx context.Context, db *gamedb.DB, me string, now, until time.Time) (bool, error) {
	res, err := db.ExecContext(ctx, db.Rebind(`UPDATE feed_state SET sender = ?, sender_until = ?
		WHERE id = 1 AND (sender = ? OR sender_until IS NULL OR sender_until <= ?)`), me, until.UTC(), me, now.UTC())
	if err != nil {
		return false, fmt.Errorf("feed: take the sending: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("feed: take the sending: %w", err)
	}
	return n > 0, nil
}

// Leave lets another process send from now on, if me did.
func Leave(ctx context.Context, db *gamedb.DB, me string, now time.Time) error {
	if _, err := db.ExecContext(ctx, db.Rebind(`UPDATE feed_state SET sender_until = ? WHERE id = 1 AND sender = ?`), now.UTC(), me); err != nil {
		return fmt.Errorf("feed: leave the sending: %w", err)
	}
	return nil
}

// stillSends is for how long after somebody last sent it is taken to be
// offered: longer than a restart takes.
const stillSends = time.Hour

// Sends is whether there is anybody who sends the feed to webhooks.
func Sends(ctx context.Context, db *gamedb.DB, now time.Time) (bool, error) {
	var n int
	if err := db.QueryRowContext(ctx, db.Rebind(`SELECT COUNT(*) FROM feed_state WHERE sender_until > ?`), now.UTC().Add(-stillSends)).Scan(&n); err != nil {
		return false, fmt.Errorf("feed: sends: %w", err)
	}
	return n > 0, nil
}

var (
	// ErrGone is a place in the feed after which something has been dropped.
	ErrGone = errors.New("feed: events after that one are no longer kept")
	// ErrAhead is a place that the feed has not reached: it is another feed's.
	ErrAhead = errors.New("feed: there is no such event yet")
)

// FromStart is the place before the oldest event that is kept.
const FromStart int64 = -1

// Filter is which events are wanted. Nothing means all.
type Filter struct {
	Types   []string
	Players []string // public ids
}

// Match is whether the event is one of them.
func (f Filter) Match(e Event) bool { return f.Wants(e.Type, e.Player.ID) }

// Wants is Match for an event of that type about that player.
func (f Filter) Wants(typ, player string) bool {
	return (len(f.Types) == 0 || slices.Contains(f.Types, typ)) && (len(f.Players) == 0 || slices.Contains(f.Players, player))
}

// Page is a part of the feed, the oldest event first.
type Page struct {
	Events []Event
	// Next is where to go on from: the last event that was looked at, whether
	// or not it is in Events.
	Next int64
	// More is whether there is more to read already.
	More bool
}

// Last is the number of the newest event.
func Last(ctx context.Context, db *gamedb.DB) (int64, error) {
	last, _, err := state(ctx, db)
	return last, err
}

func state(ctx context.Context, db *gamedb.DB) (last, dropped int64, err error) {
	if err := db.QueryRowContext(ctx, `SELECT last_seq, dropped_seq FROM feed_state WHERE id = 1`).Scan(&last, &dropped); err != nil {
		return 0, 0, fmt.Errorf("feed: state: %w", err)
	}
	return last, dropped, nil
}

// Read reads up to limit events that come after the one with the number after.
func Read(ctx context.Context, db *gamedb.DB, now time.Time, after int64, f Filter, limit int) (Page, error) {
	last, dropped, err := state(ctx, db)
	if err != nil {
		return Page{}, err
	}
	if after == FromStart {
		after = dropped
	}
	if after < dropped {
		return Page{}, ErrGone
	}
	if after > last {
		return Page{}, ErrAhead
	}
	q := `SELECT e.seq, e.type, e.at, e.data, a.public_id, a.username FROM feed_event e JOIN account a ON a.id = e.account_id
		WHERE e.seq > ? AND (e.type = '` + TypePlayerDeleted + `' OR ` + visible + `)`
	args := []any{after, now.UTC()}
	for _, in := range []struct {
		column string
		values []string
	}{{"e.type", f.Types}, {"a.public_id", f.Players}} {
		if len(in.values) == 0 {
			continue
		}
		q += ` AND ` + in.column + ` IN (?` + strings.Repeat(`, ?`, len(in.values)-1) + `)`
		for _, v := range in.values {
			args = append(args, v)
		}
	}
	rows, err := db.QueryContext(ctx, db.Rebind(q+` ORDER BY e.seq LIMIT ?`), append(args, limit)...)
	if err != nil {
		return Page{}, fmt.Errorf("feed: read: %w", err)
	}
	defer rows.Close()
	p := Page{Next: last}
	for rows.Next() {
		var e Event
		var data, name string
		if err := rows.Scan(&e.Seq, &e.Type, &e.Time, &data, &e.Player.ID, &name); err != nil {
			return Page{}, fmt.Errorf("feed: read: %w", err)
		}
		e.ID, e.Time = strconv.FormatInt(e.Seq, 10), e.Time.UTC()
		if e.Type != TypePlayerDeleted {
			e.Player.Name = new(jstring.ToDisplayName(name))
		}
		if e.Type == TypeLevelUp {
			if err := json.Unmarshal([]byte(data), &e.LevelUp); err != nil {
				return Page{}, fmt.Errorf("feed: read event %d: %w", e.Seq, err)
			}
		}
		p.Events = append(p.Events, e)
	}
	if err := rows.Err(); err != nil {
		return Page{}, fmt.Errorf("feed: read: %w", err)
	}
	if n := len(p.Events); n > 0 {
		newest := p.Events[n-1].Seq
		// Something may have come in since last was read.
		p.Next = max(p.Next, newest)
		if n == limit {
			p.Next, p.More = newest, newest < last
		}
	}
	return p, nil
}
