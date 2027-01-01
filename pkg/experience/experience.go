// Package experience is the history of how players' experience grew: what each
// gained in a skill, hour by hour, kept for a year. It is in one place because
// three programs have a part in it. A world reports what its players gain to
// the login service (modules/world, modules/login), which writes it down here,
// and modules/playerdata shows a player's own to the apps they agreed to.
//
// The hiscores say where a player stands, to everybody. This says when they
// played as well, which is nobody's business but theirs: nothing may read it
// for others without the player's consent (pkg/apiaccess).
//
// Nothing is written down while nobody serves it.
package experience

import (
	"context"
	"fmt"
	"time"

	"github.com/zsrv/goscape/pkg/gamedb"
)

const (
	// Keep is how far back a history goes.
	Keep = 365 * 24 * time.Hour
	// wantedFor is how long after it was last seen being served the history is
	// still written, so that one that is restarted has no gap.
	wantedFor = 7 * 24 * time.Hour
	// sourcesFor is how long the last report of a world that reports no more is
	// remembered. A world tries a report again for as long as it runs, and at
	// least once a minute.
	sourcesFor = 7 * 24 * time.Hour
)

// Hour is the number of the hour that t is in, from the beginning of 1970.
func Hour(t time.Time) int64 { return t.Unix() / 3600 }

// HourStart is when an hour begins.
func HourStart(hour int64) time.Time { return time.Unix(hour*3600, 0).UTC() }

// Gain is what a player gained in one skill in one hour, or in a part of it.
// Amounts are tenths of a point, as the game counts.
type Gain struct {
	AccountID int64
	Skill     string
	Hour      int64
	Gained    int64
	// Total and Level are what the player had after it, and At is when that was.
	Total int64
	Level int
	At    time.Time
}

// Report is what the players of a world gained since the one before. Source
// names the run of the world and Batch counts its reports, from 1: they are
// taken in that order, and one that comes again counts once.
type Report struct {
	Source  string
	Batch   int64
	Profile string
	Gains   []Gain
}

func served(ctx context.Context, db *gamedb.DB, now time.Time) (bool, error) {
	var n int
	if err := db.QueryRowContext(ctx, db.Rebind(`SELECT COUNT(*) FROM experience_state WHERE served_at > ?`), now.Add(-wantedFor)).Scan(&n); err != nil {
		return false, fmt.Errorf("experience: served: %w", err)
	}
	return n > 0, nil
}

// Serving notes that the history is being served. Whoever serves it says so
// when it starts and every so often.
func Serving(ctx context.Context, db *gamedb.DB, now time.Time) error {
	if _, err := db.ExecContext(ctx, db.Rebind(`UPDATE experience_state SET served_at = ? WHERE id = 1`), now.UTC()); err != nil {
		return fmt.Errorf("experience: serving: %w", err)
	}
	return nil
}

func inTx(ctx context.Context, db *gamedb.DB, do func(exec func(what, q string, args ...any) (int64, error)) error) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("experience: begin: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	if err := do(func(what, q string, args ...any) (int64, error) {
		res, err := tx.ExecContext(ctx, db.Rebind(q), args...)
		if err != nil {
			return 0, fmt.Errorf("experience: %s: %w", what, err)
		}
		n, _ := res.RowsAffected()
		return n, nil
	}); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("experience: commit: %w", err)
	}
	return nil
}

// Record writes down what a world reports. Staff have no history, as they have
// no place in the hiscores, and neither has a character that was deleted.
func Record(ctx context.Context, db *gamedb.DB, now time.Time, r Report) error {
	now = now.UTC()
	if ok, err := served(ctx, db, now); err != nil || !ok {
		return err
	}
	// Which accounts have one, looked up before anything is locked.
	keeps := map[int64]bool{}
	for _, g := range r.Gains {
		if _, ok := keeps[g.AccountID]; ok {
			continue
		}
		var n int
		if err := db.QueryRowContext(ctx, db.Rebind(`SELECT COUNT(*) FROM account WHERE id = ? AND deleted_at IS NULL AND staff_mod_level <= 1`), g.AccountID).Scan(&n); err != nil {
			return fmt.Errorf("experience: look up player: %w", err)
		}
		keeps[g.AccountID] = n > 0
	}
	oldest := Hour(now.Add(-Keep))
	return inTx(ctx, db, func(exec func(what, q string, args ...any) (int64, error)) error {
		n, err := exec("note report", `INSERT INTO experience_source (id, last_batch, seen_at) VALUES (?, ?, ?)
			ON CONFLICT (id) DO UPDATE SET last_batch = excluded.last_batch, seen_at = excluded.seen_at WHERE experience_source.last_batch < excluded.last_batch`,
			r.Source, r.Batch, now)
		if err != nil || n == 0 {
			return err // or it has been here before
		}
		for _, g := range r.Gains {
			if !keeps[g.AccountID] || g.Hour <= oldest {
				continue
			}
			// The later of two gains says what the player has now. Of two worlds'
			// reports it may well come first.
			if _, err := exec("add gain", `INSERT INTO experience_hour (account_id, profile, hour, skill, gained, total, level, last_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)
				ON CONFLICT (account_id, profile, hour, skill) DO UPDATE SET gained = experience_hour.gained + excluded.gained,
					total = CASE WHEN excluded.last_at >= experience_hour.last_at THEN excluded.total ELSE experience_hour.total END,
					level = CASE WHEN excluded.last_at >= experience_hour.last_at THEN excluded.level ELSE experience_hour.level END,
					last_at = CASE WHEN excluded.last_at >= experience_hour.last_at THEN excluded.last_at ELSE experience_hour.last_at END`,
				g.AccountID, r.Profile, g.Hour, g.Skill, g.Gained, g.Total, g.Level, g.At.UTC()); err != nil {
				return err
			}
		}
		return nil
	})
}

