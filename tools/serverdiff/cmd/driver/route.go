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
	gm       *gamemap.GameMap
	locTypes *objtype.LocTypeConfigs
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
	h.world = &clientWorld{gm: gm, locTypes: locTypes}
	return h.world
}

// clientRoute turns the route finder's answer into what the client's tryMove
// would send, as a list of turning points:
//
//   - the client always sends a route when it finds one, and a route from a
//     tile that already satisfies the request is that one tile;
//   - an op click (near == false) that reaches nothing sends no route at all;
//   - a ground or minimap click (near == true) that cannot reach its tile
//     takes a reachable tile at most one away from it (tryMoveNearest = 1),
//     and sends nothing when there is none.
//
// At most 25 points are sent.
func (s *session) clientRoute(r routefinder.Route, near bool, x, z int) (pts [][2]int, nearest, ok bool) {
	if !r.Success {
		return nil, false, false
	}
	for _, p := range r.Waypoints {
		pts = append(pts, [2]int{p.X(), p.Z()})
	}
	if len(pts) == 0 {
		pts = [][2]int{{s.px, s.pz}}
	}
	if len(pts) > 25 {
		pts = pts[:25]
	}
	if r.Alternative {
		last := pts[len(pts)-1]
		if !near || max(abs(last[0]-x), abs(last[1]-z)) > 1 {
			return nil, false, false
		}
		return pts, true, true
	}
	return pts, false, true
}

// routePacket encodes a route the way the client does (tryMove): g1 ctrl-held,
// then the FIRST turning point as two absolute g2s, then the remaining points
// as signed byte offsets from the first.
func routePacket(run bool, pts [][2]int) []byte {
	ctrl := byte(0)
	if run {
		ctrl = 1
	}
	b := cat([]byte{ctrl}, p2(pts[0][0]), p2(pts[0][1]))
	for _, p := range pts[1:] {
		b = append(b, byte(p[0]-pts[0][0]), byte(p[1]-pts[0][1]))
	}
	return b
}

// sendRoute writes a route packet and raises the minimap flag on its
// destination, as tryMove does.
func (s *session) sendRoute(name string, run bool, pts [][2]int, trailer []byte) {
	s.send(name, append(routePacket(run, pts), trailer...))
	last := pts[len(pts)-1]
	s.setFlag(last[0], last[1])
}

// opRoute is the MOVE_OPCLICK of an op click, when the client finds a route.
func (s *session) opRoute(r routefinder.Route) {
	if pts, _, ok := s.clientRoute(r, false, 0, 0); ok {
		s.sendRoute("MOVE_OPCLICK", false, pts, nil)
	}
	s.opCross()
}

// clickTile is a left click on a ground tile: the client's route to it in
// MOVE_GAMECLICK. Returns false when the client would find no route (and
// send nothing).
func (s *session) clickTile(x, z int, run bool) bool {
	r := s.h.clientMap().gm.Pathfinder.FindPathPlain(s.plevel, s.px, s.pz, x, z)
	pts, _, ok := s.clientRoute(r, true, x, z)
	if !ok {
		return false
	}
	s.sendRoute("MOVE_GAMECLICK", run, pts, nil)
	return true
}

// clickMinimap is a click on the minimap (Client.java checkMinimap):
// MOVE_MINIMAPCLICK with the route and the 14-byte trailer — the click's
// offset from the minimap's centre in pixels, the camera yaw, 57, the
// minimap's anti-macro angle and zoom, 89, the player's fine local
// coordinates, whether the route ends NEAR the tile rather than on it
// (tryMoveNearest), 63. The minimap shows 4 pixels to a tile with north up
// when yaw, angle and zoom are 0, which is how the driver's client holds it.
func (s *session) clickMinimap(x, z int, run bool) bool {
	r := s.h.clientMap().gm.Pathfinder.FindPathPlain(s.plevel, s.px, s.pz, x, z)
	pts, near, ok := s.clientRoute(r, true, x, z)
	if !ok {
		return false
	}
	nearest := byte(0)
	if near {
		nearest = 1
	}
	fineX, fineZ := (s.px-s.baseX)*128+64, (s.pz-s.baseZ)*128+64
	trailer := cat([]byte{byte((x-s.px)*4 + 2), byte((s.pz-z)*4 + 2)}, p2(0), []byte{57, 0, 0, 89}, p2(fineX), p2(fineZ), []byte{nearest, 63})
	s.sendRoute("MOVE_MINIMAPCLICK", run, pts, trailer)
	return true
}

// clickNpc is a menu option on an npc: MOVE_OPCLICK with the client's route
// to it, then OPNPC<op> (Client.java: tryMove(..., 2, ...) then pIsaac(op)).
func (s *session) clickNpc(op, nid int) {
	s.routeToNpc(nid)
	s.opNpc(op, nid)
}

// routeToNpc is the MOVE_OPCLICK of a click on an npc.
func (s *session) routeToNpc(nid int) {
	n, ok := s.npc(nid)
	if !ok {
		panic("click: npc not in view")
	}
	s.opRoute(s.h.clientMap().gm.Pathfinder.FindPathToEntity(s.plevel, s.px, s.pz, n.x, n.z, 1, 1, 1))
}

