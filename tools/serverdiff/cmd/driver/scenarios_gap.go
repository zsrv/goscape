package main

// Scenarios for what a real client of this revision does routinely and the
// first seventeen scenarios never played: the anticheat packets attached to
// clicks, minimap clicks, a session long enough for an input-tracking cycle
// and a slow respawn, and the everyday clicks on items, locs, spells and the
// chat settings.

// swapInv keeps the driver's copy of an inventory in step with a drag: the
// client rearranges its own copy and the server sends nothing back.
func (s *session) swapInv(com string, from, to int) {
	inv := s.invs[s.h.names.id("interface", com)]
	for len(inv) <= max(from, to) {
		inv = append(inv, invSlot{obj: -1})
	}
	inv[from], inv[to] = inv[to], inv[from]
	s.invs[s.h.names.id("interface", com)] = inv
}

// The anticheat packets a real client attaches to clicks. A is the client of
// a player well into a session — every ANTICHEAT_OPLOGIC counter has reached
// its threshold, so each of the nine kinds of click carries its packet — and
// B is a fresh client, which still sends two of them at once: OPLOGIC3 with
// the first OPHELD1 on an obj whose id is 97 or more, and OPLOGIC6 with every
// OPLOC5 (realclient.go). Both also send the periodic
// ANTICHEAT_CYCLELOGIC1-6, as every real-client session does.
func scenarioAnticheat(h *harness) {
	h.idle(2)
	a := h.enterReal("A", "diffantia", 22, 22)
	b := h.enterReal("B", "diffantib", 24, 23)
	a.rc.age()
	for _, item := range []string{"bread 2", "amulet_of_glory_4 1", "coins 500"} {
		h.cheatTick(a, "give "+item)
	}
	h.cheatTick(b, "give bread 1")
	h.idle(1)
	const inv = "inventory:inv"
	// OPLOGIC3 + OPHELD1: Eat, the aged client and the fresh one
	a.act(func() { a.opHeld(1, "bread", a.slotOf(inv, "bread"), inv) })
	b.act(func() { b.opHeld(1, "bread", b.slotOf(inv, "bread"), inv) })
	h.idle(4)
	// OPLOGIC5 + OPHELD4: Rub the amulet (a choice menu), then walk away from it
	a.act(func() { a.opHeld(4, "amulet_of_glory_4", a.slotOf(inv, "amulet_of_glory_4"), inv) })
	h.idle(3)
	a.act(func() { a.clickTile(3223, 3223, false) })
	h.idle(3)
	// route + OPLOGIC8 + OPPLAYER2: Attack another player, outside the wilderness
	a.act(func() { a.clickPlayerAt(2, b.pid, b.px, b.pz) })
	h.idle(4)
	// route + OPLOGIC4 + OPNPC5 on an npc with no fifth option (the client
	// offers none here; the packet is still what an aged client would frame)
	a.act(func() { a.clickNpc(5, a.nearestNpc().nid) })
	h.idle(6)
	// OPLOGIC1 + route + OPLOC4 on the castle's door, which has no fourth option
	a.act(func() { a.clickLoc(4, 3217, 3218) })
	h.idle(8)
	// the bank: OPLOGIC7 + INV_BUTTON5 (Deposit X, then the amount), OPLOGIC9
	// + INV_BUTTON4 (Withdraw All)
	h.cheatTick(a, "~bank")
	h.idle(2)
	a.act(func() { a.invButton(5, "coins", a.slotOf("bank_side:inv", "coins"), "bank_side:inv") })
	h.idle(2)
	a.act(func() { a.resumeCount(120) })
	h.idle(2)
	a.act(func() { a.invButton(4, "coins", a.slotOf("bank_main:inv", "coins"), "bank_main:inv") })
	h.idle(2)
	a.act(func() { a.send("CLOSE_MODAL", nil) })
	h.idle(2)
	// route + OPLOGIC2 + OPNPC3: Trade with the general store's keeper
	h.cheatTick(a, "tele 0,50,50,14,46")
	h.idle(3)
	keeper := a.npcOfType("generalshopkeeper1")
	for tick := 0; tick < 40 && a.invs[h.names.id("interface", "shop_template:inv")] == nil; tick++ {
		if tick%10 == 0 {
			a.act(func() { a.clickNpc(3, keeper.nid) })
		}
		h.idle(1)
	}
	slot, obj := a.firstIn("shop_template:inv")
	a.act(func() { a.invButton(4, obj, slot, "shop_template:inv") }) // OPLOGIC9 + INV_BUTTON4: Buy 10
	h.idle(2)
	a.act(func() { a.send("CLOSE_MODAL", nil) })
	h.idle(2)
	// OPLOGIC6 + route + OPLOC5: "Lean against" the Duel Arena's wall — the
	// aged client, then the fresh one, which sends OPLOGIC6 all the same
	h.cheatTick(a, "tele 0,52,50,2,10")
	h.cheatTick(b, "tele 0,52,50,1,10")
	h.idle(3)
	a.act(func() { a.clickLoc(5, 3330, 3212) })
	b.act(func() { b.clickLoc(5, 3330, 3213) })
	h.idle(14)
}

