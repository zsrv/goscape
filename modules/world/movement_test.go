package world

import (
	"testing"

	"github.com/zsrv/goscape/pkg/coordgrid"
	"github.com/zsrv/goscape/pkg/gamemap"
	gameclient "github.com/zsrv/goscape/pkg/io/protocol/game/client"
	"github.com/zsrv/goscape/pkg/pathfinder/collision"
)

func TestQueueWaypointSetsFirstEntry(t *testing.T) {
	p, _ := newTestPlayer(t)
	p.x, p.z, p.level = 3094, 3106, 0

	p.queueWaypoint(3100, 3110)

	if p.waypointIndex != 0 {
		t.Errorf("waypointIndex: got %d, want 0", p.waypointIndex)
	}
	if p.waypoints[0] == 0 {
		t.Error("waypoints[0] should be set")
	}
}

func TestQueueWaypointsReplacesExisting(t *testing.T) {
	p, _ := newTestPlayer(t)
	p.x, p.z, p.level = 3094, 3106, 0

	first := []int{packTestCoord(0, 3100, 3110)}
	second := []int{packTestCoord(0, 3200, 3210), packTestCoord(0, 3205, 3215)}

	p.queueWaypoints(first)
	if p.waypointIndex != 0 {
		t.Errorf("after first queueWaypoints, waypointIndex = %d, want 0", p.waypointIndex)
	}

	p.queueWaypoints(second)
	if p.waypointIndex != 1 {
		t.Errorf("after second queueWaypoints (2 entries), waypointIndex = %d, want 1", p.waypointIndex)
	}
}

func packTestCoord(level, x, z int) int {
	return (z & 0x3fff) | ((x & 0x3fff) << 14) | ((level & 0x3) << 28)
}

func TestResolveMovementAdvancesOneTileWalking(t *testing.T) {
	p, _ := newTestPlayer(t)
	p.x, p.z, p.level = 3094, 3106, 0
	p.moveSpeed = MoveSpeedWalk
	p.queueWaypoint(3094, 3107)

	p.resolveMovement()

	if p.z != 3107 {
		t.Errorf("after walk step z: got %d, want 3107", p.z)
	}
	if p.walkDir == -1 {
		t.Error("walkDir should be set after a step")
	}
	if p.runDir != -1 {
		t.Errorf("runDir: got %d, want -1 (walking)", p.runDir)
	}
	if p.stepsTaken != 1 {
		t.Errorf("stepsTaken: got %d, want 1", p.stepsTaken)
	}
}

func TestResolveMovementAdvancesTwoTilesRunning(t *testing.T) {
	p, _ := newTestPlayer(t)
	p.x, p.z, p.level = 3094, 3106, 0
	p.run = 1
	p.runanim = 0
	p.moveSpeed = MoveSpeedWalk // bridge input; bridge will elevate to Run
	p.runenergy = 10000
	p.waypoints[0] = packTestCoord(0, 3094, 3108)
	p.waypointIndex = 0

	p.resolveMovement()

	if p.z != 3108 {
		t.Errorf("after run z: got %d, want 3108 (two steps)", p.z)
	}
	if p.walkDir == -1 {
		t.Error("walkDir should be set")
	}
	if p.runDir == -1 {
		t.Error("runDir should be set when running")
	}
}

func TestResolveMovementNoPathClearsDirections(t *testing.T) {
	p, _ := newTestPlayer(t)
	p.waypointIndex = -1
	p.walkDir = 5
	p.runDir = 3

	p.resolveMovement()

	if p.walkDir != -1 {
		t.Errorf("walkDir with no path: got %d, want -1", p.walkDir)
	}
	if p.runDir != -1 {
		t.Errorf("runDir with no path: got %d, want -1", p.runDir)
	}
}

