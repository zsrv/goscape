package world

import (
	"log/slog"
	"slices"
	"time"

	entitypkg "github.com/zsrv/goscape/pkg/entity"
	"github.com/zsrv/goscape/pkg/inventory"
	gameserver "github.com/zsrv/goscape/pkg/io/protocol/game/server"
	loginresp "github.com/zsrv/goscape/pkg/io/protocol/login/resp"
	"github.com/zsrv/goscape/pkg/objtype"
	"github.com/zsrv/goscape/pkg/script"
)

// defaultTickRate is the canonical tick interval. Mirrors TS
// World.TICKRATE (Engine-TS World.ts:120) = 600ms. The ::speed
// dev-block cheat (NAI-188) writes Server.tickRate to a different
// value at runtime.
const defaultTickRate = 600 * time.Millisecond

const (
	timeoutNoResponse   = 100 // ticks = 60s at 600ms
	timeoutNoConnection = 50  // ticks = 30s at 600ms

	// timeoutDebugSocket replaces both of the above on a world run with
	// node_debug_socket (see logoutTimeouts).
	timeoutDebugSocket = 60000
)

// logoutTimeouts returns the two logout thresholds, in ticks. TS World.ts
// :126-127 @9aadcec4:
//
//	TIMEOUT_NO_CONNECTION = Environment.NODE_DEBUG_SOCKET ? 60000 : 50;  // 30s with no connection
//	TIMEOUT_NO_RESPONSE   = Environment.NODE_DEBUG_SOCKET ? 60000 : 100; // 60s without any response
//
// With NODE_DEBUG_SOCKET a player whose client is paused in a debugger (or
// has dropped) is kept for ten hours instead of being logged out after 30 or
// 60 seconds. goscape's node_debug_socket only lifted the socket read
// deadline; the tick still logged the player out on the normal schedule.
func (s *Server) logoutTimeouts() (noConnection, noResponse int) {
	if s.cfg.NodeDebugSocket {
		return timeoutDebugSocket, timeoutDebugSocket
	}
	return timeoutNoConnection, timeoutNoResponse
}

// invStockRate is the decay interval for unlisted shop stock (general
// stores). Mirrors TS World.INV_STOCKRATE (World.ts:122) = 100 ticks (~1m).
const invStockRate = 100

func (s *Server) runTickLoop() {
	// DEVIATION SEC1-D2: save everyone, then let the panic continue.
	defer func() {
		if r := recover(); r != nil {
			s.crashSaveAll(r)
			panic(r)
		}
	}()
	s.runTickLoopWithRate(s.tickRate)
}

func (s *Server) runTickLoopWithRate(rate time.Duration) {
	// Seed s.tickRate from the parameter so test-injected rates are
	// observable via the field. The loop body below re-reads s.tickRate
	// each iteration so ::speed mutations (NAI-188) take effect on the
	// next sleep computation. Per spec §6: writer (cheat dispatch) and
	// reader (this loop) both run on the tick goroutine, so no lock.
	s.tickRate = rate
	// Tests build &Server{} literals and call this directly, bypassing the
	// constructor that installs the default body (server.go). Fill it in
	// here so the loop never dereferences a nil seam.
	if s.tickBodyFn == nil {
		s.tickBodyFn = s.tickOnce
	}
	nextTick := time.Now()
	clock := s.cfg.TickClock
	for {
		// A TickClock owns the pace: no tick — not even its top-of-body
		// drains — runs until the clock lets it. See Config.TickClock.
		if clock != nil && !clock.Wait(s.quit) {
			s.saveAllOnShutdown()
			return
		}

		// NAI-REBUILD-ASYNC — drain at top-of-body so Reload runs before
		// any per-tick work observes mid-swap state. Mirrors
		// processShutdown's top-of-body placement.
		s.drainRebuildEvents()

		// arch-28.4a: drain guaranteed disconnect removals before the
		// lossy relay queue, so a disconnect enqueued last tick is
		// processed before any relay traffic this tick.
		s.drainRemovals()

		// Slice 5b: drain inbound RELAY_* actions enqueued by the world
		// events dispatcher BEFORE processShutdown so a same-tick
		// RELAY_SHUTDOWN observes its own shutdownTick assignment.
		s.drainRelayActions()

		// NAI-182 — shutdown consumer runs at top-of-body so a doomed conn
		// doesn't receive one more tick of activity. DEVIATION from TS (L3):
		// TS runs processShutdown at cycle END (World.ts:419-420, after
		// processCleanup), goscape hoists it to the top. Accepted LOW: the
		// only observable effect is a shutting-down world cuts activity one
		// tick earlier than TS. The TS citation is the call shape
		// (`if (this.shutdown) this.processShutdown();`), not its position.
		if s.shutdownTick != -1 && s.currentTick >= s.shutdownTick {
			s.processShutdown()
			if s.shutdownGraceful {
				return // tick loop terminates; Server.Run() returns nil via s.gracefulExit
			}
		}

		// NAI-PLAYERLOADING — autosave every PlayerSaveRate (1500) ticks.
		// Gate at top-of-body so currentTick has been incremented by the
		// previous iteration's tail. currentTick==0 on the very first
		// iteration is excluded by the >0 guard. DEVIATION from TS (L4): TS
		// runs savePlayers at cycle END (World.ts:424); goscape at top. Benign
		// — identical 1500-tick cadence, and a tick-boundary save sees a
		// consistent snapshot whether taken at the start or end of the tick.
		if s.currentTick%PlayerSaveRate == 0 && s.currentTick > 0 {
			s.autosavePlayers()
			// PlayerAutosave RPC + cadence gate pinned by TestAutosavePlayers_*
			// (server_autosave_test.go).
		}

		start := time.Now()
		drift := max(start.Sub(nextTick), 0)

		s.tickBodyFn()

		// ── CYCLE (TS World.ts:487) + snapshot (W.ts:489-500) ────────────
		// Measured "before telemetry" — identical placement to TS.
		// snapshotCycleStats then copies cycleStats → lastCycleStats so
		// the MAP_LAST* debug script ops always see a consistent prior-tick
		// snapshot rather than a partially-updated current tick.
		s.cycleStats[statCycle] = int(time.Since(start).Milliseconds()) // TS W.ts:487
		s.snapshotCycleStats()                                          // TS W.ts:489-500
		if s.cfg.NodeDebugProfile {
			s.logCycleProfile() // TS W.ts:521-527
		}

		s.currentTick++
		s.stampTick() // arch-29.6: mirror tick state into health-snapshot atomics

		// NAI-188: re-read s.tickRate every iteration so ::speed
		// mutations take effect on the next sleep. Named currentRate
		// (not rate) to avoid shadowing the parameter; per memory
		// plan_var_name_collision.
		currentRate := s.tickRate
		nextTick = nextTick.Add(currentRate)
		delay := max(currentRate-time.Since(start)-drift, 0)

		if clock != nil {
			// The tick that just ran was currentTick-1; the clock's Wait
			// is the sleep.
			clock.Ran(s.currentTick - 1)
			continue
		}

		select {
		case <-s.quit:
			// Shutdown is tearing down: save+remove every still-online player
			// on-tick (race-free) before the loop exits. Shutdown waits on
			// saveWg afterwards so these saves flush. Mirrors TS, which logs
			// every player out (with save) on shutdown.
			s.saveAllOnShutdown()
			return
		case <-time.After(delay):
		}
	}
}

