package gamemap

import (
	"cmp"
	"fmt"
	"log/slog"
	"math"
	"os"
	"path/filepath"
	"slices"

	"github.com/zsrv/goscape/pkg/entity"
	"github.com/zsrv/goscape/pkg/io/jagfile"
	"github.com/zsrv/goscape/pkg/objtype"
	"github.com/zsrv/goscape/pkg/pathfinder/collision"
	"github.com/zsrv/goscape/pkg/pathfinder/loc"
	"github.com/zsrv/goscape/pkg/pathfinder/routefinder"
)

// NpcSpawn records an NPC spawn position from a mapsquare's n-file.
type NpcSpawn struct {
	TypeID      int
	X, Z, Level int
}

// ObjSpawn records a static ground-obj spawn position from a mapsquare's
// o-file. Mirrors NpcSpawn (above). NAI-151.
type ObjSpawn struct {
	TypeID, Count int
	X, Z, Level   int
}

// GameMap holds collision data for the game world.
type GameMap struct {
	Pathfinder       *routefinder.PathFinderAPI
	multimap         map[int]bool      // packed zone coord -> multi combat
	freemap          map[int]bool      // packed zone coord -> F2P
	mData            map[uint16][]byte // (mapX<<8)|mapZ -> raw m{x}_{z} bytes (sub-spec 5b)
	lData            map[uint16][]byte // (mapX<<8)|mapZ -> raw l{x}_{z} bytes (sub-spec 5b)
	landsByMapSquare map[uint16][]int8 // (mapX<<8)|mapZ -> mapLevels*64*64 land bytes; populated by loadGround, consumed by loadLocs (NAI-96 LINK_BELOW)
	staticLocs       []*entity.Loc     // parsed static locs with absolute world coords
	npcSpawns        []NpcSpawn
	objSpawns        []ObjSpawn
	members          bool                    // NodeMembers flag — defaults to true (the world.node-members default); set via SetMembers before Init. Mirrors TS GameMap.members / Environment.node.members. NAI-151.
	objTypes         *objtype.ObjTypeConfigs // optional; consumed by loadObjs gate. nil-OK preserves t.TempDir() test fixtures with empty caches. NAI-151.
	locTypes         *objtype.LocTypeConfigs // optional; when set before Init, loadLocs uses lt.Width/lt.Length per LocType (NAI-100). nil-OK preserves t.TempDir() test fixtures.
	log              *slog.Logger
}

func New(log *slog.Logger) *GameMap {
	pf := routefinder.NewPathFinderAPI()
	return &GameMap{
		Pathfinder:       &pf,
		multimap:         make(map[int]bool),
		freemap:          make(map[int]bool),
		mData:            map[uint16][]byte{},
		lData:            map[uint16][]byte{},
		landsByMapSquare: map[uint16][]int8{},
		// A members world unless told otherwise: the same default as the
		// world.node-members flag and TS Environment.node.members. The flag
		// now also gates CanTravel, so a map that was never told its world
		// type must not behave like an F2P world with an empty free map
		// (which would refuse every step).
		members: true,
		log:     log,
	}
}

// SetLocTypes registers the LocType configs used by loadLocs to thread
// per-instance Width/Length into static *entity.Loc construction. Must be
// called BEFORE Init for static-loc footprint correctness; calling later
// has no effect on already-loaded static locs. nil-OK: when unset,
// loadLocs falls back to 1×1 (preserves test fixtures with empty caches).
// Mirrors TS GameMap.ts:248-263 where loadLocations consults LocType.get().
func (gm *GameMap) SetLocTypes(cfgs *objtype.LocTypeConfigs) {
	gm.locTypes = cfgs
}

// SetMembers registers the world's NodeMembers flag, used by the map loaders
// (loadGround/loadLocs/loadNpcs/loadObjs F2P filtering) and by CanTravel.
// Must be called BEFORE Init for the loaders; calling later has no effect on
// already-loaded static content. Default true (see New). Mirrors TS
// GameMap.members. NAI-151.
func (gm *GameMap) SetMembers(m bool) {
	gm.members = m
}

// SetObjTypes registers the ObjType configs used by loadObjs to gate
// per-obj members visibility. Must be called BEFORE Init. nil-OK:
// when unset, loadObjs records no objs (preserves test fixtures with
// empty caches). Mirrors TS ObjType.get() inside GameMap.loadObjs.
// NAI-151.
func (gm *GameMap) SetObjTypes(cfgs *objtype.ObjTypeConfigs) {
	gm.objTypes = cfgs
}

