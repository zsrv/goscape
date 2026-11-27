package main

import (
	"io"
	"log/slog"

	"github.com/zsrv/goscape/pkg/gamemap"
	"github.com/zsrv/goscape/pkg/objtype"
	"github.com/zsrv/goscape/pkg/pathfinder/routefinder"
)

// clientWorld is the driver's stand-in for the map a real client has loaded:
// the static collision of the packed cache. A real client runs a breadth-first
// search over it and sends the route's turning points in MOVE_GAMECLICK /
// MOVE_OPCLICK (Client.java tryMove); with node.clientRoutefinder on — the
// default — the server walks that route and otherwise only moves the player
// "naively", in a straight line that stops at the first wall. A scenario that
// wants a player to arrive anywhere must therefore send routes, as a client
// does.
//
// The search here is goscape's pathfinder package (the same algorithm family
// as the client's). It only decides WHICH bytes the driver sends; both servers
// are sent the same bytes.
type clientWorld struct {
	gm *gamemap.GameMap
}

func (h *harness) clientMap() *clientWorld {
	if h.world != nil {
		return h.world
	}
	if h.cacheDir == "" {
		panic("this scenario needs -cache <packed cache dir> to compute client routes")
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	locTypes, err := objtype.LoadLocTypes(h.cacheDir)
	if err != nil {
		panic(err)
	}
	gm := gamemap.New(log)
	gm.SetLocTypes(locTypes)
	if err := gm.Init(h.cacheDir); err != nil {
		panic(err)
	}
	// GameMap.Init only parses the locs; their collision is laid by the
	// Server when it starts (populateStaticLocsIntoZones). Without this the
	// driver's map has no walls, every route is a straight line, and a
	// player sent after an npc in a closed room is walked into the wall by
	// both servers ("I can't reach that!").
	for _, loc := range gm.StaticLocs() {
		if id := loc.Type(); id >= 0 && id < len(locTypes.Configs) {
			if lt := locTypes.Configs[id]; lt != nil && lt.BlockWalk {
				gm.ChangeLocCollision(loc.Shape(), loc.Angle(), lt.BlockRange, loc.Length, loc.Width, lt.Active, loc.X, loc.Z, loc.Level, true)
			}
		}
	}
	h.world = &clientWorld{gm: gm}
	return h.world
}

// routePacket encodes a route the way the client does (tryMove): g1 ctrl-held,
// then the FIRST turning point as two absolute g2s, then the remaining points
// as signed byte offsets from the first. At most 25 points.
func routePacket(run bool, r routefinder.Route) []byte {
	ctrl := byte(0)
	if run {
		ctrl = 1
	}
	pts := r.Waypoints
	if len(pts) > 25 {
		pts = pts[:25]
	}
	b := cat([]byte{ctrl}, p2(pts[0].X()), p2(pts[0].Z()))
	for _, p := range pts[1:] {
		b = append(b, byte(p.X()-pts[0].X()), byte(p.Z()-pts[0].Z()))
	}
	return b
}

// clickTile is a left click on a ground tile: the client's route to it in
// MOVE_GAMECLICK. Returns false when the client would find no route (and
// send nothing).
func (s *session) clickTile(x, z int, run bool) bool {
	r := s.h.clientMap().gm.Pathfinder.FindPathPlain(0, s.px, s.pz, x, z)
	if len(r.Waypoints) == 0 {
		return false
	}
	s.send("MOVE_GAMECLICK", routePacket(run, r))
	return true
}

// clickNpc is a menu option on an npc: MOVE_OPCLICK with the client's route
// to it, then OPNPC<op> (Client.java: tryMove(..., 2, ...) then pIsaac(op)).
func (s *session) clickNpc(op, nid int) {
	n, ok := s.npc(nid)
	if !ok {
		panic("clickNpc: npc not in view")
	}
	size := 1
	r := s.h.clientMap().gm.Pathfinder.FindPathToEntity(0, s.px, s.pz, n.x, n.z, 1, size, size)
	if len(r.Waypoints) > 0 {
		s.send("MOVE_OPCLICK", routePacket(false, r))
	}
	s.opNpc(op, nid)
}

// clickPlayerAt is a menu option on a player standing at (x, z).
func (s *session) clickPlayerAt(op, slot, x, z int) {
	r := s.h.clientMap().gm.Pathfinder.FindPathToEntity(0, s.px, s.pz, x, z, 1, 1, 1)
	if len(r.Waypoints) > 0 {
		s.send("MOVE_OPCLICK", routePacket(false, r))
	}
	s.opPlayer(op, slot)
}

// clickObj is a menu option on a ground obj at (x, z).
func (s *session) clickObj(op, x, z int, obj string) {
	r := s.h.clientMap().gm.Pathfinder.FindPathPlain(0, s.px, s.pz, x, z)
	if len(r.Waypoints) > 0 {
		s.send("MOVE_OPCLICK", routePacket(false, r))
	}
	s.opObj(op, x, z, obj)
}

// reachableNpcOfType is npcOfType restricted to npcs the client's route
// finder can bring the player next to (a route that is not an "as near as
// possible" fallback).
func (s *session) reachableNpcOfType(typeName string) seenNpc {
	want := s.h.names.id("npc", typeName)
	best, bestDist := seenNpc{nid: -1}, 1<<30
	for _, n := range s.npcs {
		if n.typ != want {
			continue
		}
		r := s.h.clientMap().gm.Pathfinder.FindPathToEntity(0, s.px, s.pz, n.x, n.z, 1, 1, 1)
		if !r.Success || r.Alternative {
			continue
		}
		if d := max(abs(n.x-s.px), abs(n.z-s.pz)); d < bestDist {
			best, bestDist = n, d
		}
	}
	if best.nid < 0 {
		panic("no reachable npc of type " + typeName + " in view of " + s.name)
	}
	return best
}
