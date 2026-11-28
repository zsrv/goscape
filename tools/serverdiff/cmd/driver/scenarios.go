package main

var scenarios = map[string]func(h *harness){
	"login-new":      scenarioLoginNew,
	"relog":          scenarioRelog,
	"walk":           scenarioWalk,
	"drop":           scenarioDrop,
	"drop-relog":     scenarioDropRelog,
	"linger":         scenarioLinger,
	"linger-overlap": scenarioLingerOverlap,
	"interface":      scenarioInterface,
	"fight":          scenarioFight,
	"chat":           scenarioChat,
	"combat":         scenarioCombat,
	"shop":           scenarioShop,
	"client":         scenarioClient,
	"limits":         scenarioLimits,
	"trade":          scenarioTrade,
	"follow":         scenarioFollow,
	"death":          scenarioDeath,
	"ontile":         scenarioOnTile,
}

// idle runs n ticks. Before each, every in-game connection sends what its
// client would have sent in the 30 client cycles since the last tick: for a
// plain session a single NO_TIMEOUT; for a realClient session the modelled
// background traffic, with any action queued by act() in its place.
func (h *harness) idle(n int) {
	for range n {
		for _, s := range h.sessions {
			if !s.inGame() {
				continue
			}
			if !s.rc.on {
				s.send("NO_TIMEOUT", nil)
				continue
			}
			if fn := s.pendingAct; fn != nil {
				s.pendingAct = nil
				s.clientTickWith(fn)
				continue
			}
			s.clientTick()
		}
		h.step()
	}
}

func (s *session) inGame() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.stage == 1 && !s.dead && !s.closed
}

// enter connects, logs in and runs the login tick (plus the off-tick friend
// server answer).
func (h *harness) enter(conn, user string) *session {
	s := h.connect(conn)
	s.user = user
	h.loginTick(s, false)
	return s
}

// loginTick sends the login block, waits for the login service, runs the tick
// that admits the player and collects the friend server's answer.
func (h *harness) loginTick(s *session, reconnect bool) {
	s.login(s.user, "password1", reconnect)
	h.wait()
	h.idle(1)
	h.waitShort()
}

// relog logs the session out with the logout button and back in.
func (h *harness) relog(s *session) {
	h.logout(s)
	s.reopen()
	h.loginTick(s, false)
}

// leaveTutorial takes a freshly created account off tutorial island: accept
// the character design, mark the tutorial complete, teleport to Lumbridge —
// then log out and in again, because the side tabs (and with them the
// inventory transmit) are only set up by the login script once the tutorial
// is complete.
func (h *harness) leaveTutorial(s *session, lx, lz int) {
	s.design()
	h.idle(1)
	s.cheat("setvar tutorial 1000")
	h.idle(1)
	s.cheat("tele 0,50,50," + itoa(lx) + "," + itoa(lz))
	h.idle(2)
	h.relog(s)
	h.idle(2)
}

func itoa(v int) string {
	if v == 0 {
		return "0"
	}
	neg := v < 0
	if neg {
		v = -v
	}
	var b []byte
	for v > 0 {
		b = append([]byte{byte('0' + v%10)}, b...)
		v /= 10
	}
	if neg {
		b = append([]byte{'-'}, b...)
	}
	return string(b)
}

// logout presses the logout button and runs the ticks that remove the player
// and hand the save to the login service.
func (h *harness) logout(s *session) {
	s.ifButton("logout:try_logout")
	h.idle(2)
	h.waitShort()
	h.idle(1)
}

// A brand-new account logs in and stands still.
func scenarioLoginNew(h *harness) {
	h.idle(2)
	h.enter("A", "diffnewa")
	h.idle(8)
}

// An account is created, leaves the tutorial, gets some items, logs out and
// logs in again: the login burst of an EXISTING account.
func scenarioRelog(h *harness) {
	h.idle(2)
	a := h.enter("A", "diffrelog")
	h.leaveTutorial(a, 22, 22)
	a.cheat("give coins 1234")
	h.idle(1)
	a.cheat("give bronze_axe 1")
	h.idle(2)
	h.relog(a)
	h.idle(6)
}

