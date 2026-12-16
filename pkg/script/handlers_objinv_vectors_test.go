package script

import (
	_ "embed"
	"fmt"
	"strconv"
	"strings"
	"testing"

	"github.com/zsrv/goscape/pkg/coordgrid"
	"github.com/zsrv/goscape/pkg/inventory"
	"github.com/zsrv/goscape/pkg/objtype"
)

//go:embed testdata/ts225_objinv_vectors.txt
var objInvVectors string

// TestObjInvHandlers_ReferenceVectors replays, against every obj and inv
// command handler, the calls recorded in testdata/ts225_objinv_vectors.txt:
// the real TS handlers RUN at this pin (bun) over a matrix of inputs, with no
// player, with a player, with protected access, and with both players (the
// file's header explains the notation).
//
// What it pins is ORDER — which of a handler's pops, validators, early
// returns, protected-access test and player read comes first — and the
// MESSAGE of every failure: the error a handler returns has exactly the text
// the TS handler threw. The two files differ at this pin (e1dea19f):
//
//   - ObjOps.ts wraps nothing. Nothing looks at the player until the handler
//     evaluates `state.activePlayer`, whose getter throws on null
//     (ScriptState.ts:214-220), so everything else comes first and a command
//     that never reads the player — or returns before it would — does not
//     need one. goscape's OBJ_ADD and OBJ_FIND asked for the player on entry,
//     and OBJ_PARAM read active_obj before validating its param.
//   - InvOps.ts wraps every command but the four inv-type reads (INV_ALLSTOCK,
//     INV_SIZE, INV_DEBUGNAME, INV_STOCKBASE) in checkedHandler(ActivePlayer,
//     ...), which tests the pointer before the handler runs
//     (ScriptPointer.ts:47-56). goscape's player-first order is therefore
//     right here — but eight of the wrapped commands (INV_TOTAL, INV_GETOBJ,
//     INV_GETNUM, INV_FREESPACE, INV_ITEMSPACE, INV_ITEMSPACE2, INV_TOTALCAT,
//     and INV_DROPSLOT ahead of its validators) did not check on entry.
//
// Compiled scripts cannot reach the no-player rows: the compiler requires
// active_player for these commands.
func TestObjInvHandlers_ReferenceVectors(t *testing.T) {
	const (
		plainInv, protInv, sharedInv = 0, 94, 1
		goodObj, dummyObj, memObj    = 114, 79, 3
		intParam                     = 1
	)
	coord := coordgrid.PackCoord(0, 3200, 3200)
	tok := map[string]int{
		"P": plainInv, "R": protInv, "S": sharedInv, "X": 99999, "N": -1,
		"G": goodObj, "D": dummyObj, "M": memObj, "C": coord, "A": intParam,
	}

	// "# tok P 0 trawler_rewardinv": the debug names the messages quote
	names := map[string]string{}
	for line := range strings.SplitSeq(objInvVectors, "\n") {
		if f := strings.Fields(line); len(f) == 5 && f[0] == "#" && f[1] == "tok" {
			id, err := strconv.Atoi(f[3])
			if err != nil || tok[f[2]] != id {
				t.Fatalf("%q: the test's fixture has %s = %d", line, f[2], tok[f[2]])
			}
			names[f[2]] = f[4]
		}
	}

	newConfigs := func() *mockConfigs {
		mc := &mockConfigs{
			objs:       map[int]*objtype.ObjType{},
			invs:       map[int]*objtype.InvType{},
			params:     map[int]*objtype.ParamType{},
			categories: map[int]*objtype.CategoryType{},
		}
		for id, size := range map[int]int{plainInv: 40, protInv: 14, sharedInv: 40} {
			it := objtype.NewInvType(id)
			it.Size = size
			it.DebugName = names[map[int]string{plainInv: "P", protInv: "R", sharedInv: "S"}[id]]
			mc.invs[id] = it
		}
		mc.invs[plainInv].Protect = false
		mc.invs[protInv].Scope = objtype.InvTypeScopePerm
		mc.invs[sharedInv].Scope = objtype.InvTypeScopeShared
		good := objtype.NewObjType(goodObj)
		good.Stackable, good.DebugName = true, names["G"]
		dummy := objtype.NewObjType(dummyObj)
		dummy.DummyItem, dummy.DebugName = 2, names["D"]
		mem := objtype.NewObjType(memObj)
		mem.Members = true
		mc.objs[goodObj], mc.objs[dummyObj], mc.objs[memObj] = good, dummy, mem
		mc.params[intParam] = objtype.NewParamType(intParam)
		mc.categories[0] = &objtype.CategoryType{}
		return mc
	}

	// left renders an ok outcome: what the handler left on the stacks.
	left := func(s *ScriptState) string {
		var out []string
		for _, v := range s.IntStack[:s.ISP] {
			if v == goodObj {
				out = append(out, "G")
			} else {
				out = append(out, strconv.Itoa(v))
			}
		}
		for range s.SSP {
			out = append(out, "str")
		}
		return "ok[" + strings.Join(out, " ") + "]"
	}

	members := 1
	mode := ""
	ran := 0
	for line := range strings.SplitSeq(objInvVectors, "\n") {
		if m, ok := strings.CutPrefix(line, "# mode "); ok {
			mode, members = m, 1
			continue
		}
		if line == "# world members false" {
			members = 0
			continue
		}
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		f := strings.Split(line, "|")
		if len(f) != 6 {
			t.Fatalf("bad vector %q", line)
		}
		op, ok := ScriptOpcodeMap[f[0]]
		if !ok {
			t.Fatalf("%s: no such opcode", f[0])
		}
		handler := handlers[op]
		if handler == nil {
			t.Fatalf("%s: no handler", f[0])
		}

		s := newTestState(minimalScript(op))
		s.Pointers = 0
		switch mode {
		case "none":
		case "player", "protected", "both", "pair":
			s.Self = &mockPlayer{uidValue: 1, hash64Value: 1}
			s.Pointers |= PtrActivePlayer
			if mode == "protected" || mode == "both" {
				s.Pointers |= PtrProtectedActivePlayer
			}
			if mode == "both" || mode == "pair" {
				s.Self2 = &mockPlayer{uidValue: 2, hash64Value: 2}
				s.Pointers |= PtrActivePlayer2
			}
			if mode == "both" {
				s.Pointers |= PtrProtectedActivePlayer2
			}
		default:
			t.Fatalf("vector %q outside a mode section", line)
		}
		s.Configs = newConfigs()
		self, _ := s.Self.(*mockPlayer)
		self2, _ := s.Self2.(*mockPlayer)
		shared := inventory.New(sharedInv, 40, inventory.StackNormal)
		private := func() map[int]*inventory.Inventory {
			return map[int]*inventory.Inventory{
				plainInv:  inventory.New(plainInv, 40, inventory.StackNormal),
				protInv:   inventory.New(protInv, 14, inventory.StackNormal),
				sharedInv: shared,
			}
		}
		s.Inv = &twoPlayerInvLookup{self: self, self2: self2, selfInvs: private(), self2Invs: private()}
		w := newObjIterTestWorld(nil)
		w.mapMembers = members
		w.tick = 100
		s.World = w
		switch f[2] {
		case "obj":
			s.ActiveObj = &mockActiveObj{objType: goodObj, x: 3200, z: 3200, level: 0, count: 3, reveal: -1}
			s.Pointers |= PtrActiveObj
		case "stale":
			// an obj lies in the zone, OBJ_FINDALLZONE ran on it, and a
			// tick has passed
			w.zoneObjs = []ActiveObj{&mockActiveObj{objType: goodObj, x: 3200, z: 3200, level: 0, count: 3, reveal: -1}}
			s.PushInt(coord)
			if err := handlers[OpObjFindAllZone](s); err != nil {
				t.Fatalf("%q: OBJ_FINDALLZONE: %v", line, err)
			}
			w.tick = 101
		case "badobj":
			for _, id := range []int{plainInv, protInv} {
				s.Inv.Get(s.Self, id).Set(0, &inventory.Item{Id: 99999, Count: 2})
			}
		case "badobj2":
			s.Inv.Get(s.Self2, plainInv).Set(0, &inventory.Item{Id: 99999, Count: 2})
		case "held":
			s.Inv.Get(s.Self, plainInv).Add(goodObj, 3, inventory.AddOpts{Stackable: true})
		}
		if f[1] != "" {
			for a := range strings.SplitSeq(f[1], ",") {
				v, known := tok[a]
				if !known {
					n, err := strconv.Atoi(a)
					if err != nil {
						t.Fatalf("bad argument %q in %q", a, line)
					}
					v = n
				}
				s.PushInt(v)
			}
		}
		// The handler's own pops have happened by the time it returns; an
		// ok[] outcome lists what is left. A failure is compared by its
		// message, character for character.
		var got string
		func() {
			defer func() {
				if r := recover(); r != nil {
					got = fmt.Sprintf("PANIC %v", r)
				}
			}()
			if err := handler(s); err != nil {
				got = "throw " + strconv.Quote(err.Error())
			} else {
				got = left(s)
			}
		}()
		if mode != "none" && strings.HasPrefix(got, "ok[") {
			got = "ok" // what is pushed depends on what the inventories hold
		}
		want := f[3]
		if !strings.HasPrefix(want, "ok") {
			want = "throw " + strconv.Quote(f[4])
		}
		if got != want {
			t.Errorf("mode %s: %s(%s) %s: got %s, want %s (%s, thrown at %s)", mode, f[0], f[1], f[2], got, want, f[3], f[5])
		}
		ran++
	}
	if ran != 5*395+27 {
		t.Errorf("replayed %d vectors, want %d", ran, 5*395+27)
	}
}
