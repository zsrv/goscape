package world

import (
	"runtime"
	"time"
)

// WorldStat indexes the per-cycle stats arrays. Order mirrors TS
// WorldStat.ts:1-14 exactly (identical at both pins — 225 and 244).
const (
	statCycle        = iota // 0
	statWorld               // 1
	statClientIn            // 2
	statNpc                 // 3
	statPlayer              // 4
	statLogout              // 5
	statLogin               // 6
	statZone                // 7
	statClientOut           // 8
	statCleanup             // 9
	statBandwidthIn         // 10
	statBandwidthOut        // 11
	numWorldStats           // 12 — iota continuation; auto-tracks the list above
)

// addCycleTime accumulates elapsed wall-clock ms into cycleStats[stat].
// TS assigns once per section (cycleStats[X] = Date.now() - start);
// goscape's tick pipeline splits several TS sections into multiple passes
// (documented deviations NAI-93/NAI-122/NAI-217 et al.), so the Go shape
// zeroes the timing stats at tick start (resetCycleTimes) and ACCUMULATES
// per pass — the per-section total is the same sum TS measures. The
// counters are plain numbers at this pin and do not wrap (see
// Server.cycleStats).
func (s *Server) addCycleTime(stat int, start time.Time) {
	s.cycleStats[stat] += int(time.Since(start).Milliseconds())
}

// resetCycleTimes zeroes the ten timing entries at tick start. The two
// bandwidth counters are NOT touched here: each resets where TS resets it,
// BANDWIDTH_IN at the head of client-in (World.ts:629 @9aadcec4) and
// BANDWIDTH_OUT at the head of client-out (World.ts:1111).
func (s *Server) resetCycleTimes() {
	for i := statCycle; i <= statCleanup; i++ {
		s.cycleStats[i] = 0
	}
}

// snapshotCycleStats copies cycleStats into lastCycleStats at cycle end.
// Mirrors TS World.ts:489-500. Tick-goroutine-only.
func (s *Server) snapshotCycleStats() {
	s.lastCycleStats = s.cycleStats
}

// LastCycleStat returns lastCycleStats[stat], the surface the MAP_LAST*
// debug script ops read (DebugOps.ts:20-68). Tick-goroutine-only (script
// execution runs on-tick).
func (s *Server) LastCycleStat(stat int) int {
	if stat < 0 || stat >= numWorldStats {
		return 0
	}
	return s.lastCycleStats[stat]
}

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
// from the tick goroutine, right after s.currentTick++ (tick.go) so
// lastCycleStats already reflects the tick that just completed
// (snapshotCycleStats runs earlier in the same tick body). This is the
// ONLY stamp site — no locks are added to the tick path.
func (s *Server) stampTick() {
	s.lastTickNano.Store(time.Now().UnixNano())
	s.currentTickAtomic.Store(int64(s.currentTick))
	s.lastCycleMillis.Store(int64(s.lastCycleStats[statCycle]))
}

// HealthSnapshot returns a HealthSnapshot built entirely from atomics —
// LastTick/CurrentTick/LastCycleMillis from stampTick, and PlayersOnline from
// playerList.count, which is an atomic.Int32 mutated only at the two guarded
// write sites (playerList.set/remove, called from addPlayer /
// removePlayerInternal; the latter's slot-identity check makes the decrement
// idempotent under double-removal). Safe to call from any goroutine, with no
// locks — HealthSnapshot runs on the ondemand HTTP handlers, never the tick
// goroutine.
func (s *Server) HealthSnapshot() HealthSnapshot {
	return HealthSnapshot{
		LastTick:        time.Unix(0, s.lastTickNano.Load()),
		CurrentTick:     s.currentTickAtomic.Load(),
		PlayersOnline:   int(s.players.count.Load()),
		LastCycleMillis: int(s.lastCycleMillis.Load()),
	}
}

// logCycleProfile is the block that closes TS World.cycle on a debug-profile
// world (World.ts:521-527 @9aadcec4):
//
//	if (Environment.NODE_DEBUG_PROFILE) {
//	    printInfo(`tick ${this.currentTick}: ${cycle}/${this.tickRate} ms, ${heapTotal >> 20} MB heap`);
//	    printDebug(`${players}/${World.PLAYERS} players | ${npcs}/${World.NPCS} npcs | ${zones} zones | ${locs} locs | ${objs} objs`);
//	    printDebug(`${world} ms world | ${clientIn} ms client in | ... | ${cleanup} ms cleanup`);
//	}
//
// One info record for the tick and one debug record each for the population
// and the per-phase times. The zone, loc and obj totals of the second TS line
// are not included: the zone map has no counters for them.
func (s *Server) logCycleProfile() {
	var mem runtime.MemStats
	runtime.ReadMemStats(&mem)
	st := &s.cycleStats
	s.logTick.Info("tick profile",
		"tick", s.currentTick,
		"cycle_ms", st[statCycle],
		"tick_rate_ms", s.tickRate.Milliseconds(),
		"heap_mb", mem.HeapSys>>20,
	)
	s.logTick.Debug("tick profile: population",
		"players", s.getTotalPlayers(), "max_players", playerListSize(s.cfg.NodeMaxPlayers), // World.PLAYERS
		"npcs", len(s.npcLoop), "max_npcs", npcSlots(s.cfg.NodeMaxNPCs),
	)
	s.logTick.Debug("tick profile: phases",
		"world_ms", st[statWorld], "client_in_ms", st[statClientIn], "npc_ms", st[statNpc],
		"player_ms", st[statPlayer], "logout_ms", st[statLogout], "login_ms", st[statLogin],
		"zone_ms", st[statZone], "client_out_ms", st[statClientOut], "cleanup_ms", st[statCleanup],
	)
}