// Walking and running across zone (8-tile) and mapsquare (64-tile)
// boundaries from Lumbridge (3222,3222): east along the road past x=3264
// (mapsquare 50 -> 51), which also forces a REBUILD_NORMAL, then back running.
func scenarioWalk(h *harness) {
	h.idle(2)
	a := h.enter("A", "diffwalk")
	h.leaveTutorial(a, 22, 22)
	a.walk(3232, 3222, false)
	h.idle(12)
	a.walk(3235, 3228, false)
	h.idle(8)
	a.walk(3259, 3228, false)
	h.idle(26)
	a.walk(3270, 3228, false) // crosses x=3264
	h.idle(14)
	a.walk(3290, 3232, true) // running, energy drains
	h.idle(14)
	a.walk(3236, 3226, true) // back west across the mapsquare boundary
	h.idle(32)
}

// A drops an item next to B; B must not see it until it becomes public
// (100 ticks later), A picks nothing up; then A drops a second item and
// picks it up again.
func scenarioDrop(h *harness) {
	h.idle(2)
	a := h.enter("A", "diffdropa")
	b := h.enter("B", "diffdropb")
	h.leaveTutorial(a, 22, 22)
	h.leaveTutorial(b, 23, 22)
	a.cheat("give bronze_axe 1")
	h.idle(1)
	a.cheat("give logs 1")
	h.idle(2)
	a.opHeld(5, "bronze_axe", 0, "inventory:inv") // drop
	h.idle(4)
	a.opHeld(5, "logs", 1, "inventory:inv")
	h.idle(3)
	a.opObj(3, 3222, 3222, "logs") // take the logs back
	h.idle(4)
	h.idle(100) // the axe becomes public for B
	b.opObj(3, 3222, 3222, "bronze_axe")
	h.idle(6)
}

// A drops an item, logs out and back in: the private drop must still be
// shown to A (and only to A).
func scenarioDropRelog(h *harness) {
	h.idle(2)
	a := h.enter("A", "diffdra")
	b := h.enter("B", "diffdrb")
	h.leaveTutorial(a, 22, 22)
	h.leaveTutorial(b, 23, 22)
	a.cheat("give bronze_axe 1")
	h.idle(2)
	a.opHeld(5, "bronze_axe", 0, "inventory:inv")
	h.idle(4)
	h.relog(a)
	h.idle(5)
	a.opObj(3, 3222, 3222, "bronze_axe")
	h.idle(5)
	_ = b
}

// A closes its socket without logging out. While the player lingers in the
// world: a plain login is refused, a reconnect (op 18) resumes the session.
// Then the socket is closed again and left closed past the 50-tick
// no-connection limit, until the server logs the player out; a plain login
// then succeeds. B stands next to A throughout and watches.
func scenarioLinger(h *harness) {
	h.idle(2)
	a := h.enter("A", "difflinga")
	b := h.enter("B", "difflingb")
	h.leaveTutorial(a, 22, 22)
	h.leaveTutorial(b, 23, 22)
	a.walk(3225, 3224, false)
	h.idle(2)
	a.drop() // mid-walk
	h.idle(6)
	a.reopen()
	h.loginTick(a, false) // plain login while lingering
	h.idle(2)
	a.reopen()
	h.loginTick(a, true) // reconnect
	h.idle(4)
	a.walk(3222, 3222, false)
	h.idle(5)
	a.drop()
	h.idle(60) // past TIMEOUT_NO_CONNECTION (50 ticks)
	h.waitShort()
	h.idle(2)
	a.reopen()
	h.loginTick(a, true) // reconnect, 62 ticks after the socket closed
	h.idle(3)
	a.drop()
	h.idle(110) // past TIMEOUT_NO_RESPONSE (100 ticks)
	h.waitShort()
	h.idle(2)
	a.reopen()
	h.loginTick(a, true) // reconnect once the player is gone
	h.idle(3)
	a.reopen()
	h.loginTick(a, false)
	h.idle(4)
	_ = b
}

// A reconnects while its OLD socket is still open (the client noticed the
// stall before the server did), then the old socket closes.
func scenarioLingerOverlap(h *harness) {
	h.idle(2)
	a := h.enter("A", "difflovera")
	b := h.enter("B", "diffloverb")
	h.leaveTutorial(a, 22, 22)
	h.leaveTutorial(b, 23, 22)
	old := a.reopenKeepingOld()
	h.loginTick(a, true)
	h.idle(4)
	a.walk(3225, 3224, false)
	h.idle(4)
	_ = old.Close() // the superseded socket finally goes away
	h.logf("A> OLD-SOCKET-CLOSED")
	h.waitShort()
	h.idle(3)
	a.walk(3222, 3222, false)
	h.idle(8)
	b.say(0, 0, "can A still hear this")
	h.idle(60)
}

