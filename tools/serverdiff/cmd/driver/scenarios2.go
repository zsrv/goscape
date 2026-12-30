package main

// Scenarios for what a real client sends that the first seventeen did not
// play: the anticheat packets, the minimap, a long respawn, locs, held items,
// the side tabs, the friend server's other requests, the bank's count dialog,
// spells.

func init() {
	scenarios["anticheat"] = scenarioAnticheat
	scenarios["minimap"] = scenarioMinimap
	scenarios["respawn-long"] = scenarioRespawnLong
	scenarios["locs"] = scenarioLocs
	scenarios["items"] = scenarioItems
	scenarios["tabs"] = scenarioTabs
	scenarios["social"] = scenarioSocial
	scenarios["bankx"] = scenarioBankX
	scenarios["magic"] = scenarioMagic
	scenarios["ranged"] = scenarioRanged
	scenarios["wild"] = scenarioWild
	scenarios["tutorial"] = scenarioTutorial
	scenarios["witch"] = scenarioWitch
	scenarios["debugproc"] = scenarioDebugproc
	scenarios["ontile"] = scenarioOnTile
	scenarios["useon"] = scenarioUseOn
	scenarios["slayer"] = scenarioSlayer
}

// Every ANTICHEAT_* packet the client has, each where the client puts it
// (anticheat.go). The counters start just under their thresholds — a session
// that has been played for a while — so that each packet goes out within a
// scenario's length; ANTICHEAT_CYCLELOGIC1 and 2, the random-length ones, go
// out several times with different lengths.
func scenarioAnticheat(h *harness) {
	h.idle(2)
	a := h.enterReal("A", "diffantia", 22, 22)
	b := h.enterReal("B", "diffantib", 24, 23)
	rc := &a.rc
	rc.cycleLogic[1] = 1100
	rc.cycleLogic[2] = 1086
	rc.cycleLogic[6] = 122
	rc.opLogic[2] = 123
	rc.opLogic[4] = 51
	rc.opLogic[5] = 66 - a.pid - b.pid
	rc.opLogic[6] = 132
	rc.opLogic[7] = 122
	rc.opLogic[9] = 115
	for _, item := range []string{"vial_water 2", "logs 2", "tinderbox 1", "bread 1"} {
		h.cheatTick(a, "give "+item)
	}
	h.idle(2)
	// CYCLELOGIC6: the player reaches the minimap flag
	a.act(func() { a.clickMinimap(a.px+2, a.pz+1, false) })
	h.idle(5)
	// CYCLELOGIC2 before the route, OPLOC1; then OPLOGIC1 / OPLOGIC2 with
	// OPLOC2 / OPLOC3 (the door has neither option: both are refused)
	door := a.locWithOp(1, "Open")
	h.logf("# door %s (%d) at %d,%d shape %d angle %d", door.name, door.id, door.x, door.z, door.shape, door.angle)
	a.act(func() { a.clickLoc(1, door) })
	h.idle(8)
	for range 3 {
		a.act(func() { a.clickLoc(2, door) })
		h.idle(2)
	}
	a.act(func() { a.clickLoc(3, door) })
	h.idle(2)
	rc.cycleLogic[2] = 1086
	a.act(func() { a.clickLoc(3, door) })
	h.idle(2)
	// OPLOGIC9 with OPHELD4 (Empty)
	a.act(func() { a.opHeld(4, "vial_water", a.slotOf("inventory:inv", "vial_water"), "inventory:inv") })
	h.idle(2)
	a.act(func() { a.opHeld(4, "vial_water", a.slotOf("inventory:inv", "vial_water"), "inventory:inv") })
	h.idle(2)
	// OPLOGIC7 / OPLOGIC8 / OPLOGIC3 between the route and OPOBJ1 / OPOBJ4 /
	// OPOBJ5 on dropped logs (only op4, Light, is an option of logs)
	a.act(func() { a.clickTile(a.baseX+(a.px-a.baseX)&^3, a.pz, false) }) // a tile whose local x is a multiple of 4
	h.idle(6)
	a.act(func() { a.opHeld(5, "logs", a.slotOf("inventory:inv", "logs"), "inventory:inv") })
	h.idle(2)
	x, z := a.px, a.pz
	a.act(func() { a.clickTile(x+1, z+1, false) })
	h.idle(3)
	a.act(func() { a.clickObj(1, x, z, "logs") })
	h.idle(3)
	a.act(func() { a.clickObj(1, x, z, "logs") })
	h.idle(3)
	a.act(func() { a.clickObj(5, x, z, "logs") })
	h.idle(3)
	a.act(func() { a.clickObj(5, x, z, "logs") })
	h.idle(3)
	a.act(func() { a.clickObj(4, x, z, "logs") }) // lights them
	h.idle(3)
	a.act(func() { a.clickObj(4, x, z, "logs") })
	h.idle(12)
	// OPLOGIC4 / OPLOGIC5 between the route and OPPLAYER1 / OPPLAYER4
	a.act(func() { a.clickPlayerAt(1, b.pid, b.px, b.pz) })
	h.idle(3)
	a.act(func() { a.clickPlayerAt(1, b.pid, b.px, b.pz) })
	h.idle(3)
	a.act(func() { a.clickPlayerAt(4, b.pid, b.px, b.pz) })
	h.idle(4)
	b.act(func() { b.clickPlayerAt(4, a.pid, a.px, a.pz) })
	h.idle(5)
	// OPLOGIC6 with INV_BUTTON1 (offer the bread: obj ids & 3 decide)
	a.act(func() { a.invButton(1, "bread", a.slotOf("tradeside:inv", "bread"), "tradeside:inv") })
	h.idle(2)
	a.act(func() { a.invButton(1, "vial_empty", a.slotOf("tradeside:inv", "vial_empty"), "tradeside:inv") })
	h.idle(2)
	a.act(func() { a.invButton(1, "vial_empty", a.slotOf("tradeside:inv", "vial_empty"), "tradeside:inv") })
	h.idle(2)
	a.act(func() { a.send("CLOSE_MODAL", nil) })
	h.idle(3)
	// CYCLELOGIC1 twice more, back to back with a click
	rc.cycleLogic[1] = 1170
	a.act(func() { a.clickTile(3222, 3222, false) })
	h.idle(2)
	rc.cycleLogic[1] = 1174
	b.rc.cycleLogic[1] = 1174
	b.rc.rnd = 12345
	a.act(func() { a.clickMinimap(3224, 3224, true) })
	h.idle(8)
	// a burst: the random-length packets in front of a route, 5 user packets deep
	rc.cycleLogic[1] = 1174
	rc.cycleLogic[2] = 1086
	a.act(func() {
		a.clickLoc(1, door)
		a.cheat("getcoord")
		a.cheat("getcoord")
		a.cheat("getcoord")
		rc.cycleLogic[2] = 1086
		a.clickLoc(1, door)
		a.cheat("getcoord")
	})
	h.idle(8)
}

