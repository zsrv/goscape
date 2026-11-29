package main

import (
	"math"

	"github.com/zsrv/goscape/pkg/entity"
	"github.com/zsrv/goscape/pkg/pathfinder/routefinder"
)

// Clicks as the revision-225 client makes them (the reference Java client,
// client.java useMenuOption / handleMinimapInput): the route first where the
// target is in the world, then — for nine menu actions — an ANTICHEAT_OPLOGIC
// packet once that action's counter has reached its threshold, then the op
// packet itself. The counters are zeroed at login and never afterwards, so
// from the click that reaches the threshold on, EVERY such click carries the
// packet:
//
//	counter  action        counts                              from  packet
//	1        OPLOC4        clicks on a loc whose scene x & 3 == 0  99  ANTICHEAT_OPLOGIC1 p4(0), BEFORE the route
//	2        OPNPC3        clicks on an npc whose index & 3 == 0  124  ANTICHEAT_OPLOGIC2 p4(0)
//	3        OPHELD1       the obj id, added                       97  ANTICHEAT_OPLOGIC3 p3(14953816)
//	4        OPNPC5        clicks on an npc whose index & 3 == 0   85  ANTICHEAT_OPLOGIC4 p2(39596)
//	5        OPHELD4       clicks on a slot & 3 == 0               90  ANTICHEAT_OPLOGIC5
//	6        OPLOC5        the scene's base tile z, added          92  ANTICHEAT_OPLOGIC6 p4(0), BEFORE the route
//	7        INV_BUTTON5   clicks on a component id & 3 == 0       55  ANTICHEAT_OPLOGIC7 p4(0)
//	8        OPPLAYER2     every click                             90  ANTICHEAT_OPLOGIC8 p2(31114)
//	9        INV_BUTTON4   clicks on a slot & 3 == 0              130  ANTICHEAT_OPLOGIC9 p1(177)
//
// So counter 3 is past its threshold after the first Eat of anything with an
// id of 97 or more, and counter 6 after the first OPLOC5 anywhere north of
// z = 92: a real client sends those two all the time.
var oplogicFrom = [10]int{0, 99, 124, 97, 85, 90, 92, 55, 90, 130}

// oplogic counts one click of the action behind counter n (add is what the
// client adds: 1 when its condition holds, else 0; or the amount) and sends
// the anticheat packet when the client would.
func (s *session) oplogic(n, add int, name string, payload []byte) {
	if !s.rc.on {
		return
	}
	s.rc.oplogic[n] += add
	if s.rc.oplogic[n] >= oplogicFrom[n] {
		s.send(name, payload)
	}
}

func bit(cond bool) int {
	if cond {
		return 1
	}
	return 0
}

// clickHeld is a menu option on an item in an inventory: OPHELD<op>.
func (s *session) clickHeld(op int, obj string, slot int, com string) {
	switch op {
	case 1:
		s.oplogic(3, s.h.names.id("obj", obj), "ANTICHEAT_OPLOGIC3", []byte{0xe4, 0x2c, 0xd8}) // p3(14953816)
	case 4:
		s.oplogic(5, bit(slot&3 == 0), "ANTICHEAT_OPLOGIC5", nil)
	}
	s.opHeld(op, obj, slot, com)
}

// clickInv is a menu option on an item of an interface inventory (bank, shop,
// trade): INV_BUTTON<op>.
func (s *session) clickInv(op int, obj string, slot int, com string) {
	switch op {
	case 5:
		s.oplogic(7, bit(s.h.names.id("interface", com)&3 == 0), "ANTICHEAT_OPLOGIC7", p4(0))
	case 4:
		s.oplogic(9, bit(slot&3 == 0), "ANTICHEAT_OPLOGIC9", []byte{177})
	}
	s.invButton(op, obj, slot, com)
}

// staticLoc returns the static loc with the given display name whose
// south-west tile is (x, z) on the session's level.
func (s *session) staticLoc(x, z int, name string) *entity.Loc {
	w := s.h.clientMap()
	for _, l := range w.gm.StaticLocs() {
		if l.X == x && l.Z == z && l.Level == s.level {
			if t := w.locTypes.Configs[l.Type()]; t != nil && t.Name == name {
				return l
			}
		}
	}
	panic("no static loc " + name + " at " + itoa(x) + "," + itoa(z))
}

// forget takes a static loc's collision off the driver's map: what the client
// does when the server removes the loc (a door that has been opened).
func (s *session) forget(l *entity.Loc) {
	w := s.h.clientMap()
	if t := w.locTypes.Configs[l.Type()]; t != nil && t.BlockWalk {
		w.gm.ChangeLocCollision(l.Shape(), l.Angle(), t.BlockRange, l.Length, l.Width, t.Active, l.X, l.Z, l.Level, false)
	}
}