// tickOnce runs the per-tick game-processing body: client-in, world, npc,
// player, logout, login, zone, client-out, and cleanup passes, plus the
// per-tick session-log flush. Extracted from runTickLoopWithRate (SEC1
// M-1b) as s.tickBodyFn's default so tests can substitute a stub body
// (e.g. one that panics) without perturbing the surrounding sleep/drift/
// quit bookkeeping, which stays in the loop.
func (s *Server) tickOnce() {
	// Cycle-stat instrumentation: zero the ten timing entries at tick
	// start. The two bandwidth counters are reset at their own TS points
	// (World.ts:629, 1111). Mirrors the implicit zero that TS achieves by
	// assigning cycleStats[X] = Date.now() - start once per section.
	s.resetCycleTimes()

	// The order below is TS World.cycle (World.ts:366-406 @9aadcec4):
	//
	//	processWorld();          // world queue, delayed objs, npc player-hunt
	//	processClientsIn();
	//	processNpcEventQueue();
	//	processNpcs();
	//	processPlayers();
	//
	// goscape used to read client input FIRST, drain delayed objs after the
	// npcs, and run the player phases one phase at a time across all players
	// (see processPlayers). Each of those is observable: a packet handler
	// that runs a script saw the world queue and the hunt results a tick
	// late; a delayed obj was invisible to that tick's npc obj-hunt; and
	// player A's whole turn did not precede player B's.

	// ── WORLD (TS World.processWorld, World.ts:558-620) ──────────────
	// - world queue
	t0 := time.Now()
	s.processWorldQueue()
	// - add objs delayed
	s.processObjDelayedQueue()
	// - npc hunt players if not busy. The huntTarget it sets on aggressive
	// npcs is consumed into an interaction by the same tick's
	// consumeHuntTarget inside turn().
	s.processNpcHuntPlayers()
	s.addCycleTime(statWorld, t0)

	// ── CLIENT_IN (TS World.processClientsIn, World.ts:626-692) ──────
	// BANDWIDTH_IN reset matches TS World.ts:629 (before the player loop
	// that accumulates bytes-read into cycleStats[BANDWIDTH_IN]).
	t0 = time.Now()
	s.cycleStats[statBandwidthIn] = 0
	s.processClientsIn()
	s.addCycleTime(statClientIn, t0)

	// Spawn triggers, despawn triggers (TS World.ts:382). No TS stat bucket
	// of its own; folded into WORLD.
	t0 = time.Now()
	s.processNpcEventQueue()
	s.addCycleTime(statWorld, t0)

	// ── NPC (TS World.processNpcs, World.ts:711-722) ─────────────────
	// Before the players: a player's processInteraction must see where the
	// npcs are THIS tick (NAI-217).
	t0 = time.Now()
	s.processNpcs()
	s.addCycleTime(statNpc, t0)

	// ── PLAYER (TS World.processPlayers, World.ts:733-776) ───────────
	t0 = time.Now()
	s.processPlayers()
	s.addCycleTime(statPlayer, t0)

	// ── LOGOUT (TS World.ts:778-846) ─────────────────────────────────
	t0 = time.Now()
	s.processLogouts()
	s.addCycleTime(statLogout, t0)

	// ── LOGIN (TS World.ts:848-976) ──────────────────────────────────
	t0 = time.Now()
	s.processLogins()
	s.addCycleTime(statLogin, t0)

	// ── ZONE (TS World.ts:978-1005) ──────────────────────────────────
	// L2 DEVIATION (accepted, documented NAI-93): TS runs processZones
	// (W.ts:388) BEFORE processInfo (W.ts:395); goscape runs processInfo
	// first so rebuildNormal (TS BuildArea slot, W.ts:996) settles before
	// zone compute. Cost is a 1-tick facing artifact for a just-revealed
	// zone — see the NAI-93 notes in player.go / processInfo below.
	// Stat attribution: TS leaves processInfo UNMEASURED (its body,
	// W.ts:1012-1108, writes no cycleStats entry); goscape attributes
	// it to CLIENT_OUT — the adjacent phase that consumes its rsbuf
	// computes — rather than leaving the time invisible. Deviation:
	// goscape's CLIENT_OUT therefore reads slightly higher than TS's
	// (which times only processClientsOut, W.ts:1109-1145).
	t0 = time.Now()
	s.processInfo()
	s.addCycleTime(statClientOut, t0)

	t0 = time.Now()
	s.processZones() // compute ComputeShared before delivery
	s.addCycleTime(statZone, t0)

	// ── CLIENT_OUT (TS World.ts:1108-1145) ───────────────────────────
	t0 = time.Now()
	s.processClientsOut()
	s.addCycleTime(statClientOut, t0)

	// ── CLEANUP (TS World.ts:1147-1219) ──────────────────────────────
	t0 = time.Now()
	s.processCleanup()
	s.addCycleTime(statCleanup, t0)

	// processSessionLogs counts only toward CYCLE (like TS's
	// session-log block at W.ts:462-485, which runs after CLEANUP and
	// before the CYCLE measurement).
	s.processSessionLogs() // NAI-74: TS World.cycle session-log block (W.ts:428-442)
}

// snapshotPlayers returns a stable copy of s.players for one tick pass
// to iterate: passes like processLogouts remove players from the live
// registry mid-iteration, so ranging players.all() directly would skip
// entries. (PlayerList.all() iterates over the entities array by index;
// a concurrent remove zeroes the slot, and the iterator would skip that
// slot on re-entry — but snapshotting is simpler and preserves the
// existing tick-goroutine ownership invariant.)
//
// The copy lands in s.playerScratch, reused across passes — pre-PERF-1
// each of the 13 passes allocated a fresh slice, ~13 allocs/tick scaling
// with player count. Tick-goroutine-only. The returned slice is valid
// until the next snapshotPlayers call; callers must not retain it across
// passes.
func (s *Server) snapshotPlayers() []*Player {
	s.playersMu.RLock()
	prev := len(s.playerScratch)
	s.playerScratch = s.playerScratch[:0]
	for p := range s.players.all() {
		s.playerScratch = append(s.playerScratch, p)
	}
	s.playersMu.RUnlock()
	// Nil any tail left over from a previous, larger snapshot so departed
	// players aren't pinned by the scratch's spare capacity. Invariant:
	// playerScratch[len:cap] is all-nil between calls.
	if n := len(s.playerScratch); prev > n {
		clear(s.playerScratch[n:prev])
	}
	return s.playerScratch
}

func (s *Server) processClientsIn() {
	players := s.snapshotPlayers()

	for _, p := range players {
		func(p *Player) {
			defer recoverPlayer(p, "processIn", s.log)
			p.processIn(s.currentTick)
		}(p)
	}
}

