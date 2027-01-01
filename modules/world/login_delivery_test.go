package world

import (
	"context"
	"errors"
	"net"
	"slices"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/goscape/goscape-services/pkg/loginpb"
)

// awayLoginClient is a login service that can be away: every call fails with
// err while there is one, and is written down either way.
type awayLoginClient struct {
	*fakeLoginClient

	mu       sync.Mutex
	err      error
	attempts []time.Duration // since start, one for each call
	accepted []string
	start    time.Time
}

func newAwayLoginClient(err error) *awayLoginClient {
	return &awayLoginClient{fakeLoginClient: newFakeLoginClient(), err: err, start: time.Now()}
}

func (a *awayLoginClient) call(ctx context.Context, what string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.attempts = append(a.attempts, time.Since(a.start))
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if a.err != nil {
		return a.err
	}
	a.accepted = append(a.accepted, what)
	return nil
}

func (a *awayLoginClient) answer(err error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.err = err
}

func (a *awayLoginClient) seen() (attempts []time.Duration, accepted []string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return slices.Clone(a.attempts), slices.Clone(a.accepted)
}

func (a *awayLoginClient) PlayerLogout(ctx context.Context, req *loginpb.PlayerLogoutRequest) (*loginpb.PlayerLogoutResponse, error) {
	if err := a.call(ctx, "save "+req.Username+" "+string(req.Save)); err != nil {
		return nil, err
	}
	return &loginpb.PlayerLogoutResponse{Success: true}, nil
}

func (a *awayLoginClient) PlayerBan(ctx context.Context, req *loginpb.PlayerBanRequest) error {
	return a.call(ctx, "ban "+req.Username)
}

func (a *awayLoginClient) PlayerMute(ctx context.Context, req *loginpb.PlayerMuteRequest) error {
	if req.Until.AsTime().After(time.Now()) {
		return a.call(ctx, "mute "+req.Username)
	}
	return a.call(ctx, "unmute "+req.Username)
}

var errAway = status.Error(codes.Unavailable, "connection refused")

// newDeliveryServer is a world as NewServer leaves it, as far as talking to
// the login service goes.
func newDeliveryServer(t *testing.T, lc LoginClient) *Server {
	t.Helper()
	s := newTestServer(t)
	s.loginClient = lc
	s.loginRetryDelay = 2 * time.Second
	s.loginBridgeMod = defaultLoginBridgeMod(s)
	return s
}

// leave has a player leave the world, as removePlayerOnTick does it.
func leave(s *Server, username, save string) {
	s.beginLogoutRequest(username)
	s.saveWg.Go(func() {
		defer s.endLogoutRequest(username)
		s.sendPlayerLogout(username, []byte(save))
	})
}

// The save of a player who has left is kept until the login service has it,
// however long that takes, and until then the player cannot come back with an
// older one (TS World.logoutRequests).
func TestLogoutSaveIsKeptUntilItIsAccepted(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		away := newAwayLoginClient(errAway)
		s := newDeliveryServer(t, away)
		leave(s, "alice", "s1")

		time.Sleep(3 * time.Hour)
		synctest.Wait()
		attempts, accepted := away.seen()
		if len(accepted) != 0 {
			t.Fatalf("accepted while the login service was away: %q", accepted)
		}
		want := []time.Duration{0, 2 * time.Second, 6 * time.Second, 14 * time.Second, 29 * time.Second, 44 * time.Second}
		if !slices.Equal(attempts[:len(want)], want) {
			t.Errorf("attempts at %v, want %v", attempts[:len(want)], want)
		}
		if !s.isUsernameLoggingOut("alice") || s.pendingLogouts() != 1 {
			t.Error("the player could log in again without their save")
		}

		away.answer(nil)
		time.Sleep(loginRetryMax)
		synctest.Wait()
		if _, accepted := away.seen(); !slices.Equal(accepted, []string{"save alice s1"}) {
			t.Errorf("accepted %q, want alice's save once", accepted)
		}
		if s.isUsernameLoggingOut("alice") {
			t.Error("the player still cannot log in although their save has arrived")
		}
	})
}

// What the login service refuses for what it says would be refused forever.
func TestLogoutSaveIsNotRepeatedWhenItIsRefused(t *testing.T) {
	for _, code := range []codes.Code{codes.NotFound, codes.InvalidArgument} {
		synctest.Test(t, func(t *testing.T) {
			away := newAwayLoginClient(status.Error(code, "no"))
			s := newDeliveryServer(t, away)
			leave(s, "alice", "s1")
			s.saveWg.Wait()
			if attempts, _ := away.seen(); len(attempts) != 1 {
				t.Errorf("%v: %d attempts, want 1", code, len(attempts))
			}
		})
	}
}

