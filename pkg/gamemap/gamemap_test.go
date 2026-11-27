package gamemap

import (
	"bytes"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/zsrv/goscape/pkg/entity"
	"github.com/zsrv/goscape/pkg/io/jagfile"
	"github.com/zsrv/goscape/pkg/io/packet"
	"github.com/zsrv/goscape/pkg/objtype"
)

func discardLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func TestInitHandlesMissingDir(t *testing.T) {
	gm := New(discardLogger())
	err := gm.Init(t.TempDir())
	if err != nil {
		t.Errorf("Init on empty dir: got %v, want nil", err)
	}
}

func TestInitHandlesMissingCsv(t *testing.T) {
	tmp := t.TempDir()
	if err := os.MkdirAll(filepath.Join(tmp, "maps"), 0755); err != nil {
		t.Fatal(err)
	}
	gm := New(discardLogger())
	err := gm.Init(tmp)
	if err != nil {
		t.Errorf("Init with missing CSVs: got %v, want nil", err)
	}
	if gm.IsMulti(1000, 2000, 0) {
		t.Error("IsMulti should default false when multimap CSV missing")
	}
	if gm.IsFreeToPlay(1000, 2000) {
		t.Error("IsFreeToPlay should default false when freemap CSV missing")
	}
}

func TestInitLoadsCsvMaps(t *testing.T) {
	tmp := t.TempDir()
	mapsDir := filepath.Join(tmp, "server", "maps")
	if err := os.MkdirAll(mapsDir, 0755); err != nil {
		t.Fatal(err)
	}
	// Rows are "y_mx_mz_lx_lz" (TS GameMap.loadCsvMap, GameMap.ts:269-282),
	// NOT comma "level,x,z". multiway: zone at x=(46<<6)+40=2984, z=(61<<6)+8=3912.
	// free2play: zone at x=(47<<6)+32=3040, z=(47<<6)+32=3040.
	if err := os.WriteFile(filepath.Join(mapsDir, "multiway.csv"), []byte("// header\n0_46_61_40_8\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(mapsDir, "free2play.csv"), []byte("0_47_47_32_32\n"), 0644); err != nil {
		t.Fatal(err)
	}

	gm := New(discardLogger())
	if err := gm.Init(tmp); err != nil {
		t.Fatalf("Init: %v", err)
	}
	// Any tile within the 8×8 zone resolves true (zone-granularity keys).
	if !gm.IsMulti(2984, 3912, 0) {
		t.Error("expected (2984,3912,0) to be multi")
	}
	if !gm.IsMulti(2987, 3915, 0) {
		t.Error("expected (2987,3915,0) — same zone — to be multi")
	}
	if !gm.IsFreeToPlay(3040, 3040) {
		t.Error("expected (3040,3040) to be F2P")
	}
	// A tile outside the zone is unaffected.
	if gm.IsMulti(2976, 3912, 0) {
		t.Error("(2976,3912,0) is a different zone; must not be multi")
	}
}

func TestLoadNpcsParsesSpawns(t *testing.T) {
	tmp := t.TempDir()
	mapsDir := filepath.Join(tmp, "server", "maps") // matches Init's cacheDir/server/maps lookup
	if err := os.MkdirAll(mapsDir, 0755); err != nil {
		t.Fatal(err)
	}
	// Minimal m file (loadGround needs at least an opcode-0 byte).
	if err := os.WriteFile(filepath.Join(mapsDir, "m50_50"), []byte{0}, 0644); err != nil {
		t.Fatal(err)
	}

	// n50_50: one record at local (10, 20) level 0 with 2 spawns of types 100 and 200.
	// packed = (0<<12) | (10<<6) | 20 = 660 = 0x0294
	// Bytes: G2(packed)=0x02 0x94, G1(count)=0x02, G2(100)=0x00 0x64, G2(200)=0x00 0xC8
	nData := []byte{0x02, 0x94, 0x02, 0x00, 0x64, 0x00, 0xC8}
	if err := os.WriteFile(filepath.Join(mapsDir, "n50_50"), nData, 0644); err != nil {
		t.Fatal(err)
	}

	gm := New(discardLogger())
	gm.SetMembers(true) // members world: parse-only test, not exercising F2P gating
	if err := gm.Init(tmp); err != nil {
		t.Fatal(err)
	}

	spawns := gm.NpcSpawns()
	if len(spawns) != 2 {
		t.Fatalf("spawns: got %d, want 2 (got %+v)", len(spawns), spawns)
	}
	wantX, wantZ := 50*64+10, 50*64+20
	for i, want := range []int{100, 200} {
		if spawns[i].TypeID != want {
			t.Errorf("spawn[%d].TypeID: got %d, want %d", i, spawns[i].TypeID, want)
		}
		if spawns[i].X != wantX || spawns[i].Z != wantZ || spawns[i].Level != 0 {
			t.Errorf("spawn[%d] coords: got (%d,%d,%d), want (%d,%d,0)", i, spawns[i].X, spawns[i].Z, spawns[i].Level, wantX, wantZ)
		}
	}
}

func TestLoadNpcsLoadsFromServerMapsDirectory(t *testing.T) {
	// Pins that Init reads NPC spawn files from cacheDir/server/maps, mirroring
	// TS canonical at LostCityRS/Engine-TS/src/engine/GameMap.ts:63 ('data/pack/server/maps/').
	// The actual cache layout has n*_* and o*_* files only under server/maps/; client/maps/
	// has only m and l files (and they differ in content from server/maps/m,l). Reading from
	// the wrong directory leaves npcSpawns empty and NPCs never render in the client.
	tmp := t.TempDir()
	mapsDir := filepath.Join(tmp, "server", "maps")
	if err := os.MkdirAll(mapsDir, 0755); err != nil {
		t.Fatal(err)
	}
	// Minimal m file (loadGround needs at least an opcode-0 byte).
	if err := os.WriteFile(filepath.Join(mapsDir, "m50_50"), []byte{0}, 0644); err != nil {
		t.Fatal(err)
	}
	// n50_50: one record at local (10,20) level 0, count=1, type=100.
	// packed = (0<<12) | (10<<6) | 20 = 660 = 0x0294
	nData := []byte{0x02, 0x94, 0x01, 0x00, 0x64}
	if err := os.WriteFile(filepath.Join(mapsDir, "n50_50"), nData, 0644); err != nil {
		t.Fatal(err)
	}

	gm := New(discardLogger())
	gm.SetMembers(true) // members world: parse-only test, not exercising F2P gating
	if err := gm.Init(tmp); err != nil {
		t.Fatal(err)
	}

	spawns := gm.NpcSpawns()
	if len(spawns) != 1 {
		t.Fatalf("spawns count: got %d, want 1 (got %+v)", len(spawns), spawns)
	}
	wantX, wantZ := 50*64+10, 50*64+20
	if spawns[0].TypeID != 100 {
		t.Errorf("spawn[0].TypeID: got %d, want 100", spawns[0].TypeID)
	}
	if spawns[0].X != wantX || spawns[0].Z != wantZ || spawns[0].Level != 0 {
		t.Errorf("spawn[0] coords: got (%d,%d,%d), want (%d,%d,0)", spawns[0].X, spawns[0].Z, spawns[0].Level, wantX, wantZ)
	}
}

func TestGameMapRetainsRawBytes(t *testing.T) {
	dir := t.TempDir()
	mapsDir := filepath.Join(dir, "server", "maps")
	if err := os.MkdirAll(mapsDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(mapsDir, "m50_51"), []byte{0xDE, 0xAD}, 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(mapsDir, "l50_51"), []byte{0xBE, 0xEF}, 0644); err != nil {
		t.Fatal(err)
	}

	gm := New(discardLogger())
	if err := gm.Init(dir); err != nil {
		t.Fatal(err)
	}
	if got := gm.LandBytes(50, 51); !bytes.Equal(got, []byte{0xDE, 0xAD}) {
		t.Errorf("LandBytes: got %v, want [0xDE, 0xAD]", got)
	}
	if got := gm.LocBytes(50, 51); !bytes.Equal(got, []byte{0xBE, 0xEF}) {
		t.Errorf("LocBytes: got %v, want [0xBE, 0xEF]", got)
	}
	if gm.LandBytes(0, 0) != nil {
		t.Errorf("LandBytes(0,0) unloaded should return nil; got %v", gm.LandBytes(0, 0))
	}
}

func TestAddStaticLocPublicAPI(t *testing.T) {
	gm := New(discardLogger())
	loc := entity.NewLoc(0, 100, 200, 1, 1, entity.LifecycleRespawn, 42, 0, 0)
	gm.AddStaticLoc(loc)
	if got := gm.StaticLocs(); len(got) != 1 || got[0] != loc {
		t.Errorf("StaticLocs after Add: got %v, want [loc]", got)
	}
}

func TestLoadLocsParsesKnownFixture(t *testing.T) {
	// gsmarts(101)=0x65; gsmarts(200)=0x80 0xC8; info=(5<<2)|2=0x16.
	// coord packed = 199 = (level=0<<12) | (localX=3<<6) | (localZ=7).
	fixture := []byte{
		0x65,       // locID delta 101 -> locID = 100
		0x80, 0xC8, // coord delta 200 -> coord = 199
		0x16, // info: shape 5, angle 2
		0x00, // end inner
		0x00, // end outer
	}
	gm := New(discardLogger())
	gm.SetMembers(true) // members world: parse-only test, not exercising F2P gating
	gm.loadLocs(fixture, 50, 51)

	statics := gm.StaticLocs()
	if len(statics) != 1 {
		t.Fatalf("StaticLocs: got %d, want 1", len(statics))
	}
	loc := statics[0]
	if loc.Level != 0 {
		t.Errorf("Level: got %d, want 0", loc.Level)
	}
	if loc.X != 50*64+3 {
		t.Errorf("X: got %d, want %d", loc.X, 50*64+3)
	}
	if loc.Z != 51*64+7 {
		t.Errorf("Z: got %d, want %d", loc.Z, 51*64+7)
	}
	if loc.Type() != 100 {
		t.Errorf("Type: got %d, want 100", loc.Type())
	}
	if loc.Shape() != 5 {
		t.Errorf("Shape: got %d, want 5", loc.Shape())
	}
	if loc.Angle() != 2 {
		t.Errorf("Angle: got %d, want 2", loc.Angle())
	}
	if loc.Lifecycle != entity.LifecycleRespawn {
		t.Errorf("Lifecycle: got %v, want Respawn", loc.Lifecycle)
	}
}

func TestLoadLocsMultipleLocIDs(t *testing.T) {
	fixture := []byte{
		0x0B, // locID delta 11 -> locID = 10
		0x01, // coord delta 1 -> coord = 0
		0x00, // info
		0x00, // end inner
		0x0B, // locID delta 11 -> locID = 21
		0x01, // coord delta 1 -> coord = 0
		0x00, // info
		0x00, // end inner
		0x00, // end outer
	}
	gm := New(discardLogger())
	gm.SetMembers(true) // members world: parse-only test, not exercising F2P gating
	gm.loadLocs(fixture, 0, 0)
	if got := len(gm.StaticLocs()); got != 2 {
		t.Errorf("StaticLocs count: got %d, want 2", got)
	}
	if gm.StaticLocs()[0].Type() != 10 {
		t.Errorf("first loc type: got %d, want 10", gm.StaticLocs()[0].Type())
	}
	if gm.StaticLocs()[1].Type() != 21 {
		t.Errorf("second loc type: got %d, want 21", gm.StaticLocs()[1].Type())
	}
}

func TestLoadLocsEmptyFile(t *testing.T) {
	defer func() {
		if r := recover(); r != nil {
			t.Errorf("loadLocs panicked on empty input: %v", r)
		}
	}()
	gm := New(discardLogger())
	gm.loadLocs([]byte{}, 0, 0)
	if got := len(gm.StaticLocs()); got != 0 {
		t.Errorf("empty input should produce 0 locs; got %d", got)
	}
}

func TestSetMulti(t *testing.T) {
	gm := New(discardLogger())
	if gm.IsMulti(3094, 3107, 0) {
		t.Fatalf("pre-set: IsMulti(3094,3107,0) = true, want false (fresh GameMap)")
	}
	gm.SetMulti(3094, 3107, 0, true)
	if !gm.IsMulti(3094, 3107, 0) {
		t.Errorf("post-set: IsMulti(3094,3107,0) = false, want true")
	}
	// Keys are zone-granular (x>>3, z>>3): another tile in the SAME 8×8 zone
	// (x∈[3088,3095], z∈[3104,3111]) is also multi.
	if !gm.IsMulti(3095, 3111, 0) {
		t.Errorf("same-zone coord: IsMulti(3095,3111,0) = false, want true")
	}
	// A tile in a different zone must remain unaffected.
	if gm.IsMulti(3096, 3107, 0) {
		t.Errorf("other-zone coord: IsMulti(3096,3107,0) = true, want false")
	}
	// Clearing works.
	gm.SetMulti(3094, 3107, 0, false)
	if gm.IsMulti(3094, 3107, 0) {
		t.Errorf("post-clear: IsMulti(3094,3107,0) = true, want false")
	}
}

func TestObjSpawnsDefaultEmpty(t *testing.T) {
	gm := New(discardLogger())
	if len(gm.ObjSpawns()) != 0 {
		t.Errorf("ObjSpawns: fresh GameMap should return empty slice; got %d", len(gm.ObjSpawns()))
	}
}

func TestSetMembersAcceptsTrue(t *testing.T) {
	gm := New(discardLogger())
	gm.SetMembers(true)
	if !gm.members {
		t.Error("SetMembers(true) should set gm.members=true")
	}
}

// A fresh GameMap is a members world, like the world.node-members flag and TS
// Environment.node.members. The flag gates CanTravel as well as the loaders,
// so an F2P default with an empty free map would refuse every step.
func TestSetMembersDefaultsTrue(t *testing.T) {
	gm := New(discardLogger())
	if !gm.members {
		t.Error("fresh GameMap should default members=true")
	}
	gm.SetMembers(false)
	if gm.members {
		t.Error("SetMembers(false) should set gm.members=false")
	}
}

func TestSetObjTypesAcceptsConfigs(t *testing.T) {
	gm := New(discardLogger())
	cfgs := &objtype.ObjTypeConfigs{Configs: []*objtype.ObjType{nil}}
	gm.SetObjTypes(cfgs)
	if gm.objTypes != cfgs {
		t.Error("SetObjTypes should store the supplied pointer")
	}
}

// writePackOrderCache builds a cache with four empty mapsquares, each holding
// one npc whose type id tells the mapsquares apart, and — when landIDs is
// non-nil — a versionlist whose map_index gives each mapsquare the land-file
// id from landIDs.
func writePackOrderCache(t *testing.T, landIDs map[[2]int]int) string {
	t.Helper()
	cacheDir := t.TempDir()
	mapsDir := filepath.Join(cacheDir, "server", "maps")
	if err := os.MkdirAll(mapsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	squares := [][2]int{{36, 52}, {40, 55}, {45, 73}, {45, 74}}
	for i, sq := range squares {
		name := fmt.Sprintf("%d_%d", sq[0], sq[1])
		if err := os.WriteFile(filepath.Join(mapsDir, "m"+name), nil, 0o644); err != nil {
			t.Fatal(err)
		}
		// n-file: g2 packed local coord (level 0, 1, 1), g1 count, g2 type id.
		npc := []byte{0, 1<<6 | 1, 1, 0, byte(100 + i)}
		if err := os.WriteFile(filepath.Join(mapsDir, "n"+name), npc, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if landIDs == nil {
		return cacheDir
	}
	mapIndex := packet.NewPacket(nil)
	// tools/pack/versionlist/pack.ts:175-189 walks mapX then mapZ ascending.
	for _, sq := range squares {
		land := landIDs[sq]
		mapIndex.P2(uint16(sq[0]<<8 | sq[1]))
		mapIndex.P2(uint16(land))
		mapIndex.P2(uint16(land + 1))
		mapIndex.P1(0)
	}
	versionlist := jagfile.NewEmptyJagfile(false)
	versionlist.Write("map_index", mapIndex)
	if err := os.MkdirAll(filepath.Join(cacheDir, "client"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := versionlist.Save(filepath.Join(cacheDir, "client", "versionlist")); err != nil {
		t.Fatal(err)
	}
	return cacheDir
}

func npcSpawnTypes(gm *GameMap) []int {
	var ids []int
	for _, sp := range gm.NpcSpawns() {
		ids = append(ids, sp.TypeID)
	}
	return ids
}

// Mapsquares load in map-pack id order, not file-name order: Engine-TS
// GameMap.init walks maps-server.zip, which the packer fills by map-pack id
// (GameMap.ts:66-80, tools/pack/map/Pack.js:227-234 @1d25566c). The ids here
// are the pinned content's own: pack/map.pack begins 0=m40_55, 2=m45_73,
// 4=m45_74, 6=m36_52. Static npcs are added as each mapsquare loads, so this
// order is the order of their nids.
//
// Confirmed by RUNNING both servers on the pinned content: before this order
// was applied the two disagreed on every static npc's nid; with it, the
// NPC_INFO packets of a fresh login are byte-identical.
func TestInitLoadsMapsquaresInMapPackOrder(t *testing.T) {
	cacheDir := writePackOrderCache(t, map[[2]int]int{{40, 55}: 0, {45, 73}: 2, {45, 74}: 4, {36, 52}: 6})
	gm := New(discardLogger())
	if err := gm.Init(cacheDir); err != nil {
		t.Fatal(err)
	}
	// type ids: 36_52=100, 40_55=101, 45_73=102, 45_74=103
	want := []int{101, 102, 103, 100}
	if got := npcSpawnTypes(gm); !slices.Equal(got, want) {
		t.Fatalf("npc spawn order %v, want %v (map-pack id order)", got, want)
	}
}

// Without a versionlist there is nothing to recover the pack order from; the
// mapsquares load in file-name order, as before.
func TestInitFallsBackToFileNameOrder(t *testing.T) {
	cacheDir := writePackOrderCache(t, nil)
	gm := New(discardLogger())
	if err := gm.Init(cacheDir); err != nil {
		t.Fatal(err)
	}
	want := []int{100, 101, 102, 103}
	if got := npcSpawnTypes(gm); !slices.Equal(got, want) {
		t.Fatalf("npc spawn order %v, want %v (file-name order)", got, want)
	}
}
