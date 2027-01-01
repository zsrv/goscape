package world

import (
	"encoding/hex"
	"fmt"
	"strings"
	"testing"

	util "github.com/goscape/goscape-services/pkg/util/jstring"
	"github.com/zsrv/goscape/pkg/coordgrid"
	entitypkg "github.com/zsrv/goscape/pkg/entity"
	"github.com/zsrv/goscape/pkg/objtype"
	"github.com/zsrv/goscape/pkg/zone"
)

// zoneStream names every zone packet written to the watcher since the last
// call, in the notation of the TS harness the expectations below come from:
//
//	FULL(zx,zz)  PARTIAL(zx,zz)  ENCLOSED(zx,zz,<n>b:<hex of the shared buffer>)
//	LOC_ADD_CHANGE(c<coord>,t<type>,s<shape>,a<angle>)  LOC_DEL(c,s,a)
//	OBJ_ADD(c<coord>,<type>,<count>)
func (w *zoneWatcher) zoneStream(t *testing.T) []string {
	t.Helper()
	_ = w.client.bufw.Flush()
	pkts := decodeGameStream(t, w.out.Bytes(), [4]uint32{uint32(w.slot), 2, 3, 4})
	zoneOf := func(b []byte) string {
		return fmt.Sprintf("%d,%d", (coordgrid.ZoneOrigin(w.originX)+int(b[0]))>>3, (coordgrid.ZoneOrigin(w.originZ)+int(b[1]))>>3)
	}
	u16 := func(b []byte) int { return int(b[0])<<8 | int(b[1]) }
	var names []string
	for _, pk := range pkts[w.seen:] {
		b := pk.payload
		switch pk.name {
		case "UPDATE_ZONE_FULL_FOLLOWS":
			names = append(names, "FULL("+zoneOf(b)+")")
		case "UPDATE_ZONE_PARTIAL_FOLLOWS":
			names = append(names, "PARTIAL("+zoneOf(b)+")")
		case "UPDATE_ZONE_PARTIAL_ENCLOSED":
			names = append(names, fmt.Sprintf("ENCLOSED(%s,%db:%s)", zoneOf(b), len(b)-2, hex.EncodeToString(b[2:])))
		case "LOC_ADD_CHANGE":
			names = append(names, fmt.Sprintf("LOC_ADD_CHANGE(c%d,t%d,s%d,a%d)", b[0], u16(b[2:]), b[1]>>2, b[1]&3))
		case "LOC_DEL":
			names = append(names, fmt.Sprintf("LOC_DEL(c%d,s%d,a%d)", b[0], b[1]>>2, b[1]&3))
		case "OBJ_ADD":
			names = append(names, fmt.Sprintf("OBJ_ADD(c%d,%d,%d)", b[0], u16(b[1:]), u16(b[3:])))
		default:
			t.Fatalf("unexpected packet %s", pk.name)
		}
	}
	w.seen = len(pkts)
	return names
}

