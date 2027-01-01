package friends

import (
	"context"
	"log/slog"
	"slices"
	"sync"

	"github.com/zsrv/goscape/pkg/friendspb"
)

// maxWaitingMessages is how many private messages wait for a player whose
// world does not take them. One more than that is lost, with a line in the log.
const maxWaitingMessages = 256

// subKey is the composite key for the subscriptions registry.
// Rev-244 multi-profile: the same username37 may be live under two
// profiles simultaneously (socketByWorld[profile][world] at
// FriendServer.ts:69-75), so profile must be part of the key.
type subKey struct {
	profile    string
	username37 uint64
}

// subscriber is a single open SubscribeUpdates stream for one
// (profile, worldId, username37) triple. RPC handlers put in what the player
// is to be told, and never wait for it; the goroutine of the gRPC stream sends
// it (serve). done is closed when another stream takes its place, or the
// service stops.
//
// What waits is bounded by itself: a friend waits once, however often
// something about them changes, and messages have a limit.
type subscriber struct {
	profile    string
	worldId    int32
	username37 uint64
	done       chan struct{}

	wake     chan struct{} // holds one: there is something in waiting
	mu       sync.Mutex
	waiting  []news
	messages int // of those in waiting
}

// news is one thing to tell a player: a private message, or that something
// about a friend may have changed. In which world the friend is now is looked
// up only when it is sent. What is told last is right then, in whatever order
// two worlds told us of the friend.
type news struct {
	message *friendspb.PrivateMessageDelivery
	friend  uint64
	visible bool // may this player see where the friend is
}

func newSubscriber(profile string, worldId int32, username37 uint64) *subscriber {
	return &subscriber{
		profile:    profile,
		worldId:    worldId,
		username37: username37,
		done:       make(chan struct{}),
		wake:       make(chan struct{}, 1),
	}
}

// put takes n up, and reports whether there was room for it.
func (s *subscriber) put(n news) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if n.message != nil {
		if s.messages >= maxWaitingMessages {
			return false
		}
		s.messages++
	} else if i := slices.IndexFunc(s.waiting, func(w news) bool { return w.message == nil && w.friend == n.friend }); i >= 0 {
		s.waiting[i] = n
		return true
	}
	s.waiting = append(s.waiting, n)
	select {
	case s.wake <- struct{}{}:
	default: // it has been told already
	}
	return true
}

// take returns everything that waits.
func (s *subscriber) take() []news {
	s.mu.Lock()
	defer s.mu.Unlock()
	all := s.waiting
	s.waiting, s.messages = nil, 0
	return all
}

// serve sends what the player is to be told until ctx ends, the subscriber is
// replaced, or sending fails. world says where a player is, 0 for nowhere.
func (s *subscriber) serve(ctx context.Context, send func(*friendspb.FriendsUpdate) error, world func(uint64) int32) error {
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-s.done:
			return nil
		case <-s.wake:
		}
		for _, n := range s.take() {
			u := &friendspb.FriendsUpdate{}
			if n.message != nil {
				u.Update = &friendspb.FriendsUpdate_PrivateMessage{PrivateMessage: n.message}
			} else {
				entry := &friendspb.FriendEntry{Username37: n.friend}
				if n.visible {
					entry.WorldId = world(n.friend)
				}
				u.Update = &friendspb.FriendsUpdate_Friendlist{Friendlist: &friendspb.FriendlistUpdate{Entries: []*friendspb.FriendEntry{entry}}}
			}
			if err := send(u); err != nil {
				return err
			}
		}
	}
}

// subscriptions is the per-(profile, player) subscriber registry.
// All methods are goroutine-safe.
type subscriptions struct {
	mu  sync.Mutex
	by  map[subKey]*subscriber
	log *slog.Logger
}

func newSubscriptions(log *slog.Logger) *subscriptions {
	return &subscriptions{
		by:  make(map[subKey]*subscriber),
		log: log,
	}
}

// register installs sub under its (profile, username37) key. If a prior
// subscriber exists for the same key, it is kicked (its done is closed)
// before sub replaces it. Generalizes TS FriendServer.initializeWorld
// terminate-then-replace (FriendServer.ts:412-419) from per-world to
// per-(profile, player).
func (s *subscriptions) register(sub *subscriber) {
	key := subKey{profile: sub.profile, username37: sub.username37}
	s.mu.Lock()
	defer s.mu.Unlock()
	if prior, ok := s.by[key]; ok {
		close(prior.done)
	}
	s.by[key] = sub
}

// deregister removes sub from the registry IFF it is still the
// currently registered subscriber for its (profile, username37) key
// (a rapid re-login may have replaced it under register).
func (s *subscriptions) deregister(sub *subscriber) {
	key := subKey{profile: sub.profile, username37: sub.username37}
	s.mu.Lock()
	defer s.mu.Unlock()
	if cur, ok := s.by[key]; ok && cur == sub {
		delete(s.by, key)
	}
}

// closeAll releases every live subscriber's SubscribeUpdates loop (closes
// each done channel) and empties the registry. Called at service stop
// (Friends.running's ctx.Done path) so gRPC's GracefulStop is not held
// open by streams that only a client would otherwise end — arch-29.4.
// Deleting each entry while under the lock is what keeps register's
// close-prior path from double-closing: once closeAll has run, the
// registry holds none of these subscribers, so a later register for the
// same key finds nothing to close.
func (s *subscriptions) closeAll() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for k, sub := range s.by {
		close(sub.done)
		delete(s.by, k)
	}
}

func (s *subscriptions) get(profile string, username37 uint64) *subscriber {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.by[subKey{profile: profile, username37: username37}]
}

// listening returns those of the players who have an open stream.
func (s *subscriptions) listening(profile string, players []uint64) []uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.DeleteFunc(slices.Clone(players), func(p uint64) bool {
		_, ok := s.by[subKey{profile: profile, username37: p}]
		return !ok
	})
}

// friend tells the player that something about a friend may have changed, and
// whether the player may see where the friend is.
func (s *subscriptions) friend(profile string, username37, friend uint64, visible bool) {
	if sub := s.get(profile, username37); sub != nil {
		sub.put(news{friend: friend, visible: visible})
	}
}

// message hands the player a private message.
func (s *subscriptions) message(profile string, username37 uint64, m *friendspb.PrivateMessageDelivery) {
	if sub := s.get(profile, username37); sub != nil && !sub.put(news{message: m}) {
		s.log.Warn("a private message was lost: the world of its recipient does not take them",
			slog.String("profile", profile), slog.Int("world_id", int(sub.worldId)), slog.Uint64("username37", username37))
	}
}
