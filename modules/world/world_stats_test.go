package world

import (
	"bytes"
	"io"
	"log/slog"
	"os"
	"strings"
	"testing"
	"time"

	io2 "github.com/zsrv/goscape/pkg/io/isaac"
)

// TestAddCycleTime_Accumulates verifies that addCycleTime adds to the
// existing value rather than replacing it (accumulate semantics are needed
// because goscape splits several TS sections across multiple passes).
func TestAddCycleTime_Accumulates(t *testing.T) {
	s := newTestServer(t)
	s.cycleStats[statWorld] = 0

	// Two passes, each ~5 ms in the past, should sum to at least 8 ms total.
	s.addCycleTime(statWorld, time.Now().Add(-5*time.Millisecond))
	s.addCycleTime(statWorld, time.Now().Add(-5*time.Millisecond))

	if got := s.cycleStats[statWorld]; got < 8 {
		t.Errorf("cycleStats[WORLD] = %d after two 5ms adds, want >= 8", got)
	}
}

// TestAddCycleTime_DoesNotWrap pins the counters to TS's plain number arrays
// at this pin (`new Array(12).fill(0)`, World.ts:177-178 @3c16994c): a stat
// past 65535 keeps counting. (The Uint16Array of later revisions wraps; this
// test used to assert that wrap here.)
func TestAddCycleTime_DoesNotWrap(t *testing.T) {
	s := newTestServer(t)
	s.cycleStats[statWorld] = 65530
	s.addCycleTime(statWorld, time.Now().Add(-10*time.Millisecond))

	if got := s.cycleStats[statWorld]; got < 65540 {
		t.Errorf("cycleStats[WORLD] = %d, want >= 65540 (no wrap at 65536)", got)
	}

	// The byte counters are where it matters: one busy tick writes far more
	// than 65535 bytes.
	s.cycleStats[statBandwidthOut] = 0
	for range 3 {
		s.cycleStats[statBandwidthOut] += 40000
	}
	s.snapshotCycleStats()
	if got := s.LastCycleStat(statBandwidthOut); got != 120000 {
		t.Errorf("LastCycleStat(BANDWIDTH_OUT) = %d, want 120000", got)
	}
}

// TestResetCycleTimes_ZerosTimingButNotBandwidth verifies that resetCycleTimes
// zeroes timing entries (statCycle..statCleanup) but leaves the two bandwidth
// counters (statBandwidthIn, statBandwidthOut) untouched.
func TestResetCycleTimes_ZerosTimingButNotBandwidth(t *testing.T) {
	s := newTestServer(t)

	// Seed all 12 entries.
	for i := range numWorldStats {
		s.cycleStats[i] = int(100 + i)
	}

	s.resetCycleTimes()

	// Timing entries must be zero.
	for i := statCycle; i <= statCleanup; i++ {
		if got := s.cycleStats[i]; got != 0 {
			t.Errorf("cycleStats[%d] = %d after resetCycleTimes, want 0", i, got)
		}
	}

	// Bandwidth counters must be untouched.
	if got := s.cycleStats[statBandwidthIn]; got != int(100+statBandwidthIn) {
		t.Errorf("cycleStats[BANDWIDTH_IN] = %d, want %d (not reset)", got, 100+statBandwidthIn)
	}
	if got := s.cycleStats[statBandwidthOut]; got != int(100+statBandwidthOut) {
		t.Errorf("cycleStats[BANDWIDTH_OUT] = %d, want %d (not reset)", got, 100+statBandwidthOut)
	}
}

// TestSnapshotCycleStats_Copies verifies that snapshotCycleStats copies
// all 12 entries from cycleStats into lastCycleStats.
func TestSnapshotCycleStats_Copies(t *testing.T) {
	s := newTestServer(t)

	for i := range numWorldStats {
		s.cycleStats[i] = int(200 + i)
		s.lastCycleStats[i] = 0
	}

	s.snapshotCycleStats()

	for i := range numWorldStats {
		want := int(200 + i)
		if got := s.lastCycleStats[i]; got != want {
			t.Errorf("lastCycleStats[%d] = %d after snapshot, want %d", i, got, want)
		}
	}
}

// TestLastCycleStat_BoundsCheck verifies that LastCycleStat returns 0 for
// out-of-range indices (-1 and numWorldStats).
func TestLastCycleStat_BoundsCheck(t *testing.T) {
	s := newTestServer(t)

	// Seed a non-zero value at a valid index to confirm the accessor works normally.
	s.lastCycleStats[statCycle] = 42
	if got := s.LastCycleStat(statCycle); got != 42 {
		t.Errorf("LastCycleStat(statCycle) = %d, want 42", got)
	}

	// Below-range.
	if got := s.LastCycleStat(-1); got != 0 {
		t.Errorf("LastCycleStat(-1) = %d, want 0", got)
	}

	// At-range (== numWorldStats, which is 12).
	if got := s.LastCycleStat(numWorldStats); got != 0 {
		t.Errorf("LastCycleStat(%d) = %d, want 0", numWorldStats, got)
	}
}

