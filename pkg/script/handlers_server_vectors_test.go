package script

import (
	_ "embed"
	"encoding/json"
	"strconv"
	"testing"

	"github.com/zsrv/goscape/pkg/pathfinder/collision"
	"github.com/zsrv/goscape/pkg/pathfinder/routefinder"
)

//go:embed testdata/ts274_serverops_vectors.txt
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
// places in their zones and the npcs in the npc list.
func vecWorldPrep(fx *vecFixture, _ string) {
	// PlayerLookup.ZonePlayers answers in the order TS walks a zone's list for
	// scripts — getAllPlayersSafe(true), newest first — so the second player,
	// who entered last, comes first.
	for _, p := range []*recPlayer{fx.p2, fx.p1} {
		if p != nil {
			key := zoneKey{vecLevel, p.x >> 3 << 3, p.z >> 3 << 3}
			fx.plrs.byZone[key] = append(fx.plrs.byZone[key], p)
		}
	}
	for _, n := range []*recNpc{fx.n1, fx.n2} {
		if n != nil {
			fx.world.npcsBySlot[n.nid] = n
		}
	}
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
	replayVectors(t, serverOpsVectors, &vecOptions{
		rows:  2017,
		preps: preps,
		setup: func(fx *vecFixture) {
			// no zone is allocated until `terrain` says so
			vecUseFlags(fx, vecEmptyFlags())
			fx.world.midiTickLengths = map[int]int{}
			for _, raw := range fx.file.cfg.extra["midi"] {
				var m struct{ ID, Ticks int }
				if err := json.Unmarshal(raw, &m); err != nil {
					t.Fatal(err)
				}
				fx.world.midiTickLengths[m.ID] = m.Ticks
			}
		},
	})
}