// MOVE_MINIMAPCLICK as the client sends it — route plus the 14-byte trailer —
// out of the castle courtyard and back, walking and with ctrl held, onto a
// tile nothing can stand on (the route ends next to it, tryMoveNearest = 1),
// re-aimed mid-walk, and mixed with ground clicks.
func scenarioMinimap(h *harness) {
	h.idle(2)
	a := h.enterReal("A", "diffminimap", 22, 22)
	h.idle(3)
	a.act(func() { a.clickMinimap(3235, 3219, false) }) // through the castle gate
	h.idle(18)
	a.act(func() { a.clickMinimap(a.px+14, a.pz+7, true) }) // along the road, running
	h.idle(6)
	a.act(func() { a.clickMinimap(a.px-3, a.pz+9, false) }) // re-aimed mid-run
	h.idle(12)
	a.act(func() { a.clickMinimap(3222, 3222, true) }) // back in
	h.idle(4)
	a.act(func() { a.clickTile(a.px, a.pz+2, false) }) // a ground click interrupts it
	h.idle(4)
	a.act(func() { a.clickMinimap(3222, 3222, false) })
	h.idle(30)
	a.act(func() { a.clickMinimap(3222, 3208, false) }) // in the castle wall south of the courtyard
	h.idle(14)
	a.act(func() { a.clickMinimap(a.px, a.pz, false) }) // own tile
	h.idle(4)
}

// An npc with a LONG respawn: an ugthanki (respawnrate=700, the longest in
// the content) in the desert south of Lumbridge is killed and the scenario
// steps until the same npc index is back in view.
func scenarioRespawnLong(h *harness) {
	h.idle(2)
	a := h.enterReal("A", "diffrespawn", 22, 22)
	h.cheatTick(a, "~maxme")
	h.idle(2)
	h.cheatTick(a, "give waterskin4 20")
	h.cheatTick(a, "tele 0,50,48,19,41")
	h.idle(4)
	camel := a.reachableNpcOfType("ugthanki")
	h.logf("# target ugthanki nid %d at %d,%d; player at %d,%d", camel.nid, camel.x, camel.z, a.px, a.pz)
	dead := false
	for tick := 0; tick < 300 && !dead; tick++ {
		if _, ok := a.npc(camel.nid); !ok {
			dead = true
			break
		}
		if tick%12 == 0 {
			a.act(func() { a.clickNpc(2, camel.nid) })
		}
		h.idle(1)
	}
	if !dead {
		panic("the ugthanki was not killed in 300 ticks")
	}
	h.logf("# ugthanki gone from view at tick %d", h.tick)
	gone := h.tick
	for tick := 0; tick < 900; tick++ {
		if _, ok := a.npc(camel.nid); ok {
			h.logf("# ugthanki nid %d back in view %d ticks after it left", camel.nid, h.tick-gone)
			h.idle(8)
			return
		}
		h.idle(1)
	}
	panic("the ugthanki did not respawn in 900 ticks")
}

