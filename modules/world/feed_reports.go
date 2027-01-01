package world

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/goscape/goscape-services/pkg/loginpb"
)

const (
	// feedWaiting is how many reports wait for a login service that does not
	// answer. After that the oldest go: the feed is a service to others, and
	// the game does not hold on to memory for it.
	feedWaiting = 1000
	// feedBatch is how many are sent at once.
	feedBatch = 100
	// feedLastTry is how long the world's end waits for the last of them.
	feedLastTry = 2 * time.Second
)

// feedReports takes what happened to players that other software may be told
// to the login service, which has the database (goscape extension; pkg/feed
// says what of it gets into the feed). The tick only puts a report in line,
// and run sends them. A nil one, of a world without a login service, takes
// everything and does nothing.
type feedReports struct {
	client  LoginClient
	nodeID  int32
	profile string
	log     *slog.Logger
	// pause and longest are the wait after an attempt that failed, and what it
	// grows to.
	pause, longest time.Duration

	mu      sync.Mutex
	waiting []*loginpb.FeedEvent
	lost    int // since the last line in the log about it
	off     bool
	wake    chan struct{}
}

func newFeedReports(client LoginClient, nodeID int32, profile string, log *slog.Logger) *feedReports {
	if client == nil {
		return nil
	}
	return &feedReports{client: client, nodeID: nodeID, profile: profile, log: log, pause: time.Second, longest: time.Minute, wake: make(chan struct{}, 1)}
}

// add puts a report in line. It never waits.
func (f *feedReports) add(e *loginpb.FeedEvent) {
	if f == nil {
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.off {
		return
	}
	if len(f.waiting) >= feedWaiting {
		f.waiting = f.waiting[1:]
		f.lost++
	}
	f.waiting = append(f.waiting, e)
	select {
	case f.wake <- struct{}{}:
	default:
	}
}

// next takes the reports that are to be sent together.
func (f *feedReports) next() []*loginpb.FeedEvent {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.lost > 0 {
		f.log.Warn("reports for the event feed were lost: the login service did not take them in time", slog.Int("reports", f.lost))
		f.lost = 0
	}
	n := min(len(f.waiting), feedBatch)
	batch := f.waiting[:n:n]
	f.waiting = f.waiting[n:]
	return batch
}

// run sends reports until ctx ends, and then what is left of them, once. One
// batch is tried until it arrives: a report has an id of its own, so one that
// arrived without an answer and is sent again counts once.
func (f *feedReports) run(ctx context.Context) {
	if f == nil {
		return
	}
	pause := f.pause
	batch := f.next()
	for ctx.Err() == nil && !f.off {
		if len(batch) == 0 {
			select {
			case <-ctx.Done():
			case <-f.wake:
				batch = f.next()
			}
			continue
		}
		if f.send(ctx, bridgeCallTimeout, batch) {
			pause = f.pause
			batch = f.next()
			continue
		}
		select {
		case <-ctx.Done():
		case <-time.After(pause):
		}
		pause = min(2*pause, f.longest)
	}
	last, cancel := context.WithTimeout(context.WithoutCancel(ctx), feedLastTry)
	defer cancel()
	if len(batch) == 0 {
		batch = f.next()
	}
	for len(batch) > 0 {
		if !f.send(last, feedLastTry, batch) {
			f.mu.Lock()
			f.log.Warn("the world ends with reports for the event feed that the login service did not take", slog.Int("reports", len(batch)+len(f.waiting)))
			f.mu.Unlock()
			return
		}
		batch = f.next()
	}
}

// send reports whether the batch is done with: it arrived, or it never will.
func (f *feedReports) send(ctx context.Context, timeout time.Duration, batch []*loginpb.FeedEvent) bool {
	callCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	err := f.client.ReportFeedEvents(callCtx, &loginpb.ReportFeedEventsRequest{NodeId: f.nodeID, Profile: f.profile, Events: batch})
	switch status.Code(err) {
	case codes.OK:
		return true
	case codes.Unimplemented:
		f.log.Info("the login service is older than this world and has no event feed; nothing is reported to it")
		f.mu.Lock()
		defer f.mu.Unlock()
		f.off, f.waiting = true, nil
		return true
	case codes.InvalidArgument:
		f.log.Warn("the login service refused reports for the event feed", slog.Int("reports", len(batch)), slog.Any("err", err))
		return true
	default:
		if ctx.Err() == nil {
			f.log.Debug("reports for the event feed not sent; trying again", slog.Any("err", err))
		}
		return false
	}
}