// TestUpdateZones_TicksWhoseOnlyEventIsEnclosed: what each watcher of a zone
// is sent on a tick where the only thing that happened there is Enclosed — a
// loc changed, added, animated or removed, a map animation — or is someone
// else's private drop. TS Zone.writePartialFollows writes its
// UPDATE_ZONE_PARTIAL_FOLLOWS header whenever the zone has ANY event this
// tick (Zone.ts:207-218 @1d25566c), so every watcher gets a bare PARTIAL
// behind the ENCLOSED buffer.
//
// The expected lines are the output of the TS itself, RUN at the pin: the
// real World / Zone / Loc / Obj / BuildArea and NetworkPlayer.updateZones
// (World.changeLoc, animMap, addLoc, animLoc, removeLoc, addObj, then
// computeShared, updateZones for each watcher, zone.reset — the order of
// World.cycle), with watchers that record what is written to them. The
// ENCLOSED hex is the shared buffer byte for byte (the opcodes in it are
// 289's, ServerGameZoneProt.ts @d27dc320). Zone (401,401), loc types
// 58 / 105 / 106 (the first three 1x1 non-blocking ones in the reference
// cache), coins 995.
func TestUpdateZones_TicksWhoseOnlyEventIsEnclosed(t *testing.T) {
	const x, z = 3208, 3208 // zone 401,401
	const typeA, typeB, typeC = 58, 105, 106
	s := newZoneTestServer(t)
	objCfgs := make([]*objtype.ObjType, 996)
	objCfgs[995] = &objtype.ObjType{Tradeable: true, Stackable: true}
	s.objTypes = &objtype.ObjTypeConfigs{Configs: objCfgs}
	zn := s.zoneMap.Get(0, x, z)

	staticLoc := entitypkg.NewLoc(0, x, z, 1, 1, entitypkg.LifecycleRespawn, typeA, 10, 0)
	zn.AddStaticLoc(staticLoc)

	alice := loginZoneWatcher(t, s, util.ToBase37("alice"), 11, x, z)
	bob := loginZoneWatcher(t, s, util.ToBase37("bob"), 12, x+1, z)

	// tick is the client-output half of a tick for the given watchers, and
	// the cleanup after it. Only zone (401,401) is reported: its headers and
	// whatever follows them.
	tick := func(label string, want map[*zoneWatcher]string) {
		t.Helper()
		s.processZones()
		for w, wantLine := range want {
			w.updateZones()
			var out []string
			inZone := false
			for _, name := range w.zoneStream(t) {
				if strings.HasPrefix(name, "FULL(") || strings.HasPrefix(name, "PARTIAL(") || strings.HasPrefix(name, "ENCLOSED(") {
					inZone = strings.Contains(name, "(401,401")
				}
				if inZone {
					out = append(out, name)
				}
			}
			got := strings.Join(out, " ")
			if got == "" {
				got = "-"
			}
			if got != wantLine {
				t.Errorf("%s:\n got  %s\n want %s", label, got, wantLine)
			}
		}
		endZoneTick(s)
	}
	both := func(line string) map[*zoneWatcher]string { return map[*zoneWatcher]string{alice: line, bob: line} }

	tick("t0 first sight, nothing happened", both("FULL(401,401)"))

	s.ChangeLoc(staticLoc, typeB, 10, 1, 100)
	tick("t1 only event: static loc changed", both("ENCLOSED(401,401,5b:5a00290069) PARTIAL(401,401)"))

	tick("t2 quiet", both("-"))

	s.AnimMap(0, x+2, z+3, 5, 0, 0)
	tick("t3 only event: map anim", both("ENCLOSED(401,401,7b:e9230005000000) PARTIAL(401,401)"))

	dyn := entitypkg.NewLoc(0, x+4, z+4, 1, 1, entitypkg.LifecycleDespawn, typeC, 10, 2)
	s.AddLoc(dyn, 100)
	tick("t4 only event: dynamic loc added", both("ENCLOSED(401,401,5b:5a442a006a) PARTIAL(401,401)"))

	s.AnimLoc(dyn, 7)
	tick("t5 only event: loc anim", both("ENCLOSED(401,401,5b:6a442a0007) PARTIAL(401,401)"))

	// carol arrives on a tick whose only event is the dynamic loc going
	// away: she is replayed the zone (the changed static loc), then gets the
	// same enclosed buffer and bare header as the others.
	carol := loginZoneWatcher(t, s, util.ToBase37("carol"), 13, x+2, z)
	s.RemoveLoc(dyn, 0)
	tick("t6 only event: dynamic loc removed; carol arrives", map[*zoneWatcher]string{
		alice: "ENCLOSED(401,401,3b:c2442a) PARTIAL(401,401)",
		bob:   "ENCLOSED(401,401,3b:c2442a) PARTIAL(401,401)",
		carol: "FULL(401,401) LOC_ADD_CHANGE(c0,t105,s10,a1) ENCLOSED(401,401,3b:c2442a) PARTIAL(401,401)",
	})

	s.RemoveLoc(staticLoc, 50)
	tick("t7 only event: static loc removed", map[*zoneWatcher]string{
		alice: "ENCLOSED(401,401,3b:c20029) PARTIAL(401,401)",
		bob:   "ENCLOSED(401,401,3b:c20029) PARTIAL(401,401)",
		carol: "ENCLOSED(401,401,3b:c20029) PARTIAL(401,401)",
	})

	dave := loginZoneWatcher(t, s, util.ToBase37("dave"), 14, x+3, z)
	tick("t8 quiet; dave arrives", map[*zoneWatcher]string{
		alice: "-",
		dave:  "FULL(401,401) LOC_DEL(c0,s10,a1)",
	})

	s.AddObj(entitypkg.NewObj(0, x, z, entitypkg.LifecycleDespawn, 995, 3), alice.Hash64(), 100, 0)
	tick("t9 only event: alice-private drop", map[*zoneWatcher]string{
		alice: "PARTIAL(401,401) OBJ_ADD(c0,995,3)",
		bob:   "PARTIAL(401,401)",
	})

	s.ChangeLoc(staticLoc, typeC, 10, 3, 100)
	s.AddObj(entitypkg.NewObj(0, x+1, z, entitypkg.LifecycleDespawn, 995, 4), zone.PublicReceiver, 100, 0)
	tick("t10 loc change + public drop", both("ENCLOSED(401,401,11b:5a002b006a3c1003e30004) PARTIAL(401,401)"))
}