// routeToLoc is the route interactWithLoc asks tryMove for: to the loc's
// footprint for a centrepiece (shapes 10, 11, 22), turned by its angle, with
// its forceapproach flags turned the same way; to the wall or decoration
// otherwise.
func (s *session) routeToLoc(l *entity.Loc) routefinder.Route {
	w := s.h.clientMap()
	width, length, force := 1, 1, 0
	if t := w.locTypes.Configs[l.Type()]; t != nil {
		width, length, force = t.Width, t.Length, t.ForceApproach
	}
	angle := l.Angle()
	if angle == 1 || angle == 3 {
		width, length = length, width
	}
	if angle != 0 {
		force = (force<<angle)&0xf + force>>(4-angle)
	}
	return w.gm.Pathfinder.FindPathToLoc(s.level, s.px, s.pz, l.X, l.Z, 1, width, length, angle, l.Shape(), force)
}

// locWithOp finds the static loc nearest to the player, on its level, whose
// menu option op (1..5) reads text — and whose name is named, when given —
// and which the client's route reaches (or which is within two tiles).
func (s *session) locWithOp(op int, text string, named ...string) *entity.Loc {
	w := s.h.clientMap()
	var best *entity.Loc
	bestDist := 1 << 30
	for _, l := range w.gm.StaticLocs() {
		if l.Level != s.level {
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
		// a loc the player stands on or against needs no route
		if r := s.routeToLoc(l); d > 2 && (!r.Success || r.Alternative) {
			continue
		}
		best, bestDist = l, d
	}
	if best == nil {
		panic("no reachable loc with op" + itoa(op) + " " + text + " near " + s.name)
	}
	return best
}

// clickLoc is a menu option on a loc (interactWithLoc): the client's route to
// it in MOVE_OPCLICK, then OPLOC<op> (OpLocDecoder: g2 x, g2 z, g2 loc).
func (s *session) clickLoc(op int, l *entity.Loc) {
	switch op {
	case 4:
		s.oplogic(1, bit((l.X-s.baseX)&3 == 0), "ANTICHEAT_OPLOGIC1", p4(0))
	case 5:
		s.oplogic(6, s.baseZ, "ANTICHEAT_OPLOGIC6", p4(0))
	}
	if r := s.routeToLoc(l); len(r.Waypoints) > 0 {
		s.send("MOVE_OPCLICK", routePacket(false, r))
	}
	s.send("OPLOC"+string(rune('0'+op)), cat(p2(l.X), p2(l.Z), p2(l.Type())))
}

// useOnLoc is a held item used on a loc: the route, then OPLOCU (OpLocUDecoder:
// g2 x, g2 z, g2 loc, g2 useObj, g2 useSlot, g2 useCom).
func (s *session) useOnLoc(l *entity.Loc, obj string, slot int, com string) {
	if r := s.routeToLoc(l); len(r.Waypoints) > 0 {
		s.send("MOVE_OPCLICK", routePacket(false, r))
	}
	s.send("OPLOCU", cat(p2(l.X), p2(l.Z), p2(l.Type()), p2(s.h.names.id("obj", obj)), p2(slot), p2(s.h.names.id("interface", com))))
}

// castOnObj is a spell cast on an obj on the ground: the route, then OPOBJT
// (OpObjTDecoder: g2 x, g2 z, g2 obj, g2 spellCom).
func (s *session) castOnObj(x, z int, ground, spell string) {
	r := s.h.clientMap().gm.Pathfinder.FindPathPlain(s.level, s.px, s.pz, x, z)
	if len(r.Waypoints) > 0 {
		s.send("MOVE_OPCLICK", routePacket(false, r))
	}
	s.send("OPOBJT", cat(p2(x), p2(z), p2(s.h.names.id("obj", ground)), p2(s.h.names.id("interface", spell))))
}

// resumeCount answers a count dialog: RESUME_P_COUNTDIALOG
// (ResumePCountDialogDecoder: g4s).
func (s *session) resumeCount(n int) { s.send("RESUME_P_COUNTDIALOG", p4(n)) }

// routeToNpc is the client's route to an npc in view, as MOVE_OPCLICK.
func (s *session) routeToNpc(nid int) {
	n, ok := s.npc(nid)
	if !ok {
		panic("npc " + itoa(nid) + " is not in view of " + s.name)
	}
	size := s.h.clientMap().npcSize(n.typ)
	r := s.h.clientMap().gm.Pathfinder.FindPathToEntity(s.level, s.px, s.pz, n.x, n.z, 1, size, size)
	if len(r.Waypoints) > 0 {
		s.send("MOVE_OPCLICK", routePacket(false, r))
	}
}

// castOnNpc is a spell cast on an npc: the route, then OPNPCT (OpNpcTDecoder:
// g2 nid, g2 spellCom).
func (s *session) castOnNpc(nid int, spell string) {
	s.routeToNpc(nid)
	s.send("OPNPCT", cat(p2(nid), p2(s.h.names.id("interface", spell))))
}

// useOnNpc is a held item used on an npc: the route, then OPNPCU
// (OpNpcUDecoder: g2 nid, g2 useObj, g2 useSlot, g2 useCom).
func (s *session) useOnNpc(nid int, obj string, slot int, com string) {
	s.routeToNpc(nid)
	s.send("OPNPCU", cat(p2(nid), p2(s.h.names.id("obj", obj)), p2(slot), p2(s.h.names.id("interface", com))))
}

// routeToPlayer is the client's route to a player standing at (x, z).
func (s *session) routeToPlayer(x, z int) {
	r := s.h.clientMap().gm.Pathfinder.FindPathToEntity(s.level, s.px, s.pz, x, z, 1, 1, 1)
	if len(r.Waypoints) > 0 {
		s.send("MOVE_OPCLICK", routePacket(false, r))
	}
}

// castOnPlayer is a spell cast on a player: the route, then OPPLAYERT
// (OpPlayerTDecoder: g2 slot, g2 spellCom).
func (s *session) castOnPlayer(slot, x, z int, spell string) {
	s.routeToPlayer(x, z)
	s.send("OPPLAYERT", cat(p2(slot), p2(s.h.names.id("interface", spell))))
}

// useOnPlayer is a held item used on a player: the route, then OPPLAYERU
// (OpPlayerUDecoder: g2 slot, g2 useObj, g2 useSlot, g2 useCom).
func (s *session) useOnPlayer(slot, x, z int, obj string, invSlot int, com string) {
	s.routeToPlayer(x, z)
	s.send("OPPLAYERU", cat(p2(slot), p2(s.h.names.id("obj", obj)), p2(invSlot), p2(s.h.names.id("interface", com))))
}

// useOnObj is a held item used on an obj on the ground: the route, then
// OPOBJU (OpObjUDecoder: g2 x, g2 z, g2 obj, g2 useObj, g2 useSlot, g2 useCom).
func (s *session) useOnObj(x, z int, ground, obj string, slot int, com string) {
	r := s.h.clientMap().gm.Pathfinder.FindPathPlain(s.level, s.px, s.pz, x, z)
	if len(r.Waypoints) > 0 {
		s.send("MOVE_OPCLICK", routePacket(false, r))
	}
	s.send("OPOBJU", cat(p2(x), p2(z), p2(s.h.names.id("obj", ground)), p2(s.h.names.id("obj", obj)), p2(slot), p2(s.h.names.id("interface", com))))
}

// clickMinimap is a left click on the minimap over tile (x, z)
// (handleMinimapInput): MOVE_MINIMAPCLICK with the client's route — to the
// nearest reachable tile when the tile itself is not — and the 14 bytes the
// client appends to this packet only:
//
//	p1 click x, p1 click y   pixels from the minimap's centre
//	p2 camera yaw
//	p1 57
//	p1 minimap anticheat angle, p1 minimap zoom
//	p1 89
//	p2 own x, p2 own z       scene units: 128 to a tile, from the scene's base
//	p1 1 when the route ends on a nearest tile instead of the clicked one
//	p1 63
//
// The length byte counts them (2 per turning point + 3 + 14). Returns false
// when the client finds no route and sends nothing.
func (s *session) clickMinimap(x, z int, run bool) bool {
	r := s.h.clientMap().gm.Pathfinder.FindPathPlain(s.level, s.px, s.pz, x, z)
	if len(r.Waypoints) == 0 {
		return false
	}
	// the click that lands on the tile, for a camera at rc.yaw and no zoom:
	// the client turns (click x, click y) by the yaw and takes 32 scene
	// units a pixel.
	ang := float64(s.rc.yaw) * 2 * math.Pi / 2048
	dx, dz := float64((x-s.px)*128), float64((z-s.pz)*128)
	cx := int(math.Round((dx*math.Cos(ang) + dz*math.Sin(ang)) / 32))
	cy := int(math.Round((dx*math.Sin(ang) - dz*math.Cos(ang)) / 32))
	nearest := byte(0)
	if r.Alternative {
		nearest = 1
	}
	trailer := cat(
		[]byte{byte(cx), byte(cy)}, p2(s.rc.yaw),
		[]byte{57, 0, 0, 89},
		p2((s.px-s.baseX)*128+64), p2((s.pz-s.baseZ)*128+64),
		[]byte{nearest, 63},
	)
	s.send("MOVE_MINIMAPCLICK", append(routePacket(run, r), trailer...))
	return true
}
