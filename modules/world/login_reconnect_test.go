package world

import (
	"net"
	"testing"
	"time"

	io2 "github.com/zsrv/goscape/pkg/io/isaac"
	loginresp "github.com/zsrv/goscape/pkg/io/protocol/login/resp"
)

// queuedLogin builds a connection that the login server has accepted and
// queueLogin has handed to the tick: the provisional Player is in
// s.newPlayers and nothing has been written to the socket yet.
func queuedLogin(t *testing.T, s *Server, username string, reconnecting bool) (*client, net.Conn) {
	t.Helper()
	c, clientConn := newTestClient(t)
	c.server = s
	c.username = username
	c.reconnecting = reconnecting
	c.sessionUUID = "session-" + username + "-new"
	c.encryptor = io2.New([4]uint32{1, 2, 3, 4})
	if err := c.queueLogin(); err != nil {
		t.Fatalf("queueLogin: %v", err)
	}
	return c, clientConn
}

// inWorldPlayer logs username in through the ordinary path and returns the
// registered player and the client end of their connection.
func inWorldPlayer(t *testing.T, s *Server, username string) (*Player, net.Conn) {
	t.Helper()
	c, clientConn := queuedLogin(t, s, username, false)
	c.sessionUUID = "session-" + username + "-old"
	c.player.session = c.sessionUUID
	drained := drainConn(t, clientConn)
	s.processLogins()
	_ = c.flushWrite()
	<-drained
	p := s.playerInWorldByUsername(username)
	if p == nil {
		t.Fatalf("%s did not enter the world", username)
	}
	return p, clientConn
}

// TestDisconnectedPlayerStaysInWorld pins the core of TS's disconnect
// handling: the socket 'close' event only swaps in a NullClientSocket
// (TcpServer.ts:43-50 @2e3bcf43). The player stays in the world and leaves
// through World.processLogouts (World.ts:730-785) like anyone else —
// a logout REQUEST after 50 ticks without a connection, which
// preventLogoutUntil (the combat logout timer) can hold off, and a forced
// logout only after 100 ticks without a response.
//
// goscape removed the player on the tick after the socket closed, so closing
// the client was an instant escape from combat.
func TestDisconnectedPlayerStaysInWorld(t *testing.T) {
	s := newTestServer(t)
	p, _ := inWorldPlayer(t, s, "bob")
	p.preventLogoutUntil = s.currentTick + 1000 // in combat for the whole test

	p.client.closeConn() // what handleTCPConn's teardown does when the socket goes away
	if isClientConnected(p) {
		t.Fatal("precondition: the client must report disconnected after its conn closed")
	}

	tick := func() {
		s.currentTick++
		s.processClientsIn()
		s.processLogouts()
	}

	for range timeoutNoConnection + 10 {
		tick()
	}
	if !s.registered(p) {
		t.Fatalf("player was removed %d ticks after disconnecting while preventLogoutUntil was still running; "+
			"TS keeps them in the world (requestIdleLogout honours preventLogoutUntil)", timeoutNoConnection+10)
	}
	if p.lastConnected >= s.currentTick-timeoutNoConnection {
		t.Errorf("lastConnected was refreshed for a disconnected player (lastConnected=%d, tick=%d); "+
			"TS decodeIn only runs when isClientConnected", p.lastConnected, s.currentTick)
	}

	// 100 ticks without a response forces the logout regardless.
	for range timeoutNoResponse {
		tick()
	}
	if s.registered(p) {
		t.Error("player still in the world after timeoutNoResponse; the forced logout must remove them")
	}
}

