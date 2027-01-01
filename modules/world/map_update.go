package world

import (
	"fmt"

	"github.com/goscape/goscape-services/pkg/eventspb"
	entitypkg "github.com/zsrv/goscape/pkg/entity"
	"github.com/zsrv/goscape/pkg/gamemap"
	"github.com/zsrv/goscape/pkg/objtype"
	"github.com/zsrv/goscape/pkg/packall"
	"github.com/zsrv/goscape/pkg/zone"
)

// A rebuild that changed the map changes it in the running world: TS
// World.applyMapChanges and GameMap.applyMapChange (@fba2f4a3). New and
// removed npcs and ground objs are there at once. New land or locs the players
// can only see after they have loaded the map again, so everybody who is
// online gets the "system update" countdown and is logged out at the end of
// it.

// mapUpdateTicks is TS World.MAP_UPDATE_TICKS: the countdown, in ticks.
const mapUpdateTicks = 9

// applyMapChanges puts the changed squares into the world.
func (s *Server) applyMapChanges(changes []packall.MapChange) {
	if s.gamemap == nil {
		return
	}
	newMap := false
	for _, ch := range changes {
		if ch.Land != nil || ch.Locs != nil {
			newMap = true
		}
		s.applyMapChange(ch)
	}
	if !newMap {
		return
	}

	s.mapUpdateTick = s.currentTick + mapUpdateTicks
	if s.mapUpdatePlayers == nil {
		s.mapUpdatePlayers = map[*Player]struct{}{}
	}
	for p := range s.players.all() {
		s.mapUpdatePlayers[p] = struct{}{}
	}
	for p := range s.mapUpdatePlayers {
		sendUpdateRebootTimer(p, mapUpdateTicks)
	}
}

// loggedOutForMap reports whether the countdown of a map update has run out
// for p. processLogouts then logs them out whatever they are doing, as it does
// in a shutdown.
func (s *Server) loggedOutForMap(p *Player) bool {
	if s.mapUpdateTick == -1 || s.currentTick < s.mapUpdateTick {
		return false
	}
	_, waiting := s.mapUpdatePlayers[p]
	return waiting
}

// processMapUpdate runs at the end of every tick from mapUpdateTick on, until
// everybody who was on the old map is gone. TS World.processMapUpdate.
func (s *Server) processMapUpdate() {
	for p := range s.mapUpdatePlayers {
		if p.slot == -1 || s.players.get(p.slot) != p {
			delete(s.mapUpdatePlayers, p)
			continue
		}
		p.markLoggingOut(eventspb.LogoutEvent_REASON_SERVER_SHUTDOWN)
		if isClientConnected(p) {
			p.AddSessionLog(LoggerEventTypeEngine, "Logged out for map update")
			p.setCloseReason(closeReasonCodeShutdown)
			logoutAndClose(p)
		}
	}
	if len(s.mapUpdatePlayers) == 0 {
		s.mapUpdateTick = -1
	}
}

// applyMapChange puts one changed square into the world. A panic is contained
// to the square, as TS's try/catch does.
func (s *Server) applyMapChange(ch packall.MapChange) {
	defer func() {
		if r := recover(); r != nil {
			s.log.Error(fmt.Sprintf("Failed to apply map change %d_%d", ch.X, ch.Z), "err", r)
		}
	}()

	if ch.Land != nil || ch.Locs != nil {
		s.replaceSquare(ch)
	}
	if ch.Npcs != nil {
		gone, added := gamemap.DiffSpawns(ch.Npcs.Old, ch.Npcs.New, false, ch.X, ch.Z)
		for _, sp := range gone {
			s.removeStaticNpc(sp)
		}
		for _, sp := range added {
			s.addStaticNpc(sp)
		}
	}
	if ch.Objs != nil {
		gone, added := gamemap.DiffSpawns(ch.Objs.Old, ch.Objs.New, true, ch.X, ch.Z)
		for _, sp := range gone {
			z := s.zoneMap.Get(sp.Level, sp.X, sp.Z)
			if obj := z.StaticObj(sp.X, sp.Z, sp.TypeID, sp.Count); obj != nil {
				z.RemoveStaticObj(obj, s.currentTick)
				s.TrackZone(z)
			}
		}
		for _, sp := range added {
			if obj, z := s.addStaticObj(sp); obj != nil {
				z.RevealStaticObj(obj)
				s.TrackZone(z)
			}
		}
	}
}

