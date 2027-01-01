package hiscore

import (
	"fmt"
	"math/rand/v2"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/zsrv/goscape/pkg/gamedb"
)

// crowd puts n players on a board, with many equals among them and every
// seventh hidden, and returns their accounts.
func crowd(t *testing.T, db *gamedb.DB, n int) []int64 {
	t.Helper()
	rnd := rand.New(rand.NewPCG(1, 2))
	banned := testClock.Add(time.Hour)
	var ids []int64
	for i := range n {
		var until *time.Time
		staff := 0
		switch i % 14 {
		case 0:
			until = &banned
		case 7:
			staff = 2
		}
		id := insertAccount(t, db, fmt.Sprintf("crowd_%d", i), staff, until)
		insertHiscore(t, db, "hiscore", id, "main", 3, 50, int64(rnd.IntN(n/5)), testClock.Add(-time.Duration(rnd.IntN(3))*time.Hour))
		ids = append(ids, id)
	}
	return ids
}

// ranksOf is everybody's rank as their own card has it.
func ranksOf(t *testing.T, s *Store, ids []int64) map[int64]int64 {
	t.Helper()
	out := map[int64]int64{}
	for _, id := range ids {
		card, err := s.PlayerCard(t.Context(), "main", id, testClock)
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range card.Skills {
			out[id] = e.Rank
		}
	}
	return out
}

func wantBoardRanks(t *testing.T, s *Store, got map[int64]int64) {
	t.Helper()
	rows, err := s.LeaderboardByOffset(t.Context(), "main", 3, 0, 1000, testClock)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range rows {
		if got[r.AccountID] != r.Rank {
			t.Errorf("%s: rank %d on the card, %d on the board", r.Username, got[r.AccountID], r.Rank)
		}
	}
}

// However few rows there are between two steps, a card says what the board
// says, of equals too, and hidden players are in nobody's way.
func TestRanks_AgreeWithTheBoard(t *testing.T) {
	db := createTestDB(t)
	ids := crowd(t, db, 120)
	for _, every := range []int{1, 7, 50, rankStep} {
		s := NewStore(db)
		s.ranks.every, s.ranks.now = every, func() time.Time { return testClock }
		wantBoardRanks(t, s, ranksOf(t, s, ids))
		b := s.ranks.boards[boardKey{"hiscore", "main", 3}]
		if b == nil || len(b.steps) != (120-120/7-1)/every {
			t.Errorf("a step every %d: %d of them", every, len(b.steps))
		}
	}
}

// The steps are worked out once, again after a while without keeping anybody
// waiting, and at once when they are far too old.
func TestRanks_Age(t *testing.T) {
	db := createTestDB(t)
	ids := crowd(t, db, 60)
	s := NewStore(db)
	now := testClock
	s.ranks.every, s.ranks.now = 5, func() time.Time { return now }
	key := boardKey{"hiscore", "main", 3}
	at := func() time.Time {
		s.ranks.mu.Lock()
		defer s.ranks.mu.Unlock()
		return s.ranks.boards[key].at
	}
	ask := func() { ranksOf(t, s, ids[1:2]) }

	ask()
	first := at()
	now = now.Add(rankAge - time.Second)
	if ask(); !at().Equal(first) {
		t.Error("worked out again too soon")
	}
	// While somebody else is at it, the old ones are used.
	s.ranks.building <- struct{}{}
	now = now.Add(2 * time.Second)
	for range 3 {
		if ask(); !at().Equal(first) {
			t.Error("a request worked them out while the old ones were good")
		}
	}
	<-s.ranks.building
	for end := time.Now().Add(5 * time.Second); !at().Equal(now); time.Sleep(time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("never worked out again")
		}
	}
	now = now.Add(2 * rankMaxAge)
	if ask(); !at().Equal(now) {
		t.Error("steps that are hours old are used")
	}
}

// A player's rows are found by the player, and both walks along a board begin
// where the index says and do not read what is before it.
func TestBoardQueriesUseTheIndex(t *testing.T) {
	db := createTestDB(t)
	if os.Getenv("GOSCAPE_TEST_POSTGRES_DSN") != "" {
		t.Skip("reads SQLite's query plans")
	}
	for name, c := range map[string]struct{ q, index, by string }{
		"a page by cursor": {fmt.Sprintf(boardSelect, "hiscore") + boardAfter + boardOrder, "idx_hiscore_rank", "value<?"},
		"a rank":           {fmt.Sprintf(betweenQuery, "hiscore"), "idx_hiscore_rank", "value<?"},
		"a player's rows":  {fmt.Sprintf(rowsQuery, "hiscore"), "idx_hiscore_account", "account_id=?"},
	} {
		q := c.q
		args := slices.Repeat([]any{1}, strings.Count(q, "?"))
		rows, err := db.QueryContext(t.Context(), "EXPLAIN QUERY PLAN "+q, args...)
		if err != nil {
			t.Fatal(err)
		}
		var plan []string
		for rows.Next() {
			var id, parent, unused int
			var detail string
			if err := rows.Scan(&id, &parent, &unused, &detail); err != nil {
				t.Fatal(err)
			}
			plan = append(plan, detail)
		}
		rows.Close()
		if !slices.ContainsFunc(plan, func(d string) bool {
			return strings.Contains(d, c.index) && strings.Contains(d, c.by)
		}) || slices.ContainsFunc(plan, func(d string) bool { return strings.Contains(d, "TEMP B-TREE") }) {
			t.Errorf("%s: %q", name, plan)
		}
	}
}
