package script

import (
	_ "embed"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/zsrv/goscape/pkg/coordgrid"
	"github.com/zsrv/goscape/pkg/inventory"
	"github.com/zsrv/goscape/pkg/objtype"
)

//go:embed testdata/ts254_objinv_vectors.txt
var objInvVectors string

// TestObjInvHandlers_ReferenceVectors replays, against every obj and inv
// command handler, the calls recorded in testdata/ts254_objinv_vectors.txt:
// the real TS handlers RUN at the pin (testdata/ts254gen/objinv.mts) over a
// matrix of inputs, with no player, with a player, with protected access, and
// with both players, both / only one of them protected (the file's header
// explains the notation).
//
// What it pins is ORDER and WORDS — the message of every throw, and which of a handler's pops, validators, early
// returns, protected-access test and player read comes first. At this pin
// the two families differ (@2e3bcf43):
//
//   - every inv command from INV_ADD on is wrapped in
//     checkedHandler(ActivePlayer, ...) (InvOps.ts:57-792), which tests the
//     active_player pointer before the handler runs (ScriptPointer.ts:47-56):
//     with no player that is the outcome whatever the arguments are. Eight
//     handlers here did not test on entry — INV_TOTAL, INV_GETOBJ,
//     INV_GETNUM, INV_FREESPACE, INV_ITEMSPACE, INV_ITEMSPACE2 and
//     INV_TOTALCAT never asked for the player at all (and answered for a
//     shared inv), INV_DROPSLOT asked after its validators.
//   - no obj command is wrapped (ObjOps.ts): nothing looks at the player
//     until the handler evaluates `state.activePlayer`, whose getter throws on
//     null (ScriptState.ts:214-220). So OBJ_ADD's early returns and
//     validators, and OBJ_FIND's validators, come before the player, and
//     OBJ_PARAM validates its param before it reads active_obj. goscape asked
//     for the player (or obj) on entry.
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
		mc.invs[protInv].Scope = objtype.InvTypeScopePerm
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

	// classify names what a call did the way the generator does (objinv.mts
	// classOf), from the same message; the message itself is compared too.
	classes := []struct {
		re    *regexp.Regexp
		class string
	}{
		{regexp.MustCompile(`^Required pointer: ActivePlayer|null active_player|player is null`), "player"},
		{regexp.MustCompile(`null active_obj`), "activeobj"},
		{regexp.MustCompile(`requires protected access`), "protect"},
		{regexp.MustCompile(`dummyitem in non-dummyinv|attempted to add dummy item`), "dummy"},
		{regexp.MustCompile(`An input for an? (\w+) type was not valid`), "bad:"},
		{regexp.MustCompile(`An input for an? (\w+) was out of range`), "bad:"},
		{regexp.MustCompile(`input number was null`), "null"},
		{regexp.MustCompile(`[$]count is out of range`), "size"},
		{regexp.MustCompile(`Invalid (from |to )?slot`), "slot"},
		{regexp.MustCompile(`[$]slot is empty|Invalid from obj was null`), "empty"},
		{regexp.MustCompile(`Invalid inventory type`), "noinv"},
		{regexp.MustCompile(`inv is null`), "invnull"},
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
		if errors.Is(err, ErrReferenceTypeError) {
			return "typeerror"
		}
		for _, c := range classes {
			if m := c.re.FindStringSubmatch(msg); m != nil {
				if c.class == "bad:" {
					return c.class + strings.ToLower(m[1])
				}
				return c.class
			}
		}
		return "other"
	}

	names := map[string]string{} // token -> the reference's debugname, which the messages print
	members := 1
	mode := ""
	ran := 0
	saveLoss := map[string]int{}
	for line := range strings.SplitSeq(objInvVectors, "\n") {
		if m, ok := strings.CutPrefix(line, "# mode "); ok {
			mode, members = m, 1
			continue
		}
		if line == "# world members false" {
			members = 0
			continue
		}
		if t3, ok := strings.CutPrefix(line, "#tok "); ok {
			// "#tok P 0 trawler_rewardinv": the reference's id and debugname
			tf := strings.Fields(t3)
			id, err := strconv.Atoi(tf[1])
			if err != nil || len(tf) != 3 || tok[tf[0]] != id {
				t.Fatalf("header %q does not match the fixtures", line)
			}
			names[tf[0]] = tf[2]
			continue
		}
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		f := strings.Split(line, "|")
		if len(f) != 5 && !(len(f) == 6 && strings.HasPrefix(f[2], "badobj")) {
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
		case "player", "protected", "both", "both-primary", "both-secondary":
			s.Self = &mockPlayer{uidValue: 1, hash64Value: 1}
			s.Pointers |= PtrActivePlayer
			if mode == "protected" || mode == "both" || mode == "both-primary" {
				s.Pointers |= PtrProtectedActivePlayer
			}
			if strings.HasPrefix(mode, "both") {
				s.Self2 = &mockPlayer{uidValue: 2, hash64Value: 2}
				s.Pointers |= PtrActivePlayer2
				if mode != "both-primary" {
					s.Pointers |= PtrProtectedActivePlayer2
				}
			}
		default:
			t.Fatalf("vector %q outside a mode section", line)
		}
		mc := newConfigs()
		for _, tk := range []string{"P", "R", "S"} {
			mc.invs[tok[tk]].DebugName = names[tk]
		}
		for _, tk := range []string{"G", "D", "M"} {
			mc.objs[tok[tk]].DebugName = names[tk]
		}
		s.Configs = mc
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
		w := newMockWorld()
		w.mapMembers = members
		s.World = w
		switch f[2] {
		case "-":
		case "obj":
			s.ActiveObj = &mockActiveObj{objType: goodObj, x: 3200, z: 3200, level: 0, count: 3, reveal: -1}
			s.Pointers |= PtrActiveObj
		case "held":
			s.Inv.Get(s.Self, plainInv).Set(0, &inventory.Item{Id: goodObj, Count: 3})
		case "badobj": // an obj of a save older than the pack
			for _, id := range []int{plainInv, protInv} {
				s.Inv.Get(s.Self, id).Set(0, &inventory.Item{Id: 99999, Count: 2})
			}
		case "badobj2":
			s.Inv.Get(s.Self2, plainInv).Set(0, &inventory.Item{Id: 99999, Count: 2})
		default:
			t.Fatalf("no fixture %q", f[2])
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
		var got, gotMsg string
		func() {
			defer func() {
				if r := recover(); r != nil {
					got = fmt.Sprintf("PANIC %v", r)
				}
			}()
			err := handler(s)
			got = classify(err, s)
			if err != nil {
				gotMsg = err.Error()
			}
		}()
		if mode != "none" && strings.HasPrefix(got, "ok[") {
			got = "ok" // what is pushed depends on what the inventories hold
		}
		// the class, and the thrown message word for word
		if got != f[3] || gotMsg != f[4] {
			t.Errorf("mode %s: %s(%s) %s: got %s %q, want %s %q", mode, f[0], f[1], f[2], got, gotMsg, f[3], f[4])
		}
		if len(f) == 6 {
			left, sum := "", 0
			for _, inv := range []*inventory.Inventory{
				s.Inv.Get(s.Self, plainInv), s.Inv.Get(s.Self, protInv), s.Inv.Get(s.Self2, plainInv), s.Inv.Get(s.Self2, protInv), shared,
			} {
				n := 0
				for _, it := range inv.Items {
					if it != nil && it.Id == 99999 {
						n += it.Count
					}
				}
				left, sum = left+","+strconv.Itoa(n), sum+n
			}
			left = left[1:]
			had := map[string]int{"badobj": 4, "badobj2": 2}[f[2]]
			switch {
			case left == f[5]:
			case f[3] == "typeerror" && sum == had:
				saveLoss[f[0]]++
			default:
				t.Errorf("mode %s: %s(%s) %s: obj 99999 left: got %s, want %s", mode, f[0], f[1], f[2], left, f[5])
			}
		}
		ran++
	}
	// DELIBERATE DIFFERENCE (save loss): in these rows TS has taken the obj out
	// of its slot when it fails, and it is gone; goscape fails the same way and
	// leaves it, all of it and only once.
	if want := map[string]int{"INV_DROPSLOT": 1, "BOTH_DROPSLOT": 1, "INV_DROPALL": 1, "INV_MOVEFROMSLOT": 2, "BOTH_MOVEINV": 2}; !maps.Equal(saveLoss, want) {
		t.Errorf("save-loss rows %v, want %v", saveLoss, want)
	}
	if ran != 6*401+28 {
		t.Errorf("replayed %d vectors, want %d", ran, 6*401+28)
	}
}

