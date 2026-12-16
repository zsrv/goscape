package main

import "fmt"

// Script errors. On a debug world the player whose script fails is told: the
// error, the file and the backtrace, one or more MESSAGE_GAME each, wrapped at
// the chat box's width (ScriptRunner.ts:186-199, Player.wrappedMessageGame).
// The two servers must send the same packets, and both.sh compares what they
// logged (errlog.py).

// scenarioScriptErr provokes them with what the content has: debugprocs given
// arguments that their commands refuse.
func scenarioScriptErr(h *harness) {
	h.idle(2)
	a := h.enter("A", "differrors")
	h.leaveTutorial(a, 22, 22)
	for _, cheat := range []string{
		"~delay -1",                // p_delay: a null number
		"~npc_findall bogus",       // npc_findall: no such npc
		"~objbox bogus",            // oc_name: no such obj
		"~map_findsquare -5 3",     // map_findsquare: a negative number
		"~map_findsquare 9 3",      // an inverted range: no error
		"~imp 1 -1 5",              // the same command two lines into a loop
		"~stat_drain attack -1 10", // stat_drain: a null number
		"~addobj2 -1",              // nothing to do: no error
		"~west 20000",              // movecoord off the map, then p_teleport: no error
		"~npc_hasop man 99",        // no such npc about: no error
		"~antilog -1",              // p_preventlogout: a null number
		"~delay 1",                 // no error
		"~delay -1",
	} {
		a.cheat(cheat)
		h.idle(3)
	}
	h.idle(4)
}

// probeErrorCases are the cases of [debugproc,err] in
// probe/zz_probe_error.rs2, and probeNpcErrorCases those of
// [ai_queue19,rat].
var (
	probeErrorCases = []int{
		1, 2, 3, 4, 10, 11, 12, 13, 14, 15, 16, 17, 18, 19, 20, 21, 22, 23,
		30, 31, 32, 33, 34, 35, 36, 40, 41, 42, 43, 44, 50, 51, 52,
		60, 61, 62, 63, 64, 65, 66, 70, 71, 72, 74, 75, 80, 81, 99,
	}
	probeNpcErrorCases = []int{1, 2, 3, 4, 5}
)

// scenarioProbeError needs the script pack of probe/build.sh: one script error
// after another, of every class a compiled script can reach.
func scenarioProbeError(h *harness) {
	h.idle(2)
	a := h.enter("A", "diffprobeerr")
	h.leaveTutorial(a, 22, 22)
	for _, n := range probeErrorCases {
		a.cheat(fmt.Sprintf("~err %d", n))
		h.idle(3)
	}
	for _, n := range probeNpcErrorCases {
		a.cheat(fmt.Sprintf("~npcerr %d", n))
		h.idle(3)
	}
	h.idle(4)
}