// TestDisconnectedPlayerIdleLogoutAfterNoConnectionTimeout: out of combat,
// the same disconnected player is logged out once 50 ticks have passed
// without a connection — not on the next tick.
func TestDisconnectedPlayerIdleLogoutAfterNoConnectionTimeout(t *testing.T) {
	s := newTestServer(t)
	p, _ := inWorldPlayer(t, s, "bob")
	p.client.closeConn()

	tick := func() {
		s.currentTick++
		s.processClientsIn()
		s.processLogouts()
	}
	for range timeoutNoConnection - 1 {
		tick()
	}
	if !s.registered(p) {
		t.Fatalf("player removed before the %d-tick no-connection timeout", timeoutNoConnection)
	}
	tick()
	tick()
	if s.registered(p) {
		t.Errorf("player still in the world after the %d-tick no-connection timeout", timeoutNoConnection)
	}
}

// TestDebugSocketLiftsLogoutTimeouts pins TS World.ts:131-132 @2e3bcf43:
// with NODE_DEBUG_SOCKET both TIMEOUT_NO_CONNECTION and TIMEOUT_NO_RESPONSE
// are 60000 ticks, so a player whose connection has dropped is still in the
// world long after the normal 50- and 100-tick limits.
func TestDebugSocketLiftsLogoutTimeouts(t *testing.T) {
	s := newTestServer(t)
	s.cfg.NodeDebugSocket = true
	if nc, nr := s.logoutTimeouts(); nc != 60000 || nr != 60000 {
		t.Fatalf("logoutTimeouts with node_debug_socket: got (%d, %d), want (60000, 60000)", nc, nr)
	}
	p, _ := inWorldPlayer(t, s, "bob")
	p.client.closeConn()

	for range timeoutNoResponse + timeoutNoConnection + 10 {
		s.currentTick++
		s.processClientsIn()
		s.processLogouts()
	}
	if !s.registered(p) {
		t.Error("player logged out on the normal schedule although node_debug_socket is set")
	}

	s.cfg.NodeDebugSocket = false
	if nc, nr := s.logoutTimeouts(); nc != timeoutNoConnection || nr != timeoutNoResponse {
		t.Errorf("logoutTimeouts without node_debug_socket: got (%d, %d), want (%d, %d)", nc, nr, timeoutNoConnection, timeoutNoResponse)
	}
}

// TestProcessLogins_ReconnectTakesOverSession pins TS World.processLogins'
// reconnect branch (World.ts:815-844 @2e3bcf43): a login with the reconnect
// opcode for a player who is still in the world hands that player the new
// client, answers with the single byte 15, and resyncs — it does not log a
// second player in.
func TestProcessLogins_ReconnectTakesOverSession(t *testing.T) {
	s := newTestServer(t)
	other, _ := inWorldPlayer(t, s, "bob")
	oldClient := other.client
	oldClient.closeConn() // the connection dropped

	// State that only the in-world player has; a fresh login from the save
	// would not carry it.
	other.x, other.z = 3210, 3215
	other.preventLogoutUntil = s.currentTick + 500
	slot := other.slot
	other.tele, other.jump = false, false

	nc, clientConn := queuedLogin(t, s, "bob", true)
	drained := drainConn(t, clientConn)
	s.currentTick++
	s.processLogins()
	_ = nc.flushWrite()
	wire := <-drained

	if len(wire) == 0 || wire[0] != loginresp.OpReconnectOK.Opcode {
		t.Fatalf("reconnect reply: got % x, want it to open with [%d]", wire[:min(len(wire), 3)], loginresp.OpReconnectOK.Opcode)
	}
	if len(wire) < 2 {
		t.Error("no resync packets followed the reconnect reply (Player.onReconnect)")
	}
	if got := s.getTotalPlayers(); got != 1 {
		t.Errorf("players in world: got %d, want 1 (the reconnect must not add a second player)", got)
	}
	if s.playerInWorldByUsername("bob") != other {
		t.Fatal("the in-world player was replaced; TS keeps `other` and swaps its client")
	}
	if other.client != nc {
		t.Error("other.client: want the new connection's client")
	}
	if other.session != nc.sessionUUID {
		t.Errorf("other.session: got %q, want %q (other.session = other.client.uuid)", other.session, nc.sessionUUID)
	}
	if other.slot != slot || other.x != 3210 || other.z != 3215 || other.preventLogoutUntil != s.currentTick+499 {
		t.Error("in-world state changed across the handover; the session must carry on exactly where it was")
	}
	if !other.tele || !other.jump {
		t.Error("tele/jump: want both set (Player.onReconnect, Player.ts:575-577)")
	}
	if other.masks&MaskAppearance == 0 {
		t.Error("masks: want APPEARANCE set (Player.onReconnect, Player.ts:574)")
	}
	if !isClientConnected(other) {
		t.Error("the player must report connected again")
	}
	if other.lastConnected != s.currentTick {
		t.Errorf("lastConnected: got %d, want %d", other.lastConnected, s.currentTick)
	}
	if got := oldClient.teardownRefs.Load(); got != 1 {
		t.Errorf("old client teardownRefs: got %d, want 1 (the tick's ref released; only the conn's own remains)", got)
	}
}

