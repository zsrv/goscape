package script

import (
	_ "embed"
	"encoding/json"
	"strconv"
	"testing"

	"github.com/zsrv/goscape/pkg/pathfinder/collision"
	"github.com/zsrv/goscape/pkg/pathfinder/routefinder"
)

//go:embed testdata/ts244_serverops_vectors.txt
var serverOpsVectors string

// vecFlags holds the two collision maps the replays use — nothing allocated,
// and the generator's terrain — built once: a FlagMap is large and no handler
// writes to one.
var vecFlags struct {
	empty, terrain *collision.FlagMap
}

func vecEmptyFlags() *collision.FlagMap {
	if vecFlags.empty == nil {
		m := collision.NewFlagMap()
		vecFlags.empty = &m
	}
	return vecFlags.empty
}

// vecTerrain installs the collision the generator's `terrain` prep builds
// (server.mts terrain()): the nine zones around the fixture allocated as
// open ground on levels 0 and 1, a line of blocked floor at x+3, a loc that
// blocks walking and projectiles at (x-2, z+3), roof over (x+1, z+1) and
// (x+2, z+1); the zones west of x+8 free-to-play, the fixture's zone
// multiway. The handlers then ask the real FlagMap and LineValidator.
func vecTerrain(fx *vecFixture) {
	if vecFlags.terrain == nil {
		flags := collision.NewFlagMap()
		for level := range 2 {
			for zx := vecX - 8; zx <= vecX+8; zx += 8 {
				for zz := vecZ - 8; zz <= vecZ+8; zz += 8 {
					flags.AllocateIfAbsent(zx, zz, level)
				}
			}
		}
		for dz := -2; dz <= 2; dz++ {
			flags.Add(vecX+3, vecZ+dz, 0, collision.FlagBlockWalk) // TS CollisionFlag.FLOOR
		}
		flags.Add(vecX-2, vecZ+3, 0, collision.FlagLoc|collision.FlagLocProjBlocker)
		flags.Add(vecX+1, vecZ+1, 0, collision.FlagRoof)
		flags.Add(vecX+2, vecZ+1, 0, collision.FlagRoof)
		vecFlags.terrain = &flags
	}
	vecUseFlags(fx, vecFlags.terrain)
	fx.world.isFreeToPlayFn = func(x, z int) bool {
		return x>>3 >= (vecX-8)>>3 && x>>3 <= vecX>>3 && z>>3 >= (vecZ-8)>>3 && z>>3 <= (vecZ+8)>>3
	}
	fx.world.isMultiFn = func(level, x, z int) bool {
		return level == 0 && x>>3 == vecX>>3 && z>>3 == vecZ>>3
	}
}

// vecUseFlags answers the collision queries of the fixture from flags.
func vecUseFlags(fx *vecFixture, flags *collision.FlagMap) {
	fx.s.LineValidator = routefinder.NewLineValidator(*flags)
	fx.world.isMapBlockedFn = func(level, x, z int) bool { return flags.IsFlagged(x, z, level, collision.FlagWalkBlocked) }
	fx.world.isIndoorsFn = func(x, z, level int) bool { return flags.IsFlagged(x, z, level, collision.FlagRoof) }
}

// vecWorldPrep is the `world` prep: the bound players and npcs take their
// places in their zones and the npcs in the npc list. The zone lists are in
// the order TS walks them for scripts — newest first.
func vecWorldPrep(fx *vecFixture, _ string) {
	// PlayerLookup.ZonePlayers answers in the order TS walks a zone's list for
	// scripts — getAllPlayersSafe(true), newest first — so the second player,
	// who entered last, comes first.
	zones := map[[2]int]bool{} // the zones the world now has (ZONECOUNT)
	for _, p := range []*recPlayer{fx.p2, fx.p1} {
		if p != nil {
			key := zoneKey{vecLevel, p.x >> 3 << 3, p.z >> 3 << 3}
			fx.plrs.byZone[key] = append(fx.plrs.byZone[key], p)
			zones[[2]int{p.x >> 3, p.z >> 3}] = true
		}
	}
	defer func() { fx.world.totalZones = len(zones) }()
	fx.npcs.byUID = map[int]ActiveNpc{}
	fx.npcs.byZone = map[uint64][]ActiveNpc{}
	for _, n := range []*recNpc{fx.n2, fx.n1} {
		if n != nil {
			fx.world.npcsBySlot[n.nid] = n
			fx.world.totalNpcs++
			fx.npcs.byUID[n.uid] = n
			key := mockZoneKey(vecLevel, n.x>>3<<3, n.z>>3<<3)
			fx.npcs.byZone[key] = append(fx.npcs.byZone[key], n)
			zones[[2]int{n.x >> 3, n.z >> 3}] = true
		}
	}
}