// Minimap clicks, as the client sends them: MOVE_MINIMAPCLICK with the route
// and the 14-byte trailer. A route with turning points (out through the
// castle gate), a second click while still walking, running; a click with the
// bank open; a click on a tile the client cannot reach (it routes to the
// nearest one and says so in the trailer); a click on the player's own tile
// (the client sends nothing); and three clicks with the camera turned by a
// quarter, a half and three quarters.
func scenarioMinimap(h *harness) {
	h.idle(2)
	a := h.enterReal("A", "diffminimap", 22, 22)
	h.idle(4)
	click := func(x, z int, run bool) {
		a.act(func() {
			if !a.clickMinimap(x, z, run) {
				h.logf("# minimap click on %d,%d from %d,%d: the client finds no route and sends nothing", x, z, a.px, a.pz)
			}
		})
	}
	click(3235, 3219, false) // through the castle gate
	h.idle(5)
	click(3222, 3222, true) // back again, running, while still on the way out
	h.idle(10)
	h.cheatTick(a, "~bank")
	h.idle(2)
	click(3226, 3226, false) // with the bank open
	h.idle(8)
	click(3222, 3227, false) // a tile of the fountain: the nearest tile instead
	h.idle(8)
	click(a.px, a.pz, false) // the tile the player stands on
	h.idle(3)
	click(3229, 3222, false) // into the gatehouse room, whose door is closed
	h.idle(10)
	// with the camera turned: the same kind of click from another pixel
	for i, yaw := range []int{512, 1024, 1536} {
		to := [][2]int{{3222, 3222}, {3218, 3219}, {3224, 3224}}[i]
		a.act(func() { a.clickMinimapTurned(to[0], to[1], i == 1, yaw) })
		h.idle(7)
	}
}