// TestProcessLogins_ReconnectClosesStillOpenOldSocket: when the old socket
// is still open (the client reconnected before the server noticed the drop),
// it is closed as part of the handover (World.ts:823-826).
func TestProcessLogins_ReconnectClosesStillOpenOldSocket(t *testing.T) {
	s := newTestServer(t)
	other, _ := inWorldPlayer(t, s, "bob")
	oldClient := other.client

	nc, clientConn := queuedLogin(t, s, "bob", true)
	drained := drainConn(t, clientConn)
	s.processLogins()
	_ = nc.flushWrite()
	<-drained

	if oldClient.connected() {
		t.Error("old client still connected after the handover; TS calls other.client.close()")
	}
	if other.client != nc {
		t.Error("other.client: want the new connection's client")
	}
}

// readLoginReject returns the single reply byte a rejected login receives.
func readLoginReject(t *testing.T, clientConn net.Conn) byte {
	t.Helper()
	_ = clientConn.SetReadDeadline(time.Now().Add(2 * time.Second))
	var b [1]byte
	if _, err := clientConn.Read(b[:]); err != nil {
		t.Fatalf("reading the login reply: %v", err)
	}
	return b[0]
}

// assertRejected checks the bookkeeping every rejected login shares: the
// provisional player never enters the world, the connection is closed, and
// the tick's buffer ref is released.
func assertRejected(t *testing.T, s *Server, c *client, wantPlayers int) {
	t.Helper()
	if got := s.getTotalPlayers(); got != wantPlayers {
		t.Errorf("players in world: got %d, want %d", got, wantPlayers)
	}
	if c.connected() {
		t.Error("rejected connection was not closed")
	}
	if got := c.teardownRefs.Load(); got != 1 {
		t.Errorf("teardownRefs: got %d, want 1 (tick ref released)", got)
	}
}

// TestProcessLogins_AlreadyLoggedIn_RejectsWith5 pins World.ts:847-859: a
// NON-reconnect login for a username that is in the world gets reply 5.
func TestProcessLogins_AlreadyLoggedIn_RejectsWith5(t *testing.T) {
	s := newTestServer(t)
	other, _ := inWorldPlayer(t, s, "bob")
	oldClient := other.client

	c, clientConn := queuedLogin(t, s, "bob", false)
	done := make(chan byte, 1)
	go func() { done <- readLoginReject(t, clientConn) }()
	s.processLogins()

	if got := <-done; got != loginresp.OpDuplicate.Opcode {
		t.Errorf("reply: got %d, want %d", got, loginresp.OpDuplicate.Opcode)
	}
	assertRejected(t, s, c, 1)
	if other.client != oldClient || !oldClient.connected() {
		t.Error("the existing session must be left alone")
	}
}

// TestProcessLogins_SaveStillFlushing_RejectsWith5 pins World.ts:803-812:
// `if (this.logoutRequests.has(player.username))`.
func TestProcessLogins_SaveStillFlushing_RejectsWith5(t *testing.T) {
	s := newTestServer(t)
	s.beginLogoutRequest("bob")

	c, clientConn := queuedLogin(t, s, "bob", true)
	done := make(chan byte, 1)
	go func() { done <- readLoginReject(t, clientConn) }()
	s.processLogins()

	if got := <-done; got != loginresp.OpDuplicate.Opcode {
		t.Errorf("reply: got %d, want %d", got, loginresp.OpDuplicate.Opcode)
	}
	assertRejected(t, s, c, 0)
}