// Locs: a door opened (and what replaces it), the castle stairs up and down
// (OPLOC1 on the ground floor; Climb-up / Climb-down, OPLOC2 / OPLOC3, on the
// middle floor), and a tree chopped down with the regrowth awaited.
func scenarioLocs(h *harness) {
	h.idle(2)
	a := h.enterReal("A", "difflocs", 22, 22)
	h.cheatTick(a, "give bronze_axe 1")
	h.idle(2)
	door := a.locWithOp(1, "Open")
	h.logf("# door %s (%d) at %d,%d", door.name, door.id, door.x, door.z)
	a.act(func() { a.clickLoc(1, door) })
	h.idle(10)
	a.act(func() { a.clickLoc(1, door) }) // it is no longer there
	h.idle(4)
	h.cheatTick(a, "tele 0,50,50,7,10") // inside the castle, by the south-west staircase
	h.idle(2)
	up := a.locWithOp(1, "Climb-up")
	h.logf("# stairs %s (%d) at %d,%d", up.name, up.id, up.x, up.z)
	a.act(func() { a.clickLoc(1, up) })
	h.idle(14)
	h.logf("# on level %d at %d,%d", a.plevel, a.px, a.pz)
	mid := a.locWithOp(2, "Climb-up")
	a.act(func() { a.clickLoc(2, mid) })
	h.idle(6)
	h.logf("# on level %d at %d,%d", a.plevel, a.px, a.pz)
	top := a.locWithOp(1, "Climb-down")
	a.act(func() { a.clickLoc(1, top) })
	h.idle(6)
	h.logf("# on level %d at %d,%d", a.plevel, a.px, a.pz)
	mid = a.locWithOp(1, "Climb")
	a.act(func() { a.clickLoc(1, mid) }) // asks which way
	h.idle(4)
	a.act(func() { a.ifButton("multi2:com_1") }) // up
	h.idle(4)
	h.logf("# on level %d at %d,%d", a.plevel, a.px, a.pz)
	a.act(func() { a.clickLoc(1, top) })
	h.idle(5)
	a.act(func() { a.clickLoc(1, mid) })
	h.idle(4)
	a.act(func() { a.send("CLOSE_MODAL", nil) }) // the question is left unanswered
	h.idle(2)
	a.act(func() { a.clickLoc(3, mid) })
	h.idle(6)
	h.logf("# on level %d at %d,%d", a.plevel, a.px, a.pz)
	h.cheatTick(a, "tele 0,50,50,36,26") // outside the castle, by the trees
	h.idle(3)
	tree := a.locWithOp(1, "Chop down")
	h.logf("# tree %s (%d) at %d,%d", tree.name, tree.id, tree.x, tree.z)
	for tick := 0; tick < 120; tick++ {
		if tick%20 == 0 {
			a.act(func() { a.clickLoc(1, tree) })
		}
		h.idle(1)
	}
}

