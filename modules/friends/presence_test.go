package friends

import (
	"slices"
	"testing"
	"time"

	"github.com/zsrv/goscape/pkg/friendspb"
	"github.com/zsrv/goscape/pkg/gamedb"
)

// stage is a friends service, and the player 100, who has everybody else on the
// friend list.
type stage struct {
	t  *testing.T
	db *gamedb.DB
	h  *handler
}

func newStage(t *testing.T, friends ...uint64) *stage {
	s := &stage{t: t, db: createTestDB(t)}
	s.restart()
	seedAccount(t, s.db, 100)
	for _, f := range friends {
		seedAccount(t, s.db, f)
		if err := s.h.repo().AddFriend(t.Context(), 291, 100, f); err != nil {
			t.Fatal(err)
		}
	}
	return s
}

// restart starts the service anew, which then knows nothing but its database.
func (s *stage) restart() {
	log := noopLogger()
	h := &handler{repos: newRepositories(s.db), subs: newSubscriptions(log), worldSubs: newWorldSubscriptions(log),
		cfg: Config{WorldPlayerLimit: 3, Profile: "main"}, log: log, away: time.Hour}
	s.h = h
	s.t.Cleanup(h.background.stop)
}

func (s *stage) connect(world int32, players ...uint64) {
	s.t.Helper()
	req := &friendspb.WorldConnectRequest{WorldId: world, Profile: "main", Revision: 291}
	for _, p := range players {
		req.Players = append(req.Players, &friendspb.OnlinePlayer{Username37: p})
	}
	if _, err := s.h.WorldConnect(s.t.Context(), req); err != nil {
		s.t.Fatal(err)
	}
}

func (s *stage) login(world int32, player uint64) {
	s.t.Helper()
	if r, err := s.h.PlayerLogin(s.t.Context(), &friendspb.PlayerLoginRequest{WorldId: world, Profile: "main", Username37: player}); err != nil || !r.Accepted {
		s.t.Fatal(r, err)
	}
}

func (s *stage) logout(world int32, player uint64) {
	s.t.Helper()
	if _, err := s.h.PlayerLogout(s.t.Context(), &friendspb.PlayerLogoutRequest{WorldId: world, Profile: "main", Username37: player}); err != nil {
		s.t.Fatal(err)
	}
}

// watch opens the stream of player 100 and returns what it says of friends:
// first the whole list, then each change.
func (s *stage) watch() *testStream {
	s.t.Helper()
	stream := newTestStream(s.t)
	done := make(chan error, 1)
	h := s.h
	go func() {
		done <- h.SubscribeUpdates(&friendspb.SubscribeUpdatesRequest{WorldId: 9, Profile: "main", Username37: 100}, stream)
	}()
	s.t.Cleanup(func() { stream.cancel(); <-done })
	return stream
}

// told reads from the stream until it has said that each friend is where want
// has them.
func (s *stage) told(stream *testStream, want map[uint64]int32) {
	s.t.Helper()
	for got := map[uint64]int32{}; ; {
		for _, e := range stream.recvWithin(s.t, 5*time.Second).GetFriendlist().GetEntries() {
			got[e.Username37] = e.WorldId
		}
		if len(got) < len(want) {
			continue
		}
		all := true
		for f, w := range want {
			all = all && got[f] == w
		}
		if all {
			return
		}
	}
}

// After a restart of the friends service the worlds say who is in them, and
// after one of a world it says that nobody is.
func TestWorldConnect_SaysWhoIsThere(t *testing.T) {
	s := newStage(t, 200, 300)
	s.connect(1)
	s.login(1, 200)
	s.login(2, 300)
	s.told(s.watch(), map[uint64]int32{200: 1, 300: 2})

	s.restart()
	stream := s.watch()
	s.told(stream, map[uint64]int32{200: 0, 300: 0})
	s.connect(1, 200)
	s.connect(2, 300)
	s.told(stream, map[uint64]int32{200: 1, 300: 2})
	s.connect(1)
	s.told(stream, map[uint64]int32{200: 0})
	s.told(s.watch(), map[uint64]int32{200: 0, 300: 2})
}