// LocTypesForTest exposes the injected loctypes ref for cross-package
// tests. Production callers use SetLocTypes-injected refs internally.
// NAI-190 T7 (GameMap re-injection pin).
func (gm *GameMap) LocTypesForTest() *objtype.LocTypeConfigs { return gm.locTypes }

// ObjTypesForTest exposes the injected objtypes ref for cross-package
// tests. Production callers use SetObjTypes-injected refs internally.
// NAI-190 T7 (GameMap re-injection pin).
func (gm *GameMap) ObjTypesForTest() *objtype.ObjTypeConfigs { return gm.objTypes }

// ChangeLandCollision marks or clears a floor tile as walkable.
func (gm *GameMap) ChangeLandCollision(x, z, level int, add bool) {
	gm.Pathfinder.ChangeFloor(x, z, level, add)
}

// ChangeLocCollision updates collision for a loc based on its layer.
// Mirrors TS Engine-TS/src/engine/GameMap.ts:326-341 changeLocCollision.
//
// LayerWall:        ChangeWall (writes FlagWall* by angle).
// LayerGround:      ChangeLoc with angle-aware (length,width) swap.
// LayerGroundDecor: ChangeFloor when active==1 (writes FlagBlockWalk).
// LayerWallDecor:   no-op (TS skips: GameMap.ts:326-340 has no WALL_DECOR branch).
//
// `active` is the LocType.Active field (0 or 1 after PostDecode).
func (gm *GameMap) ChangeLocCollision(shape, angle int, blocksRange bool, length, width, active, x, z, level int, add bool) {
	layer := loc.LayerOf(loc.Shape(shape))
	switch layer {
	case loc.LayerWall:
		gm.Pathfinder.ChangeWall(x, z, level, angle, shape, blocksRange, add)
	case loc.LayerGround:
		if angle == loc.AngleNorth || angle == loc.AngleSouth {
			gm.Pathfinder.ChangeLoc(x, z, level, length, width, blocksRange, add)
		} else {
			gm.Pathfinder.ChangeLoc(x, z, level, width, length, blocksRange, add)
		}
	case loc.LayerGroundDecor:
		if active == 1 {
			gm.Pathfinder.ChangeFloor(x, z, level, add)
		}
	}
	// LayerWallDecor: TS skips (GameMap.ts:326-340 has no WALL_DECOR branch).
}

// ChangeNPCCollision marks or clears an NPC's occupied tiles.
func (gm *GameMap) ChangeNPCCollision(size, x, z, level int, add bool) {
	gm.Pathfinder.ChangeNPC(x, z, level, size, add)
}

// ChangeBlockCollision marks or clears the hard npc-and-player block an
// entity writes. Renamed from ChangePlayerCollision by TS 8139461a
// (GameMap.ts:389-391 @1d25566c) — the flag stops both npcs and players.
func (gm *GameMap) ChangeBlockCollision(size, x, z, level int, add bool) {
	gm.Pathfinder.ChangeBlock(x, z, level, size, add)
}

// ChangePlayerOccCollision marks or clears a player's occupancy, the
// counterpart of ChangeNPCCollision. New at TS 8139461a
// (GameMap.ts:399-401 @1d25566c).
func (gm *GameMap) ChangePlayerOccCollision(size, x, z, level int, add bool) {
	gm.Pathfinder.ChangePlayerOcc(x, z, level, size, add)
}

// ChangeRoofCollision marks or clears a roof.
func (gm *GameMap) ChangeRoofCollision(x, z, level int, add bool) {
	gm.Pathfinder.ChangeRoof(x, z, level, add)
}

