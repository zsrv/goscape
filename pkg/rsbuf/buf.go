package rsbuf

import (
	"github.com/zsrv/goscape/pkg/coordgrid"
)

// Buf is the rsbuf instance handle. One per world. Mirrors the upstream
// lib.rs unsafe-static globals (PLAYERS, NPCS, ZONE_MAP, PLAYER_GRID,
// PLAYER_RENDERER, NPC_RENDERER, PLAYER_INFO, NPC_INFO at lib.rs:28-37)
// collected onto a single value type.
//
// Concurrency: tick-goroutine-owned. All methods are tick-goroutine-
// only; no internal synchronization (matches upstream's WASM single-
// threaded model).
//
// NAI-29 lands the entity-state subset (players, npcs, zoneMap,
// playerGrid). NAI-30 adds Encoder fields (PlayerInfo, NpcInfo);
// Renderer fields and the renderer-cache compute-info wiring migrate
// at NAI-31. NAI-32 will add the view-distance / spiral-search
// optimization hooks.
type Buf struct {
	players    [2048]*Player
	npcs       [16384]*Npc
	zoneMap    *zoneMap
	playerGrid map[uint32][]int32 // pids by tile, refilled by ComputePlayer every tick; read by BuildArea.getNearbyPlayersNearest
	PlayerInfo *PlayerInfo
	NpcInfo    *NpcInfo
}

// New constructs an empty Buf with all slot tables nil-initialized,
// empty zoneMap, empty playerGrid. Mirrors upstream Lazy::new at
// lib.rs:28-37.
func New() *Buf {
	return &Buf{
		zoneMap:    newZoneMap(),
		playerGrid: map[uint32][]int32{},
		PlayerInfo: NewPlayerInfo(),
		NpcInfo:    NewNpcInfo(),
	}
}

// AddPlayer registers pid by allocating a *Player at slot[pid] with
// sentinel defaults + a fresh BuildArea. Mirrors upstream add_player
// at lib.rs:178-184.
//
// No-op if pid < 0 or pid >= 2048 (slot array bound). Double-add
// overwrites (matches upstream's unconditional assignment). Note:
// upstream guards only pid == -1; goscape broadens to pid < 0 because
// negative slice indexing panics in Go.
func (b *Buf) AddPlayer(pid int32) {
	if pid < 0 || int(pid) >= len(b.players) {
		return
	}
	p := newPlayer(pid)
	p.Build = newBuildArea()
	b.players[pid] = p
}

// RemovePlayer unregisters pid. Steps (mirroring upstream remove_player
// at lib.rs:186-203):
//  1. Remove pid from the zoneMap zone at the player's last coord
//  2. For each nid in player.Build.Npcs.Iter(), decrement npcs[nid].Observers (floor at 0)
//  3. Call player.Build.Cleanup() (clears tracking + appearances)
//  4. (NAI-30) PLAYER_RENDERER.removePermanent(pid) — skipped here
//  5. Set slot[pid] = nil
//
// No-op if pid < 0, pid >= 2048, or slot[pid] is nil. (Upstream guards
// only pid == -1; goscape broadens to pid < 0 — negative slice indexing
// panics in Go.)
func (b *Buf) RemovePlayer(pid int32) {
	if pid < 0 || int(pid) >= len(b.players) {
		return
	}
	p := b.players[pid]
	if p == nil {
		return
	}
	// Step 1: remove from zoneMap.
	pos := coordgrid.UnpackCoord(p.Coord)
	b.zoneMap.Zone(pos.X, pos.Level, pos.Z).RemovePlayer(pid)
	// Step 2: decrement observer counts for tracked npcs.
	for _, nid := range p.Build.Npcs.Iter() {
		if int(nid) >= len(b.npcs) {
			continue
		}
		n := b.npcs[nid]
		if n != nil && n.Observers > 0 {
			n.Observers--
		}
	}
	// Step 3: cleanup BuildArea.
	p.Build.Cleanup()
	// Step 4 deferred to NAI-30.
	// Step 5: nil the slot.
	b.players[pid] = nil
}