// Held items: eat, wield and take off, drag, empty, use one on another
// (tinderbox on logs: a fire, and its ashes), drop.
func scenarioItems(h *harness) {
	h.idle(2)
	a := h.enterReal("A", "diffitems", 22, 22)
	b := h.enterReal("B", "diffitemsb", 24, 23)
	for _, item := range []string{"bread 2", "bronze_sword 1", "wooden_shield 1", "vial_water 1", "tinderbox 1", "logs 2"} {
		h.cheatTick(a, "give "+item)
	}
	h.idle(2)
	inv := "inventory:inv"
	a.act(func() { a.opHeld(1, "bread", a.slotOf(inv, "bread"), inv) }) // Eat
	h.idle(4)
	a.act(func() { a.opHeld(2, "bronze_sword", a.slotOf(inv, "bronze_sword"), inv) }) // Wield
	h.idle(2)
	a.act(func() { a.opHeld(2, "wooden_shield", a.slotOf(inv, "wooden_shield"), inv) })
	h.idle(3)
	a.act(func() { a.invButtonD(inv, a.slotOf(inv, "tinderbox"), 20, 0) }) // drag to an empty slot
	h.idle(2)
	a.act(func() { a.invButtonD(inv, a.slotOf(inv, "logs"), a.slotOf(inv, "bread"), 0) }) // swap two
	h.idle(2)
	a.act(func() { a.invButton(1, "bronze_sword", a.slotOf("wornitems:wear", "bronze_sword"), "wornitems:wear") }) // Remove
	h.idle(3)
	a.act(func() { a.opHeld(4, "vial_water", a.slotOf(inv, "vial_water"), inv) }) // Empty
	h.idle(2)
	a.act(func() { a.clickTile(a.px-2, a.pz-2, false) })
	h.idle(4)
	a.act(func() {
		a.opHeldU("logs", a.slotOf(inv, "logs"), "tinderbox", a.slotOf(inv, "tinderbox"), inv)
	})
	h.idle(30)
	a.act(func() {
		a.opHeldU("tinderbox", a.slotOf(inv, "tinderbox"), "logs", a.slotOf(inv, "logs"), inv)
	})
	h.idle(30)
	a.act(func() { a.opHeldU("bread", a.slotOf(inv, "bread"), "tinderbox", a.slotOf(inv, "tinderbox"), inv) }) // nothing interesting
	h.idle(3)
	a.act(func() { a.clickPlayerAt(4, b.pid, b.px, b.pz) })
	h.idle(3)
	h.idle(120) // the fires burn out
}

// The side tabs: run, auto-retaliate, an emote, attack styles, a prayer
// without and with the level, options, the music player; and the packets of
// the frame around them: chat modes, a tutorial tab click, the idle timer.
func scenarioTabs(h *harness) {
	h.idle(2)
	a := h.enterReal("A", "difftabsa", 22, 22)
	b := h.enterReal("B", "difftabsb", 24, 23)
	press := func(com string, ticks int) {
		a.act(func() { a.ifButton(com) })
		h.idle(ticks)
	}
	press("controls:com_5", 2) // run on
	a.act(func() { a.clickTile(3228, 3222, false) })
	h.idle(6)
	press("controls:com_4", 2) // run off
	press("controls:com_3", 2) // auto-retaliate off
	press("controls:com_2", 2)
	press("controls:com_15", 6) // wave
	press("controls:com_18", 3) // dance, cut short by a step
	a.act(func() { a.clickTile(3222, 3222, false) })
	h.idle(8)
	press("combat_unarmed:unarmed1", 2)
	press("combat_unarmed:unarmed2", 2)
	press("combat_unarmed:unarmed0", 2)
	press("prayer:prayer_thickskin", 3)
	press("prayer:prayer_thickskin", 2)
	press("prayer:prayer_protectfrommelee", 2) // level 43 needed
	h.cheatTick(a, "setstat prayer 50")
	press("prayer:prayer_protectfrommelee", 12) // drains
	press("prayer:prayer_protectfrommelee", 2)
	press("options:com_0", 2)
	press("options:com_6", 2)
	press("options:com_9", 2)
	press("options:com_11", 2)
	press("music:manual", 2)
	press("music:arabian", 3)
	press("music:auto", 2)
	a.act(func() { a.chatSetMode(1, 0, 0) }) // public: friends
	h.idle(2)
	b.say(0, 0, "can A hear a stranger now")
	h.idle(2)
	a.act(func() { a.chatSetMode(0, 0, 2) }) // trade: off
	h.idle(2)
	b.act(func() { b.clickPlayerAt(4, a.pid, a.px, a.pz) })
	h.idle(4)
	a.act(func() { a.chatSetMode(3, 2, 1) })
	h.idle(2)
	a.act(func() { a.send("TUT_CLICKSIDE", []byte{3}) })
	h.idle(2)
	a.act(func() { a.send("IDLE_TIMER", nil) })
	h.idle(4)
}

// The friend server's remaining requests: a friend removed, an ignore added
// and removed, private chat switched to friends and to off while a friend
// watches, a report.
func scenarioSocial(h *harness) {
	h.idle(2)
	a := h.enter("A", "diffsoca")
	b := h.enter("B", "diffsocb")
	h.leaveTutorial(a, 22, 22)
	h.leaveTutorial(b, 23, 22)
	step := func(fn func()) {
		fn()
		h.idle(1)
		h.waitShort()
		h.idle(1)
	}
	step(func() { a.friendAdd("diffsocb") })
	step(func() { b.friendAdd("diffsoca") })
	step(func() { a.chatSetMode(0, 1, 0) }) // private: friends
	step(func() { b.pm("diffsoca", "you are still there for me") })
	step(func() { a.chatSetMode(0, 2, 0) }) // private: off
	step(func() { b.pm("diffsoca", "and now you are not") })
	step(func() { a.chatSetMode(0, 0, 0) })
	step(func() { b.friendDel("diffsoca") })
	step(func() { a.chatSetMode(0, 1, 0) }) // B no longer has A as a friend... but A has B
	step(func() { a.ignoreAdd("diffsocb") })
	step(func() { b.pm("diffsoca", "ignored") })
	step(func() { a.ignoreDel("diffsocb") })
	step(func() { a.friendDel("diffsocb") })
	step(func() { a.friendDel("diffsocb") }) // not on the list any more
	step(func() { a.ignoreDel("nobodyatall") })
	step(func() { a.friendAdd("nobodyatall") })
	step(func() { a.pm("nobodyatall", "is anyone there") })
	step(func() { a.reportAbuse("diffsocb", 4, false) })
	step(func() { a.reportAbuse("diffsocb", 4, false) }) // again within the minute
	step(func() { b.reportAbuse("diffsoca", 99, true) })
	h.idle(3)
}

