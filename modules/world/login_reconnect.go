package world

import (
	"context"
	"log/slog"
	"strconv"

	"github.com/zsrv/goscape/pkg/friendspb"
	gameserver "github.com/zsrv/goscape/pkg/io/protocol/game/server"
	loginresp "github.com/zsrv/goscape/pkg/io/protocol/login/resp"
	"github.com/zsrv/goscape/pkg/loginpb"
)

// This file holds the parts of TS World.processLogins (World.ts:848-976
// @3c16994c) that decide what happens to an accepted login OTHER than
// entering the world: the three rejections and the reconnect handover.

// playerInWorldByUsername returns the in-world player with this username,
// or nil — the `for (const other of this.players) { if
// (player.username !== other.username) continue; ... }` scan that both the
// reconnect and the already-logged-in branches of TS processLogins run.
// Tick goroutine only.
func (s *Server) playerInWorldByUsername(username string) *Player {
	if username == "" {
		return nil
	}
	s.playersMu.RLock()
	defer s.playersMu.RUnlock()
	for other := range s.players.all() {
		if other.username == username {
			return other
		}
	}
	return nil
}

// rejectQueuedLogin answers a login that queueLogin handed to the tick with a
// single reply byte and closes it — TS `player.client.send(Uint8Array.from(
// [reply])); player.client.close();`. The player never entered the world, so
// no removal path will ever run for it: this is the tick's last touch of the
// connection, and the tick's buffer ref is released here.
func (s *Server) rejectQueuedLogin(p *Player, reply byte) {
	c := p.client
	if c.connected() {
		c.bufw.WriteByte(reply)
		_ = c.flushWrite()
		c.closeConn()
	}
	c.dropTickRef()
}

// forceLogoutQueuedLogin is TS World.forceLogout(player, response)
// (World.ts:1657-1670 @3c16994c) for a login that is being turned away after
// the login server accepted it: the login server is told to drop the
// logged-in flag it set (no save is written — the player never loaded into
// the world), then the client gets the reply byte and is closed.
func (s *Server) forceLogoutQueuedLogin(p *Player, reply byte) {
	if s.loginClient != nil && p.username != "" {
		req := &loginpb.PlayerForceLogoutRequest{
			NodeId:   int32(s.cfg.NodeID),
			Profile:  s.cfg.NodeProfile,
			Username: p.username,
		}
		// Off the tick: the RPC blocks. saveWg so a shutdown waits for it —
		// an account left flagged logged-in cannot log in anywhere.
		s.saveWg.Go(func() {
			ctx, cancel := context.WithTimeout(s.bridgesCtx, bridgeCallTimeout)
			defer cancel()
			s.loginClient.PlayerForceLogout(ctx, req)
		})
	}
	s.rejectQueuedLogin(p, reply)
}

