package main

import (
	"maps"
	"slices"
)

// probeScenarios need a script pack built with tools/serverdiff/probe/
// (README, "Probing with scripts of your own"); -list leaves them out.
var probeScenarios = map[string]func(*harness){
	"probe-errors":   scenarioProbeErrors,
	"probe-multiloc": scenarioProbeMultiloc,
	"probe-multinpc": scenarioProbeMultinpc,
	"probe-telejump": scenarioProbeTelejump,
	"probe-bigbank":  scenarioProbeBigBank,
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

// Every option of a loc that has another's options by the value of a varbit and
// of one that goes by a varp (OpLocHandler): values with a loc, without one, past the last, and a loc
// whose option is hidden. The answer is the script's message or the flag of
// the minimap taken away.
func scenarioProbeMultiloc(h *harness) {
	h.idle(2)
	a := h.enterReal("A", "diffmultiloc", 22, 22)
	h.cheatTick(a, "~zzmulti")
	h.idle(2)
	x, z := a.px+1, a.pz
	x2 := a.px - 1
	for state := range 6 {
		h.cheatTick(a, "~zzmultistate "+itoa(state))
		h.idle(1)
		for op := 1; op <= 5; op++ {
			h.logf("# state %d, option %d", state, op)
			a.opLoc(op, x, z, "zz_multi")
			h.idle(3)
			a.opLoc(op, x2, z, "zz_multi_varp")
			h.idle(3)
		}
	}
	// the loc it looks like is not what is there
	a.opLoc(1, x, z, "zz_multi_a")
	h.idle(2)
}

// The same with npcs (OpNpcHandler).
func scenarioProbeMultinpc(h *harness) {
	h.idle(2)
	a := h.enterReal("A", "diffmultinpc", 22, 22)
	h.cheatTick(a, "~zzmultinpc")
	h.idle(2)
	varbit, varp := a.npcOfType("zz_npc_varbit").nid, a.npcOfType("zz_npc_varp").nid
	for state := range 6 {
		h.cheatTick(a, "~zzmultistate "+itoa(state))
		h.idle(1)
		for op := 1; op <= 5; op++ {
			for _, nid := range []int{varbit, varp} {
				h.logf("# state %d, option %d, npc %d", state, op, nid)
				a.act(func() { a.clickNpc(op, nid) })
				h.idle(3)
			}
		}
	}
}

// What a player who watches is told of an npc that npc_tele moves and of one
// that npc_telejump does: near and far, to another level, out of the map; and
// one that moved while nobody saw it.
func scenarioProbeTelejump(h *harness) {
	h.idle(2)
	a := h.enterReal("A", "diffjump", 22, 22)
	h.cheatTick(a, "~zzjumpnpc")
	h.idle(3)
	for _, to := range []string{"0 1", "3 -2", "-4 1", "0 0"} {
		for _, cheat := range []string{"~zztele ", "~zztelejump "} {
			h.cheatTick(a, cheat+to)
			h.idle(3)
		}
	}
	b := h.enterReal("B", "diffjumpb", 24, 22)
	h.cheatTick(a, "~zztelejumpnowhere")
	h.idle(3)
	h.cheatTick(a, "~zztelejump 1 1")
	h.idle(1)
	h.cheatTick(b, "~zztelejumpup")
	h.idle(4)
}

// A bank with something in each of its slots, which are more than 255
// (UPDATE_INV_FULL), and changes of slots on both sides of 128, where the
// number of a slot starts to take two bytes (UPDATE_INV_PARTIAL).
func scenarioProbeBigBank(h *harness) {
	h.idle(2)
	a := h.enterReal("A", "diffbigbank", 22, 22)
	h.cheatTick(a, "~zzbigbank")
	h.idle(2)
	const bank = "bank_main:inv"
	for _, drag := range [][2]int{{5, 200}, {127, 128}, {287, 0}, {255, 256}} {
		a.act(func() { a.invButtonD(bank, drag[0], drag[1], 0) })
		h.idle(2)
	}
	a.act(func() { a.ifButton("bank_main:com_100") }) // insert
	h.idle(1)
	a.act(func() { a.invButtonD(bank, 120, 135, 1) })
	h.idle(2)
	for _, slot := range []int{127, 128, 250, 287} {
		a.act(func() { a.invButton(1, "coins", slot, bank) })
		h.idle(2)
	}
	a.act(func() { a.invButton(4, "coins", a.slotOf(bank, "coins"), bank) })
	h.idle(3)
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
