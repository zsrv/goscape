package friends

import (
	"cmp"
	"context"
	"log/slog"
	"maps"
	"slices"
	"sync"

	"github.com/zsrv/goscape/pkg/friendspb"
)

// maxWaitingEvents is how many events wait for a world that does not take
// them. With one more its stream is ended: a world that has stopped reading
// opens another when it is well again, and until then it counts as one that is
// not connected.
const maxWaitingEvents = 1024

// wsubKey is the composite key for the worldSubscriptions registry.
// Rev-244 multi-profile: socketByWorld[profile][world] at
// FriendServer.ts:69-75 scopes world subscriptions per profile.
type wsubKey struct {
	profile string
	worldId int32
}

// worldSubscriber owns one open SubscribeWorldEvents stream for one
// (profile, worldId) pair. RELAY_* handler methods put events into ch and wait
// for the goroutine of the stream to have sent them (serve). done is closed
// when another stream takes its place, this one falls too far behind, or the
// service stops; gone when serve has returned, for whatever reason.
type worldSubscriber struct {
	profile string
	worldId int32
	ch      chan relayed
	done    chan struct{}
	gone    chan struct{}
}

// relayed is an event on its way to a world. Once nobody waits for it any more
// (ctx), whoever sent it has been told that it did not arrive, so it must not.
type relayed struct {
	ctx  context.Context
	ev   *friendspb.WorldEvent
	sent chan struct{} // closed when it has gone out
}

func newWorldSubscriber(profile string, worldId int32) *worldSubscriber {
	return &worldSubscriber{
		profile: profile,
		worldId: worldId,
		ch:      make(chan relayed, maxWaitingEvents),
		done:    make(chan struct{}),
		gone:    make(chan struct{}),
	}
}

// serve sends the events of the world until ctx ends, the subscriber is
// replaced, or sending fails. It is called once.
func (s *worldSubscriber) serve(ctx context.Context, send func(*friendspb.WorldEvent) error) error {
	defer close(s.gone)
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-s.done:
			return nil
		case r := <-s.ch:
			if r.ctx.Err() != nil {
				continue
			}
			if err := send(r.ev); err != nil {
				return err
			}
			close(r.sent)
		}
	}
}

// worldSubscriptions is the per-(profile, world) subscriber registry.
// All methods are goroutine-safe. Exactly one subscriber per (profile,
// worldId); re-subscribe kicks the prior (matches TS
// FriendServer.initializeWorld at FriendServer.ts:412-419 @2e3bcf43 —
// single-profile `socketByWorld[world].terminate()` on re-WORLD_CONNECT;
// goscape keeps the (profile, world) key for its multi-profile registry
// while the 254 server itself is single-profile).
type worldSubscriptions struct {
	mu  sync.Mutex
	by  map[wsubKey]*worldSubscriber
	log *slog.Logger
}

func newWorldSubscriptions(log *slog.Logger) *worldSubscriptions {
	return &worldSubscriptions{
		by:  make(map[wsubKey]*worldSubscriber),
		log: log,
	}
}

// register installs sub under its (profile, worldId) key. If a prior
// subscriber exists for the same key, it is kicked (its done is closed)
// before sub replaces it.
func (s *worldSubscriptions) register(sub *worldSubscriber) {
	key := wsubKey{profile: sub.profile, worldId: sub.worldId}
	s.mu.Lock()
	defer s.mu.Unlock()
	if prior, ok := s.by[key]; ok {
		close(prior.done)
	}
	s.by[key] = sub
}

// deregister removes sub from the registry IFF it is still the currently
// registered subscriber for its (profile, worldId) key (a rapid
// re-subscribe may have replaced it under register).
func (s *worldSubscriptions) deregister(sub *worldSubscriber) {
	key := wsubKey{profile: sub.profile, worldId: sub.worldId}
	s.mu.Lock()
	defer s.mu.Unlock()
	if cur, ok := s.by[key]; ok && cur == sub {
		delete(s.by, key)
	}
}

// connected reports whether a world is subscribed.
func (s *worldSubscriptions) connected(profile string, worldId int32) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.by[wsubKey{profile: profile, worldId: worldId}] != nil
}

// list returns the worlds that are subscribed, by profile and number.
func (s *worldSubscriptions) list() []wsubKey {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.SortedFunc(maps.Keys(s.by), func(a, b wsubKey) int {
		return cmp.Or(cmp.Compare(a.profile, b.profile), cmp.Compare(a.worldId, b.worldId))
	})
}

// closeAll releases every live subscriber's SubscribeWorldEvents loop
// (closes each done channel) and empties the registry. Mirrors
// (*subscriptions).closeAll — see subscriptions.go for the full
// arch-29.4 rationale (called at service stop; deleting under the lock
// keeps register's close-prior path from double-closing a later
// registration for the same key).
func (s *worldSubscriptions) closeAll() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for k, sub := range s.by {
		close(sub.done)
		delete(s.by, k)
	}
}

// send passes ev to the world (profile, worldId), and reports whether it went
// out on the world's stream before ctx ended.
func (s *worldSubscriptions) send(ctx context.Context, profile string, worldId int32, ev *friendspb.WorldEvent) bool {
	r := relayed{ctx: ctx, ev: ev, sent: make(chan struct{})}
	sub := s.put(wsubKey{profile: profile, worldId: worldId}, r)
	if sub == nil {
		return false
	}
	select {
	case <-r.sent:
		return true
	case <-ctx.Done():
	case <-sub.gone:
	}
	select {
	case <-r.sent: // both at once
		return true
	default:
		return false
	}
}

func (s *worldSubscriptions) put(key wsubKey, r relayed) *worldSubscriber {
	s.mu.Lock()
	defer s.mu.Unlock()
	sub, ok := s.by[key]
	if !ok {
		return nil
	}
	select {
	case sub.ch <- r:
		return sub
	default:
		s.log.Warn("a world does not take its events; its stream is ended",
			slog.String("profile", key.profile), slog.Int("world_id", int(key.worldId)))
		close(sub.done)
		delete(s.by, key)
		return nil
	}
}
