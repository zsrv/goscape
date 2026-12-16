package main

// Scenarios for what a real client of this revision sends that the first
// seventeen never played: the anticheat packets attached to clicks, the
// minimap click with its trailer, a long respawn, an input-tracking session,
// and the everyday packets — doors, ladders, trees, food, equipment, spells,
// items used on things, chat settings, friend and ignore removal, a report.

func init() {
	scenarios["anticheat"] = scenarioAnticheat
	scenarios["minimap"] = scenarioMinimap
	scenarios["respawn"] = scenarioRespawn
	scenarios["tracking"] = scenarioTracking
	scenarios["routine"] = scenarioRoutine
	scenarios["debugproc"] = scenarioDebugproc
	scenarios["witch"] = scenarioWitch
	scenarios["probe-protect"] = scenarioProbeProtect
	scenarios["probe-errors"] = scenarioProbeErrors
}

// actTick queues one click and runs n ticks.
func (h *harness) actTick(s *session, n int, fn func()) {
	s.act(fn)
	h.idle(n)
}

// The nine ANTICHEAT_OPLOGIC packets, each in front of the click the client
// attaches it to (clicks.go). Every click is played twice: first by a client
// that has just logged in — only counters 3 and 6 are past their thresholds
// then, as they are for any real client after one Eat and one OPLOC5 — and
// again with all nine counters at their thresholds, which is a client that
// has been played for a while (the counters only ever grow). The server has
// no decoder for any of them (ClientGameProtRepository.ts): each must be
// skipped by its length without costing the tick anything, and the click
// behind it must be handled on the same tick.
//
// Where the content has the option the click is a real one (Eat, Rub, Trade,
// bank Withdraw-X and Withdraw-All, Attack on a player); OPLOC4, OPLOC5 and
// OPNPC5 go to a loc and an npc without that option, which both servers
// refuse the same way.
func scenarioAnticheat(h *harness) {
	h.idle(2)
	a := h.enterReal("A", "diffantia", 22, 22)
	b := h.enterReal("B", "diffantib", 24, 23)
	for _, item := range []string{"bread 4", "amulet_of_glory_4 1", "coins 300", "logs 9"} {
		h.cheatTick(a, "give "+item)
	}
	h.idle(2)
	tree := a.staticLoc(3212, 3232, "Tree") // scene x & 3 == 0
	round := func(label string) {
		h.logf("# %s: counters %v", label, a.rc.oplogic[1:])
		// 3: Eat
		h.actTick(a, 3, func() { a.clickHeld(1, "bread", a.slotOf("inventory:inv", "bread"), "inventory:inv") })
		// 5: Rub the amulet (slot 1 & 3 != 0, slot 0 would count)
		h.actTick(a, 3, func() {
			a.clickHeld(4, "amulet_of_glory_4", a.slotOf("inventory:inv", "amulet_of_glory_4"), "inventory:inv")
		})
		h.actTick(a, 2, func() { a.send("CLOSE_MODAL", nil) })
		// 8: Attack a player, outside the wilderness
		h.actTick(a, 3, func() { a.clickPlayerAt(2, b.pid, b.px, b.pz) })
		// 4: op 5 on a man, who has none
		h.actTick(a, 3, func() { a.clickNpc(5, a.npcOfType("man").nid) })
		// 1 and 6: ops 4 and 5 on a tree, which has neither
		h.actTick(a, 3, func() { a.clickLoc(4, tree) })
		h.actTick(a, 3, func() { a.clickLoc(5, tree) })
		// 7 and 9: the bank — Withdraw-X (op 5, answered with a count) and
		// Withdraw-All (op 4)
		h.cheatTick(a, "~bank")
		h.idle(2)
		h.actTick(a, 2, func() { a.clickInv(2, "logs", a.slotOf("bank_side:inv", "logs"), "bank_side:inv") }) // deposit 5
		h.actTick(a, 2, func() { a.clickInv(5, "logs", a.slotOf("bank_main:inv", "logs"), "bank_main:inv") })
		h.actTick(a, 2, func() { a.send("RESUME_P_COUNTDIALOG", p4(2)) })
		h.actTick(a, 2, func() { a.clickInv(4, "logs", a.slotOf("bank_main:inv", "logs"), "bank_main:inv") })
		h.actTick(a, 2, func() { a.send("CLOSE_MODAL", nil) })
		// 2: Trade with a shopkeeper
		h.cheatTick(a, "tele 0,50,50,14,46")
		h.idle(3)
		keeper := a.npcOfType("generalshopkeeper1").nid
		for tick := 0; tick < 40 && a.invs[h.names.id("interface", "shop_template:inv")] == nil; tick++ {
			if tick%10 == 0 {
				a.act(func() { a.clickNpc(3, keeper) })
			}
			h.idle(1)
		}
		h.actTick(a, 2, func() { a.send("CLOSE_MODAL", nil) })
		delete(a.invs, h.names.id("interface", "shop_template:inv"))
		h.cheatTick(a, "tele 0,50,50,22,22")
		h.idle(3)
	}
	round("a client that has just logged in")
	for n := 1; n <= 9; n++ {
		a.rc.oplogic[n] = max(a.rc.oplogic[n], oplogicFrom[n])
	}
	round("the same client with every counter at its threshold")
	h.idle(4)
}

