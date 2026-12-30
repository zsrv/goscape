package world

import (
	"math"
	"time"

	"github.com/zsrv/goscape/pkg/io/packet"
	gameserver "github.com/zsrv/goscape/pkg/io/protocol/game/server"
)

// sendUpdateRebootTimer writes one UPDATE_REBOOT_TIMER packet carrying
// the remaining tick count (NOT seconds). Mirrors TS
// UpdateRebootTimerEncoder (`buf.p2(message.ticks)`). NAI-182.
func sendUpdateRebootTimer(p *Player, ticks int) {
	buf := packet.NewPacket(nil)
	buf.P2(uint16(int16(ticks)))
	p.writeOut(gameserver.OpUpdateRebootTimer, buf.Bytes())
}

// rebootTimer schedules a world reboot in `duration` ticks and
// broadcasts the new countdown to every connected player.
// Mirrors TS World.rebootTimer (World.ts:1787-1793).
// NAI-182.
func (s *Server) rebootTimer(duration int) {
	s.shutdownTick = s.currentTick + duration
	if duration > 0 {
		s.log.Info("server shutting down", "seconds", math.Ceil((time.Duration(duration) * defaultTickRate).Seconds()))
	} else {
		s.log.Info("server shutting down now")
	}
	for p := range s.players.all() {
		sendUpdateRebootTimer(p, s.shutdownTick-s.currentTick)
	}
}

// isPendingShutdown reports whether a shutdown is currently scheduled.
// Mirrors TS World.isPendingShutdown (World.ts:1795-1797). Equivalent
// to s.shutdownTicksRemaining() > -1. NAI-182.
func (s *Server) isPendingShutdown() bool {
	return s.shutdownTicksRemaining() > -1
}

// shutdown reports whether the world has reached or passed its
// scheduled shutdown tick. Mirrors TS World.shutdown getter
// (World.ts:197-199): `shutdownTick != -1 && currentTick >= shutdownTick`.
// Used by (*Player).CanAccess to relax protection rules once the world
// is winding down (TS Player.ts:806-808 — "once the world has gone past
// shutting down, no protection rules apply").
func (s *Server) shutdown() bool {
	return s.shutdownTick != -1 && s.currentTick >= s.shutdownTick
}

// shutdownSoon reports whether a shutdown is scheduled and currently
// within the final 50-tick (~30s at 600ms/tick) pre-shutdown window.
// Mirrors TS World.shutdownSoon getter (World.ts:202-204):
// `shutdownTick != -1 && currentTick >= shutdownTick - 50`. Used by
// (*client).handleLogin (server.go) to reject new logins so we don't
// admit a player the upcoming shutdown will immediately evict — TS
// processLogins (World.ts:884-890) gates new-player admission on the
// same predicate. world-tick-3.
func (s *Server) shutdownSoon() bool {
	return s.shutdownTick != -1 && s.currentTick >= s.shutdownTick-50
}

// shutdownTicksRemaining returns shutdownTick - currentTick. Returns a
// negative number when no shutdown is scheduled (shutdownTick == -1).
// Mirrors TS World.shutdownTicksRemaining (World.ts:1799-1801). NAI-182.
func (s *Server) shutdownTicksRemaining() int {
	return s.shutdownTick - s.currentTick
}

// processShutdown runs at the top of s.tick() when s.shutdownTick != -1
// && s.currentTick >= s.shutdownTick. Mirrors TS World.processShutdown
// (World.ts:1198-1226). NAI-182.
func (s *Server) processShutdown() {
	// (a) TS World.processShutdown (World.ts:1208-1214 @1d25566c):
	//
	//	for (const player of this.playerLoop.all()) {
	//	    if (isClientConnected(player)) { player.logout(); player.client.close(); }
	//	}
	//
	// Every client is logged out and disconnected. Removing the players is
	// processLogouts' job: its `if (this.shutdown || ...)` arm sets
	// loggingOut and FORCES the logout past preventLogoutUntil
	// (World.ts:743-746). goscape used to set loggingOut here instead,
	// without the force — so during a shutdown a player in combat stayed
	// connected and playing until their combat timer ran out.
	for p := range s.players.all() {
		if isClientConnected(p) {
			p.setCloseReason(closeReasonCodeShutdown)
			logoutAndClose(p)
		}
	}

	duration := s.currentTick - s.shutdownTick

	// (b) After 1024 ticks (~10 minutes at 600ms/tick), force-remove EVERY
	// remaining player by calling removePlayer directly and unconditionally.
	// Mirrors TS World.processShutdown (World.ts:1207-1213), which loops over
	// players list and calls this.removePlayer(player) inline — no
	// canAccess / queue / engineQueue gate.
	//
	// We deliberately bypass the normal processLogouts drain (block (a)'s
	// loggingOut path) here: processLogouts' inner gate
	//   if !p.CanAccess() || len(p.engineQueue) > 0 || !queueDiscardable { continue }
	// (tick.go) would skip any player stuck in !CanAccess() (delayed / open
	// modal / active protected script), with pending engineQueue work, or
	// holding a non-discardable queue entry — so a single such player would
	// hang shutdown forever. The 1024-tick deadline exists precisely to evict
	// those stuck players, so removal must be direct.
	//
	// removePlayerOnTick → removePlayerInternal is idempotent (slot-identity
	// guard at server.go) and is the same removal helper processLogouts
	// itself invokes. Snapshot first: removePlayerInternal calls
	// s.players.remove which zeroes slots in the live list; iterating
	// the live list while removing would observe empty slots mid-scan.
	if duration >= 1024 {
		s.playersMu.RLock()
		var stuck []*Player
		for p := range s.players.all() {
			stuck = append(stuck, p)
		}
		s.playersMu.RUnlock()
		for _, p := range stuck {
			s.log.Error("player force removed", "player", p.username)
			p.setCloseReason(closeReasonCodeShutdown)
			s.removePlayerOnTick(p)
		}
	}

	// (c) Graceful exit when zero players remain and the login service has
	// all their saves (TS World.ts:1227-1231, `online === 0 &&
	// this.logoutRequests.size === 0`): a world that is told to reboot while
	// the login service is away waits for it. TS calls
	// process.exit(0); goscape signals via shutdownGraceful + closes
	// gracefulExit. The tick loop returns; Server.Run() selects on
	// gracefulExit and returns nil; world.go runFn checks
	// shutdownGraceful to distinguish from "unexpected" stop.
	//
	// We deliberately do NOT close(s.quit) — the dskit stoppingFn later
	// calls Server.Shutdown() which closes s.quit; double-close would panic.
	online, unsaved := s.getTotalPlayers(), s.pendingLogouts()
	if online == 0 && unsaved == 0 {
		s.shutdownGraceful = true
		close(s.gracefulExit)
	}

	// (d) world-tick-4: once shutdown has been processing for more than
	// 2 ticks (~1.2s, enough to flush queued logout packets), kick the
	// tick rate to 0 so the remaining drain runs as fast as possible.
	// Mirrors TS World.processShutdown (World.ts:1222-1225). The 1024-
	// tick force-removal deadline is reached in seconds rather than the
	// ~10 minutes a normal 600ms cadence would take.
	//
	// Not while only saves are left: nothing in the world makes them arrive
	// sooner, and TS spins here for as long as the login server is away.
	if duration > 2 {
		s.tickRate = 0
		if online == 0 && unsaved > 0 {
			s.tickRate = defaultTickRate
		}
	}
}