// An npc with a LONG respawn, and a session long enough for the server's
// input tracking. The Weaponsmaster of the Phoenix Gang's hideout (respawnrate
// 700, where a rat's is 50) is killed and the scenario steps until the same
// npc is back. Over those 750 ticks the server enables input tracking twice
// (some 200 ticks after the login, for 150 ticks: InputTracking.ts). The
// first time the user is moving the mouse, so the client sends EVENT_TRACKING
// reports as its buffer fills and a last one on FINISH_TRACKING; the second
// time the user has gone away, the client has recorded nothing and sends
// nothing — and sends IDLE_TIMER instead, from 4500 cycles after the last
// input.
func scenarioRespawnLong(h *harness) {
	h.idle(2)
	a := h.enterReal("A", "diffrespawn", 22, 22)
	h.cheatTick(a, "setstat attack 99")
	h.cheatTick(a, "setstat defence 99") // the wait is long enough for a random event to attack
	h.cheatTick(a, "setstat strength 99")
	h.cheatTick(a, "setstat hitpoints 99")
	h.cheatTick(a, "tele 1,50,52,44,56")
	h.idle(3)
	a.rc.mouse = true
	target := a.npcOfType("weaponsmaster")
	h.logf("# target weaponsmaster nid %d at %d,%d; player at %d,%d level %d", target.nid, target.x, target.z, a.px, a.pz, a.level)
	dead := false
	for tick := 0; tick < 200 && !dead; tick++ {
		if _, ok := a.npc(target.nid); !ok {
			dead = true
			break
		}
		if tick%12 == 0 {
			a.act(func() { a.clickNpc(2, target.nid) })
		}
		h.idle(1)
	}
	if !dead {
		panic("the weaponsmaster was not killed in 200 ticks")
	}
	h.logf("# target gone from view at tick %d", h.tick)
	for tick := range 900 {
		if tick == 400 {
			a.rc.mouse = false
			h.logf("# the user stops moving the mouse")
		}
		if _, ok := a.npc(target.nid); ok {
			h.logf("# target nid %d back in view at tick %d", target.nid, h.tick)
			h.idle(40)
			return
		}
		h.idle(1)
	}
	panic("the weaponsmaster did not respawn in 900 ticks")
}

// Everyday clicks on items, next to a second player who watches: wield
// (OPHELD2) and take off (INV_BUTTON1 on the worn items), drag an item to
// another slot (INV_BUTTOND), eat (OPHELD1), use one item on another
// (OPHELDU, tinderbox on logs: a fire), use an item on a player (OPPLAYERU)
// and cast a spell on one (OPPLAYERT), use an item on an npc (OPNPCU) and on
// an obj on the ground (OPOBJU), and the other ground-obj options.
func scenarioItems(h *harness) {
	h.idle(2)
	a := h.enterReal("A", "diffitemsa", 22, 22)
	b := h.enterReal("B", "diffitemsb", 24, 23)
	for _, item := range []string{"bronze_sword 1", "bread 2", "tinderbox 1", "logs 2", "coins 25"} {
		h.cheatTick(a, "give "+item)
	}
	h.idle(1)
	const inv = "inventory:inv"
	a.act(func() { a.opHeld(2, "bronze_sword", a.slotOf(inv, "bronze_sword"), inv) }) // Wield
	h.idle(3)
	a.act(func() {
		from := a.slotOf(inv, "bread")
		a.invButtonD(inv, from, 20, 0)
		a.swapInv(inv, from, 20)
	})
	h.idle(2)
	a.act(func() { a.opHeld(1, "bread", a.slotOf(inv, "bread"), inv) }) // Eat, from the slot it was dragged to
	h.idle(4)
	a.act(func() { a.invButton(1, "bronze_sword", a.slotOf("wornitems:wear", "bronze_sword"), "wornitems:wear") }) // Remove
	h.idle(3)
	a.act(func() { a.useOnPlayer(b.pid, b.px, b.pz, "bread", a.slotOf(inv, "bread"), inv) })
	h.idle(4)
	a.act(func() { a.castOnPlayer(b.pid, b.px, b.pz, "magic:wind_strike") }) // OPPLAYERT, with no runes and outside the wilderness
	h.idle(4)
	a.act(func() { a.useOnNpc(a.nearestNpc().nid, "bread", a.slotOf(inv, "bread"), inv) })
	h.idle(8)
	// a held item on a held item: tinderbox on logs lights a fire under the
	// player, who steps off it
	a.act(func() {
		a.opHeldU("logs", a.slotOf(inv, "logs"), inv, "tinderbox", a.slotOf(inv, "tinderbox"), inv)
	})
	h.idle(14)
	// drop the other logs and use the tinderbox on them where they lie
	a.act(func() { a.opHeld(5, "logs", a.slotOf(inv, "logs"), inv) })
	h.idle(2)
	x, z := a.px, a.pz
	a.act(func() {
		a.send("OPOBJU", cat(p2(x), p2(z), p2(h.names.id("obj", "logs")), p2(h.names.id("obj", "tinderbox")), p2(a.slotOf(inv, "tinderbox")), p2(h.names.id("interface", inv))))
	})
	h.idle(14)
	// the remaining ground-obj options on dropped coins: OPOBJ1, 2, 4, 5 (none
	// has a script for coins), then Take
	a.act(func() { a.opHeld(5, "coins", a.slotOf(inv, "coins"), inv) })
	h.idle(2)
	x, z = a.px, a.pz
	for _, op := range []int{1, 2, 4, 5, 3} {
		a.act(func() { a.clickObj(op, x, z, "coins") })
		h.idle(2)
	}
	h.idle(4)
	_ = b
}

