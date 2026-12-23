package world

import (
	"runtime"
	"time"
)

// HealthSnapshot is a point-in-time liveness/observability snapshot
// (arch-29.6), read by the ondemand /healthz and /debug/status handlers
// via an app-level adapter (cmd/goscape/app/modules.go). LastTick is
// time.Unix(0, 0) (the Unix epoch — NOT Go's zero time.Time, which is
// year 1) until the first tick completes, because it is built from
// lastTickNano's atomic zero value via time.Unix(0, n). Callers must
// treat a non-positive LastTick.Unix() as "not yet ticking" rather than
// "stale" — see modules/ondemand/health.go's boot-grace handling.
type HealthSnapshot struct {
	LastTick        time.Time
	CurrentTick     int64
	PlayersOnline   int
	LastCycleMillis int
}

// stampTick copies tick-goroutine-owned state into the cross-goroutine
// atomics HealthSnapshot reads (arch-29.6). Call exactly once per tick,
// from the tick goroutine, right after s.currentTick++ (tick.go).
// cycleMillis is the just-completed tick's wall-clock work duration
// (time.Since(start) in the tick loop) — rev-225 has no lastCycleStats
// array to read it from, so the loop passes it in directly. This is the
// ONLY stamp site — no locks are added to the tick path.
func (s *Server) stampTick(cycleMillis int64) {
	s.lastTickNano.Store(time.Now().UnixNano())
	s.currentTickAtomic.Store(int64(s.currentTick))
	s.lastCycleMillis.Store(cycleMillis)
}

// HealthSnapshot returns a HealthSnapshot built entirely from atomics —
// LastTick/CurrentTick/LastCycleMillis from stampTick, and PlayersOnline
// from playerCount, which is maintained at the two guarded write sites
// (addPlayer/removePlayerInternal; the latter's slot-identity check makes
// its decrement idempotent under double-removal). Safe to call from any
// goroutine.
func (s *Server) HealthSnapshot() HealthSnapshot {
	return HealthSnapshot{
		LastTick:        time.Unix(0, s.lastTickNano.Load()),
		CurrentTick:     s.currentTickAtomic.Load(),
		PlayersOnline:   int(s.playerCount.Load()),
		LastCycleMillis: int(s.lastCycleMillis.Load()),
	}
}

// logCycleProfile is the block that closes TS World.cycle on a debug-profile
// world (World.ts:493-499 @e1dea19f):
//
//	if (Environment.NODE_DEBUG_PROFILE) {
//	    printInfo(`tick ${this.currentTick}: ${cycle}/${this.tickRate} ms, ${heapTotal >> 20} MB heap`);
//	    printDebug(`${players}/${World.PLAYERS} players | ${npcs}/${World.NPCS} npcs | ${zones} zones | ${locs} locs | ${objs} objs`);
//	    printDebug(`${world} ms world | ${clientIn} ms client in | ... | ${cleanup} ms cleanup`);
//	}
//
// One info record for the tick and one debug record each for the population
// and the per-phase times. World.PLAYERS is Environment.NODE_MAX_PLAYERS
// (World.ts:117), which at this pin TS reads for this line only — the player
// array is a fixed 2048 (World.ts:148) — so node_max_players is reported as
// configured. Not included: the zone, loc and obj totals of the second line
// (the zone map has no counters for them).
func (s *Server) logCycleProfile(cycleMillis int64) {
	var mem runtime.MemStats
	runtime.ReadMemStats(&mem)
	s.logTick.Info("tick profile",
		"tick", s.currentTick,
		"cycle_ms", cycleMillis,
		"tick_rate_ms", s.tickRate.Milliseconds(),
		"heap_mb", mem.HeapSys>>20,
	)
	s.logTick.Debug("tick profile: population",
		"players", s.getTotalPlayers(), "max_players", s.cfg.NodeMaxPlayers, // World.PLAYERS
		"npcs", len(s.npcLoop), "max_npcs", s.npcListSize(), // World.NPCS
	)
	st := &s.cycleStats
	s.logTick.Debug("tick profile: phases",
		"world_ms", st[statWorld], "client_in_ms", st[statClientIn], "npc_ms", st[statNpc],
		"player_ms", st[statPlayer], "logout_ms", st[statLogout], "login_ms", st[statLogin],
		"zone_ms", st[statZone], "client_out_ms", st[statClientOut], "cleanup_ms", st[statCleanup],
	)
}
