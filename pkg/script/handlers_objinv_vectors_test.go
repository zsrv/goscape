package script

import (
	_ "embed"
	"errors"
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
// returns, protected-access test and player read comes first. The two files
// differ at this pin (e1dea19f):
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
			it.DebugName = "inv" + strconv.Itoa(id)
			mc.invs[id] = it
		}
		mc.invs[plainInv].Protect = false
		mc.invs[sharedInv].Scope = objtype.InvTypeScopeShared
		good := objtype.NewObjType(goodObj)
		good.Stackable, good.DebugName = true, "good"
		dummy := objtype.NewObjType(dummyObj)
		dummy.DummyItem = 2
		mem := objtype.NewObjType(memObj)
		mem.Members = true
		mc.objs[goodObj], mc.objs[dummyObj], mc.objs[memObj] = good, dummy, mem
		mc.params[intParam] = objtype.NewParamType(intParam)
		mc.categories[0] = &objtype.CategoryType{}
		return mc
	}

	classify := func(err error, s *ScriptState) string {
		if err == nil {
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
		msg := err.Error()
		switch {
		case errors.Is(err, ErrNoActivePlayer), errors.Is(err, ErrNoActivePlayer2), strings.Contains(msg, "no active player"), strings.Contains(msg, "player is null"):
			return "player"
		case strings.Contains(msg, "no active obj"):
			return "activeobj"
		case strings.Contains(msg, "requires protected access"):
			return "protect"
		case strings.Contains(msg, "dummy"):
			return "dummy"
		case strings.Contains(msg, "no InvType"):
			return "bad:inv"
		case strings.Contains(msg, "no ObjType"):
			return "bad:obj"
		case strings.Contains(msg, "invalid count"):
			return "bad:objstack"
		case strings.Contains(msg, "coord out of range"):
			return "bad:coord"
		case strings.Contains(msg, "duration out of range"):
			return "bad:duration"
		case strings.Contains(msg, "no CategoryType"):
			return "bad:cat"
		case strings.Contains(msg, "no ParamType"):
			return "bad:param"
		case strings.Contains(msg, "null(-1)"):
			return "null"
		case strings.Contains(msg, "out of range for inv"):
			return "size"
		case strings.Contains(msg, "Invalid slot"), strings.Contains(msg, "Invalid from slot"), strings.Contains(msg, "Invalid to slot"):
			return "slot"
		case strings.Contains(msg, "is empty"), strings.Contains(msg, "Invalid from obj was null"):
			return "empty"
		case strings.Contains(msg, "Invalid inventory type"):
			return "noinv"
		case strings.Contains(msg, "inv is null"):
			return "invnull"
		}
		return "other:" + msg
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
		if len(f) != 4 {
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
		case "player", "protected", "both":
			s.Self = &mockPlayer{uidValue: 1, hash64Value: 1}
			s.Pointers |= PtrActivePlayer
			if mode != "player" {
				s.Pointers |= PtrProtectedActivePlayer
			}
			if mode == "both" {
				s.Self2 = &mockPlayer{uidValue: 2, hash64Value: 2}
				s.Pointers |= PtrActivePlayer2 | PtrProtectedActivePlayer2
			}
		default:
			t.Fatalf("vector %q outside a mode section", line)
		}
		s.Configs = newConfigs()
		s.Inv = &mockInvLookup{invs: map[int]*inventory.Inventory{
			plainInv:  inventory.New(plainInv, 40, inventory.StackNormal),
			protInv:   inventory.New(protInv, 14, inventory.StackNormal),
			sharedInv: inventory.New(sharedInv, 40, inventory.StackNormal),
		}}
		w := newMockWorld()
		w.mapMembers = members
		s.World = w
		if f[2] == "obj" {
			s.ActiveObj = &mockActiveObj{objType: goodObj, x: 3200, z: 3200, level: 0, count: 3, reveal: -1}
			s.Pointers |= PtrActiveObj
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
		// ok[] outcome lists what is left.
		var got string
		func() {
			defer func() {
				if r := recover(); r != nil {
					got = fmt.Sprintf("PANIC %v", r)
				}
			}()
			got = classify(handler(s), s)
		}()
		if mode != "none" && strings.HasPrefix(got, "ok[") {
			got = "ok" // what is pushed depends on what the inventories hold
		}
		// TS has two ways to miss the player: the checkedHandler wrapper's
		// pointerCheck ("pointer", on entry) and the activePlayer getter
		// ("player", where the handler reads it). goscape has one error for
		// both; which of a handler's failures comes FIRST is what is compared.
		want := f[3]
		if want == "pointer" {
			want = "player"
		}
		if got != want {
			t.Errorf("mode %s: %s(%s) %s: got %s, want %s", mode, f[0], f[1], f[2], got, f[3])
		}
		ran++
	}
	if ran != 4*395 {
		t.Errorf("replayed %d vectors, want %d", ran, 4*395)
	}
}