// AddNpc registers nid with NPC type ntype by allocating an *Npc at
// slot[nid]. Mirrors upstream add_npc at lib.rs:305-311.
//
// No-op if nid < 0, nid >= 16384, or ntype < 0. (Upstream guards
// nid == -1 || ntype == -1; goscape broadens to <0 for slice safety.)
func (b *Buf) AddNpc(nid, ntype int32) {
	if nid < 0 || int(nid) >= len(b.npcs) || ntype < 0 {
		return
	}
	b.npcs[nid] = newNpc(nid, ntype)
}

// RemoveNpc unregisters nid. Steps (mirroring upstream remove_npc at
// lib.rs:313-324):
//  1. Remove nid from the zoneMap zone at the npc's last coord
//  2. (NAI-30) NPC_RENDERER.removePermanent(nid) — skipped here
//  3. Set slot[nid] = nil
//
// No-op if nid < 0, nid >= 16384, or slot[nid] is nil. (Upstream guards
// nid == -1; goscape broadens to nid < 0 for slice safety.)
func (b *Buf) RemoveNpc(nid int32) {
	if nid < 0 || int(nid) >= len(b.npcs) {
		return
	}
	n := b.npcs[nid]
	if n == nil {
		return
	}
	// Step 1: remove nid from zoneMap.
	pos := coordgrid.UnpackCoord(n.Coord)
	b.zoneMap.Zone(pos.X, pos.Level, pos.Z).RemoveNpc(nid)
	// Step 2 deferred to NAI-30.
	// Step 3: nil the slot.
	b.npcs[nid] = nil
}