// MOVE_MINIMAPCLICK as the client sends it — the route, then the 14-byte
// trailer (clicks.go clickMinimap) — over routes that need turning points:
// out of the castle courtyard through the gate, on running, a click on a tile
// the client cannot reach (it routes to the nearest one and says so in the
// trailer), a click with the camera turned, and a click that must close an
// open bank.
func scenarioMinimap(h *harness) {
	h.idle(2)
	a := h.enterReal("A", "diffminimap", 22, 22)
	h.idle(4)
	click := func(x, z int, run bool, ticks int) {
		a.act(func() {
			if !a.clickMinimap(x, z, run) {
				h.logf("# no route from %d,%d to %d,%d: the client sends nothing", a.px, a.pz, x, z)
			}
		})
		h.idle(ticks)
	}
	click(3235, 3219, false, 16) // through the castle gate
	click(3250, 3226, true, 12)  // along the road, running
	a.holdCamera(40)
	h.idle(2)
	click(3236, 3212, false, 16) // camera turned; round the corner of the wall
	click(3231, 3222, false, 4)  // stopped short: a second click mid-walk
	click(3222, 3222, true, 14)  // back into the courtyard
	click(3206, 3209, false, 14) // inside the castle wall: nearest tile
	h.cheatTick(a, "~bank")
	h.idle(2)
	click(a.px+3, a.pz+2, false, 6) // walking away closes the bank
	click(a.px, a.pz, false, 3)     // the tile the player stands on
	h.idle(4)
}

// An npc with a LONG respawn: an Ugthanki (respawnrate=700, the longest in the
// content with a static spawn; size 2, cowardly) in the desert south of
// Lumbridge is killed, and the scenario steps until the same npc index is
// back in view. Every tick of the wait is compared.
func scenarioRespawn(h *harness) {
	h.idle(2)
	a := h.enterReal("A", "diffrespawn", 22, 22)
	for _, stat := range []string{"attack 99", "strength 99", "defence 99", "hitpoints 99"} {
		h.cheatTick(a, "setstat "+stat)
	}
	h.cheatTick(a, "tele 0,50,47,10,24")
	h.idle(3)
	camel := a.reachableNpcOfType("ugthanki")
	h.logf("# target ugthanki nid %d at %d,%d; player at %d,%d", camel.nid, camel.x, camel.z, a.px, a.pz)
	dead := false
	for tick := 0; tick < 300 && !dead; tick++ {
		if _, ok := a.npc(camel.nid); !ok {
			dead = true
			break
		}
		if tick%8 == 0 {
			a.act(func() { a.clickNpc(2, camel.nid) })
		}
		h.idle(1)
	}
	if !dead {
		panic("the ugthanki was not killed in 300 ticks")
	}
	gone := h.tick
	h.logf("# target gone from view at tick %d", gone)
	for tick := 0; tick < 900; tick++ {
		if _, ok := a.npc(camel.nid); ok {
			h.logf("# target nid %d back in view at tick %d, %d ticks after it went", camel.nid, h.tick, h.tick-gone)
			h.idle(8)
			return
		}
		h.idle(1)
	}
	panic("the ugthanki did not respawn in 900 ticks")
}

