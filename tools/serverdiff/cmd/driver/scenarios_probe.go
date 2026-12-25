package main

func init() {
	scenarios["probe-errors"] = scenarioProbeErrors
	scenarios["probe-error"] = scenarioProbeError
	scenarios["scripterr"] = scenarioScriptErr
}

// probeErrors are the debugprocs of probe/zz_error.rs2, in its order.
var probeErrors = []string{
	"zzerror", "zzempty", "zzlong", "zzbar",
	"zzconfig", "zznull", "zzcoord", "zzrange", "zzslot", "zznegative", "zzsquare",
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