// The bank (main + side interface, inventory transmits, a deposit, a
// withdrawal, closing it) and a conversation with an npc (chat interface,
// continue buttons).
func scenarioInterface(h *harness) {
	h.idle(2)
	a := h.enter("A", "diffiface")
	h.leaveTutorial(a, 22, 22)
	a.cheat("give coins 500")
	h.idle(1)
	a.cheat("give bronze_axe 1")
	h.idle(1)
	a.cheat("~bank")
	h.idle(3)
	a.invButton(1, "coins", 0, "bank_side:inv") // deposit 1
	h.idle(2)
	a.invButton(2, "coins", 0, "bank_side:inv") // deposit 5
	h.idle(2)
	a.invButton(1, "bronze_axe", 1, "bank_side:inv")
	h.idle(2)
	a.invButton(1, "coins", 0, "bank_main:inv") // withdraw 1
	h.idle(2)
	a.send("CLOSE_MODAL", nil)
	h.idle(3)
	// talk to Hans, who wanders the castle courtyard the player stands in
	h.approach(a, a.npcOfType("hans").nid, 1, 30)
	for range 6 {
		a.send("RESUME_PAUSEBUTTON", p2(0))
		h.idle(2)
	}
	h.idle(4)
}

// A fight to the death with a rat spawned on the player's own tile
// (::npcadd), then the drop; and, around it, whatever the static npcs in
// view do.
func scenarioFight(h *harness) {
	h.idle(2)
	a := h.enter("A", "difffight")
	h.leaveTutorial(a, 22, 22)
	a.cheat("setstat attack 60")
	h.idle(1)
	a.cheat("setstat strength 60")
	h.idle(1)
	before := map[int]bool{}
	for _, n := range a.npcs {
		before[n.nid] = true
	}
	a.cheat("npcadd rat")
	h.idle(2)
	rat := -1
	for _, n := range a.npcs {
		if !before[n.nid] && n.typ == h.names.id("npc", "rat") && n.x == a.px && n.z == a.pz {
			rat = n.nid
		}
	}
	if rat < 0 {
		panic("the rat added by ::npcadd did not come into view")
	}
	// Step off the rat's tile before attacking it: this scenario is the
	// fight from a neighbouring tile. Attacked from the same tile the player
	// first takes one step in a random cardinal direction
	// (PathingEntity.ts:464-465 @e1dea19f, findNaivePath) — that is `ontile`.
	a.walk(a.px+1, a.pz, false)
	h.idle(2)
	a.opNpc(2, rat)
	h.idle(60)
	a.opObj(3, a.px, a.pz, "bones") // wherever it died; a miss is fine
	h.idle(20)
}

// approach walks s to the tile west of npc nid — re-aiming each tick, since
// the npc wanders — and, once within two tiles, sends OPNPC<op>; then runs
// what is left of the tick budget. Both servers must agree tick for tick for
// the two runs to send the same packets.
func (h *harness) approach(s *session, nid, op, ticks int) {
	sent := false
	lastX, lastZ := -1, -1
	for range ticks {
		n, ok := s.npc(nid)
		if ok && !sent {
			if max(abs(n.x-s.px), abs(n.z-s.pz)) <= 2 {
				s.opNpc(op, nid)
				sent = true
			} else if n.x != lastX || n.z != lastZ {
				s.walk(n.x-1, n.z, false)
				lastX, lastZ = n.x, n.z
			}
		}
		h.idle(1)
	}
}