// TestQueueWaypointsSetsAllowRepath pins the f0ccbe8a contract
// (PathingEntity.ts:255-273): queueWaypoint AND queueWaypoints reset
// allowRepath to BEFOREDEST unconditionally — including on empty input
// (the MoveClick click-own-tile arm relies on queueWaypoints([]) followed
// by an explicit setAllowRepath(NONE)).
//
// Replaces the retired pathToMoveClick pins — f0ccbe8a deleted
// pathToMoveClick; move clicks now queueWaypoints directly in the handler.
func TestQueueWaypointsSetsAllowRepath(t *testing.T) {
	p, _ := newTestPlayer(t)
	p.x, p.z, p.level = 3094, 3106, 0

	p.allowRepath = AllowRepathNone
	p.queueWaypoint(3100, 3110)
	if p.allowRepath != AllowRepathBeforeDest {
		t.Errorf("queueWaypoint allowRepath: got %v, want BEFOREDEST", p.allowRepath)
	}

	p.allowRepath = AllowRepathNone
	p.queueWaypoints([]int{packTestCoord(0, 3100, 3110)})
	if p.allowRepath != AllowRepathBeforeDest {
		t.Errorf("queueWaypoints allowRepath: got %v, want BEFOREDEST", p.allowRepath)
	}

	// Empty input: clears the path but still resets allowRepath.
	p.allowRepath = AllowRepathNone
	p.queueWaypoints(nil)
	if p.waypointIndex != -1 {
		t.Errorf("queueWaypoints(nil) waypointIndex: got %d, want -1", p.waypointIndex)
	}
	if p.allowRepath != AllowRepathBeforeDest {
		t.Errorf("queueWaypoints(nil) allowRepath: got %v, want BEFOREDEST", p.allowRepath)
	}
}

func TestMoveGameClickAdvancesPlayer(t *testing.T) {
	enc, dec := isaacPair([4]uint32{1, 2, 3, 4})
	p, _ := newTestPlayer(t)
	p.client.decryptor = dec
	p.client.encryptor = enc
	s := newTestServer(t)
	p.client.server = s
	p.x, p.z, p.level = 3094, 3106, 0
	p.moveSpeed = MoveSpeedWalk

	// MOVE_GAMECLICK: opcode 63 (244), 1-byte length prefix.
	// Payload: ctrlHeld(1) + startX G2(2) + startZ G2(2) = 5 bytes
	// Move to (3094, 3107) — one tile north.
	payload := []byte{
		0,          // ctrlHeld
		0x0C, 0x16, // startX = 3094
		0x0C, 0x23, // startZ = 3107
	}
	buf := []byte{encryptOpcode(enc, gameclient.OpcMoveGameClick), byte(len(payload))}
	buf = append(buf, payload...)
	p.client.in.Write(buf)

	p.processIn(0)

	if p.waypointIndex < 0 {
		t.Fatal("move click should have queued a waypoint")
	}

	p.resolveMovement()

	if p.z != 3107 {
		t.Errorf("after tick, z: got %d, want 3107", p.z)
	}
}

func TestPlayerStepCrossZoneRefreshSubscription(t *testing.T) {
	s := newTestServer(t)
	c, _ := newTestClient(t)
	p := newPlayer(c)
	p.client.server = s
	// Start in zone (399, 400) at (3199, 3200).
	p.x, p.z, p.level = 3199, 3200, 0
	if err := s.addPlayer(p); err != nil {
		t.Fatalf("addPlayer: %v", err)
	}
	// Queue a step east into zone (400, 400).
	p.queueWaypoint(3200, 3200)
	if dir := p.validateAndAdvanceStep(); dir == -1 {
		t.Fatal("validateAndAdvanceStep: got -1, want a step direction")
	}
	prevZ := s.zoneMap.Get(0, 3199, 3200)
	newZ := s.zoneMap.Get(0, 3200, 3200)
	if prevZ.PlayersCount() != 0 {
		t.Errorf("prev zone PlayersCount: got %d, want 0", prevZ.PlayersCount())
	}
	if newZ.PlayersCount() != 1 {
		t.Errorf("new zone PlayersCount: got %d, want 1", newZ.PlayersCount())
	}
}

