package world

import (
	"fmt"
	"path/filepath"
	"slices"

	"github.com/zsrv/goscape/pkg/cache"
	"github.com/zsrv/goscape/pkg/inventory"
	"github.com/zsrv/goscape/pkg/objtype"
	"github.com/zsrv/goscape/pkg/script"
)

// resizeVarShared mirrors TS World.reload's VarSharedType resize block. When the new VarSharedType count differs from
// the old, allocates fresh slices of the new size, copies the overlap
// from old, then re-initializes EVERY slot per type (DEVIATION-NAI-190-
// D3-CANDIDATE-VARSHARED-CLOBBER — TS clobbers copied values; mirrored
// verbatim per the true-to-TS gate).
//
// When the counts match, returns the input slices unchanged (TS L246's
// `if` guard).
func resizeVarShared(oldVars []int32, oldStrs []string, newConfigs []*objtype.VarSharedType) (newVars []int32, newStrs []string) {
	if len(oldVars) == len(newConfigs) {
		return oldVars, oldStrs
	}
	newVars = make([]int32, len(newConfigs))
	newStrs = make([]string, len(newConfigs))
	n := min(len(oldVars), len(newVars))
	copy(newVars, oldVars[:n])
	copy(newStrs, oldStrs[:n])
	// TS L259-267: iterates ALL indices unconditionally, clobbering
	// copied non-string slots. Mirrored verbatim.
	for i := 0; i < len(newVars); i++ {
		varsh := newConfigs[i]
		if varsh == nil {
			continue // goscape-defensive; TS VarSharedType.get(id) returns a sentinel
		}
		if varsh.Type == objtype.ScriptVarTypeString {
			continue
		}
		if varsh.Type == objtype.ScriptVarTypeInt {
			newVars[i] = 0
		} else {
			newVars[i] = -1
		}
	}
	return newVars, newStrs
}

// reconcileInvs mirrors TS World.reload L221-236 (the `if (clearInvs)`
// branch). Returns a fresh map containing SCOPE_SHARED slots
// rebuilt from type; deletes SCOPE_TEMP slots from each player's
// invs map. Caller assigns the returned map to s.invs (replacing
// the prior one, matching TS L222 this.invs.clear()).
//
// SCOPE_PERM invs are persisted to save files and not reconciled (TS
// L222-235 does not touch SCOPE_PERM — only SHARED and TEMP have arms).
//
// Runs on the tick goroutine; no lock acquisition (memory
// plan_race_tag_for_cross_goroutine_test: production world is
// single-goroutine; tick is sole writer to p.invs).
func reconcileInvs(players []*Player, invTypes *objtype.InvTypeConfigs) map[int]*inventory.Inventory {
	fresh := make(map[int]*inventory.Inventory)
	if invTypes == nil {
		return fresh
	}
	for id := 0; id < len(invTypes.Configs); id++ {
		inv := invTypes.Configs[id]
		if inv == nil {
			continue // goscape-defensive; TS InvType.get(id) returns a sentinel
		}
		switch inv.Scope {
		case objtype.InvTypeScopeShared:
			fresh[id] = inventory.FromType(inv)
		case objtype.InvTypeScopeTemp:
			for _, p := range players {
				if p == nil || p.invs == nil {
					continue
				}
				delete(p.invs, id)
			}
			// SCOPE_PERM: TS does not reconcile (persisted).
		}
	}
	return fresh
}

// broadcast routes through the optional capture hook (test-injected)
// or falls back to Server.BroadcastMes (production).
func (s *Server) broadcast(msg string) {
	if s.broadcastMesFunc != nil {
		s.broadcastMesFunc(msg)
		return
	}
	s.BroadcastMes(msg)
}

// Reload reads the whole pack in cfg.CachePath again: TS World.reload() with no
// `changed` argument (World.ts:212 @fba2f4a3), which ::reload and the friends
// server's RELAY_RELOAD (clearInvs=false) call.
func (s *Server) Reload(clearInvs bool) error { return s.reload(clearInvs, nil) }

