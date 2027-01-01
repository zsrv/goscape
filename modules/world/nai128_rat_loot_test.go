package world

import (
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	util "github.com/goscape/goscape-services/pkg/util/jstring"
	"github.com/zsrv/goscape/pkg/gamemap"
	"github.com/zsrv/goscape/pkg/objtype"
	"github.com/zsrv/goscape/pkg/script"
	"github.com/zsrv/goscape/pkg/zone"
)

// nai128CacheFixture loads the real data/pack cache + scriptProvider into a
// test Server. Mirrors the loader sequence in modules/world/server.go:175-260
// trimmed to what NAI-128 Stage 1 needs (locTypes, params, objTypes, npcTypes,
// varpTypes, scriptProvider, gamemap). Returns (server, skipReason); if
// skipReason != "" the test should t.Skipf to keep CI-portable.
func nai128CacheFixture(t *testing.T) (*Server, string) {
	t.Helper()
	cacheDir := ref245CacheDir(t)
	for _, p := range []string{
		filepath.Join(cacheDir, "server", "script.dat"),
		filepath.Join(cacheDir, "server", "npc.dat"),
		filepath.Join(cacheDir, "server", "obj.dat"),
	} {
		if _, err := os.Stat(p); err != nil {
			return nil, p + " unavailable: " + err.Error()
		}
	}

	s := newTestServer(t)

	// NAI-128 Stage 3: enable NodeDebug so gateway probes fire during
	// the cascade. capturingHandler in CascadeDispatchTrace reads them
	// back as binding regression gates.
	s.cfg.NodeDebug = true

	// Locs + gamemap (death-side of cascade routes obj_add through zoneMap;
	// gamemap is required for s.zoneMap.Get to anchor on the rat coord).
	locTypes, err := objtype.LoadLocTypes(cacheDir)
	if err != nil {
		t.Fatalf("LoadLocTypes: %v", err)
	}
	s.locTypes = locTypes
	gm := gamemap.New(discardLogger())
	gm.SetLocTypes(locTypes)
	if err := gm.Init(cacheDir); err != nil {
		t.Fatalf("gamemap.Init: %v", err)
	}
	s.gamemap = gm

	// ObjTypes + params for raw_rat_meat resolution and npc_param(death_drop).
	params, err := objtype.LoadParams(cacheDir)
	if err != nil {
		t.Fatalf("LoadParams: %v", err)
	}
	objTypes, err := objtype.LoadObjTypes(cacheDir, params, true)
	if err != nil {
		t.Fatalf("LoadObjTypes: %v", err)
	}
	s.paramTypes = params
	s.objTypes = objTypes

	// NpcTypes — defines newbiegiantrat with its death_drop param.
	npcTypes, err := objtype.LoadNPCTypes(cacheDir)
	if err != nil {
		t.Fatalf("LoadNPCTypes: %v", err)
	}
	s.npcTypes = npcTypes

	// VarpTypes — for any varp reads inside the cascade.
	varpTypes, err := objtype.LoadVarpTypes(cacheDir)
	if err != nil {
		t.Fatalf("LoadVarpTypes: %v", err)
	}
	s.varpTypes = varpTypes

	// VarsTypes / VarnTypes — required to size s.vars and s.varsStrings
	// (mirrors NewServer at server.go:225-237). worldVarsView.VarsInt /
	// SetVarsInt key into these slices; with empty slices any cascade-side
	// varp read returns 0 silently rather than panicking on a nil-server
	// short-circuit.
	varsTypes, err := objtype.LoadVarsTypes(cacheDir)
	if err != nil {
		t.Fatalf("LoadVarsTypes: %v", err)
	}
	s.varsTypes = varsTypes
	varnTypes, err := objtype.LoadVarnTypes(cacheDir)
	if err != nil {
		t.Fatalf("LoadVarnTypes: %v", err)
	}
	s.varnTypes = varnTypes
	s.vars = make([]int32, len(varsTypes.Configs))
	s.varsStrings = make([]string, len(varsTypes.Configs))

	// Script-side adapter views — wire after cache types are set so the
	// inner-server pointer references a fixture in its final shape. Mirrors
	// NewServer at server.go:238, 250-252. Without these, ScriptState.World
	// is worldVarsView{s: nil} and LookupPlayerByUID short-circuits to nil
	// at server_varp.go:178-180 — silently breaks NPC_FINDHERO even though
	// s.players is populated.
	s.worldVars = worldVarsView{s: s}
	s.configsView = serverConfigsView{s: s}
	s.invLookup = invLookupView{s: s}
	s.npcLookup = serverNpcLookup{s: s}

	// Real script provider — replaces the stub from newTestServer.
	provider := script.NewProvider()
	if _, err := provider.Load(filepath.Join(cacheDir, "server")); err != nil {
		t.Fatalf("provider.Load: %v", err)
	}
	s.scriptProvider = provider

	// zonesTracking — production NewServer initializes this at server.go:169
	// but newTestServer doesn't. Required for the cascade's obj_add → zone
	// AddObj → TrackZone chain (server.go:780).
	if s.zonesTracking == nil {
		s.zonesTracking = map[*zone.Zone]struct{}{}
	}

	return s, ""
}