// TestCycleStats_ResetAndSnapshotPipeline is a deterministic integration
// pin: seed stale sentinels in cycleStats and lastCycleStats, run the
// full per-tick pipeline by calling the three stat-management functions in
// their tick-loop order, and assert that the snapshot reflects the reset.
//
// This does not drive the tick loop goroutine — it calls the same
// functions the tick loop calls, on the test goroutine, which is legal
// for tick-goroutine-owned fields under single-threaded test execution.
func TestCycleStats_ResetAndSnapshotPipeline(t *testing.T) {
	s := newTestServer(t)

	// Stale values from a "previous" tick.
	s.cycleStats[statWorld] = 9999
	s.lastCycleStats[statWorld] = 7777

	// Simulate the tick-loop sequence:
	//   1. resetCycleTimes() at tick start
	//   2. addCycleTime(statWorld, ...) during the world phase
	//   3. snapshotCycleStats() at cycle end
	s.resetCycleTimes()
	// Timing measurement: 1 ms in the past ensures at least 1 ms recorded
	// even on fast hardware.
	s.addCycleTime(statWorld, time.Now().Add(-1*time.Millisecond))
	s.snapshotCycleStats()

	got := s.LastCycleStat(statWorld)
	// Must not be the stale sentinel from the previous tick's snapshot.
	if got == 7777 {
		t.Fatal("lastCycleStats[WORLD] = 7777 — snapshotCycleStats did not run")
	}
	// Must not be the raw stale cycleStats value that was present before reset.
	if got == 9999 {
		t.Fatal("lastCycleStats[WORLD] = 9999 — resetCycleTimes did not run")
	}
	// Must be at least 1 (some time was recorded after reset).
	if got < 1 {
		t.Fatalf("lastCycleStats[WORLD] = %d, want >= 1 (addCycleTime did not accumulate)", got)
	}
}

// TestBandwidthOut_ResetAtHeadOfClientsOut pins TS World.ts:1111 @3c16994c:
// processClientsOut opens with `this.cycleStats[WorldStat.BANDWIDTH_OUT] =
// 0`, so bytes written earlier in the cycle are not in the stat, and tickOnce
// does not reset it anywhere else.
//
// goscape used to reset at the start of the tick instead (PORTING-EXCEPTION
// rev244-b4-bwout-reset), so the stat also counted the login burst, script
// output and relayed chat.
func TestBandwidthOut_ResetAtHeadOfClientsOut(t *testing.T) {
	s := newTestServer(t)
	p, cc := newTestPlayer(t)
	p.client.server = s
	p.client.encryptor = io2.New([4]uint32{1, 2, 3, 4})
	go io.Copy(io.Discard, cc)

	// Written "earlier in the cycle": opcode + size byte + "hi\n".
	p.MessageGame("hi")
	if got := s.cycleStats[statBandwidthOut]; got != 5 {
		t.Fatalf("after a 5-byte packet: BANDWIDTH_OUT = %d, want 5", got)
	}

	// No player is registered, so client-out itself writes nothing.
	s.processClientsOut()
	if got := s.cycleStats[statBandwidthOut]; got != 0 {
		t.Errorf("after processClientsOut: BANDWIDTH_OUT = %d, want 0 (reset at its head)", got)
	}

	// Bytes written after the reset survive to the end-of-cycle snapshot.
	p.MessageGame("hi")
	s.snapshotCycleStats()
	if got := s.LastCycleStat(statBandwidthOut); got != 5 {
		t.Errorf("LastCycleStat(BANDWIDTH_OUT) = %d, want 5", got)
	}
}

// TestBandwidthOut_NotResetAtTickStart: the only reset in a cycle is the one
// in processClientsOut — a source pin, since everything a tick writes before
// client-out is behind a registered player.
func TestBandwidthOut_NotResetAtTickStart(t *testing.T) {
	src, err := os.ReadFile("tick.go")
	if err != nil {
		t.Fatal(err)
	}
	const reset = "s.cycleStats[statBandwidthOut] = 0"
	if n := bytes.Count(src, []byte(reset)); n != 1 {
		t.Fatalf("tick.go resets BANDWIDTH_OUT %d times, want once", n)
	}
	fn := bytes.Index(src, []byte("func (s *Server) processClientsOut() {"))
	at := bytes.Index(src, []byte(reset))
	next := fn + bytes.Index(src[fn:], []byte("\n}\n"))
	if fn < 0 || at < fn || at > next {
		t.Error("the BANDWIDTH_OUT reset is not inside processClientsOut")
	}
}

// TestLogCycleProfile pins the three records a debug-profile world logs at
// the end of each cycle (TS World.ts:521-525 @3c16994c).
func TestLogCycleProfile(t *testing.T) {
	var buf bytes.Buffer
	s := newTestServer(t)
	s.logTick = slog.New(slog.NewJSONHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug}))
	s.currentTick = 42
	s.tickRate = 600 * time.Millisecond
	s.cycleStats[statCycle] = 7
	s.cycleStats[statNpc] = 3

	s.logCycleProfile()

	out := buf.String()
	for _, want := range []string{
		`"msg":"tick profile"`, `"tick":42`, `"cycle_ms":7`, `"tick_rate_ms":600`, `"heap_mb":`,
		`"msg":"tick profile: population"`, `"players":0`, `"max_players":2047`, `"max_npcs":8191`,
		`"msg":"tick profile: phases"`, `"npc_ms":3`, `"cleanup_ms":0`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("profile log missing %s:\n%s", want, out)
		}
	}
}