// ComputePlayer writes ALL per-tick state for pid in one call. Mirrors
// upstream compute_player at lib.rs:39-153. Argument order matches
// upstream verbatim except pid is promoted to position 0 (Go method-
// receiver convention; upstream places pid at param 6 — lib.rs:46).
//
// Side effects:
//  1. If new coord crosses a zone boundary OR changes level (vs the
//     player's previous Coord): zoneMap.Zone(old).RemovePlayer(pid)
//     then zoneMap.Zone(new).AddPlayer(pid). Same-zone moves skip this
//     step (matches upstream lib.rs:115's zone-bound check).
//  2. Write all 35+ fields onto players[pid].
//  3. (NAI-30) PLAYER_RENDERER.compute_info(player) — skipped here.
//  4. Push pid onto playerGrid[player.Coord] (tile-keyed; unconditional;
//     mirrors upstream lib.rs:151).
//
// No-op if pid < 0, pid >= 2048, or slot[pid] is nil. (Upstream guards
// pid == -1; goscape broadens to pid < 0 for slice safety.)
//
// Sub-struct construction:
//   - say *string is stored verbatim (nil = no say this tick).
//   - message []byte: nil produces Chat=nil; non-nil produces Chat with
//     {bytes, color, effect, ignored}.
//   - exactStartX < 0 produces ExactMove=nil; otherwise a populated
//     ExactMove. Mirrors upstream lib.rs:90-103.
func (b *Buf) ComputePlayer(
	pid int32,
	x, level, z int,
	originX, originZ int,
	tele, jump bool,
	runDir, walkDir int8,
	visibility Visibility,
	staffModLevel int32,
	active bool,
	masks uint32,
	appearance []byte,
	lastAppearance int32,
	faceEntity, faceX, faceZ int32,
	orientationX, orientationZ int32,
	damageTaken, damageType int32,
	damageTaken2, damageType2 int32, // rsbuf 244 lib.rs:67-68
	currentHitpoints, baseHitpoints int32,
	animID, animDelay int32,
	say *string,
	message []byte, color, effect, ignored uint8,
	graphicID, graphicHeight, graphicDelay int32,
	exactStartX, exactStartZ int32,
	exactEndX, exactEndZ int32,
	exactMoveStart, exactMoveEnd, exactMoveDirection int32,
) {
	if pid < 0 || int(pid) >= len(b.players) {
		return
	}
	p := b.players[pid]
	if p == nil {
		return
	}

	newCoord := coordgrid.PackCoord(level, x, z)

	// Step 1: zone-bound check (mirrors lib.rs:115).
	if newCoord != p.Coord {
		oldPos := coordgrid.UnpackCoord(p.Coord)
		// Zone change iff zone-x, zone-z, or level differ.
		if (oldPos.X>>3) != (x>>3) || (oldPos.Z>>3) != (z>>3) || oldPos.Level != level {
			b.zoneMap.Zone(oldPos.X, oldPos.Level, oldPos.Z).RemovePlayer(pid)
			b.zoneMap.Zone(x, level, z).AddPlayer(pid)
		}
	}

	// Step 2: write fields.
	p.Coord = newCoord
	p.Origin = coordgrid.PackCoord(level, originX, originZ)
	p.Tele = tele
	p.Jump = jump
	p.RunDir = runDir
	p.WalkDir = walkDir
	p.Visibility = visibility
	p.StaffModLevel = staffModLevel
	p.Active = active
	p.Masks = masks
	p.Appearance = appearance
	p.LastAppearance = lastAppearance
	p.FaceEntity = faceEntity
	p.FaceX = faceX
	p.FaceZ = faceZ
	p.OrientationX = orientationX
	p.OrientationZ = orientationZ
	p.DamageTaken = damageTaken
	p.DamageType = damageType
	p.DamageTaken2 = damageTaken2
	p.DamageType2 = damageType2
	p.CurrentHitpoints = currentHitpoints
	p.BaseHitpoints = baseHitpoints
	p.AnimID = animID
	p.AnimDelay = animDelay
	p.Say = say

	// Sub-struct construction: Chat from message bytes; ExactMove from
	// the exact-move 7-tuple (sentinel exactStartX < 0 = no exact move).
	if message != nil {
		p.Chat = &Chat{
			Bytes:   message,
			Color:   color,
			Effect:  effect,
			Ignored: ignored,
		}
	} else {
		p.Chat = nil
	}

	p.GraphicID = graphicID
	p.GraphicHeight = graphicHeight
	p.GraphicDelay = graphicDelay

	if exactStartX >= 0 {
		p.ExactMove = &ExactMove{
			StartX: exactStartX, StartZ: exactStartZ,
			EndX: exactEndX, EndZ: exactEndZ,
			Begin: exactMoveStart, Finish: exactMoveEnd,
			Dir: exactMoveDirection,
		}
	} else {
		p.ExactMove = nil
	}

	// Step 3 deferred to NAI-30/31 (renderer compute_info).

	// Step 4: unconditional playerGrid push (mirrors lib.rs:151).
	//
	// Arc 18 NEW-E: preallocate bucket on first-insert with capacity
	// playerGridBucketCap (expected players per tile). The hot path
	// is ~2000 appends/tick across all tiles; cleanup() clears entries
	// each tick so buckets are recreated rather than reused. A nonzero
	// initial capacity eliminates the first 3 grow-reallocs (1→2→4→8)
	// for any tile with >1 occupant — the common case at banks / spawn
	// points / mass events. Tiles with a single occupant pay one
	// 32-byte overallocation; the trade is favorable vs the alloc churn.
	key := uint32(newCoord)
	bucket, ok := b.playerGrid[key]
	if !ok {
		bucket = make([]int32, 0, playerGridBucketCap)
	}
	b.playerGrid[key] = append(bucket, pid)
}

// playerGridBucketCap is the initial capacity for each playerGrid
// tile bucket. Sized for the "crowded tile" case (banks, spawn).
// Arc 18 NEW-E.
const playerGridBucketCap = 8