func (s *Server) processLogins() {
	s.playersMu.Lock()
	batch := s.newPlayers
	s.newPlayers = nil
	s.playersMu.Unlock()

	for _, p := range batch {
		// The reply to an accepted login is decided here, on the tick, in
		// TS's order: first what World.onLoginMessage does with the login
		// server's answer (World.ts:1929-1976 @9aadcec4), then
		// World.processLogins (World.ts:848-975). queueLogin has sent
		// nothing yet.

		// onLoginMessage L1929-1930, 1963-1976:
		//
		//	try {
		//	    const player = PlayerLoading.load(username, new Packet(save), client);
		//	    ...
		//	} catch (err) {
		//	    // bad save :( the player won't be happy
		//	    client.send(Uint8Array.from([13]));
		//	    client.close();
		//	    this.loginThread.postMessage({ type: 'player_force_logout', username });
		//	}
		//
		// A save that does not decode is refused. The player never enters
		// the world, so nothing is ever saved over the bytes the login
		// server holds. (goscape used to log the error and carry on with an
		// empty character under the account's name, whose first save
		// replaced the real one.)
		s.initLoginPlayer(p)
		if err := LoadSave(p, p.client.savePayload, s.invTypes, s.varpTypes); err != nil {
			s.logTick.Error("login rejected: save does not decode",
				slog.String("username", p.username), slog.Any("err", err))
			s.forceLogoutQueuedLogin(p, loginresp.OpInvalidSave.Opcode)
			continue
		}

		// prevent logging in if a player save is being flushed
		// (onLoginMessage L1940-1945 and processLogins L851-861: the same
		// test, reply 5 both times).
		if s.isUsernameLoggingOut(p.username) {
			p.AddSessionLog(LoggerEventTypeEngine, "Tried to log in - old session is mid-logout")
			s.rejectQueuedLogin(p, loginresp.OpDuplicate.Opcode)
			continue
		}

		// onLoginMessage L1947-1959:
		//
		//	if (!Environment.NODE_MEMBERS && !this.gameMap.isFreeToPlay(player.x, player.z)) {
		//	    // in a p2p zone when logging into f2p
		//	    if (player.members) {
		//	        client.send(Uint8Array.from([17]));
		//	        client.close();
		//	        this.loginThread.postMessage({ type: 'player_force_logout', username });
		//	        return;
		//	    }
		//	    player.teleport(3221, 3219, 0);
		//	}
		//
		// The player is in no zone yet and tele/jump are forced below, so
		// assigning the coordinates is all teleport() would add.
		if !s.cfg.NodeMembers && s.gamemap != nil && !s.gamemap.IsFreeToPlay(p.x, p.z) {
			if p.members {
				s.logTick.Info("login rejected: member save is in a members-only area on a free world",
					slog.String("username", p.username))
				s.forceLogoutQueuedLogin(p, loginresp.OpMembersOnlyArea.Opcode)
				continue
			}
			p.x, p.z, p.level = f2pLoginFallbackX, f2pLoginFallbackZ, 0
		}

		if other := s.playerInWorldByUsername(p.username); other != nil {
			// reconnect a new socket with player in the world (L863-893).
			if p.reconnecting {
				s.reconnectPlayer(other, p)
				continue
			}
			// player already logged in (L895-908).
			p.AddSessionLog(LoggerEventTypeEngine, "Tried to log in - already logged in")
			s.rejectQueuedLogin(p, loginresp.OpDuplicate.Opcode)
			continue
		}

		// DEVIATION C01-D1 (goscape-only safety): this reconnect was accepted
		// on the strength of a player who was in the world when the login
		// server was asked (has_save), so no save came back — and that
		// player has left in the meantime. TS carries on into the normal
		// login with the empty save, i.e. a blank default character under
		// the account's name, whose next save would overwrite the real one
		// (upstream has the corresponding rejection commented out at
		// World.ts:1917-1922). The window is a tick wide and the mid-logout
		// check above covers most of it; for the rest, turn the client away
		// with reply 11 and let it log in again normally.
		if p.reconnecting && p.client.reconnectHasSave {
			p.AddSessionLog(LoggerEventTypeEngine, "Tried to reconnect - session is gone")
			s.rejectQueuedLogin(p, loginresp.OpLoginServerRejected.Opcode)
			continue
		}

		// prevent logging in when the server is shutting down (L910-918).
		if s.shutdownSoon() {
			p.AddSessionLog(LoggerEventTypeEngine, "Tried to log in - server is shutting down")
			s.forceLogoutQueuedLogin(p, loginresp.OpUpdateInProgress.Opcode)
			continue
		}

		// normal login process (L920-932).
		if err := s.addPlayer(p); err != nil {
			// world full
			p.AddSessionLog(LoggerEventTypeEngine, "Tried to log in - world full")
			s.forceLogoutQueuedLogin(p, loginresp.OpServerFull.Opcode)
			continue
		}

		// L934-950. The reply is unencrypted and must be the first thing on
		// the wire; every packet the login burst below writes follows it in
		// the same buffer. TS at this pin answers with a single byte chosen
		// by staff level (World.ts:943-949 @9aadcec4):
		//
		//	staffModLevel >= 2 → 19 (supermod/admin)
		//	staffModLevel >= 1 → 18 (mod — right-click report abuse)
		//	else               → 2  (normal)
		if isClientConnected(p) {
			if p.reconnecting {
				p.AddSessionLog(LoggerEventTypeModerator, "Logged in (client reports reconnecting)")
			} else {
				p.AddSessionLog(LoggerEventTypeModerator, "Logged in")
			}
			switch {
			case p.client.staffModLevel >= 2:
				p.client.bufw.WriteByte(loginresp.OpLoginOKSupermod.Opcode)
			case p.client.staffModLevel >= 1:
				p.client.bufw.WriteByte(loginresp.OpLoginOKWithRights.Opcode)
			default:
				p.client.bufw.WriteByte(loginresp.OpOK.Opcode)
			}
		}

		p.lastConnected = s.currentTick
		p.lastResponse = s.currentTick

		// NAI-S2-D-PLAYERLOGIN-AT-PROCESSLOGINS: register the player on
		// the friends server when they enter the world. Mirrors TS's
		// PLAYER_LOGIN-on-world-entry semantics. On cap-rejection the
		// world logs warn and continues — TS-faithful: the friends-
		// server is silent toward the world on rejection (TS
		// FriendServer.ts:128-132 early-returns without notifying).
		s.friendsPlayerLogin(p)

		// NAI-S4A: start the SubscribeUpdates stream subscriber.
		// Lives until logout/disconnect cancels p.friendsSubCancel.
		s.startFriendsSubscriber(p)

		// The APPEARANCE mask is NOT set here. processLogins sets only tele
		// and moveClickRequest (World.ts:957-958 @9aadcec4); the mask is
		// buildAppearance's (Player.ts:1847-1850), which the [login] script
		// calls through BUILDAPPEARANCE. goscape set it for every login, so
		// a player whose login script does not build an appearance — or a
		// world with no scripts at all — was sent an appearance block in its
		// first PLAYER_INFO where the reference sends none (RUN: both servers
		// started on a script pack with one damaged script, which leaves the
		// reference with no scripts; `login-new`, first PLAYER_INFO
		// `e3664000` against goscape's 59 bytes).

		// L957-958: `player.tele = true; player.moveClickRequest = false;`.
		// The first PLAYER_INFO places the local player with a teleport
		// block. jump is NOT set: on a login TS sends that block (and the
		// add-leaf other players see) with jump = 0. Only onReconnect sets
		// it (Player.ts:562). goscape set both.
		p.tele = true
		p.moveClickRequest = false

		// L961: `player.onLogin()` — always, including for a client that
		// used the reconnect opcode but found no player of its own in the
		// world (the `if (player.reconnecting)` block at L864 only takes
		// over an existing session; with none, control reaches here).
		// goscape ran the onReconnect resync on that path, which leaves out
		// CHAT_FILTER_SETTINGS and UPDATE_PID.
		onLogin(s, p)

		// L963-965.
		if s.shutdownTick != -1 {
			sendUpdateRebootTimer(p, s.shutdownTick-s.currentTick)
		}

		// NAI-73: allocate the InputTracking state machine.
		// session is normally assigned in newPlayer() from the
		// PlayerLoginResponse.session_uuid; the "headless" fallback
		// below covers standalone-world and unit-test paths that bypass
		// the login bridge.
		p.input = NewInputTracking(p, s.currentTick)
		if p.session == "" {
			p.session = "headless"
		}
	}
}

// initLoginPlayer gives a queued login the state the TS Player constructor
// builds before PlayerLoading.load fills it in (Player.ts:412-438
// @9aadcec4): an empty inventory table and registry-sized, type-seeded
// varps. The worn inventory is created up front; TS creates every inventory
// lazily in getInventory.
func (s *Server) initLoginPlayer(p *Player) {
	p.invs = map[int]*inventory.Inventory{}
	s.initPlayerVarps(p)
	if s.invTypes != nil && s.invTypes.Worn >= 0 && s.invTypes.Worn < len(s.invTypes.Configs) {
		if wornType := s.invTypes.Configs[s.invTypes.Worn]; wornType != nil {
			worn := inventory.FromType(wornType)
			worn.Update = true
			p.invs[s.invTypes.Worn] = worn
		}
	}
}