// The bank's count dialog (withdraw X, deposit X), notes, insert mode and
// drags inside the bank.
func scenarioBankX(h *harness) {
	h.idle(2)
	a := h.enterReal("A", "diffbankx", 22, 22)
	for _, item := range []string{"coins 5000", "bronze_axe 6", "logs 9", "bread 3"} {
		h.cheatTick(a, "give "+item)
	}
	h.cheatTick(a, "~bank")
	h.idle(3)
	side, main := "bank_side:inv", "bank_main:inv"
	a.act(func() { a.invButton(5, "coins", a.slotOf(side, "coins"), side) }) // Deposit-X
	h.idle(2)
	a.act(func() { a.resumeCount(1234) })
	h.idle(2)
	a.act(func() { a.invButton(4, "bronze_axe", a.slotOf(side, "bronze_axe"), side) }) // All
	h.idle(2)
	a.act(func() { a.invButton(3, "logs", a.slotOf(side, "logs"), side) }) // 10, has 9
	h.idle(2)
	a.act(func() { a.invButton(4, "bread", a.slotOf(side, "bread"), side) })
	h.idle(2)
	a.act(func() { a.invButton(5, "logs", a.slotOf(main, "logs"), main) }) // Withdraw-X
	h.idle(2)
	a.act(func() { a.resumeCount(4) })
	h.idle(2)
	a.act(func() { a.ifButton("bank_main:com_93") }) // notes
	h.idle(2)
	a.act(func() { a.invButton(5, "bronze_axe", a.slotOf(main, "bronze_axe"), main) })
	h.idle(2)
	a.act(func() { a.resumeCount(3) })
	h.idle(2)
	a.act(func() { a.invButton(5, "bronze_axe", a.slotOf(main, "bronze_axe"), main) })
	h.idle(2)
	a.act(func() { a.resumeCount(0) })
	h.idle(2)
	a.act(func() { a.invButton(5, "bronze_axe", a.slotOf(main, "bronze_axe"), main) })
	h.idle(2)
	a.act(func() { a.resumeCount(-5) })
	h.idle(2)
	a.act(func() { a.resumeCount(2) }) // nothing is waiting for a count
	h.idle(2)
	a.act(func() { a.ifButton("bank_main:com_94") })
	h.idle(2)
	a.act(func() { a.invButtonD(main, a.slotOf(main, "coins"), a.slotOf(main, "bread"), 0) }) // swap
	h.idle(2)
	a.act(func() { a.ifButton("bank_main:com_100") }) // insert mode
	h.idle(2)
	a.act(func() { a.invButtonD(main, a.slotOf(main, "bread"), a.slotOf(main, "logs"), 1) })
	h.idle(2)
	a.act(func() { a.invButtonD(side, 0, 5, 0) })
	h.idle(2)
	a.act(func() { a.invButton(5, "coins", a.slotOf(main, "coins"), main) })
	h.idle(2)
	a.act(func() { a.send("CLOSE_MODAL", nil) }) // the dialog is abandoned
	h.idle(2)
	a.act(func() { a.resumeCount(9) })
	h.idle(4)
}