// ComputeNpc writes ALL per-tick state for nid in one call. Mirrors
// upstream compute_npc at lib.rs:217-281. Argument order matches
// upstream verbatim except nid/ntype are promoted to positions 0/1
// (Go method-receiver convention + symmetry with ComputePlayer;
// upstream places (x, y, z) at positions 0-2 and nid/ntype at 3/4 —
// lib.rs:218-222).
//
// Side effects:
//  1. If new coord crosses a zone boundary OR changes level: zoneMap
//     remove+add (mirrors lib.rs:251).
//  2. Write 22 fields onto npcs[nid] (note: ntype is overwritten —
//     mirrors upstream lib.rs:256).
//  3. (NAI-30) NPC_RENDERER.compute_info(npc) — skipped here.
//
// No-op if nid < 0, nid >= 16384, ntype < 0, or slot[nid] is nil.
// (Upstream guards nid == -1 || ntype == -1; goscape broadens to <0
// for slice safety.)
//
// Note: NPCs do NOT update playerGrid (matches upstream — the
// tile-keyed grid is player-only). NPCs are spatially indexed only
// via zoneMap.zones[k].npcs.
func (b *Buf) ComputeNpc(
	nid, ntype int32,
	x, level, z int,
	tele bool,
	jump bool, // rev-274 lib.rs:266 @66911610 — add-leaf jump bit source
	runDir, walkDir int8,
	active bool,
	masks uint32,
	faceEntity, faceX, faceZ int32,
	orientationX, orientationZ int32,
	damageTaken, damageType int32,
	damageTaken2, damageType2 int32, // rsbuf 244 lib.rs:240-241
	currentHitpoints, baseHitpoints int32,
	animID, animDelay int32,
	say *string,
	graphicID, graphicHeight, graphicDelay int32,
) {
	if nid < 0 || int(nid) >= len(b.npcs) || ntype < 0 {
		return
	}
	n := b.npcs[nid]
	if n == nil {
		return
	}

	newCoord := coordgrid.PackCoord(level, x, z)

	// Step 1: zone-bound check (mirrors lib.rs:251).
	if newCoord != n.Coord {
		oldPos := coordgrid.UnpackCoord(n.Coord)
		// Zone change iff zone-x, zone-z, or level differ.
		if (oldPos.X>>3) != (x>>3) || (oldPos.Z>>3) != (z>>3) || oldPos.Level != level {
			b.zoneMap.Zone(oldPos.X, oldPos.Level, oldPos.Z).RemoveNpc(nid)
			b.zoneMap.Zone(x, level, z).AddNpc(nid)
		}
	}

	// Step 2: write fields. NType is overwritten (mirrors lib.rs:256).
	n.NType = ntype
	n.Coord = newCoord
	n.Tele = tele
	n.Jump = jump
	n.RunDir = runDir
	n.WalkDir = walkDir
	n.Active = active
	n.Masks = masks
	n.FaceEntity = faceEntity
	n.FaceX = faceX
	n.FaceZ = faceZ
	n.OrientationX = orientationX
	n.OrientationZ = orientationZ
	n.DamageTaken = damageTaken
	n.DamageType = damageType
	n.DamageTaken2 = damageTaken2
	n.DamageType2 = damageType2
	n.CurrentHitpoints = currentHitpoints
	n.BaseHitpoints = baseHitpoints
	n.AnimID = animID
	n.AnimDelay = animDelay
	n.Say = say
	n.GraphicID = graphicID
	n.GraphicHeight = graphicHeight
	n.GraphicDelay = graphicDelay

	// Step 3 (renderer compute_info) deferred to NAI-30/31.
}

// Cleanup resets the tile-keyed playerGrid and calls cleanup() on every
// populated Player + Npc. Called once per tick at end-of-tick (after
// info encoding completes). Mirrors upstream cleanup at lib.rs:348-363.
//
// (NAI-30) PLAYER_RENDERER.removeTemporary + NPC_RENDERER.removeTemporary
// at lib.rs:351-352 are skipped here pending NAI-31 renderer port.
func (b *Buf) Cleanup() {
	// Clear playerGrid (tile-keyed; rebuilt fresh each tick).
	clear(b.playerGrid)
	for _, p := range b.players {
		if p != nil {
			p.cleanup()
		}
	}
	for _, n := range b.npcs {
		if n != nil {
			n.cleanup()
		}
	}
}

// CleanupPlayerBuildArea forgets everything pid's client has been told about
// — tracked players, tracked npcs, cached appearances — so the next info
// packets introduce them all again. TS rsbuf cleanupPlayerBuildArea
// (network/rsbuf/index.ts:310-315 @1d25566c), called when a reconnect hands
// a player's session to a new client that knows none of it.
//
// Like TS it does NOT decrement the observer count of the npcs it drops
// (removePlayer does, index.ts:155-160); they are re-added and counted again
// on the next compute. Kept as it is in TS.
func (b *Buf) CleanupPlayerBuildArea(pid int32) {
	if pid < 0 || int(pid) >= len(b.players) {
		return
	}
	if p := b.players[pid]; p != nil {
		p.Build.Cleanup()
	}
}