// Two players next to each other: public chat, one walks around the other,
// friend list and private messages in both directions, an ignore.
func scenarioChat(h *harness) {
	h.idle(2)
	a := h.enter("A", "diffchata")
	b := h.enter("B", "diffchatb")
	h.leaveTutorial(a, 22, 22)
	h.leaveTutorial(b, 23, 22)
	a.say(0, 0, "Hello there, this is a test.")
	h.idle(2)
	b.say(3, 2, "and a reply with colour and effect")
	h.idle(2)
	a.walkPath(false, [2]int{3224, 3220}, [2]int{3224, 3224}, [2]int{3220, 3224})
	h.idle(14)
	a.friendAdd("diffchatb")
	h.idle(1)
	h.waitShort()
	h.idle(1)
	b.friendAdd("diffchata")
	h.idle(1)
	h.waitShort()
	h.idle(1)
	a.pm("diffchatb", "a private message")
	h.idle(1)
	h.waitShort()
	h.idle(1)
	b.pm("diffchata", "and the answer")
	h.idle(1)
	h.waitShort()
	h.idle(1)
	b.ignoreAdd("diffchata")
	h.idle(1)
	h.waitShort()
	h.idle(1)
	a.pm("diffchatb", "can you still hear me")
	h.idle(1)
	h.waitShort()
	h.idle(2)
	a.say(0, 0, "ignored players are filtered by the client")
	h.idle(3)
}

// enterReal is enter + leaveTutorial for a session that then behaves like a
// real client (realclient.go): background traffic every tick, routes with
// every click.
func (h *harness) enterReal(conn, user string, lx, lz int) *session {
	s := h.enter(conn, user)
	h.leaveTutorial(s, lx, lz)
	s.rc.on = true
	return s
}

// cheatTick types one ::command and runs the tick that executes it.
func (h *harness) cheatTick(s *session, text string) {
	s.cheat(text)
	h.idle(1)
}

// Combat with a STATIC npc, reached the way a client reaches it: the attack
// click sends MOVE_OPCLICK with the client's route and then OPNPC2. The rat
// is fought to its death, its drop is picked up, and the scenario waits for
// the rat to respawn. A rat has no drop of its own (content: scripts/drop
// tables/scripts/rat.rs2, "No default drop"); with Witch's Potion started it
// drops a rat's tail, so the scenario starts the quest to have a drop to take.
func scenarioCombat(h *harness) {
	h.idle(2)
	a := h.enterReal("A", "diffcombat", 22, 22)
	h.cheatTick(a, "setstat attack 60")
	h.cheatTick(a, "setstat strength 60")
	h.cheatTick(a, "setvar hetty 1") // ^hetty_started
	// The nearest rat to the Lumbridge spawn lives in the gatehouse room east
	// of the courtyard, behind a closed door: neither server lets the player
	// reach it ("I can't reach that!"). Take the nearest rat the client's own
	// route finder reaches, as a player would.
	rat := a.reachableNpcOfType("rat")
	h.logf("# target rat nid %d at %d,%d; player at %d,%d", rat.nid, rat.x, rat.z, a.px, a.pz)
	dead := false
	var diedAt [2]int
	for tick := 0; tick < 200 && !dead; tick++ {
		n, ok := a.npc(rat.nid)
		if !ok {
			dead = true
			break
		}
		diedAt = [2]int{n.x, n.z}
		if tick%12 == 0 {
			a.act(func() { a.clickNpc(2, rat.nid) })
		}
		h.idle(1)
	}
	if !dead {
		panic("the rat was not killed in 200 ticks")
	}
	h.logf("# target gone from view; last seen at %d,%d", diedAt[0], diedAt[1])
	h.idle(2)
	a.act(func() { a.clickObj(3, diedAt[0], diedAt[1], "rats_tail") })
	h.idle(8)
	// slotOf panics when the tail is not there: the take is part of the scenario
	h.logf("# rats_tail taken: inventory slot %d", a.slotOf("inventory:inv", "rats_tail"))
	// respawn: the same nid comes back into view
	for tick := 0; tick < 300; tick++ {
		if _, ok := a.npc(rat.nid); ok {
			h.logf("# target nid %d back in view", rat.nid)
			h.idle(6)
			return
		}
		h.idle(1)
	}
	panic("the target did not respawn in 300 ticks")
}