// initPlayerVarps allocates p.varps + p.varpsString to len(s.varpTypes.Configs)
// and per-type-seeds each slot per TS Player.ts:418-432:
//
//	STRING → varpsString[i] = "" (Go zero-value)
//	INT    → varps[i] = 0        (Go zero-value)
//	else   → varps[i] = -1
//
// Defensive (DEVIATION-NAI-121-D3): nil s.varpTypes → no-op (test paths).
// (goscape defensive; TS skips this check.)
func (s *Server) initPlayerVarps(p *Player) {
	if s.varpTypes == nil {
		return
	}
	p.varps = make([]int32, len(s.varpTypes.Configs))
	p.varpsString = make([]string, len(s.varpTypes.Configs))
	for i, vt := range s.varpTypes.Configs {
		switch vt.Type {
		case objtype.ScriptVarTypeString:
			// varpsString[i] = "" already (Go zero-value)
		case objtype.ScriptVarTypeInt:
			// varps[i] = 0 already (Go zero-value)
		default:
			p.varps[i] = -1
		}
	}
}

func (s *Server) processLogouts() {
	players := s.snapshotPlayers()

	noConnection, noResponse := s.logoutTimeouts()
	for _, p := range players {
		force := false
		if s.shutdown() {
			// TS World.ts:782-785: `if (this.shutdown || this.currentTick -
			// player.lastResponse >= World.TIMEOUT_NO_RESPONSE)` — "world
			// shutdown or x-logged / timed out for 60s: force logout".
			p.loggingOut = true
			force = true
			p.setCloseReason(closeReasonCodeShutdown)
		} else if s.currentTick-p.lastResponse >= noResponse {
			p.loggingOut = true
			force = true
			p.setCloseReason(closeReasonCodeTimeout)
		} else if s.currentTick-p.lastConnected >= noConnection {
			p.requestIdleLogout = true
			p.setCloseReason(closeReasonCodeTimeout)
		}

		if p.requestLogout || p.requestIdleLogout {
			if s.currentTick >= p.preventLogoutUntil {
				p.loggingOut = true
			} else if p.requestLogout && p.preventLogoutMessage != "" {
				// L7: within the prevent-logout window, surface the
				// P_PREVENTLOGOUT message to the player and consume it.
				// Mirrors TS World.processLogouts (World.ts:765-767). Idle
				// logout requests do not trigger the message (TS gates on
				// requestLogout only).
				p.MessageGame(p.preventLogoutMessage)
				p.preventLogoutMessage = ""
			}
			p.requestLogout = false
			p.requestIdleLogout = false
		}

		if p.loggingOut && (force || s.currentTick >= p.preventLogoutUntil) {
			// Mirrors TS World.processLogouts (World.ts:773-800).
			// Close any open modal first (also clears the weak queue).
			p.CloseModal(true)

			// The primary queue must be fully discardable before logout: every
			// entry a LONG marked logoutAction==1 (discard). Any other entry
			// blocks logout this tick. TS World.ts:776-787.
			queueDiscardable := true
			for i := range p.queue {
				req := &p.queue[i]
				if req.Type == script.QueueLong && len(req.IntArgs) > 0 && req.IntArgs[0] == 1 {
					continue
				}
				queueDiscardable = false
				break
			}

			// Only log out when the player can run a script, has no pending
			// engine-queue work, and the queue is discardable. TS World.ts:788.
			if !p.CanAccess() || len(p.engineQueue) > 0 || !queueDiscardable {
				continue
			}

			// Fire the LOGOUT trigger as a protected script before teardown
			// (TS World.ts:789-797). DEVIATION: TS skips removal entirely when
			// no [logout] script is registered ('LOGOUT TRIGGER IS BROKEN!');
			// goscape instead logs and proceeds with removal so a
			// misconfigured/script-less world (and most test fixtures) can't
			// leak players that never log out. Production ships logout.rs2.
			var logoutScript *script.ScriptFile
			if s.scriptProvider != nil {
				logoutScript = s.scriptProvider.GetByTriggerSpecific(script.TriggerLogout, -1, -1)
			}
			if logoutScript != nil {
				// DEVIATION SEC1-D1 (see login trigger above): contain a
				// [logout] panic to this player. Removal continues below
				// regardless — recoverPlayer's requestLogout/close are
				// no-ops for a player already being torn down.
				func() {
					defer recoverPlayer(p, "logoutTrigger", s.logTick)
					s.runScriptFn(logoutScript, p, nil, script.TriggerLogout, true, nil, nil)
				}()
			} else {
				s.logTick.Warn("no [logout] trigger registered; removing player without it",
					"player", p.username)
			}

			// Clear any suspended script so a late RESUME_* packet doesn't
			// reference a player that's logged out.
			p.activeScript = nil
			p.writeOut(gameserver.OpLogout, nil)
			_ = p.client.flushWrite()
			p.client.closeConn()

			// NAI-30 Bundle 4: per-Buf observer decrement for every NPC this
			// player tracked is performed inside removePlayerInternal →
			// s.rsbuf.RemovePlayer (server.go), mirroring upstream rsbuf
			// remove_player(pid) at lib.rs:186-203. The legacy package-level
			// rsbuf.RemovePlayer + p.buildArea.Npcs producer was retired here.
			s.removePlayerOnTick(p)
		}
	}
}

// processPlayers is TS World.processPlayers (World.ts:733-776 @9aadcec4):
// every player takes their WHOLE turn before the next player starts.
//
//	for (const player of this.players) {
//	    if (player.delayed && this.currentTick >= player.delayedUntil) player.delayed = false;
//	    // resume suspended script
//	    player.processQueues();
//	    if (!player.loggingOut) { processTimers(NORMAL); processTimers(SOFT); }
//	    player.processEngineQueue();
//	    player.processInteraction();          // interactions + movement
//	    player.updateEnergy();
//	    if ((player.masks & EXACT_MOVE) == 0) player.validateDistanceWalked();
//	}
//
// goscape ran this phase-major — every player's queues, then every player's
// timers, then every player's engine queue, interactions, movement, and so
// on — with NORMAL timers for all players before SOFT timers for any. The
// two orders differ whenever one player's turn touches another: with A
// ahead of B in the loop, TS has A's interaction (an attack, a trade
// request, a spell) land BEFORE B's queues and timers run that tick, and
// A's movement finished before B's interaction measures the distance to A.
// Phase-major, B's queue had already run when A's interaction landed, and
// B measured against A's pre-movement position.
//
// A panic in one player's turn is contained to that player (DEVIATION
// SEC1-D1; TS logs the client out and closes it in its catch).
func (s *Server) processPlayers() {
	players := s.snapshotPlayers()

	for _, p := range players {
		s.processPlayerTurn(p)
	}
}

// processPlayerTurn is one iteration of TS World.processPlayers' loop.
func (s *Server) processPlayerTurn(p *Player) {
	defer recoverPlayer(p, "processPlayers", s.log)

	// - resume suspended script
	s.resumePlayerScript(p)
	// - primary queue
	// - weak queue
	s.processPlayerQueue(p)
	if !p.loggingOut {
		// - timers
		s.processPlayerTimersOf(p, script.TimerNormal)
		// - soft timers
		s.processPlayerTimersOf(p, script.TimerSoft)
	}
	// - engine queue
	s.processPlayerEngineQueue(p)
	// (No facing step here at this pin: TS goes straight from the engine
	// queue to processInteraction, World.ts:754-758. The stale face-entity
	// clear is in processClientsIn, World.ts:649-652, and reorient() in
	// processInfo, World.ts:1014. Later pins add setFaceEntity() here.)
	// - interactions
	// - movement
	p.processInteraction()
	// - run energy
	p.updateEnergy()
	if p.masks&MaskExactMove == 0 {
		p.validateDistanceWalked()
	}
}

