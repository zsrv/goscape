package script

import (
	_ "embed"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/zsrv/goscape/pkg/coordgrid"
	"github.com/zsrv/goscape/pkg/inventory"
	"github.com/zsrv/goscape/pkg/objtype"
)

//go:embed testdata/ts245_objinv_vectors.txt
var objInvVectors string

// objInvVectorRows is the number of calls in the file.
const objInvVectorRows = 4*395 + 176

// TestObjInvHandlers_ReferenceVectors replays, against every obj and inv
// command handler, the calls recorded in testdata/ts245_objinv_vectors.txt:
// the real TS handlers RUN at the pin over a matrix of inputs, with no player,
// with a player, with protected access, and with both players (the file's
// header explains the notation).
//
// What it pins is ORDER — which of a handler's pops, validators, early
// returns, protected-access test and player read comes first — and the TEXT
// of every throw: a row that threw carries the reference's message, and the
// Go handler's error must be that message exactly. At this pin
// (Engine-TS 3c16994c) the two files differ:
//
//   - an inv command that touches the player is wrapped in
//     checkedHandler(ActivePlayer, ...) (ScriptPointer.ts:47-56), which tests
//     the pointer before the handler's first pop: with no player bound
//     nothing else is reported. INV_ALLSTOCK, INV_SIZE, INV_DEBUGNAME and
//     INV_STOCKBASE are not wrapped and need no player;
//   - an obj command is not wrapped (ObjOps.ts): nothing looks at the player
//     until the handler evaluates `state.activePlayer`, whose getter throws
//     on null (ScriptState.ts:214-220), so everything else comes first and a
//     command that never reads the player — or returns before it would —
//     does not need one. Likewise `state.activeObj`.
//
// goscape asked for the player on entry in the obj handlers too, and never
// asked in seven wrapped inv read handlers (and late in INV_DROPSLOT).
// Compiled scripts cannot reach the no-player rows: the compiler requires
// active_player for these commands.
func TestObjInvHandlers_ReferenceVectors(t *testing.T) {
	const (
		plainInv, protInv, sharedInv = 0, 94, 1
		goodObj, dummyObj, memObj    = 114, 79, 3
		badObj                       = 99999 // no config has it
		intParam                     = 1
	)
	coord := coordgrid.PackCoord(0, 3200, 3200)
	tok := map[string]int{
		"P": plainInv, "R": protInv, "S": sharedInv, "X": badObj, "N": -1,
		"G": goodObj, "D": dummyObj, "M": memObj, "C": coord, "A": intParam,
	}

	// the debugnames the reference's messages carry ("#name inv P <name>")
	names := map[string]string{}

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
			it.DebugName = names["inv"+strconv.Itoa(id)]
			mc.invs[id] = it
		}
		mc.invs[plainInv].Protect = false
		mc.invs[protInv].Scope = objtype.InvTypeScopePerm // worn
		mc.invs[sharedInv].Scope = objtype.InvTypeScopeShared
		good := objtype.NewObjType(goodObj)
		good.Stackable, good.DebugName = true, names["obj"+strconv.Itoa(goodObj)]
		dummy := objtype.NewObjType(dummyObj)
		dummy.DummyItem, dummy.DebugName = 2, names["obj"+strconv.Itoa(dummyObj)]
		mem := objtype.NewObjType(memObj)
		mem.Members, mem.DebugName = true, names["obj"+strconv.Itoa(memObj)]
		mc.objs[goodObj], mc.objs[dummyObj], mc.objs[memObj] = good, dummy, mem
		mc.params[intParam] = objtype.NewParamType(intParam)
		mc.categories[0] = &objtype.CategoryType{}
		return mc
	}

	// outcome is "ok[...]" as the file writes it, or the thrown message: a
	// handler's error text is the reference's message for the condition.
	outcome := func(err error, s *ScriptState) string {
		if err != nil {
			return err.Error()
		}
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
	zoned := -1         // ticks since an OBJ_FINDALLZONE that found one obj; -1: none has run
	var stock []string  // "INV:SLOT=OBJ*N": what active_player's inventories hold
	var stock2 []string // the same for active_player2's
	saveLoss := map[string]int{}
	ran := 0
	for line := range strings.SplitSeq(objInvVectors, "\n") {
		if m, ok := strings.CutPrefix(line, "# mode "); ok {
			mode, members, stock, stock2, zoned = m, 1, nil, nil, -1
			continue
		}
		if line == "# world members false" {
			members = 0
			continue
		}
		if rest, ok := strings.CutPrefix(line, "#name "); ok {
			f := strings.Fields(rest) // kind, token, debugname
			names[f[0]+strconv.Itoa(tok[f[1]])] = f[2]
			continue
		}
		if rest, ok := strings.CutPrefix(line, "# zoned "); ok {
			zoned, _ = strconv.Atoi(rest)
			continue
		}
		if rest, ok := strings.CutPrefix(line, "# stock2 "); ok {
			stock2 = strings.Fields(rest)
			continue
		}
		if rest, ok := strings.CutPrefix(line, "# stock "); ok {
			stock = strings.Fields(rest)
			continue
		}
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		f := strings.Split(line, "|")
		if len(f) < 4 || len(f) > 6 {
			t.Fatalf("bad vector %q", line)
		}
		want := f[3]
		if len(f) > 4 && f[4] != "" { // a throw: the class, then the message
			want = f[4]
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
		case "player", "protected", "both", "pair", "first", "second":
			s.Self = &mockPlayer{uidValue: 1, hash64Value: 1}
			s.Pointers |= PtrActivePlayer
			if mode == "protected" || mode == "both" || mode == "first" {
				s.Pointers |= PtrProtectedActivePlayer
			}
			if mode != "player" && mode != "protected" {
				s.Self2 = &mockPlayer{uidValue: 2, hash64Value: 2}
				s.Pointers |= PtrActivePlayer2
			}
			if mode == "both" || mode == "second" {
				s.Pointers |= PtrProtectedActivePlayer2
			}
		default:
			t.Fatalf("vector %q outside a mode section", line)
		}
		s.Configs = newConfigs()
		// every player has inventories of their own; the shared one is everybody's
		shared := inventory.New(sharedInv, 40, inventory.StackAlways)
		invsOf := func() map[int]*inventory.Inventory {
			return map[int]*inventory.Inventory{
				plainInv:  inventory.New(plainInv, 40, inventory.StackAlways),
				protInv:   inventory.New(protInv, 14, inventory.StackNormal),
				sharedInv: shared,
			}
		}
		selfInvs, self2Invs := invsOf(), invsOf()
		if self, ok := s.Self.(*mockPlayer); ok {
			self2, _ := s.Self2.(*mockPlayer)
			s.Inv = &twoPlayerInvLookup{self: self, self2: self2, selfInvs: selfInvs, self2Invs: self2Invs}
		} else {
			s.Inv = &mockInvLookup{invs: selfInvs}
		}
		fill := func(invs map[int]*inventory.Inventory, stock []string) {
			for _, st := range stock { // INV:SLOT=OBJ*N
				var invTok, objTok string
				var slot, count int
				st = strings.NewReplacer(":", " ", "=", " ", "*", " ").Replace(st)
				if _, err := fmt.Sscan(st, &invTok, &slot, &objTok, &count); err != nil {
					t.Fatalf("bad stock %q: %v", st, err)
				}
				invs[tok[invTok]].Set(slot, &inventory.Item{Id: tok[objTok], Count: count})
			}
		}
		fill(selfInvs, stock)
		fill(self2Invs, stock2)
		w := newMockWorld()
		w.mapMembers = members
		s.World = w
		if zoned >= 0 {
			ground := &objIterTestWorld{mockWorld: w, zoneObjs: []ActiveObj{&mockActiveObj{objType: goodObj, x: 3200, z: 3200, count: 3, reveal: -1}}}
			s.objIterator = NewZoneObjIterator(ground, w.tick-zoned, 0, 3200, 3200)
		}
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
			got = outcome(handler(s), s)
		}()
		if mode != "none" && strings.HasPrefix(got, "ok[") {
			got = "ok" // what is pushed depends on what the inventories hold
		}
		if got != want {
			t.Errorf("mode %s: %s(%s) %s: got %s, want %s", mode, f[0], f[1], f[2], got, want)
		}
		if len(f) == 6 {
			hold := holdings(selfInvs[plainInv], selfInvs[protInv], self2Invs[plainInv], self2Invs[protInv], shared)
			bad := fmt.Sprintf("=%d*", badObj)
			switch {
			case hold == f[5]:
			case strings.HasPrefix(want, "undefined is not") && withoutObj(hold, badObj) == withoutObj(f[5], badObj) &&
				strings.Count(hold, bad) == strings.Count(f[5], bad)+1:
				saveLoss[f[0]]++
			default:
				t.Errorf("mode %s: %s(%s) %s: the inventories hold %q, want %q", mode, f[0], f[1], f[2], hold, f[5])
			}
		}
		ran++
	}
	// DEVIATION (save loss), see handleInvDropSlot: the reference has taken an
	// obj the content no longer has out of its slot before the script dies;
	// goscape leaves it there. These are the rows where the inventories
	// differ, each by exactly that obj.
	if want := map[string]int{"INV_DROPSLOT": 3, "BOTH_DROPSLOT": 3, "INV_DROPALL": 2, "BOTH_MOVEINV": 4, "INV_MOVEFROMSLOT": 3}; !maps.Equal(saveLoss, want) {
		t.Errorf("rows that differ by the kept obj: %v, want %v", saveLoss, want)
	}
	if ran != objInvVectorRows {
		t.Errorf("replayed %d vectors, want %d", ran, objInvVectorRows)
	}
}