// The Lumbridge general store: trade with the shopkeeper (route + OPNPC3),
// ask the value of an item, buy one, buy five, sell one back, sell an axe,
// close the shop.
func scenarioShop(h *harness) {
	h.idle(2)
	a := h.enterReal("A", "diffshop", 22, 22)
	h.cheatTick(a, "give coins 2000")
	h.cheatTick(a, "give bronze_axe 1")
	h.cheatTick(a, "tele 0,50,50,14,46") // by the store's door
	h.idle(3)
	keeper := a.npcOfType("generalshopkeeper1")
	for tick := 0; tick < 60 && a.invs[h.names.id("interface", "shop_template:inv")] == nil; tick++ {
		if tick%10 == 0 {
			a.act(func() { a.clickNpc(3, keeper.nid) })
		}
		h.idle(1)
	}
	slot, obj := a.firstIn("shop_template:inv")
	h.logf("# shop open; first stock slot %d holds %s", slot, obj)
	a.act(func() { a.invButton(1, obj, slot, "shop_template:inv") }) // value
	h.idle(2)
	a.act(func() { a.invButton(2, obj, slot, "shop_template:inv") }) // buy 1
	h.idle(2)
	a.act(func() { a.invButton(3, obj, slot, "shop_template:inv") }) // buy 5
	h.idle(2)
	a.act(func() { a.invButton(2, obj, a.slotOf("shop_template_side:inv", obj), "shop_template_side:inv") }) // sell 1
	h.idle(2)
	a.act(func() {
		a.invButton(1, "bronze_axe", a.slotOf("shop_template_side:inv", "bronze_axe"), "shop_template_side:inv")
	}) // value
	h.idle(2)
	a.act(func() {
		a.invButton(2, "bronze_axe", a.slotOf("shop_template_side:inv", "bronze_axe"), "shop_template_side:inv")
	}) // sell
	h.idle(2)
	a.act(func() { a.send("CLOSE_MODAL", nil) })
	h.idle(4)
	h.idle(110) // the stock drifts back towards its default (INV_STOCKRATE)
}

// A session that looks like a real client for a while: ground clicks with
// routes (out of the castle courtyard and back, walking and running), the
// camera turned with the arrow keys, mouse movement, focus, the anticheat
// cycle packet, keep-alives only when nothing else was sent, and
// MAP_BUILD_COMPLETE after each scene rebuild.
func scenarioClient(h *harness) {
	h.idle(2)
	a := h.enterReal("A", "diffclient", 22, 22)
	h.idle(6)
	a.act(func() { a.clickTile(3235, 3219, false) }) // through the castle gate
	h.idle(4)
	a.holdCamera(90)
	h.idle(16)
	a.act(func() { a.clickTile(3260, 3228, true) }) // east along the road, running
	h.idle(20)
	a.act(func() { a.clickTile(3275, 3232, false) }) // over the mapsquare line
	h.idle(24)
	a.holdCamera(45)
	a.act(func() { a.clickTile(3222, 3222, true) }) // all the way back
	h.idle(60)
}