// clickPlayerAt is a menu option on a player standing at (x, z).
func (s *session) clickPlayerAt(op, slot, x, z int) {
	s.routeToPlayer(x, z)
	switch op {
	case 1:
		s.opLogic(4, 1, 52, "ANTICHEAT_OPLOGIC4", []byte{131})
	case 4:
		s.opLogic(5, slot, 66, "ANTICHEAT_OPLOGIC5", []byte{154})
	}
	s.opPlayer(op, slot)
}

func (s *session) routeToPlayer(x, z int) {
	s.opRoute(s.h.clientMap().gm.Pathfinder.FindPathToEntity(s.plevel, s.px, s.pz, x, z, 1, 1, 1))
}

// clickObj is a menu option on a ground obj at (x, z).
func (s *session) clickObj(op, x, z int, obj string) {
	s.routeToObj(x, z)
	switch op {
	case 1:
		if (x-s.baseX)&3 == 0 {
			s.opLogic(7, 1, 123, "ANTICHEAT_OPLOGIC7", []byte{0, 0, 0, 0})
		} else {
			s.opLogic(7, 0, 123, "ANTICHEAT_OPLOGIC7", []byte{0, 0, 0, 0})
		}
	case 4:
		s.opLogic(8, z-s.baseZ, 75, "ANTICHEAT_OPLOGIC8", []byte{19})
	case 5:
		s.opLogic(3, s.baseZ, 118, "ANTICHEAT_OPLOGIC3", []byte{0, 0, 0, 0})
	}
	s.opObj(op, x, z, obj)
}

func (s *session) routeToObj(x, z int) {
	// tryMove to the tile itself, then — when that fails — to any tile next
	// to it (a 1x1 target)
	pf := s.h.clientMap().gm.Pathfinder
	r := pf.FindPathPlain(s.plevel, s.px, s.pz, x, z)
	if !r.Success || r.Alternative {
		r = pf.FindPathToEntity(s.plevel, s.px, s.pz, x, z, 1, 1, 1)
	}
	s.opRoute(r)
}

// staticLoc is a loc of the packed map, as the client's scene has it.
type staticLoc struct {
	id, x, z, level      int
	shape, angle         int
	width, length, force int
	name                 string
}

// locWithOp finds the static loc nearest to the player, on its level, whose
// menu option op (1..5) reads text — and whose name is named, when given —
// and which the client's route reaches (or which is within two tiles).
func (s *session) locWithOp(op int, text string, named ...string) staticLoc {
	w := s.h.clientMap()
	best, bestDist := staticLoc{id: -1}, 1<<30
	for _, l := range w.gm.StaticLocs() {
		if l.Level != s.plevel {
			continue
		}
		d := max(abs(l.X-s.px), abs(l.Z-s.pz))
		if d >= bestDist || d > 40 {
			continue
		}
		lt := w.locTypes.Configs[l.Type()]
		if lt == nil || len(lt.Op) < op || lt.Op[op-1] != text || (len(named) > 0 && lt.Name != named[0]) {
			continue
		}
		c := staticLoc{id: l.Type(), x: l.X, z: l.Z, level: l.Level, shape: l.Shape(), angle: l.Angle(), width: lt.Width, length: lt.Length, force: lt.ForceApproach, name: lt.Name}
		// a loc the player stands on or against needs no route
		if r := s.routeToLoc(c); d > 2 && (!r.Success || r.Alternative) {
			continue
		}
		best, bestDist = c, d
	}
	if best.id < 0 {
		panic("no reachable loc with op" + itoa(op) + " " + text + " near " + s.name)
	}
	return best
}

// routeToLoc is the route interactWithLoc asks tryMove for: to the loc's
// footprint for a centrepiece (shapes 10, 11, 22), turned by its angle, with
// its forceapproach flags turned the same way; to the wall or decoration
// otherwise.
func (s *session) routeToLoc(l staticLoc) routefinder.Route {
	width, length, force := l.width, l.length, l.force
	if l.angle == 1 || l.angle == 3 {
		width, length = length, width
	}
	if l.angle != 0 {
		force = (force<<l.angle)&0xf + force>>(4-l.angle)
	}
	return s.h.clientMap().gm.Pathfinder.FindPathToLoc(s.plevel, s.px, s.pz, l.x, l.z, 1, width, length, l.angle, l.shape, force)
}

// clickLoc is a menu option on a loc (Client.java doAction -> interactWithLoc):
// the op's own anticheat packet, cyclelogic2, MOVE_OPCLICK with the route,
// OPLOC<op>.
func (s *session) clickLoc(op int, l staticLoc) {
	switch op {
	case 2:
		s.opLogic(1, l.z-s.baseZ, 139, "ANTICHEAT_OPLOGIC1", []byte{0, 0, 0, 0})
	case 3:
		s.opLogic(2, 1, 124, "ANTICHEAT_OPLOGIC2", p2(37954))
	}
	s.locClicked()
	s.opRoute(s.routeToLoc(l))
	s.send("OPLOC"+string(rune('0'+op)), cat(p2(l.x), p2(l.z), p2(l.id)))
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
		r := s.h.clientMap().gm.Pathfinder.FindPathToEntity(s.plevel, s.px, s.pz, n.x, n.z, 1, 1, 1)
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
