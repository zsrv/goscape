package friends

import (
	"context"
	"net"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"

	"github.com/zsrv/goscape/pkg/friendspb"
	"github.com/zsrv/goscape/pkg/grpcauth"
)

const internalTestToken = "0123456789abcdef0123456789abcdef"

// startTokenServer runs the friends gRPC server with the shared secret set
// and returns its address and its world subscriptions.
func startTokenServer(t *testing.T) (string, *worldSubscriptions) {
	t.Helper()
	db := createTestDB(t)
	log := noopLogger()
	worldSubs := newWorldSubscriptions(log)
	cfg := Config{Profile: "main", WorldPlayerLimit: 100, InternalToken: internalTestToken}
	srv := newGRPCServer(cfg, newRepositories(db), newSubscriptions(log), worldSubs, log)

	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	go func() { _ = srv.serve(lis) }()
	t.Cleanup(srv.server.Stop)
	return lis.Addr().String(), worldSubs
}

func dialFriends(t *testing.T, addr, token string) friendspb.FriendsServiceClient {
	t.Helper()
	opts := append([]grpc.DialOption{grpc.WithTransportCredentials(insecure.NewCredentials())}, grpcauth.DialOptions(token)...)
	conn, err := grpc.NewClient(addr, opts...)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	t.Cleanup(func() { conn.Close() })
	return friendspb.NewFriendsServiceClient(conn)
}

// The Relay* RPCs forward a staff action to whichever world the request
// names. A caller that cannot present the shared secret must not get one
// through: not the kick, not the shutdown, not a queued script.
func TestRelayRPCsNeedTheInternalToken(t *testing.T) {
	addr, worldSubs := startTokenServer(t)

	// A world that DID authenticate is listening for its control events.
	world := dialFriends(t, addr, internalTestToken)
	// The world's stream carries a deadline like the stranger's below: a Recv
	// on a stream the server never writes to would otherwise wait for the test
	// binary's own timeout.
	worldCtx, cancelWorld := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancelWorld()
	events, err := world.SubscribeWorldEvents(worldCtx, &friendspb.SubscribeWorldEventsRequest{WorldId: 1, Profile: "main"})
	if err != nil {
		t.Fatalf("SubscribeWorldEvents: %v", err)
	}
	waitFor(t, func() bool {
		worldSubs.mu.Lock()
		defer worldSubs.mu.Unlock()
		return len(worldSubs.by) == 1
	})

	stranger := dialFriends(t, addr, "")
	ctx := t.Context()
	calls := map[string]func() error{
		"RelayMute": func() error {
			_, err := stranger.RelayMute(ctx, &friendspb.RelayMuteRequest{TargetWorldId: 1, Username37: 42, MutedUntilMs: 1, Profile: "main"})
			return err
		},
		"RelayKick": func() error {
			_, err := stranger.RelayKick(ctx, &friendspb.RelayKickRequest{TargetWorldId: 1, Username37: 42, Profile: "main"})
			return err
		},
		"RelayShutdown": func() error {
			_, err := stranger.RelayShutdown(ctx, &friendspb.RelayShutdownRequest{TargetWorldId: 1, DurationTicks: 1, Profile: "main"})
			return err
		},
		"RelayBroadcast": func() error {
			_, err := stranger.RelayBroadcast(ctx, &friendspb.RelayBroadcastRequest{TargetWorldId: 1, Message: "x", Profile: "main"})
			return err
		},
		"RelayTrack": func() error {
			_, err := stranger.RelayTrack(ctx, &friendspb.RelayTrackRequest{TargetWorldId: 1, Username37: 42, Profile: "main"})
			return err
		},
		"RelayReload": func() error {
			_, err := stranger.RelayReload(ctx, &friendspb.RelayReloadRequest{TargetWorldId: 1, Profile: "main"})
			return err
		},
		"RelayClearLogins": func() error {
			_, err := stranger.RelayClearLogins(ctx, &friendspb.RelayClearLoginsRequest{TargetWorldId: 1, Profile: "main"})
			return err
		},
		"RelayClearLogouts": func() error {
			_, err := stranger.RelayClearLogouts(ctx, &friendspb.RelayClearLogoutsRequest{TargetWorldId: 1, Profile: "main"})
			return err
		},
		"RelayQueueScript": func() error {
			_, err := stranger.RelayQueueScript(ctx, &friendspb.RelayQueueScriptRequest{TargetWorldId: 1, Profile: "main"})
			return err
		},
		"ListWorlds": func() error {
			_, err := stranger.ListWorlds(ctx, &friendspb.ListWorldsRequest{})
			return err
		},
		"WorldConnect": func() error {
			_, err := stranger.WorldConnect(ctx, &friendspb.WorldConnectRequest{WorldId: 2, Profile: "main"})
			return err
		},
	}
	for name, call := range calls {
		if err := call(); status.Code(err) != codes.Unauthenticated {
			t.Errorf("%s without the token: got %v, want Unauthenticated", name, err)
		}
	}

	// The stranger's stream is refused too. The deadline is for a server
	// that wrongly accepts it: Recv would then wait for an event forever.
	streamCtx, cancelStream := context.WithTimeout(ctx, 5*time.Second)
	defer cancelStream()
	strangerEvents, err := stranger.SubscribeWorldEvents(streamCtx, &friendspb.SubscribeWorldEventsRequest{WorldId: 3, Profile: "main"})
	if err == nil {
		_, err = strangerEvents.Recv()
	}
	if status.Code(err) != codes.Unauthenticated {
		t.Errorf("SubscribeWorldEvents without the token: got %v, want Unauthenticated", err)
	}

	// Nothing the stranger sent reached the world: the first event the world
	// sees is the one an authenticated caller relays now.
	if _, err := world.RelayBroadcast(ctx, &friendspb.RelayBroadcastRequest{TargetWorldId: 1, Message: "from a world", Profile: "main"}); err != nil {
		t.Fatalf("RelayBroadcast with the token: %v", err)
	}
	ev, err := events.Recv()
	if err != nil {
		t.Fatalf("Recv: %v", err)
	}
	if b := ev.GetBroadcast(); b == nil || b.Message != "from a world" {
		t.Fatalf("first event the world received = %v, want the authenticated broadcast", ev)
	}
}