// holdings renders what inventories hold the way the vectors' last field
// does: "slot=obj*count ..." each, ";" between them.
func holdings(invs ...*inventory.Inventory) string {
	out := make([]string, len(invs))
	for i, inv := range invs {
		var slots []string
		for slot, it := range inv.Items {
			if it != nil {
				slots = append(slots, fmt.Sprintf("%d=%d*%d", slot, it.Id, it.Count))
			}
		}
		out[i] = strings.Join(slots, " ")
	}
	return strings.Join(out, ";")
}

// withoutObj is a holdings string without the slots that hold obj.
func withoutObj(holdings string, obj int) string {
	invs := strings.Split(holdings, ";")
	for i, inv := range invs {
		invs[i] = strings.Join(slices.DeleteFunc(strings.Fields(inv), func(slot string) bool {
			return strings.Contains(slot, "="+strconv.Itoa(obj)+"*")
		}), " ")
	}
	return strings.Join(invs, ";")
}

// TestInvCommands_ObjWithoutConfigIsKept pins DEVIATION (save loss) end to
// end: an obj the content no longer has, in the middle of an inventory,
// stops the command with the reference's error and is still in its slot —
// once — while the objs in front of it are where the command put them and
// the ones behind it have not moved. What goscape adds to the world is
// counted too: nothing is both kept and dropped.
func TestInvCommands_ObjWithoutConfigIsKept(t *testing.T) {
	const temp, perm, coord = 1, 2, 3200<<14 | 3200
	const good, gone, last = 114, 99999, 115
	for _, tc := range []struct {
		op      Opcode
		args    []int
		inv     int
		err     string
		from    string // the player's inventory afterwards
		to      string // the other inventory
		dropped []int
	}{
		{OpInvDropSlot, []int{temp, coord, 1, 100}, temp, "objType.stackable", "0=114*5 1=99999*2 2=115*1", "", nil},
		{OpInvDropSlot, []int{perm, coord, 1, 100}, perm, "objType.debugname", "0=114*5 1=99999*2 2=115*1", "", nil},
		{OpBothDropSlot, []int{temp, coord, 1, 100}, temp, "objType.tradeable", "0=114*5 1=99999*2 2=115*1", "", nil},
		{OpBothDropSlot, []int{perm, coord, 1, 100}, perm, "objType.debugname", "0=114*5 1=99999*2 2=115*1", "", nil},
		{OpInvDropAll, []int{temp, coord, 100}, temp, "objType.tradeable", "1=99999*2 2=115*1", "", []int{good}},
		{OpInvDropAll, []int{perm, coord, 100}, perm, "objType.debugname", "1=99999*2 2=115*1", "", []int{good}},
		{OpInvMoveFromSlot, []int{temp, perm, 1}, temp, "type.stackable", "0=114*5 1=99999*2 2=115*1", "", nil},
		{OpBothMoveInv, []int{temp, temp}, temp, "type.id", "1=99999*2 2=115*1", "0=114*5", nil},
		{OpBothMoveInv, []int{perm, temp}, perm, "type.id", "1=99999*2 2=115*1", "0=114*5", nil},
	} {
		t.Run(fmt.Sprintf("%s(%v)", tc.op, tc.args), func(t *testing.T) {
			mc := &mockConfigs{objs: map[int]*objtype.ObjType{}, invs: map[int]*objtype.InvType{}}
			for id, stackable := range map[int]bool{good: true, last: false} {
				ot := objtype.NewObjType(id)
				ot.Stackable, ot.Tradeable = stackable, true
				mc.objs[id] = ot
			}
			mc.invs[temp], mc.invs[perm] = objtype.NewInvType(temp), objtype.NewInvType(perm)
			mc.invs[temp].Scope, mc.invs[perm].Scope = objtype.InvTypeScopeTemp, objtype.InvTypeScopePerm

			self, self2 := &mockPlayer{uidValue: 1, hash64Value: 1}, &mockPlayer{uidValue: 2, hash64Value: 2}
			invs := func() map[int]*inventory.Inventory {
				return map[int]*inventory.Inventory{temp: inventory.New(temp, 28, inventory.StackNormal), perm: inventory.New(perm, 28, inventory.StackNormal)}
			}
			lookup := &twoPlayerInvLookup{self: self, self2: self2, selfInvs: invs(), self2Invs: invs()}
			from := lookup.selfInvs[tc.inv]
			from.Set(0, &inventory.Item{Id: good, Count: 5})
			from.Set(1, &inventory.Item{Id: gone, Count: 2})
			from.Set(2, &inventory.Item{Id: last, Count: 1})
			to := lookup.self2Invs[temp]
			if tc.op == OpInvMoveFromSlot {
				to = lookup.selfInvs[perm]
			}

			world := &fakeWorldAddObj{mockWorld: newMockWorld()}
			s := newTestState(minimalScript(tc.op))
			s.Configs, s.Inv, s.World, s.Self, s.Self2 = mc, lookup, world, self, self2
			s.Pointers = PtrActivePlayer | PtrActivePlayer2 | PtrProtectedActivePlayer | PtrProtectedActivePlayer2
			for _, v := range tc.args {
				s.PushInt(v)
			}
			err := handlers[tc.op](s)
			if want := "undefined is not an object (evaluating '" + tc.err + "')"; err == nil || err.Error() != want {
				t.Errorf("err = %v, want %q", err, want)
			}
			if got := holdings(from); got != tc.from {
				t.Errorf("the inventory holds %q, want %q", got, tc.from)
			}
			if got := holdings(to); got != tc.to {
				t.Errorf("the other inventory holds %q, want %q", got, tc.to)
			}
			var dropped []int
			for _, c := range world.addedCalls {
				dropped = append(dropped, c.typeID)
			}
			if !slices.Equal(dropped, tc.dropped) {
				t.Errorf("dropped %v, want %v", dropped, tc.dropped)
			}
		})
	}
}
