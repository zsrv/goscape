package website

import (
	"context"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/zsrv/goscape/pkg/gamedb"
)

// onlineReload is how old the number of players may be: the page is asked
// for far more often than the number changes, and counting reads the row of
// every character there is.
const onlineReload = 10 * time.Second

const onlineTimeout = 5 * time.Second

// firstNode is the node id of World 1: the game counts its worlds from 10
// (world.node_id), and the client shows friends the number less 9.
const firstNode = 10

// worldCount is the players on one world, by the number the game shows.
type worldCount struct {
	World   int
	Players int
}

// online says how many players are in the game, by the login service's
// record (account_login). A world that goes down without saying so keeps its
// players on it until it is back up.
type online struct {
	db      *gamedb.DB
	profile string
	log     *slog.Logger
	now     func() time.Time

	mu       sync.Mutex
	loadedAt time.Time
	known    bool
	worlds   []worldCount
}

// counts is the players per world, by its number. ok is false when the
// database could not say; it is then left alone for as long as a number
// would have been kept.
func (o *online) counts(ctx context.Context) (worlds []worldCount, ok bool) {
	now := o.now()
	o.mu.Lock()
	defer o.mu.Unlock()
	if age := now.Sub(o.loadedAt); age >= onlineReload || age < 0 {
		// The answer is for everybody, not only for the visitor whose
		// request happened to ask, who may be gone before it comes.
		qctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), onlineTimeout)
		defer cancel()
		worlds, err := o.query(qctx)
		if err != nil {
			o.log.Error("count the players online", slog.Any("err", err))
		}
		o.worlds, o.known, o.loadedAt = worlds, err == nil, now
	}
	return o.worlds, o.known
}

func (o *online) query(ctx context.Context) ([]worldCount, error) {
	rows, err := o.db.QueryContext(ctx, o.db.Rebind(
		`SELECT node_id, COUNT(*) FROM account_login
		  WHERE profile = ? AND logged_in = 1
		  GROUP BY node_id ORDER BY node_id`), o.profile)
	if err != nil {
		return nil, fmt.Errorf("website: players online: %w", err)
	}
	defer rows.Close()
	var out []worldCount
	for rows.Next() {
		var w worldCount
		if err := rows.Scan(&w.World, &w.Players); err != nil {
			return nil, fmt.Errorf("website: players online: %w", err)
		}
		w.World -= firstNode - 1
		out = append(out, w)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("website: players online: %w", err)
	}
	return out, nil
}