// TestProcessLogins_ShutdownSoon_RejectsWith14 pins World.ts:862-869:
// forceLogout(player, 14) — the login server is told to drop the session it
// accepted, and the client gets reply 14.
func TestProcessLogins_ShutdownSoon_RejectsWith14(t *testing.T) {
	s := newTestServer(t)
	fake := newFakeLoginClient()
	s.loginClient = fake
	s.shutdownTick = s.currentTick + 25

	c, clientConn := queuedLogin(t, s, "bob", false)
	done := make(chan byte, 1)
	go func() { done <- readLoginReject(t, clientConn) }()
	s.processLogins()

	if got := <-done; got != loginresp.OpUpdateInProgress.Opcode {
		t.Errorf("reply: got %d, want %d", got, loginresp.OpUpdateInProgress.Opcode)
	}
	assertRejected(t, s, c, 0)
	select {
	case req := <-fake.forceLogoutReqs:
		if req.Username != "bob" {
			t.Errorf("PlayerForceLogout username: got %q, want bob", req.Username)
		}
	case <-time.After(2 * time.Second):
		t.Error("no PlayerForceLogout: the login server still has the account flagged logged in")
	}
}

// TestProcessLogins_ShutdownSoon_StillAllowsReconnect: the reconnect branch
// comes BEFORE the shutdown check in TS, so a dropped player can get back in
// during the last 50 ticks.
func TestProcessLogins_ShutdownSoon_StillAllowsReconnect(t *testing.T) {
	s := newTestServer(t)
	other, _ := inWorldPlayer(t, s, "bob")
	other.client.closeConn()
	s.shutdownTick = s.currentTick + 25

	nc, clientConn := queuedLogin(t, s, "bob", true)
	drained := drainConn(t, clientConn)
	s.processLogins()
	_ = nc.flushWrite()
	wire := <-drained

	if len(wire) == 0 || wire[0] != loginresp.OpReconnectOK.Opcode {
		t.Fatalf("reply: got % x, want it to open with [%d]", wire[:min(len(wire), 3)], loginresp.OpReconnectOK.Opcode)
	}
	if other.client != nc {
		t.Error("handover did not happen")
	}
}

// TestProcessLogins_WorldFull_RejectsWith7 pins World.ts:872-881:
// forceLogout(player, 7) when no slot is free. goscape used to have already
// answered "login OK" by then, and sent a game-protocol logout instead —
// leaving the login server believing the account was still logged in.
func TestProcessLogins_WorldFull_RejectsWith7(t *testing.T) {
	s := newTestServer(t)
	fake := newFakeLoginClient()
	s.loginClient = fake
	s.players = newPlayerList(3) // exactly one usable slot
	inWorldPlayer(t, s, "alice")

	c, clientConn := queuedLogin(t, s, "bob", false)
	done := make(chan byte, 1)
	go func() { done <- readLoginReject(t, clientConn) }()
	s.processLogins()

	if got := <-done; got != loginresp.OpServerFull.Opcode {
		t.Errorf("reply: got %d, want %d", got, loginresp.OpServerFull.Opcode)
	}
	assertRejected(t, s, c, 1)
	select {
	case req := <-fake.forceLogoutReqs:
		if req.Username != "bob" {
			t.Errorf("PlayerForceLogout username: got %q, want bob", req.Username)
		}
	case <-time.After(2 * time.Second):
		t.Error("no PlayerForceLogout for the turned-away login")
	}
}

