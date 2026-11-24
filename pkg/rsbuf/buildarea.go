package rsbuf

import "github.com/zsrv/goscape/pkg/coordgrid"

// Sizing constants: TS BuildArea statics (rsbuf/build.ts:54-57 @1d25566c).
const (
	// resizeInterval is how many consecutive ticks below the player cap
	// must pass before the view distance grows back by one tile
	// (BuildArea.INTERVAL).
	resizeInterval = 10

	// preferredPlayers caps each player's tracked-player set.
	preferredPlayers = 250

	// preferredNpcs caps each player's tracked-npc set.
	preferredNpcs = 255

	// preferredViewDistance is the full spatial culling radius in tiles.
	// Players shrink below it under crowding (resize); npcs always use it.
	preferredViewDistance = 15
)

// BuildArea is one observer's encoder state: the players and npcs its
// client currently tracks, which appearances it has been sent, and the view
// distance it is currently allowed. A port of TS BuildArea
// (rsbuf/build.ts:53-261 @1d25566c).
//
// Concurrency: tick-goroutine-owned. Allocated by *Buf.AddPlayer;
// cleaned by *Buf.RemovePlayer at logout.
type BuildArea struct {
	Players *idBitSet // 2048-bit set, capacity preferredPlayers
	Npcs    *idBitSet // 16384-bit set, capacity preferredNpcs

	// appearances[pid] is the lastAppearance stamp of the appearance block
	// this observer was last sent for pid (build.ts:61,119-125).
	appearances [2048]uint32

	// ForceViewDistance pins ViewDistance: resize does nothing while it is
	// set (build.ts:62,73-75). Nothing in TS sets it at the pin.
	ForceViewDistance bool

	// ViewDistance is the radius, in tiles, within which other players are
	// tracked. It starts at preferredViewDistance, drops by one each tick
	// the tracked set is full, and climbs back one tile at a time once the
	// set has had room for resizeInterval ticks (build.ts:63,72-93).
	ViewDistance int

	// lastResize counts the ticks since the tracked set was last full
	// (build.ts:64).
	lastResize int
}

// newBuildArea constructs a fresh BuildArea with empty tracking sets,
// zeroed appearances, and ViewDistance = preferredViewDistance
// (build.ts:59-64).
func newBuildArea() *BuildArea {
	return &BuildArea{
		Players:      newIdBitSet(2048, preferredPlayers),
		Npcs:         newIdBitSet(16384, preferredNpcs),
		ViewDistance: preferredViewDistance,
	}
}

// Cleanup empties the tracking sets and zeros the appearances cache. It
// leaves ViewDistance and lastResize alone, as TS does (build.ts:66-70).
func (b *BuildArea) Cleanup() {
	b.Players.Clear()
	b.Npcs.Clear()
	clear(b.appearances[:])
}

// resize adjusts ViewDistance by at most one tile. TS BuildArea.resize
// (build.ts:72-93), run once per PlayerInfo encode that does not rebuild.
//
// While the tracked set sits at the cap the radius shrinks every tick, down
// to 1. Once there is room it waits resizeInterval ticks and then grows one
// tile per tick: lastResize is not reset while growing, only when the
// radius is already back at the preferred distance.
func (b *BuildArea) resize() {
	if b.ForceViewDistance {
		return
	}

	if b.Players.Len() >= preferredPlayers {
		if b.ViewDistance > 1 {
			b.ViewDistance--
		}
		b.lastResize = 0
		return
	}

	b.lastResize++
	if b.lastResize >= resizeInterval {
		if b.ViewDistance < preferredViewDistance {
			b.ViewDistance++
		} else {
			b.lastResize = 0
		}
	}
}

// rebuildNpcs forgets every tracked npc. TS BuildArea.rebuildNpcs
// (build.ts:95-97). Like TS it does not touch the npcs' observer counts.
func (b *BuildArea) rebuildNpcs() {
	b.Npcs.Clear()
}