// resumePlayerScript expires an elapsed delay and resumes the player's
// suspended script (TS World.ts:737-742).
func (s *Server) resumePlayerScript(p *Player) {
	if p.delayed && s.currentTick >= p.delayedUntil {
		p.delayed = false
	}
	if !p.delayed && p.activeScript != nil &&
		p.activeScript.Execution == script.Suspended {
		s.resumeSuspended(p)
	}
}

// resumeSuspended is TS `player.executeScript(player.activeScript, true,
// true)`, the form of every resume of a script suspended on a player
// (World.ts:742, ResumePauseButtonHandler.ts:12, ResumePCountDialogHandler.ts:15,
// IfButtonHandler.ts:24 @9aadcec4). Player.runScript with protect = true
// adds ProtectedActivePlayer to the state and sets player.protect before the
// script goes on — WHOEVER started the script.
//
// goscape went on with the state's pointers as the suspension left them. For
// a script the player had started protected that is the same thing. For one
// an NPC had started — which holds protected access only by p_finduid, and
// loses the pointer when it suspends (resumeOrFinishNpc's tail, TS
// Npc.executeScript) — the script came back without protected access, and
// its next protected command failed the pointer check that the reference,
// having put the pointer back, passes: the witch of Witch's House says
// "Stop! Thief!" and the player is never thrown out ("P_DELAY: script not
// protected"). RUN on both servers: tools/serverdiff scenario `witch`.
func (s *Server) resumeSuspended(p *Player) {
	state := p.activeScript
	state.Execution = script.Running
	state.Pointers |= script.PtrProtectedActivePlayer
	p.protect = true
	s.resumeOrFinish(state, p)
}

// processPlayerQueue walks the player's queue, decrementing delays and
// firing ready entries as fresh script runs.
//
// PLAYER-SCRIPT-2 closure: TS Player.processQueues (Player.ts:854-869)
// delegates to processQueue() (walks `this.queue`, the non-weak LinkList)
// and then processWeakQueue() (walks the separate `this.weakQueue`),
// so all non-weak entries (NORMAL/STRONG/LONG) fire BEFORE any weak
// entries on the same tick, regardless of insertion order. goscape
// stores both kinds in a single p.queue slice (discriminated by
// req.Type==QueueWeak); reproducing the TS ordering requires two
// filtered passes — non-weak first, then weak. Each pass decrements
// every matching entry's Delay exactly once per tick (matching the
// original single-pass per-entry semantics).
func (s *Server) processPlayerQueue(p *Player) {
	// TS Player.processQueues (Player.ts:854-865): any STRONG-queue item
	// closes the modal before queues run; then consume the deferred flag
	// (also set by handleCloseModal for the CLOSE_MODAL client packet).
	// TS scans `this.queue` (non-weak LinkList) only — weak entries can't
	// be STRONG (distinct enum values), so scanning all of p.queue is
	// behaviour-equivalent.
	for _, req := range p.queue {
		if req.Type == script.QueueStrong {
			p.requestModalClose = true
			break
		}
	}
	if p.requestModalClose {
		p.requestModalClose = false
		p.CloseModal(true)
	}
	// Pass 1: non-weak (NORMAL/STRONG/LONG). Pass 2: weak.
	// Mirrors TS Player.ts:867-868 (processQueue → processWeakQueue).
	s.processPlayerQueueForType(p, false)
	s.processPlayerQueueForType(p, true)
}

// processPlayerQueueForType is the per-kind helper: one pass over the
// non-weak entries of p.queue (TS `this.queue`) or over the weak ones (TS
// `this.weakQueue`), in insertion order. goscape keeps both kinds in one
// slice; filtering by kind preserves each list's own order.
//
// Mirrors TS Player.processQueue / processWeakQueue (Player.ts:876-919
// @9aadcec4), including HOW the list is walked. At this pin both are explicit
// `for (let request = list.head(); request !== null; request = list.next())`
// loops over a LinkList whose cursor is cached before each body runs.
// linkListWalk reproduces that (see its doc comment); the cases that matter
// here are:
//
//   - A script that re-queues itself (or queues a follow-up of the same kind)
//     while it is the LAST entry is not picked up in this pass. With delay N
//     the follow-up therefore fires N+1 ticks later, and a delay-0 self-requeue
//     runs once per tick rather than looping inside one tick. goscape used to
//     index a live slice, which always picked the new entry up immediately —
//     one tick early on every iteration.
//   - Queued while an EARLIER entry fires, the new entry is reached in the
//     same pass (the "queue speedup" the TS comment calls authentic).
//   - A WEAK entry queued during the non-weak pass is seen by the weak pass
//     that follows; a NON-weak entry queued during the weak pass waits for the
//     next tick (processQueue does not re-run).
//   - An entry removed by the running script (clearqueue, or the weak-queue
//     clear in closeModal) while the cursor is parked on it is still visited
//     once, and ends the pass.
//
// The two loops differ in one thing. processQueue saves `this.queue.cursor`
// before the script and restores it after (Player.ts:892,900), so getqueue
// and clearqueue — which iterate both lists with head()/next() — cannot
// disturb it. processWeakQueue has the same two lines verbatim
// (Player.ts:911,916): it saves and restores the cursor of `this.queue`, not
// of the `this.weakQueue` it is walking. A weak-queue script that calls
// getqueue or clearqueue therefore leaves weakQueue's cursor null, and the
// weak pass ends after that entry: the weak entries behind it are neither
// counted down nor run this tick, and a clearqueue'd entry the cursor was
// parked on is not handed out. That is upstream's behaviour at this pin and
// it is reproduced (Player.weakQueueCursorLost).
func (s *Server) processPlayerQueueForType(p *Player, weak bool) {
	match := func(r *playerQueueRequest) bool { return (r.Type == script.QueueWeak) == weak }
	var cursorLost func() bool
	if weak {
		cursorLost = func() bool { return p.weakQueueCursorLost }
	}
	linkListWalk(&p.queue, playerQueueSeq, match, cursorLost, func(req *playerQueueRequest, _ bool) {
		// Whatever iterated weakQueue before this body does not count: the
		// loop's own head()/next() has just set the cursor again.
		p.weakQueueCursorLost = false
		// TS Player.ts:883-886 — logout-acceleration for LONG entries
		// marked ACCELERATE (args[0] == 0). Force-fires this tick by
		// zeroing the remaining delay before the post-decrement runs.
		// Weak entries are not LONG (distinct enum values), so this
		// guard is a no-op in the weak pass.
		if p.loggingOut && req.Type == script.QueueLong &&
			len(req.IntArgs) > 0 && req.IntArgs[0] == 0 {
			req.Delay = 0
		}
		// TS Player.ts:888 / :907 — `const delay = request.delay--;`
		// reads the PRE-decrement value, then decrements; the gate is
		// `delay <= 0`. So a queue entry enqueued with delay=N fires after
		// N ticks, not N-1.
		delay := req.Delay
		req.Delay--
		// TS gates EVERY entry on `this.canAccess() && delay <= 0` — there
		// is no per-type exception. STRONG's only special behavior is the
		// modal-close pre-pass in processPlayerQueue above; the entry itself
		// still waits for canAccess (delayed || modal || protected).
		if delay > 0 || !p.CanAccess() {
			return
		}
		sf := req.Script
		intArgs := req.IntArgs
		stringArgs := req.StringArgs
		queueType := req.Type
		// TS `request.unlink()` BEFORE the script runs (a no-op for an entry
		// the previous script already unlinked). req must not be used past
		// this point: the slice it points into is about to change.
		linkListRemove(&p.queue, playerQueueSeq, req.seq)
		if sf == nil {
			return
		}
		if queueType == script.QueueLong && len(intArgs) > 0 {
			// TS Player.ts:894-896 — LONG's first int arg is the
			// logoutAction indicator (0 = ACCELERATE, others reserved).
			// Strip before the script sees it. The prepend happens at
			// LONGQUEUE enqueue (handlers.go) and LONGQUEUEVARARG enqueue
			// (handlers_player_vararg.go); both prepend, so the strip is
			// symmetric.
			intArgs = intArgs[1:]
		}
		// TS Player.ts:898,914 — processQueue + processWeakQueue both fire
		// scripts as protected (executeScript(script, true)), as
		// ServerTriggerType.QUEUE.
		s.runScriptFn(sf, p, nil, script.TriggerQueue, true, intArgs, stringArgs)
	})
}

