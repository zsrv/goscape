package feed

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	events "github.com/zsrv/goscape/pkg/feed"
	"github.com/zsrv/goscape/pkg/gamedb"
)

// source is where events come from: the central database, or the test
// environment (madeup.go).
type source interface {
	// last is the number of the newest event.
	last(ctx context.Context) (int64, error)
	// read is pkg/feed's Read.
	read(ctx context.Context, after int64, f events.Filter, limit int) (events.Page, error)
}

// database is the feed that the login services write.
type database struct {
	db  *gamedb.DB
	now func() time.Time
}

func (d database) last(ctx context.Context) (int64, error) { return events.Last(ctx, d.db) }

func (d database) read(ctx context.Context, after int64, f events.Filter, limit int) (events.Page, error) {
	return events.Read(ctx, d.db, d.now(), after, f, limit)
}

const (
	// pollEvery is how often the hub looks for new events. It is the largest
	// part of how late they are.
	pollEvery = time.Second
	// hubPage is how many it reads at once.
	hubPage = 1000
	// maxBehind is how many events a stream may be behind the newest. What is
	// not sent yet is kept in memory for it, so one that is slower than that
	// is ended; its app comes back and reads the rest from the database.
	maxBehind = 10_000
)

// hub reads the feed as it grows, once for all streams. Each stream follows
// the chain of nodes at its own pace; what all of them have passed is
// garbage.
type hub struct {
	src source
	log *slog.Logger

	mu     sync.Mutex
	newest *node
	failed bool // the last look did not work, and was logged

	closing sync.Once
	closed  chan struct{} // when the streams are to end
}

// node is what one look at the feed has found.
type node struct {
	events []events.Event
	upTo   int64         // the number of the last event that was looked at
	more   chan struct{} // closed once next is set
	next   *node         // nil after more is closed: the chain is broken off
}

func newHub(src source, log *slog.Logger) *hub {
	return &hub{src: src, log: log, closed: make(chan struct{})}
}

// start finds the end of the feed. Streams begin there.
func (h *hub) start(ctx context.Context) error {
	last, err := h.src.last(ctx)
	if err != nil {
		return fmt.Errorf("find the end of the feed: %w", err)
	}
	h.newest = &node{upTo: last, more: make(chan struct{})}
	return nil
}

// now is the newest node, for a stream to go on from.
func (h *hub) now() *node {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.newest
}

// close ends all streams.
func (h *hub) close() { h.closing.Do(func() { close(h.closed) }) }

// run looks for new events until ctx ends.
func (h *hub) run(ctx context.Context) {
	tick := time.Tick(pollEvery)
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick:
			h.look(ctx)
		}
	}
}

func (h *hub) look(ctx context.Context) {
	for ctx.Err() == nil {
		at := h.now()
		p, err := h.src.read(ctx, at.upTo, events.Filter{}, hubPage)
		if errors.Is(err, events.ErrGone) || errors.Is(err, events.ErrAhead) {
			// The database was away for a week, or is another one than it was.
			// Nobody can go on from here.
			h.log.Warn("the event feed does not go on where it was; ending the streams", slog.Any("err", err))
			last, err := h.src.last(ctx)
			if err != nil {
				return
			}
			h.mu.Lock()
			h.newest = &node{upTo: last, more: make(chan struct{})}
			h.mu.Unlock()
			close(at.more)
			return
		}
		if err != nil {
			if !h.failed && ctx.Err() == nil {
				h.log.Error("the event feed cannot be read; trying again every second", slog.Any("err", err))
			}
			h.failed = true
			return
		}
		if h.failed {
			h.failed = false
			h.log.Info("the event feed can be read again")
		}
		if p.Next == at.upTo {
			return
		}
		at.next = &node{events: p.Events, upTo: p.Next, more: make(chan struct{})}
		h.mu.Lock()
		h.newest = at.next
		h.mu.Unlock()
		close(at.more)
		if !p.More {
			return
		}
	}
}