// TestInvMoveFromSlot_UnknownObjNeverStack: an obj the pack does not have, moved
// into an inv that never stacks and fills up: part of it arrives, and TS fails
// on the rest, which is gone from both invs by then (InvOps.ts:340-341). DEVIATION
// (save loss): here the rest is back in its slot — nothing is lost or doubled.
func TestInvMoveFromSlot_UnknownObjNeverStack(t *testing.T) {
	const from, to, unknown = 10, 11, 99999
	mc := &mockConfigs{invs: map[int]*objtype.InvType{}, objs: map[int]*objtype.ObjType{}}
	for _, id := range []int{from, to} {
		mc.invs[id] = objtype.NewInvType(id)
		mc.invs[id].Protect = false
	}
	src, dst := inventory.New(from, 4, inventory.StackNormal), inventory.New(to, 2, inventory.StackNever)
	src.Set(1, &inventory.Item{Id: unknown, Count: 5})
	s := newTestState(minimalScript(OpInvMoveFromSlot))
	s.Self = &mockPlayer{uidValue: 1}
	s.Pointers = PtrActivePlayer | PtrProtectedActivePlayer
	s.Configs = mc
	s.World = newMockWorld()
	s.Inv = &mockInvLookup{invs: map[int]*inventory.Inventory{from: src, to: dst}}
	for _, v := range []int{from, to, 1} {
		s.PushInt(v)
	}
	if err := handleInvMoveFromSlot(s); !errors.Is(err, ErrReferenceTypeError) {
		t.Fatalf("got %v, want a TypeError", err)
	}
	arrived := 0
	for _, it := range dst.Items {
		if it != nil {
			arrived += it.Count
		}
	}
	if left := src.Get(1); arrived != 2 || left == nil || left.Id != unknown || left.Count != 3 {
		t.Errorf("%d arrived, %+v left; want 2 and 3", arrived, left)
	}
}