// Everything else can pass, a wrong token and an error of no known kind too.
func TestLogoutSaveIsRepeatedWhateverTheTrouble(t *testing.T) {
	for _, err := range []error{errors.New("?"), context.DeadlineExceeded, status.Error(codes.Internal, "write save: disk full"), status.Error(codes.Unauthenticated, "token")} {
		synctest.Test(t, func(t *testing.T) {
			away := newAwayLoginClient(err)
			s := newDeliveryServer(t, away)
			leave(s, "alice", "s1")
			time.Sleep(time.Minute)
			away.answer(nil)
			time.Sleep(loginRetryMax)
			synctest.Wait()
			if _, accepted := away.seen(); len(accepted) != 1 {
				t.Errorf("%v: accepted %q, want the save", err, accepted)
			}
		})
	}
}

// A world that is told to stop does not sit out a pause, and tries at the
// shortest pace from then on. Once its time is over it gives up.
func TestLogoutSaveWhileTheWorldStops(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		away := newAwayLoginClient(errAway)
		s := newDeliveryServer(t, away)
		leave(s, "alice", "s1")
		time.Sleep(30 * time.Second) // the next attempt would be at 44s

		close(s.quit)
		synctest.Wait()
		time.Sleep(5 * time.Second)
		synctest.Wait()
		attempts, _ := away.seen()
		want := []time.Duration{30 * time.Second, 32 * time.Second, 34 * time.Second}
		if got := attempts[len(attempts)-3:]; !slices.Equal(got, want) {
			t.Errorf("the last attempts were at %v, want %v", got, want)
		}

		began := time.Now()
		s.waitForSaveFlush(20 * time.Second)
		if took := time.Since(began); took != 20*time.Second {
			t.Errorf("waited %v for saves that do not arrive, want 20s", took)
		}
		s.bridgesCancel()
		s.saveWg.Wait() // hangs if it does not give up
	})
}

// The same, and the login service comes back in time: the world is held up no
// longer than it takes.
func TestStoppingWaitsForTheLoginService(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		away := newAwayLoginClient(errAway)
		s := newDeliveryServer(t, away)
		close(s.quit)
		leave(s, "alice", "s1")
		s.loginBridgeMod.NotifyPlayerBan("staff", "bob", time.Now().Add(time.Hour))
		time.AfterFunc(25*time.Second, func() { away.answer(nil) })

		began := time.Now()
		s.waitForSaveFlush(time.Minute)
		if took := time.Since(began); took < 25*time.Second || took > 27*time.Second {
			t.Errorf("waited %v, want until just after the login service was back at 25s", took)
		}
		_, accepted := away.seen()
		slices.Sort(accepted)
		if !slices.Equal(accepted, []string{"ban bob", "save alice s1"}) {
			t.Errorf("accepted %q, want the save and the ban", accepted)
		}
	})
}

// Bans and mutes arrive too, and in the order in which they were given.
func TestBansAndMutesArriveInOrder(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		away := newAwayLoginClient(errAway)
		s := newDeliveryServer(t, away)
		s.loginBridgeMod.NotifyPlayerMute("staff", "alice", time.Now().Add(100*time.Hour))
		time.Sleep(time.Hour)
		if _, accepted := away.seen(); len(accepted) != 0 {
			t.Fatalf("accepted while the login service was away: %q", accepted)
		}
		// The login service is back, and the mute is still in a pause: what
		// comes now would overtake it.
		away.answer(nil)
		s.loginBridgeMod.NotifyPlayerMute("staff", "alice", time.Now())
		s.loginBridgeMod.NotifyPlayerBan("staff", "bob", time.Now().Add(100*time.Hour))
		time.Sleep(loginRetryMax)
		synctest.Wait()
		if _, accepted := away.seen(); !slices.Equal(accepted, []string{"mute alice", "unmute alice", "ban bob"}) {
			t.Errorf("accepted %q", accepted)
		}
	})
}

