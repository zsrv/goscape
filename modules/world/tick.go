package world

import (
	"context"
	"log/slog"
	"slices"
	"time"

	entitypkg "github.com/zsrv/goscape/pkg/entity"
	"github.com/zsrv/goscape/pkg/inventory"
	gameserver "github.com/zsrv/goscape/pkg/io/protocol/game/server"
	loginresp "github.com/zsrv/goscape/pkg/io/protocol/login/resp"
	"github.com/zsrv/goscape/pkg/objtype"
	"github.com/zsrv/goscape/pkg/rsbuf"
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
)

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
	for {
		// NAI-REBUILD-ASYNC — drain at top-of-body so Reload runs before
		// any per-tick work observes mid-swap state. Mirrors
		// processShutdown's top-of-body placement.
		select {
		case r := <-s.rebuildResult:
			s.handleRebuildResult(r)
		default:
		}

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
		s.cycleStats[statCycle] = uint16(time.Since(start).Milliseconds()) // TS W.ts:487
		s.snapshotCycleStats()                                             // TS W.ts:489-500

		s.currentTick++
		s.stampTick() // arch-29.6: mirror tick state into health-snapshot atomics

		// NAI-188: re-read s.tickRate every iteration so ::speed
		// mutations take effect on the next sleep. Named currentRate
		// (not rate) to avoid shadowing the parameter; per memory
		// plan_var_name_collision.
		currentRate := s.tickRate
		nextTick = nextTick.Add(currentRate)
		delay := max(currentRate-time.Since(start)-drift, 0)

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
	// start. BANDWIDTH_IN is reset at its own TS-cited point
	// (World.ts:629). Mirrors the implicit zero that TS achieves by
	// assigning cycleStats[X] = Date.now() - start once per section.
	s.resetCycleTimes()

	// PORTING-EXCEPTION (rev244-b4-bwout-reset, BANDWIDTH_OUT reset
	// moved to tick start): TS resets at World.ts:1111 — the head of
	// processClientsOut, which is TS's ONLY write pass, so the stat
	// covers every byte written that cycle. goscape emits packets
	// incrementally THROUGHOUT the tick (login resync, script-driven
	// sends, relay-action friends/PM packets), so resetting at the TS
	// line would silently drop everything written before client-out.
	// Resetting here preserves the stat's TS-INTENT ("bytes out this
	// cycle") at the cost of the literal reset-line position. See
	// docs/PORTING.md §B4.
	s.cycleStats[statBandwidthOut] = 0

	// The order below is TS World.cycle (World.ts:340-380 @1d25566c):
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

	// ── WORLD (TS World.processWorld, World.ts:531-592) ──────────────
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

	// ── CLIENT_IN (TS World.processClientsIn, World.ts:598-646) ──────
	// BANDWIDTH_IN reset matches TS World.ts:604 (before the player loop
	// that accumulates bytes-read into cycleStats[BANDWIDTH_IN]).
	t0 = time.Now()
	s.cycleStats[statBandwidthIn] = 0
	s.processClientsIn()
	s.addCycleTime(statClientIn, t0)

	// Spawn triggers, despawn triggers (TS World.ts:356). No TS stat bucket
	// of its own; folded into WORLD.
	t0 = time.Now()
	s.processNpcEventQueue()
	s.addCycleTime(statWorld, t0)

	// ── NPC (TS World.processNpcs, World.ts:665-676) ─────────────────
	// Before the players: a player's processInteraction must see where the
	// npcs are THIS tick (NAI-217).
	t0 = time.Now()
	s.processNpcs()
	s.addCycleTime(statNpc, t0)

	// ── PLAYER (TS World.processPlayers, World.ts:687-736) ───────────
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
	// BANDWIDTH_OUT reset: moved to tick start — see the
	// PORTING-EXCEPTION (rev244-b4-bwout-reset) note there (TS resets
	// at World.ts:1111, but goscape writes throughout the tick).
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
// registry mid-iteration, so ranging players.all() directly would
// misbehave. (playerList.all() ranges the playerLoop bucket slices —
// rev-254 processing order, bucket then login order — and a concurrent
// loopUnlink shifts bucket entries under the range. The TS HashTable
// iterator instead pre-reads node.next before yielding; snapshotting is
// simpler and preserves the existing tick-goroutine ownership
// invariant.)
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
		// server's answer (World.ts:1911-1958 @1d25566c), then
		// World.processLogins (World.ts:808-956). queueLogin has sent
		// nothing yet.

		// onLoginMessage L1911-1912, 1945-1958:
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
		// (onLoginMessage L1922-1927 and processLogins L811-820: the same
		// test, reply 5 both times).
		if s.isUsernameLoggingOut(p.username) {
			p.AddSessionLog(LoggerEventTypeEngine, "Tried to log in - old session is mid-logout")
			s.rejectQueuedLogin(p, loginresp.OpDuplicate.Opcode)
			continue
		}

		// onLoginMessage L1929-1941:
		//
		//	if (!Environment.node.members && !this.gameMap.isFreeToPlay(player.x, player.z)) {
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
			// reconnect a new socket with player in the world (L823-852).
			if p.reconnecting {
				s.reconnectPlayer(other, p)
				continue
			}
			// player already logged in (L855-867).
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
		// World.ts:1900-1905). The window is a tick wide and the mid-logout
		// check above covers most of it; for the rest, turn the client away
		// with reply 11 and let it log in again normally.
		if p.reconnecting && p.client.reconnectHasSave {
			p.AddSessionLog(LoggerEventTypeEngine, "Tried to reconnect - session is gone")
			s.rejectQueuedLogin(p, loginresp.OpLoginServerRejected.Opcode)
			continue
		}

		// prevent logging in when the server is shutting down (L870-877).
		if s.shutdownSoon() {
			p.AddSessionLog(LoggerEventTypeEngine, "Tried to log in - server is shutting down")
			s.forceLogoutQueuedLogin(p, loginresp.OpUpdateInProgress.Opcode)
			continue
		}

		// normal login process (L880-889).
		if err := s.addPlayer(p); err != nil {
			// world full
			p.AddSessionLog(LoggerEventTypeEngine, "Tried to log in - world full")
			s.forceLogoutQueuedLogin(p, loginresp.OpServerFull.Opcode)
			continue
		}

		// L893-907. The reply is unencrypted and must be the first thing on
		// the wire; every packet the login burst below writes follows it in
		// the same buffer. TS: always opcode 2, then min(staffModLevel, 2),
		// then 1 (mouse tracking can only be enabled on login).
		if isClientConnected(p) {
			if p.reconnecting {
				p.AddSessionLog(LoggerEventTypeModerator, "Logged in (client reports reconnecting)")
			} else {
				p.AddSessionLog(LoggerEventTypeModerator, "Logged in")
			}
			p.client.bufw.WriteByte(loginresp.OpOK.Opcode)
			p.client.bufw.WriteByte(byte(min(p.client.staffModLevel, 2)))
			p.client.bufw.WriteByte(1)
		}

		p.lastConnected = s.currentTick
		p.lastResponse = s.currentTick
		p.originX = p.x
		p.originZ = p.z

		// NAI-S2-D-PLAYERLOGIN-AT-PROCESSLOGINS: register the player on
		// the friends server when they enter the world. Mirrors TS's
		// PLAYER_LOGIN-on-world-entry semantics. On cap-rejection the
		// world logs warn and continues — TS-faithful: the friends-
		// server is silent toward the world on rejection (TS
		// FriendServer.ts:128-132 early-returns without notifying).
		s.friendsPlayerLogin(p)

		// NAI-S4A: start the SubscribeUpdates stream subscriber.
		// Lives until logout/disconnect cancels p.friendsSubCancel.
		if s.friendsClient != nil && p.username != "" {
			subCtx, subCancel := context.WithCancel(context.Background())
			p.friendsSubCancel = subCancel
			p.friendsSub = newFriendsSubscriber(s.friendsClient, int32(s.cfg.NodeID), s.cfg.NodeProfile, p.username37, s.friendsDispatcher, s.logFriends)
			go p.friendsSub.run(subCtx)
		}

		p.masks |= MaskAppearance

		// First-tick PlayerInfo must emit a teleport block so the client can
		// set localPlayer to a real scene-local position. Without this the
		// client's RebuildNormal adjustment drops localPlayer to negative
		// absolute X = -(sceneBaseTileX * 128) and crashes in getHeightmapY.
		p.tele = true
		p.jump = true

		// NAI-182 — reconnect branches to onReconnect's TS-faithful
		// resync path; fresh login runs the standard onLogin emit
		// sequence. p.reconnecting is set by the login codec
		// (server.go:650) based on OpReqGameReconnect.
		if p.reconnecting {
			onReconnect(s, p)
			// rebuildNormal will clear p.reconnecting later in processInfo.
		} else {
			// Fresh-login emit sequence per TS Player.onLogin
			// (Player.ts:486-504 @43e02957). DEVIATION-NAI-182-D4 omits
			// IF_CLOSE.
			sendChatFilterSettings(p, p.publicChat, p.privateChat, p.tradeDuel)
			// Friends-list bootstrap status right after CHAT_FILTER_SETTINGS
			// (TS Player.ts:496-501 @43e02957). With a friends server,
			// status 1 ("connecting"); the relayed list later completes with
			// a status-2 emit (bridges.go OnFriendlistUpdate, TS
			// World.ts:2008). Without one, status 2 immediately plus the
			// empty UPDATE_IGNORELIST bootstrap. 254 INVERTS the 245.2
			// conditional (was `if (!FRIEND_SERVER) UpdateIgnoreList([])`);
			// retires DEVIATION-NAI-182-D5-NO-DEFENSIVE-IGNORELIST-LOGIN-EMIT.
			// Gate mirrors TS Environment.FRIEND_SERVER: s.friendsClient is
			// non-nil iff FriendsServerEnabled and the client dialed
			// (world.go:66-75) — same gate as the PlayerLogin RPC below.
			if s.friendsClient != nil {
				sendFriendlistLoaded(p, 1)
			} else {
				sendFriendlistLoaded(p, 2)
				sendUpdateIgnoreList(p, nil)
			}
			// TS UpdatePidEncoder (unchanged @2e3bcf43): p2 + pbool.
			// TS Player.ts:500 `new UpdatePid(this.slot, this.members)` —
			// the wire value is the player's slot; members is the
			// player's own membership flag.
			sendUpdatePid(p, p.slot, p.members)
			sendResetClientVarCache(p)
			if s.varpTypes != nil {
				for i, vt := range s.varpTypes.Configs {
					if vt != nil && vt.Transmit {
						p.writeVarp(i, p.varps[i])
					}
				}
			}
			sendResetAnims(p)

			// Post-onLogin UPDATE_REBOOT_TIMER emit if shutdown pending.
			// Mirrors TS World.processLogins (World.ts:944-946).
			if s.shutdownTick != -1 {
				sendUpdateRebootTimer(p, s.shutdownTick-s.currentTick)
			}
		}

		// Fire the LOGIN trigger if the cache has one. Sub-spec RuneScript S3.
		// DEVIATION SEC1-D1: TS has no per-player catch here (a throw
		// reaches cycle()'s catch and the process exits). goscape contains
		// the panic to this player: recoverPlayer logs, flags requestLogout
		// and closes the socket, so one corrupt save/script cannot take the
		// world down. Closure so the deferred recover runs per player.
		if s.scriptProvider != nil {
			func() {
				defer recoverPlayer(p, "loginTrigger", s.logTick)
				sf := s.scriptProvider.GetByTrigger(script.TriggerLogin, -1, -1)
				s.runScriptFn(sf, p, nil, script.TriggerLogin, true, nil, nil)
			}()
		}

		// TS Player.ts:511-512 — establish the "imaginary previous step
		// from the west" so followX/Z reads a valid coord before the
		// player takes their first step. Mirrors the teleport-time
		// init at player_script.go:565-566. Required for player-follow:
		// a follower's pathToPathingTarget arm at interaction.go:802-809
		// reads the leader's followX/Z (= leader.lastStepX/Z, refreshed
		// by NAI-174 T1's unconditional top writes). Without this init,
		// a stationary post-login leader has followX/Z = (-1, -1) and
		// followers queue queueWaypoint(-1, -1) → SW partial-path stall
		// (NAI-174 Bug 1 — half of NAI-173-FU-FOLLOW-MODE-INVESTIGATION).
		p.lastStepX = p.x - 1
		p.lastStepZ = p.z

		// p.input is allocated in newPlayer (TS Player.ts:428 ctor
		// parity; the 254 InputTracking has no tick-scheduled state).
		// session is normally assigned in newPlayer() from the
		// PlayerLoginResponse.session_uuid; the "headless" fallback
		// below covers standalone-world and unit-test paths that bypass
		// the login bridge.
		if p.session == "" {
			p.session = "headless"
		}
	}
}