// TestResetMasks_RecordsMovementBookkeeping pins where TS keeps the per-tick
// movement bookkeeping: PathingEntity.resetPathingEntity, at tick END
// (PathingEntity.ts:589-598 @2e3bcf43) —
//
//	this.walkDir = -1; this.runDir = -1;
//	this.lastTickX = this.x; this.lastTickZ = this.z; this.lastLevel = this.level;
//	this.stepsTaken = 0;
//
// — and NOT at the top of updateMovement, where goscape used to do it.
func TestResetMasks_RecordsMovementBookkeeping(t *testing.T) {
	p, _ := newTestPlayer(t)
	p.x, p.z, p.level = 3094, 3106, 1
	p.lastTickX, p.lastTickZ, p.lastLevel = 1, 2, 0
	p.stepsTaken = 2
	p.walkDir, p.runDir = 3, 4

	// resolveMovement leaves all of it alone (no waypoints: nothing to do).
	p.resolveMovement()
	if p.stepsTaken != 2 || p.lastTickX != 1 || p.lastTickZ != 2 || p.lastLevel != 0 {
		t.Errorf("resolveMovement touched the bookkeeping: stepsTaken=%d lastTick=(%d,%d,%d)",
			p.stepsTaken, p.lastTickX, p.lastTickZ, p.lastLevel)
	}

	p.ResetMasks()
	if p.stepsTaken != 0 {
		t.Errorf("stepsTaken: got %d, want 0", p.stepsTaken)
	}
	if p.lastTickX != 3094 || p.lastTickZ != 3106 || p.lastLevel != 1 {
		t.Errorf("lastTick: got (%d,%d,%d), want (3094,3106,1)", p.lastTickX, p.lastTickZ, p.lastLevel)
	}
	if p.walkDir != -1 || p.runDir != -1 {
		t.Errorf("walkDir/runDir: got (%d,%d), want (-1,-1)", p.walkDir, p.runDir)
	}
}

// TestValidateDistanceWalked_SeesTeleportBeforeMovement is the consequence:
// a teleport earlier in the player's turn (queue, timer, op script) is
// measured against the position the tick STARTED at, so the >2-tile
// displacement is sent as a jump. With lastTick re-read at the top of
// resolveMovement — after the teleport — the distance came out as zero.
func TestValidateDistanceWalked_SeesTeleportBeforeMovement(t *testing.T) {
	p, _ := newTestPlayer(t)
	p.x, p.z, p.level = 3200, 3200, 0
	p.ResetMasks() // end of the previous tick

	p.x, p.z = 3210, 3200 // a script moves the player this tick, without flagging a jump
	p.resolveMovement()
	p.validateDistanceWalked()

	if !p.jump {
		t.Error("jump not set for a 10-tile displacement within one tick")
	}
}

func TestPlayerStepIntraZoneNoSubscriptionChange(t *testing.T) {
	s := newTestServer(t)
	c, _ := newTestClient(t)
	p := newPlayer(c)
	p.client.server = s
	// Start at (3200, 3200) zone (400, 400). Step to (3201, 3201) — same zone.
	p.x, p.z, p.level = 3200, 3200, 0
	if err := s.addPlayer(p); err != nil {
		t.Fatalf("addPlayer: %v", err)
	}
	p.queueWaypoint(3201, 3201)
	if dir := p.validateAndAdvanceStep(); dir == -1 {
		t.Fatal("validateAndAdvanceStep: got -1, want a step direction")
	}
	z := s.zoneMap.Get(0, 3200, 3200)
	if z.PlayersCount() != 1 {
		t.Errorf("intra-zone step PlayersCount: got %d, want 1", z.PlayersCount())
	}
}

// NAI-82: TS Player.processMovement at Engine-TS/.../Player.ts:675-677
// writes lastMovement = World.currentTick + 1 whenever stepsTaken > 0
// after the tick's movement resolves. Read by P_ARRIVEDELAY's gate.
func TestResolveMovementWritesLastMovementOnStep(t *testing.T) {
	p, _ := newTestPlayer(t)
	s := newTestServer(t)
	p.client.server = s
	s.currentTick = 50

	p.x, p.z, p.level = 3094, 3106, 0
	p.moveSpeed = MoveSpeedWalk
	p.queueWaypoint(3094, 3107)

	p.resolveMovement()

	if p.stepsTaken != 1 {
		t.Fatalf("stepsTaken: got %d, want 1 (sanity — pre-existing invariant)", p.stepsTaken)
	}
	if p.lastMovement != 51 {
		t.Errorf("lastMovement: got %d, want 51 (currentTick + 1)", p.lastMovement)
	}
}

