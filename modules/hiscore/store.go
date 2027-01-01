package hiscore

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/zsrv/goscape/pkg/gamedb"
)

// ErrNotFound means the requested account or board row is absent, or is
// hidden by the visibility rules. The two are deliberately
// indistinguishable to callers: a hidden account must not be
// detectable through the API.
var ErrNotFound = errors.New("hiscore: not found")

// Store is the module's only SQL surface.
type Store struct {
	db    *gamedb.DB
	ranks *ranks
}

func NewStore(db *gamedb.DB) *Store { return &Store{db: db, ranks: newRanks()} }

// Account is a visible account resolved from its safe name or public id. ID is
// goscape's own key and stays inside; PublicID is the one to hand out.
type Account struct {
	ID       int64
	PublicID string
	Username string
}

// Visibility rule — stated once here, restated inline by every query in
// this file that must honour it:
//
//	an account's rows are visible iff staff_mod_level <= 1
//	AND (banned_until IS NULL OR banned_until < now)
//
// modules/login's updateHiscores applies the same rule, but only at
// logout. Applying it again at read time is what makes a ban take effect
// on the boards immediately, rather than at the offender's next logout.
//
// Query sites that MUST carry this predicate — if one drifts, ranks
// disagree between endpoints:
//   - lookupAccount, below
//   - boardSelect, below
//   - stepsQuery and betweenQuery, in ranks.go
//
// Drift is caught by TestPlayerCard_HiddenRowsDoNotConsumeRanks,
// TestLeaderboardByOffset_ExcludesHidden and
// TestRankAgreement_CardVsLeaderboard.

// LookupAccountByName resolves a base37 safe name to a visible account.
// The caller normalizes the name (jstring.ToSafeName) before calling.
//
// now is normalized to UTC before it reaches SQL: DATETIME columns are
// stored in UTC (the repo-wide convention — see modules/account and
// modules/login), and this store does not trust callers to have done
// the normalization themselves. A local-offset now compared against a
// UTC banned_until can misjudge the ban filter by the offset.
func (s *Store) LookupAccountByName(ctx context.Context, safeName string, now time.Time) (Account, error) {
	return s.lookupAccount(ctx, "username", safeName, now)
}

// LookupAccountByPublicID resolves a public id (account.public_id: a UUID in
// lower case) to a visible account, by the same rules as a name.
func (s *Store) LookupAccountByPublicID(ctx context.Context, publicID string, now time.Time) (Account, error) {
	return s.lookupAccount(ctx, "public_id", publicID, now)
}

// lookupAccount finds the visible account whose column holds value. column is
// a compile-time constant, never request input.
func (s *Store) lookupAccount(ctx context.Context, column, value string, now time.Time) (Account, error) {
	now = now.UTC()

	q := `SELECT a.id, a.public_id, a.username
	  FROM account a
	 WHERE a.` + column + ` = ?
	   AND a.staff_mod_level <= 1
	   AND (a.banned_until IS NULL OR a.banned_until < ?)`

	var acct Account
	err := s.db.QueryRowContext(ctx, s.db.Rebind(q), value, now).Scan(&acct.ID, &acct.PublicID, &acct.Username)
	if errors.Is(err, sql.ErrNoRows) {
		return Account{}, ErrNotFound
	}
	if err != nil {
		return Account{}, fmt.Errorf("hiscore: lookup account: %w", err)
	}
	return acct, nil
}

// Entry is one board row belonging to a specific player.
type Entry struct {
	Type      int
	Rank      int64
	Level     int
	ValueX10  int64 // raw fixed-point tenths, exactly as stored
	UpdatedAt time.Time
}

// Card is a player's full hiscore standing. Skills is sparse: it holds
// only the stats that actually have rows (the write path exports a stat
// only at base level >= 15), in ascending type order. Overall is nil
// when the player has never been exported.
type Card struct {
	Account Account
	Overall *Entry
	Skills  []Entry
}