// initLoginPlayer gives a queued login the state the TS Player constructor
// builds before PlayerLoading.load fills it in (Player.ts:418-447
// @1d25566c): an empty inventory table and registry-sized, type-seeded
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

	for _, p := range players {
		force := false
		if s.shutdown() {
			// TS World.ts:743-746: `if (this.shutdown || this.currentTick -
			// player.lastResponse >= World.TIMEOUT_NO_RESPONSE)` — "world
			// shutdown or x-logged / timed out for 60s: force logout".
			p.loggingOut = true
			force = true
			p.setCloseReason(closeReasonCodeShutdown)
		} else if s.currentTick-p.lastResponse >= timeoutNoResponse {
			p.loggingOut = true
			force = true
			p.setCloseReason(closeReasonCodeTimeout)
		} else if s.currentTick-p.lastConnected >= timeoutNoConnection {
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

// processPlayers is TS World.processPlayers (World.ts:687-736 @1d25566c):
// every player takes their WHOLE turn before the next player starts.
//
//	for (const player of this.playerLoop.all()) {
//	    if (player.delayed && this.currentTick >= player.delayedUntil) player.delayed = false;
//	    // resume suspended script
//	    player.processQueues();
//	    if (!player.loggingOut) { processTimers(NORMAL); processTimers(SOFT); }
//	    player.processEngineQueue();
//	    player.setFaceEntity(); player.reorientEntity();
//	    player.processInteraction();          // interactions + movement
//	    player.reorient();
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
	// Face the interaction target — both halves, the same tick the op set
	// the target and before processInteraction can clear it: the
	// FACE_ENTITY mask, plus the serverside faceAngle toward a pathing
	// target (for new observers).
	p.setFaceEntity()
	p.reorientEntity()
	// - interactions
	// - movement
	p.processInteraction()
	// After movement: face a loc/obj target if we walked over and held
	// still (needs stepsTaken).
	p.reorient()
	// - run energy
	p.updateEnergy()
	if p.masks&MaskExactMove == 0 {
		p.validateDistanceWalked()
	}
}

// resumePlayerScript expires an elapsed delay and resumes the player's
// suspended script (TS World.ts:691-696).
func (s *Server) resumePlayerScript(p *Player) {
	if p.delayed && s.currentTick >= p.delayedUntil {
		p.delayed = false
	}
	if !p.delayed && p.activeScript != nil &&
		p.activeScript.Execution == script.Suspended {
		state := p.activeScript
		state.Execution = script.Running
		s.resumeOrFinish(state, p)
	}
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
// Mirrors TS Player.processQueue / processWeakQueue (Player.ts:897-927
// @1d25566c), including HOW the list is walked: `for (const request of
// this.queue.all())` iterates a LinkList whose cursor is cached before each
// body runs. linkListWalk reproduces that (see its doc comment); the cases
// that matter here are:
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
func (s *Server) processPlayerQueueForType(p *Player, weak bool) {
	match := func(r *playerQueueRequest) bool { return (r.Type == script.QueueWeak) == weak }
	linkListWalk(&p.queue, playerQueueSeq, match, func(req *playerQueueRequest, _ bool) {
		// TS Player.ts:899-902 — logout-acceleration for LONG entries
		// marked ACCELERATE (args[0] == 0). Force-fires this tick by
		// zeroing the remaining delay before the post-decrement runs.
		// Weak entries are not LONG (distinct enum values), so this
		// guard is a no-op in the weak pass.
		if p.loggingOut && req.Type == script.QueueLong &&
			len(req.IntArgs) > 0 && req.IntArgs[0] == 0 {
			req.Delay = 0
		}
		// TS Player.ts:904 / :918 — `const delay = request.delay--;`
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
			// TS Player.ts:907-909 — LONG's first int arg is the
			// logoutAction indicator (0 = ACCELERATE, others reserved).
			// Strip before the script sees it. The prepend happens at
			// LONGQUEUE enqueue (handlers.go) and LONGQUEUEVARARG enqueue
			// (handlers_player_vararg.go); both prepend, so the strip is
			// symmetric.
			intArgs = intArgs[1:]
		}
		// TS Player.ts:911,923 — processQueue + processWeakQueue both fire
		// scripts as protected (executeScript(script, true)), as
		// ServerTriggerType.QUEUE.
		s.runScriptFn(sf, p, nil, script.TriggerQueue, true, intArgs, stringArgs)
	})
}

// processPlayerEngineQueue drains one player's engineQueue (NAI-144).
// Mirrors TS Player.processEngineQueue (Player.ts:660-670 @1d25566c):
//
//	for (const request of this.engineQueue.all()) {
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
// normal queues, the entry is unlinked AFTER its script has run.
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
	linkListWalk(&p.engineQueue, playerQueueSeq, all, func(req *playerQueueRequest, _ bool) {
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

// processPlayerTimersOf is TS Player.processTimers(type) (Player.ts:945-961
// @1d25566c) for one player:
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
	players := s.snapshotPlayers()

	for _, p := range players {
		// TS World.processClientsOut (World.ts:1101-1104 @1d25566c):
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
	// rev-274 perf gate (TS World.ts:979-981 @dee467c8): an empty world has
	// no observers, so the info-processing pass (player reorient/rebuild +
	// rsbuf player/npc compute) can produce no visible work. Short-circuit
	// before doing any of it. TS: `if (this.getTotalPlayers() === 0) return;`.
	if s.getTotalPlayers() == 0 {
		return
	}

	players := s.snapshotPlayers()

	// facing (reorientEntity/reorient) runs in the player's turn
	// (processPlayers), not here. TS World.ts:992 @4c95f87e (e31a8719).
	//
	// NAI-93: TS World.ts:996 — buildArea.rebuildNormal() runs in this
	// loop, BEFORE the ComputePlayers/ComputePlayer calls below, so the
	// rsbuf-cached Origin matches the just-emitted RebuildNormal packet's
	// zoneX/zoneZ. Inverting this order produces stale-origin tele leaves
	// on cross-window teles → Java client AIOOBE in getHeightmapY/getTopLevel.
	// TS comment at World.ts:996 verbatim: "set origin before compute
	// player is why this is above."
	for _, p := range players {
		p.buildArea.rebuildNormal()
	}

	// Regenerate appearance buffer for any player whose MaskAppearance is set
	// (set on login, and when equipment changes). Without this pass, the client
	// allocates a zero-length appearance buffer and throws
	// ArrayIndexOutOfBoundsException when parsing gender/headicons/body slots.
	if s.objTypes != nil && s.invTypes != nil {
		for _, p := range players {
			if p.masks&MaskAppearance != 0 {
				p.generateAppearance(s.objTypes, s.invTypes, s.currentTick)
			}
		}
	}

	sources := make([]rsbuf.PlayerSource, len(players))
	for i, p := range players {
		sources[i] = p
	}
	s.renderer.ComputePlayers(sources)

	// facing (reorientEntity/reorient) runs in Npc.turn(), not here. TS
	// World.ts:1045 @4c95f87e (e31a8719).
	npcSources := make([]rsbuf.NpcSource, len(s.npcLoop))
	for i, n := range s.npcLoop {
		npcSources[i] = n
	}
	s.renderer.ComputeNpcs(npcSources)

	// NAI-29 Bundle 4 Task 4.4 — parallel-write to rsbuf state. Existing
	// Encode/EncodeNpc path doesn't yet read this; NAI-30 does the
	// read-flip. Pushed AFTER all per-player movement + appearance regen
	// is finalized so coord/originX/originZ/appearanceBuf are stable.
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
			// (faceAngle, south on login) so the always-forced FACE_COORD
			// low-def orients a fresh player south, not north-east.
			pFaceX, pFaceZ := p.effectiveFaceCoord()
			s.rsbuf.ComputePlayer(int32(p.slot),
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
				n.jump, // rev-274 add-leaf jump bit (World.ts:1048 @dee467c8)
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
	// EntityList's ids array (EntityList.ts:36-46 @1d25566c): an npc that a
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
// of this.locObjTracker.all())`, World.ts:966): the successor is taken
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
		// either). The default-south orientation is seeded once at login
		// (addPlayer → p.unfocus()); respawn-after-death re-seeding remains
		// part of the Player death sub-spec.
		p.socialProtect = false
		p.reportAbuseProtect = false
		// Clear per-player inventory update tracking at end-of-tick — AFTER
		// every player's updateInvs (in processInfo) has read both the update
		// flag and the dirty-slot set. Clearing inside updateInvs would let the
		// first-processed player consume them and starve a cross-player listener
		// (a trade offer shown to the partner via invother_transmit). 274:
		// ResetTracking clears both inv.update and inv.dirtySlots. Mirrors TS
		// World.ts:1140 (inv.resetTracking()).
		for _, inv := range p.invs {
			if inv != nil {
				inv.ResetTracking()
			}
		}
	}
	// World-shared inventories: reset tracking, then restock/decay shop stock.
	// 274: ResetTracking clears both inv.update and inv.dirtySlots; the restock
	// add/remove below re-dirty exactly the slots they touch, so the next
	// tick's partial update carries only the restocked slots. Mirrors TS
	// World.ts:1151-1186.
	for _, inv := range s.invs {
		if inv == nil {
			continue
		}
		inv.ResetTracking()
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
				// Below min → restock one at this slot. 274: bare 3-param add
				// (beginSlot=index) — TS World.ts:1170 `inv.add(item.id, 1,
				// index)`. Stackable mirrors TS, which reads ObjType.stackable
				// inside add() (Inventory.ts:108-109); inert for stackall shops
				// (every shipped restock shop is stackall), but correct for a
				// non-stackall restock shop stocking a stackable obj.
				stackable := false
				if ot := s.objTypeFor(item.Id); ot != nil {
					stackable = ot.Stackable
				}
				inv.Add(item.Id, 1, index, stackable)
				inv.Update = true
			case hasStockCount && rateHit && item.Count > int(invType.StockCount[index]):
				// Above min → decay one. 274: bare 3-param remove (TS
				// World.ts:1176 `inv.remove(item.id, 1, index)`).
				inv.Remove(item.Id, 1, index)
				inv.Update = true
			case invType.AllStock && (!hasStockCount || invType.StockCount[index] == 0) && s.currentTick%invStockRate == 0:
				// Unlisted stock (e.g. general stores) decays one per minute.
				inv.Remove(item.Id, 1, index)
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