// rebuildPlayers forgets every tracked player and resets the view distance
// for a new location. TS BuildArea.rebuildPlayers (build.ts:99-117).
//
// It then counts the players a nearest-first search finds from (x, level,
// z): if that reaches the cap, the area starts one tile short of the
// preferred distance instead of spending its first tick shrinking.
func (b *BuildArea) rebuildPlayers(players *[2048]*Player, grid map[uint32][]int32, pid int32, x, level, z int) {
	b.Players.Clear()
	b.lastResize = 0
	b.ViewDistance = preferredViewDistance

	count := 0
	decrement := false
	for range b.getNearbyPlayersNearest(players, grid, pid, x, level, z) {
		count++
		if count >= preferredPlayers {
			decrement = true
			break
		}
	}

	if decrement {
		b.ViewDistance--
	}
}

// HasAppearance reports whether the appearance block stamped tick was
// already sent to this observer for pid (build.ts:119-121).
func (b *BuildArea) HasAppearance(pid int32, tick uint32) bool {
	return b.appearances[pid] == tick
}

// SaveAppearance records that the appearance block stamped tick was sent to
// this observer for pid (build.ts:123-125).
func (b *BuildArea) SaveAppearance(pid int32, tick uint32) {
	b.appearances[pid] = tick
}

// GetNearbyPlayers returns the untracked players within ViewDistance of
// (x, level, z), at most as many as the tracked set still has room for.
// TS BuildArea.getNearbyPlayers (build.ts:127-132).
//
// At the full view distance the search walks zones, which is cheap and
// returns players in zone order. Once the area has shrunk it is crowded, so
// the search switches to a tile spiral that returns the nearest players
// first: those are the ones that should take the remaining slots.
func (b *BuildArea) GetNearbyPlayers(players *[2048]*Player, grid map[uint32][]int32, zoneMap *zoneMap, pid int32, x, level, z int) []int32 {
	if b.ViewDistance < preferredViewDistance {
		return b.getNearbyPlayersNearest(players, grid, pid, x, level, z)
	}
	return b.getNearbyPlayersZones(players, zoneMap, pid, x, level, z)
}

// getNearbyPlayersZones walks the zones overlapping the view square, west
// to east and south to north within each column, and each zone's players
// in the order they entered it. TS BuildArea.getNearbyPlayersZones
// (build.ts:134-164).
func (b *BuildArea) getNearbyPlayersZones(players *[2048]*Player, zoneMap *zoneMap, pid int32, x, level, z int) []int32 {
	distance := b.ViewDistance
	startX := max(x-distance, 0) >> 3
	startZ := max(z-distance, 0) >> 3
	endX := min(x+distance, 0xffff) >> 3
	endZ := min(z+distance, 0xffff) >> 3

	count := b.Players.Len()
	var nearby []int32

	for zx := startX; zx <= endX; zx++ {
		zoneX := zx << 3
		for zz := startZ; zz <= endZ; zz++ {
			if len(nearby)+count >= preferredPlayers {
				return nearby
			}

			zoneZ := zz << 3
			for _, player := range zoneMap.Zone(zoneX, level, zoneZ).players.ids {
				if len(nearby) >= preferredPlayers-count {
					return nearby
				}
				if b.filterPlayer(players, player, pid, x, level, z) {
					nearby = append(nearby, player)
				}
			}
		}
	}

	return nearby
}

// getNearbyPlayersNearest walks the tiles around (x, level, z) in a square
// spiral out from the centre, reading the per-tick tile grid, so players
// come back nearest first. TS BuildArea.getNearbyPlayersNearest
// (build.ts:166-210).
//
// The spiral covers offsets in (-ViewDistance, ViewDistance] on both axes:
// the tile row and column at exactly -ViewDistance are never visited. TS
// has the same asymmetry (`min < dx && dx <= max`, build.ts:185).
func (b *BuildArea) getNearbyPlayersNearest(players *[2048]*Player, grid map[uint32][]int32, pid int32, x, level, z int) []int32 {
	radius := b.ViewDistance * 2
	lo := -(radius >> 1)
	hi := radius >> 1
	length := radius * radius

	dx, dz := 0, 0
	ldx, ldz := 0, -1

	count := b.Players.Len()
	var nearby []int32

	for index := 1; index <= length; index++ {
		if len(nearby)+count >= preferredPlayers {
			return nearby
		}

		if lo < dx && dx <= hi && lo < dz && dz <= hi {
			for _, player := range grid[uint32(coordgrid.PackCoord(level, x+dx, z+dz))] {
				if len(nearby) >= preferredPlayers-count {
					return nearby
				}
				if b.filterPlayer(players, player, pid, x, level, z) {
					nearby = append(nearby, player)
				}
			}
		}

		if dx == dz || (dx < 0 && dx == -dz) || (dx > 0 && dx == 1-dz) {
			ldx, ldz = -ldz, ldx
		}

		dx += ldx
		dz += ldz
	}

	return nearby
}