// deletedFor is how long ago a player was deleted at most for Tidy to look for
// what is left of them.
const deletedFor = 7 * 24 * time.Hour

// Tidy drops what is no longer kept. The login services do it every so often.
func Tidy(ctx context.Context, db *gamedb.DB, now time.Time) error {
	now = now.UTC()
	return inTx(ctx, db, func(exec func(what, q string, args ...any) (int64, error)) error {
		if _, err := exec("drop old hours", `DELETE FROM experience_hour WHERE hour <= ?`, Hour(now.Add(-Keep))); err != nil {
			return err
		}
		// Deleting an account takes its history with it. A world's report of the
		// last minute can come right then, so it is those that were deleted
		// lately: all that there ever were would be all of the table.
		if _, err := exec("drop deleted players", `DELETE FROM experience_hour WHERE account_id IN (SELECT id FROM account WHERE deleted_at > ?)`, now.Add(-deletedFor)); err != nil {
			return err
		}
		_, err := exec("drop old sources", `DELETE FROM experience_source WHERE seen_at <= ?`, now.Add(-sourcesFor))
		return err
	})
}

// Query is which part of a player's history is wanted.
type Query struct {
	AccountID int64
	Profile   string
	Skill     string // "" for all
	// From and To bound the hours, To not included.
	From, To int64
	// Daily adds up the hours of each day, in UTC. From and To are at the
	// beginning of a day then.
	Daily bool
	After *Place // nil for the beginning
	Limit int
}

// Place is where a page ended.
type Place struct {
	Hour  int64
	Skill string
}

// Interval is what a player gained in a skill in an hour or a day.
type Interval struct {
	Place
	Gained int64
	Total  int64
	Level  int
}

// Read reads up to q.Limit intervals, the oldest first and those of the same
// time by skill, and whether there are more. An interval without a gain is not
// among them.
func Read(ctx context.Context, db *gamedb.DB, q Query) (list []Interval, more bool, err error) {
	hours := int64(1)
	columns, group := `hour AS starts, hour, skill, gained`, ``
	if q.Daily {
		hours = 24
		// The last hour of a day says what the player had at its end.
		columns, group = `MIN(hour) / 24 * 24 AS starts, MAX(hour) AS hour, skill, CAST(SUM(gained) AS BIGINT) AS gained`, ` GROUP BY hour / 24, skill`
	}
	from := q.From
	if q.After != nil { // what is certainly before the place is not looked at
		from = max(from, q.After.Hour/hours*hours)
	}
	where, args := `account_id = ? AND profile = ? AND hour >= ? AND hour < ?`, []any{q.AccountID, q.Profile, from, q.To}
	if q.Skill != "" {
		where, args = where+` AND skill = ?`, append(args, q.Skill)
	}
	query := `SELECT s.starts, s.skill, s.gained, h.total, h.level FROM (SELECT ` + columns + ` FROM experience_hour WHERE ` + where + group + `) s
		JOIN experience_hour h ON h.account_id = ? AND h.profile = ? AND h.hour = s.hour AND h.skill = s.skill`
	args = append(args, q.AccountID, q.Profile)
	if q.After != nil {
		query, args = query+` WHERE s.starts > ? OR (s.starts = ? AND s.skill > ?)`, append(args, q.After.Hour, q.After.Hour, q.After.Skill)
	}
	rows, err := db.QueryContext(ctx, db.Rebind(query+` ORDER BY s.starts, s.skill LIMIT ?`), append(args, q.Limit+1)...)
	if err != nil {
		return nil, false, fmt.Errorf("experience: read: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var i Interval
		if err := rows.Scan(&i.Hour, &i.Skill, &i.Gained, &i.Total, &i.Level); err != nil {
			return nil, false, fmt.Errorf("experience: read: %w", err)
		}
		list = append(list, i)
	}
	if err := rows.Err(); err != nil {
		return nil, false, fmt.Errorf("experience: read: %w", err)
	}
	if len(list) > q.Limit {
		return list[:q.Limit], true, nil
	}
	return list, false, nil
}