// reload reads the parts of the pack that a rebuild changed, by the names
// packall.Result.Changed gives them; nil is everything. TS
// World.reload(clearInvs, changed).
//
// Besides the time it saves, it matters which parts are named: the shared
// inventories (the shops) start over only if the inv config changed, so an
// edited script no longer empties them.
//
// Runs on the tick goroutine; the tick is held up for as long as it takes, as
// TS's main thread is.
//
// Deviations:
//   - The GameMap is handed the new loc and obj types; TS reads package
//     singletons.
//   - Everything up to and including the inv types is loaded before any of it
//     is swapped in, so an unreadable config there changes nothing. TS replaces
//     them one by one. After that an error leaves the rest as it was, as in TS.
//   - See resizeVarShared for what happens to the shared vars.
func (s *Server) reload(clearInvs bool, changed map[string]bool) error {
	cachePath := s.cfg.CachePath
	has := func(part string) bool { return changed == nil || changed[part] }

	if has("client") || has("ondemand") {
		if s.onDemand != nil {
			if err := s.onDemand.reloadCache(cachePath); err != nil {
				s.logContent.Error("client cache reload failed; the update server keeps the previous one", "err", err)
			}
		}
	}

	varps, err := loadIf(has("varp"), s.varpTypes, "varp", func() (*objtype.VarpTypeConfigs, error) { return objtype.LoadVarpTypes(cachePath) })
	if err != nil {
		return err
	}
	varbits, err := loadIf(has("varbit"), s.varbitTypes, "varbit", func() (*objtype.VarBitTypeConfigs, error) { return objtype.LoadVarBitTypes(cachePath) })
	if err != nil {
		return err
	}
	params, err := loadIf(has("param"), s.paramTypes, "param", func() (*objtype.ParamTypeConfigs, error) { return objtype.LoadParams(cachePath) })
	if err != nil {
		return err
	}
	objs, err := loadIf(has("obj"), s.objTypes, "obj", func() (*objtype.ObjTypeConfigs, error) {
		return objtype.LoadObjTypes(cachePath, params, s.cfg.NodeMembers)
	})
	if err != nil {
		return err
	}
	locs, err := loadIf(has("loc"), s.locTypes, "loc", func() (*objtype.LocTypeConfigs, error) { return objtype.LoadLocTypes(cachePath) })
	if err != nil {
		return err
	}
	npcs, err := loadIf(has("npc"), s.npcTypes, "npc", func() (*objtype.NPCTypeConfigs, error) { return objtype.LoadNPCTypes(cachePath) })
	if err != nil {
		return err
	}
	idks, err := loadIf(has("idk"), s.idkTypes, "idk", func() (*objtype.IdkTypeConfigs, error) { return objtype.LoadIdkTypes(cachePath) })
	if err != nil {
		return err
	}
	seqs, err := loadIf(has("seq"), s.seqTypes, "seq", func() (*objtype.SeqTypeConfigs, error) {
		frames, err := objtype.LoadAnimFrames(cachePath)
		if err != nil {
			return nil, err
		}
		return objtype.LoadSeqTypes(cachePath, frames)
	})
	if err != nil {
		return err
	}
	spotanims, err := loadIf(has("spotanim"), s.spotanimTypes, "spotanim", func() (*objtype.SpotanimTypeConfigs, error) { return objtype.LoadSpotanimTypes(cachePath) })
	if err != nil {
		return err
	}
	categories, err := loadIf(has("category"), s.categoryTypes, "category", func() (*objtype.CategoryTypeConfigs, error) { return objtype.LoadCategoryTypes(cachePath) })
	if err != nil {
		return err
	}
	enums, err := loadIf(has("enum"), s.enumTypes, "enum", func() (*objtype.EnumTypeConfigs, error) { return objtype.LoadEnumTypes(cachePath) })
	if err != nil {
		return err
	}
	structs, err := loadIf(has("struct"), s.structTypes, "struct", func() (*objtype.StructTypeConfigs, error) { return objtype.LoadStructTypes(cachePath) })
	if err != nil {
		return err
	}
	invs, err := loadIf(has("inv"), s.invTypes, "inv", func() (*objtype.InvTypeConfigs, error) { return objtype.LoadInvTypes(cachePath) })
	if err != nil {
		return err
	}

	s.varpTypes, s.varbitTypes, s.paramTypes = varps, varbits, params
	s.objTypes, s.locTypes, s.npcTypes = objs, locs, npcs
	s.idkTypes, s.seqTypes, s.spotanimTypes = idks, seqs, spotanims
	s.categoryTypes, s.enumTypes, s.structTypes, s.invTypes = categories, enums, structs, invs
	s.renewNpcTypes()

	if has("inv") && clearInvs {
		s.invs = reconcileInvs(slices.Collect(s.players.all()), s.invTypes)
	}

	if s.mesanimTypes, err = loadIf(has("mesanim"), s.mesanimTypes, "mesanim", func() (*objtype.MesanimTypeConfigs, error) { return objtype.LoadMesanimTypes(cachePath) }); err != nil {
		return err
	}
	if s.dbTableTypes, err = loadIf(has("dbtable"), s.dbTableTypes, "dbtable", func() (*objtype.DbTableTypeConfigs, error) { return objtype.LoadDbTableTypes(cachePath) }); err != nil {
		return err
	}
	if s.dbRowTypes, err = loadIf(has("dbrow"), s.dbRowTypes, "dbrow", func() (*objtype.DbRowTypeConfigs, error) { return objtype.LoadDbRowTypes(cachePath) }); err != nil {
		return err
	}
	if has("dbtable") || has("dbrow") {
		s.dbTableIndex = objtype.BuildDbTableIndex(s.dbTableTypes, s.dbRowTypes)
	}
	if s.huntTypes, err = loadIf(has("hunt"), s.huntTypes, "hunt", func() (*objtype.HuntTypeConfigs, error) { return objtype.LoadHuntTypes(cachePath) }); err != nil {
		return err
	}
	if s.varnTypes, err = loadIf(has("varn"), s.varnTypes, "varn", func() (*objtype.VarnTypeConfigs, error) { return objtype.LoadVarnTypes(cachePath) }); err != nil {
		return err
	}
	if s.varsTypes, err = loadIf(has("vars"), s.varsTypes, "vars", func() (*objtype.VarsTypeConfigs, error) { return objtype.LoadVarsTypes(cachePath) }); err != nil {
		return err
	}
	if has("vars") {
		s.vars, s.varsStrings = resizeVarShared(s.vars, s.varsStrings, s.varsTypes.Configs)
	}
	if s.componentTypes, err = loadIf(has("interface"), s.componentTypes, "component", func() (*objtype.ComponentTypeConfigs, error) { return objtype.LoadComponentTypes(cachePath) }); err != nil {
		return err
	}

	if has("script") {
		s.reloadScripts(filepath.Join(cachePath, "server"), changed == nil)
	}

	// arch-29.7: a reload must never crash a running world over a cache
	// read failure — log and keep serving the previous CRC snapshot rather
	// than aborting the reload (which would leave later steps unapplied).
	if has("client") {
		if err := cache.MakeCRCs(cachePath); err != nil {
			s.logContent.Error("crc table reload failed; keeping previous snapshot", "err", err)
		}
	}

	if s.gamemap != nil {
		s.gamemap.SetLocTypes(s.locTypes)
		s.gamemap.SetObjTypes(s.objTypes)
		s.gamemap.SetMembers(s.cfg.NodeMembers)
	}

	return nil
}

