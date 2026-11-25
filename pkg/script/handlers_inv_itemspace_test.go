package script

import (
	"fmt"
	"testing"

	"github.com/zsrv/goscape/pkg/inventory"
)

// TestInvItemSpace2_TSVectors pins INV_ITEMSPACE2 to TS Player.invItemSpace
// (Player.ts:1622-1644) as called from InvOps.ts:306-319. The want column is
// `player.invItemSpace(inv, obj, count, size) | 0` evaluated under bun, with
// Inventory.ts and the Player inventory methods sliced verbatim from the pin,
// against the 28-slot "main" inventory: `filled` slots hold one sword each
// (non-stackable), or slot 0 holds `stack` coins.
//
// The non-stackable rows where the reservation `capacity - size` exceeds the
// free slots are the ones goscape got wrong: it clamped the usable-slot term
// to 0 before subtracting, so the answer could never exceed count. TS clamps
// only the final result.
func TestInvItemSpace2_TSVectors(t *testing.T) {
	cases := []struct {
		filled, stack    int
		obj, count, size int
		want             int
	}{
		// Non-stackable (sword).
		{filled: 0, obj: testObjSword, count: 1, size: 28, want: 0},
		{filled: 27, obj: testObjSword, count: 2, size: 28, want: 1},
		{filled: 28, obj: testObjSword, count: 1, size: 28, want: 1},
		{filled: 23, obj: testObjSword, count: 1, size: 10, want: 14}, // 1 - (5 - 18); was 1
		{filled: 23, obj: testObjSword, count: 5, size: 10, want: 18}, // was 5
		{filled: 10, obj: testObjSword, count: 3, size: 20, want: 0},
		{filled: 10, obj: testObjSword, count: 9, size: 20, want: 0},
		{filled: 0, obj: testObjSword, count: 1, size: 0, want: 1},
		{filled: 0, obj: testObjSword, count: 30, size: 28, want: 2},
		// size is not range-checked by INV_ITEMSPACE2.
		{filled: 0, obj: testObjSword, count: 5, size: 40, want: 0},
		{filled: 5, obj: testObjSword, count: 1, size: -1, want: 7}, // was 1
		{filled: 0, obj: testObjSword, count: 3, size: 2147483647, want: 0},
		// Results past int32 wrap through pushInt's toInt32.
		{filled: 28, obj: testObjSword, count: 2147483647, size: 0, want: -2147483621}, // was 2147483647
		{filled: 0, obj: testObjSword, count: 2147483647, size: 28, want: 2147483619},
		{filled: 0, obj: testObjSword, count: 3, size: -2147483648, want: -2147483645},  // was 3
		{filled: 28, obj: testObjSword, count: 2147483647, size: -2147483648, want: 27}, // was 2147483647
		// Stackable (coins): size plays no part.
		{filled: 0, obj: testObjCoin, count: 5, size: 28, want: 0},
		{filled: 28, obj: testObjCoin, count: 5, size: 28, want: 5}, // no stack, no free slot → count
		{filled: 28, obj: testObjCoin, count: 2147483647, size: 0, want: 2147483647},
		{filled: 3, obj: testObjCoin, count: 2147483647, size: 28, want: 0},
		{stack: 1, obj: testObjCoin, count: 5, size: 28, want: 0},
		{stack: 2147483647, obj: testObjCoin, count: 1, size: 28, want: 1},
		{stack: 2147483640, obj: testObjCoin, count: 10, size: 28, want: 3},
		{stack: 2147483640, obj: testObjCoin, count: 7, size: 28, want: 0},
		{stack: 100, obj: testObjCoin, count: 2147483647, size: 28, want: 100},
	}
	for _, c := range cases {
		name := fmt.Sprintf("filled=%d,stack=%d,obj=%d,count=%d,size=%d", c.filled, c.stack, c.obj, c.count, c.size)
		t.Run(name, func(t *testing.T) {
			build := func() *mockInvLookup {
				lookup := newTestInvLookup()
				main := lookup.invs[testInvMain]
				for i := range c.filled {
					main.Set(i, &inventory.Item{Id: testObjSword, Count: 1})
				}
				if c.stack > 0 {
					main.Set(0, &inventory.Item{Id: testObjCoin, Count: c.stack})
				}
				return lookup
			}
			mc := newTestInvConfigs()

			st, err := execInvOp(OpInvItemSpace2, []int{testInvMain, c.obj, c.count, c.size}, build(), mc, nil)
			if err != nil {
				t.Fatalf("INV_ITEMSPACE2: unexpected error: %v", err)
			}
			if got := st.PopInt(); got != c.want {
				t.Errorf("INV_ITEMSPACE2: got %d, want %d", got, c.want)
			}

			// INV_ITEMSPACE is the same call compared with 0 (InvOps.ts:302),
			// behind a size range check (InvOps.ts:298-300).
			st, err = execInvOp(OpInvItemSpace, []int{testInvMain, c.obj, c.count, c.size}, build(), mc, nil)
			if c.size < 0 || c.size > 28 {
				if err == nil {
					t.Fatalf("INV_ITEMSPACE: size %d accepted, want an error", c.size)
				}
				return
			}
			if err != nil {
				t.Fatalf("INV_ITEMSPACE: unexpected error: %v", err)
			}
			wantFits := 0
			if c.want == 0 {
				wantFits = 1
			}
			if got := st.PopInt(); got != wantFits {
				t.Errorf("INV_ITEMSPACE: got %d, want %d", got, wantFits)
			}
		})
	}
}

// TestInvItemSpace2_CountZeroShortCircuits: both ops push 0 for count 0
// before any validator runs (InvOps.ts:289-292, 309-312) — an unregistered
// inv and obj are not reported.
func TestInvItemSpace2_CountZeroShortCircuits(t *testing.T) {
	for _, op := range []Opcode{OpInvItemSpace, OpInvItemSpace2} {
		st, err := execInvOp(op, []int{9999, 9999, 0, -5}, newTestInvLookup(), newTestInvConfigs(), nil)
		if err != nil {
			t.Fatalf("%s count 0: unexpected error: %v", op, err)
		}
		if got := st.PopInt(); got != 0 {
			t.Errorf("%s count 0: got %d, want 0", op, got)
		}
	}
}