// One whole input-tracking session (InputTracking.ts): 200 ± 15 ticks after a
// login the server sends ENABLE_TRACKING, 150 ticks later FINISH_TRACKING, and
// 16 ticks after that it closes the session. A is a real client: it answers
// with EVENT_TRACKING reports while tracking is on and with the rest of its
// buffer when told to finish. B is a client that never reports (on a
// non-debug world it would be logged out for it; the harness runs a debug
// world, where the session is closed quietly). The ± 15 is a draw of the
// shared stream per player, at login and again when a session ends.
func scenarioTracking(h *harness) {
	h.idle(2)
	a := h.enterReal("A", "difftracka", 22, 22)
	b := h.enter("B", "difftrackb")
	h.leaveTutorial(b, 24, 23)
	until := func(what string, limit int, done func() bool) {
		for tick := 0; tick < limit; tick++ {
			if done() {
				h.logf("# %s at tick %d", what, h.tick)
				return
			}
			h.idle(1)
		}
		panic(what + ": not within " + itoa(limit) + " ticks")
	}
	until("A is told to start tracking", 260, func() bool { return a.rc.enabled > 0 })
	a.act(func() { a.clickTile(3226, 3226, false) }) // some input while tracked
	until("A is told to finish", 200, func() bool { return a.finishSeen > 0 })
	until("B is told to finish", 60, func() bool { return b.finishSeen > 0 })
	h.idle(24) // the 16 ticks the server allows for the last report, and the close
	a.act(func() { a.clickTile(3222, 3222, false) })
	h.idle(6)
}

// The everyday packets no other scenario sends, played by a real client A
// with B standing by: Eat (OPHELD1), Wield (OPHELD2, B sees the appearance
// change), an item dragged to another slot (INV_BUTTOND), tinderbox on logs
// (OPHELDU, a fire), a spell on an item (OPHELDT), on an npc (OPNPCT, a
// projectile) and on a player (OPPLAYERT), an item used on an npc, a loc, a
// player and an obj on the ground (OPNPCU, OPLOCU, OPPLAYERU, OPOBJU), a tree
// chopped down (OPLOC1, the loc changes and comes back), a door opened and
// (OPLOC1), a ladder climbed up and down (OPLOC1 / OPLOC3: another
// level), the chat settings (CHAT_SETMODE), a friend and an ignore removed
// (FRIENDLIST_DEL, IGNORELIST_DEL), a report (REPORT_ABUSE), and a side tab
// clicked on tutorial island (TUT_CLICKSIDE, by a third client that never
// leaves it).
func scenarioRoutine(h *harness) {
	h.idle(2)
	a := h.enterReal("A", "diffrouta", 22, 22)
	b := h.enterReal("B", "diffroutb", 24, 23)
	c := h.enter("C", "diffroutc") // stays on tutorial island
	c.design()
	h.idle(1)
	for tab := range 4 {
		c.send("TUT_CLICKSIDE", []byte{byte(tab)})
		h.idle(1)
	}
	for _, item := range []string{"bread 3", "bronze_axe 1", "tinderbox 1", "logs 2", "bronze_sword 1"} {
		h.cheatTick(a, "give "+item)
	}
	h.cheatTick(a, "~giverunes")
	h.cheatTick(a, "setstat magic 40")
	h.idle(2)
	inv := "inventory:inv"
	slot := func(obj string) int { return a.slotOf(inv, obj) }

	h.actTick(a, 3, func() { a.clickHeld(1, "bread", slot("bread"), inv) })               // Eat
	h.actTick(a, 3, func() { a.clickHeld(2, "bronze_sword", slot("bronze_sword"), inv) }) // Wield
	h.actTick(a, 2, func() { a.invButtonD(inv, slot("tinderbox"), 20) })                  // drag to an empty slot
	h.actTick(a, 2, func() { a.invButtonD(inv, slot("bread"), slot("logs")) })            // swap two items
	h.actTick(a, 4, func() { a.opHeldT("bread", slot("bread"), inv, "magic:lowlvl_alchemy") })
	h.actTick(a, 6, func() { a.useOnNpc(a.reachableNpcOfType("rat").nid, "bread", slot("bread"), inv) })
	h.actTick(a, 4, func() { a.useOnPlayer(b.pid, b.px, b.pz, "bread", slot("bread"), inv) })
	h.actTick(a, 4, func() { a.castOnPlayer(b.pid, b.px, b.pz, "magic:wind_strike") })
	h.actTick(a, 14, func() { a.castOnNpc(a.reachableNpcOfType("rat").nid, "magic:wind_strike") })
	h.actTick(a, 6, func() { a.clickTile(3222, 3222, false) }) // walk off, ending the fight

	// the chat settings, friends and ignores, a report
	h.actTick(a, 2, func() { a.chatSetMode(1, 1, 1) }) // friends only
	h.actTick(b, 2, func() { b.say(0, 0, "can A hear a stranger now") })
	h.actTick(a, 1, func() { a.friendAdd("diffroutb") })
	h.waitShort()
	h.idle(1)
	h.actTick(b, 2, func() { b.say(0, 0, "and a friend") })
	h.actTick(a, 1, func() { a.friendDel("diffroutb") })
	h.waitShort()
	h.idle(1)
	h.actTick(a, 1, func() { a.ignoreAdd("diffroutb") })
	h.waitShort()
	h.idle(1)
	h.actTick(a, 1, func() { a.ignoreDel("diffroutb") })
	h.waitShort()
	h.idle(1)
	h.actTick(a, 2, func() { a.chatSetMode(0, 0, 0) })
	h.actTick(a, 2, func() { a.reportAbuse("diffroutb", 3, false) })

	// a fire: tinderbox on logs, then an item used on the ashes' neighbour —
	// the bread dropped next to it
	h.actTick(a, 1, func() {
		a.opHeldU("logs", slot("logs"), inv, "tinderbox", slot("tinderbox"), inv)
	})
	for tick := 0; tick < 40; tick++ {
		lit := true
		for _, sl := range a.invs[h.names.id("interface", inv)] {
			if sl.obj == h.names.id("obj", "logs") && sl.count >= 2 {
				lit = false
			}
		}
		if lit {
			break
		}
		h.idle(1)
	}
	h.idle(3)
	h.actTick(a, 3, func() { a.opHeld(5, "bread", slot("bread"), inv) }) // drop
	x, z := a.px, a.pz
	h.actTick(a, 4, func() { a.useOnObj(x, z, "bread", "tinderbox", slot("tinderbox"), inv) })

	// a door: an item used on it, then opened; through it to a ladder, up to
	// the next level and down again
	door := a.staticLoc(3226, 3214, "Door")
	h.actTick(a, 8, func() { a.useOnLoc(door, "tinderbox", slot("tinderbox"), inv) })
	h.actTick(a, 8, func() { a.clickLoc(1, door) })
	a.forget(door) // the client's map no longer has the closed door
	up := a.staticLoc(3229, 3213, "Ladder")
	h.actTick(a, 10, func() { a.clickLoc(1, up) })
	h.logf("# after the ladder: level %d at %d,%d", a.level, a.px, a.pz)
	if a.level != 1 {
		panic("the ladder was not climbed")
	}
	down := a.staticLoc(3229, 3213, "Ladder")
	h.actTick(a, 8, func() { a.clickLoc(3, down) }) // Climb-down
	h.logf("# and down: level %d at %d,%d", a.level, a.px, a.pz)

	// a tree: chop it down, see the stump, wait for it to grow back
	h.cheatTick(a, "tele 0,50,50,23,30")
	h.idle(3)
	tree := a.staticLoc(3225, 3232, "Tree")
	logs := func() int {
		n := 0
		for _, sl := range a.invs[h.names.id("interface", inv)] {
			if sl.obj == h.names.id("obj", "logs") {
				n += sl.count
			}
		}
		return n
	}
	before := logs()
	a.act(func() { a.clickLoc(1, tree) })
	for tick := 0; tick < 80 && logs() == before; tick++ {
		h.idle(1)
	}
	h.logf("# logs %d -> %d", before, logs())
	h.idle(70) // the stump, and the tree growing back
}