// reconnectPlayer hands the session of other — a player who is still in the
// world — to the client that has just logged in as the same account with the
// reconnect opcode. p is the provisional Player queueLogin built for that
// client; it is discarded. TS World.processLogins (World.ts:864-893
// @3c16994c):
//
//	if (isClientConnected(other)) {
//	    player.addSessionLog(MODERATOR, 'Logged to world ' + id + ' replacing session', other.client.uuid);
//	    other.client.close();
//	}
//	if (other instanceof NetworkPlayer && player instanceof NetworkPlayer) {
//	    other.client = player.client;
//	    other.client.send(Uint8Array.from([15]));
//	}
//	rsbuf.cleanupPlayerBuildArea(other.pid);
//	other.onReconnect();
//	this.friendThread.postMessage({ type: 'player_login', ... });
//
// This is what makes a dropped connection survivable: the player kept
// playing (and being attacked) while disconnected, and the client that comes
// back resumes that same player — position, queues, timers, combat and all —
// instead of being logged in afresh from the last save.
func (s *Server) reconnectPlayer(other, p *Player) {
	oc, nc := other.client, p.client

	// DEVIATION C01-D2 (the old socket still open at this point). In
	// Engine-TS the close() below is followed, a moment later, by the old
	// socket's close event, which swaps a NullClientSocket into
	// `client.player` (TcpServer.ts:43-50 @3c16994c) — and for the socket a
	// player first logged in with, `client.player` IS this in-world player,
	// who by then holds the NEW socket. The new connection is thereby cut
	// off: Engine-TS neither reads from it nor writes to it again, and the
	// client that has just been told "reconnected" (15) hangs until it
	// reconnects a second time. Confirmed by running both servers (the
	// reconnected client receives nothing once the old socket has closed).
	// goscape deliberately does not reproduce it: oc's closing only ever
	// marks oc.
	if oc != nil && oc != nc {
		if oc.connected() {
			p.AddSessionLog(LoggerEventTypeModerator,
				"Logged to world "+strconv.Itoa(s.cfg.NodeID)+" replacing session", oc.sessionUUID)
			oc.closeConn()
		}
		// The tick is finished with the old connection's buffers.
		oc.dropTickRef()
	}

	other.client = nc
	// TS has no session field at this pin: its session log reads
	// `this.client.uuid` at the time of writing (NetworkPlayer.ts:253,260
	// @3c16994c), which is the new client's from here on. goscape keeps the
	// uuid on the Player, so it is carried over with the client.
	other.session = nc.sessionUUID
	// From here on nc never reads as disconnected: Engine-TS does not point
	// the new socket's `player` at `other`, so its close event will not
	// reach this player (client.connected).
	nc.adopted.Store(true)
	nc.bufw.WriteByte(loginresp.OpReconnectOK.Opcode) // [15], the whole reply

	if s.rsbuf != nil {
		s.rsbuf.CleanupPlayerBuildArea(int32(other.pid))
	}

	// TS Player.onReconnect (Player.ts:522-562 @3c16994c). goscape's
	// onReconnect covers the packet resync; the tele/jump it ends with are
	// applied here. At this pin onReconnect does NOT raise the FACE_ENTITY
	// or APPEARANCE masks (later revisions add both lines at its end), so
	// neither is raised here.
	other.reconnecting = true // the `true` of rebuildNormal(true)
	onReconnect(s, other)
	other.tele = true
	other.jump = true

	// The connection is live again as of this tick.
	other.lastConnected = s.currentTick
	other.lastResponse = s.currentTick

	s.friendsPlayerLogin(other)
	// Engine-TS's friend server answers every PLAYER_LOGIN — a reconnect's
	// included — with the player's friend list and ignore list
	// (FriendServer.ts:136-137), which the world writes to the client as
	// UPDATE_FRIENDLIST rows and UPDATE_IGNORELIST
	// (World.ts:1993-2019). goscape's friends module sends those snapshots
	// when a player's update stream attaches, so the stream is re-attached:
	// without it a reconnected client was never sent its lists again.
	s.startFriendsSubscriber(other)
}

// startFriendsSubscriber (re)opens p's SubscribeUpdates stream; attaching it
// is what makes the friends module send the friend-list and ignore-list
// snapshots. A stream that is already open is cancelled first — the friends
// module also drops the prior subscriber for the same player when a new one
// registers. Lives until logout cancels p.friendsSubCancel.
func (s *Server) startFriendsSubscriber(p *Player) {
	if s.friendsClient == nil || p.username == "" {
		return
	}
	if p.friendsSubCancel != nil {
		p.friendsSubCancel()
	}
	subCtx, subCancel := context.WithCancel(context.Background())
	p.friendsSubCancel = subCancel
	p.friendsSub = newFriendsSubscriber(s.friendsClient, int32(s.cfg.NodeID), s.cfg.NodeProfile, p.username37, s.friendsDispatcher, s.logFriends)
	go p.friendsSub.run(subCtx)
}

