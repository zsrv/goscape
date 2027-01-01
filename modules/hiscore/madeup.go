package hiscore

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"time"
	"uuid"

	"github.com/zsrv/goscape/pkg/gamedb"
	"github.com/zsrv/goscape/pkg/skill"
	jstring "github.com/zsrv/goscape/pkg/util/jstring"
)

// The test environment's players. They are made up here, are the same in
// every deployment and never change, so that software can be tested against
// them: "Tester 001" is first on every board, and the numbers count down from
// there. openapi.yaml tells what is worth knowing about them.
//
// They are in a database of their own, in memory, with the tables of the real
// one. So the test environment runs the very queries that production does,
// and cannot reach a real player by mistake.

const (
	madeUpPlayers = 120
	// Two players with the same experience everywhere: the one who had it
	// first is ahead.
	tieAhead, tieBehind = 40, 41
	// minBoardLevel is the level at which the game puts a player on a
	// skill's board (modules/login).
	minBoardLevel = 15
)

// madeUp is that database.
type madeUp struct {
	store *Store
	db    *gamedb.DB
	keep  *sql.Conn // the database is gone once nothing is connected to it
}

func newMadeUp(ctx context.Context, profile string, skills Skills, log *slog.Logger) (*madeUp, error) {
	db, err := gamedb.Open(gamedb.Config{
		Backend: gamedb.BackendSQLite,
		SQLite:  gamedb.SQLiteConfig{DSN: "file:goscape-made-up-" + uuid.New().String() + "?mode=memory&cache=shared"},
	}, log)
	if err != nil {
		return nil, err
	}
	m := &madeUp{store: NewStore(db), db: db}
	if err := m.fill(ctx, profile, skills); err != nil {
		m.close()
		return nil, err
	}
	// Nothing is written from here on, so readers need not wait for each
	// other.
	db.SetMaxOpenConns(5)
	if m.keep, err = db.Conn(ctx); err != nil {
		m.close()
		return nil, err
	}
	return m, nil
}

func (m *madeUp) close() {
	if m.keep != nil {
		_ = m.keep.Close()
	}
	_ = m.db.Close()
}

// madeUpLevel is a player's level in a skill: 99 for the first, less for each
// one after, and a little up or down so that the boards are not all alike.
func madeUpLevel(player, typ int) int {
	if player == 1 {
		return 99
	}
	level := 98 - (player-2)*88/(madeUpPlayers-2) + (player*7+typ*13)%9 - 4
	return max(1, min(98, level))
}

// madeUpValue is the experience for it, in tenths, short of the next level.
func madeUpValue(player, typ, level int) int64 {
	have := int64(skill.XP(level))
	if level >= 99 {
		return have + 10_000_000
	}
	more := int64(skill.XP(level+1)) - have
	return have + more*int64((player*37+typ*101)%100)/1000*10
}

// Tester is a made-up player as the other APIs' test environments need them:
// the same who are on the boards here, with the levels they have there.
type Tester struct {
	ID, Name string
	Levels   map[string]int // by skill, those that are on a board
	Total    int
}

// Testers lists the made-up players, with the skills of a revision.
func Testers(revision uint32) []Tester {
	skills := SkillsOf(revision)
	out := make([]Tester, madeUpPlayers)
	for i := range out {
		n, levels := i+1, map[string]int{}
		total := 0
		for _, s := range skills.all {
			level := madeUpLevel(madeUpAs(n), s.Type)
			total += level
			if level >= minBoardLevel {
				levels[s.Name] = level
			}
		}
		out[i] = Tester{ID: madeUpID(n), Name: jstring.ToDisplayName(madeUpName(n)), Levels: levels, Total: total}
	}
	return out
}

func madeUpID(n int) string   { return fmt.Sprintf("00000000-0000-4000-8000-%012d", n) }
func madeUpName(n int) string { return fmt.Sprintf("tester_%03d", n) }

// madeUpAs is the player whose levels player n has.
func madeUpAs(n int) int {
	if n == tieBehind {
		return tieAhead
	}
	return n
}

func (m *madeUp) fill(ctx context.Context, profile string, skills Skills) error {
	if err := m.db.Migrate(ctx); err != nil {
		return err
	}
	tx, err := m.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	since := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	for n := 1; n <= madeUpPlayers; n++ {
		var id int64
		if err := tx.QueryRowContext(ctx, `INSERT INTO account (username, password, public_id) VALUES (?, '', ?) RETURNING id`,
			madeUpName(n), madeUpID(n)).Scan(&id); err != nil {
			return err
		}
		as := madeUpAs(n)
		at, total, sum := since.Add(time.Duration(n)*time.Hour), 0, int64(0)
		put := func(typ, level int, value int64) error {
			_, err := tx.ExecContext(ctx, `INSERT INTO `+TableForType(typ)+` (account_id, profile, type, level, value, date) VALUES (?, ?, ?, ?, ?, ?)`,
				id, profile, typ, level, value, at)
			return err
		}
		for _, s := range skills.all {
			level := madeUpLevel(as, s.Type)
			value := madeUpValue(as, s.Type, level)
			total, sum = total+level, sum+value
			if level < minBoardLevel {
				continue
			}
			if err := put(s.Type, level, value); err != nil {
				return err
			}
		}
		if err := put(0, total, sum); err != nil {
			return err
		}
	}
	return tx.Commit()
}