// processPlayerEngineQueue drains one player's engineQueue (NAI-144).
// Mirrors TS Player.processEngineQueue (Player.ts:646-656 @9aadcec4):
//
//	for (let request = this.engineQueue.head(); request !== null; request = this.engineQueue.next()) {
//	    const delay = request.delay--;
//	    if (this.canAccess() && delay <= 0) {
//	        const script = ScriptRunner.init(request.script, this, null, request.args);
//	        this.executeScript(script, true);
//	        request.unlink();
//	    }
//	}
//
// The list is walked with LinkList cursor semantics (linkListWalk): an engine
// entry queued by the last entry's script waits for the next tick. Unlike the
// normal queues, the entry is unlinked AFTER its script has run. The loop
// does not protect its cursor, but no script can iterate engineQueue (getqueue
// and clearqueue only walk queue and weakQueue; unlinkQueuedScript's ENGINE
// arm has no caller), so there is nothing to lose it to.
//
// Distinct from processPlayerQueue: no QueueStrong modal-close pre-pass.
//
// DEVIATION-NAI-144-D4: TS canAccess() (Player.ts:805-812) returns true
// unconditionally when World.shutdown=true; goscape has no equivalent
// shutdown flag and omits this branch. All other gates (delayed, modal,
// protect-equivalent) are functionally identical between TS and goscape's
// CanAccess() — see player_script.go for the full mapping.
//
// Called from processPlayerTurn, between the timers and the interaction.
func (s *Server) processPlayerEngineQueue(p *Player) {
	all := func(*playerQueueRequest) bool { return true }
	linkListWalk(&p.engineQueue, playerQueueSeq, all, nil, func(req *playerQueueRequest, _ bool) {
		// Post-decrement: read old delay, decrement, gate on
		// `canAccess() && delay <= 0`.
		delay := req.Delay
		req.Delay--
		if delay > 0 || !p.CanAccess() {
			return
		}
		sf := req.Script
		intArgs := req.IntArgs
		stringArgs := req.StringArgs
		id := req.seq
		if sf != nil {
			// executeScript(script, true): protected; fires as
			// TriggerQueue (ScriptRunner.init's default).
			s.runScriptFn(sf, p, nil, script.TriggerQueue, true, intArgs, stringArgs)
		}
		linkListRemove(&p.engineQueue, playerQueueSeq, id)
	})
}

// processPlayerTimersOf is TS Player.processTimers(type) (Player.ts:938-954
// @9aadcec4) for one player:
//
//	for (const timer of this.timers.values()) {
//	    if (type !== timer.type) continue;
//	    if (World.currentTick >= timer.clock + timer.interval &&
//	        (timer.type === PlayerTimerType.SOFT || this.canAccess())) {
//	        timer.clock = World.currentTick;
//	        this.executeScript(ScriptRunner.init(timer.script, this, null, timer.args),
//	            timer.type === PlayerTimerType.NORMAL);
//	    }
//	}
//
// `this.timers` is a Map, iterated in INSERTION order while the timer
// scripts may add and remove timers: an entry added during the loop is
// visited, a removed one is not, and re-setting an existing id keeps its
// place. goscape used to sort by script id. playerTimer.seq records the
// insertion order (see SetTimer); the walk below repeatedly takes the live
// timer with the smallest seq above the last one visited, which gives those
// Map semantics without holding an index into a list that is changing.
func (s *Server) processPlayerTimersOf(p *Player, filterType script.PlayerTimerType) {
	if len(p.timers) == 0 {
		return
	}
	// A timer put in the map without going through SetTimer (fixtures) has
	// no place in the order yet; give such timers one, in script-id order.
	var unordered []uint32
	for id, t := range p.timers {
		if t.seq == 0 {
			unordered = append(unordered, id)
		}
	}
	if len(unordered) > 0 {
		slices.Sort(unordered)
		for _, id := range unordered {
			p.timerSeq++
			p.timers[id].seq = p.timerSeq
		}
	}

	var last uint64
	for {
		var t *playerTimer
		for _, cand := range p.timers {
			if cand.seq > last && (t == nil || cand.seq < t.seq) {
				t = cand
			}
		}
		if t == nil {
			return
		}
		last = t.seq

		if t.Type != filterType {
			continue
		}
		// only execute if it's time and able
		// soft timers can execute while busy, normal cannot
		if s.currentTick < t.Clock+t.Interval {
			continue
		}
		if t.Type == script.TimerNormal && !p.CanAccess() {
			continue
		}
		// set clock back to interval
		t.Clock = s.currentTick
		if s.scriptProvider == nil {
			continue
		}
		sf := s.scriptProvider.GetByID(t.ScriptID)
		if sf == nil {
			continue
		}
		// NORMAL timers run protected, SOFT timers do not.
		timerTrigger := script.TriggerTimer
		if t.Type == script.TimerSoft {
			timerTrigger = script.TriggerSoftTimer
		}
		s.runScriptFn(sf, p, nil, timerTrigger, t.Type == script.TimerNormal, t.IntArgs, t.StringArgs)
	}
}

func (s *Server) processClientsOut() {
	// TS World.processClientsOut opens with
	//
	//	this.cycleStats[WorldStat.BANDWIDTH_OUT] = 0; // reset bandwidth counter
	//
	// (World.ts:1111 @9aadcec4). TS, like goscape, writes packets all
	// through the cycle and counts each as it is written
	// (NetworkPlayer.writeInner, NetworkPlayer.ts:241), so this reset
	// discards whatever was counted before client-out: the stat a cycle
	// reports is the bytes written from here to the end-of-cycle snapshot —
	// the info, zone, inventory and stat updates — and not the login burst,
	// script output or relayed chat written earlier. goscape used to reset
	// at the start of the tick so as to count those too.
	s.cycleStats[statBandwidthOut] = 0

	players := s.snapshotPlayers()

	for _, p := range players {
		// TS World.processClientsOut (World.ts:1112-1116 @9aadcec4):
		// `if (!isClientConnected(player)) continue;` — a player whose
		// socket has closed gets no map/info/zone/inv/stat updates at all,
		// so that state is still pending when a reconnect takes the
		// session over.
		if !isClientConnected(p) {
			continue
		}
		p.processOut()
	}
}