// Spells: wind strike at a rat until it dies (OPNPCT, the projectile), low
// alchemy on a held item (OPHELDT), telekinetic grab on a dropped one
// (OPOBJT), a teleport button, and an item used on an npc (OPNPCU).
func scenarioMagic(h *harness) {
	h.idle(2)
	a := h.enterReal("A", "diffmagic", 22, 22)
	h.cheatTick(a, "setstat magic 60")
	h.cheatTick(a, "~giverunes")
	for _, item := range []string{"bronze_axe 2", "bread 1"} {
		h.cheatTick(a, "give "+item)
	}
	h.idle(2)
	inv := "inventory:inv"
	a.act(func() { a.opHeldT("bronze_axe", a.slotOf(inv, "bronze_axe"), inv, "magic:lowlvl_alchemy") })
	h.idle(6)
	a.act(func() { a.opHeld(5, "bread", a.slotOf(inv, "bread"), inv) })
	h.idle(2)
	x, z := a.px, a.pz
	a.act(func() { a.clickTile(x+3, z, false) })
	h.idle(5)
	a.act(func() { a.clickObjT(x, z, "bread", "magic:telekinetic_grab") })
	h.idle(10)
	hans := a.npcOfType("hans")
	a.act(func() { a.clickNpcU(hans.nid, "bronze_axe", a.slotOf(inv, "bronze_axe"), inv) })
	h.idle(8)
	rat := a.reachableNpcOfType("rat")
	h.logf("# target rat nid %d at %d,%d", rat.nid, rat.x, rat.z)
	for tick := 0; tick < 150; tick++ {
		if _, ok := a.npc(rat.nid); !ok {
			h.logf("# rat gone from view")
			break
		}
		if tick%8 == 0 {
			a.act(func() { a.clickNpcT(rat.nid, "magic:wind_strike") })
		}
		h.idle(1)
	}
	h.idle(4)
	a.act(func() { a.ifButton("magic:varrock_teleport") })
	h.idle(10)
}

// Ranged combat: a bow and arrows are wielded and a rat is shot until it
// dies — the projectile, the arrows that drop, the ones picked up again.
func scenarioRanged(h *harness) {
	h.idle(2)
	a := h.enterReal("A", "diffranged", 22, 22)
	h.cheatTick(a, "setstat ranged 40")
	h.cheatTick(a, "give shortbow 1")
	h.cheatTick(a, "give bronze_arrow 60")
	h.idle(2)
	inv := "inventory:inv"
	a.act(func() { a.opHeld(2, "shortbow", a.slotOf(inv, "shortbow"), inv) })
	h.idle(2)
	a.act(func() { a.opHeld(2, "bronze_arrow", a.slotOf(inv, "bronze_arrow"), inv) })
	h.idle(3)
	rat := a.reachableNpcOfType("rat")
	h.logf("# target rat nid %d at %d,%d", rat.nid, rat.x, rat.z)
	var last seenNpc
	for tick := 0; tick < 200; tick++ {
		n, ok := a.npc(rat.nid)
		if !ok {
			h.logf("# rat gone from view; last seen at %d,%d", last.x, last.z)
			break
		}
		last = n
		if tick%10 == 0 {
			a.act(func() { a.clickNpc(2, rat.nid) })
		}
		h.idle(1)
	}
	h.idle(3)
	a.act(func() { a.clickObj(3, last.x, last.z, "bronze_arrow") }) // a miss is fine
	h.idle(10)
}

// The wilderness: two players teleport in (the level overlay), one attacks
// the other (OPPLAYER2) and kills them; the skull, the loser's respawn, what
// drops for the winner.
func scenarioWild(h *harness) {
	h.idle(2)
	a := h.enterReal("A", "diffwilda", 22, 22)
	b := h.enterReal("B", "diffwildb", 24, 23)
	h.cheatTick(a, "setstat attack 40")
	h.cheatTick(a, "setstat strength 40")
	for _, item := range []string{"bronze_axe 1", "coins 300", "bread 2", "logs 1"} {
		h.cheatTick(b, "give "+item)
	}
	h.cheatTick(a, "tele 0,48,58,20,20") // level 27 wilderness
	h.cheatTick(b, "tele 0,48,58,21,21")
	h.idle(4)
	h.logf("# A at %d,%d, B at %d,%d", a.px, a.pz, b.px, b.pz)
	bx, bz := b.px, b.pz
	for tick := 0; tick < 200; tick++ {
		if b.pz < 3400 { // B is back in Lumbridge
			h.logf("# B respawned at %d,%d", b.px, b.pz)
			break
		}
		bx, bz = b.px, b.pz
		if tick%10 == 0 {
			a.act(func() { a.clickPlayerAt(2, b.pid, b.px, b.pz) })
		}
		if tick == 14 {
			b.act(func() { b.clickTile(b.px+4, b.pz+3, true) }) // B runs for it
		}
		h.idle(1)
	}
	h.idle(3)
	a.act(func() { a.clickObj(3, bx, bz, "coins") })
	h.idle(6)
	a.act(func() { a.ifButton("logout:try_logout") }) // too soon after combat
	h.idle(4)
}