// CanTravel tests whether moving from (x, z, level) with the given offset
// (offsetX, offsetZ) to an adjacent tile is allowed under the given
// per-entity collision strategy. offsetX/offsetZ must be in {-1, 0, 1}.
// size is the entity's tile footprint width (1 for players and 1-tile NPCs).
// extraFlag is the entity's blockWalkFlag() (e.g. FlagBlockNpcAndPlayers
// combined with the occupancy flags for players and normal NPCs, FlagOpen for
// blocked NPCs).
// collisionType is the entity's getCollisionStrategy() (TypeNormal,
// TypeBlocked, TypeIndoors, TypeOutdoors).
//
// On a non-members world a step whose DESTINATION tile is outside the
// free-to-play area is refused before collision is consulted — TS
// GameMap.ts canTravel (GameMap.ts:440-445 @1d25566c):
//
//	if (!Environment.node.members && !World.gameMap.isFreeToPlay(x + offsetX, z + offsetZ)) {
//	    return false;
//	}
//	return rsmod.canTravel(level, x, z, offsetX, offsetZ, size, extraFlag, collision);
//
// The map loaders keep collision for the one-tile members strip that borders
// F2P (bordersFreeToPlay), so without this gate players and NPCs on an F2P
// world could walk onto those members tiles.
func (gm *GameMap) CanTravel(level, x, z, offsetX, offsetZ, size, extraFlag int, collisionType collision.Type) bool {
	if !gm.members && !gm.IsFreeToPlay(x+offsetX, z+offsetZ) {
		return false
	}
	return gm.Pathfinder.StepValidator.CanTravel(
		level, x, z, offsetX, offsetZ, size, extraFlag, collisionType,
	)
}

// Init reads map-pack files from cacheDir/server/maps/ and populates the collision map.
// Missing files and missing CSVs are treated as warnings, not errors.
func (gm *GameMap) Init(cacheDir string) error {
	mapsDir := filepath.Join(cacheDir, "server", "maps")

	// Load multimap and freemap CSVs (non-fatal if missing).
	if err := loadCsvMap(filepath.Join(mapsDir, "multiway.csv"), gm.multimap, gm.log); err != nil {
		gm.log.Warn("failed to load multiway.csv", "err", err)
	}
	if err := loadCsvMap(filepath.Join(mapsDir, "free2play.csv"), gm.freemap, gm.log); err != nil {
		gm.log.Warn("failed to load free2play.csv", "err", err)
	}

	// Enumerate m{X}_{Z} files and load each mapsquare.
	mMatches, err := filepath.Glob(filepath.Join(mapsDir, "m*_*"))
	if err != nil {
		return fmt.Errorf("glob mapsquare files: %w", err)
	}

	gm.sortByPackOrder(cacheDir, mMatches)

	loaded := 0
	for _, mPath := range mMatches {
		base := filepath.Base(mPath)
		if len(base) < 2 || base[0] != 'm' {
			continue
		}
		var sqX, sqZ int
		if _, err := fmt.Sscanf(base, "m%d_%d", &sqX, &sqZ); err != nil {
			gm.log.Warn("invalid mapsquare filename", "name", base, "err", err)
			continue
		}

		mData, err := os.ReadFile(mPath)
		if err != nil {
			gm.log.Warn("failed to read mapsquare data", "path", mPath, "err", err)
			continue
		}
		key := uint16((sqX << 8) | sqZ)
		gm.mData[key] = mData
		gm.loadGround(mData, sqX, sqZ)

		lPath := filepath.Join(mapsDir, fmt.Sprintf("l%d_%d", sqX, sqZ))
		if lData, err := os.ReadFile(lPath); err == nil {
			gm.lData[key] = lData
			gm.loadLocs(lData, sqX, sqZ)
		}
		nPath := filepath.Join(mapsDir, fmt.Sprintf("n%d_%d", sqX, sqZ))
		if nData, err := os.ReadFile(nPath); err == nil {
			gm.loadNPCs(nData, sqX, sqZ)
		}
		oPath := filepath.Join(mapsDir, fmt.Sprintf("o%d_%d", sqX, sqZ))
		if oData, err := os.ReadFile(oPath); err == nil {
			gm.loadObjs(oData, sqX, sqZ)
		}

		loaded++
	}

	gm.log.Info("game map loaded", "mapsquares", loaded)
	return nil
}