// Debugprocs with typed parameters (ClientCheatHandler.ts:59-148 @e1dea19f),
// given what they expect and what they do not: a STAT parameter that names no
// stat is `undefined` in the reference's argument list, and an undefined
// argument is not an int — ScriptState's constructor files every argument
// that is not a number with the STRING locals — so the script's int
// parameters after it move down one place and the last one is missing.
func scenarioDebugproc(h *harness) {
	h.idle(2)
	a := h.enterReal("A", "diffdbgproc", 22, 22)
	for _, cheat := range []string{
		"~addxp attack 500",           // as meant
		"~addxp nosuchstat 500",       // $stat is 500, $amount is missing
		"~addxp nosuchstat 2",         // $stat is 2 (strength), $amount is missing
		"~addxp nosuchstat",           // $stat is 0 (attack: the missing int reads 0), $amount is missing
		"~addxp",                      // the same, no arguments at all
		"~minstat nosuchstat",         // $stat is missing
		"~minstat strength",           // as meant
		"~stat_drain nosuchstat 1 50", // $stat 1 (defence), $constant 50, $percent missing
		"~stat_boost nosuchstat 4 0",
		"~stat_boost 4 4 0", // "4" is no stat name either
		// script errors: the report's wording, wrapping and backtrace
		"~error boom",
		"~error a text that is too wide for one line of the chat box, once it is reported",
		"~delay -1",
	} {
		h.cheatTick(a, cheat)
		h.idle(1)
	}
	h.idle(4)
}

