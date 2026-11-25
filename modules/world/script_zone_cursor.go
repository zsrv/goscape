package world

import (
	"iter"

	entitypkg "github.com/zsrv/goscape/pkg/entity"
	"github.com/zsrv/goscape/pkg/script"
)

// The four cursors below are what the script iterators walk a zone with:
// TS Zone.getAll{Npcs,Players,Locs,Objs}Safe(true) (Zone.ts:387-417, 483-489)
// held suspended between two `*_findnext` instructions. See script.ZoneCursor
// for the contract. Two rules apply to every sequence (and emptiness probe)
// handed to script.PullCursorUnlessEmpty here:
//
//   - The zone is resolved INSIDE the sequence, i.e. on the cursor's first
//     Next, not when the cursor is built. A TS generator has not run a line
//     when the iterator is constructed (`getZone(...)` is its first statement).
//   - The sequence captures the server only — never the script state — so an
//     abandoned cursor stays collectable.

// ZoneNpcCursor implements script.NpcLookup.ZoneNpcCursor: a live walk of
// the zone's npc list, last-entered first, yielding each npc that is valid
// when the walk reaches it. Zone.NpcsSafe(true) ports getAllNpcsSafe(true)
// over a list whose All(reverse) saves its cursor across the yield the way TS
// DoublyLinkList.all does (DoublyLinkList.ts:73-87), so removing the npc just
// returned is harmless and removing the next one ends the walk.
//
// One TS behaviour is not reproduced, because a goscape list element is not
// the entity itself: when the SAVED cursor npc walks into another zone, TS
// has relinked that very node into the other zone's list, so the walk carries
// on through that zone's npcs and then dies on its sentinel ('npc.isValid is
// not a function'). Here the npc is returned once — as in TS — and the walk
// then ends.
func (l serverNpcLookup) ZoneNpcCursor(level, zoneX, zoneZ int) script.ZoneCursor[script.ActiveNpc] {
	s := l.s
	empty := func() bool { return s.zoneMap == nil || s.zoneMap.Get(level, zoneX, zoneZ).NpcsCount() == 0 }
	return script.PullCursorUnlessEmpty(empty, func(yield func(script.ActiveNpc) bool) {
		for n := range s.zoneMap.Get(level, zoneX, zoneZ).NpcsSafe(true) {
			// *Npc satisfies both pkg/zone.NpcLike and script.ActiveNpc.
			if !yield(n.(script.ActiveNpc)) {
				return
			}
		}
	})
}

// ZonePlayerCursor implements script.PlayerLookup.ZonePlayerCursor: the
// player counterpart of ZoneNpcCursor (getAllPlayersSafe(true), Zone.ts:
// 411-417), with the same one caveat.
func (s *Server) ZonePlayerCursor(level, zoneX, zoneZ int) script.ZoneCursor[script.ActivePlayer] {
	empty := func() bool { return s.zoneMap == nil || s.zoneMap.Get(level, zoneX, zoneZ).PlayersCount() == 0 }
	return script.PullCursorUnlessEmpty(empty, func(yield func(script.ActivePlayer) bool) {
		for p := range s.zoneMap.Get(level, zoneX, zoneZ).PlayersSafe(true) {
			pp, ok := p.(script.ActivePlayer)
			if !ok {
				continue
			}
			if !yield(pp) {
				return
			}
		}
	})
}

// ZoneLocCursor implements script.LocOps.ZoneLocCursor: a live walk of the
// zone's loc list, last-added first, yielding each loc that is valid
// (Loc.isValid == Entity.isActive, Entity.ts:32-34) when the walk reaches it.
// Mirrors getAllLocsSafe(true) (Zone.ts:459-465).
//
// A zone's locs are a slice here and a linked list in TS;
// script.LinkListReverse walks the slice with the linked list's cursor
// semantics, re-reading z.Locs after every yield. It follows whatever order
// the zone keeps: where TS moves a changed or removed static loc to the tail
// (Zone.changeLoc / removeLoc, Zone.ts:230-257) the walk follows it there
// exactly as far as pkg/zone performs that move.
func (o *serverLocOps) ZoneLocCursor(level, x, zc int) script.ZoneCursor[script.ActiveLoc] {
	s := o.s
	empty := func() bool { return s.zoneMap == nil || len(s.zoneMap.Get(level, x, zc).Locs) == 0 }
	return script.PullCursorUnlessEmpty(empty, func(yield func(script.ActiveLoc) bool) {
		z := s.zoneMap.Get(level, x, zc)
		for l := range liveValid(script.LinkListReverse(func() []*entitypkg.Loc { return z.Locs }),
			func(l *entitypkg.Loc) bool { return l != nil && l.IsActive }) {
			if !yield(l) {
				return
			}
		}
	})
}

// ZoneObjCursor implements script.WorldVars.ZoneObjCursor: a live walk of
// the zone's obj list, last-added first, yielding each obj that is valid when
// the walk reaches it. Mirrors getAllObjsSafe(true) (Zone.ts:411-417);
// Obj.isValid() with no hash64 is `count >= 1 && isActive` (Obj.ts:52-62).
func (w worldVarsView) ZoneObjCursor(level, zoneX, zoneZ int) script.ZoneCursor[script.ActiveObj] {
	s := w.s
	empty := func() bool { return s == nil || s.zoneMap == nil || len(s.zoneMap.Get(level, zoneX, zoneZ).Objs) == 0 }
	return script.PullCursorUnlessEmpty(empty, func(yield func(script.ActiveObj) bool) {
		z := s.zoneMap.Get(level, zoneX, zoneZ)
		for o := range liveValid(script.LinkListReverse(func() []*entitypkg.Obj { return z.Objs }),
			func(o *entitypkg.Obj) bool { return o != nil && o.Count >= 1 && o.IsActive }) {
			if !yield(o) {
				return
			}
		}
	})
}

// liveValid is the `if (x.isValid()) yield x` of the TS getAll*Safe
// generators: valid is asked when the walk reaches an entity, not before.
func liveValid[T any](seq iter.Seq[T], valid func(T) bool) iter.Seq[T] {
	return func(yield func(T) bool) {
		for v := range seq {
			if valid(v) && !yield(v) {
				return
			}
		}
	}
}