// PlayerCard returns the player's overall standing plus every per-stat
// row they hold, each with its rank (see ranks.go for how exact it is).
//
// now is normalized to UTC once here, before either query runs; see
// LookupAccountByName for why an un-normalized now is unsafe against
// TEXT-stored DATETIME columns.
//
// Precondition: PlayerCard does not check whether accountID itself is
// visible — the visibility filter applies only to the competing rows
// counted for rank. A caller reaching this from untrusted input
// must gate accountID through one of the lookups first, which returns
// ErrNotFound for a hidden account; a caller that deliberately wants a
// hidden account's own card (an admin tool, say) may skip that gate.
func (s *Store) PlayerCard(ctx context.Context, profile string, accountID int64, now time.Time) (Card, error) {
	now = now.UTC()

	card := Card{}

	overall, err := s.entriesFor(ctx, "hiscore_large", profile, accountID, now)
	if err != nil {
		return Card{}, err
	}
	if len(overall) > 0 {
		card.Overall = &overall[0]
	}

	skills, err := s.entriesFor(ctx, "hiscore", profile, accountID, now)
	if err != nil {
		return Card{}, err
	}
	card.Skills = skills
	return card, nil
}

// entriesFor is the player's rows of one table, with their ranks. table must
// be a compile-time constant. now must already be normalized to UTC.
func (s *Store) entriesFor(ctx context.Context, table, profile string, accountID int64, now time.Time) ([]Entry, error) {
	out, err := s.rowsOf(ctx, table, profile, accountID)
	if err != nil {
		return nil, err
	}
	for i := range out {
		e := &out[i]
		e.Rank, err = s.rank(ctx, boardKey{table, profile, e.Type}, step{value: e.ValueX10, date: e.UpdatedAt, account: accountID}, now)
		if err != nil {
			return nil, err
		}
	}
	return out, nil
}

// rowsQuery is a player's rows of a table, in no order: asked for them in the
// order of their types, SQLite reads every player's. %s is the table.
const rowsQuery = `SELECT type, level, value, date FROM %s WHERE profile = ? AND account_id = ?`

func (s *Store) rowsOf(ctx context.Context, table, profile string, accountID int64) ([]Entry, error) {
	rows, err := s.db.QueryContext(ctx, s.db.Rebind(fmt.Sprintf(rowsQuery, table)), profile, accountID)
	if err != nil {
		return nil, fmt.Errorf("hiscore: card query %s: %w", table, err)
	}
	defer rows.Close()

	var out []Entry
	for rows.Next() {
		var e Entry
		if err := rows.Scan(&e.Type, &e.Level, &e.ValueX10, &e.UpdatedAt); err != nil {
			return nil, fmt.Errorf("hiscore: card scan %s: %w", table, err)
		}
		e.UpdatedAt = e.UpdatedAt.UTC() // PostgreSQL's come in the server's zone
		out = append(out, e)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("hiscore: card rows %s: %w", table, err)
	}
	slices.SortFunc(out, func(a, b Entry) int { return cmp.Compare(a.Type, b.Type) })
	return out, nil
}

// Row is one leaderboard entry. AccountID is goscape's own key and stays
// inside; PublicID is the one to hand out.
type Row struct {
	AccountID int64
	PublicID  string
	Username  string
	Rank      int64
	Level     int
	ValueX10  int64
	UpdatedAt time.Time
}

// boardSelect is the shared projection and visibility filter for both
// paging modes. %[1]s is the table name (compile-time constant). The
// predicate is inlined here rather than shared with lookupAccount
// or the queries of ranks.go — see the visibility-rule comment above.
//
// The ORDER BY (boardOrder, appended by callers) matches
// idx_%[1]s_rank exactly, so the engine serves it as an index range
// scan rather than a sort.
const boardSelect = `
SELECT h.account_id, a.public_id, a.username, h.level, h.value, h.date
  FROM %[1]s h
  JOIN account a ON a.id = h.account_id
 WHERE h.profile = ? AND h.type = ?
   AND a.staff_mod_level <= 1
   AND (a.banned_until IS NULL OR a.banned_until < ?)`

const boardOrder = `
 ORDER BY h.value DESC, h.date ASC, h.account_id ASC`