// Everyday clicks on locs: open a door (OPLOC1) and walk through it, climb a
// ladder to the floor above (OPLOC1) and back down (OPLOC3), fill a bucket at
// the fountain (OPLOCU), chop a tree (OPLOC1 — a skill loop with random
// rolls).
func scenarioLocs(h *harness) {
	h.idle(2)
	a := h.enterReal("A", "difflocs", 22, 22)
	h.cheatTick(a, "give bronze_axe 1")
	h.cheatTick(a, "give bucket_empty 1")
	h.idle(1)
	const inv = "inventory:inv"
	a.act(func() { a.useOnLoc(3221, 3226, "bucket_empty", a.slotOf(inv, "bucket_empty"), inv) }) // the courtyard's fountain
	h.idle(10)
	a.act(func() { a.clickLoc(1, 3226, 3223) }) // the gatehouse door: Open
	h.idle(10)
	a.act(func() { a.walk(3228, 3223, false) }) // through it (the client's map now has it open)
	h.idle(5)
	a.act(func() { a.clickLoc(1, 3229, 3224) }) // the ladder: Climb-up
	h.idle(6)
	h.logf("# after the ladder: %d,%d level %d", a.px, a.pz, a.level)
	a.act(func() { a.clickLoc(3, 3229, 3224) }) // the ladder on the floor above: Climb-down
	h.idle(6)
	h.logf("# back down: %d,%d level %d", a.px, a.pz, a.level)
	a.act(func() { a.walk(3225, 3223, false) }) // out again
	h.idle(5)
	a.act(func() { a.clickTile(3224, 3230, false) })
	h.idle(10)
	a.act(func() { a.clickLoc(1, 3225, 3232) }) // a tree: Chop down
	h.idle(40)
}

// Spells: a combat spell on an npc (OPNPCT), alchemy on a held item
// (OPHELDT), telekinetic grab on an obj on the ground (OPOBJT), and a
// teleport from the spellbook (IF_BUTTON) that rebuilds the scene.
func scenarioMagic(h *harness) {
	h.idle(2)
	a := h.enterReal("A", "diffmagic", 22, 22)
	for _, item := range []string{"airrune 100", "mindrune 100", "firerune 100", "naturerune 20", "lawrune 20", "bronze_sword 1", "bread 1"} {
		h.cheatTick(a, "give "+item)
	}
	h.cheatTick(a, "setstat magic 60")
	h.idle(1)
	const inv = "inventory:inv"
	a.act(func() { a.opHeldT("bronze_sword", a.slotOf(inv, "bronze_sword"), inv, "magic:lowlvl_alchemy") })
	h.idle(6)
	a.act(func() { a.opHeld(5, "bread", a.slotOf(inv, "bread"), inv) }) // drop it …
	h.idle(2)
	x, z := a.px, a.pz
	a.act(func() { a.clickTile(x+3, z, false) })
	h.idle(5)
	a.act(func() { a.castOnObj(x, z, "bread", "magic:telekinetic_grab") }) // … and grab it from three tiles away
	h.idle(8)
	rat := a.reachableNpcOfType("rat")
	h.logf("# target rat nid %d at %d,%d; player at %d,%d", rat.nid, rat.x, rat.z, a.px, a.pz)
	for tick := range 60 {
		if _, ok := a.npc(rat.nid); !ok {
			break
		}
		if tick%8 == 0 {
			a.act(func() { a.castOnNpc(rat.nid, "magic:wind_strike") })
		}
		h.idle(1)
	}
	h.idle(4)
	a.act(func() { a.ifButton("magic:varrock_teleport") })
	h.idle(12)
	h.logf("# after the teleport: %d,%d", a.px, a.pz)
	a.act(func() { a.clickTile(a.px+2, a.pz+1, false) })
	h.idle(6)
}