// renewNpcTypes gives the npcs in the world the type that is loaded now. TS
// looks the type up each time it needs it (NpcType.get(this.type)), and we
// hold on to it. What an npc copied from its type when it was made, its size
// and its stats, stays until it respawns or changes type, as in TS. An npc
// whose type is gone keeps the one it has.
func (s *Server) renewNpcTypes() {
	for _, n := range s.npcs {
		if n == nil {
			continue
		}
		if typ := n.lookupType(n.typeId); typ != nil {
			n.typ = typ
		}
	}
}

// reloadScripts is the script part of TS World.reload (World.ts:284-293
// @fba2f4a3):
//
//	const count = ScriptProvider.load('data/pack');
//	if (count === -1) {
//	    if (Environment.node.debug) this.broadcastMes('There was an issue while reloading scripts.');
//	} else if (changed === null) {
//	    printDebug(`Loaded ${count} scripts`);
//	}
//
// The players are told of a failure only; "Loaded N scripts." used to be
// broadcast on a debug world.
//
// A pack with one script that does not decode loads NOTHING and the scripts of
// the last good load keep running (ScriptProvider.parse returns -1 before it
// replaces its tables; script.Provider.Load does the same).
// DEVIATION (crash): an empty or other-version pack makes the reference EXIT
// here (printFatalError), and a truncated one kills it with an uncaught
// exception; goscape reports the issue and keeps running on the scripts it
// has.
func (s *Server) reloadScripts(serverDir string, whole bool) {
	if s.scriptProvider == nil {
		s.scriptProvider = script.NewProvider(s.log)
	}
	count, err := s.scriptProvider.Load(serverDir)
	if err != nil {
		s.logContent.Error("There was an issue while reloading scripts", "err", err)
		if s.cfg.NodeDebug {
			s.broadcast("There was an issue while reloading scripts.")
		}
		return
	}
	if whole {
		s.logContent.Debug(fmt.Sprintf("Loaded %d scripts", count))
	}
}

// loadIf returns what load reads if want is true, and current if not.
func loadIf[T any](want bool, current T, name string, load func() (T, error)) (T, error) {
	if !want {
		return current, nil
	}
	fresh, err := load()
	if err != nil {
		return current, fmt.Errorf("reload: %s types: %w", name, err)
	}
	return fresh, nil
}
