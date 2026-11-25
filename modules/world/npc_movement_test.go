package world

import (
	"slices"
	"testing"

	"github.com/zsrv/goscape/pkg/objtype"
)

// NAI-82: TS Npc.updateMovement at Engine-TS/.../Npc.ts:362-366 writes
// lastMovement = World.currentTick + 1 when the NPC's position changed
// this tick. Read by AI_ARRIVEDELAY / AI_TARGETMOVED (deferred — see
// NAI-82 spec §6.1).
func TestNpcUpdateMovementWritesLastMovementOnStep(t *testing.T) {
	s := newTestServer(t)
	s.currentTick = 50

	n := newTestNpc(1)
	n.server = s
	n.x, n.z, n.level = 3094, 3106, 0
	n.resetPathingEntity() // end of the previous tick: WALK speed, lastTick snapshot
	n.QueueWaypoint(3094, 3107)

	moved := n.updateMovement(s)

	if !moved {
		t.Fatalf("updateMovement: got false, want true (one step queued)")
	}
	if n.x != 3094 || n.z != 3107 {
		t.Fatalf("position: got (%d,%d), want (3094,3107)", n.x, n.z)
	}
	if n.lastMovement != 51 {
		t.Errorf("lastMovement: got %d, want 51 (currentTick + 1)", n.lastMovement)
	}
}

// NAI-82: stationary tick (no waypoint) leaves lastMovement untouched.
func TestNpcUpdateMovementSkipsLastMovementWhenStationary(t *testing.T) {
	s := newTestServer(t)
	s.currentTick = 50

	n := newTestNpc(1)
	n.server = s
	n.x, n.z, n.level = 3094, 3106, 0
	n.lastTickX, n.lastTickZ = n.x, n.z
	n.waypointIndex = -1

	moved := n.updateMovement(s)

	if moved {
		t.Errorf("updateMovement: got true, want false (no waypoint = no step)")
	}
	if n.lastMovement != 0 {
		t.Errorf("lastMovement: got %d, want 0 (unchanged from zero-value)", n.lastMovement)
	}
}

// TestNpcQueueWaypointsReversesInputOrder is the Npc-side analogue of
// TestQueueWaypointsReversesInputOrder. Per Engine-TS PathingEntity.ts:248-254,
// the reverse-copy semantic is shared between Player and Npc (both inherit
// queueWaypoints from PathingEntity in TS).
func TestNpcQueueWaypointsReversesInputOrder(t *testing.T) {
	n := newTestNpc(1)

	a := packTestCoord(0, 3100, 3100) // first_step
	b := packTestCoord(0, 3105, 3105) // mid
	c := packTestCoord(0, 3110, 3110) // dest
	n.queueWaypoints([]int{a, b, c})

	if n.waypointIndex != 2 {
		t.Errorf("waypointIndex: got %d, want 2 (n-1)", n.waypointIndex)
	}
	if n.waypoints[0] != c {
		t.Errorf("waypoints[0]: got 0x%X, want 0x%X (= packed[2] = dest)", n.waypoints[0], c)
	}
	if n.waypoints[1] != b {
		t.Errorf("waypoints[1]: got 0x%X, want 0x%X (= packed[1] = mid)", n.waypoints[1], b)
	}
	if n.waypoints[2] != a {
		t.Errorf("waypoints[2]: got 0x%X, want 0x%X (= packed[0] = first_step)", n.waypoints[2], a)
	}
}

// TestNpcStepOnceFollowsDirectionChangePoints is the Npc-side regression
// pin for NAI-101. Mirror of TestStepOnceFollowsDirectionChangePoints.
//
// NPC at (3094, 3106). Route N to (3094, 3110), then E to (3097, 3110).
// Pre-fix Face from (3094, 3106) to dest (3097, 3110) returns NE diagonal,
// skipping the mid waypoint. Post-fix iterates first_step → mid → dest.
func TestNpcStepOnceFollowsDirectionChangePoints(t *testing.T) {
	s := newTestServer(t)

	n := newTestNpc(1)
	n.server = s
	n.x, n.z, n.level = 3094, 3106, 0
	n.resetPathingEntity() // end of the previous tick: WALK speed, lastTick snapshot

	firstStep := packTestCoord(0, 3094, 3107)
	mid := packTestCoord(0, 3094, 3110)
	dest := packTestCoord(0, 3097, 3110)
	n.queueWaypoints([]int{firstStep, mid, dest})

	// One updateMovement tick should step N (toward first_step), not NE.
	moved := n.updateMovement(s)
	if !moved {
		t.Fatalf("updateMovement: got false, want true (one step queued)")
	}
	if n.x != 3094 || n.z != 3107 {
		t.Fatalf("tick 1: got (%d,%d), want (3094,3107) [N step toward first_step]; "+
			"pre-fix bug heads NE toward dest", n.x, n.z)
	}
}