// NAI-82: idle ticks (no waypoint) leave lastMovement untouched.
func TestResolveMovementSkipsLastMovementWhenIdle(t *testing.T) {
	p, _ := newTestPlayer(t)
	s := newTestServer(t)
	p.client.server = s
	s.currentTick = 50

	p.waypointIndex = -1

	p.resolveMovement()

	if p.stepsTaken != 0 {
		t.Errorf("stepsTaken: got %d, want 0 (no waypoint = no step)", p.stepsTaken)
	}
	if p.lastMovement != 0 {
		t.Errorf("lastMovement: got %d, want 0 (unchanged from zero-value)", p.lastMovement)
	}
}

// TestQueueWaypointsReversesInputOrder pins TS PathingEntity.queueWaypoints
// (Engine-TS/src/engine/entity/PathingEntity.ts:248-254): packed arrives in
// src→dst order ([first_step, …, dest]); queueWaypoints reverses on copy so
// internal storage is [dest, …, first_step]. stepOnce's read of
// waypoints[waypointIndex=n-1] then returns first_step.
func TestQueueWaypointsReversesInputOrder(t *testing.T) {
	p, _ := newTestPlayer(t)

	a := packTestCoord(0, 3100, 3100) // first_step
	b := packTestCoord(0, 3105, 3105) // mid
	c := packTestCoord(0, 3110, 3110) // dest
	packed := []int{a, b, c}

	p.queueWaypoints(packed)

	if p.waypointIndex != 2 {
		t.Errorf("waypointIndex: got %d, want 2 (n-1)", p.waypointIndex)
	}
	if p.waypoints[0] != c {
		t.Errorf("waypoints[0]: got 0x%X, want 0x%X (= packed[2] = dest)", p.waypoints[0], c)
	}
	if p.waypoints[1] != b {
		t.Errorf("waypoints[1]: got 0x%X, want 0x%X (= packed[1] = mid)", p.waypoints[1], b)
	}
	if p.waypoints[2] != a {
		t.Errorf("waypoints[2]: got 0x%X, want 0x%X (= packed[0] = first_step)", p.waypoints[2], a)
	}
}

// TestQueueWaypointsTruncatesFarEntries pins TS PathingEntity.queueWaypoints
// truncation behavior (PathingEntity.ts:248-254 inner condition output <
// this.waypoints.length): when packed exceeds the waypoints buffer length,
// the entries closest to dest are preserved and far-from-dest entries are
// dropped. This matches TS because TS iterates input from length-1 down to
// 0 while output is bounded above by waypoints.length.
//
// Goscape's Player.waypoints is a fixed-size [25]int. With 30-element
// packed input, the 5 entries at packed[0..4] (closest to source) are
// dropped; packed[5..29] reversed are stored at waypoints[0..24].
func TestQueueWaypointsTruncatesFarEntries(t *testing.T) {
	p, _ := newTestPlayer(t)

	const inLen = 30
	if inLen <= len(p.waypoints) {
		t.Fatalf("test fixture broken: inLen=%d must exceed len(p.waypoints)=%d", inLen, len(p.waypoints))
	}
	packed := make([]int, inLen)
	for i := range packed {
		packed[i] = packTestCoord(0, 3000+i, 3000)
	}

	p.queueWaypoints(packed)

	bufLen := len(p.waypoints)
	if p.waypointIndex != bufLen-1 {
		t.Errorf("waypointIndex: got %d, want %d (buffer cap)", p.waypointIndex, bufLen-1)
	}
	// Storage[i] = packed[inLen-1-i] for i in [0, bufLen). The last
	// bufLen entries of packed (the dest-end) are preserved; packed[0..4]
	// (source-end) are dropped.
	for i := range bufLen {
		want := packed[inLen-1-i]
		if p.waypoints[i] != want {
			t.Errorf("waypoints[%d]: got 0x%X, want 0x%X (= packed[%d])", i, p.waypoints[i], want, inLen-1-i)
		}
	}
}