// More packets in one tick than the server decodes in one tick. Engine-TS
// stops decoding a connection's input for the tick once it has handled 5
// user events, 20 client events or 2 restricted events
// (NetworkPlayer.decodeIn, ClientGameProtCategory) and carries on next tick.
// ::getcoord answers with a game message, so the tick each one is handled on
// is visible in the transcript.
func scenarioLimits(h *harness) {
	h.idle(2)
	a := h.enter("A", "difflimits")
	h.leaveTutorial(a, 22, 22)
	burst := func(what string, n int, name string, payload []byte, after int) {
		h.logf("# burst: %d x %s, then %d x ::getcoord", n, what, after)
		for range n {
			a.send(name, payload)
		}
		for range after {
			a.cheat("getcoord")
		}
		h.idle(5)
	}
	burst("::getcoord (user event, handled)", 7, "CLIENT_CHEAT", append([]byte("getcoord"), 10), 0)
	burst("::nosuchcheat (user event, handler refuses)", 6, "CLIENT_CHEAT", append([]byte("nosuchcheat"), 10), 3)
	burst("IF_BUTTON on a component that is not open (refused)", 6, "IF_BUTTON", p2(h.names.id("interface", "bank_main:inv")), 3)
	// REVISION-SPECIFIC: the packet table of e1dea19f. IDLE_TIMER is its one
	// CLIENT_EVENT packet with a decoder (the handler does nothing on a debug
	// world), EVENT_TRACKING and REBUILD_GETMAPS its two RESTRICTED_EVENT
	// packets (limit 2 a tick), and NO_TIMEOUT / EVENT_CAMERA_POSITION /
	// ANTICHEAT_* have no decoder at all.
	burst("IDLE_TIMER (client event)", 24, "IDLE_TIMER", nil, 2)
	burst("EVENT_TRACKING (restricted event)", 5, "EVENT_TRACKING", []byte{1}, 2)
	burst("REBUILD_GETMAPS (restricted event)", 5, "REBUILD_GETMAPS", []byte{0, 50, 50}, 2)
	burst("EVENT_CAMERA_POSITION (no decoder)", 24, "EVENT_CAMERA_POSITION", cat(p2(128), p2(0), []byte{0, 0}), 2)
	burst("NO_TIMEOUT", 24, "NO_TIMEOUT", nil, 2)
	burst("ANTICHEAT_CYCLELOGIC5", 24, "ANTICHEAT_CYCLELOGIC5", nil, 2)
	burst("ANTICHEAT_CYCLELOGIC3", 24, "ANTICHEAT_CYCLELOGIC3", []byte{0x4c, 0x2b, 0x2c}, 2)
	burst("MOVE_GAMECLICK (user event)", 4, "MOVE_GAMECLICK", cat([]byte{0}, p2(3224), p2(3222)), 3)
	burst("CLOSE_MODAL", 8, "CLOSE_MODAL", nil, 2)
	// user packets the handler turns down
	axe := p2(h.names.id("obj", "bronze_axe"))
	burst("OPNPC2 on an npc index nobody has (refused)", 6, "OPNPC2", p2(16000), 3)
	burst("OPPLAYER4 on an empty player slot (refused)", 6, "OPPLAYER4", p2(2000), 3)
	burst("OPOBJ3 on an obj that is not there (refused)", 6, "OPOBJ3", cat(p2(3222), p2(3222), axe), 3)
	burst("OPHELD5 on an item the player does not hold (refused)", 6, "OPHELD5", cat(axe, p2(5), p2(h.names.id("interface", "inventory:inv"))), 3)
	burst("INV_BUTTON1 on a component that is not open (refused)", 6, "INV_BUTTON1", cat(axe, p2(0), p2(h.names.id("interface", "bank_main:inv"))), 3)
	burst("OPLOC1 on a loc that is not there (refused)", 6, "OPLOC1", cat(p2(3222), p2(3222), p2(1)), 3)
	burst("RESUME_PAUSEBUTTON with nothing paused", 6, "RESUME_PAUSEBUTTON", p2(0), 3)
	burst("IDK_SAVEDESIGN with the design interface closed", 6, "IDK_SAVEDESIGN", []byte{0, 0, 10, 18, 26, 33, 36, 42, 0, 0, 0, 0, 0}, 3)
	burst("IF_BUTTON refused, past the client-event limit", 22, "IF_BUTTON", p2(h.names.id("interface", "bank_main:inv")), 2)
	// a mix: 19 client events, 4 user events, 3 more client events, 2 user events
	h.logf("# burst: 19 idle-timer, 4 getcoord, 3 idle-timer, 2 getcoord")
	for range 19 {
		a.send("IDLE_TIMER", nil)
	}
	for range 4 {
		a.cheat("getcoord")
	}
	for range 3 {
		a.send("IDLE_TIMER", nil)
	}
	for range 2 {
		a.cheat("getcoord")
	}
	h.idle(6)
}