// Slayer, new in 291: an assignment from the Slayer Master in Burthorpe, his
// shop, a rat killed for a task of one rat (its experience, the task's end),
// and a fight with an abyssal demon, which teleports itself (npc_telejump) and
// whoever fights it when it is hit.
func scenarioSlayer(h *harness) {
	h.idle(2)
	a := h.enterReal("A", "diffslayer", 22, 22)
	for _, stat := range []string{"attack", "strength", "defence", "hitpoints"} {
		h.cheatTick(a, "setstat "+stat+" 80")
	}
	talk := func(pages int) {
		for range pages {
			a.act(func() { a.send("RESUME_PAUSEBUTTON", p2(0)) })
			h.idle(2)
		}
	}
	h.cheatTick(a, "tele 0,45,55,51,17")
	h.idle(3)
	master := a.npcOfType("slayer_master_1")
	a.act(func() { a.clickNpc(1, master.nid) })
	h.idle(4)
	talk(1)
	a.act(func() { a.ifButton("multi3:com_1") }) // "Who are you?"
	h.idle(2)
	talk(2)
	a.act(func() { a.ifButton("multi2:com_1") }) // "What's a slayer?"
	h.idle(2)
	talk(4)
	a.act(func() { a.ifButton("multi2:com_1") }) // "Wow, can you teach me?"
	h.idle(2)
	talk(8)
	a.act(func() { a.ifButton("multi2:com_1") }) // "Got any tips for me?"
	h.idle(2)
	talk(3)
	h.logf("# the gem is in slot %d", a.slotOf("inventory:inv", "slayer_gem"))
	a.act(func() { a.clickNpc(4, master.nid) }) // his shop
	h.idle(4)
	a.act(func() { a.send("CLOSE_MODAL", nil) })
	h.idle(2)

	h.cheatTick(a, "setvar slayer_target 3") // ^slayer_rat
	h.cheatTick(a, "setvar slayer_count 1")
	h.cheatTick(a, "tele 0,50,50,22,22")
	h.idle(3)
	rat := a.reachableNpcOfType("rat")
	h.logf("# target rat nid %d at %d,%d", rat.nid, rat.x, rat.z)
	for tick := 0; ; tick++ {
		if _, ok := a.npc(rat.nid); !ok {
			break
		}
		if tick == 200 {
			panic("the rat was not killed in 200 ticks")
		}
		if tick%12 == 0 {
			a.act(func() { a.clickNpc(2, rat.nid) })
		}
		h.idle(1)
	}
	h.idle(3)

	h.cheatTick(a, "setstat slayer 90")
	h.cheatTick(a, "npcadd slayer_abyssal")
	h.idle(2)
	demon := a.npcOfType("slayer_abyssal")
	for tick := range 90 {
		if _, ok := a.npc(demon.nid); !ok {
			h.logf("# the demon is gone after %d ticks", tick)
			break
		}
		if tick%6 == 0 {
			a.act(func() { a.clickNpc(2, demon.nid) })
		}
		h.idle(1)
	}
	h.idle(6)
}

// The first minutes of a new account, played as a client plays them: the
// character design is accepted, the guide is talked to (a question, pages to
// click through), the door is opened, the survival expert hands out an axe
// and a tinderbox and makes a tab flash, the tab is clicked, a tree is cut.
func scenarioTutorial(h *harness) {
	h.idle(2)
	a := h.enter("A", "difftutor")
	a.design()
	h.idle(2)
	a.rc.on = true
	talk := func(pages int) {
		for range pages {
			a.act(func() { a.send("RESUME_PAUSEBUTTON", p2(0)) })
			h.idle(2)
		}
	}
	clickFlash := func() {
		if a.tutFlash >= 0 {
			tab := a.tutFlash
			a.tutFlash = -1
			a.act(func() { a.send("TUT_CLICKSIDE", []byte{byte(tab)}) })
			h.idle(2)
		}
	}
	guide := a.npcOfType("newbie_basics_instructor")
	h.logf("# guide nid %d at %d,%d; player at %d,%d", guide.nid, guide.x, guide.z, a.px, a.pz)
	a.act(func() { a.clickNpc(1, guide.nid) })
	h.idle(6)
	talk(1)
	a.act(func() { a.ifButton("multi2:com_2") }) // "No, thank you."
	h.idle(2)
	talk(7)
	clickFlash()
	door := a.locWithOp(1, "Open", "Door")
	h.logf("# door %s (%d) at %d,%d", door.name, door.id, door.x, door.z)
	a.act(func() { a.clickLoc(1, door) })
	h.idle(10)
	h.logf("# player at %d,%d", a.px, a.pz)
	expert := a.npcOfType("newbie_survival_instructor")
	for tick := 0; tick < 40; tick++ {
		if tick%8 == 0 {
			n, _ := a.npc(expert.nid)
			if max(abs(n.x-a.px), abs(n.z-a.pz)) <= 1 {
				break
			}
			a.act(func() { a.clickNpc(1, expert.nid) })
		}
		h.idle(1)
	}
	a.act(func() { a.clickNpc(1, expert.nid) })
	h.idle(3)
	talk(6)
	clickFlash()
	h.idle(2)
	tree := a.locWithOp(1, "Chop down")
	h.logf("# tree %s (%d) at %d,%d", tree.name, tree.id, tree.x, tree.z)
	a.act(func() { a.clickLoc(1, tree) })
	h.idle(20)
	clickFlash()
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
	for tick := 0; tick < 150; tick++ {
		if abs(a.px-x)+abs(a.pz-z) > 10 {
			h.logf("# thrown out, to %d,%d", a.px, a.pz)
			break
		}
		// walk after her until she notices
		if n, ok := a.npc(witch.nid); ok && tick%5 == 0 && max(abs(n.x-a.px), abs(n.z-a.pz)) > 2 {
			a.act(func() { a.clickTile(n.x, n.z+1, false) })
		}
		h.idle(1)
	}
	h.idle(6)
	a.act(func() { a.clickTile(a.px+1, a.pz, false) })
	h.idle(4)
}