// TestStepFollowsDirectionChangePoints is the regression pin for the
// NAI-101 root cause. Pre-fix, with packed=[first_step, mid, dest] stored
// natural-order, stepOnce reads waypoints[n-1] = dest and uses Face to head
// straight at dest, ignoring the routed mid waypoint. Post-fix, reversed
// storage means waypoints[n-1] = first_step; stepOnce iterates through
// each direction-change point in turn.
//
// Scenario: player at (3094, 3106). Route N to (3094, 3110), then E to
// (3097, 3110). Pre-fix Face from (3094, 3106) to dest (3097, 3110) returns
// DirectionNortheast (heads NE diagonally), bypassing the routed N→E shape.
// Post-fix Face from (3094, 3106) to first_step (3094, 3107) returns
// DirectionNorth (correct first step).
func TestStepFollowsDirectionChangePoints(t *testing.T) {
	p, _ := newTestPlayer(t)
	p.x, p.z, p.level = 3094, 3106, 0
	p.moveSpeed = MoveSpeedWalk

	firstStep := packTestCoord(0, 3094, 3107)
	mid := packTestCoord(0, 3094, 3110)
	dest := packTestCoord(0, 3097, 3110)
	p.queueWaypoints([]int{firstStep, mid, dest})

	// Tick 1: should step N (toward first_step), not NE (toward dest).
	p.resolveMovement()
	if p.x != 3094 || p.z != 3107 {
		t.Fatalf("tick 1: got (%d,%d), want (3094,3107) [N step toward first_step]; "+
			"pre-fix bug heads NE toward dest", p.x, p.z)
	}
}

// TestPlayerStep_PlumbsBlockWalkFlag pins NAI-176 D4. TS Player.blockWalkFlag
// (Player.ts:706-708) is unconditional FlagBlockPlayers, so a tile carrying
// only FlagBlockPlayers (e.g., one occupied by another player or a BlockWalkAll
// NPC) blocks the step. rev-254 (f0ccbe8a): a fully-blocked attempt makes
// validateAndAdvanceStep return -1 with the waypoint queue PRESERVED and the
// position unchanged (takeStep yields delta (0,0); the waypoint-reached check
// doesn't fire because the dest wasn't reached).
func TestPlayerStep_PlumbsBlockWalkFlag(t *testing.T) {
	s := newTestServer(t)
	s.gamemap = gamemap.New(discardLogger())
	c, _ := newTestClient(t)
	p := newPlayer(c)
	p.client.server = s
	p.x, p.z, p.level = 3200, 3200, 0
	if err := s.addPlayer(p); err != nil {
		t.Fatalf("addPlayer: %v", err)
	}
	// Allocate start + dest tiles so FlagMap defaults to FlagOpen (otherwise
	// FlagNull degenerate-blocks). Plant FlagBlockPlayers on the dest.
	s.gamemap.Pathfinder.Flags.AllocateIfAbsent(3200, 3200, 0)
	s.gamemap.Pathfinder.Flags.Add(3201, 3200, 0, collision.FlagBlockPlayers)
	p.queueWaypoint(3201, 3200)

	wantWaypointIndex := p.waypointIndex
	dir := p.validateAndAdvanceStep()

	if dir != -1 {
		t.Fatalf("player step over FlagBlockPlayers tile: got dir=%d, want -1 (blocked)", dir)
	}
	if p.waypointIndex != wantWaypointIndex {
		t.Fatalf("waypointIndex after blocked step: got %d, want %d (must NOT clear)",
			p.waypointIndex, wantWaypointIndex)
	}
	if p.x != 3200 || p.z != 3200 {
		t.Fatalf("position after blocked step: got (%d,%d), want (3200,3200) unchanged", p.x, p.z)
	}
}