// boardAfter is the condition of LeaderboardByCursor. Its first line says
// nothing that the rest does not, but it is what the index is entered with: of
// an OR none is, and every row before the page would be read.
const boardAfter = `
   AND h.value <= ?
   AND (h.value < ?
     OR (h.value = ? AND (h.date > ?
       OR (h.date = ? AND h.account_id > COALESCE((SELECT id FROM account WHERE public_id = ?), 0)))))`

// LeaderboardByOffset returns one page starting at a zero-based offset.
// Rank is offset+index+1: the page is already in rank order and the
// visibility filter is applied inside the same query, so the offset
// counts only visible rows.
//
// now is normalized to UTC before it reaches SQL; see LookupAccountByName
// for why an un-normalized now is unsafe against TEXT-stored DATETIME
// columns.
//
// OFFSET is O(offset) in every SQL engine. This mode exists for random
// access ("jump to page N"); bulk readers use LeaderboardByCursor.
func (s *Store) LeaderboardByOffset(ctx context.Context, profile string, typ, offset, limit int, now time.Time) ([]Row, error) {
	now = now.UTC()

	q := fmt.Sprintf(boardSelect, TableForType(typ)) + boardOrder + `
 LIMIT ? OFFSET ?`

	rows, err := s.db.QueryContext(ctx, s.db.Rebind(q), profile, typ, now, limit, offset)
	if err != nil {
		return nil, fmt.Errorf("hiscore: leaderboard offset query: %w", err)
	}
	defer rows.Close()

	return scanBoard(rows, int64(offset)+1)
}

// LeaderboardByCursor returns one page starting at a keyset position.
// Unlike OFFSET, the seek is O(limit) at any depth, so a full-board walk
// is linear rather than quadratic. Ranks come from the cursor, which is
// exact because the ordering is total.
//
// now is normalized to UTC before it reaches SQL; see LookupAccountByName
// for why an un-normalized now is unsafe against TEXT-stored DATETIME
// columns.
//
// The keyset predicate mirrors the ORDER BY term for term: strictly
// worse value, or equal value and strictly later date, or all three
// equal and a strictly greater account_id. The cursor names the player by
// public id, which the query turns back into the account_id; one that is
// nobody's (a forged cursor) counts as 0, before every player.
func (s *Store) LeaderboardByCursor(ctx context.Context, profile string, typ int, cur Cursor, limit int, now time.Time) ([]Row, error) {
	now = now.UTC()

	q := fmt.Sprintf(boardSelect, TableForType(typ))
	args := []any{profile, typ, now}

	firstRank := int64(1)
	if !cur.IsStart() {
		q += boardAfter
		// cur.UpdatedAt is normalized to UTC here, same as every other
		// now/timestamp crossing into SQL in this file (see
		// LookupAccountByName): a hand-crafted cursor could carry a
		// zone offset, and an unnormalized value would compare wrong
		// against the UTC-stored TEXT date column.
		cursorUpdatedAt := cur.UpdatedAt.UTC()
		args = append(args, cur.ValueX10, cur.ValueX10, cur.ValueX10, cursorUpdatedAt, cursorUpdatedAt, cur.PlayerID)
		firstRank = cur.Rank
	}
	q += boardOrder + `
 LIMIT ?`
	args = append(args, limit)

	rows, err := s.db.QueryContext(ctx, s.db.Rebind(q), args...)
	if err != nil {
		return nil, fmt.Errorf("hiscore: leaderboard cursor query: %w", err)
	}
	defer rows.Close()

	return scanBoard(rows, firstRank)
}

// scanBoard reads board rows, assigning consecutive ranks from firstRank.
func scanBoard(rows *sql.Rows, firstRank int64) ([]Row, error) {
	var out []Row
	rank := firstRank
	for rows.Next() {
		var r Row
		if err := rows.Scan(&r.AccountID, &r.PublicID, &r.Username, &r.Level, &r.ValueX10, &r.UpdatedAt); err != nil {
			return nil, fmt.Errorf("hiscore: leaderboard scan: %w", err)
		}
		r.UpdatedAt = r.UpdatedAt.UTC()
		r.Rank = rank
		rank++
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("hiscore: leaderboard rows: %w", err)
	}
	return out, nil
}