func (s *Server) processInfo() {
	players := s.snapshotPlayers()

	// NAI-66: TS World.ts:995 — per-tick refocus before rsbuf compute.
	// Refocuses on a moved PathingEntity target or clears the cached
	// Loc/Obj targetX/Z when the player took zero steps this tick.
	//
	// NAI-93: TS World.ts:996 — buildArea.rebuildNormal() runs in this
	// loop, BEFORE the ComputePlayer calls below, so the
	// rsbuf-cached Origin matches the just-emitted RebuildNormal packet's
	// zoneX/zoneZ. Inverting this order produces stale-origin tele leaves
	// on cross-window teles → Java client AIOOBE in getHeightmapY/getTopLevel.
	// TS comment at World.ts:996 verbatim: "set origin before compute
	// player is why this is above."
	for _, p := range players {
		p.reorient()
		p.buildArea.rebuildNormal()
	}

	// World.ts:1017 @9aadcec4:
	//
	//	const appearance = player.masks & PlayerInfoProt.APPEARANCE ? player.generateAppearance()
	//	    : (player.appearanceBuf ?? player.generateAppearance());
	//
	// The appearance is generated when its mask is set and, mask or no mask,
	// when the player has none yet: rsbuf is always handed one, and puts it
	// in the block of a player that is ADDED to someone's view whether or
	// not the mask is set this tick.
	if s.objTypes != nil && s.invTypes != nil {
		for _, p := range players {
			if p.masks&MaskAppearance != 0 || p.appearanceBuf == nil {
				p.generateAppearance(s.objTypes, s.invTypes, s.currentTick)
			}
		}
	}

	// NAI-66: TS World.ts:1067 @9aadcec4 — npc-side per-tick refocus.
	for _, n := range s.npcLoop {
		n.reorient()
	}

	// Hand every player and npc to rsbuf, which caches each one's mask
	// payloads for this tick (TS rsbuf.computePlayer / computeNpc,
	// World.ts:1019, 1068 @9aadcec4 — the @2004scape/rsbuf crate's
	// renderer); PlayerInfo.Encode and NpcInfo.Encode read them. Pushed
	// AFTER all per-player movement + appearance regen is finalized so
	// coord/originX/originZ/appearanceBuf are stable.
	if s.rsbuf != nil {
		for _, p := range players {
			if p == nil {
				continue
			}
			var sayPtr *string
			if len(p.sayText) > 0 {
				ss := string(p.sayText)
				sayPtr = &ss
			}
			// Send the active faceSquare when set, else the resting orientation
			// (faceAngle; -1 until the player's first focus(), when the forced
			// low-def FACE_COORD falls back to the player's own tile).
			pFaceX, pFaceZ := p.effectiveFaceCoord()
			s.rsbuf.ComputePlayer(int32(p.pid),
				p.x, p.level, p.z,
				p.originX, p.originZ,
				p.tele, p.jump,
				int8(p.runDir), int8(p.walkDir),
				p.visibility,
				p.staffModLevel,
				p.active,
				uint32(p.masks),
				p.appearanceBuf,
				int32(p.lastAppearance),
				int32(p.faceEntity),
				int32(pFaceX), int32(pFaceZ),
				int32(p.OrientationX), int32(p.OrientationZ),
				int32(p.damageAmt), int32(p.damageType),
				int32(p.damage2Amt), int32(p.damage2Type),
				int32(p.CurHP()), int32(p.BaseHP()),
				int32(p.animID), int32(p.animDelay),
				sayPtr,
				p.chatBytes, uint8(p.chatColour), uint8(p.chatEffect), uint8(p.chatRights),
				int32(p.spotanimID), int32(p.spotanimHeight), int32(p.spotanimDelay),
				int32(p.exactStartX), int32(p.exactStartZ),
				int32(p.exactEndX), int32(p.exactEndZ),
				int32(p.exactBegin), int32(p.exactFinish), int32(p.exactDir),
			)
		}

		// NAI-29 Bundle 4 Task 4.5 — parallel-write npc state push.
		// Iterates s.npcLoop (all NPCs, alive and dead) mirroring TS
		// World.ts:1066-1096 which iterates this.npcs unconditionally and
		// passes npc.isActive (= !dead) to rsbuf.computeNpc. RESPAWN-lifecycle
		// dead NPCs must receive ComputeNpc(active=false) each tick so the rsbuf
		// flips Active=false and writeNpcs removes the corpse from client
		// tracking. Skipping dead NPCs (pre-fix "dead-bool divergence") left
		// Active=true in the rsbuf, pinning the corpse indefinitely on clients
		// (B6 live-smoke: "corpse remains on ground after death" — rev-244 B6).
		// DESPAWN-lifecycle dead NPCs have nid=-1 (set by Cleanup in removeNpc)
		// or a valid nid with b.npcs[nid]==nil (set by rsbuf.RemoveNpc) — both
		// cause ComputeNpc to no-op safely (nid<0 guard / nil-slot guard).
		for _, n := range s.npcLoop {
			if n == nil {
				continue
			}
			var sayPtr *string
			if len(n.SayText()) > 0 {
				ss := string(n.SayText())
				sayPtr = &ss
			}
			// Send the active faceSquare when set, else the resting orientation
			// (faceAngle) so the always-forced FACE_COORD low-def orients a
			// fresh NPC south instead of the client's north-east default.
			faceX, faceZ := n.effectiveFaceCoord()
			s.rsbuf.ComputeNpc(int32(n.nid), int32(n.typeId),
				n.x, n.level, n.z,
				n.tele,
				int8(n.runDir), int8(n.walkDir),
				!n.dead, // active = !dead
				uint32(n.Masks()),
				int32(n.FaceEntity()),
				int32(faceX), int32(faceZ),
				int32(n.OrientationX), int32(n.OrientationZ),
				int32(n.DamageAmt()), int32(n.DamageType()),
				int32(n.Damage2Amt()), int32(n.Damage2Type()),
				int32(n.CurHP()), int32(n.BaseHP()),
				int32(n.AnimID()), int32(n.AnimDelay()),
				sayPtr,
				int32(n.SpotAnimID()), int32(n.SpotAnimHeight()), int32(n.SpotAnimDelay()),
			)
		}
	}
}

func (s *Server) processNpcs() {
	// Per-NPC recover mirrors TS World.processNpcs (World.ts:681-690) try/catch
	// around `npc.turn()` → `removeNpc(npc,-1)`. The recovery surface is the
	// counterpart to the despawn-comment claim at npc_ai.go:46-48.
	//
	// The walk is LIVE, like TS's `for (const npc of this.npcs)` over the
	// EntityList's ids array (EntityList.ts:37-47 @9aadcec4): an npc that a
	// turn adds is itself given a turn this tick when its nid is HIGHER than
	// the nid being processed, and not when it is lower (the iterator has
	// already passed that slot). s.npcLoop is kept in ascending nid order
	// (insertNpcLoop), so "inserted behind the cursor" and "lower nid" are
	// the same thing; the cursor is re-found by identity after each turn in
	// case the slice shifted under it. goscape used `range`, which fixes the
	// length up front: an npc spawned during the pass — a kalphite queen's
	// second form, a summoned minion — always waited a tick.
	s.walkNpcLoopLive(func(n *Npc) {
		defer recoverNpc(n, s, "processNpcTurn", s.log)
		n.turn(s)
	})
}

// walkNpcLoopLive calls visit for each npc in s.npcLoop, tolerating
// insertions made by visit itself — see processNpcs.
func (s *Server) walkNpcLoopLive(visit func(*Npc)) {
	for i := 0; i < len(s.npcLoop); i++ {
		n := s.npcLoop[i]
		visit(n)
		if i >= len(s.npcLoop) || s.npcLoop[i] != n {
			if at := slices.Index(s.npcLoop, n); at >= 0 {
				i = at
			}
		}
	}
}

