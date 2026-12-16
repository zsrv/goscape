package script

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"
)

//go:embed testdata/ts225_npcops_vectors.txt
var npcOpsVectors string

func vecNpcs(fx *vecFixture, fn func(n *recNpc)) {
	for _, n := range []*recNpc{fx.n1, fx.n2} {
		if n != nil {
			fn(n)
		}
	}
}

// vecNpcDefaults seeds the bound npcs with what a freshly constructed TS Npc
// of the fixture type answers ("#cfg npcdefaults" and its "#cfg npc" line).
func vecNpcDefaults(fx *vecFixture) {
	raws := fx.file.cfg.extra["npcdefaults"]
	if len(raws) == 0 {
		return
	}
	var d struct {
		Levels, BaseLevels     []int
		TargetOp, LastMovement int
	}
	if err := json.Unmarshal(raws[0], &d); err != nil {
		fx.t.Fatal(err)
	}
	typ := fx.file.cfg.npcs[fx.file.toks["FIXNPC"]]
	vecNpcs(fx, func(n *recNpc) {
		for i, v := range d.Levels {
			n.levels[i] = v
		}
		for i, v := range d.BaseLevels {
			n.baseLevels[i] = v
		}
		n.targetOpField, n.lastMovement = d.TargetOp, d.LastMovement
		n.category, n.respawnrate = typ.Category, int(typ.RespawnRate)
		n.levelWraps = true
		n.targetWithinMaxRangeValue = true // no target: nothing is out of range
	})
}

// vecEntityWorldPrep is the `world` prep of the npc and loc files: every
// bound entity takes its place in the lists and zones the lookups read.
// The zone lists are in the order TS walks them for scripts — newest first.
func vecEntityWorldPrep(fx *vecFixture, _ string) {
	for _, p := range []*recPlayer{fx.p2, fx.p1} {
		if p != nil {
			key := zoneKey{vecLevel, p.x >> 3 << 3, p.z >> 3 << 3}
			fx.plrs.byZone[key] = append(fx.plrs.byZone[key], p)
			fx.world.playersByUID[p.hash64Value] = p
		}
	}
	fx.npcs.byUID = map[int]ActiveNpc{}
	fx.npcs.byZone = map[uint64][]ActiveNpc{}
	for _, n := range []*recNpc{fx.n2, fx.n1} {
		if n != nil {
			fx.world.npcsBySlot[n.nid] = n
			fx.npcs.byUID[n.uid] = n
			key := mockZoneKey(vecLevel, n.x>>3<<3, n.z>>3<<3)
			fx.npcs.byZone[key] = append(fx.npcs.byZone[key], n)
		}
	}
	// the closest npc of a type / category within dist of (x, z): only the
	// first npc can be it in these fixtures
	fx.npcs.findFn = func(level, x, z, dist, typeID, cat int) ActiveNpc {
		n := fx.n1
		if n == nil || level != n.level || absMax(n.x-x, n.z-z) > dist {
			return nil
		}
		if typeID != -1 && n.typeID != typeID || cat != -1 && n.category != cat {
			return nil
		}
		return n
	}
	var locs []ActiveLoc
	for _, l := range []*recLoc{fx.l2, fx.l1} {
		if l != nil {
			locs = append(locs, l)
		}
	}
	fx.locops.zoneFn = func(level, x, z int, _ bool) []ActiveLoc {
		var out []ActiveLoc
		for _, l := range locs {
			if lx, lz, ll := l.Coords(); ll == level && lx>>3 == x>>3 && lz>>3 == z>>3 {
				out = append(out, l)
			}
		}
		return out
	}
}