// TestDisconnectedPlayerGetsNoOutput pins World.processClientsOut's `if
// (!isClientConnected(player)) continue;` (World.ts:1079-1082) and
// NetworkPlayer.write's early return (Player.ts:2243-2249).
func TestDisconnectedPlayerGetsNoOutput(t *testing.T) {
	s := newTestServer(t)
	p, _ := inWorldPlayer(t, s, "bob")
	p.client.closeConn()

	before := p.client.bufw.Buffered()
	p.MessageGame("into the void")
	s.processClientsOut()
	if got := p.client.bufw.Buffered(); got != before {
		t.Errorf("bytes buffered for a disconnected player: got %d more", got-before)
	}
}

// TestProcessLogins_ReconnectForVanishedPlayer_RejectsWith11 pins
// DEVIATION C01-D1: a reconnect accepted with has_save (the world held the
// live player, so the login server returned no save) whose player has since
// left the world is turned away, not logged in as a blank character.
func TestProcessLogins_ReconnectForVanishedPlayer_RejectsWith11(t *testing.T) {
	s := newTestServer(t)

	c, clientConn := queuedLogin(t, s, "bob", true)
	c.reconnectHasSave = true
	done := make(chan byte, 1)
	go func() { done <- readLoginReject(t, clientConn) }()
	s.processLogins()

	if got := <-done; got != loginresp.OpLoginServerRejected.Opcode {
		t.Errorf("reply: got %d, want %d", got, loginresp.OpLoginServerRejected.Opcode)
	}
	assertRejected(t, s, c, 0)
}

// TestProcessLogins_ReconnectWithSaveButNoPlayer_LogsInNormally: a
// reconnect for which the login server DID return the save (the player was
// not in this world) falls through to the normal login, as in TS — reply
// [2, staff, 1].
func TestProcessLogins_ReconnectWithSaveButNoPlayer_LogsInNormally(t *testing.T) {
	s := newTestServer(t)

	c, clientConn := queuedLogin(t, s, "bob", true)
	drained := drainConn(t, clientConn)
	s.processLogins()
	_ = c.flushWrite()
	wire := <-drained

	if len(wire) < 3 || wire[0] != loginresp.OpOK.Opcode || wire[2] != 1 {
		t.Fatalf("reply: got % x, want [2 0 1]", wire[:min(len(wire), 3)])
	}
	if s.playerInWorldByUsername("bob") == nil {
		t.Error("player did not enter the world")
	}
}

// reconnectAs takes over the session of the in-world player `username` with
// a reconnect login and returns the new connection's client.
func reconnectAs(t *testing.T, s *Server, username string) *client {
	t.Helper()
	nc, clientConn := queuedLogin(t, s, username, true)
	drained := drainConn(t, clientConn)
	s.currentTick++
	s.processLogins()
	_ = nc.flushWrite()
	<-drained
	return nc
}