// TestNAI128_RatLootCascade is the Stage-1 binding probe for NAI-128.
// See docs/superpowers/specs/2026-05-08-nai-128-rat-loot-cascade-investigation-design.md.
func TestNAI128_RatLootCascade(t *testing.T) {
	// rev-274 T21: this test executes script bytecode from the rev-274
	// reference cache (ref245CacheDir → Server245.2-ref) through the VM. The
	// cache is packed with the rev-274 opcode numbering, so its script.dat
	// bytecode matches the rev-274 dispatch table. (The deferral at T6 was
	// for the now-resolved 254-cache-vs-274-enum mismatch: the rev-274
	// ScriptOpcode enum inserts 4 ops mid-enum — MAP_LOC, MINIMAP_TOGGLE,
	// SET_SKILL_LEVEL, NPC_DESTINATION — shifting every implicitly-numbered
	// opcode after each insertion point, so 254-compiled bytecode was being
	// reinterpreted by the 274 dispatch table. Repinning to the 274 cache
	// closes the gap; mirrors the rev-254 A17 cache-convergence precedent.)
	s, skip := nai128CacheFixture(t)
	if skip != "" {
		t.Skipf("cache unavailable: %s", skip)
	}
	t.Run("FixtureLoaded", func(t *testing.T) {
		if s.scriptProvider == nil {
			t.Fatal("scriptProvider nil after fixture load")
		}
		if s.npcTypes == nil || len(s.npcTypes.Configs) == 0 {
			t.Fatal("npcTypes empty after fixture load")
		}
		if s.objTypes == nil || len(s.objTypes.Configs) == 0 {
			t.Fatal("objTypes empty after fixture load")
		}
	})

	// Resolve newbiegiantrat type and spawn a rat at a benign coord.
	ratTypeID, ok := s.npcTypes.ConfigNames["newbiegiantrat"]
	if !ok {
		t.Fatalf("npc type 'newbiegiantrat' not in ConfigNames; check NPC_FINDHERO predecessor work")
	}
	ratType := s.npcTypes.Configs[ratTypeID]
	rat := NewNpc(1, ratTypeID, 3094, 3106, 0, ratType)
	rat.server = s

	// Spawn a player adjacent to the rat. It needs a name: the rat's hero
	// points are kept by hash64, the base-37 username (NpcOps.ts:494
	// @1d25566c), and a nameless player's 0 is not a usable key.
	p, _ := newTestPlayer(t)
	p.client.server = s
	p.x, p.z, p.level = 3094, 3107, 0
	p.username = "ratkiller"
	p.username37 = util.ToBase37(p.username)

	t.Run("BaselineState", func(t *testing.T) {
		if rat.uid == 0 {
			t.Errorf("rat.uid = 0; want non-zero (typeId<<16 | nid)")
		}
		if p.UID() == 0 {
			t.Errorf("player.UID() = 0; want non-zero")
		}
		hp := rat.levels[objtype.NpcStatHitpoints]
		if hp <= 0 {
			t.Errorf("rat HP = %d; want > 0 (seeded from typ.Stats[NpcStatHitpoints])", hp)
		}
		t.Logf("rat: uid=%d typeId=%d HP=%d coord=(%d,%d,%d)",
			rat.uid, rat.typeId, hp, rat.x, rat.z, rat.level)
		t.Logf("player: uid=%d coord=(%d,%d,%d)", p.UID(), p.x, p.z, p.level)
	})

	// Register the player with the server before crediting heroPoints.
	// addPlayer assigns p.slot, p.uid=composeUID(username37, slot), and
	// adds to s.players with active=true. Required so
	// downstream NPC_FINDHERO -> LookupPlayerByHash64 resolves the
	// player at T5 (controller pre-flight: tut_giant_rat.rs2:6 gates
	// obj_add behind npc_findhero=^true).
	if err := s.addPlayer(p); err != nil {
		t.Fatalf("addPlayer: %v", err)
	}

	// Install recording logger before the initial enqueue so the G3 gateway
	// captures both the test-side TriggerAiQueue2 enqueue and the
	// cascade-side TriggerAiQueue3 enqueue. Replaces the production
	// discardLogger with a capturingHandler for the duration of this test.
	//
	// The component loggers are derived from the base logger once
	// (initChildLoggers), so replacing s.log alone leaves s.logScript on the
	// old one. The G4 queuefire probe and the "npc script execute error"
	// warning are both written to s.logScript - they moved there in the
	// logging sweep (95fe57c0) and this test was not re-pointed, so from then
	// on it could see neither.
	rec := &capturingHandler{}
	s.log = slog.New(rec)
	s.initChildLoggers(slog.New(rec))

	// Simulate the state player_melee_attack would leave: rat ledger
	// credited with the player's hash64 (TS `npc.heroPoints.addHero(
	// state.activePlayer.hash64, ...)`, NpcOps.ts:494), and ai_queue2
	// enqueued with the damage value. Per spec §4 plan-vs-spec divergence
	// note, this bypasses the RNG-bound hit-roll branch.
	const damage = 5
	rat.heroPoints.AddHero(p.Hash64(), damage)
	rat.EnqueueScriptForTrigger(script.TriggerAiQueue2, 0, damage)

	// Force rat HP to 1 so the next damage application kills (one-shot
	// simplifies cascade tracing).
	rat.levels[objtype.NpcStatHitpoints] = 1

	t.Run("Preconditions", func(t *testing.T) {
		top := rat.heroPoints.TopContributor()
		if top != p.Hash64() {
			t.Errorf("rat.heroPoints.TopContributor() = %d; want %d (player.Hash64)", top, p.Hash64())
		}
		if len(rat.queue) != 1 {
			t.Fatalf("rat.queue len = %d; want 1 (ai_queue2 enqueued)", len(rat.queue))
		}
		req := rat.queue[0]
		if req.Trigger != script.TriggerAiQueue2 {
			t.Errorf("rat.queue[0].Trigger = %v; want TriggerAiQueue2 (%d)", req.Trigger, script.TriggerAiQueue2)
		}
		if req.LastInt != damage {
			t.Errorf("rat.queue[0].LastInt = %d; want %d", req.LastInt, damage)
		}
		if req.Delay != 0 {
			t.Errorf("rat.queue[0].Delay = %d; want 0", req.Delay)
		}
		if hp := rat.levels[objtype.NpcStatHitpoints]; hp != 1 {
			t.Errorf("rat HP after force-set = %d; want 1", hp)
		}
		t.Logf("registered player: uid=%d slot=%d", p.UID(), p.Slot())
	})

	t.Run("AiQueueCascade", func(t *testing.T) {
		// The cascade takes two npc turns, as it does in TS.
		//
		// Turn 1: ai_queue2 fires and runs ~npc_default_damage, which
		// takes the rat to 0 hp and does npc_queue(3, 0, 0). That request
		// is NOT run in the same pass: TS Npc.processQueue walks
		// `this.queue.all()` (Npc.ts:561-582 @1d25566c), and LinkList.all
		// has already taken its cursor past the entry it is yielding
		// (LinkList.ts:46-54, 97-111) - past the only entry, that is the
		// end of the list, and a request added behind it is not seen.
		//
		// Checked by running the TS: Linkable, LinkList, NpcQueueRequest and
		// Npc.enqueueScript / processQueue lifted verbatim, with a queue
		// holding ai_queue2 alone, gave
		//
		//	turn 1: fired [ai_queue2], pending [q3(delay=0)]
		//	turn 2: fired [ai_queue3], pending []
		//
		// (With another request queued behind ai_queue2 the same run fires
		// all three in turn 1 - the "speedup quirk".) This sub-test used to
		// expect both in one processNpcQueue call, which is what goscape did
		// until its queues got the cursor semantics (7d6eed3c).
		s.processNpcQueue(rat)

		// Cascade link 1: NPC_DAMAGE (called inside ~npc_default_damage)
		// must have decremented HP to 0.
		if hp := rat.levels[objtype.NpcStatHitpoints]; hp != 0 {
			t.Errorf("rat HP after one processNpcQueue = %d; want 0 (binding candidate B/C: NPC_DAMAGE handler bug or [ai_queue2,_] not dispatching)", hp)
		}
		// Cascade link 2: ai_queue3 is queued, with the delay it was given,
		// and has not run.
		if len(rat.queue) != 1 || rat.queue[0].Trigger != script.TriggerAiQueue3 || rat.queue[0].Delay != 0 {
			t.Errorf("rat.queue after turn 1: want exactly [ai_queue3 delay=0]")
			for i, req := range rat.queue {
				t.Logf("  rat.queue[%d]: Trigger=%v Delay=%d LastInt=%d", i, req.Trigger, req.Delay, req.LastInt)
			}
		}
		if rat.activeScript != nil {
			t.Errorf("turn 1 left a suspended script (%q): ai_queue3 must not have started", rat.activeScript.Script.Name)
		}

		// Turn 2: ai_queue3 fires. It gosubs into [proc,npc_death], which
		// suspends (NPC_ARRIVEDELAY, then NPC_DELAY) with delayedUntil set
		// on the NPC; n.turn() resumes it when currentTick>=delayedUntil.
		s.currentTick++
		rat.turn(s)
		if len(rat.queue) != 0 {
			t.Errorf("rat.queue len after turn 2 = %d; want 0 (ai_queue3 fires on the turn after it was queued)", len(rat.queue))
			for i, req := range rat.queue {
				t.Logf("  rat.queue[%d]: Trigger=%v Delay=%d LastInt=%d", i, req.Trigger, req.Delay, req.LastInt)
			}
		}

		// Drive the suspended death script to completion. Without this the
		// cascade halts at NPC_ARRIVEDELAY before reaching NPC_FINDHERO and
		// the obj_add in ai_queue3. Bound: 16 ticks (worst-case 2 suspends ×
		// ~8 ticks each).
		for tick := 0; tick < 16 && rat.activeScript != nil; tick++ {
			s.currentTick++
			rat.turn(s)
		}
		if rat.activeScript != nil {
			t.Errorf("cascade did not complete within 16 ticks; activeScript still suspended at PC=%d Script=%q",
				rat.activeScript.PC, rat.activeScript.Script.Name)
		}
	})

	t.Run("CascadeDispatchTrace", func(t *testing.T) {
		// Static probe: is the rat-specific ai_queue3 script even
		// resolvable via the trigger lookup? processNpcQueue silently
		// `continue`s on nil at npc_script.go:518 — no log, no error.
		// nil → E0 bound (provider lookup gap).
		sf := s.scriptProvider.GetByTrigger(script.TriggerAiQueue3, ratTypeID, ratType.Category)
		if sf == nil {
			t.Errorf("scriptProvider.GetByTrigger(TriggerAiQueue3, %d, %d) = nil; binding candidate E0: provider lookup miss for [ai_queue3,newbiegiantrat]",
				ratTypeID, ratType.Category)
		} else {
			t.Logf("ai_queue3 script resolved: %q", sf.Name)
		}

		// Recorder readout: any warn-level "npc script execute error"
		// frames identify a script.Execute error during cascade. The err
		// attr names the failing opcode.
		records := rec.snapshot()
		var execErrors []slog.Record
		for _, r := range records {
			if r.Level == slog.LevelWarn && r.Message == "npc script execute error" {
				execErrors = append(execErrors, r)
			}
		}
		if len(execErrors) > 0 {
			for i, r := range execErrors {
				var scriptName, errStr string
				r.Attrs(func(a slog.Attr) bool {
					switch a.Key {
					case "script":
						scriptName = a.Value.String()
					case "err":
						errStr = a.Value.String()
					}
					return true
				})
				t.Errorf("warn[%d] script=%q err=%q; binding candidate E2b: cascade script errored",
					i, scriptName, errStr)
			}
		}

		// G1 — Npc.Damage gateway. ai_queue2 → ~npc_default_damage runs
		// NPC_DAMAGE during the cascade; assert at least one nai128.npc.damage
		// record fires for the rat.
		var damageRecs []slog.Record
		for _, r := range records {
			if r.Message == "nai128.npc.damage" {
				damageRecs = append(damageRecs, r)
			}
		}
		if len(damageRecs) == 0 {
			t.Errorf("G1: expected at least one %q record during cascade; got 0", "nai128.npc.damage")
		}

		// G3 — Npc.EnqueueScriptForTrigger gateway. The test pre-enqueues
		// TriggerAiQueue2 manually; the cascade re-enters via NPC_QUEUE
		// inside ~npc_default_damage which enqueues TriggerAiQueue3.
		// Assert both fire (one per enqueue).
		var enqueueRecs []slog.Record
		var sawAiQueue2, sawAiQueue3 bool
		for _, r := range records {
			if r.Message == "nai128.npc.enqueue" {
				enqueueRecs = append(enqueueRecs, r)
				r.Attrs(func(a slog.Attr) bool {
					if a.Key == "trigger" {
						switch int(a.Value.Int64()) {
						case int(script.TriggerAiQueue2):
							sawAiQueue2 = true
						case int(script.TriggerAiQueue3):
							sawAiQueue3 = true
						}
					}
					return true
				})
			}
		}
		if !sawAiQueue2 {
			t.Errorf("G3: expected at least one %q record with trigger=TriggerAiQueue2 (%d); got %d enqueue records",
				"nai128.npc.enqueue", script.TriggerAiQueue2, len(enqueueRecs))
		}
		if !sawAiQueue3 {
			t.Errorf("G3: expected at least one %q record with trigger=TriggerAiQueue3 (%d); got %d enqueue records",
				"nai128.npc.enqueue", script.TriggerAiQueue3, len(enqueueRecs))
		}

		// G4 — processNpcQueue per-fire gateway. Both ai_queue2 and
		// ai_queue3 fire during the cascade (on consecutive turns; see
		// AiQueueCascade). Assert one queuefire record each by sf.Name
		// shape (rat-specific scripts).
		var queueFireRecs []slog.Record
		var sawAi2Fire, sawAi3Fire bool
		for _, r := range records {
			if r.Message == "nai128.npc.queuefire" {
				queueFireRecs = append(queueFireRecs, r)
				r.Attrs(func(a slog.Attr) bool {
					if a.Key == "sf" {
						name := a.Value.String()
						if name == "[ai_queue2,_]" || name == "[ai_queue2,newbiegiantrat]" {
							sawAi2Fire = true
						}
						if name == "[ai_queue3,_]" || name == "[ai_queue3,newbiegiantrat]" {
							sawAi3Fire = true
						}
					}
					return true
				})
			}
		}
		if !sawAi2Fire {
			t.Errorf("G4: expected one %q record for ai_queue2 (specific or generic); got %d queuefire records",
				"nai128.npc.queuefire", len(queueFireRecs))
		}
		if !sawAi3Fire {
			t.Errorf("G4: expected one %q record for ai_queue3 (specific or generic); got %d queuefire records",
				"nai128.npc.queuefire", len(queueFireRecs))
		}

		// G5 — handleNpcFindHero exit gateway. ai_queue3's npc_findhero
		// call should fire one record with pushed=1 (heroPoints credited
		// via test setup; player lookup resolves post-Phase-A).
		var findHeroRecs []slog.Record
		for _, r := range records {
			if r.Message == "nai128.npc.findhero" {
				findHeroRecs = append(findHeroRecs, r)
			}
		}
		if len(findHeroRecs) == 0 {
			t.Errorf("G5: expected at least one %q record during cascade; got 0", "nai128.npc.findhero")
		} else {
			var pushed int64 = -1
			findHeroRecs[0].Attrs(func(a slog.Attr) bool {
				if a.Key == "pushed" {
					pushed = a.Value.Int64()
				}
				return true
			})
			if pushed != 1 {
				t.Errorf("G5: first record pushed=%d; want 1 (test setup credits heroPoints by hash64; NPC_FINDHERO resolves it with LookupPlayerByHash64)", pushed)
			}
		}

		// G6 — worldVarsView.AddObj gateway. 274 content: ai_queue3 has a
		// single obj_add (death_drop) — the 245.2-era raw_rat_meat add was
		// removed upstream (tut_giant_rat.rs2:4-7 in Server245.2-ref).
		var addObjRecs []slog.Record
		for _, r := range records {
			if r.Message == "nai128.obj.add" {
				addObjRecs = append(addObjRecs, r)
			}
		}
		if len(addObjRecs) < 1 {
			t.Errorf("G6: expected at least 1 %q record during cascade (death_drop); got %d",
				"nai128.obj.add", len(addObjRecs))
		}

		// Diagnostic dump of all captured log frames — useful when the
		// binding is none of E0/E2a/E2b (e.g. an unexpected error path).
		if t.Failed() || testing.Verbose() {
			for i, r := range records {
				t.Logf("log[%d] level=%v msg=%q", i, r.Level, r.Message)
			}
		}

		// T6's two positive contracts (sf!=nil; execErrors empty) are
		// permanent regression gates: they catch (a) provider lookup
		// gaps for [ai_queue3,newbiegiantrat] and (b) any handler-level
		// error inside the cascade. The original E2a hypothesis (silent
		// NPC_FINDHERO=0) was a misdiagnosis — the actual root cause was
		// fixture-side: AiQueueCascade was a single processNpcQueue call
		// but [proc,npc_death] (gosub'd from ai_queue3) contains
		// NPC_ARRIVEDELAY + NPC_DELAY, so the cascade requires multi-tick
		// resumption via Npc.turn(). The fix is the tick-driver loop in
		// AiQueueCascade above.
	})

	t.Run("GroundObjs", func(t *testing.T) {
		// 274 content (Server245.2-ref): the [ai_queue3,newbiegiantrat]
		// script drops ONLY obj_add(npc_coord, npc_param(death_drop), ...)
		// — the 245.2-era second obj_add(npc_coord, raw_rat_meat, ...) was
		// removed upstream (tut_giant_rat.rs2:4-7). Expectation re-pinned
		// from 2 ground objs to 1 when the cache fixture moved to the
		// rev-254 reference cache (addendum Task A1); carried to the rev-274
		// reference cache at Task T21 (unchanged — 274 content matches).

		// Resolve the death_drop param ID, then read it off the rat type.
		// Pre-flight: NpcType.Params is map[uint32]any (paramtype.go:10);
		// no ParamInt method exists. Match handlers_inv.go:247 access shape.
		dropParamID, ok := s.paramTypes.ConfigNames["death_drop"]
		if !ok {
			t.Fatalf("param type 'death_drop' not in ConfigNames; binding candidate: ParamType cache gap")
		}
		v, ok := ratType.Params[uint32(dropParamID)]
		if !ok {
			t.Fatalf("ratType.Params[death_drop] missing; binding candidate D: npc_param(death_drop) returns null")
		}
		// Pre-flight stated "int" but actual cache decoder stores uint32
		// (npc_hunt.go:290 production pattern: v.(uint32) + int32 sign-extend).
		dropObjIDu, ok := v.(uint32)
		if !ok {
			t.Fatalf("ratType.Params[death_drop] = %v (type %T); want uint32", v, v)
		}
		dropObjID := int(int32(dropObjIDu))
		if dropObjID < 0 {
			t.Fatalf("ratType.Params[death_drop] = %d; want a valid obj ID (binding candidate D: npc_param(death_drop) returns -1)", dropObjID)
		}

		// Read the zone at the rat's coord.
		z := s.zoneMap.Get(rat.level, rat.x, rat.z)
		if z == nil {
			t.Fatal("zoneMap.Get returned nil for rat coord")
		}

		// Assert exactly the single obj_add from [ai_queue3,newbiegiantrat]:
		// obj_add(npc_coord, npc_param(death_drop), 1, ^lootdrop_duration)
		// Filter by rat coord (the zone may contain other test obj state).
		var atRat []int
		for _, o := range z.Objs {
			if o.X == rat.x && o.Z == rat.z && o.Level == rat.level {
				atRat = append(atRat, o.Type)
			}
		}
		if len(atRat) != 1 {
			t.Errorf("ground obj count at rat coord = %d; want 1 (binding candidate E: OBJ_ADD not registering OR npc_findhero=false skipping the if-block)", len(atRat))
			t.Logf("  observed types at rat coord: %v", atRat)
			t.Logf("  zone.Objs full: %d entries", len(z.Objs))
			for i, o := range z.Objs {
				t.Logf("    [%d] type=%d count=%d at (%d,%d,%d) lifecycle=%v",
					i, o.Type, o.Count, o.X, o.Z, o.Level, o.Lifecycle)
			}
			return
		}

		// The death_drop obj pins both npc_findhero=true (the obj_add sits
		// inside the if-block) and OBJ_ADD registration. The 245.2-era
		// raw_rat_meat specific-match probe is gone with the content change;
		// specific-trigger dispatch stays pinned by the G4 queuefire records
		// in CascadeDispatchTrace.
		hasDrop := false
		for _, typ := range atRat {
			if typ == dropObjID {
				hasDrop = true
			}
		}
		if !hasDrop {
			t.Errorf("death_drop (id=%d) not among ground objs at rat coord; binding candidate D: npc_param(death_drop) returned a value but obj_add for it did not register", dropObjID)
		}
		t.Logf("ground objs at rat coord: %v (expected death_drop=%d)", atRat, dropObjID)
	})
}