// sortByPackOrder puts the mapsquare files into the order Engine-TS loads
// them in.
//
// GameMap.init (GameMap.ts:66-80 @1d25566c) walks the entries of
// data/pack/.cache/maps-server.zip whose name starts with 'm', in the order
// the zip holds them. The packer fills that zip by walking the map pack in
// id order (tools/pack/map/Pack.js:227-234, 258: `for id in 0..MapPack.max`,
// names starting with 'm'), so the load order is ascending map-pack id of the
// land file — m40_55 (id 0) first, then m45_73, m45_74, m36_52, … for the
// pinned content. That order is observable: static npcs are added as each
// mapsquare loads, so it decides every static npc's nid — which the client is
// sent in NPC_INFO and sends back in OPNPC — and with it the order npcs are
// processed in each tick.
//
// goscape's packer writes one file per stream rather than a zip, so the
// order is recovered from the packed versionlist's map_index, which records
// each mapsquare's land-file id (tools/pack/versionlist/pack.ts:175-189).
// A cache without a versionlist, or a mapsquare missing from its map_index,
// keeps the file-name order the glob returned (unlisted mapsquares last).
func (gm *GameMap) sortByPackOrder(cacheDir string, mPaths []string) {
	versionlist, err := jagfile.LoadJagfile(filepath.Join(cacheDir, "client", "versionlist"))
	if err != nil {
		gm.log.Warn("no versionlist: loading mapsquares in file-name order, not map-pack order", "err", err)
		return
	}
	mapIndex, err := versionlist.Read("map_index")
	if err != nil || mapIndex == nil {
		gm.log.Warn("versionlist has no map_index: loading mapsquares in file-name order, not map-pack order", "err", err)
		return
	}
	landID := make(map[string]int, mapIndex.Length()/7)
	for range mapIndex.Length() / 7 {
		region := int(mapIndex.G2())
		land := int(mapIndex.G2())
		_ = mapIndex.G2() // loc file id
		_ = mapIndex.G1() // prefetch flag
		landID[fmt.Sprintf("m%d_%d", region>>8, region&0xff)] = land
	}
	rank := func(path string) int {
		if id, ok := landID[filepath.Base(path)]; ok {
			return id
		}
		return math.MaxInt
	}
	slices.SortStableFunc(mPaths, func(a, b string) int { return cmp.Compare(rank(a), rank(b)) })
}

// NpcSpawns returns the list of NPC spawn records collected during Init.
func (gm *GameMap) NpcSpawns() []NpcSpawn { return gm.npcSpawns }

// ObjSpawns returns the list of static-obj spawn records collected
// during Init. Returned slice is internal — do not mutate. NAI-151.
func (gm *GameMap) ObjSpawns() []ObjSpawn { return gm.objSpawns }

// StaticLocs returns the parsed static locs accumulated during Init.
// Pointers are stable for the lifetime of GameMap.
func (gm *GameMap) StaticLocs() []*entity.Loc { return gm.staticLocs }

// AddStaticLoc appends a pre-built loc to the static-loc list. Used by
// the Server at startup (indirectly via StaticLocs) and by tests that
// need to seed a synthetic map.
func (gm *GameMap) AddStaticLoc(loc *entity.Loc) {
	gm.staticLocs = append(gm.staticLocs, loc)
}

// LandBytes returns the raw (on-disk) bytes of m{X}_{Z}, or nil if unloaded.
func (gm *GameMap) LandBytes(mapX, mapZ int) []byte {
	return gm.mData[uint16((mapX<<8)|mapZ)]
}

// LocBytes returns the raw (on-disk) bytes of l{X}_{Z}, or nil if unloaded.
func (gm *GameMap) LocBytes(mapX, mapZ int) []byte {
	return gm.lData[uint16((mapX<<8)|mapZ)]
}

// SetLandBytesForTest seeds raw m{mapX}_{mapZ} bytes for tests that want
// to exercise serving without real cache files.
func (gm *GameMap) SetLandBytesForTest(mapX, mapZ int, b []byte) {
	gm.mData[uint16((mapX<<8)|mapZ)] = b
}

// SetLocBytesForTest seeds raw l{mapX}_{mapZ} bytes for tests.
func (gm *GameMap) SetLocBytesForTest(mapX, mapZ int, b []byte) {
	gm.lData[uint16((mapX<<8)|mapZ)] = b
}

// LoadObjsForTest exposes the unexported loadObjs parser for tests in
// downstream packages (modules/world). NAI-151.
func (gm *GameMap) LoadObjsForTest(data []byte, mapSquareX, mapSquareZ int) {
	gm.loadObjs(data, mapSquareX, mapSquareZ)
}

// SetFreeMapForTest flags the zone containing (x, z) as F2P. Mirrors
// the encoding used by gm.IsFreeToPlay → zoneIndex(x, z, 0). NAI-151.
func (gm *GameMap) SetFreeMapForTest(x, z int) {
	gm.freemap[zoneIndex(x, z, 0)] = true
}
