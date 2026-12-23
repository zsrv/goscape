package world

import "time"

// WorldStat indexes the per-cycle statistics. The order is TS
// WorldStat.ts:1-14 @e1dea19f.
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
	numWorldStats           // 12
)

// addCycleTime adds the wall-clock milliseconds since start to
// cycleStats[stat]. TS assigns once per section
// (`this.cycleStats[X] = Date.now() - start`); goscape's cycle runs two of
// TS's sections in more than one pass (see tickOnce), so the timing entries
// are zeroed at the start of the cycle (resetCycleTimes) and each pass adds
// to its section. uint16, as TS's `Uint16Array(12)` (World.ts:161).
func (s *Server) addCycleTime(stat int, start time.Time) {
	s.cycleStats[stat] += uint16(time.Since(start).Milliseconds())
}

// resetCycleTimes zeroes the ten timing entries at the start of a cycle. The
// two byte counts are reset where TS resets them: BANDWIDTH_IN at the head of
// client-in (World.ts:601 @e1dea19f) and BANDWIDTH_OUT at the head of
// client-out (World.ts:1088).
func (s *Server) resetCycleTimes() {
	for i := statCycle; i <= statCleanup; i++ {
		s.cycleStats[i] = 0
	}
}