// The chat and social settings, two players: CHAT_SETMODE in several
// combinations with public and private messages sent under each, friend and
// ignore lists (add, delete), REPORT_ABUSE, the side panel's buttons (run,
// auto-retaliate, an emote the other player sees, a prayer), and the bank's
// insert-mode drag.
func scenarioSocial(h *harness) {
	h.idle(2)
	a := h.enterReal("A", "diffsociala", 22, 22)
	b := h.enterReal("B", "diffsocialb", 24, 23)
	settle := func() {
		h.idle(1)
		h.waitShort()
		h.idle(1)
	}
	a.act(func() { a.friendAdd("diffsocialb") })
	settle()
	b.act(func() { b.friendAdd("diffsociala") })
	settle()
	a.act(func() { a.chatSetMode(0, 2, 0) }) // private off: B sees A go offline
	settle()
	b.act(func() { b.pm("diffsociala", "are you there") })
	settle()
	a.act(func() { a.chatSetMode(1, 1, 1) }) // public friends, private friends, trade friends
	settle()
	b.act(func() { b.pm("diffsociala", "and now") })
	settle()
	b.act(func() { b.say(0, 0, "public chat to a friends-only client") })
	h.idle(2)
	a.act(func() { a.chatSetMode(2, 0, 2) }) // public off, private on, trade off
	settle()
	b.act(func() { b.clickPlayerAt(4, a.pid, a.px, a.pz) }) // a trade request to a player with trade off
	h.idle(3)
	a.act(func() { a.chatSetMode(0, 0, 0) })
	settle()
	a.act(func() { a.friendDel("diffsocialb") })
	settle()
	a.act(func() { a.ignoreAdd("diffsocialb") })
	settle()
	b.act(func() { b.pm("diffsociala", "to someone ignoring me") })
	settle()
	a.act(func() { a.ignoreDel("diffsocialb") })
	settle()
	a.act(func() { a.reportAbuse("diffsocialb", 4, false) })
	settle()
	// the controls panel and an emote
	for _, com := range []string{"controls:com_3", "controls:com_2", "controls:com_5", "controls:com_4", "controls:com_15", "prayer:prayer_thickskin"} {
		a.act(func() { a.ifButton(com) })
		h.idle(3)
	}
	a.act(func() { a.send("TUT_CLICKSIDE", []byte{3}) })
	h.idle(2)
	// the bank, rearranged by dragging in insert mode
	for _, item := range []string{"bread 1", "logs 1", "coins 30"} {
		h.cheatTick(a, "give "+item)
	}
	h.cheatTick(a, "~bank")
	h.idle(2)
	for _, obj := range []string{"bread", "logs", "coins"} {
		a.act(func() { a.invButton(1, obj, a.slotOf("bank_side:inv", obj), "bank_side:inv") })
		h.idle(2)
	}
	a.act(func() { a.invButtonD("bank_main:inv", 2, 0, 1) }) // insert the third item before the first
	h.idle(2)
	a.act(func() { a.invButtonD("bank_main:inv", 0, 1, 0) }) // swap
	h.idle(2)
	a.act(func() { a.send("CLOSE_MODAL", nil) })
	h.idle(4)
	// a report with a reason the client cannot send: an automated ban of the
	// REPORTER, who is logged out there and then (ReportAbuseHandler.ts)
	b.act(func() { b.reportAbuse("diffsociala", 99, true) })
	h.idle(2)
	h.waitShort()
	h.idle(4)
}