// vecRun runs another opcode on the fixture's state, with the given ints
// pushed and the int operand forced to operand, and discards what it pushes.
func vecRun(fx *vecFixture, op Opcode, operand int32, ints ...int) {
	fx.t.Helper()
	saved := fx.s.Script.IntOperands[0]
	fx.s.Script.IntOperands[0] = operand
	for _, v := range ints {
		fx.s.PushInt(v)
	}
	if err := handlers[op](fx.s); err != nil {
		fx.t.Fatalf("%s: prep %s: %v", fx.row, op, err)
	}
	fx.s.ISP = 0
	fx.s.Script.IntOperands[0] = saved
}

// vecCommonPreps are the preps every entity-reading file shares.
func vecCommonPreps(t *testing.T) map[string]func(*vecFixture, string) {
	atoi := func(s string) int {
		n, err := strconv.Atoi(s)
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	return map[string]func(*vecFixture, string){
		"terrain":    func(fx *vecFixture, _ string) { vecTerrain(fx) },
		"members":    func(fx *vecFixture, arg string) { fx.world.mapMembers = atoi(arg) },
		"production": func(fx *vecFixture, arg string) { fx.world.mapProduction = atoi(arg) },
		"tick":       func(fx *vecFixture, arg string) { fx.world.tick = atoi(arg) },
		"world":      vecWorldPrep,
	}
}

func TestServerOps_ReferenceVectors(t *testing.T) {
	preps := vecCommonPreps(t)
	// the "#cfg fixloc" locs, by zone; the safe view leaves out the removed ones
	preps["locs"] = func(fx *vecFixture, _ string) {
		type fixLoc struct {
			Name                                           string
			X, Z, Level, Type, Shape, Angle, Width, Length int
			Active                                         bool
		}
		var locs []*mockActiveLoc
		for _, raw := range fx.file.cfg.extra["fixloc"] {
			var l fixLoc
			if err := json.Unmarshal(raw, &l); err != nil {
				t.Fatal(err)
			}
			layer := 2 // ground
			if l.Shape == 0 {
				layer = 0 // wall
			}
			locs = append(locs, &mockActiveLoc{locType: l.Type, x: l.X, z: l.Z, level: l.Level, shape: l.Shape, angle: l.Angle, layer: layer, active: l.Active, width: l.Width, length: l.Length})
		}
		// what LOCCOUNT and ZONECOUNT count: every loc, and the zones holding them
		zones := map[[2]int]bool{}
		for _, l := range locs {
			zones[[2]int{l.x >> 3, l.z >> 3}] = true
		}
		fx.world.totalLocs, fx.world.totalZones = len(locs), len(zones)
		fx.locops.zoneFn = func(level, x, z int, safe bool) []ActiveLoc {
			var out []ActiveLoc
			for _, l := range locs {
				if l.level == level && l.x>>3 == x>>3 && l.z>>3 == z>>3 && (l.active || !safe) {
					out = append(out, l)
				}
			}
			return out
		}
	}
	preps["hunted"] = func(fx *vecFixture, _ string) { vecRun(fx, OpHuntAll, 0, vecX<<14|vecZ, 5, 0) }
	preps["npchunted"] = func(fx *vecFixture, _ string) { vecRun(fx, OpNpcHuntAll, 0, vecX<<14|vecZ, 5, 0) }
	preps["huntnext"] = func(fx *vecFixture, _ string) { vecRun(fx, OpHuntNext, 0) }
	preps["npchuntnext"] = func(fx *vecFixture, _ string) { vecRun(fx, OpNpcHuntNext, 0) }
	preps["npcnoop"] = func(fx *vecFixture, _ string) {
		if fx.n2 != nil {
			fx.n2.typeID = fx.file.toks["NPCNOOP2"]
		}
	}
	preps["split"] = func(fx *vecFixture, arg string) {
		fx.s.SplitMesanim = int32(fx.file.toks["MESANIM"])
		switch arg {
		case "two":
			fx.s.SplitPages = [][]string{{"a", "b"}, {"c"}}
		case "four":
			fx.s.SplitPages = [][]string{{"a", "b", "c", "d"}}
		case "emptypage":
			fx.s.SplitPages = [][]string{{}}
		default:
			fx.s.SplitPages = nil
			fx.s.SplitMesanim = -1
		}
	}
	preps["splitanim"] = func(fx *vecFixture, arg string) { fx.s.SplitMesanim = int32(fx.file.tok(fx.t, arg)) }
	replayVectors(t, serverOpsVectors, &vecOptions{
		rows:  3245,
		preps: preps,
		setup: func(fx *vecFixture) {
			// no zone is allocated until `terrain` says so
			vecUseFlags(fx, vecEmptyFlags())
		},
	})
}