// logoutAndClose is the TS idiom
//
//	if (isClientConnected(player)) {
//	    player.logout();
//	    player.client.close();
//	}
//
// used by ::kick (ClientCheatHandler.ts:607-611 @3c16994c), RELAY_KICK
// (World.ts:2052-2057), notifyPlayerBan (World.ts:2296-2301),
// processShutdown (World.ts:1221-1226) and removePlayer (World.ts:1634-1637):
// the CLIENT is told to log out and its socket is closed at once. The player
// entity is a separate matter — it stays in the world until processLogouts
// lets it go.
//
// DEVIATION SEC1-D3 (deliberate): nothing is written to the connection after
// this. In Engine-TS at this pin client.close() only marks the socket and
// ends it a second later (TcpClientSocket.ts:19-23), the player still counts
// as connected meanwhile (isClientConnected looks at the client object, which
// is replaced when the socket closes), and what the world writes in that
// second is delivered — in particular removePlayer's own LOGOUT, so a banned
// or kicked client is sent LOGOUT twice (RUN at 3c16994c: tools/serverdiff
// `social`, seed 12345, a REPORT_ABUSE with a reason out of range on tick
// 94; tick 95: Engine-TS LOGOUT, LOGOUT; goscape LOGOUT). closeConn
// stops accepting writes at once and hands the socket to the bounded drain
// (outbound.go), which is what guarantees that this LOGOUT is delivered and
// that a closed connection cannot be made to queue more; reopening it for
// writes during the linger would undo that. A client closes its stream on
// the first LOGOUT and never reads a second one, and the comparison's driver
// hangs up there as the client does.
func logoutAndClose(p *Player) {
	if !isClientConnected(p) {
		return
	}
	p.writeOut(gameserver.OpLogout, nil)
	_ = p.client.flushWrite()
	p.client.closeConn()
}

// friendsPlayerLogin tells the friends server the player is on this world —
// TS `this.friendThread.postMessage({ type: 'player_login', username,
// chatModePrivate, staffLvl })`, sent both when a player enters the world
// (World.ts:967-972 @3c16994c) and when a reconnect takes over a session
// (World.ts:884-889).
func (s *Server) friendsPlayerLogin(p *Player) {
	if s.friendsClient == nil || p.username == "" {
		return
	}
	username37 := p.username37
	worldID := int32(s.cfg.NodeID)
	profile := s.cfg.NodeProfile
	privateChat := int32(p.privateChat)
	staffLvl := p.staffModLevel
	// arch-29.13: enqueue on the single global friends dispatcher instead of
	// firing an ad hoc goroutine, so this PlayerLogin executes strictly
	// before any later friends mutation for this player (e.g. a same-tick or
	// later-tick PlayerLogout) — restoring the TS friendThread.postMessage
	// FIFO guarantee. The onResponse callback runs synchronously on the
	// dispatcher's worker goroutine, outside the per-call ctx's cancellation
	// reach, so it MUST stay fast and non-blocking — a blocking callback
	// stalls every queued friends mutation (see the FriendsClient.PlayerLogin
	// contract). This Warn-only body satisfies that, and it touches only
	// s.logTick, never tick-owned player state. The per-call timeout bounds
	// the gRPC call and lives on the dispatcher's worker
	// (context.WithTimeout(bridgesCtx, callTimeout) per dequeue).
	s.friendsMutationDispatcher.enqueue(func(ctx context.Context) {
		s.friendsClient.PlayerLogin(ctx, &friendspb.PlayerLoginRequest{
			WorldId:     worldID,
			Profile:     profile,
			Username37:  username37,
			PrivateChat: privateChat,
			StaffLvl:    staffLvl,
		}, func(accepted bool) {
			if !accepted {
				s.logTick.Warn("friends-server rejected player login (cap reached or RPC error)",
					slog.Int("world_id", int(worldID)),
					slog.Uint64("username37", username37),
				)
			}
		})
	})
}
