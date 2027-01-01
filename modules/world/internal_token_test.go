package world

import (
	"context"
	"net"
	"path/filepath"
	"strconv"
	"testing"
	"time"
	"uuid"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/goscape/goscape-services/modules/friends"
	"github.com/goscape/goscape-services/modules/login"
	"github.com/goscape/goscape-services/pkg/loginpb"
	"github.com/goscape/goscape-services/pkg/util/testport"
)

const internalTestToken = "0123456789abcdef0123456789abcdef"

// TestInternalToken_WorldToLoginAndFriends runs a real login module and a
// real friends module that both ask for the shared secret, and dials them
// with the very options New builds from the world's config. A world holding
// the secret works as before; one without it is refused on every RPC.
func TestInternalToken_WorldToLoginAndFriends(t *testing.T) {
	log := discardLogger()
	dbCfg := newFriendsDBCfg(t, log, filepath.Join(t.TempDir(), "central.db"))

	loginPort, friendsPort := testport.Free(t), testport.Free(t)
	loginSvc, err := login.New(login.Config{
		GRPCListenAddress: "127.0.0.1",
		GRPCListenPort:    loginPort,
		SavePath:          t.TempDir(),
		AutoRegister:      true,
		BCryptCost:        4,
		Enable:            true,
		AuthMode:          login.AuthModeLocal,
		InternalToken:     internalTestToken,
	}, dbCfg, log)
	if err != nil {
		t.Fatalf("login.New: %v", err)
	}
	friendsSvc, err := friends.New(friends.Config{
		Profile:                 "main",
		GRPCListenAddress:       "127.0.0.1",
		GRPCListenPort:          friendsPort,
		WorldPlayerLimit:        100,
		Enable:                  true,
		GracefulShutdownTimeout: 5 * time.Second,
		InternalToken:           internalTestToken,
	}, dbCfg, log)
	if err != nil {
		t.Fatalf("friends.New: %v", err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	for _, svc := range []interface {
		StartAsync(context.Context) error
		AwaitRunning(context.Context) error
		StopAsync()
		AwaitTerminated(context.Context) error
	}{loginSvc, friendsSvc} {
		if err := svc.StartAsync(ctx); err != nil {
			t.Fatalf("StartAsync: %v", err)
		}
		if err := svc.AwaitRunning(ctx); err != nil {
			t.Fatalf("AwaitRunning: %v", err)
		}
		t.Cleanup(func() {
			svc.StopAsync()
			_ = svc.AwaitTerminated(context.Background())
		})
	}
	loginAddr := "127.0.0.1:" + strconv.Itoa(loginPort)
	friendsAddr := "127.0.0.1:" + strconv.Itoa(friendsPort)

	t.Run("a world with the token", func(t *testing.T) {
		cfg := Config{InternalToken: internalTestToken}
		lc, err := NewLoginClient(loginAddr, log, loginDialOptions(cfg)...)
		if err != nil {
			t.Fatalf("NewLoginClient: %v", err)
		}
		t.Cleanup(func() { _ = lc.Close() })
		if err := lc.WorldStartup(ctx, 1, "main"); err != nil {
			t.Fatalf("WorldStartup: %v", err)
		}
		resp, err := lc.PlayerLogin(ctx, &loginpb.PlayerLoginRequest{
			SessionUuid: uuid.New().String(),
			NodeId:      1, Profile: "main", NodeMembers: true,
			Username: "tokenholder", Password: "pw", Uid: 1, RemoteAddress: "127.0.0.1:1",
		})
		if err != nil {
			t.Fatalf("PlayerLogin: %v", err)
		}
		if resp.AccountId == 0 {
			t.Fatalf("PlayerLogin: %v", resp)
		}

		fc, err := NewFriendsClient(friendsAddr, log, friendsDialOptions(cfg)...)
		if err != nil {
			t.Fatalf("NewFriendsClient: %v", err)
		}
		t.Cleanup(func() { _ = fc.Close() })
		if err := fc.WorldConnect(ctx, 1, "main", nil); err != nil {
			t.Fatalf("WorldConnect: %v", err)
		}
	})

	t.Run("a world without the token", func(t *testing.T) {
		cfg := Config{}
		lc, err := NewLoginClient(loginAddr, log, loginDialOptions(cfg)...)
		if err != nil {
			t.Fatalf("NewLoginClient: %v", err)
		}
		t.Cleanup(func() { _ = lc.Close() })
		if err := lc.WorldStartup(ctx, 1, "main"); status.Code(err) != codes.Unauthenticated {
			t.Fatalf("WorldStartup: got %v, want Unauthenticated", err)
		}
		if _, err := lc.PlayerLogin(ctx, &loginpb.PlayerLoginRequest{
			SessionUuid: uuid.New().String(),
			NodeId:      1, Profile: "main", Username: "stranger", Password: "pw", RemoteAddress: "127.0.0.1:1",
		}); status.Code(err) != codes.Unauthenticated {
			t.Fatalf("PlayerLogin: got %v, want Unauthenticated", err)
		}

		fc, err := NewFriendsClient(friendsAddr, log, friendsDialOptions(cfg)...)
		if err != nil {
			t.Fatalf("NewFriendsClient: %v", err)
		}
		t.Cleanup(func() { _ = fc.Close() })
		if err := fc.WorldConnect(ctx, 1, "main", nil); status.Code(err) != codes.Unauthenticated {
			t.Fatalf("WorldConnect: got %v, want Unauthenticated", err)
		}
	})
}

// An embedder's in-memory dialer and the shared secret are independent: New
// passes both when both are configured, and neither when neither is.
func TestDialOptions_TokenAndDialerAreIndependent(t *testing.T) {
	dialer := func(context.Context, string) (net.Conn, error) { return nil, nil }
	for _, tc := range []struct {
		name string
		cfg  Config
		want int
	}{
		{"neither", Config{}, 0},
		{"token", Config{InternalToken: internalTestToken}, 1},
		{"dialers", Config{LoginServerDialer: dialer, FriendsServerDialer: dialer}, 1},
		{"both", Config{InternalToken: internalTestToken, LoginServerDialer: dialer, FriendsServerDialer: dialer}, 2},
	} {
		if got := len(loginDialOptions(tc.cfg)); got != tc.want {
			t.Errorf("%s: loginDialOptions = %d options, want %d", tc.name, got, tc.want)
		}
		if got := len(friendsDialOptions(tc.cfg)); got != tc.want {
			t.Errorf("%s: friendsDialOptions = %d options, want %d", tc.name, got, tc.want)
		}
	}
}
