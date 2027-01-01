package world

import (
	"context"
	"errors"
	"fmt"
	"net"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"

	"github.com/goscape/goscape-services/pkg/loginpb"
)

func (a *awayLoginClient) PlayerForceLogout(ctx context.Context, req *loginpb.PlayerForceLogoutRequest) error {
	return a.call(ctx, "take back "+req.Username+" "+req.SessionUuid)
}

// A login that the world turns away is taken back until the login service has
// accepted it. Told once, while the service is away, the character would stay
// logged in there, and could log in nowhere.
func TestTakeLoginBack_UntilItIsAccepted(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		away := newAwayLoginClient(errAway)
		s := newDeliveryServer(t, away)
		s.takeLoginBack("alice", "s1")
		time.Sleep(time.Hour)
		synctest.Wait()
		if attempts, accepted := away.seen(); len(attempts) < 2 || len(accepted) != 0 {
			t.Fatalf("%d attempts, accepted %q, while the login service was away", len(attempts), accepted)
		}
		away.answer(nil)
		time.Sleep(loginRetryMax)
		synctest.Wait()
		if _, accepted := away.seen(); !slices.Equal(accepted, []string{"take back alice s1"}) {
			t.Errorf("accepted %q, want alice's login taken back once", accepted)
		}
	})
}

// A login whose answer never came may have been accepted, so it is taken back.
// One that the service was never asked about has not been, and a player who
// reconnects to this world is still in it.
func TestCallPlayerLoginRPC_TakesBackWhatWasNotAnswered(t *testing.T) {
	unanswered := fmt.Errorf("%w: %w", errLoginUnanswered, status.Error(codes.DeadlineExceeded, "too slow"))
	for _, tc := range []struct {
		name     string
		err      error
		hasSave  bool
		takeBack bool
	}{
		{"no answer", unanswered, false, true},
		{"no answer to a reconnect", unanswered, true, false},
		{"not asked", errAway, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fake := newFakeLoginClient()
			fake.playerLoginErr = tc.err
			c, _ := newClientWithFakeLoginServer(t, fake)
			req := sampleLoginReq(t, c)
			req.HasSave = tc.hasSave
			if _, err := c.callPlayerLoginRPC(req, "test"); err == nil {
				t.Fatal("the login was accepted")
			}
			c.server.saveWg.Wait()
			select {
			case got := <-fake.forceLogoutReqs:
				if !tc.takeBack {
					t.Errorf("taken back: %v", got)
				} else if got.Username != "test" || got.SessionUuid != req.SessionUuid {
					t.Errorf("taken back: %v, want session %s of test", got, req.SessionUuid)
				}
			default:
				if tc.takeBack {
					t.Error("not taken back")
				}
			}
		})
	}
}

type slowLoginServer struct {
	loginpb.UnimplementedLoginServiceServer
}

func (slowLoginServer) PlayerLogin(ctx context.Context, _ *loginpb.PlayerLoginRequest) (*loginpb.PlayerLoginResponse, error) {
	<-ctx.Done()
	return nil, ctx.Err()
}

// The client can tell a login that was not answered from one that nobody was
// asked about.
func TestLoginClient_UnansweredOrNotAsked(t *testing.T) {
	lis := bufconn.Listen(64 * 1024)
	srv := grpc.NewServer()
	loginpb.RegisterLoginServiceServer(srv, slowLoginServer{})
	go func() { _ = srv.Serve(lis) }()
	defer srv.Stop()

	for name, dial := range map[string]func(ctx context.Context, _ string) (net.Conn, error){
		"slow": func(ctx context.Context, _ string) (net.Conn, error) { return lis.DialContext(ctx) },
		"away": func(context.Context, string) (net.Conn, error) { return nil, errors.New("connection refused") },
	} {
		c, err := NewLoginClient("passthrough:///"+name, discardLogger(), grpc.WithContextDialer(dial))
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
		_, err = c.PlayerLogin(ctx, &loginpb.PlayerLoginRequest{Username: "test"})
		cancel()
		if err == nil || errors.Is(err, errLoginUnanswered) != (name == "slow") {
			t.Errorf("%s: %v", name, err)
		}
		if name == "slow" && status.Code(err) == codes.OK {
			t.Errorf("%s: the status is lost: %v", name, err)
		}
	}
}
