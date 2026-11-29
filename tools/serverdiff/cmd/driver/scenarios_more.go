package main

import "github.com/zsrv/goscape/pkg/entity"

// Ten more scenarios of what a real client does, carried from audit4/rt-254
// "test(serverdiff): sixteen more scenarios, the path finder wasm keyed on
// both sides, a client that hangs up at LOGOUT" and fitted to this
// revision's content (component names, the bank without an insert mode).

func init() {
	scenarios["locs"] = scenarioLocs
	scenarios["items"] = scenarioItems
	scenarios["tabs"] = scenarioTabs
	scenarios["social"] = scenarioSocial
	scenarios["bankx"] = scenarioBankX
	scenarios["magic"] = scenarioMagic
	scenarios["ranged"] = scenarioRanged
	scenarios["wild"] = scenarioWild
	scenarios["tutorial"] = scenarioTutorial
	scenarios["useon"] = scenarioUseOn
}

// locName is a loc's display name.
func (h *harness) locName(l *entity.Loc) string {
	if t := h.clientMap().locTypes.Configs[l.Type()]; t != nil {
		return t.Name
	}
	return "?"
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
	h.logf("# door %s (%d) at %d,%d", h.locName(door), door.Type(), door.X, door.Z)
	a.act(func() { a.clickLoc(1, door) })
	h.idle(10)
	a.act(func() { a.clickLoc(1, door) }) // it is no longer there
	h.idle(4)
	h.cheatTick(a, "tele 0,50,50,7,10") // inside the castle, by the south-west staircase
	h.idle(2)
	up := a.locWithOp(1, "Climb-up")
	h.logf("# stairs %s (%d) at %d,%d", h.locName(up), up.Type(), up.X, up.Z)
	a.act(func() { a.clickLoc(1, up) })
	h.idle(14)
	h.logf("# on level %d at %d,%d", a.level, a.px, a.pz)
	mid := a.locWithOp(2, "Climb-up")
	a.act(func() { a.clickLoc(2, mid) })
	h.idle(6)
	h.logf("# on level %d at %d,%d", a.level, a.px, a.pz)
	top := a.locWithOp(1, "Climb-down")
	a.act(func() { a.clickLoc(1, top) })
	h.idle(6)
	h.logf("# on level %d at %d,%d", a.level, a.px, a.pz)
	mid = a.locWithOp(1, "Climb")
	a.act(func() { a.clickLoc(1, mid) }) // asks which way
	h.idle(4)
	a.act(func() { a.ifButton("multi2:com_1") }) // up
	h.idle(4)
	h.logf("# on level %d at %d,%d", a.level, a.px, a.pz)
	a.act(func() { a.clickLoc(1, top) })
	h.idle(5)
	a.act(func() { a.clickLoc(1, mid) })
	h.idle(4)
	a.act(func() { a.send("CLOSE_MODAL", nil) }) // the question is left unanswered
	h.idle(2)
	a.act(func() { a.clickLoc(3, mid) })
	h.idle(6)
	h.logf("# on level %d at %d,%d", a.level, a.px, a.pz)
	h.cheatTick(a, "tele 0,50,50,36,26") // outside the castle, by the trees
	h.idle(3)
	tree := a.locWithOp(1, "Chop down")
	h.logf("# tree %s (%d) at %d,%d", h.locName(tree), tree.Type(), tree.X, tree.Z)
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
	a.act(func() { a.invButtonD(inv, a.slotOf(inv, "tinderbox"), 20) }) // drag to an empty slot
	h.idle(2)
	a.act(func() { a.invButtonD(inv, a.slotOf(inv, "logs"), a.slotOf(inv, "bread")) }) // swap two
	h.idle(2)
	a.act(func() { a.invButton(1, "bronze_sword", a.slotOf("wornitems:wear", "bronze_sword"), "wornitems:wear") }) // Remove
	h.idle(3)
	a.act(func() { a.opHeld(4, "vial_water", a.slotOf(inv, "vial_water"), inv) }) // Empty
	h.idle(2)
	a.act(func() { a.clickTile(a.px-2, a.pz-2, false) })
	h.idle(4)
	a.act(func() {
		a.opHeldU("logs", a.slotOf(inv, "logs"), inv, "tinderbox", a.slotOf(inv, "tinderbox"), inv)
	})
	h.idle(30)
	a.act(func() {
		a.opHeldU("tinderbox", a.slotOf(inv, "tinderbox"), inv, "logs", a.slotOf(inv, "logs"), inv)
	})
	h.idle(30)
	a.act(func() { a.opHeldU("bread", a.slotOf(inv, "bread"), inv, "tinderbox", a.slotOf(inv, "tinderbox"), inv) }) // nothing interesting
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
	// the music player's mode buttons are music:com_203 / com_204 at this
	// pin and a track is music:com_<n> (music:auto / music:manual and named
	// tracks from 274 on)
	press("music:com_204", 2)
	press("music:com_2", 3)
	press("music:com_203", 2)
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

// The bank's count dialog (withdraw X, deposit X), notes, and drags inside
// the bank (this revision's bank has no insert mode).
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
	a.act(func() { a.invButtonD(main, a.slotOf(main, "coins"), a.slotOf(main, "bread")) }) // swap
	h.idle(2)
	a.act(func() { a.invButtonD(main, a.slotOf(main, "bread"), a.slotOf(main, "logs")) })
	h.idle(2)
	a.act(func() { a.invButtonD(side, 0, 5) })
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
	a.act(func() { a.castOnObj(x, z, "bread", "magic:telekinetic_grab") })
	h.idle(10)
	target := a.reachableNpcOfType("rat")
	a.act(func() { a.useOnNpc(target.nid, "bronze_axe", a.slotOf(inv, "bronze_axe"), inv) })
	h.idle(8)
	rat := a.reachableNpcOfType("rat")
	h.logf("# target rat nid %d at %d,%d", rat.nid, rat.x, rat.z)
	for tick := 0; tick < 150; tick++ {
		if _, ok := a.npc(rat.nid); !ok {
			h.logf("# rat gone from view")
			break
		}
		if tick%8 == 0 {
			a.act(func() { a.castOnNpc(rat.nid, "magic:wind_strike") })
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
	h.logf("# door %s (%d) at %d,%d", h.locName(door), door.Type(), door.X, door.Z)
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
	h.logf("# tree %s (%d) at %d,%d", h.locName(tree), tree.Type(), tree.X, tree.Z)
	a.act(func() { a.clickLoc(1, tree) })
	h.idle(20)
	clickFlash()
	h.idle(4)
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
	a.act(func() { a.useOnPlayer(b.pid, b.px, b.pz, "bread", a.slotOf(inv, "bread"), inv) })
	h.idle(5)
	a.act(func() { a.castOnPlayer(b.pid, b.px, b.pz, "magic:wind_strike") })
	h.idle(5)
	door := a.locWithOp(1, "Open")
	a.act(func() { a.useOnLoc(door, "bread", a.slotOf(inv, "bread"), inv) })
	h.idle(8)
	a.act(func() { a.opHeld(5, "logs", a.slotOf(inv, "logs"), inv) })
	h.idle(2)
	x, z := a.px, a.pz
	a.act(func() { a.clickTile(x-1, z-1, false) })
	h.idle(3)
	a.act(func() { a.useOnObj(x, z, "logs", "tinderbox", a.slotOf(inv, "tinderbox"), inv) })
	h.idle(30)
	h.logf("# player at %d,%d; the logs were at %d,%d", a.px, a.pz, x, z)
	h.idle(4)
}
