package script

import (
	"fmt"
	"strings"
	"testing"

	"github.com/zsrv/goscape/pkg/coordgrid"
	"github.com/zsrv/goscape/pkg/inventory"
)

// execInvOp runs one INV_* opcode as an active player and returns the state
// together with Execute's error, so a test can assert on either outcome.
func execInvOp(op Opcode, intInputs []int, lookup InvLookup, configs Configs, world WorldVars) (*ScriptState, error) {
	sf := &ScriptFile{
		Name:             "test_" + op.String(),
		Opcodes:          []Opcode{op, OpReturn},
		IntOperands:      []int32{0, 0},
		StringOperands:   []string{"", ""},
		InstructionCount: 2,
	}
	state := Init(sf, &mockPlayer{uidValue: 7}, false, nil, nil)
	state.Pointers |= PtrActivePlayer
	state.Inv = lookup
	state.Configs = configs
	state.World = world
	for _, v := range intInputs {
		state.PushInt(v)
	}
	return state, Execute(state)
}

// invSlotVectors are the slots probed against the 28-slot "main" inventory.
// The valid column is what TS Inventory.validSlot (Inventory.ts:229-231)
// answers; every expectation below was produced by running the pinned
// Player.invGetSlot / invSet / invDelSlot / invMoveToSlot / invMoveFromSlot
// (Player.ts:1526-1705, sliced verbatim) under bun against the same fixture.
var invSlotVectors = []struct {
	slot  int
	valid bool
}{
	{-2147483648, false},
	{-2, false},
	{-1, false},
	{0, true},
	{1, true},
	{27, true},
	{28, false},
	{29, false},
	{2147483647, false},
}

// slotFixture is main with coins x7 at slot 3 and a sword at slot 5.
func slotFixture() (*mockInvLookup, *mockConfigs, *inventory.Inventory) {
	lookup := newTestInvLookup()
	main := lookup.invs[testInvMain]
	main.Set(3, &inventory.Item{Id: testObjCoin, Count: 7})
	main.Set(5, &inventory.Item{Id: testObjSword, Count: 1})
	main.ResetTracking()
	return lookup, newTestInvConfigs(), main
}

func wantErrContains(t *testing.T, err error, want string) {
	t.Helper()
	if err == nil {
		t.Fatalf("expected error containing %q, got nil", want)
	}
	if !strings.Contains(err.Error(), want) {
		t.Fatalf("expected error containing %q, got %q", want, err.Error())
	}
}