// Two players trade: request, answer, both offer, one takes an item back,
// both accept twice. Then a second trade that is declined by closing it.
func scenarioTrade(h *harness) {
	h.idle(2)
	a := h.enterReal("A", "difftradea", 22, 22)
	b := h.enterReal("B", "difftradeb", 24, 23)
	h.cheatTick(a, "give bronze_axe 1")
	h.cheatTick(a, "give logs 3")
	h.cheatTick(b, "give coins 500")
	h.idle(2)
	a.act(func() { a.clickPlayerAt(4, b.pid, b.px, b.pz) }) // A: Trade with B
	h.idle(4)
	b.act(func() { b.clickPlayerAt(4, a.pid, a.px, a.pz) }) // B answers
	h.idle(5)
	a.act(func() { a.invButton(1, "bronze_axe", a.slotOf("tradeside:inv", "bronze_axe"), "tradeside:inv") })
	h.idle(2)
	a.act(func() { a.invButton(2, "logs", a.slotOf("tradeside:inv", "logs"), "tradeside:inv") }) // offer 5 (has 3)
	h.idle(2)
	b.act(func() { b.invButton(4, "coins", b.slotOf("tradeside:inv", "coins"), "tradeside:inv") }) // offer all
	h.idle(2)
	a.act(func() { a.invButton(1, "logs", a.slotOf("trademain:inv", "logs"), "trademain:inv") }) // take one back
	h.idle(2)
	a.act(func() { a.ifButton("trademain:accept") })
	h.idle(2)
	b.act(func() { b.ifButton("trademain:accept") })
	h.idle(3)
	b.act(func() { b.ifButton("tradeconfirm:accept") })
	h.idle(2)
	a.act(func() { a.ifButton("tradeconfirm:accept") })
	h.idle(5)
	// second trade, declined
	b.act(func() { b.clickPlayerAt(4, a.pid, a.px, a.pz) })
	h.idle(3)
	a.act(func() { a.clickPlayerAt(4, b.pid, b.px, b.pz) })
	h.idle(4)
	b.act(func() { b.invButton(1, "bronze_axe", b.slotOf("tradeside:inv", "bronze_axe"), "tradeside:inv") })
	h.idle(2)
	a.act(func() { a.send("CLOSE_MODAL", nil) })
	h.idle(6)
}

// B follows A (OPPLAYER3) while A walks and runs a loop out of the castle
// and back; then A stops and B catches up.
func scenarioFollow(h *harness) {
	h.idle(2)
	a := h.enterReal("A", "difffola", 22, 22)
	b := h.enterReal("B", "difffolb", 24, 23)
	h.idle(2)
	b.act(func() { b.clickPlayerAt(3, a.pid, a.px, a.pz) })
	h.idle(4)
	a.act(func() { a.clickTile(3235, 3219, false) })
	h.idle(18)
	a.act(func() { a.clickTile(3250, 3226, true) })
	h.idle(14)
	a.act(func() { a.clickTile(3222, 3222, false) })
	h.idle(45)
	b.act(func() { b.clickTile(3226, 3226, false) }) // B stops following
	h.idle(8)
}

// A player dies and respawns: A, carrying a few items, takes lethal damage
// (~killme) next to B. The death animation, the respawn at Lumbridge, what is
// kept and what is dropped, and B picking a dropped item up.
func scenarioDeath(h *harness) {
	h.idle(2)
	a := h.enterReal("A", "diffdeatha", 22, 22)
	b := h.enterReal("B", "diffdeathb", 24, 23)
	for _, item := range []string{"bronze_axe 1", "logs 1", "coins 50", "bread 2", "tinderbox 1"} {
		h.cheatTick(a, "give "+item)
	}
	h.cheatTick(a, "tele 0,50,50,34,26") // away from the respawn point, B follows
	h.cheatTick(b, "tele 0,50,50,35,26")
	h.idle(3)
	x, z := a.px, a.pz
	h.cheatTick(a, "~killme")
	h.idle(14)
	b.act(func() { b.clickObj(3, x, z, "bread") })
	h.idle(6)
	b.act(func() { b.clickObj(3, x, z, "bones") })
	h.idle(6)
	a.act(func() { a.clickTile(3226, 3222, false) }) // A walks on after respawning
	h.idle(8)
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
		if !before[n.nid] && n.typ == h.names.id("npc", "rat") && n.x == s.px && n.z == s.pz {
			return n.nid
		}
	}
	panic("the rat added by ::npcadd did not come into view")
}

// `fight` WITHOUT the step off the rat's tile: six rats in turn are spawned
// on the player's tile and attacked from it. A player standing on its target
// steps off in a random cardinal direction (PathingEntity.ts:464-465
// @e1dea19f), and so does the rat when it turns on a player standing on it
// (Npc.ts:330). At this pin that direction is drawn inside the path finder
// wasm, not from Math.random; the harness keys the wasm's generator
// (ts/diffapp.ts) and gives goscape a replica of it (cmd/gosrv), so the step
// is part of the comparison.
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
	if h.steps == 0 {
		panic("no step off a target's tile was taken: the scenario compared nothing")
	}
	h.logf("# steps off a target's tile: %d", h.steps)
}
