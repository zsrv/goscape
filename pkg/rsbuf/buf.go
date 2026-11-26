package rsbuf

import (
	"github.com/zsrv/goscape/pkg/coordgrid"
)

// Buf is the rsbuf instance handle. One per world. It gathers what
// Engine-TS's rsbuf module keeps in module globals (PLAYERS, PLAYER_GRID,
// PLAYER_RENDERER, PLAYER_INFO, NPCS, NPC_RENDERER, NPC_INFO, ZONE_MAP —
// lib.rs:28-37 on the crate's 244 branch, which Engine-TS runs at this pin;
// rsbuf/index.ts:10-19 in the rev-274 TypeScript), and its methods are that
// module's exported functions.
//
// Concurrency: tick-goroutine-owned. No internal synchronization.
type Buf struct {
	players        [2048]*Player
	npcs           [8192]*Npc
	zoneMap        *zoneMap
	playerGrid     map[uint32][]int32 // pids by tile, refilled by ComputePlayer every tick; read by BuildArea.getNearbyPlayersNearest
	playerRenderer *playerRenderer
	npcRenderer    *npcRenderer
	PlayerInfo     *PlayerInfo
	NpcInfo        *NpcInfo
}

// New constructs an empty Buf.
func New() *Buf {
	return &Buf{
		zoneMap:        newZoneMap(),
		playerGrid:     map[uint32][]int32{},
		playerRenderer: new(playerRenderer),
		npcRenderer:    new(npcRenderer),
		PlayerInfo:     NewPlayerInfo(),
		NpcInfo:        NewNpcInfo(),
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

// RemovePlayer unregisters pid: it leaves its zone, gives back the observer
// count of every npc it tracked, and its build area and renderer state are
// cleared. TS removePlayer (rsbuf/index.ts:148-167).
//
// No-op if pid < 0 or pid >= 2048. (TS guards only pid == -1; goscape
// broadens it because a negative index panics in Go.)
func (b *Buf) RemovePlayer(pid int32) {
	if pid < 0 || int(pid) >= len(b.players) {
		return
	}
	if p := b.players[pid]; p != nil {
		pos := coordgrid.UnpackCoord(p.Coord)
		b.zoneMap.Zone(pos.X, pos.Level, pos.Z).RemovePlayer(pid)
		for _, nid := range p.Build.Npcs.Iter() {
			if n := b.npcs[nid]; n != nil {
				n.Observers = max(n.Observers-1, 0)
			}
		}
		p.Build.Cleanup()
	}

	b.playerRenderer.removePermanent(pid)
	b.players[pid] = nil
}

// AddNpc registers nid with NPC type ntype by allocating an *Npc at
// slot[nid]. Mirrors upstream add_npc at lib.rs:305-311.
//
// No-op if nid < 0, nid >= 8192, or ntype < 0. (Upstream guards
// nid == -1 || ntype == -1; goscape broadens to <0 for slice safety.)
func (b *Buf) AddNpc(nid, ntype int32) {
	if nid < 0 || int(nid) >= len(b.npcs) || ntype < 0 {
		return
	}
	b.npcs[nid] = newNpc(nid, ntype)
}

// RemoveNpc unregisters nid: it leaves its zone and its renderer state is
// cleared. TS removeNpc (rsbuf/index.ts:270-281). Observers still tracking
// it drop it on their next NPC_INFO.
//
// No-op if nid < 0 or nid >= 8192. (TS guards only nid == -1.)
func (b *Buf) RemoveNpc(nid int32) {
	if nid < 0 || int(nid) >= len(b.npcs) {
		return
	}
	if n := b.npcs[nid]; n != nil {
		pos := coordgrid.UnpackCoord(n.Coord)
		b.zoneMap.Zone(pos.X, pos.Level, pos.Z).RemoveNpc(nid)
	}
	b.npcRenderer.removePermanent(nid)
	b.npcs[nid] = nil
}

// ComputePlayer records pid's state for this tick and encodes the payloads
// its masks call for. TS computePlayer (rsbuf/index.ts:23-126). The
// arguments are TS's, with pid moved to the front and staffModLevel added
// (see PlayerInfo.writePlayers).
//
//  1. If the player changed zone or level, it moves between zone sets
//     (index.ts:82-85).
//  2. Its state is overwritten (index.ts:87-116).
//  3. The player renderer computes its info (index.ts:118).
//  4. Its pid is pushed onto the tile grid (index.ts:120-125).
//
// No-op if pid < 0, pid >= 2048, or the slot is empty. (TS guards
// pid == -1.)
//
// Two arguments carry "absent" differently from TS, where say is a string
// or null and message a Uint8Array or null. A Go caller with empty text or
// an empty chat message naturally passes nil, which TS would treat as "no
// payload" while the mask still names one. So when masks carries SAY or
// CHAT and the argument is nil, it is taken as empty rather than absent,
// which is what an empty string or array does in TS.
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
	if say == nil && masks&MaskSay != 0 {
		p.Say = new("")
	}

	// index.ts:79-80: a Chat when there is a message, an ExactMove unless
	// exactStartX is the -1 sentinel.
	if message != nil || masks&MaskChat != 0 {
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

	if exactStartX != -1 {
		p.ExactMove = &ExactMove{
			StartX: exactStartX, StartZ: exactStartZ,
			EndX: exactEndX, EndZ: exactEndZ,
			Begin: exactMoveStart, Finish: exactMoveEnd,
			Dir: exactMoveDirection,
		}
	} else {
		p.ExactMove = nil
	}

	b.playerRenderer.computeInfo(p)

	// The grid is rebuilt every tick (Cleanup empties it), so a bucket is
	// allocated with room for a crowded tile up front.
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

// ComputeNpc records nid's state for this tick and encodes the payloads its
// masks call for. TS computeNpc (rsbuf/index.ts:176-248). The arguments
// are TS's, with nid and ntype moved to the front.
//
// No-op if nid < 0, nid >= 8192, ntype < 0, or the slot is empty. (TS
// guards nid == -1 || ntype == -1.)
//
// A nil say with SAY in masks is taken as empty text; see ComputePlayer.
func (b *Buf) ComputeNpc(
	nid, ntype int32,
	x, level, z int,
	tele bool,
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
	if say == nil && masks&NpcMaskSay != 0 {
		n.Say = new("")
	}
	n.GraphicID = graphicID
	n.GraphicHeight = graphicHeight
	n.GraphicDelay = graphicDelay

	b.npcRenderer.computeInfo(n)
}

// Cleanup ends the tick: the tile grid and every per-tick payload are
// dropped and each player and npc is reset to its idle state. TS cleanup
// (rsbuf/index.ts:297-308).
func (b *Buf) Cleanup() {
	clear(b.playerGrid)
	b.playerRenderer.removeTemporary()
	b.npcRenderer.removeTemporary()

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
// packets introduce them all again. Upstream rsbuf cleanupPlayerBuildArea
// (@2004scape/rsbuf 244.1.0 lib.rs:373-381), called by TS World.processLogins
// when a reconnect hands a player's session to a new client that knows none
// of it.
//
// Like upstream it does NOT decrement the observer count of the npcs it
// drops (removePlayer does, lib.rs:190-205); they are re-added and counted
// again on the next compute. Kept as it is upstream.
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
// Returns 0 if nid < 0, nid >= 8192, or slot[nid] is nil. (Upstream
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