// HasPlayer reports whether pid currently observes other (i.e., other
// is in pid's BuildArea.Players tracking set). Mirrors upstream
// has_player at lib.rs:205-214.
//
// Returns false if pid < 0, other < 0, pid >= 2048, or pid's slot is
// nil. (Upstream guards pid == -1 || other == -1; goscape broadens to
// <0 + bounds-check for slice safety.)
func (b *Buf) HasPlayer(pid, other int32) bool {
	if pid < 0 || other < 0 || int(pid) >= len(b.players) {
		return false
	}
	p := b.players[pid]
	if p == nil {
		return false
	}
	return p.Build.Players.Contains(other)
}

// HasNpc reports whether pid currently observes nid (i.e., nid is in
// pid's BuildArea.Npcs tracking set). Mirrors upstream has_npc at
// lib.rs:326-335.
//
// Returns false if pid < 0, nid < 0, pid >= 2048, or pid's slot is
// nil. (Upstream guards pid == -1 || nid == -1; goscape broadens to
// <0 + bounds-check for slice safety.)
func (b *Buf) HasNpc(pid, nid int32) bool {
	if pid < 0 || nid < 0 || int(pid) >= len(b.players) {
		return false
	}
	p := b.players[pid]
	if p == nil {
		return false
	}
	return p.Build.Npcs.Contains(nid)
}

// GetNpcObservers returns the count of players currently observing nid.
// Mirrors upstream get_npc_observers at lib.rs:337-346.
//
// Returns 0 if nid < 0, nid >= 16384, or slot[nid] is nil. (Upstream
// guards nid == -1; goscape broadens to nid < 0 + bounds-check for
// slice safety.)
func (b *Buf) GetNpcObservers(nid int32) int32 {
	if nid < 0 || int(nid) >= len(b.npcs) {
		return 0
	}
	n := b.npcs[nid]
	if n == nil {
		return 0
	}
	return n.Observers
}

// SetObserverForTest writes the observer count for nid directly,
// flooring at 0. Test-only; replaced the legacy package-level
// rsbuf.SetObserverForTest shim retired at NAI-30 B4 T4.6.
// No-op if nid is out of bounds or slot is unpopulated.
func (b *Buf) SetObserverForTest(nid, count int32) {
	if nid < 0 || int(nid) >= len(b.npcs) {
		return
	}
	if b.npcs[nid] == nil {
		return
	}
	if count < 0 {
		count = 0
	}
	b.npcs[nid].Observers = count
}

// SubscribeNpcForTest adds nid to pid's BuildArea.Npcs tracking set.
// Test-only; mirrors the manual map-write that the
// p.buildArea.Npcs[nid] = struct{}{} pattern used pre-NAI-30.
// No-op if pid is out of bounds or slot is unpopulated.
func (b *Buf) SubscribeNpcForTest(pid, nid int32) {
	if pid < 0 || int(pid) >= len(b.players) || b.players[pid] == nil {
		return
	}
	b.players[pid].Build.Npcs.Insert(nid)
}

// PlayerForTest returns the *Player at slot pid, or nil if unset.
// Test-only accessor exposed for cross-package integration tests in
// modules/world; production code uses PlayerInfo.Encode and the
// dedicated query methods (HasPlayer, etc.).
func (b *Buf) PlayerForTest(pid int32) *Player {
	if pid < 0 || int(pid) >= len(b.players) {
		return nil
	}
	return b.players[pid]
}

// NpcForTest returns the *Npc at slot nid, or nil if unset.
// Test-only accessor exposed for cross-package integration tests
// in modules/world.
func (b *Buf) NpcForTest(nid int32) *Npc {
	if nid < 0 || int(nid) >= len(b.npcs) {
		return nil
	}
	return b.npcs[nid]
}