// TestPlayerBlockedStep_ReanchorsLastStep pins the rev-254 A7 contract:
// refreshZonePresence runs on EVERY attempt with a waypoint — even fully
// blocked — and lastStepX/Z is written inside it (TS PathingEntity.ts:
// 178-179, 226-227 @2e3bcf43: "Refresh zone presence if we had a
// waypoint, even if we didn't move"). A blocked step therefore re-anchors
// lastStep to the pre-step (= current) coords.
func TestPlayerBlockedStep_ReanchorsLastStep(t *testing.T) {
	s := newTestServer(t)
	s.gamemap = gamemap.New(discardLogger())
	c, _ := newTestClient(t)
	p := newPlayer(c)
	p.client.server = s
	p.x, p.z, p.level = 3200, 3200, 0
	if err := s.addPlayer(p); err != nil {
		t.Fatalf("addPlayer: %v", err)
	}
	s.gamemap.Pathfinder.Flags.AllocateIfAbsent(3200, 3200, 0)
	s.gamemap.Pathfinder.Flags.Add(3201, 3200, 0, collision.FlagBlockPlayers)
	p.queueWaypoint(3201, 3200)
	p.lastStepX, p.lastStepZ = -999, -999

	if dir := p.validateAndAdvanceStep(); dir != -1 {
		t.Fatalf("expected blocked step, got dir=%d", dir)
	}
	if p.lastStepX != 3200 || p.lastStepZ != 3200 {
		t.Fatalf("lastStep after blocked step: got (%d,%d), want (3200,3200) — refresh runs even when blocked",
			p.lastStepX, p.lastStepZ)
	}
}

// TestPlayerStep_AxisFallback_XOnly pins NAI-176 D4 + D1 for Player.
// Direct diagonal blocked, X-only open → step east.
func TestPlayerStep_AxisFallback_XOnly(t *testing.T) {
	s := newTestServer(t)
	s.gamemap = gamemap.New(discardLogger())
	c, _ := newTestClient(t)
	p := newPlayer(c)
	p.client.server = s
	p.x, p.z, p.level = 3200, 3200, 0
	if err := s.addPlayer(p); err != nil {
		t.Fatalf("addPlayer: %v", err)
	}
	// Allocate the 2x2 bounding box so unallocated FlagNull doesn't block.
	for x := 3200; x <= 3201; x++ {
		for z := 3200; z <= 3201; z++ {
			s.gamemap.Pathfinder.Flags.AllocateIfAbsent(x, z, 0)
		}
	}
	// Block NE-diagonal (3201, 3201); leave east (3201, 3200) open.
	s.gamemap.Pathfinder.Flags.Add(3201, 3201, 0, collision.FlagBlockWalk)
	p.queueWaypoint(3205, 3205)

	dir := p.validateAndAdvanceStep()

	if dir != int(coordgrid.DirectionEast) {
		t.Fatalf("axis-fallback X: dir=%d, want East (%d)", dir, coordgrid.DirectionEast)
	}
	if p.x != 3201 || p.z != 3200 {
		t.Fatalf("axis-fallback X: stepped to (%d,%d), want (3201,3200)", p.x, p.z)
	}
}

// (TestPlayerValidateAndAdvanceStep_NoMoveRestrict_ReturnsBlocked retired by
// 2787f1fb: moveRestrict left PathingEntity and players are unconditionally
// NORMAL, so the nomove waypoint-clear branch can never fire for a player.
// The branch is pinned on the NPC side by
// TestNpcValidateAndAdvanceStep_NoMoveType_ClearsWaypoints.)

// TestValidateDistanceWalked pins M3: a player whose net displacement from its
// start-of-tick position (lastTickX/Z) exceeds 2 tiles is flagged jump=true so
// the client renders a teleport rather than an impossible slide. Mirrors TS
// PathingEntity.validateDistanceWalked (PathingEntity.ts:303-315).
func TestValidateDistanceWalked(t *testing.T) {
	t.Run("over_two_tiles_jumps", func(t *testing.T) {
		p, _ := newTestPlayer(t)
		p.x, p.z, p.level = 3094, 3106, 0
		p.lastTickX, p.lastTickZ, p.lastLevel = 3094, 3100, 0 // moved 6 tiles
		p.jump = false
		p.validateDistanceWalked()
		if !p.jump {
			t.Error("net 6-tile move: jump=false, want true")
		}
	})

	t.Run("two_tiles_no_jump", func(t *testing.T) {
		p, _ := newTestPlayer(t)
		p.x, p.z, p.level = 3094, 3106, 0
		p.lastTickX, p.lastTickZ, p.lastLevel = 3094, 3104, 0 // moved 2 tiles (run)
		p.jump = false
		p.validateDistanceWalked()
		if p.jump {
			t.Error("net 2-tile move: jump=true, want false (a run covers 2 tiles)")
		}
	})
}