// Debugprocs with a parameter of type stat that names no stat (and with one
// that does, and with none at all). Engine-TS looks the name up in a Map and
// gets `undefined`, which the ScriptState constructor files with the STRING
// locals: the script has no int for the parameter and its other ints move
// down a place. `::~stat_drain bogus 2 10` drains stat 2 by 10; `::~minstat
// bogus` takes attack, stat 0, to nothing; `::~addxp bogus 500` has a stat
// of 500 and no amount.
func scenarioDebugproc(h *harness) {
	h.idle(2)
	a := h.enter("A", "diffdbgproc")
	h.leaveTutorial(a, 22, 22)
	for _, cheat := range []string{
		"~stat_drain bogus 2 10", "~stat_drain strength 2 10", "~minstat bogus", "~minstat", "~minstat defence",
		"~addxp bogus 500", "~addxp attack 500", "~addxp", "~stat_boost bogus 4 0", "~stat_boost bogus", "~stat_boost  4 3",
	} {
		a.cheat(cheat)
		h.idle(3)
	}
	h.idle(2)
}

// An npc's regeneration, across its 101st and 201st turns. A new npc regains
// a level on its first turn and then every regenrate turns (Npc.processRegen;
// 100 for the Weaponsmaster) — turns 1, 101, 201 of a static npc, which is as
// old as the world. A player with level-1 attack and strength and 99 defence
// and hitpoints fights the Weaponsmaster from about tick 20 to tick 230: each
// hit's NPC_INFO carries the npc's current hitpoints, so a regeneration that
// came a turn early or late would show as a byte in the hit that straddles it.
func scenarioRegen(h *harness) {
	h.idle(2)
	a := h.enterReal("A", "diffregen", 22, 22)
	h.cheatTick(a, "setstat defence 99")
	h.cheatTick(a, "setstat hitpoints 99")
	h.cheatTick(a, "tele 1,50,52,44,56")
	h.idle(3)
	target := a.npcOfType("weaponsmaster")
	h.logf("# target weaponsmaster nid %d at %d,%d", target.nid, target.x, target.z)
	for tick := 0; h.tick < 235; tick++ {
		if _, ok := a.npc(target.nid); !ok {
			h.logf("# target gone from view at tick %d", h.tick)
			break
		}
		if tick%12 == 0 {
			a.act(func() { a.clickNpc(2, target.nid) })
		}
		h.idle(1)
	}
	h.idle(6)
}

// spawnRatHere types ::npcadd rat and returns the nid of the rat that appears
// on the player's own tile.
func (h *harness) spawnRatHere(s *session) int {
	before := map[int]bool{}
	for _, n := range s.npcs {
		before[n.nid] = true
	}
	s.cheat("npcadd rat")
	h.idle(1)
	for _, n := range s.npcs {
		// on the player's tile, or one step off it by now (an npc wanders)
		if !before[n.nid] && n.typ == h.names.id("npc", "rat") && max(abs(n.x-s.px), abs(n.z-s.pz)) <= 1 {
			return n.nid
		}
	}
	panic("the rat added by ::npcadd did not come into view")
}