// processZones drives per-tick lifecycle transitions for tracked
// NonPathing entities (Loc / future Obj) and computes the shared
// Enclosed-event buffer for every tracked zone. Mirrors TS
// World.processZones (Engine-TS/.../World.ts:961-986).
//
// The tracker is walked LIVE, as TS walks its LinkList (`for (const event
// of this.locObjTracker.all())`, World.ts:983): the successor is taken
// before each turn runs, so a turn may unlink its own entry, and an entry a
// turn appends is reached later in the same pass — unless it was appended
// while the last entry was being processed. That matters now that the
// lifecycle is a countdown: an entity whose turn re-arms it is decremented
// again in the same pass exactly when TS does so. goscape used to iterate a
// snapshot, which never saw a re-armed entity until the next tick.
func (s *Server) processZones() {
	if s.locObjTracker != nil {
		// The bare type-assert (no comma-ok) panics if the field ever holds
		// something other than *locObjTracker, surfacing the bug loudly
		// rather than silently dropping all per-tick processing.
		t := s.locObjTracker.(*locObjTracker)
		for np := range t.All() {
			switch p := np.Parent().(type) {
			case *entitypkg.Loc:
				s.turnLoc(p, s.currentTick)
			case *entitypkg.Obj:
				s.turnObj(p, s.currentTick)
			}
		}
	}
	for z := range s.zonesTracking {
		z.ComputeShared()
	}
}

// processCleanup mirrors TS World.processCleanup (reset zones/players/npcs/invs).
// L5 DEVIATION (accepted, benign): the within-cleanup reset ORDER differs from
// TS (goscape resets player masks + flags + invs here, then world invs; TS
// orders zones→players→npcs→invs). No cross-step data dependency makes the
// order observable — each reset clears independent end-of-tick state.
func (s *Server) processCleanup() {
	players := s.snapshotPlayers()
	for _, p := range players {
		p.ResetMasks()
		// NAI-72/108 — TS Player.resetEntity(false) at Player.ts:454-467.
		// Reset social/report spam-protect flags so the next tick admits
		// at most one social/report packet per type per player.
		//
		// Deferred resetEntity fields now resolved by NAI-108:
		//   - protect → activeScript.Pointers&PtrProtectedActivePlayer
		//     (already-converged divergence; see interaction.go:308,
		//     player_script.go:276,297-300).
		//   - chatColour/Effect/Rights → moved to ResetMasks per TS fidelity.
		//   - chat msg field → dead field deleted (player.go:196 retired).
		//   - logMessage → TS-only, no goscape consumer (YAGNI).
		// Note: unfocus() is NOT called per-tick (TS resetEntity(false) doesn't
		// either) — nor at login: Engine-TS never unfocuses a player.
		p.socialProtect = false
		p.reportAbuseProtect = false
		// Clear per-player inventory update flags at end-of-tick — AFTER every
		// player's updateInvs (in processInfo) has read them. Clearing inside
		// updateInvs would let the first-processed player consume the flag and
		// starve a cross-player listener (a trade offer shown to the partner
		// via invother_transmit). Mirrors TS World.ts:1140-1147.
		for _, inv := range p.invs {
			if inv != nil {
				inv.Update = false
			}
		}
	}
	// World-shared inventories: clear the update flag, then restock/decay shop
	// stock. Mirrors TS World.ts:1155-1190.
	for _, inv := range s.invs {
		if inv == nil {
			continue
		}
		inv.Update = false
		if s.invTypes == nil || inv.Type < 0 || inv.Type >= len(s.invTypes.Configs) {
			continue
		}
		invType := s.invTypes.Configs[inv.Type]
		if invType == nil || !invType.Restock || len(invType.StockCount) == 0 || len(invType.StockRate) == 0 {
			continue
		}
		for index := range inv.Items {
			item := inv.Items[index]
			if item == nil {
				continue
			}
			hasStockCount := index < len(invType.StockCount)
			// rate 0 would be a modulo-by-zero panic in Go (TS yields NaN and
			// skips); guard it like TS's per-element falsy check.
			hasStockRate := index < len(invType.StockRate) && invType.StockRate[index] != 0
			rateHit := hasStockRate && s.currentTick%int(invType.StockRate[index]) == 0
			// Stock-obj retention is derived inside Add/Remove from the
			// inventory's own InvType (matching TS), so callers no longer
			// pass it.
			switch {
			case hasStockCount && rateHit && item.Count < int(invType.StockCount[index]):
				// Below min → restock one at this slot. Stackable mirrors TS,
				// which reads ObjType.stackable inside add() (World.ts:1173 →
				// Inventory.ts:159). Inert for stackall shops (every shipped
				// restock shop is stackall), but correct for a non-stackall
				// restock shop stocking a stackable obj.
				stackable := false
				if ot := s.objTypeFor(item.Id); ot != nil {
					stackable = ot.Stackable
				}
				inv.Add(item.Id, 1, inventory.AddOpts{BeginSlot: index, AssureFullInsertion: true, Stackable: stackable})
				inv.Update = true
			case hasStockCount && rateHit && item.Count > int(invType.StockCount[index]):
				// Above min → decay one.
				inv.Remove(item.Id, 1, inventory.RemoveOpts{BeginSlot: index, AssureFullRemoval: true})
				inv.Update = true
			case invType.AllStock && (!hasStockCount || invType.StockCount[index] == 0) && s.currentTick%invStockRate == 0:
				// Unlisted stock (e.g. general stores) decays one per minute.
				inv.Remove(item.Id, 1, inventory.RemoveOpts{BeginSlot: index, AssureFullRemoval: true})
				inv.Update = true
			}
		}
	}
	for _, n := range s.npcLoop {
		n.resetPathingEntity()
		n.ResetMasks()
	}
	for z := range s.zonesTracking {
		z.Reset()
	}
	clear(s.zonesTracking)
	// NAI-19: prune DESPAWN-lifecycle dead NPCs from s.npcLoop at
	// end-of-tick. Runs AFTER processInfo's NpcInfo writes (which
	// fire upstream in processTick) so the just-despawned NPC's
	// removal mask is already in the client stream via rsbuf.RemoveNpc.
	s.compactNpcLoop()

	// NAI-29 Bundle 4 Task 4.6 — clear transient rsbuf state at end of
	// tick. Mirrors upstream cleanup at lib.rs:348-363: clears playerGrid
	// (rebuilt fresh each tick from ComputePlayer pushes) and calls
	// Player.cleanup() / Npc.cleanup() on every populated slot to zero
	// transient per-tick fields while preserving persistent ones
	// (Appearance, FaceEntity, OrientationX/Z, Observers).
	if s.rsbuf != nil {
		s.rsbuf.Cleanup()
	}
}

// compactNpcLoop prunes DESPAWN-lifecycle dead NPCs from s.npcLoop.
// Called once per tick from processCleanup AFTER NpcInfo writes have
// completed — the just-despawned NPC's removal mask is already in the
// client write stream via rsbuf.RemoveNpc (called from removeNpc).
// RESPAWN-lifecycle dead NPCs are preserved; their dead=true flips on
// the next lifecycleTick==0 in npc_ai.go's processNpcLifecycle.
//
// Mirrors TS's per-zone linked-list splice in World.removeNpc, which
// goscape can't do safely mid-iteration (s.npcLoop is an append-only
// slice). End-of-tick mark/compact is observably identical at tick
// boundaries.
// Tracked deviation: NAI-19-D-DEFERRED-COMPACT-VS-IMMEDIATE-SPLICE.
func (s *Server) compactNpcLoop() {
	write := 0
	for _, n := range s.npcLoop {
		if n.dead && n.lifecycle == NpcLifecycleDespawn {
			continue
		}
		s.npcLoop[write] = n
		write++
	}
	for i := write; i < len(s.npcLoop); i++ {
		s.npcLoop[i] = nil // GC hint: drop pointer retention
	}
	s.npcLoop = s.npcLoop[:write]
}