// TestProcessValidateDistanceWalked_ExactMoveGate pins that the per-tick pass
// skips the jump-snap when an EXACT_MOVE mask is already driving the
// displacement (TS World.ts:733 `(player.masks & EXACT_MOVE) == 0` guard).
func TestProcessValidateDistanceWalked_ExactMoveGate(t *testing.T) {
	s := newServerForScriptTest(t)

	moved := newTestPlayerAt(t, s, 1, 3094, 3106, 0)
	moved.lastTickX, moved.lastTickZ, moved.lastLevel = 3094, 3100, 0 // 6 tiles

	exact := newTestPlayerAt(t, s, 2, 3200, 3200, 0)
	exact.lastTickX, exact.lastTickZ, exact.lastLevel = 3200, 3194, 0 // 6 tiles
	exact.masks |= MaskExactMove

	s.players.set(moved.slot, moved)
	s.players.set(exact.slot, exact)
	s.processValidateDistanceWalked()

	if !moved.jump {
		t.Error("non-exact-move player moved 6 tiles: jump=false, want true")
	}
	if exact.jump {
		t.Error("EXACT_MOVE player: jump=true, want false (gate must skip it)")
	}
}

// TestExactMove_MovesPlayerToEndTile pins TS Player.exactMove
// (Player.ts:2105-2121 @2e3bcf43): after the exact-move fields and the
// EXACT_MOVE mask are set, the player is put on the END tile with
// lastStep = (x - 1, z) and tele = true. goscape's ExactMove used to leave
// the coordinate alone. It is a plain coordinate write at this pin, so the
// level is untouched.
func TestExactMove_MovesPlayerToEndTile(t *testing.T) {
	s := newTestServer(t)
	c, _ := newTestClient(t)
	p := newPlayer(c)
	p.client.server = s
	p.x, p.z, p.level = 3200, 3300, 1
	if err := s.addPlayer(p); err != nil {
		t.Fatalf("addPlayer: %v", err)
	}
	p.masks = 0
	p.tele = false

	const sX, sZ = 3200, 3300
	const eX, eZ = 3205, 3308
	const begin, finish, dir = 11, 22, 3

	p.ExactMove(sX, sZ, eX, eZ, begin, finish, dir)

	if p.x != eX || p.z != eZ || p.level != 1 {
		t.Errorf("player coord after ExactMove: got (%d,%d,%d), want END (%d,%d,1)", p.x, p.z, p.level, eX, eZ)
	}
	if p.lastStepX != eX-1 || p.lastStepZ != eZ {
		t.Errorf("lastStep: got (%d,%d), want (%d,%d)", p.lastStepX, p.lastStepZ, eX-1, eZ)
	}
	if !p.tele {
		t.Error("tele flag: got false, want true")
	}
	if p.exactStartX != sX || p.exactStartZ != sZ || p.exactEndX != eX || p.exactEndZ != eZ {
		t.Errorf("exact start/end: got (%d,%d)->(%d,%d), want (%d,%d)->(%d,%d)",
			p.exactStartX, p.exactStartZ, p.exactEndX, p.exactEndZ, sX, sZ, eX, eZ)
	}
	if p.exactBegin != begin || p.exactFinish != finish || p.exactDir != dir {
		t.Errorf("exact cycle/dir: got (begin=%d,finish=%d,dir=%d), want (%d,%d,%d)",
			p.exactBegin, p.exactFinish, p.exactDir, begin, finish, dir)
	}
	if p.masks&MaskExactMove == 0 {
		t.Error("masks: EXACT_MOVE bit not set")
	}
}