// GetNearbyNpcs returns the untracked, active npcs within the preferred
// view distance of (x, level, z), at most as many as the tracked set still
// has room for, in zone order. TS BuildArea.getNearbyNpcs
// (build.ts:212-242). Npcs always use the preferred distance: a shrunken
// player view does not shrink the npc view.
func (b *BuildArea) GetNearbyNpcs(npcs *[16384]*Npc, zoneMap *zoneMap, x, level, z int) []int32 {
	const distance = preferredViewDistance
	startX := max(x-distance, 0) >> 3
	startZ := max(z-distance, 0) >> 3
	endX := min(x+distance, 0xffff) >> 3
	endZ := min(z+distance, 0xffff) >> 3

	count := b.Npcs.Len()
	var nearby []int32

	for zx := startX; zx <= endX; zx++ {
		zoneX := zx << 3
		for zz := startZ; zz <= endZ; zz++ {
			if len(nearby)+count >= preferredNpcs {
				return nearby
			}

			zoneZ := zz << 3
			for _, npc := range zoneMap.Zone(zoneX, level, zoneZ).npcs.ids {
				if len(nearby) >= preferredNpcs-count {
					return nearby
				}
				if b.filterNpc(npcs, npc, x, level, z) {
					nearby = append(nearby, npc)
				}
			}
		}
	}

	return nearby
}

// filterPlayer reports whether candidate belongs in a nearby-players
// result: it exists, is not already tracked, is within ViewDistance, is
// not the observer, and is on the observer's level. TS
// BuildArea.filterPlayer (build.ts:244-251).
func (b *BuildArea) filterPlayer(players *[2048]*Player, candidate, pid int32, x, level, z int) bool {
	if candidate < 0 || int(candidate) >= len(players) {
		return false
	}
	other := players[candidate]
	if other == nil {
		return false
	}
	otherPos := coordgrid.UnpackCoord(other.Coord)
	return !(b.Players.Contains(candidate) ||
		!withinDistanceSW(otherPos.X, otherPos.Z, x, z, b.ViewDistance) ||
		other.PID == -1 ||
		other.PID == pid ||
		otherPos.Level != level)
}

// filterNpc reports whether candidate belongs in a nearby-npcs result: it
// exists, is not already tracked, is within the preferred view distance,
// is on the observer's level, and is active. TS BuildArea.filterNpc
// (build.ts:253-260).
func (b *BuildArea) filterNpc(npcs *[16384]*Npc, candidate int32, x, level, z int) bool {
	if candidate < 0 || int(candidate) >= len(npcs) {
		return false
	}
	other := npcs[candidate]
	if other == nil {
		return false
	}
	otherPos := coordgrid.UnpackCoord(other.Coord)
	return !(b.Npcs.Contains(candidate) ||
		!withinDistanceSW(otherPos.X, otherPos.Z, x, z, preferredViewDistance) ||
		other.NID == -1 ||
		otherPos.Level != level ||
		!other.Active)
}

// withinDistanceSW reports whether (ax, az) and (bx, bz) are within radius
// tiles of each other on both axes. TS CoordGrid.withinDistanceSw
// (rsbuf/coord.ts:24-26).
func withinDistanceSW(ax, az, bx, bz, radius int) bool {
	return !(abs(ax-bx) > radius || abs(az-bz) > radius)
}

func abs(v int) int {
	if v < 0 {
		return -v
	}
	return v
}