// TestInvSlotOps_OutOfRangeSlotAborts: every slot-addressed inventory op
// aborts the script on a slot outside the container, with the error the TS
// Player method throws, and writes nothing. goscape answered -1 / 0 from the
// reads and silently ignored the writes; INV_MOVETOSLOT went further and
// deleted the in-range slot's item, because the out-of-range end read as empty.
func TestInvSlotOps_OutOfRangeSlotAborts(t *testing.T) {
	for _, v := range invSlotVectors {
		t.Run(fmt.Sprintf("slot=%d", v.slot), func(t *testing.T) {
			// INV_GETOBJ / INV_GETNUM — Player.invGetSlot.
			for _, op := range []Opcode{OpInvGetObj, OpInvGetNum} {
				lookup, mc, _ := slotFixture()
				st, err := execInvOp(op, []int{testInvMain, v.slot}, lookup, mc, nil)
				if !v.valid {
					wantErrContains(t, err, fmt.Sprintf("invGetSlot: Invalid slot: %d", v.slot))
					continue
				}
				if err != nil {
					t.Fatalf("%s: unexpected error: %v", op, err)
				}
				want := map[Opcode]int{OpInvGetObj: -1, OpInvGetNum: 0}[op] // empty slot
				if got := st.PopInt(); got != want {
					t.Errorf("%s empty slot: got %d, want %d", op, got, want)
				}
			}

			// INV_SETSLOT — Player.invSet.
			lookup, mc, main := slotFixture()
			_, err := execInvOp(OpInvSetSlot, []int{testInvMain, v.slot, testObjCoin, 7}, lookup, mc, nil)
			if !v.valid {
				wantErrContains(t, err, fmt.Sprintf("invSet: Invalid slot: %d", v.slot))
				if main.Update {
					t.Errorf("INV_SETSLOT: inventory marked dirty by a rejected write")
				}
			} else if err != nil {
				t.Fatalf("INV_SETSLOT: unexpected error: %v", err)
			} else if it := main.Get(v.slot); it == nil || it.Id != testObjCoin || it.Count != 7 {
				t.Errorf("INV_SETSLOT: slot %d = %+v, want coins x7", v.slot, it)
			}

			// INV_DELSLOT — reads through Player.invGetSlot first (InvOps.ts:153).
			lookup, mc, main = slotFixture()
			_, err = execInvOp(OpInvDelSlot, []int{testInvMain, v.slot}, lookup, mc, nil)
			if !v.valid {
				wantErrContains(t, err, fmt.Sprintf("invGetSlot: Invalid slot: %d", v.slot))
			} else if err != nil {
				t.Fatalf("INV_DELSLOT: unexpected error: %v", err)
			}

			// INV_MOVETOSLOT with the probed slot as the FROM end, slot 5 as TO.
			lookup, mc, main = slotFixture()
			_, err = execInvOp(OpInvMoveToSlot, []int{testInvMain, testInvMain, v.slot, 5}, lookup, mc, nil)
			if !v.valid {
				wantErrContains(t, err, fmt.Sprintf("invMoveToSlot: Invalid from slot: %d", v.slot))
				if it := main.Get(5); it == nil || it.Id != testObjSword {
					t.Errorf("INV_MOVETOSLOT bad from slot: slot 5 = %+v, want the sword left in place", it)
				}
			} else if err != nil {
				t.Fatalf("INV_MOVETOSLOT: unexpected error: %v", err)
			} else if it := main.Get(5); it != nil {
				// bun: an empty from slot swaps "nothing" into slot 5.
				t.Errorf("INV_MOVETOSLOT empty from slot: slot 5 = %+v, want empty", it)
			}

			// INV_MOVETOSLOT with the probed slot as the TO end, slot 5 as FROM.
			lookup, mc, main = slotFixture()
			_, err = execInvOp(OpInvMoveToSlot, []int{testInvMain, testInvMain, 5, v.slot}, lookup, mc, nil)
			if !v.valid {
				wantErrContains(t, err, fmt.Sprintf("invMoveToSlot: Invalid to slot: %d", v.slot))
				if it := main.Get(5); it == nil || it.Id != testObjSword {
					t.Errorf("INV_MOVETOSLOT bad to slot: slot 5 = %+v, want the sword left in place", it)
				}
			} else if err != nil {
				t.Fatalf("INV_MOVETOSLOT: unexpected error: %v", err)
			} else if it := main.Get(v.slot); it == nil || it.Id != testObjSword {
				t.Errorf("INV_MOVETOSLOT: slot %d = %+v, want the sword", v.slot, it)
			}

			// INV_MOVEFROMSLOT — Player.invMoveFromSlot: range check, then the
			// empty-slot throw (every valid probe slot is empty in the fixture).
			lookup, mc, _ = slotFixture()
			_, err = execInvOp(OpInvMoveFromSlot, []int{testInvMain, testInvBank, v.slot}, lookup, mc, nil)
			if !v.valid {
				wantErrContains(t, err, fmt.Sprintf("invMoveFromSlot: Invalid from slot: %d", v.slot))
			} else {
				wantErrContains(t, err, fmt.Sprintf("invMoveFromSlot: Invalid from obj was null. This means the obj does not exist at this slot: %d", v.slot))
			}

			// INV_DROPSLOT — Player.invGetSlot, then '$slot is empty'.
			lookup, mc, _ = slotFixture()
			world := &fakeWorldAddObj{mockWorld: newMockWorld()}
			coord := coordgrid.PackCoord(0, 3200, 3200)
			_, err = execInvOp(OpInvDropSlot, []int{testInvMain, coord, v.slot, 100}, lookup, mc, world)
			if !v.valid {
				wantErrContains(t, err, fmt.Sprintf("invGetSlot: Invalid slot: %d", v.slot))
			} else {
				wantErrContains(t, err, "$slot is empty")
			}
			if len(world.addedCalls) != 0 {
				t.Errorf("INV_DROPSLOT: %d objs dropped by an aborted script", len(world.addedCalls))
			}
		})
	}
}

