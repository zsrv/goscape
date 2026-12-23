package world

import (
	"bytes"
	"io"
	"os"
	"testing"
	"time"

	io2 "github.com/zsrv/goscape/pkg/io/isaac"
)

// addCycleTime adds to the entry: goscape runs two of TS's sections in more
// than one pass, and each pass adds its share.
func TestAddCycleTime_Accumulates(t *testing.T) {
	s := newTestServer(t)
	s.addCycleTime(statWorld, time.Now().Add(-5*time.Millisecond))
	s.addCycleTime(statWorld, time.Now().Add(-5*time.Millisecond))
	if got := s.cycleStats[statWorld]; got < 8 {
		t.Errorf("cycleStats[WORLD] = %d after two 5 ms passes, want >= 8", got)
	}
}

// The entries wrap at 65536, as TS's Uint16Array (World.ts:161 @e1dea19f).
func TestAddCycleTime_Uint16Wrap(t *testing.T) {
	s := newTestServer(t)
	s.cycleStats[statWorld] = 65530
	s.addCycleTime(statWorld, time.Now().Add(-10*time.Millisecond))
	if got := s.cycleStats[statWorld]; got >= 65530 {
		t.Errorf("cycleStats[WORLD] = %d, want it wrapped below 65530", got)
	}
}

// The start of a cycle zeroes the ten timing entries and leaves the two byte
// counts, which TS resets at the head of client-in and of client-out.
func TestResetCycleTimes_ZerosTimingButNotBandwidth(t *testing.T) {
	s := newTestServer(t)
	for i := range numWorldStats {
		s.cycleStats[i] = uint16(100 + i)
	}
	s.resetCycleTimes()
	for i := statCycle; i <= statCleanup; i++ {
		if got := s.cycleStats[i]; got != 0 {
			t.Errorf("cycleStats[%d] = %d after resetCycleTimes, want 0", i, got)
		}
	}
	if got := s.cycleStats[statBandwidthIn]; got != uint16(100+statBandwidthIn) {
		t.Errorf("cycleStats[BANDWIDTH_IN] = %d, want it untouched", got)
	}
	if got := s.cycleStats[statBandwidthOut]; got != uint16(100+statBandwidthOut) {
		t.Errorf("cycleStats[BANDWIDTH_OUT] = %d, want it untouched", got)
	}
}

// Every packet written counts its whole framed size (TS NetworkPlayer.ts:231
// @e1dea19f), and the count is reset at the head of client-out
// (World.ts:1088) — so what a cycle reports is what was written from there
// to its end.
func TestBandwidthOut_CountedAndResetAtHeadOfClientsOut(t *testing.T) {
	s := newTestServer(t)
	p, cc := newTestPlayer(t)
	p.client.server = s
	p.client.encryptor = io2.New([4]uint32{1, 2, 3, 4})
	go io.Copy(io.Discard, cc)

	// Opcode + size byte + "hi\n".
	p.MessageGame("hi")
	if got := s.cycleStats[statBandwidthOut]; got != 5 {
		t.Fatalf("after a 5-byte packet: BANDWIDTH_OUT = %d, want 5", got)
	}

	// No player is registered, so client-out itself writes nothing.
	s.processClientsOut()
	if got := s.cycleStats[statBandwidthOut]; got != 0 {
		t.Errorf("after processClientsOut: BANDWIDTH_OUT = %d, want 0 (reset at its head)", got)
	}

	p.MessageGame("hi")
	if got := s.cycleStats[statBandwidthOut]; got != 5 {
		t.Errorf("a packet written after the reset: BANDWIDTH_OUT = %d, want 5", got)
	}
}

// The only reset of BANDWIDTH_OUT in a cycle is the one in processClientsOut,
// and the only reset of BANDWIDTH_IN is the one before processClientsIn — a
// source pin, since everything a tick writes is behind a registered player.
func TestBandwidthResets_AreWhereTSHasThem(t *testing.T) {
	src, err := os.ReadFile("tick.go")
	if err != nil {
		t.Fatal(err)
	}
	const resetOut = "s.cycleStats[statBandwidthOut] = 0"
	if n := bytes.Count(src, []byte(resetOut)); n != 1 {
		t.Fatalf("tick.go resets BANDWIDTH_OUT %d times, want once", n)
	}
	fn := bytes.Index(src, []byte("func (s *Server) processClientsOut() {"))
	at := bytes.Index(src, []byte(resetOut))
	end := fn + bytes.Index(src[fn:], []byte("\n}\n"))
	if fn < 0 || at < fn || at > end {
		t.Error("the BANDWIDTH_OUT reset is not inside processClientsOut")
	}

	const resetIn = "s.cycleStats[statBandwidthIn] = 0\n\ts.processClientsIn()"
	if n := bytes.Count(src, []byte(resetIn)); n != 1 {
		t.Errorf("tick.go resets BANDWIDTH_IN right before processClientsIn %d times, want once", n)
	}
}

// A cycle leaves its phase times in cycleStats: the tick body zeroes the
// timing entries and adds each phase's share, and the loop sets CYCLE after
// the body.
func TestTickOnce_TimesItsPhases(t *testing.T) {
	s := newTestServer(t)
	for i := range numWorldStats {
		s.cycleStats[i] = 60000 // stale values from "the previous cycle"
	}
	s.tickOnce()
	for i := statWorld; i <= statCleanup; i++ {
		// An empty world's phases take well under a second each.
		if got := s.cycleStats[i]; got > 1000 {
			t.Errorf("cycleStats[%d] = %d after an empty cycle: the entry was not reset and timed", i, got)
		}
	}
	if got := s.cycleStats[statBandwidthIn]; got != 0 {
		t.Errorf("BANDWIDTH_IN = %d after an empty cycle, want 0", got)
	}
	if got := s.cycleStats[statBandwidthOut]; got != 0 {
		t.Errorf("BANDWIDTH_OUT = %d after an empty cycle, want 0", got)
	}
}
