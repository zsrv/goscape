package world

import (
	"io"
	"net"
	"testing"
	"time"

	io2 "github.com/zsrv/goscape/pkg/io/isaac"
)

// newPendingLoginClient builds a client that has completed queueLogin: the
// Player is queued in s.newPlayers, but processLogins has not registered it
// yet (slot still -1).
func newPendingLoginClient(t *testing.T, s *Server) *client {
	t.Helper()
	serverConn, clientConn := net.Pipe()
	t.Cleanup(func() { serverConn.Close(); clientConn.Close() })
	go io.Copy(io.Discard, clientConn)

	c := newClient(serverConn, time.Second, discardLogger())
	c.server = s
	c.state = ClientStateGame
	c.encryptor = io2.New([4]uint32{1, 2, 3, 4})
	p := newPlayer(c)
	c.player = p

	s.appendNewPlayer(p)
	return c
}

// TestRemovePlayerOnTick_PendingLoginIsNoOp pins the TS
// World.removePlayer guard (`if (player.slot === -1) return;`,
// World.ts:1602-1605 @1d25566c) for a Player that is still only queued in
// s.newPlayers.
func TestRemovePlayerOnTick_PendingLoginIsNoOp(t *testing.T) {
	s := newTestServer(t)
	c := newPendingLoginClient(t, s)
	p := c.player

	s.removePlayerOnTick(p)
	s.processLogins()
	s.processClientsOut()
	if !s.registered(p) {
		t.Error("the player did not enter the world")
	}
}

// TestRemovePlayerOnTick_PendingLoginSkipsSave pins the rest of the TS
// no-op: a Player queued in newPlayers has not run LoadSave yet
// (processLogins does that), so removing it must not serialize its blank
// default state — that state would travel to the login server as the
// account's final save, and on to updateHiscores.
func TestRemovePlayerOnTick_PendingLoginSkipsSave(t *testing.T) {
	s := newTestServer(t)
	fake := newFakeLoginClient()
	s.loginClient = fake
	c := newPendingLoginClient(t, s)
	c.username = "pending"
	c.player.username = "pending"

	s.removePlayerOnTick(c.player)
	s.saveWg.Wait()

	select {
	case <-fake.playerLogoutFired:
		t.Error("PlayerLogout fired for a player that never entered the world; " +
			"its save is blank default state (LoadSave runs in processLogins)")
	default:
	}
}