func vecEntityPreps(t *testing.T) map[string]func(*vecFixture, string) {
	atoi := func(s string) int {
		n, err := strconv.Atoi(s)
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	preps := vecCommonPreps(t)
	preps["world"] = vecEntityWorldPrep
	preps["lastmove"] = func(fx *vecFixture, arg string) { vecNpcs(fx, func(n *recNpc) { n.lastMovement = atoi(arg) }) }
	preps["npctype"] = func(fx *vecFixture, arg string) { vecNpcs(fx, func(n *recNpc) { n.typeID = fx.file.toks[arg] }) }
	preps["mode"] = func(fx *vecFixture, arg string) { vecNpcs(fx, func(n *recNpc) { n.targetOpField = atoi(arg) }) }
	preps["hero"] = func(fx *vecFixture, _ string) { vecNpcs(fx, func(n *recNpc) { n.topContributor = 1 }) }
	preps["heronobody"] = func(fx *vecFixture, _ string) { vecNpcs(fx, func(n *recNpc) { n.topContributor = 77 }) }
	// The "waypoint" prep only matters to NPC_DESTINATION, which this pin does
	// not have; the rows of other commands that carry it need nothing set.
	preps["waypoint"] = func(*vecFixture, string) {}
	preps["stats"] = func(fx *vecFixture, arg string) {
		base, cur, _ := strings.Cut(arg, ":")
		vecNpcs(fx, func(n *recNpc) {
			for i := range 6 {
				n.baseLevels[i], n.levels[i] = atoi(base), atoi(cur)
			}
		})
	}
	return preps
}

// vecEntityTranslate says what the TS handler does where goscape's npc and
// loc interfaces take one call for it (see vecPlayerTranslate).
var vecEntityTranslate = map[string]func(*vecFixture, vecCall) []string{
	// npc.delayed = true; npc.delayedUntil = World.currentTick + 1 + n
	"N.SetDelayed": func(fx *vecFixture, c vecCall) []string {
		return []string{c.recv + " delayed=true", fmt.Sprintf("%s delayedUntil=%d", c.recv, fx.world.tick+1+c.args[0].(int))}
	},
	// npc.changeType(type, duration, false)
	"N.ChangeTypeKeepAll": func(_ *vecFixture, c vecCall) []string {
		return []string{fmt.Sprintf("%s changeType(%d,%d,false)", c.recv, c.args[0], c.args[1])}
	},
	// npc.setInteraction(Interaction.SCRIPT, target, mode)
	"N.SetInteractionScript": func(fx *vecFixture, c vecCall) []string {
		return []string{fmt.Sprintf("%s setInteraction(0,%s,%d)", c.recv, fx.rec.render(c.args[0]), c.args[1])}
	},
	// World.addNpc(new Npc(level, x, z, ..., type, ...), duration)
	// — unless the world has no id left for the npc: then World.getNextNid()
	// throws while the Npc is being constructed and addNpc is never called.
	"W.AddNpcAt": func(fx *vecFixture, c vecCall) []string {
		if slices.Contains(fx.row.prep, "npcsfull") {
			return nil
		}
		return []string{fmt.Sprintf("W addNpc(Npc(%d,%d,%d,%d),%d)", c.args[3], c.args[1], c.args[2], c.args[0], c.args[4])}
	},
	// World.addLoc(new Loc(level, x, z, ..., type, shape, angle), duration)
	"W.AddLoc": func(_ *vecFixture, c vecCall) []string {
		return []string{fmt.Sprintf("W addLoc(Loc(%d,%d,%d,%d,%d,%d),%d)", c.args[3], c.args[1], c.args[2], c.args[0], c.args[4], c.args[5], c.args[6])}
	},
}

func vecEntitySetup(fx *vecFixture) {
	vecRegisterScripts(fx)
	vecUseFlags(fx, vecEmptyFlags())
	vecPlayerDefaults(fx)
	vecNpcDefaults(fx)
	// a new npc / loc is what the generator renders a new one as
	fx.world.addNpcAtFn = func(level, x, z, typeID, _ int) (ActiveNpc, error) {
		return &mockNpc{typeID: typeID, x: x, z: z, level: level}, nil
	}
	fx.locops.addFn = func(level, x, z, typ, shape, angle int) ActiveLoc {
		return &mockActiveLoc{locType: typ, x: x, z: z, level: level, shape: shape, angle: angle}
	}
}

// DELIBERATE DIFFERENCE (partial-before-throw, 4 rows): NPC_DELAY assigns
// `npc.delayed = true` before the validator of its argument throws on -1, so
// in TS the aborted script leaves the flag set; goscape makes the request in
// one call after validating. (P_DELAY is the same; see the player file.)
//
// DELIBERATE DIFFERENCE (M14 queue-range, 12 rows): TS's QueueValid is
// ScriptInputRangeValidator(0, 19, 'AIQueue') (ScriptValidators.ts:114), so
// npc_queue(0, ..) passes and enqueues trigger AI_QUEUE1 - 1, and
// npc_queue(20, ..) / npc_walktrigger(20, ..) throw, leaving ai_queue20
// unreachable. goscape accepts 1..20 — the recorded PORTING-EXCEPTION M14
// ("Do NOT regress to [0,19]", checkQueue). No content uses 0 or 20.
func TestNpcOps_ReferenceVectors(t *testing.T) {
	preps := vecEntityPreps(t)
	preps["zoned"] = func(fx *vecFixture, _ string) { vecRun(fx, OpNpcFindAllZone, 0, vecX<<14|vecZ) }
	preps["findnext"] = func(fx *vecFixture, _ string) { vecRun(fx, OpNpcFindNext, 0) }
	preps["foundall"] = func(fx *vecFixture, _ string) { vecRun(fx, OpNpcFindAllAny, 0, vecX<<14|vecZ, 5, 0) }
	preps["huntedall"] = func(fx *vecFixture, _ string) { vecRun(fx, OpNpcHuntAll, 0, vecX<<14|vecZ, 5, 0) }
	// every npc id is taken: the world has no id for NPC_ADD's npc
	preps["npcsfull"] = func(fx *vecFixture, _ string) {
		fx.world.addNpcAtFn = func(int, int, int, int, int) (ActiveNpc, error) { return nil, ErrNoNpcSpace }
	}
	replayVectors(t, npcOpsVectors, &vecOptions{
		rows:      5401,
		preps:     preps,
		translate: vecEntityTranslate,
		setup:     vecEntitySetup,
		deviation: func(fx *vecFixture, got, want string) string {
			if fx.row.op == "NPC_DELAY" && strings.HasPrefix(got, "throw ") && strings.HasPrefix(want, "throw ") {
				return "partial-before-throw"
			}
			if q := fx.row.ints; (fx.row.op == "NPC_QUEUE" && (q[0] == 0 || q[0] == 20)) || (fx.row.op == "NPC_WALKTRIGGER" && q[0] == 20) {
				return "M14 queue-range"
			}
			return ""
		},
		want: map[string]int{"partial-before-throw": 4, "M14 queue-range": 12},
	})
}
