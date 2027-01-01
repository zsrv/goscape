package world

import (
	"context"
	"fmt"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"

	"github.com/goscape/goscape-services/modules/account"
	"github.com/goscape/goscape-services/modules/friends"
	"github.com/goscape/goscape-services/pkg/accountpb"
	"github.com/goscape/goscape-services/pkg/dskit/services"
	"github.com/goscape/goscape-services/pkg/eventspb"
	"github.com/goscape/goscape-services/pkg/gamedb"
	"github.com/goscape/goscape-services/pkg/util/testport"
)

// TestE2E_DisablingAnAccountEmptiesTheWorldOfIt runs the whole way from an
// admin's decision to the player's connection over real listeners: account
// service → friends service → this world's event stream → the tick that takes
// the player out. Each hop has tests of its own; what they cannot show is
// that the hops agree on the world, the profile, the name and the secret.
func TestE2E_DisablingAnAccountEmptiesTheWorldOfIt(t *testing.T) {
	const (
		worldID = 7
		secret  = "a-shared-secret-of-enough-characters"
		admin   = "an-admin-token-of-enough-characters"
	)
	log := discardLogger()
	dbCfg := newFriendsDBCfg(t, log, "")
	db, err := gamedb.Open(dbCfg, log)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := db.ExecContext(t.Context(), db.Rebind(q), args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	// Two portal accounts with a character each, both in the game on this
	// world as the login service records it.
	now := time.Now().UTC()
	for id, name := range map[int]string{1: "bob", 2: "alice"} {
		exec(`INSERT INTO account (id, username, password) VALUES (?, ?, '')`, id, name)
		exec(`INSERT INTO portal_account (id, email, email_verified, password_hash, status, created_at, updated_at) VALUES (?, ?, 1, 'x', 'active', ?, ?)`,
			id, name+"@example.com", now, now)
		exec(`INSERT INTO portal_character (account_id, username, game_account_id, created_at) VALUES (?, ?, ?, ?)`, id, name, id, now)
		exec(`INSERT INTO account_login (account_id, profile, node_id, logged_in) VALUES (?, 'main', ?, 1)`, id, worldID)
	}

	start := func(svc services.Service) {
		t.Helper()
		if err := services.StartAndAwaitRunning(t.Context(), svc); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = services.StopAndAwaitTerminated(context.Background(), svc) })
	}
	friendsPort := testport.Free(t)
	friendsSvc, err := friends.New(friends.Config{
		Profile: "main", GRPCListenAddress: "127.0.0.1", GRPCListenPort: friendsPort,
		WorldPlayerLimit: 100, Enable: true, GracefulShutdownTimeout: 5 * time.Second, InternalToken: secret,
	}, dbCfg, log)
	if err != nil {
		t.Fatal(err)
	}
	start(friendsSvc)
	friendsAddr := fmt.Sprintf("127.0.0.1:%d", friendsPort)

	acctCfg := account.NewTestConfig()
	acctCfg.Enable = true
	acctCfg.HTTPListenPort, acctCfg.GRPCListenPort = testport.Free(t), testport.Free(t)
	acctCfg.PublicURL = fmt.Sprintf("http://127.0.0.1:%d", acctCfg.HTTPListenPort)
	acctCfg.AdminToken, acctCfg.InternalToken = admin, secret
	acctCfg.FriendsServerAddresses = []string{friendsAddr}
	acctSvc, err := account.New(acctCfg, dbCfg, log)
	if err != nil {
		t.Fatal(err)
	}
	start(acctSvc)

	// The world, with both characters in it, listening for relayed events.
	s := newTestServer(t)
	s.cfg.NodeID, s.cfg.NodeProfile, s.cfg.InternalToken = worldID, "main", secret
	s.currentTick = 1000
	events := captureEvents(t)
	bob, alice := registerActivePlayer(t, s, "bob", 1), registerActivePlayer(t, s, "alice", 2)
	bob.accountID, alice.accountID = 1, 2
	for _, p := range []*Player{bob, alice} {
		p.lastConnected, p.lastResponse = s.currentTick, s.currentTick
	}
	client, err := NewFriendsClient(friendsAddr, log, friendsDialOptions(s.cfg)...)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.Close() })
	dispatcher := probeThenAct{
		WorldEventsDispatcher: newActionWorldEventsDispatcher(newSlogWorldEventsDispatcher(log), s),
		probe:                 make(chan uint64, 64),
		probed:                make(chan struct{}),
	}
	sub := newWorldEventsSubscriber(client, worldID, "main", dispatcher, log)
	subCtx, subCancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { sub.run(subCtx); close(done) }()
	t.Cleanup(func() { subCancel(); <-done })
	awaitWorldStream(t, client, worldID, dispatcher.probe)
	close(dispatcher.probed)

	conn, err := grpc.NewClient(fmt.Sprintf("127.0.0.1:%d", acctCfg.GRPCListenPort), grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	ctx := metadata.AppendToOutgoingContext(t.Context(), "authorization", "Bearer "+admin)
	if _, err := accountpb.NewAccountServiceClient(conn).SetAccountStatus(ctx, &accountpb.SetAccountStatusRequest{
		AccountId: 1, Status: account.StatusDisabled,
	}); err != nil {
		t.Fatal(err)
	}

	for end := time.Now().Add(5 * time.Second); s.registered(bob); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("the disabled account's character is still in the world")
		}
		s.drainRelayActions()
		s.processLogouts()
	}
	if !s.registered(alice) {
		t.Fatal("another account's character was logged out too")
	}
	if env := wantLogout(t, events, eventspb.LogoutEvent_REASON_KICKED); env.AccountId != 1 {
		t.Errorf("the logout event names account %d, want bob's", env.AccountId)
	}
}

// probeThenAct reports kicks on probe, for awaitWorldStream, until probed is
// closed; from then on they act on the world.
type probeThenAct struct {
	WorldEventsDispatcher
	probe  chan uint64
	probed chan struct{}
}

func (d probeThenAct) OnKick(username37 uint64) {
	select {
	case <-d.probed:
		d.WorldEventsDispatcher.OnKick(username37)
	default:
		d.probe <- username37
	}
}
