package gamemap

import (
	"github.com/zsrv/goscape/pkg/entity"
	"github.com/zsrv/goscape/pkg/io/packet"
	"github.com/zsrv/goscape/pkg/objtype"
)

// What a mapsquare that changed under a running world needs from the map: TS
// GameMap.applyMapChange (GameMap.ts:125-207 @fba2f4a3). The zones, npcs and
// objs are the world's in goscape, so the world drives it
// (modules/world/map_update.go) and calls down here for the map's own part.

// LocTypesOfSquare returns the loc types a square's locs were loaded with:
// those of the square's last change, or those the map was first loaded with
// (TS `reloadedLocTypes.get(xz) ?? initialLocTypes`). A reload replaces the
// types before it applies the map changes, and the collision to take away is
// that of the old ones.
func (gm *GameMap) LocTypesOfSquare(sqX, sqZ int) *objtype.LocTypeConfigs {
	if types, ok := gm.reloadedLocTypes[squareKey(sqX, sqZ)]; ok {
		return types
	}
	return gm.bootLocTypes
}

// UnloadSquare takes away the collision of a square's old land and of those
// of its old locs that are not in a zone, which are the ones of an inactive
// type. The locs in the zones are the caller's to remove, before this.
func (gm *GameMap) UnloadSquare(land, locs []byte, sqX, sqZ int) {
	types := gm.LocTypesOfSquare(sqX, sqZ)
	lands := gm.loadGround(land, sqX, sqZ, false)
	if types == nil {
		return
	}
	for _, loc := range gm.parseLocs(lands, locs, sqX, sqZ, types) {
		if lt := types.Configs[loc.Type()]; lt.BlockWalk && lt.Active == 0 {
			gm.ChangeLocCollision(loc.Shape(), loc.Angle(), lt.BlockRange,
				loc.Length, loc.Width, lt.Active, loc.X, loc.Z, loc.Level, false)
		}
	}
}

// LoadSquare writes the collision of a square's new land and returns its new
// locs, for the caller to place. It records the current loc types as the ones
// the square was loaded with.
func (gm *GameMap) LoadSquare(land, locs []byte, sqX, sqZ int) []*entity.Loc {
	gm.reloadedLocTypes[squareKey(sqX, sqZ)] = gm.locTypes
	if land == nil {
		return nil // the square is gone
	}
	return gm.parseLocs(gm.loadGround(land, sqX, sqZ, true), locs, sqX, sqZ, gm.locTypes)
}

// SpawnAllowed is the map's gate on a spawn: on a non-members world only the
// free-to-play tiles have npcs and objs.
func (gm *GameMap) SpawnAllowed(x, z int) bool {
	return gm.members || gm.IsFreeToPlay(x, z)
}

// DiffSpawns compares a square's old and new spawn file and returns the
// spawns that are gone and those that are new. counts tells an o-file (each
// entry has a count) from an n-file. Spawns that are in both are in neither
// list, however often the file was rearranged. TS GameMap.diffSpawns.
func DiffSpawns(before, after []byte, counts bool, sqX, sqZ int) (gone, added []ObjSpawn) {
	was, is := readSpawns(before, counts, sqX, sqZ), readSpawns(after, counts, sqX, sqZ)
	return was.minus(is), is.minus(was)
}

// spawnTally counts equal spawns, in the order they first appear: the order
// new npcs are added in decides their ids.
type spawnTally struct {
	order []ObjSpawn
	total map[ObjSpawn]int
}

func (t spawnTally) minus(other spawnTally) []ObjSpawn {
	var left []ObjSpawn
	for _, sp := range t.order {
		for range t.total[sp] - other.total[sp] {
			left = append(left, sp)
		}
	}
	return left
}

func readSpawns(data []byte, counts bool, sqX, sqZ int) spawnTally {
	t := spawnTally{total: map[ObjSpawn]int{}}
	size := 2
	if counts {
		size = 3
	}
	p := packet.NewPacket(data)
	for p.Len() >= 3 {
		packed := int(p.G2())
		n := int(p.G1())
		for range n {
			if p.Len() < size {
				return t
			}
			sp := ObjSpawn{
				TypeID: int(p.G2()),
				X:      sqX*mapSquareSize + (packed>>6)&0x3F,
				Z:      sqZ*mapSquareSize + packed&0x3F,
				Level:  (packed >> 12) & 0x3,
			}
			if counts {
				sp.Count = int(p.G1())
			}
			if t.total[sp] == 0 {
				t.order = append(t.order, sp)
			}
			t.total[sp]++
		}
	}
	return t
}

func squareKey(sqX, sqZ int) uint16 { return uint16(sqX<<8 | sqZ) }