// Debugprocs with a STAT parameter, given names that are no stat: the
// parameter is then no int argument at all and the ints after it move down
// one place (ClientCheatHandler.ts: PlayerStatMap.get is undefined, and
// ScriptState files an undefined with the strings).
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
	} {
		h.cheatTick(a, cheat)
		h.idle(1)
	}
	h.idle(4)
}

// Attacking from the target's own tile: rats are spawned on the player's
// tile (::npcadd) and attacked from there, so that the player must first step
// off — to one of the four neighbours, chosen at random. At this pin the path
// finder is TypeScript and the choice is a Math.random draw like any other;
// both servers must step the same way every time.
func scenarioOnTile(h *harness) {
	h.idle(2)
	a := h.enterReal("A", "diffontile", 22, 22)
	h.cheatTick(a, "setstat attack 60")
	h.cheatTick(a, "setstat strength 60")
	for round := range 6 {
		before := map[int]bool{}
		for _, n := range a.npcs {
			before[n.nid] = true
		}
		h.cheatTick(a, "npcadd rat")
		rat := -1
		for _, n := range a.npcs {
			if !before[n.nid] && n.typ == h.names.id("npc", "rat") && max(abs(n.x-a.px), abs(n.z-a.pz)) <= 1 {
				rat = n.nid
			}
		}
		if rat < 0 {
			panic("the rat added by ::npcadd did not come into view")
		}
		x, z := a.px, a.pz
		a.act(func() { a.clickNpc(2, rat) })
		for tick := 0; tick < 40; tick++ {
			if _, ok := a.npc(rat); !ok {
				break
			}
			h.idle(1)
		}
		h.logf("# round %d: attacked from %d,%d, ended at %d,%d", round, x, z, a.px, a.pz)
		h.idle(2)
	}
}

// The remaining "use" and "cast" clicks: an item used on a player
// (OPPLAYERU), a spell cast on a player outside the wilderness (OPPLAYERT),
// an item used on a ground obj (OPOBJU: tinderbox on dropped logs), items
// used on locs (OPLOCU: on a door, which has no use for them, and logs on
// the fire just lit).
func scenarioUseOn(h *harness) {
	h.idle(2)
	a := h.enterReal("A", "diffuseona", 22, 22)
	b := h.enterReal("B", "diffuseonb", 24, 23)
	h.cheatTick(a, "~giverunes")
	for _, item := range []string{"bread 2", "tinderbox 1", "logs 2"} {
		h.cheatTick(a, "give "+item)
	}
	h.idle(2)
	inv := "inventory:inv"
	a.act(func() { a.clickPlayerU(b.pid, b.px, b.pz, "bread", a.slotOf(inv, "bread"), inv) })
	h.idle(5)
	a.act(func() { a.clickPlayerT(b.pid, b.px, b.pz, "magic:wind_strike") })
	h.idle(5)
	door := a.locWithOp(1, "Open")
	a.act(func() { a.clickLocU(door, "bread", a.slotOf(inv, "bread"), inv) })
	h.idle(8)
	a.act(func() { a.opHeld(5, "logs", a.slotOf(inv, "logs"), inv) })
	h.idle(2)
	x, z := a.px, a.pz
	a.act(func() { a.clickTile(x-1, z-1, false) })
	h.idle(3)
	a.act(func() { a.clickObjU(x, z, "logs", "tinderbox", a.slotOf(inv, "tinderbox"), inv) })
	h.idle(30)
	h.logf("# player at %d,%d; the logs were at %d,%d", a.px, a.pz, x, z)
	h.idle(4)
}
