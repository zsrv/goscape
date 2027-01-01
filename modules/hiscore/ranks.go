package hiscore

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"sync"
	"time"
)

// A rank is how many are better, and counting them for each of a player's
// skills at every request is more than a database can do once some ten
// thousand players are ranked. So the store remembers the place of every
// rankStep-th row of a board, a step, and counts from the last step above a
// player on: a few hundred rows at most, however long the board is.
//
// The steps are worked out anew every rankAge while somebody asks. In between,
// whoever passes a step shifts the ranks behind it by one that are told from
// it, until then; the first rankStep ranks of a board are always exact.
const (
	rankStep = 500
	rankAge  = 5 * time.Minute
	// rankMaxAge is when steps are too old to be used while new ones are
	// worked out. They get that old when nobody has asked in between.
	rankMaxAge = time.Hour
)

// step is a row whose rank is known.
type step struct {
	value   int64
	date    time.Time
	account int64
	rank    int64
}

// top is before every row: a value that nobody has.
var top = step{value: 1<<63 - 1, date: time.Unix(0, 0).UTC()}

// order is the order of a board: the better value, then the earlier date,
// then the lower account.
func (s step) order(o step) int {
	return cmp.Or(cmp.Compare(o.value, s.value), s.date.Compare(o.date), cmp.Compare(s.account, o.account))
}

type boardKey struct {
	table, profile string
	typ            int
}

type board struct {
	steps      []step // in rank order
	at         time.Time
	took       time.Duration
	refreshing bool
}

// age is how old the steps get before they are worked out anew: rankAge, or so
// much longer that the database is not busy with them for more than a fiftieth
// of the time.
func (b *board) age() time.Duration { return max(rankAge, 50*b.took) }

// ranks holds the steps of the boards that were asked for. There are only as
// many as there are boards with somebody on them: it is asked for a row's.
type ranks struct {
	every int
	now   func() time.Time
	// building is held by whoever works steps out: one board at a time.
	building chan struct{}

	mu     sync.Mutex
	boards map[boardKey]*board
}

func newRanks() *ranks {
	return &ranks{every: rankStep, now: time.Now, building: make(chan struct{}, 1), boards: map[boardKey]*board{}}
}

// above is the last known step above a row, or top.
func (s *Store) above(ctx context.Context, key boardKey, row step) (step, error) {
	steps, err := s.steps(ctx, key)
	if err != nil {
		return step{}, err
	}
	i, _ := slices.BinarySearchFunc(steps, row, step.order)
	if i == 0 {
		return top, nil
	}
	return steps[i-1], nil
}

func (s *Store) steps(ctx context.Context, key boardKey) ([]step, error) {
	r := s.ranks
	if steps, ok := r.known(key, func() { go s.refresh(key) }); ok {
		return steps, nil
	}
	select {
	case r.building <- struct{}{}:
		defer func() { <-r.building }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	// Somebody else may have worked them out while we waited.
	if steps, ok := r.known(key, func() {}); ok {
		return steps, nil
	}
	return s.build(ctx, key)
}

// known returns the steps that there are, unless they are too old. refresh is
// called when it is time for new ones and nobody has called it yet.
func (r *ranks) known(key boardKey, refresh func()) ([]step, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	b := r.boards[key]
	if b == nil {
		return nil, false
	}
	old := r.now().Sub(b.at)
	if old > max(rankMaxAge, 2*b.age()) {
		return nil, false
	}
	if old > b.age() && !b.refreshing {
		b.refreshing = true
		refresh()
	}
	return b.steps, true
}

// refresh works steps out again while the old ones stay in use. When it fails
// they do so until somebody asks the next time.
func (s *Store) refresh(key boardKey) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	s.ranks.building <- struct{}{}
	defer func() { <-s.ranks.building }()
	if _, err := s.build(ctx, key); err != nil {
		s.ranks.mu.Lock()
		s.ranks.boards[key].refreshing = false
		s.ranks.mu.Unlock()
	}
}

// stepsQuery finds every n-th visible row of a board. %s is the table.
//
// Placeholder order: (1) profile, (2) type, (3) visibility cutoff, (4) n.
const stepsQuery = `
SELECT place, value, date, account_id FROM (
  SELECT h.value, h.date, h.account_id,
         ROW_NUMBER() OVER (ORDER BY h.value DESC, h.date ASC, h.account_id ASC) AS place
    FROM %s h
    JOIN account a ON a.id = h.account_id
   WHERE h.profile = ? AND h.type = ?
     AND a.staff_mod_level <= 1
     AND (a.banned_until IS NULL OR a.banned_until < ?)) ranked
 WHERE place %% ? = 0
 ORDER BY place`

func (s *Store) build(ctx context.Context, key boardKey) ([]step, error) {
	begun := time.Now()
	rows, err := s.db.QueryContext(ctx, s.db.Rebind(fmt.Sprintf(stepsQuery, key.table)),
		key.profile, key.typ, s.ranks.now().UTC(), s.ranks.every)
	if err != nil {
		return nil, fmt.Errorf("hiscore: steps of %s: %w", key.table, err)
	}
	defer rows.Close()
	var steps []step
	for rows.Next() {
		var st step
		if err := rows.Scan(&st.rank, &st.value, &st.date, &st.account); err != nil {
			return nil, fmt.Errorf("hiscore: scan steps of %s: %w", key.table, err)
		}
		st.date = st.date.UTC()
		steps = append(steps, st)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("hiscore: steps of %s: %w", key.table, err)
	}
	s.ranks.mu.Lock()
	defer s.ranks.mu.Unlock()
	s.ranks.boards[key] = &board{steps: steps, at: s.ranks.now(), took: time.Since(begun)}
	return steps, nil
}

// betweenQuery counts the visible rows after one row and before another. %s is
// the table. The two bounds on the value alone are what the index is entered
// with; the rest decides among equals.
//
// Placeholder order: (1) profile, (2) type, (3) visibility cutoff, then value,
// value, value, date, date, account of the row after which, and the same of the
// row before which.
const betweenQuery = `
SELECT COUNT(*)
  FROM %s r
  JOIN account a ON a.id = r.account_id
 WHERE r.profile = ? AND r.type = ?
   AND a.staff_mod_level <= 1
   AND (a.banned_until IS NULL OR a.banned_until < ?)
   AND r.value <= ? AND (r.value < ? OR (r.value = ? AND (r.date > ? OR (r.date = ? AND r.account_id > ?))))
   AND r.value >= ? AND (r.value > ? OR (r.value = ? AND (r.date < ? OR (r.date = ? AND r.account_id < ?))))`

// rank is the place of a visible row on its board.
func (s *Store) rank(ctx context.Context, key boardKey, row step, now time.Time) (int64, error) {
	from, err := s.above(ctx, key, row)
	if err != nil {
		return 0, err
	}
	var n int64
	if err := s.db.QueryRowContext(ctx, s.db.Rebind(fmt.Sprintf(betweenQuery, key.table)),
		key.profile, key.typ, now,
		from.value, from.value, from.value, from.date, from.date, from.account,
		row.value, row.value, row.value, row.date, row.date, row.account).Scan(&n); err != nil {
		return 0, fmt.Errorf("hiscore: rank in %s: %w", key.table, err)
	}
	return from.rank + n + 1, nil
}
