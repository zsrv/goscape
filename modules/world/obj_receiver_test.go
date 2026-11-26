package world

import (
	"bufio"
	"bytes"
	"fmt"
	"strings"
	"testing"

	entitypkg "github.com/zsrv/goscape/pkg/entity"
	"github.com/zsrv/goscape/pkg/objtype"
	"github.com/zsrv/goscape/pkg/rsbuf"
	util "github.com/zsrv/goscape/pkg/util/jstring"
	"github.com/zsrv/goscape/pkg/zone"
)

// zoneWatcher is a player whose outgoing packets are captured, so a test can
// read back what the zone code sent them since it last looked.
type zoneWatcher struct {
	*Player
	out  bytes.Buffer
	seen int
}

// loginZoneWatcher puts an account in the world at (x, z) in the given slot,
// the way Server.addPlayer leaves it: slot, uid composed from name and slot.
func loginZoneWatcher(t *testing.T, s *Server, username37 uint64, slot, x, z int) *zoneWatcher {
	t.Helper()
	p, _ := newZoneTestPlayer(t, s, slot, x, z, 0)
	p.username37 = username37
	p.uid = composeUID(username37, slot)
	w := &zoneWatcher{Player: p}
	p.client.bufw = bufio.NewWriter(&w.out)
	return w
}

// sent names the zone packets written to the watcher since the last call,
// in the notation of the TS harness the expectations come from.
func (w *zoneWatcher) sent(t *testing.T) string {
	t.Helper()
	_ = w.client.bufw.Flush()
	pkts := decodeGameStream(t, w.out.Bytes(), [4]uint32{uint32(w.slot), 2, 3, 4})
	var names []string
	for _, pk := range pkts[w.seen:] {
		switch pk.name {
		case "UPDATE_ZONE_FULL_FOLLOWS":
			names = append(names, "FULL")
		case "UPDATE_ZONE_PARTIAL_FOLLOWS":
			names = append(names, "PARTIAL")
		default:
			names = append(names, zoneMessageName(t, pk.name, pk.payload))
		}
	}
	w.seen = len(pkts)
	return strings.Join(names, " ")
}

// zoneMessageName renders one obj zone message from its payload (the layouts
// of rsbuf.EncodeObjAdd / EncodeObjCount / EncodeObjDel / EncodeObjReveal).
func zoneMessageName(t *testing.T, name string, b []byte) string {
	t.Helper()
	u16 := func(i int) int { return int(b[i])<<8 | int(b[i+1]) }
	switch name {
	case "OBJ_ADD":
		return fmt.Sprintf("ADD(%d,%d)", u16(1), u16(3))
	case "OBJ_COUNT":
		return fmt.Sprintf("COUNT(%d,%d->%d)", u16(1), u16(3), u16(5))
	case "OBJ_DEL":
		return fmt.Sprintf("DEL(%d)", u16(1))
	case "OBJ_REVEAL":
		return fmt.Sprintf("REVEAL(%d,%d,slot=%d)", u16(1), u16(3), u16(5))
	}
	t.Fatalf("unexpected zone packet %s", name)
	return ""
}

// enclosedSent names the messages in the zone's shared (enclosed) buffer for
// this tick: what UPDATE_ZONE_PARTIAL_ENCLOSED carries to every watcher.
func enclosedSent(t *testing.T, z *zone.Zone) string {
	t.Helper()
	z.ComputeShared()
	var names []string
	for b := z.Shared(); len(b) > 0; {
		var name string
		var size int
		switch b[0] {
		case rsbuf.ZoneOpObjAdd:
			name, size = "OBJ_ADD", 5
		case rsbuf.ZoneOpObjDel:
			name, size = "OBJ_DEL", 3
		case rsbuf.ZoneOpObjReveal:
			name, size = "OBJ_REVEAL", 7
		default:
			t.Fatalf("unexpected enclosed zone opcode %d", b[0])
		}
		names = append(names, zoneMessageName(t, name, b[1:1+size]))
		b = b[1+size:]
	}
	return strings.Join(names, " ")
}