// One that is refused does not hold up those after it.
func TestARefusedBanHoldsUpNothing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		away := newAwayLoginClient(status.Error(codes.InvalidArgument, "no"))
		s := newDeliveryServer(t, away)
		s.loginBridgeMod.NotifyPlayerBan("staff", "alice", time.Now().Add(time.Hour))
		synctest.Wait()
		away.answer(nil)
		s.loginBridgeMod.NotifyPlayerBan("staff", "bob", time.Now().Add(time.Hour))
		synctest.Wait()
		if _, accepted := away.seen(); !slices.Equal(accepted, []string{"ban bob"}) {
			t.Errorf("accepted %q, want the ban of bob", accepted)
		}
	})
}

// A world that is told to reboot stays until the login service has every save
// (TS World.ts:1227-1231), and does not spin while it waits.
func TestRebootWaitsForTheSaves(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		away := newAwayLoginClient(errAway)
		s := newDeliveryServer(t, away)
		leave(s, "alice", "s1")
		s.shutdownTick = 100
		for s.currentTick = 100; s.currentTick < 200; s.currentTick++ {
			s.processShutdown()
			if s.shutdownGraceful {
				t.Fatalf("exited at tick %d with a save outstanding", s.currentTick)
			}
			if s.tickRate != defaultTickRate {
				t.Fatalf("tick rate %v at tick %d while only a save is left, want %v", s.tickRate, s.currentTick, defaultTickRate)
			}
		}
		away.answer(nil)
		time.Sleep(loginRetryMax)
		synctest.Wait()
		s.processShutdown()
		if !s.shutdownGraceful {
			t.Error("still there although every save has arrived")
		}
	})
}

// An operator can give up on the saves that are left (TS RELAY_CLEARLOGOUTS).
// Bans are not part of that, nor is what comes after it.
func TestClearLogouts(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		away := newAwayLoginClient(errAway)
		s := newDeliveryServer(t, away)
		leave(s, "alice", "s1")
		s.loginBridgeMod.NotifyPlayerBan("staff", "bob", time.Now().Add(time.Hour))
		time.Sleep(time.Minute)

		s.ClearLogouts()
		s.drainRelayActions()
		synctest.Wait()
		if s.pendingLogouts() != 0 || s.isUsernameLoggingOut("alice") {
			t.Error("the player still cannot log in")
		}
		leave(s, "carol", "s2")
		away.answer(nil)
		time.Sleep(loginRetryMax)
		synctest.Wait()
		_, accepted := away.seen()
		slices.Sort(accepted)
		if !slices.Equal(accepted, []string{"ban bob", "save carol s2"}) {
			t.Errorf("accepted %q", accepted)
		}
	})
}

// logoutService is a login service on a real connection.
type logoutService struct {
	loginpb.UnimplementedLoginServiceServer
	saves chan string
}

func (l *logoutService) PlayerLogout(_ context.Context, req *loginpb.PlayerLogoutRequest) (*loginpb.PlayerLogoutResponse, error) {
	l.saves <- string(req.Save)
	return &loginpb.PlayerLogoutResponse{Success: true}, nil
}

// The same over a real connection, with a login service that goes away and
// comes back at its address.
func TestLogoutSaveArrivesAfterARestart(t *testing.T) {
	service := &logoutService{saves: make(chan string, 4)}
	serve := func(addr string) (*grpc.Server, string) {
		lis, err := net.Listen("tcp", addr)
		if err != nil {
			t.Fatal(err)
		}
		srv := grpc.NewServer()
		loginpb.RegisterLoginServiceServer(srv, service)
		go srv.Serve(lis)
		return srv, lis.Addr().String()
	}
	srv, addr := serve("127.0.0.1:0")
	lc, err := NewLoginClient(addr, discardLogger())
	if err != nil {
		t.Fatal(err)
	}
	defer lc.Close()
	s := newDeliveryServer(t, lc)
	s.loginRetryDelay = 20 * time.Millisecond

	leave(s, "alice", "s1")
	s.saveWg.Wait()
	srv.Stop()
	leave(s, "bob", "s2")
	time.Sleep(100 * time.Millisecond)
	if !s.isUsernameLoggingOut("bob") {
		t.Fatal("gave up on the save while the login service was away")
	}
	srv, _ = serve(addr)
	defer srv.Stop()
	s.waitForSaveFlush(20 * time.Second)
	close(service.saves)
	var got []string
	for save := range service.saves {
		got = append(got, save)
	}
	if !slices.Equal(got, []string{"s1", "s2"}) {
		t.Errorf("saves that arrived: %q, want s1 and s2", got)
	}
}