// TestBothDropSlot_OutOfRangeSlotAborts: BOTH_DROPSLOT reads the slot through
// fromPlayer.invGetSlot (InvOps.ts:693), so an out-of-range slot is 'Invalid
// slot', not '$slot is empty'.
func TestBothDropSlot_OutOfRangeSlotAborts(t *testing.T) {
	for _, v := range invSlotVectors {
		mc := newBothDropSlotConfigs()
		self := &mockPlayer{uidValue: 11}
		self2 := &mockPlayer{uidValue: 22}
		lookup, _, _ := newTwoPlayerInvFixture()
		lookup.self = self
		lookup.self2 = self2
		lookup.selfInvs[5] = inventory.New(5, 28, inventory.StackNormal)
		lookup.self2Invs[5] = inventory.New(5, 28, inventory.StackNormal)

		world := &fakeWorldAddObj{mockWorld: newMockWorld()}
		s := newBothDropState(0, self, self2, mc, lookup, world)
		s.PushInt(5)
		s.PushInt(coordgrid.PackCoord(0, 3200, 3200))
		s.PushInt(v.slot)
		s.PushInt(50)

		err := Execute(s)
		if v.valid {
			wantErrContains(t, err, "$slot is empty")
		} else {
			wantErrContains(t, err, fmt.Sprintf("invGetSlot: Invalid slot: %d", v.slot))
		}
	}
}

// TestInvMoveToSlot_BothSlotsOutOfRange_FromErrorWins: Player.invMoveToSlot
// range-checks the from slot before it resolves the to inventory
// (Player.ts:1653-1664). bun: invMoveToSlot(1, 1, -1, 99) throws
// 'invMoveToSlot: Invalid from slot: -1'.
func TestInvMoveToSlot_BothSlotsOutOfRange_FromErrorWins(t *testing.T) {
	lookup, mc, _ := slotFixture()
	_, err := execInvOp(OpInvMoveToSlot, []int{testInvMain, testInvMain, -1, 99}, lookup, mc, nil)
	wantErrContains(t, err, "invMoveToSlot: Invalid from slot: -1")
}

// TestInvDelSlot_EmptySlotWritesNothing: TS INV_DELSLOT returns when the slot
// is already empty (InvOps.ts:154-156) without calling invDelSlot, so the slot
// is not marked dirty and no inventory update goes out for it. bun, on the
// same sequence: update=false, getDirtySlots()=[].
func TestInvDelSlot_EmptySlotWritesNothing(t *testing.T) {
	lookup, mc, main := slotFixture()
	if _, err := execInvOp(OpInvDelSlot, []int{testInvMain, 4}, lookup, mc, nil); err != nil {
		t.Fatalf("INV_DELSLOT empty slot: unexpected error: %v", err)
	}
	if main.Update || len(main.GetDirtySlots()) != 0 {
		t.Errorf("INV_DELSLOT empty slot: update=%v dirty=%v, want false and none", main.Update, main.GetDirtySlots())
	}

	// An occupied slot is cleared and marked dirty.
	if _, err := execInvOp(OpInvDelSlot, []int{testInvMain, 3}, lookup, mc, nil); err != nil {
		t.Fatalf("INV_DELSLOT occupied slot: unexpected error: %v", err)
	}
	if main.Get(3) != nil {
		t.Errorf("INV_DELSLOT occupied slot: slot 3 = %+v, want empty", main.Get(3))
	}
	if got := main.GetDirtySlots(); len(got) != 1 || got[0] != 3 {
		t.Errorf("INV_DELSLOT occupied slot: dirty=%v, want [3]", got)
	}
}