// `fight` WITHOUT the step off the rat's tile: six rats in turn are spawned
// on the player's tile and attacked from it. A player standing on its target
// steps off in a random cardinal direction, and so does the rat when it turns
// on a player standing on it. At this pin the path finder is TypeScript and
// the choice is a Math.random draw like any other; both servers must step the
// same way every time.
func scenarioOnTile(h *harness) {
	h.idle(2)
	a := h.enter("A", "diffontile")
	h.leaveTutorial(a, 22, 22)
	a.cheat("setstat attack 60")
	h.idle(1)
	a.cheat("setstat strength 60")
	h.idle(1)
	for round := range 6 {
		rat := h.spawnRatHere(a)
		h.logf("# round %d: rat nid %d on the player's tile %d,%d", round, rat, a.px, a.pz)
		a.opNpc(2, rat)
		h.idle(30)
	}
	h.idle(10)
}

// Input tracking on ticks whose op came with no route. The player stands
// beside the Weaponsmaster and clicks Attack on EVERY tick from tick 170 to
// tick 240: beside the npc the client finds no route, so each click is an
// OPNPC2 alone. A tracking window falls due some 200 ticks after the login
// (between 185 and 225), in the middle of the clicking.
//
// At this pin World.processClientsIn runs the input tracking BEFORE it reads
// the client's packets (World.ts:624), so nothing the player sends holds it
// back and ENABLE_TRACKING goes out on the tick it is due. (At the 225 and
// 244 pins the tracking comes after the decode, behind two `continue`s — an
// op with no route, a delayed player — and waits for the clicking to stop.)
func scenarioTrackSkip(h *harness) {
	h.idle(2)
	a := h.enterReal("A", "difftrskip", 22, 22)
	h.cheatTick(a, "setstat defence 99")
	h.cheatTick(a, "setstat hitpoints 99")
	h.cheatTick(a, "tele 1,50,52,44,56")
	h.idle(3)
	target := a.npcOfType("weaponsmaster")
	for h.tick < 250 {
		if _, ok := a.npc(target.nid); !ok {
			panic("the weaponsmaster died before the tracking window")
		}
		if h.tick < 170 && h.tick%12 == 0 || h.tick >= 170 && h.tick < 240 {
			a.act(func() { a.clickNpc(2, target.nid) })
		}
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
	for tick := range 150 {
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

// The content's own interaction tests: `::~itele` and then `::~itest 1` to
// `::~itest 36` ([debugproc,itest], scripts/_test/scripts/cheats/
// cheat_interactions.rs2), each left to run for 24 ticks. Every test sets a
// scene with npcs, locs and objs and makes the player act on it with p_opnpc /
// p_oploc / p_opobj; several go on after a world_delay, or change the npc's
// mode or type under the player. The script is started by a cheat — without
// protected access — takes it with p_finduid, loses it at each world_delay
// and asks for it again.
func scenarioItest(h *harness) {
	h.idle(2)
	a := h.enter("A", "diffitest")
	h.leaveTutorial(a, 22, 22)
	a.cheat("~itele")
	h.idle(3)
	for test := 1; test <= 36; test++ {
		h.logf("# itest %d", test)
		a.cheat("~itest " + itoa(test))
		h.idle(24)
	}
	h.idle(12)
}

// Two new accounts arrive on the tile a new account starts on, one after the
// other, and stay in the tutorial: what each is sent of the other from the
// tick the second arrives, with nothing but the [login] script having run
// for either. Then one walks round the other.
//
// This is also the scenario for a world WITHOUT scripts (README, "A world
// without scripts"), where it is expected to differ: DEVIATION RSBUF-D1.
func scenarioNewPair(h *harness) {
	h.idle(2)
	a := h.enter("A", "diffpaira")
	h.idle(2)
	b := h.enter("B", "diffpairb")
	h.idle(4)
	b.walkPath(false, [2]int{b.px + 2, b.pz}, [2]int{b.px + 2, b.pz + 2}, [2]int{b.px, b.pz + 2}, [2]int{b.px, b.pz})
	h.idle(10)
	a.say(0, 0, "hello")
	h.idle(3)
}
