package collision

// The map is kept in squares of 64 by 64 tiles on all four levels, and a
// square in zones of 8 by 8 tiles. Most of the world's squares do not exist
// and most zones of the upper levels are empty, so only what has been
// allocated takes room.
const (
	squareCount    = 256 * 256
	squareZones    = 8 * 8 * 4
	zoneTileCount  = 8 * 8
	totalZoneCount = squareCount * squareZones
)

// zoneFlags are the flags of a zone's tiles, in the order of TileIndex.
type zoneFlags [zoneTileCount]uint32

func squareIndex(x, z int) int {
	return ((x >> 6) & 0xFF) | (((z >> 6) & 0xFF) << 8)
}

// zoneIndex is a zone's place in its square.
func zoneIndex(x, z, level int) int {
	return ((x >> 3) & 0x7) | (((z >> 3) & 0x7) << 3) | ((level & 0x3) << 6)
}

func TileIndex(x int, z int) int {
	return (x & 0x7) | ((z & 0x7) << 3)
}

// FlagMap holds the collision flags of every tile. The zero value is a map
// without a single tile, which cannot be changed.
type FlagMap struct {
	squares []*[squareZones]*zoneFlags
}

func NewFlagMap() FlagMap {
	return FlagMap{squares: make([]*[squareZones]*zoneFlags, squareCount)}
}

// zone returns the zone at coordinates (absoluteX, absoluteZ, level), nil if
// it has not been allocated.
func (m *FlagMap) zone(absoluteX, absoluteZ, level int) *zoneFlags {
	i := squareIndex(absoluteX, absoluteZ)
	if i >= len(m.squares) {
		return nil
	}
	square := m.squares[i]
	if square == nil {
		return nil
	}
	return square[zoneIndex(absoluteX, absoluteZ, level)]
}

// allocate returns the zone at coordinates (absoluteX, absoluteZ, level),
// open everywhere if it is new; nil if the map is the zero value.
func (m *FlagMap) allocate(absoluteX, absoluteZ, level int) *zoneFlags {
	if len(m.squares) == 0 {
		return nil
	}
	square := &m.squares[squareIndex(absoluteX, absoluteZ)]
	if *square == nil {
		*square = new([squareZones]*zoneFlags)
	}
	zone := &(*square)[zoneIndex(absoluteX, absoluteZ, level)]
	if *zone == nil {
		*zone = new(zoneFlags)
	}
	return *zone
}

// Get returns the collision bitmask of the tile at coordinates (absoluteX, absoluteZ, level).
//
// If the zone respective to the input coordinates has not been allocated,
// FlagNull (0x7FFFFFFF — every flag bit set except FlagRoof) is returned.
func (m *FlagMap) Get(absoluteX int, absoluteZ int, level int) int {
	zone := m.zone(absoluteX, absoluteZ, level)
	if zone == nil {
		return FlagNull
	}
	return int(zone[TileIndex(absoluteX, absoluteZ)])
}

// Set sets the collision bitmask of the tile at coordinates (absoluteX, absoluteZ, level) to mask.
//
// If the zone respective to the input coordinates has not been previously set, it will be
// allocated before setting the mask bitflag onto the tile.
func (m *FlagMap) Set(absoluteX int, absoluteZ int, level int, mask int) {
	if zone := m.allocate(absoluteX, absoluteZ, level); zone != nil {
		zone[TileIndex(absoluteX, absoluteZ)] = uint32(mask)
	}
}

// Add appends the collision mask to the existing bitflags located at coordinates
// (absoluteX, absoluteZ, level).
//
// If the zone respective to the input coordinates has not been allocated, it is
// allocated first, and its other tiles are open.
func (m *FlagMap) Add(absoluteX int, absoluteZ int, level int, mask int) {
	if zone := m.allocate(absoluteX, absoluteZ, level); zone != nil {
		zone[TileIndex(absoluteX, absoluteZ)] |= uint32(mask)
	}
}

// Remove clears the mask bits from the tile at coordinates
// (absoluteX, absoluteZ, level).
//
// If the zone has not been allocated it is allocated first, as in Add, and
// the tile therefore ends up open (0). TS CollisionEngine.remove
// (engine/routefinder/CollisionEngine.ts:58-62 @1d25566c):
//
//	const zone = this.allocateIfAbsentByIndex(zoneIndex);
//	zone[tile] = (zone[tile] & ~mask) >>> 0;
//
// This must not start from Get: for an unallocated zone Get answers
// FlagNull, the "no such tile" value, and writing FlagNull&^mask into a
// zone that now exists left one tile in it blocked in every way but the
// one just removed, among sixty-three open ones.
func (m *FlagMap) Remove(absoluteX int, absoluteZ int, level int, mask int) {
	if zone := m.allocate(absoluteX, absoluteZ, level); zone != nil {
		zone[TileIndex(absoluteX, absoluteZ)] &^= uint32(mask)
	}
}

// AllocateIfAbsent allocates the zone found at coordinates (absoluteX, absoluteZ, level), with
// every tile open. If the zone has already been allocated, nothing will happen.
//
// The x and z coordinate can range anywhere from 0-7 tiles in respect to the zone base coordinates.
// For example, calling this method with the arguments (3202, 3204, level) will have the same result
// as calling it with (3200, 3200, level).
func (m *FlagMap) AllocateIfAbsent(absoluteX int, absoluteZ int, level int) {
	m.allocate(absoluteX, absoluteZ, level)
}

// DeallocateIfPresent deallocates the collision flags for the zone that can be found at coordinates
// (absoluteX, absoluteZ, level).
//
// The x and z coordinate can range anywhere from 0-7 tiles in respect to the zone base coordinates.
// For example, calling this method with the arguments (3202, 3204, level) will have the same result
// as calling it with (3200, 3200, level).
func (m *FlagMap) DeallocateIfPresent(absoluteX int, absoluteZ int, level int) {
	if m.zone(absoluteX, absoluteZ, level) != nil {
		m.squares[squareIndex(absoluteX, absoluteZ)][zoneIndex(absoluteX, absoluteZ, level)] = nil
	}
}

func (m *FlagMap) IsZoneAllocated(absoluteX int, absoluteZ int, level int) bool {
	return m.zone(absoluteX, absoluteZ, level) != nil
}

// IsFlagged reports whether the tile at (x,z,level) has any of the supplied
// `flags` bits set. Mirrors rsmod CollisionFlagMap::isFlagged
// (Engine/rsmod/collision.rs:58-65):
//
//	let current = self.get(x, z, level);
//	if current == CollisionFlag::Null as u32 { return false; }
//	return (current & masks) != CollisionFlag::Open as u32;
//
// The FlagNull short-circuit is load-bearing: an off-map / unallocated tile
// reports FALSE here. The blocked-vs-open distinction for movement is
// enforced separately by CanMove, which treats FlagNull as impassable for
// movement purposes (TestFlagNullStillBlocksMovement); the IsFlagged
// contract is a LineValidator/LineRouteFinder probe whose canonical meaning
// is "is this tile EXPLICITLY flagged" — and off-map tiles are not
// explicitly flagged. Pre-fix this returned true for every off-map probe
// (because FlagNull = 0x7FFFFFFF AND any non-zero flag mask is non-zero),
// inverting the rsmod contract and breaking RayCast/LineValidator LoS/LoW
// where the ray ventures off-map.
func (m *FlagMap) IsFlagged(x int, z int, level int, flags int) bool {
	current := m.Get(x, z, level)
	if current == FlagNull {
		return false
	}
	return (current & flags) != FlagOpen
}
