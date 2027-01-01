package world

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/goscape/goscape-services/modules/friends"
	"github.com/goscape/goscape-services/pkg/friendspb"
	jstring "github.com/goscape/goscape-services/pkg/util/jstring"
	"github.com/goscape/goscape-services/pkg/util/testport"
)

// orderedFriendsClient writes down the calls about who is in the world, in the
// order in which they come.
type orderedFriendsClient struct {
	*fakeFriendsClient
	mu    sync.Mutex
	calls []string
	err   error // what WorldConnect answers
}

func (c *orderedFriendsClient) add(call string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.calls = append(c.calls, call)
}

func (c *orderedFriendsClient) seen() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.calls)
}

func (c *orderedFriendsClient) WorldConnect(_ context.Context, _ int32, _ string, players []*friendspb.OnlinePlayer) error {
	call := "world:"
	for _, p := range players {
		call += " " + jstring.FromBase37(p.Username37) + "/" + strconv.Itoa(int(p.PrivateChat)) + "/" + strconv.Itoa(int(p.StaffLvl))
	}
	c.add(call)
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.err
}

func (c *orderedFriendsClient) PlayerLogin(_ context.Context, req *friendspb.PlayerLoginRequest, _ func(bool)) {
	c.add("in " + jstring.FromBase37(req.Username37))
}

func (c *orderedFriendsClient) PlayerLogout(_ context.Context, req *friendspb.PlayerLogoutRequest) {
	c.add("out " + jstring.FromBase37(req.Username37))
}

// Who is in the world is said as the tick finds it, and in order with the
// logins and the logouts: one that came before is in the list, and one that
// comes after is not undone by it.
func TestAnnounceWorld_InOrderWithLoginsAndLogouts(t *testing.T) {
	s := newTestServer(t)
	fc := &orderedFriendsClient{fakeFriendsClient: newFakeFriendsClient()}
	s.friendsClient = fc

	alice, _ := inWorldPlayer(t, s, "alice")
	alice.privateChat, alice.staffModLevel = 1, 2
	s.announceWorld(func(err error) { t.Error(err) }) // asked for now, done by the next tick
	bob, _ := inWorldPlayer(t, s, "bob")
	s.drainRelayActions()
	s.removePlayerOnTick(bob)

	want := []string{"in alice", "in bob", "world: alice/1/2 bob/0/0", "out bob"}
	deadline := time.Now().Add(5 * time.Second)
	for len(fc.seen()) < len(want) && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if got := fc.seen(); !slices.Equal(got, want) {
		t.Errorf("the friends service was told %q, want %q", got, want)
	}
}

// Each time that the stream of a world's events has been opened, the friends
// service is told who is in the world; and if it cannot be told, the stream is
// opened anew, so that it is tried again.
func TestWorldEventsSubscriber_SaysWhoIsThere(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fake := newFakeFriendsClient()
		sub := newWorldEventsSubscriber(fake, 7, "main", newRecordingWorldEventsDispatcher(), discardLogger())
		var failures []func(error)
		sub.announce = func(failed func(error)) { failures = append(failures, failed) }

		ctx, cancel := context.WithCancel(t.Context())
		go sub.run(ctx)
		synctest.Wait()
		if len(failures) != 1 {
			t.Fatalf("said %d times with the first stream, want once", len(failures))
		}
		time.Sleep(time.Hour)
		synctest.Wait()
		if len(failures) != 1 {
			t.Fatalf("said %d times although the stream is still open, want once", len(failures))
		}
		failures[0](errors.New("connection refused"))
		time.Sleep(2 * worldEventsSubscriberBackoffMin)
		synctest.Wait()
		if len(failures) != 2 {
			t.Fatalf("said %d times after the service had not got it, want twice", len(failures))
		}
		close(fake.lastWorldStream.recv) // the service is restarted
		time.Sleep(4 * worldEventsSubscriberBackoffMin)
		synctest.Wait()
		if len(failures) != 3 {
			t.Fatalf("said %d times after the service had gone, want three times", len(failures))
		}
		cancel()
		synctest.Wait()
	})
}

// A friends service that is restarted knows who is online as soon as the world
// is connected to it again, and a world that is restarted leaves nobody behind.
func TestFriendsServiceRestarted_PlayersAreStillOnline(t *testing.T) {
	alice, bob := jstring.ToBase37("alice"), jstring.ToBase37("bob")
	log := discardLogger()
	port := testport.Free(t)
	dbCfg := newFriendsDBCfg(t, log, "", alice, bob)
	start := func() (stop func()) {
		svc, err := friends.New(friends.Config{
			Profile: "main", GRPCListenAddress: "127.0.0.1", GRPCListenPort: port,
			WorldPlayerLimit: 100, Enable: true, GracefulShutdownTimeout: time.Second,
		}, dbCfg, log)
		if err != nil {
			t.Fatal(err)
		}
		if err := svc.StartAsync(context.Background()); err != nil {
			t.Fatal(err)
		}
		if err := svc.AwaitRunning(t.Context()); err != nil {
			t.Fatal(err)
		}
		return sync.OnceFunc(func() { svc.StopAsync(); _ = svc.AwaitTerminated(context.Background()) })
	}
	client, err := NewFriendsClient("127.0.0.1:"+strconv.Itoa(port), log)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()

	// runWorld is world 10 with players in it. It ticks until it is stopped.
	runWorld := func(players ...string) (stop func()) {
		s := newTestServer(t)
		s.cfg.NodeID, s.cfg.NodeProfile = 10, "main"
		s.friendsClient = client
		s.friendsDispatcher = newEmitFriendsDispatcher(s, log)
		for _, name := range players {
			inWorldPlayer(t, s, name)
		}
		ctx, cancel := context.WithCancel(t.Context())
		var running sync.WaitGroup
		running.Go(func() {
			for ctx.Err() == nil {
				s.drainRelayActions()
				time.Sleep(time.Millisecond)
			}
		})
		s.startWorldEventsSubscriber()
		return sync.OnceFunc(func() { s.worldEventsCancel(); cancel(); running.Wait() })
	}
	// bobIs waits until alice, who is a friend of bob, is told that bob is on world.
	bobIs := func(when string, world int32) {
		t.Helper()
		var last any
		for deadline := time.Now().Add(20 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
			ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
			stream, err := client.SubscribeUpdates(ctx, &friendspb.SubscribeUpdatesRequest{WorldId: 10, Username37: alice, Profile: "main"})
			for err == nil {
				var up *friendspb.FriendsUpdate
				if up, err = stream.Recv(); err != nil {
					break
				}
				for _, f := range up.GetFriendlist().GetEntries() {
					last = f
					if f.Username37 == bob && f.WorldId == world {
						cancel()
						return
					}
				}
			}
			cancel()
		}
		t.Fatalf("%s: alice sees %v, want bob on world %d", when, last, world)
	}

	stop := start()
	defer func() { stop() }()
	stopWorld := runWorld("alice", "bob")
	defer func() { stopWorld() }()
	client.FriendlistAdd(t.Context(), &friendspb.FriendlistAddRequest{WorldId: 10, Profile: "main", Username37: alice, TargetUsername37: bob, Revision: 1})
	bobIs("at first", 10)

	stop()
	stop = start()
	bobIs("after the friends service was restarted", 10)

	stopWorld()
	stopWorld = runWorld()
	bobIs("after the world was restarted", 0)
}