// movementTestNpc returns an npc standing at (3094, 3106) as it is at the
// start of a tick after its first: default speed, no step taken, lastTick
// equal to its position.
func movementTestNpc(t *testing.T) (*Server, *Npc) {
	t.Helper()
	s := newTestServer(t)
	n := newTestNpc(1)
	n.server = s
	n.x, n.z, n.level = 3094, 3106, 0
	n.resetPathingEntity()
	return s, n
}

// TestNpcUpdateMovement_InstantSpeedDoesNotWalk pins the INSTANT gate.
// PathingEntity.processMovement returns at once for a STATIONARY or INSTANT
// speed (PathingEntity.ts:138-140 @9aadcec4); Npc.updateMovement leaves an
// INSTANT speed alone (Npc.ts:346-348); and only the end-of-tick
// resetPathingEntity puts the default back (PathingEntity.ts:581).
//
// INSTANT is the speed every PathingEntity is constructed with (L38) and the
// one teleport() sets when the level changes (L315-318). So an npc does not
// walk on the turn it is created in, nor on the tick it jumped levels.
// goscape's updateMovement never looked at the speed.
func TestNpcUpdateMovement_InstantSpeedDoesNotWalk(t *testing.T) {
	t.Run("a new npc", func(t *testing.T) {
		s := newTestServer(t)
		n := newTestNpc(1)
		n.server = s
		if n.moveSpeed != MoveSpeedInstant {
			t.Fatalf("a new npc's speed: got %d, want INSTANT", n.moveSpeed)
		}
		n.QueueWaypoint(n.x, n.z+3)

		n.updateMovement(s)
		if n.x != 3094 || n.z != 3106 || n.walkDir != -1 {
			t.Errorf("first turn: at (%d,%d) walkDir=%d, want (3094,3106) and -1: an INSTANT npc does not walk", n.x, n.z, n.walkDir)
		}
		if n.moveSpeed != MoveSpeedInstant {
			t.Errorf("speed after updateMovement: got %d, want INSTANT kept", n.moveSpeed)
		}
		if n.waypointIndex == -1 {
			t.Error("the waypoint was consumed; want it kept for the next tick")
		}

		n.resetPathingEntity() // end of tick
		if n.moveSpeed != MoveSpeedWalk {
			t.Fatalf("speed after the end-of-tick reset: got %d, want WALK", n.moveSpeed)
		}
		if !n.updateMovement(s) || n.z != 3107 {
			t.Errorf("next tick: at (%d,%d), want one step north to (3094,3107)", n.x, n.z)
		}
	})

	t.Run("the tick of a level-changing teleport", func(t *testing.T) {
		s, n := movementTestNpc(t)
		n.Teleport(3094, 3106, 1)
		if n.moveSpeed != MoveSpeedInstant {
			t.Fatalf("speed after a level-changing teleport: got %d, want INSTANT", n.moveSpeed)
		}
		n.QueueWaypoint(3094, 3109)

		n.updateMovement(s)
		if n.x != 3094 || n.z != 3106 {
			t.Errorf("at (%d,%d), want (3094,3106): no walking on the tick of the jump", n.x, n.z)
		}
	})

	t.Run("a same-level teleport does not stop the walk", func(t *testing.T) {
		s, n := movementTestNpc(t)
		n.Teleport(3095, 3106, 0)
		n.QueueWaypoint(3095, 3109)

		// The return value is "position changed this tick".
		if !n.updateMovement(s) || n.x != 3095 || n.z != 3107 {
			t.Errorf("at (%d,%d), want (3095,3107): teleported, then one step north", n.x, n.z)
		}
	})
}

