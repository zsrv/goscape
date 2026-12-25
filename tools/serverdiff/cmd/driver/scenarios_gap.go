package main

// Scenarios carried from the comparison at the 244 pin: the content's own
// interaction tests, the tick on which input tracking falls due while the
// player clicks an npc it already stands beside, and two players who arrive
// in view of each other. And the effects a line of chat can have, which are
// more since 289.

func init() {
	scenarios["itest"] = scenarioItest
	scenarios["trackskip"] = scenarioTrackSkip
	scenarios["newpair"] = scenarioNewPair
	scenarios["effects"] = scenarioEffects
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

// Input tracking on ticks whose op came with no route. The player stands
// beside the Weaponsmaster and clicks Attack on EVERY tick from tick 170 to
// tick 240: beside the npc the client finds no route, so each click is an
// OPNPC2 alone. The tracking window falls due some 200 ticks after the login
// (between 185 and 225), in the middle of the clicking.
//
// At this pin World.processClientsIn runs the input tracking BEFORE it reads
// the client's packets (World.ts:615), so nothing the player sends holds it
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

// Public chat with every effect and colour there is and with the first that
// are none (MessagePublicHandler: effect 0 to 5, colour 0 to 11), heard by a
// second player.
func scenarioEffects(h *harness) {
	h.idle(2)
	a := h.enter("A", "diffeffa")
	b := h.enter("B", "diffeffb")
	h.leaveTutorial(a, 22, 22)
	h.leaveTutorial(b, 23, 22)
	for effect := range 7 {
		a.say(0, effect, "effect "+itoa(effect))
		h.idle(2)
	}
	for colour := range 13 {
		a.say(colour, colour%6, "colour "+itoa(colour))
		h.idle(1)
	}
	a.say(255, 0, "no colour")
	h.idle(1)
	a.say(0, 255, "no effect")
	h.idle(3)
}