// An NPC's script that takes protected access to a player and suspends ON
// THE PLAYER: the witch of Witch's House ([ai_timer,nora_t_hagg]) sees the
// player in her garden, p_finduid, "Stop! Thief!", p_delay(1), the curse,
// p_delay(3), and teleports them out. The script is started by the npc and
// resumed, twice, by the player.
func scenarioWitch(h *harness) {
	h.idle(2)
	a := h.enterReal("A", "diffwitch", 22, 22)
	h.cheatTick(a, "tele 0,45,54,37,7") // her garden; she patrols it
	h.idle(2)
	witch := a.npcOfType("nora_t_hagg")
	h.logf("# witch nid %d at %d,%d; player at %d,%d", witch.nid, witch.x, witch.z, a.px, a.pz)
	x, z := a.px, a.pz
	out := false
	for tick := 0; tick < 150 && !out; tick++ {
		if abs(a.px-x)+abs(a.pz-z) > 10 {
			h.logf("# thrown out, to %d,%d", a.px, a.pz)
			out = true
			break
		}
		// walk after her until she notices
		if n, ok := a.npc(witch.nid); ok && tick%5 == 0 && max(abs(n.x-a.px), abs(n.z-a.pz)) > 2 {
			a.act(func() { a.clickTile(n.x, n.z+1, false) })
		}
		h.idle(1)
	}
	if !out {
		h.logf("# NOT thrown out in 150 ticks; still at %d,%d", a.px, a.pz)
	}
	h.idle(6)
	a.act(func() { a.clickTile(a.px+1, a.pz, false) })
	h.idle(4)
}

// probe-protect needs a script pack built with tools/serverdiff/probe/
// zz_probe.rs2 in it (README, "Probing with scripts of your own"); on the
// ordinary pack its cheats name no script and nothing happens. It plays
// scripts a player starts with protected access (p_finduid) that are then
// resumed by someone else — the world queue after world_delay, an npc after
// npc_delay — or by the player after p_delay with a SECONDARY protected
// player, and goes on to do something that needs protected access.
func scenarioProbeProtect(h *harness) {
	h.idle(2)
	a := h.enterReal("A", "diffprobe", 22, 22)
	for _, cheat := range []string{"~zzpdelay", "~zzworld", "~zzworldinv", "~zznpc", "~zzsec", "~zznpcvar", "~zznpcdelay"} {
		h.cheatTick(a, cheat)
		h.idle(5)
	}
	// p_finduid after world_delay: with the player free ...
	h.cheatTick(a, "~zzworldfind")
	h.idle(6)
	// ... and with the player busy (a modal open) when the world resumes it
	h.cheatTick(a, "~zzworldfind")
	h.cheatTick(a, "~bank")
	h.idle(5)
	a.act(func() { a.send("CLOSE_MODAL", nil) })
	h.idle(4)
}

// probe-errors needs the same pack as probe-protect (probe/zz_probe_error.rs2):
// one debugproc per class of script error — a handler's own throw, the
// validators, missing pointers, an iterator of an earlier tick, the
// JavaScript engine's TypeErrors, the interpreter loop, backtraces through
// procs and labels, the edges of the npc queue ids — so that the report the
// player is sent for each is compared, and the servers' logs of it can be
// (errlog.py).
func scenarioProbeErrors(h *harness) {
	h.idle(2)
	a := h.enterReal("A", "differrors", 22, 22)
	for _, cheat := range []string{
		"~zzerror", "~zzerrorempty", "~zzerrorlong", "~zzinvslot", "~zzopheld", "~zzitemspace", "~zzuid", "~zztrigger",
		"~zznullobj", "~zznullcoord", "~zznullint", "~zznegative", "~zzcount",
		"~zznopointer", "~zznopointer2", "~zznoprotect", "~zznoloc", "~zznoobj", "~zzprotinv", "~zznotable",
		"~zzolditer", "~zzoldhunt",
		"~zzpage", "~zzpagelines",
		"~zzloop",
		"~zzdeep", "~zzjump", "~zzstack",
		"~zzqueue -1", "~zzqueue 0", "~zzqueue 19", "~zzqueue 20", "~zzqueue 21",
		"~zzwalktrigger -1", "~zzwalktrigger 0", "~zzwalktrigger 20",
		// the content's own [debugproc,error] and a script error of its own making
		"~error an error of the player's own",
	} {
		h.cheatTick(a, cheat)
		h.idle(3)
	}
	h.idle(4)
}