// TestPrivateObj_BelongsToTheAccount pins who a private ground obj belongs
// to. TS keys Obj.receiver64 and ZoneEvent.receiver64 by `player.hash64` —
// the base-37 username — at every site (@e1dea19f):
//
//	World.addObj(obj, player.hash64, duration)          ObjOps.ts:43,50  InvOps.ts:77..770
//	new ObjDelayedRequest(obj, duration, delay, player.hash64)       InvOps.ts:208
//	World.getObj(x, z, level, objId, player.hash64)     OpObjHandler.ts:30  ObjOps.ts:174
//	this.target.isValid(this.hash64)                    Player.ts:1197
//	obj.receiver64 !== player.hash64                    Zone.ts:138 (full replay)
//	event.receiver64 !== player.hash64                  Zone.ts:190
//	World.getPlayerByHash64(initialReceiver)?.slot ?? 0 Zone.ts:322 (reveal)
//
// goscape keyed all of them by the session uid, composeUID(username37,
// slot), which contains the slot and only the low 21 bits of the name. A
// private drop therefore stopped being its owner's once they logged back in
// to another slot, and belonged instead to whoever then held the old slot
// with a name agreeing in those 21 bits.
//
// Every expected string and flag below is the output of the TS itself: the
// methods above were lifted verbatim out of Zone.ts, World.ts and Obj.ts
// into a harness and run through these same steps ("bob" hash64 3295; the
// twin, 3295 + 2^21, has bob's uid when it sits in bob's old slot).
func TestPrivateObj_BelongsToTheAccount(t *testing.T) {
	const (
		coins = 995  // tradeable, stackable
		cape  = 4155 // untradeable
		x, z  = 3094, 3106
	)
	s := newZoneTestServer(t)
	cfgs := make([]*objtype.ObjType, cape+1)
	cfgs[coins] = &objtype.ObjType{Tradeable: true, Stackable: true}
	cfgs[cape] = &objtype.ObjType{}
	s.objTypes = &objtype.ObjTypeConfigs{Configs: cfgs}
	zn := s.zoneMap.Get(0, x, z)

	bobName := util.ToBase37("bob")
	twinName := bobName + 1<<21 // another account; same low 21 bits
	if bobName != 3295 || composeUID(bobName, 5) != 6748165 || composeUID(twinName, 5) != 6748165 || composeUID(bobName, 9) != 6748169 {
		t.Fatalf("precondition: bob=%d uid(bob,5)=%d uid(twin,5)=%d uid(bob,9)=%d; the harness had 3295, 6748165, 6748165, 6748169",
			bobName, composeUID(bobName, 5), composeUID(twinName, 5), composeUID(bobName, 9))
	}

	// One tick ends and the next begins: zones forget their events, the
	// clock moves, tracked objs take their turn (reveal / despawn).
	nextTick := func() {
		endZoneTick(s)
		s.processZones()
	}
	// dz picks the tile; (x, z .. z+2) are all in the one zone.
	drop := func(typ, count, dz, receiver int) *entitypkg.Obj {
		obj := entitypkg.NewObj(0, x, z+dz, entitypkg.LifecycleDespawn, typ, count)
		s.AddObj(obj, receiver, 500, 0)
		return obj
	}
	full := func(w *zoneWatcher) string {
		w.writeFullFollows(zn, s.currentTick)
		return w.sent(t)
	}
	partial := func(w *zoneWatcher) string {
		w.writePartialFollows(zn)
		return w.sent(t)
	}
	check := func(what, got, want string) {
		t.Helper()
		if got != want {
			t.Errorf("%s:\n got  %q\n want %q", what, got, want)
		}
	}
	// logout takes a player out of the world: their slot is free and the
	// player loop — which getPlayerByHash64 walks — no longer has them.
	logout := func(w *zoneWatcher) {
		s.players[w.slot] = nil
		s.playerLoop.unlink(w.Player)
	}
	flag := func(what string, got, want bool) {
		t.Helper()
		if got != want {
			t.Errorf("%s: got %v, want %v", what, got, want)
		}
	}

	// Tick 0: bob (slot 5) and carol (slot 7) watch the zone. Bob drops 10
	// coins and a cape.
	bob := loginZoneWatcher(t, s, bobName, 5, x, z)
	carol := loginZoneWatcher(t, s, util.ToBase37("carol"), 7, x, z)
	pile := drop(coins, 10, 0, bob.Hash64())
	bobsCape := drop(cape, 1, 0, bob.Hash64())
	check("tick 0, bob", partial(bob), "PARTIAL ADD(995,10) ADD(4155,1)")
	check("tick 0, carol", partial(carol), "PARTIAL")
	check("tick 0, enclosed", enclosedSent(t, zn), "")
	if pile.Reveal != 100 || pile.ReceiverID != bob.Hash64() {
		t.Errorf("the pile: Reveal=%d ReceiverID=%d, want 100 and bob's hash64 %d", pile.Reveal, pile.ReceiverID, bob.Hash64())
	}
	nextTick()

	// Tick 1: bob logs out. The twin takes slot 5 — and with it bob's old
	// uid — and bob comes back in slot 9. All three are replayed the zone.
	logout(bob)
	twin := loginZoneWatcher(t, s, twinName, 5, x, z)
	bob = loginZoneWatcher(t, s, bobName, 9, x, z)
	check("after the relog, bob's replay", full(bob), "FULL PARTIAL ADD(995,10) PARTIAL ADD(4155,1)")
	check("after the relog, the twin's replay", full(twin), "FULL")
	check("after the relog, carol's replay", full(carol), "FULL")
	flag("bob finds his pile", s.GetObj(0, x, z, coins, bob.Hash64()) == pile, true)
	flag("the twin finds bob's pile", s.GetObj(0, x, z, coins, twin.Hash64()) == pile, false)
	flag("carol finds bob's pile", s.GetObj(0, x, z, coins, carol.Hash64()) == pile, false)
	flag("the pile is a valid target for bob", bob.targetIsValid(pile), true)
	flag("the pile is a valid target for the twin", twin.targetIsValid(pile), false)
	flag("the pile is a valid target for carol", carol.targetIsValid(pile), false)
	// `hash64 &&` (Obj.ts:53): a hash of 0n skips the private gate.
	flag("the pile is valid for hash64 0", pile.IsValidFor(0), true)
	nextTick()

	// Tick 2: bob drops 5 more coins on his pile — they merge into it, and
	// the pile keeps its reveal countdown. The twin drops 3 on the same
	// tile: a pile of their own.
	drop(coins, 5, 0, bob.Hash64())
	twinPile := drop(coins, 3, 0, twin.Hash64())
	check("tick 2, bob", partial(bob), "PARTIAL COUNT(995,10->15)")
	check("tick 2, the twin", partial(twin), "PARTIAL ADD(995,3)")
	check("tick 2, carol", partial(carol), "PARTIAL")
	if pile.Count != 15 || pile.Reveal != 98 {
		t.Errorf("the merged pile: Count=%d Reveal=%d, want 15 and 98", pile.Count, pile.Reveal)
	}
	flag("the twin's pile is its own", twinPile.IsActive && twinPile.Count == 3, true)

	// Tick 100: bob's objs reach the end of their countdown. The coins go
	// public, and the message names the slot bob holds now. The cape is
	// untradeable: it stays his.
	for pile.Reveal > -1 && s.currentTick < 200 {
		nextTick()
	}
	if s.currentTick != 100 {
		t.Errorf("the pile was revealed on tick %d, want 100", s.currentTick)
	}
	check("reveal, enclosed", enclosedSent(t, zn), "REVEAL(995,15,slot=9)")
	flag("the pile is public", pile.ReceiverID == zone.PublicReceiver, true)
	if bobsCape.ReceiverID != bob.Hash64() || bobsCape.Reveal != -1 {
		t.Errorf("the cape: ReceiverID=%d Reveal=%d, want bob's hash64 %d and -1", bobsCape.ReceiverID, bobsCape.Reveal, bob.Hash64())
	}
	// Whoever enters the zone on this tick is replayed the pile, which is
	// public by now: at this pin the replay skips an obj only when its
	// lifecycle was set this tick (Zone.ts:138 @e1dea19f), and a reveal
	// does not touch that. Bob's client ignores the reveal naming its own
	// slot, so the replay is how he gets the pile. The others are sent it
	// by the replay AND by the reveal in the enclosed buffer — the pile
	// twice. (Later Engine-TS skips the replay for them, Zone.updatedThisTick;
	// not at this pin.)
	check("reveal tick, bob's replay", full(bob), "FULL PARTIAL ADD(995,15) PARTIAL ADD(4155,1)")
	check("reveal tick, the twin's replay", full(twin), "FULL PARTIAL ADD(995,15) PARTIAL ADD(995,3)")
	check("reveal tick, carol's replay", full(carol), "FULL PARTIAL ADD(995,15)")
	check("reveal tick, bob's follows", partial(bob), "PARTIAL")
	check("reveal tick, carol's follows", partial(carol), "PARTIAL")
	if twinPile.Reveal != 2 {
		t.Errorf("the twin's pile: Reveal=%d, want 2", twinPile.Reveal)
	}
	nextTick()

	// The cape past its countdown: still found only by bob, but Obj.isValid
	// gates on `reveal > -1`, so it is now "valid" for anyone holding it.
	flag("bob finds his cape", s.GetObj(0, x, z, cape, bob.Hash64()) == bobsCape, true)
	flag("carol finds bob's cape", s.GetObj(0, x, z, cape, carol.Hash64()) == bobsCape, false)
	flag("the cape is valid for bob", bobsCape.IsValidFor(bob.Hash64()), true)
	flag("the cape is valid for carol", bobsCape.IsValidFor(carol.Hash64()), true)
	check("after the reveal, carol's replay", full(carol), "FULL PARTIAL ADD(995,15)")
	check("after the reveal, bob's replay", full(bob), "FULL PARTIAL ADD(995,15) PARTIAL ADD(4155,1)")

	// The twin logs out; their pile is revealed with nobody to name.
	logout(twin)
	for twinPile.Reveal > -1 && s.currentTick < 200 {
		nextTick()
	}
	if s.currentTick != 102 {
		t.Errorf("the twin's pile was revealed on tick %d, want 102", s.currentTick)
	}
	check("owner gone, enclosed", enclosedSent(t, zn), "REVEAL(995,3,slot=0)")
	check("owner gone, carol's follows", partial(carol), "PARTIAL")
	nextTick()

	// A tick whose only event is public, then a quiet one.
	drop(cape, 1, 2, zone.PublicReceiver)
	check("public drop, enclosed", enclosedSent(t, zn), "ADD(4155,1)")
	check("public drop, carol's follows", partial(carol), "PARTIAL")
	nextTick()
	check("quiet tick, carol's follows", partial(carol), "")

	// A delayed drop queued while bob is in slot 9 and added after he has
	// moved to slot 12 is his.
	worldVarsView{s: s}.EnqueueObjDelayed(0, x+1, z, cape, 1, 500, 1, bob.Hash64(), 0)
	logout(bob)
	bob = loginZoneWatcher(t, s, bobName, 12, x, z)
	s.processObjDelayedQueue()
	check("delayed drop, still waiting, bob", partial(bob), "")
	check("delayed drop, still waiting, carol", partial(carol), "")
	nextTick()
	s.processObjDelayedQueue()
	check("delayed drop, added, bob", partial(bob), "PARTIAL ADD(4155,1)")
	check("delayed drop, added, carol", partial(carol), "PARTIAL")
}