// TestUpdateZones_ActiveZoneOrder: the order in which a player's active zones
// are delivered. TS iterates buildArea.activeZones — a Set, so in the order
// BuildArea.rebuildZones added them (BuildArea.ts:31-55, NetworkPlayer.ts:
// 294-313 @1d25566c): x ascending, z ascending inside each x, clipped to the
// build area. Only zones not yet loaded get a FULL.
//
// Each `set` (x,z of every active zone, in Set order) and `full` (the zones
// that were sent UPDATE_ZONE_FULL_FOLLOWS, in the order sent) is the output of
// the TS BuildArea.rebuildZones and NetworkPlayer.updateZones RUN at the pin
// for that position. A column is written x:z0..z1.
func TestUpdateZones_ActiveZoneOrder(t *testing.T) {
	// columns expands "397:397..403 398:397..403" into "397,397 397,398 ...".
	columns := func(spec string) string {
		var out []string
		for col := range strings.FieldsSeq(spec) {
			var zx, z0, z1 int
			if _, err := fmt.Sscanf(col, "%d:%d..%d", &zx, &z0, &z1); err != nil {
				t.Fatalf("bad column %q: %v", col, err)
			}
			for zz := z0; zz <= z1; zz++ {
				out = append(out, fmt.Sprintf("%d,%d", zx, zz))
			}
		}
		return strings.Join(out, " ")
	}
	s := newZoneTestServer(t)
	// run rebuilds the player's zones and delivers them; it returns the Set
	// order and the FULL order.
	run := func(w *zoneWatcher) (set, full string) {
		w.buildArea.rebuildZones()
		var setNames []string
		for _, idx := range w.buildArea.activeZoneList() {
			zn := s.zoneMap.GetByIndex(idx)
			if zn.Level != w.level {
				t.Fatalf("active zone on level %d, player on %d", zn.Level, w.level)
			}
			setNames = append(setNames, fmt.Sprintf("%d,%d", zn.X, zn.Z))
		}
		w.updateZones()
		var fullNames []string
		for _, name := range w.zoneStream(t) {
			if rest, ok := strings.CutPrefix(name, "FULL("); ok {
				fullNames = append(fullNames, strings.TrimSuffix(rest, ")"))
			}
		}
		return strings.Join(setNames, " "), strings.Join(fullNames, " ")
	}
	check := func(what, got, want string, n int) {
		t.Helper()
		if got != want || (want != "" && len(strings.Fields(got)) != n) {
			t.Errorf("%s:\n got  %s\n want %s (%d zones)", what, got, want, n)
		}
	}
	// at places a fresh watcher at (x, z, level) with the given origin, the
	// way a player who has walked there since their last rebuild stands.
	at := func(name string, slot, x, z, level, originX, originZ int) *zoneWatcher {
		w := loginZoneWatcher(t, s, util.ToBase37(name), slot, originX, originZ)
		w.x, w.z, w.level = x, z, level
		w.buildArea.loadedZones = map[int]bool{}
		w.zoneStream(t)
		return w
	}

	// Centre of its build area: the full 7x7.
	o1 := at("o1", 1, 3200, 3200, 0, 3200, 3200)
	all := columns("397:397..403 398:397..403 399:397..403 400:397..403 401:397..403 402:397..403 403:397..403")
	set, full := run(o1)
	check("centre, set", set, all, 49)
	check("centre, full", full, all, 49)

	// Nothing moved: same Set, nothing to load.
	set, full = run(o1)
	check("again, set", set, all, 49)
	check("again, full", full, "", 0)

	// One zone east: column 397 leaves, 404 enters and is the only one sent.
	o1.x = 3208
	set, full = run(o1)
	check("one zone east, set", set, columns("398:397..403 399:397..403 400:397..403 401:397..403 402:397..403 403:397..403 404:397..403"), 49)
	check("one zone east, full", full, columns("404:397..403"), 7)

	// East edge of the build area, on level 2: columns past origin+6 are cut.
	o2 := at("o2", 2, 3248, 3210, 2, 3200, 3200)
	east := columns("403:398..404 404:398..404 405:398..404 406:398..404")
	set, full = run(o2)
	check("east edge, set", set, east, 28)
	check("east edge, full", full, east, 28)

	// North-west corner: cut on two sides.
	o3 := at("o3", 3, 3152, 3248, 0, 3200, 3200)
	corner := columns("394:403..406 395:403..406 396:403..406 397:403..406")
	set, full = run(o3)
	check("north-west corner, set", set, corner, 16)
	check("north-west corner, full", full, corner, 16)
}