// TestNAI128_G2_AddHeroPointsGateway pins the G2 gateway probe at
// (*Npc).AddHeroPoints. NAI-128 Stage 3.
func TestNAI128_G2_AddHeroPointsGateway(t *testing.T) {
	s := newTestServer(t)
	s.cfg.NodeDebug = true
	rec := &capturingHandler{}
	s.log = slog.New(rec)

	npcType := &objtype.NpcType{}
	n := NewNpc(1, 100, 0, 0, 0, npcType)
	n.server = s

	n.AddHeroPoints(123, 5)

	records := rec.snapshot()
	var found *slog.Record
	for i := range records {
		if records[i].Message == "nai128.heropoints.add" {
			found = &records[i]
			break
		}
	}
	if found == nil {
		t.Fatalf("G2: expected one %q record; got %d total records", "nai128.heropoints.add", len(records))
	}
	var npcUID, playerUID, amount int64
	found.Attrs(func(a slog.Attr) bool {
		switch a.Key {
		case "npc":
			npcUID = a.Value.Int64()
		case "playerUID":
			playerUID = a.Value.Int64()
		case "amount":
			amount = a.Value.Int64()
		}
		return true
	})
	if npcUID != int64(n.uid) {
		t.Errorf("G2 npc attr = %d; want %d", npcUID, n.uid)
	}
	if playerUID != 123 {
		t.Errorf("G2 playerUID attr = %d; want 123", playerUID)
	}
	if amount != 5 {
		t.Errorf("G2 amount attr = %d; want 5", amount)
	}
}