// replaceSquare swaps the land and the locs of a square: out with the locs of
// the old map and all the collision it made, in with the new.
func (s *Server) replaceSquare(ch packall.MapChange) {
	var oldTypes []*objtype.LocType
	if types := s.gamemap.LocTypesOfSquare(ch.X, ch.Z); types != nil {
		oldTypes = types.Configs
	}
	for level := range 4 {
		for x := 0; x < 64; x += 8 {
			for z := 0; z < 64; z += 8 {
				zn := s.zoneMap.Get(level, ch.X*64+x, ch.Z*64+z)
				for _, loc := range zn.StaticLocs() {
					lt := configOrNil(oldTypes, loc.Type())
					if lt == nil {
						lt = s.locTypeOrNil(loc.Type())
					}
					if loc.IsActive && lt != nil && lt.BlockWalk {
						s.gamemap.ChangeLocCollision(loc.Shape(), loc.Angle(), lt.BlockRange,
							lt.Length, lt.Width, lt.Active, loc.X, loc.Z, loc.Level, false)
					}
					zn.RemoveStaticLoc(loc, s.currentTick)
				}
			}
		}
	}

	var land, locs packall.Edit
	if ch.Land != nil {
		land = *ch.Land
	}
	if ch.Locs != nil {
		locs = *ch.Locs
	}
	if land.Old != nil {
		s.gamemap.UnloadSquare(land.Old, locs.Old, ch.X, ch.Z)
	}
	for _, loc := range s.gamemap.LoadSquare(land.New, locs.New, ch.X, ch.Z) {
		s.placeStaticLoc(loc)
	}
}

// removeStaticNpc takes the npc that the map spawned there out of the world,
// wherever it has walked to since. TS World.removeStaticNpc.
func (s *Server) removeStaticNpc(sp gamemap.ObjSpawn) {
	for _, n := range s.npcLoop {
		if n.lifecycle != NpcLifecycleRespawn || n.baseType != sp.TypeID ||
			n.startX != sp.X || n.startZ != sp.Z || n.startLevel != sp.Level {
			continue
		}
		s.removeNpc(n, -1)
		if s.rsbuf != nil {
			s.rsbuf.RemoveNpc(int32(n.nid))
		}
		s.npcs[n.nid] = nil
		s.removeNpcLoop(n)
		n.Cleanup()
		return
	}
}

func (s *Server) addStaticNpc(sp gamemap.ObjSpawn) {
	if !s.gamemap.SpawnAllowed(sp.X, sp.Z) {
		return
	}
	typ := configOrNil(s.npcTypes.Configs, sp.TypeID)
	if typ == nil {
		s.logInvalidSpawn("npc", sp.TypeID, sp.X, sp.Z)
		return
	}
	if _, err := s.spawnBootNpc(typ, sp.TypeID, sp.X, sp.Z, sp.Level, s.cfg.NodeMembers); err != nil {
		s.log.Warn("npc registry full; spawn of the new map dropped", "type", sp.TypeID, "err", err)
	}
}

// addStaticObj puts a ground obj of the map into its zone. TS GameMap.spawnObj.
func (s *Server) addStaticObj(sp gamemap.ObjSpawn) (*entitypkg.Obj, *zone.Zone) {
	if !s.gamemap.SpawnAllowed(sp.X, sp.Z) {
		return nil, nil
	}
	typ := configOrNil(s.objTypes.Configs, sp.TypeID)
	if typ == nil {
		s.logInvalidSpawn("obj", sp.TypeID, sp.X, sp.Z)
		return nil, nil
	}
	if typ.Members && !s.cfg.NodeMembers {
		return nil, nil
	}
	obj := entitypkg.NewObj(sp.Level, sp.X, sp.Z, entitypkg.LifecycleRespawn, sp.TypeID, sp.Count)
	z := s.zoneMap.Get(sp.Level, sp.X, sp.Z)
	z.AddStaticObj(obj)
	return obj, z
}

// logInvalidSpawn reports a spawn whose type the pack does not have.
// DEVIATION: on the boot load TS EXITS over one (printFatalError); goscape
// starts without the spawn. TS does the same for a map that changes later.
func (s *Server) logInvalidSpawn(kind string, id, x, z int) {
	s.log.Error(fmt.Sprintf("Invalid %s type %d in map m%d_%d.jm2", kind, id, x>>6, z>>6))
}

// configOrNil is TS's XType.get(id): the config, or nothing for an id the pack
// does not have.
func configOrNil[T any](configs []*T, id int) *T {
	if id < 0 || id >= len(configs) {
		return nil
	}
	return configs[id]
}
