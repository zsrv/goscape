package main

import (
	"maps"
	"slices"
)

// probeScenarios need a script pack built with tools/serverdiff/probe/
// (README, "Probing with scripts of your own"); -list leaves them out.
var probeScenarios = map[string]func(*harness){
	"probe-errors": scenarioProbeErrors,
}

func init() {
	maps.Copy(scenarios, probeScenarios)
}

// probeErrors are the debugprocs of probe/zz_error.rs2, in its order.
var probeErrors = []string{
	"zzerror", "zzempty", "zzlong", "zzbar",
	"zzconfig", "zznull", "zzcoord", "zzrange", "zzslot", "zznegative", "zzsquare", "zzopindex",
	"zzinvslot", "zzinvsize", "zzinvempty",
	"zztrigger", "zzsplit", "zzsplitlines",
	"zznonpc", "zzsecondary", "zzvarp", "zzprotinv",
	"zzarray", "zzloop", "zzrecurse", "zztrace",
	"zzqueue0", "zzqueue20", "zzwalktrigger20",
	"zzworlderror", "zziterator", "zzqueued",
}

// What a script error sends the player it belongs to: the message, the file,
// the backtrace, each broken at the chat box's width. One debugproc per class
// of message and shape of report; some fail ticks later, in the world's hands
// or from the player's queue.
func scenarioProbeErrors(h *harness) {
	h.idle(2)
	a := h.enterReal("A", "differrors", 22, 22)
	for _, name := range probeErrors {
		h.logf("# %s", name)
		h.cheatTick(a, "~"+name)
		h.idle(4)
	}
	h.idle(2)
}

// listed are the scenarios -list names.
func listed() []string {
	var names []string
	for n := range scenarios {
		if _, probe := probeScenarios[n]; !probe {
			names = append(names, n)
		}
	}
	slices.Sort(names)
	return names
}
