package main

import (
	"io"
	"log/slog"

	"github.com/zsrv/goscape/pkg/gamemap"
	"github.com/zsrv/goscape/pkg/objtype"
	"github.com/zsrv/goscape/pkg/pathfinder/collision"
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
	r := s.h.clientMap().gm.Pathfinder.FindPathPlain(s.level, s.px, s.pz, x, z)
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
	r := s.h.clientMap().gm.Pathfinder.FindPathToEntity(s.level, s.px, s.pz, n.x, n.z, 1, size, size)
	if len(r.Waypoints) > 0 {
		s.send("MOVE_OPCLICK", routePacket(false, r))
	}
	s.opNpc(op, nid)
}

// clickPlayerAt is a menu option on a player standing at (x, z).
func (s *session) clickPlayerAt(op, slot, x, z int) {
	r := s.h.clientMap().gm.Pathfinder.FindPathToEntity(s.level, s.px, s.pz, x, z, 1, 1, 1)
	if len(r.Waypoints) > 0 {
		s.send("MOVE_OPCLICK", routePacket(false, r))
	}
	s.opPlayer(op, slot)
}

// clickObj is a menu option on a ground obj at (x, z).
func (s *session) clickObj(op, x, z int, obj string) {
	r := s.h.clientMap().gm.Pathfinder.FindPathPlain(s.level, s.px, s.pz, x, z)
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
		r := s.h.clientMap().gm.Pathfinder.FindPathToEntity(s.level, s.px, s.pz, n.x, n.z, 1, 1, 1)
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

// clickMinimap is a left click on the minimap (Client.java handleMinimapInput):
// the client's route to the tile under the click — or, when there is none, to
// the nearest tile it can reach (tryMove with tryNearest) — in
// MOVE_MINIMAPCLICK, followed by the 14 bytes the client appends: the click's
// offset from the minimap's centre, the camera yaw, the minimap's anticheat
// rotation and zoom, the player's fine position in the scene and whether the
// route ends beside the tile instead of on it. With the camera facing north
// and no rotation or zoom the minimap shows four pixels to the tile, north
// up. Returns false when the client would send nothing (no route at all, or
// the player already stands on the tile).
func (s *session) clickMinimap(x, z int, run bool) bool {
	return s.clickMinimapTurned(x, z, run, 0)
}

// clickMinimapTurned is clickMinimap with the camera turned a quarter, a half
// or three quarters of a circle (yaw 512, 1024, 1536 of 2048): the same tile
// is then under another pixel of the minimap, and the trailer says so.
func (s *session) clickMinimapTurned(x, z int, run bool, yaw int) bool {
	dx, dz := x-s.px, z-s.pz
	if abs(dx) > 17 || abs(dz) > 17 {
		panic("clickMinimap: the tile is off the minimap")
	}
	r := s.h.clientMap().gm.Pathfinder.FindPath(s.level, s.px, s.pz, x, z, 1, 1, 1, 0, -1, true, 0, 25, collision.TypeNormal)
	if len(r.Waypoints) == 0 {
		return false
	}
	trailer := minimapTrailer(dx, dz, (s.px-s.baseX)*128+64, (s.pz-s.baseZ)*128+64, r.Alternative, yaw)
	s.send("MOVE_MINIMAPCLICK", append(routePacket(run, r), trailer...))
	return true
}

// minimapTrailer is what handleMinimapInput writes after the route: p1(x),
// p1(y) — the click, in pixels from the minimap's centre —, p2(orbitCameraYaw),
// p1(57), p1(macroMinimapAngle), p1(macroMinimapZoom), p1(89),
// p2(localPlayer.x), p2(localPlayer.z) — fine scene coordinates —,
// p1(tryMoveNearest), p1(63).
//
// The client turns the click into a tile with
//
//	relX = x*cos + y*sin >> 11;  relY = y*cos - x*sin >> 11
//	tileX = localPlayer.x + relX >> 7;  tileZ = localPlayer.z - relY >> 7
//
// where sin and cos are those of the yaw scaled by 256 + macroMinimapZoom: a
// tile is four pixels, and with yaw 0 north is up. The driver's minimap has
// no anticheat rotation or zoom, and its camera is turned by quarters only,
// for which the inverse is exact: the player stands in the middle of its
// tile, so a click a whole number of tiles away is the middle of that tile.
func minimapTrailer(dx, dz, fineX, fineZ int, nearest bool, yaw int) []byte {
	n := byte(0)
	if nearest {
		n = 1
	}
	var x, y int
	switch yaw {
	case 0: // sin 0, cos 1: relX = 32x, relY = 32y
		x, y = dx*4, -dz*4
	case 512: // sin 1, cos 0: relX = 32y, relY = -32x
		x, y = dz*4, dx*4
	case 1024: // sin 0, cos -1: relX = -32x, relY = -32y
		x, y = -dx*4, dz*4
	case 1536: // sin -1, cos 0: relX = -32y, relY = 32x
		x, y = -dz*4, -dx*4
	default:
		panic("minimapTrailer: the camera turns by quarters only")
	}
	return cat(
		[]byte{byte(x), byte(y)},
		p2(yaw),
		[]byte{57, 0, 0, 89},
		p2(fineX), p2(fineZ),
		[]byte{n, 63},
	)
}

// staticLoc finds the loc with a menu option that the map has at (x, z) on
// the session's level.
func (s *session) staticLoc(x, z int) (shape, angle int, lt *objtype.LocType, id int) {
	w := s.h.clientMap()
	for _, l := range w.gm.StaticLocs() {
		if l.X != x || l.Z != z || l.Level != s.level {
			continue
		}
		lt := w.locTypes.Configs[l.Type()]
		if lt == nil || lt.Name == "" {
			continue
		}
		return l.Shape(), l.Angle(), lt, l.Type()
	}
	panic("no named loc at " + itoa(x) + "," + itoa(z))
}

// locRoute is the route the client computes for a click on a loc
// (Client.java interactWithLoc): to the footprint of a centrepiece or ground
// decoration, honouring its forceapproach sides, or to the wall or
// decoration's own tile by its shape and angle. Nil when the client finds no
// route (it then sends the OPLOC packet alone).
func (s *session) locRoute(x, z int) (route []byte, id int) {
	shape, angle, lt, id := s.staticLoc(x, z)
	pf := s.h.clientMap().gm.Pathfinder
	width, length, block := 0, 0, 0
	if shape == 10 || shape == 11 || shape == 22 {
		width, length = lt.Width, lt.Length
		if angle == 1 || angle == 3 {
			width, length = length, width
		}
		block = lt.ForceApproach
		if angle != 0 {
			block = (block >> (4 - angle)) + (block << angle & 0xF)
		}
	}
	r := pf.FindPath(s.level, s.px, s.pz, x, z, 1, width, length, angle, shape, false, block, 25, collision.TypeNormal)
	if len(r.Waypoints) == 0 {
		return nil, id
	}
	return routePacket(false, r), id
}

// clickLoc is a menu option on the loc at (x, z): MOVE_OPCLICK with the
// client's route, then OPLOC<op> (OpLocDecoder: g2 x, g2 z, g2 loc). A real
// client sends ANTICHEAT_OPLOGIC1 before the route of an OPLOC4 (counting
// locs whose scene x is a multiple of four, from 99) and ANTICHEAT_OPLOGIC6
// before the route of an OPLOC5 (adding the scene's base z each time, from 92
// — that is, always) (Client.java useMenuOption, actions 581 and 1501).
func (s *session) clickLoc(op, x, z int) {
	switch op {
	case 4:
		s.oplogic(1, low2Clear(x-s.baseX), []byte{0, 0, 0, 0})
	case 5:
		s.oplogic(6, s.baseZ, []byte{0, 0, 0, 0})
	}
	route, id := s.locRoute(x, z)
	if route != nil {
		s.send("MOVE_OPCLICK", route)
	}
	s.send("OPLOC"+string(rune('0'+op)), cat(p2(x), p2(z), p2(id)))
}

// useOnLoc is a held item used on the loc at (x, z): the route, then OPLOCU
// (OpLocUDecoder: g2 x, g2 z, g2 loc, g2 obj, g2 slot, g2 com).
func (s *session) useOnLoc(x, z int, obj string, slot int, com string) {
	route, id := s.locRoute(x, z)
	if route != nil {
		s.send("MOVE_OPCLICK", route)
	}
	s.send("OPLOCU", cat(p2(x), p2(z), p2(id), p2(s.h.names.id("obj", obj)), p2(slot), p2(s.h.names.id("interface", com))))
}

// npcRoute sends the client's route to an npc, if there is one.
func (s *session) npcRoute(nid int) {
	n, ok := s.npc(nid)
	if !ok {
		panic("npc not in view")
	}
	r := s.h.clientMap().gm.Pathfinder.FindPathToEntity(s.level, s.px, s.pz, n.x, n.z, 1, 1, 1)
	if len(r.Waypoints) > 0 {
		s.send("MOVE_OPCLICK", routePacket(false, r))
	}
}

// castOnNpc is a spell cast on an npc: the route, then OPNPCT (OpNpcTDecoder:
// g2 nid, g2 spell component).
func (s *session) castOnNpc(nid int, spell string) {
	s.npcRoute(nid)
	s.send("OPNPCT", cat(p2(nid), p2(s.h.names.id("interface", spell))))
}

// useOnNpc is a held item used on an npc: the route, then OPNPCU
// (OpNpcUDecoder: g2 nid, g2 obj, g2 slot, g2 com).
func (s *session) useOnNpc(nid int, obj string, slot int, com string) {
	s.npcRoute(nid)
	s.send("OPNPCU", cat(p2(nid), p2(s.h.names.id("obj", obj)), p2(slot), p2(s.h.names.id("interface", com))))
}

// useOnPlayer is a held item used on a player standing at (x, z): the route,
// then OPPLAYERU (OpPlayerUDecoder: g2 slot, g2 obj, g2 slot, g2 com).
func (s *session) useOnPlayer(pid, x, z int, obj string, slot int, com string) {
	r := s.h.clientMap().gm.Pathfinder.FindPathToEntity(s.level, s.px, s.pz, x, z, 1, 1, 1)
	if len(r.Waypoints) > 0 {
		s.send("MOVE_OPCLICK", routePacket(false, r))
	}
	s.send("OPPLAYERU", cat(p2(pid), p2(s.h.names.id("obj", obj)), p2(slot), p2(s.h.names.id("interface", com))))
}

// castOnObj is a spell cast on a ground obj: the route, then OPOBJT
// (OpObjTDecoder: g2 x, g2 z, g2 obj, g2 spell component).
func (s *session) castOnObj(x, z int, obj, spell string) {
	r := s.h.clientMap().gm.Pathfinder.FindPathPlain(s.level, s.px, s.pz, x, z)
	if len(r.Waypoints) > 0 {
		s.send("MOVE_OPCLICK", routePacket(false, r))
	}
	s.send("OPOBJT", cat(p2(x), p2(z), p2(s.h.names.id("obj", obj)), p2(s.h.names.id("interface", spell))))
}

// castOnPlayer is a spell cast on a player standing at (x, z): the route,
// then OPPLAYERT (OpPlayerTDecoder: g2 slot, g2 spell component).
func (s *session) castOnPlayer(pid, x, z int, spell string) {
	r := s.h.clientMap().gm.Pathfinder.FindPathToEntity(s.level, s.px, s.pz, x, z, 1, 1, 1)
	if len(r.Waypoints) > 0 {
		s.send("MOVE_OPCLICK", routePacket(false, r))
	}
	s.send("OPPLAYERT", cat(p2(pid), p2(s.h.names.id("interface", spell))))
}
