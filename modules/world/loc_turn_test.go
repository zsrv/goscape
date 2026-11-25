package world

import (
	"testing"

	entitypkg "github.com/zsrv/goscape/pkg/entity"
	"github.com/zsrv/goscape/pkg/gamemap"
	"github.com/zsrv/goscape/pkg/objtype"
	"github.com/zsrv/goscape/pkg/pathfinder/collision"
)

// newLocTurnTestServer is a fixture for tick-driven Loc.Turn tests.
// Wires gamemap + locTypes + zoneMap + tracker so AddLoc/ChangeLoc work end-to-end.
func newLocTurnTestServer(t *testing.T) *Server {
	s := newZoneTestServer(t)
	s.gamemap = gamemap.New(discardLogger())
	s.locTypes = &objtype.LocTypeConfigs{Configs: make([]*objtype.LocType, 200)}
	s.locTypes.Configs[100] = &objtype.LocType{
		ID: 100, BlockWalk: true, BlockRange: true,
	}
	s.locTypes.Configs[101] = &objtype.LocType{
		ID: 101, BlockWalk: false,
	}
	return s
}

func TestRevertLocSnapsToBaseInfoAndCollision(t *testing.T) {
	s := newLocTurnTestServer(t)
	loc := entitypkg.NewLoc(0, 3094, 3106, 1, 1, entitypkg.LifecycleRespawn, 100, 0, 0)
	s.AddLoc(loc, 0)
	s.ChangeLoc(loc, 101, loc.Shape(), loc.Angle(), 1)
	if s.gamemap.Pathfinder.Flags.IsFlagged(3094, 3106, 0, collision.FlagWallWest) {
		t.Fatal("setup: changed-to-101 should clear FlagWallWest")
	}
	if !loc.IsChanged() {
		t.Fatal("setup: loc should be IsChanged after Change")
	}
	s.RevertLoc(loc)
	if loc.IsChanged() {
		t.Error("after Revert, IsChanged must be false")
	}
	if loc.Type() != 100 {
		t.Errorf("after Revert, Type: got %d, want 100", loc.Type())
	}
	if !s.gamemap.Pathfinder.Flags.IsFlagged(3094, 3106, 0, collision.FlagWallWest) {
		t.Error("after Revert, FlagWallWest should be restored")
	}
}

// A duration of 5 acts on the 5th zone pass, the first of which is in the
// tick the duration was set (TS Loc.ts:54-57 countdown). See
// TestTurnLoc_CountdownFiresAtTPlusDMinus1 for the tick arithmetic.
func TestTurnLocDespawnFiresRemove(t *testing.T) {
	s := newLocTurnTestServer(t)
	s.currentTick = 100
	loc := entitypkg.NewLoc(0, 3094, 3106, 1, 1, entitypkg.LifecycleDespawn, 100, 0, 0)
	s.AddLoc(loc, 5) // despawns on the 5th zone pass

	turnLocPasses(s, loc, 5)

	if loc.IsActive {
		t.Error("after turnLoc DESPAWN at scheduled tick, IsActive must be false")
	}
}

func TestTurnLocRespawnChangedFiresRevert(t *testing.T) {
	s := newLocTurnTestServer(t)
	s.currentTick = 100
	loc := entitypkg.NewLoc(0, 3094, 3106, 1, 1, entitypkg.LifecycleRespawn, 100, 0, 0)
	s.AddLoc(loc, 0)
	s.ChangeLoc(loc, 101, loc.Shape(), loc.Angle(), 5) // reverts on the 5th zone pass

	turnLocPasses(s, loc, 5)

	if loc.IsChanged() {
		t.Error("after turnLoc RESPAWN+changed at scheduled tick, IsChanged must be false")
	}
	if loc.Type() != 100 {
		t.Errorf("after turnLoc Revert, Type: got %d, want 100", loc.Type())
	}
}

func TestTurnLocRespawnInactiveFiresAdd(t *testing.T) {
	s := newLocTurnTestServer(t)
	s.currentTick = 100
	loc := entitypkg.NewLoc(0, 3094, 3106, 1, 1, entitypkg.LifecycleRespawn, 100, 0, 0)
	s.AddLoc(loc, 0)
	s.RemoveLoc(loc, 5) // re-added on the 5th zone pass

	turnLocPasses(s, loc, 5)

	if !loc.IsActive {
		t.Error("after turnLoc RESPAWN+!active at scheduled tick, IsActive must be true (re-added)")
	}
}

func TestTurnLocBeforeScheduledTickIsNoOp(t *testing.T) {
	s := newLocTurnTestServer(t)
	s.currentTick = 100
	loc := entitypkg.NewLoc(0, 3094, 3106, 1, 1, entitypkg.LifecycleDespawn, 100, 0, 0)
	s.AddLoc(loc, 5)

	s.currentTick = 103
	s.turnLoc(loc, 103) // not the scheduled tick (105)

	if !loc.IsActive {
		t.Error("turnLoc before scheduled tick must be no-op")
	}
}

// TestProcessZonesFiresTurnLocAtScheduledTick drives the countdown through
// processZones: a duration of 3 set at tick 100 is decremented by the zone
// passes of ticks 100, 101 and 102 and acts on the last (T+D-1).
func TestProcessZonesFiresTurnLocAtScheduledTick(t *testing.T) {
	s := newLocTurnTestServer(t)
	s.currentTick = 100
	loc := entitypkg.NewLoc(0, 3094, 3106, 1, 1, entitypkg.LifecycleDespawn, 100, 0, 0)
	s.AddLoc(loc, 3)

	for _, tick := range []int{100, 101} {
		s.currentTick = tick
		s.processZones()
		if !loc.IsActive {
			t.Fatalf("loc must stay active at tick %d (acts at 102)", tick)
		}
	}
	s.currentTick = 102
	s.processZones()
	if loc.IsActive {
		t.Error("loc must be removed by the tick-102 zone pass")
	}
}