// TestReconnectedPlayerSocketCloseGoesUnnoticed pins an Engine-TS bug that a
// player can observe: once a player has been RECONNECTED, the server no
// longer notices that player's socket closing.
//
// A socket's close event detaches it from `client.player`
// (TcpServer.ts:46-49 @2e3bcf43), and `client.player` is the NetworkPlayer
// that was constructed with the socket (NetworkPlayer.ts:48-54) — for a
// reconnect, the provisional player that processLogins discards after
// `other.client = player.client` (World.ts:828-832). The player in the world
// keeps the dead socket, isClientConnected stays true, decodeIn refreshes
// lastConnected every tick, and the 50-tick no-connection logout never
// starts. Only the 100-tick no-response timeout — a forced logout that also
// overrides preventLogoutUntil (World.ts:736-739, 756) — lets the player go.
//
// From RUNNING both servers (scenario "linger" of the whole-server diff): a
// reconnected player whose socket closed after the tick-44 input was still
// in the world 61 ticks later with lastConnected one tick behind the clock
// and lastResponse still 44, and a reconnect then got reply 15. After the
// next drop (last input read on tick 110) a bystander saw the player removed
// on tick 210. goscape removed the player 50 ticks after the first of those
// drops, on tick 94.
func TestReconnectedPlayerSocketCloseGoesUnnoticed(t *testing.T) {
	s := newTestServer(t)
	other, _ := inWorldPlayer(t, s, "bob")
	other.client.closeConn()
	nc := reconnectAs(t, s, "bob")
	other.preventLogoutUntil = s.currentTick + 10_000 // in combat throughout

	lastInput := s.currentTick // reconnectPlayer stamps lastResponse
	nc.closeConn()             // the reconnected socket goes away
	if !isClientConnected(other) {
		t.Fatal("a reconnected player's closed socket must still read as connected (TS never swaps in a NullClientSocket)")
	}

	tick := func() {
		s.currentTick++
		s.processClientsIn()
		s.processLogouts()
	}

	for range timeoutNoConnection + 11 { // 61 ticks, as observed
		tick()
	}
	if !s.registered(other) {
		t.Fatalf("player removed %d ticks after the socket closed; TS keeps them (no idle logout is ever requested)", timeoutNoConnection+11)
	}
	if other.lastConnected != s.currentTick {
		t.Errorf("lastConnected = %d on tick %d; TS decodeIn keeps refreshing it", other.lastConnected, s.currentTick)
	}
	if other.lastResponse != lastInput {
		t.Errorf("lastResponse = %d, want %d (nothing has been read since)", other.lastResponse, lastInput)
	}
	if other.loggingOut {
		t.Error("loggingOut set; TS had loggingOut=false at this point")
	}

	for s.currentTick < lastInput+timeoutNoResponse-1 {
		tick()
	}
	if !s.registered(other) {
		t.Fatalf("player removed on tick %d, before %d ticks without a response", s.currentTick, timeoutNoResponse)
	}
	tick() // currentTick - lastResponse == 100: forced, preventLogoutUntil or not
	if s.registered(other) {
		t.Fatalf("player still in the world %d ticks after their last input; TS force-logs them out", timeoutNoResponse)
	}
}

// A player who has NOT been reconnected is still noticed: the first socket a
// player logs in with is the one whose close event reaches them.
func TestFirstSocketCloseIsStillNoticed(t *testing.T) {
	s := newTestServer(t)
	p, _ := inWorldPlayer(t, s, "bob")
	p.client.closeConn()
	if isClientConnected(p) {
		t.Fatal("a never-reconnected player must read as disconnected once their socket closes")
	}
}

// TestReconnectReattachesFriendsStream: Engine-TS posts player_login to the
// friend thread on a reconnect too (World.ts:838-843 @2e3bcf43), and the
// friend server answers every PLAYER_LOGIN with the player's friend list and
// ignore list (FriendServer.ts:138-139), which reach the client as
// UPDATE_FRIENDLIST rows, FRIENDLIST_LOADED(2) and UPDATE_IGNORELIST. In
// goscape those snapshots are sent when the player's update stream
// attaches, so a reconnect must attach a fresh one.
//
// From RUNNING both servers: after each reconnect Engine-TS sent
// FRIENDLIST_LOADED 02 and an (empty) UPDATE_IGNORELIST; goscape sent
// neither.
func TestReconnectReattachesFriendsStream(t *testing.T) {
	s := newTestServer(t)
	fake := newFakeFriendsClient()
	s.friendsClient = fake
	other, _ := inWorldPlayer(t, s, "bob")

	subscribes := func() int {
		fake.mu.Lock()
		defer fake.mu.Unlock()
		return len(fake.subscribeReqs)
	}
	waitFor := func(want int) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for subscribes() < want {
			if time.Now().After(deadline) {
				t.Fatalf("SubscribeUpdates calls: got %d, want %d", subscribes(), want)
			}
			time.Sleep(time.Millisecond)
		}
	}
	waitFor(1) // the login's own stream
	firstCancel := other.friendsSubCancel

	other.client.closeConn()
	reconnectAs(t, s, "bob")
	waitFor(2)
	if other.friendsSubCancel == nil || firstCancel == nil {
		t.Fatal("the player has no friends stream after the reconnect")
	}
	t.Cleanup(other.friendsSubCancel)
}