func TestReplaceWorld(t *testing.T) {
	r, _ := newTestRepo(t)
	list := func(players ...uint64) (all []*friendspb.OnlinePlayer) {
		for _, p := range players {
			all = append(all, &friendspb.OnlinePlayer{Username37: p, PrivateChat: int32(p % 2), StaffLvl: 9})
		}
		return all
	}
	connected := func(w int32) bool { return w == 2 }
	check := func(what string, changed []uint64, want ...uint64) {
		t.Helper()
		if !slices.Equal(changed, want) {
			t.Errorf("%s: changed %d, want %d", what, changed, want)
		}
	}
	check("at first", r.ReplaceWorld(1, 4, list(12, 10, 11), connected), 12, 10, 11)
	check("the same again", r.ReplaceWorld(1, 4, list(12, 10, 11), connected))
	r.SetChatMode(10, 2)
	check("another chat mode", r.ReplaceWorld(1, 4, list(12, 10, 11), connected), 10)
	check("one came and two went", r.ReplaceWorld(1, 4, list(13, 10), connected), 13, 11, 12)
	if got := r.PlacedAmong([]uint64{10, 11, 12, 13}); !slices.Equal(got, []Placement{{1, 13}, {1, 10}}) {
		t.Errorf("placed %v", got)
	}
	if r.GetChatMode(13) != 1 || r.GetChatMode(10) != 0 {
		t.Error("the chat modes are not those of the list")
	}

	// 20 and 21 are in other worlds, and only world 2 is connected.
	r.InitializeWorld(2, 4)
	r.InitializeWorld(3, 4)
	r.Register(2, 20, 0, 0)
	r.Register(3, 21, 0, 0)
	check("somebody is elsewhere", r.ReplaceWorld(1, 4, list(13, 10, 20, 21), connected), 21)
	if r.GetWorld(20) != 2 || r.GetWorld(21) != 1 {
		t.Errorf("20 is in %d and 21 in %d", r.GetWorld(20), r.GetWorld(21))
	}
	if got := r.PlacedAmong([]uint64{21}); !slices.Equal(got, []Placement{{1, 21}}) {
		t.Errorf("21 is at %v", got)
	}

	// No more than the limit, and there is room again for as many as are missing.
	check("too many", r.ReplaceWorld(1, 2, list(10, 13, 21), connected), 21)
	if r.Register(1, 30, 0, 0) {
		t.Error("a player was let into a full world")
	}
	check("nobody", r.ReplaceWorld(1, 2, nil, connected), 10, 13)
	if !r.Register(1, 30, 0, 0) || !r.Register(1, 31, 0, 0) || r.Register(1, 32, 0, 0) {
		t.Error("the world does not have room for two")
	}
}

// Who leaves one world for another may be reported by the second first.
func TestPlayerLogout_OfTheWorldBefore(t *testing.T) {
	s := newStage(t, 200)
	s.login(1, 200)
	s.login(2, 200)
	s.logout(1, 200)
	s.told(s.watch(), map[uint64]int32{200: 2})
	s.logout(2, 200)
	s.told(s.watch(), map[uint64]int32{200: 0})
}

// A world that is gone for good does not keep its players online, and one that
// is back in time does.
func TestWorldEvents_Away(t *testing.T) {
	s := newStage(t, 200)
	events := func(world int32) (end func()) {
		srv := newFakeWorldEventsServerStream(t)
		done := make(chan error, 1)
		go func() {
			done <- s.h.SubscribeWorldEvents(&friendspb.SubscribeWorldEventsRequest{WorldId: world, Profile: "main"}, srv)
		}()
		waitFor(t, func() bool { return s.h.worldSubs.connected("main", world) })
		return func() { srv.cancel(); <-done }
	}
	s.connect(1, 200)
	stream := s.watch()
	s.told(stream, map[uint64]int32{200: 1})

	s.h.away = 500 * time.Millisecond
	end := events(1)
	end()
	end = events(1) // at once again
	time.Sleep(2 * s.h.away)
	stream = s.watch()
	s.told(stream, map[uint64]int32{200: 1})
	end()
	s.told(stream, map[uint64]int32{200: 0})
}