// TestNpcUpdateMovement_ReturnsPositionChangedThisTick pins the return value
// (Npc.ts:365-370 @9aadcec4): `this.lastTickX !== this.x || this.lastTickZ
// !== this.z` — true for an npc that was teleported earlier in the tick and
// has nowhere to walk, false for one that has not moved.
func TestNpcUpdateMovement_ReturnsPositionChangedThisTick(t *testing.T) {
	s, n := movementTestNpc(t)
	if n.updateMovement(s) {
		t.Error("no waypoint, not moved: got true, want false")
	}

	s.currentTick = 50
	n.wanderCounter = 9
	n.Teleport(3096, 3106, 0)
	if !n.updateMovement(s) {
		t.Error("no waypoint, teleported this tick: got false, want true")
	}
	if n.lastMovement != 51 || n.wanderCounter != 0 {
		t.Errorf("lastMovement=%d wanderCounter=%d, want 51 and 0", n.lastMovement, n.wanderCounter)
	}
}

// TestNpcUpdateMovement_OneStepPerTick pins `else if (this.walkDir === -1)`
// (PathingEntity.ts:146 @9aadcec4): once a step has been taken this tick a
// further processMovement takes none, and walkDir keeps the direction the
// npc info block will report. goscape stepped on every call and overwrote
// walkDir; with no waypoint left, or for a NOMOVE type, it also reset
// walkDir to -1, erasing a step already taken.
func TestNpcUpdateMovement_OneStepPerTick(t *testing.T) {
	s, n := movementTestNpc(t)
	n.QueueWaypoint(3094, 3110)

	n.updateMovement(s)
	if n.z != 3107 {
		t.Fatalf("first call: z=%d, want 3107", n.z)
	}
	dir := n.walkDir

	n.updateMovement(s)
	if n.z != 3107 || n.walkDir != dir {
		t.Errorf("second call the same tick: z=%d walkDir=%d, want 3107 and %d", n.z, n.walkDir, dir)
	}

	// With the waypoints gone the direction is still the tick's.
	n.waypointIndex = -1
	n.updateMovement(s)
	if n.walkDir != dir {
		t.Errorf("no waypoints: walkDir=%d, want %d kept until the end-of-tick reset", n.walkDir, dir)
	}

	// A type change to NOMOVE mid-tick: `return false`, nothing else.
	n.typ = &objtype.NpcType{MoveRestrict: int(MoveRestrictNoMove)}
	if n.updateMovement(s) {
		t.Error("NOMOVE: got true, want false")
	}
	if n.walkDir != dir {
		t.Errorf("NOMOVE: walkDir=%d, want %d kept", n.walkDir, dir)
	}

	n.resetPathingEntity()
	if n.walkDir != -1 {
		t.Errorf("after the end-of-tick reset: walkDir=%d, want -1", n.walkDir)
	}
}

// TestNpcUpdateMovement_SpeedGoesBackToWalk pins Npc.ts:346-348 @9aadcec4:
// `if (this.moveSpeed !== MoveSpeed.INSTANT) this.moveSpeed =
// this.defaultMoveSpeed()` — WALK. Whatever non-INSTANT speed an npc was
// given, it walks: one step, no run step.
func TestNpcUpdateMovement_SpeedGoesBackToWalk(t *testing.T) {
	s, n := movementTestNpc(t)
	n.moveSpeed = MoveSpeedRun
	n.QueueWaypoint(3094, 3110)

	n.updateMovement(s)

	if n.moveSpeed != MoveSpeedWalk {
		t.Errorf("speed: got %d, want WALK", n.moveSpeed)
	}
	if n.z != 3107 || n.runDir != -1 {
		t.Errorf("z=%d runDir=%d, want 3107 and -1 (one walk step)", n.z, n.runDir)
	}
}

// TestNpcProcessMovement_Crawl pins the CRAWL arm (PathingEntity.ts:141-145
// @9aadcec4): lastCrawl flips on every call and a step is taken on the
// calls that flip it to true — every other tick.
func TestNpcProcessMovement_Crawl(t *testing.T) {
	s, n := movementTestNpc(t)
	n.QueueWaypoint(3094, 3110)

	var zs []int
	for range 4 {
		n.moveSpeed = MoveSpeedCrawl
		n.processMovement(s)
		zs = append(zs, n.z)
		n.resetPathingEntity()
	}
	if want := []int{3107, 3107, 3108, 3108}; !slices.Equal(zs, want) {
		t.Errorf("z after each of four ticks: got %v, want %v", zs, want)
	}

	// STATIONARY: nothing, and "not processed".
	n.moveSpeed = MoveSpeedStationary
	if n.processMovement(s) || n.z != 3108 {
		t.Errorf("STATIONARY: z=%d, want 3108 and false", n.z)
	}
}