func TestProcessZonesSnapshotsBeforeIterating(t *testing.T) {
	// turnLoc → RemoveLoc → SetLifeCycle(-1, ..., nil) calls
	// tracker.Unregister mid-iteration. processZones must snapshot
	// to avoid undefined iteration over the modified list.
	s := newLocTurnTestServer(t)
	s.currentTick = 100
	for i := range 5 {
		loc := entitypkg.NewLoc(0, 3094+i, 3106, 1, 1, entitypkg.LifecycleDespawn, 100, 0, 0)
		s.AddLoc(loc, 1) // all schedule despawn at tick 101
	}

	s.currentTick = 101
	// Must not panic and must process all 5
	s.processZones()
}

// TestTurnLocRevertChangedStaticMapLoc is the smoke-equivalent unit
// test for the NAI-88 door-revert bug. Setup mirrors the production
// path: a static map loc (loaded via Zone.AddStaticLoc, never via
// Server.AddLoc) is changed by a script call, then the revert tick
// fires. Pre-NAI-89, this would mis-dispatch to AddLoc because the
// static-loc init path never set IsActive=true and Server.ChangeLoc
// didn't either.
func TestTurnLocRevertChangedStaticMapLoc(t *testing.T) {
	s := newLocTurnTestServer(t)
	s.currentTick = 100

	// Build a static map loc and inject it via Zone.AddStaticLoc to
	// mirror Server.populateStaticLocsIntoZones.
	loc := entitypkg.NewLoc(0, 3094, 3106, 1, 1, entitypkg.LifecycleRespawn, 100, 0, 0)
	z := s.zoneMap.Get(loc.Level, loc.X, loc.Z)
	z.AddStaticLoc(loc)
	if !loc.IsActive {
		t.Fatal("setup: AddStaticLoc must set IsActive=true (NAI-89 T1)")
	}

	// Script-driven change_loc with duration=5 schedules revert at tick 105.
	s.ChangeLoc(loc, 101, loc.Shape(), loc.Angle(), 5)
	if !loc.IsChanged() {
		t.Fatal("setup: ChangeLoc should have flipped IsChanged=true")
	}
	if !loc.IsActive {
		t.Fatal("setup: ChangeLoc must keep IsActive=true (NAI-89 T3)")
	}

	// Advance to the scheduled tick and dispatch.
	turnLocPasses(s, loc, 5)

	// Post-revert assertions.
	if loc.IsChanged() {
		t.Error("after turnLoc revert at scheduled tick, IsChanged must be false")
	}
	if loc.Type() != 100 {
		t.Errorf("after turnLoc revert, Type: got %d, want 100 (BaseInfo type)", loc.Type())
	}
	if !loc.IsActive {
		t.Error("after turnLoc revert, IsActive must remain true (TS Zone.changeLoc force-flip held through revert)")
	}
	if loc.LifecycleTick != -1 {
		t.Errorf("after turnLoc revert, LifecycleTick: got %d, want -1 (untracked)", loc.LifecycleTick)
	}
}

// turnLocPasses runs n zone passes for loc, the first in the CURRENT tick —
// TS processZones runs later in the same cycle that set the duration — and
// each further one a tick later. It leaves s.currentTick on the tick of the
// last pass.
func turnLocPasses(s *Server, loc *entitypkg.Loc, n int) {
	for i := range n {
		if i > 0 {
			s.currentTick++
		}
		s.turnLoc(loc, s.currentTick)
	}
}

// TestTurnLoc_CountdownFiresAtTPlusDMinus1 pins the timing of TS Loc.turn
// (Loc.ts:54-74 @9aadcec4): `--this.lifecycleTick` runs in World.processZones
// every tick from the tick the duration was set, and the loc acts when the
// count reaches 0 — at tick T+D-1 for a duration D set at tick T. goscape
// used to store T+D and compare with the current tick, acting one tick late
// (formerly DEVIATION-NAI-86-D-N86-4 / entity-base-1).
func TestTurnLoc_CountdownFiresAtTPlusDMinus1(t *testing.T) {
	s := newLocTurnTestServer(t)
	s.currentTick = 100
	loc := entitypkg.NewLoc(0, 3094, 3106, 1, 1, entitypkg.LifecycleDespawn, 100, 0, 0)
	s.AddLoc(loc, 5)

	for tick := 100; tick <= 103; tick++ {
		s.currentTick = tick
		s.processZones()
		if !loc.IsActive {
			t.Fatalf("loc removed at tick %d; a duration of 5 set at tick 100 acts at tick 104", tick)
		}
	}
	s.currentTick = 104
	s.processZones()
	if loc.IsActive {
		t.Error("loc still active after the tick-104 zone pass (T+D-1)")
	}
}

// TestTurnLoc_DurationOneActsTheSameTick: D = 1 reaches 0 on the first
// decrement, in the processZones of the tick it was set.
func TestTurnLoc_DurationOneActsTheSameTick(t *testing.T) {
	s := newLocTurnTestServer(t)
	s.currentTick = 100
	loc := entitypkg.NewLoc(0, 3094, 3106, 1, 1, entitypkg.LifecycleDespawn, 100, 0, 0)
	s.AddLoc(loc, 1)

	s.processZones()

	if loc.IsActive {
		t.Error("a duration-1 loc must be removed by the same tick's zone pass")
	}
}
