package script

import (
	"fmt"
	"testing"

	"github.com/zsrv/goscape/pkg/inventory"
	"github.com/zsrv/goscape/pkg/objtype"
)

// TestInvTotalParam_TSVectors pins INV_TOTALPARAM and INV_TOTALPARAM_STACK to
// TS Player._invTotalParam (Player.ts:1668-1694). Every row was produced by
// calling `player.invTotalParam(inv, param) | 0` and
// `player.invTotalParamStack(inv, param) | 0` under bun, with Inventory.ts,
// ParamHelper.ts and the Player inventory methods sliced verbatim from the
// pin, on a 28-slot inventory with obj ids 0..999 registered and param 1 the
// only ParamType.
//
// The shape to notice: an unknown inv ALWAYS throws; an unknown param throws
// only once the loop reaches an item with a valid obj id, and is 0 over an
// empty inventory (or one holding only out-of-range obj ids).
func TestInvTotalParam_TSVectors(t *testing.T) {
	type item struct{ slot, id, count int }
	setups := map[string][]item{
		"empty":          nil,
		"swords5":        {{0, testObjSword, 1}, {1, testObjSword, 1}, {2, testObjSword, 1}, {3, testObjSword, 1}, {4, testObjSword, 1}},
		"coins10":        {{0, testObjCoin, 10}},
		"mixed":          {{0, testObjCoin, 10}, {1, testObjSword, 1}, {2, 7, 4}},
		"badObjOnly":     {{0, 5000, 3}, {1, -1, 3}},
		"badObjThenGood": {{0, 5000, 3}, {1, testObjSword, 2}},
		"big":            {{0, 9, 2147483647}, {1, 9, 2147483647}, {2, 9, 3}}, // obj 9: params[1] = 2147483647
		"neg":            {{0, 10, 3}},                                        // obj 10: params[1] = -7
	}
	const abort = "ABORT"
	cases := []struct {
		setup       string
		inv, param  int
		plain       any // int result, or the abort marker
		stack       any
		errContains string
	}{
		{"empty", testInvMain, 1, 0, 0, ""},
		{"empty", testInvMain, 2, 0, 0, ""},  // unknown param, nothing to sum: 0, not an error
		{"empty", testInvMain, -1, 0, 0, ""}, // null param likewise
		{"empty", testInvMain, 99, 0, 0, ""},
		{"empty", -1, 1, abort, abort, "invTotalParam: Invalid inventory type: -1"},
		{"empty", 0, 1, abort, abort, "invTotalParam: Invalid inventory type: 0"},
		{"empty", 50, 1, abort, abort, "invTotalParam: Invalid inventory type: 50"},
		{"empty", -1, -1, abort, abort, "invTotalParam: Invalid inventory type: -1"},
		{"empty", 50, 99, abort, abort, "invTotalParam: Invalid inventory type: 50"},

		{"swords5", testInvMain, 1, 25, 25, ""},
		{"swords5", testInvMain, 2, abort, abort, "An input for a Param type was not valid to use. Input was 2."},
		{"swords5", testInvMain, -1, abort, abort, "An input for a Param type was not valid to use. Input was -1."},
		{"swords5", testInvMain, 99, abort, abort, "An input for a Param type was not valid to use. Input was 99."},

		{"coins10", testInvMain, 1, 5, 50, ""},
		{"coins10", testInvMain, 99, abort, abort, "An input for a Param type was not valid to use. Input was 99."},

		{"mixed", testInvMain, 1, 10, 55, ""}, // obj 7 has no params[1] → defaultInt 0
		{"mixed", testInvMain, 2, abort, abort, "An input for a Param type was not valid to use. Input was 2."},

		{"badObjOnly", testInvMain, 1, 0, 0, ""},
		{"badObjOnly", testInvMain, 2, 0, 0, ""}, // every item skipped before paramType is read
		{"badObjOnly", testInvMain, -1, 0, 0, ""},
		{"badObjOnly", testInvMain, 99, 0, 0, ""},

		{"badObjThenGood", testInvMain, 1, 5, 10, ""},
		{"badObjThenGood", testInvMain, 99, abort, abort, "An input for a Param type was not valid to use. Input was 99."},

		// 2 × (2^31-1)² + 3 × (2^31-1) passes 2^53: the JS sum loses its low
		// bits before toInt32. Exact integer arithmetic would give 2147483647.
		{"big", testInvMain, 1, 2147483645, -2147483648, ""},
		{"neg", testInvMain, 1, -7, -21, ""},
	}

	for _, c := range cases {
		t.Run(fmt.Sprintf("%s/inv=%d/param=%d", c.setup, c.inv, c.param), func(t *testing.T) {
			for _, v := range []struct {
				op   Opcode
				want any
			}{{OpInvTotalParam, c.plain}, {OpInvTotalParamStack, c.stack}} {
				lookup := newTestInvLookup()
				mc := newTestInvConfigs()
				mc.objs[7] = objtype.NewObjType(7)
				big := objtype.NewObjType(9)
				big.Params = objtype.ParamMap{1: uint32(2147483647)}
				mc.objs[9] = big
				neg := objtype.NewObjType(10)
				neg.Params = objtype.ParamMap{1: uint32(0xfffffff9)} // -7 on the wire
				mc.objs[10] = neg
				for _, it := range setups[c.setup] {
					lookup.invs[testInvMain].Set(it.slot, &inventory.Item{Id: it.id, Count: it.count})
				}

				st, err := execInvOp(v.op, []int{c.inv, c.param}, lookup, mc, nil)
				if v.want == abort {
					wantErrContains(t, err, c.errContains)
					continue
				}
				if err != nil {
					t.Fatalf("%s: unexpected error: %v", v.op, err)
				}
				if got := st.PopInt(); got != v.want.(int) {
					t.Errorf("%s: got %d, want %d", v.op, got, v.want)
				}
			}
		})
	}
}

// TestInvTotalParam_DefaultAndStringValue: ParamHelper.getIntParam
// (ParamHelper.ts:18-24) answers the param's defaultInt both when the obj has
// no value for it and when the value it has is a string. bun, with defaultInt
// 4 and slots {obj 7 (no param) x4, obj 8 (params[1]='text') x2, coins
// (params[1]=5) x10}: invTotalParam = 13, invTotalParamStack = 74.
func TestInvTotalParam_DefaultAndStringValue(t *testing.T) {
	for _, v := range []struct {
		op   Opcode
		want int
	}{{OpInvTotalParam, 13}, {OpInvTotalParamStack, 74}} {
		lookup := newTestInvLookup()
		mc := newTestInvConfigs()
		mc.params[1].DefaultInt = 4
		mc.objs[7] = objtype.NewObjType(7)
		str := objtype.NewObjType(8)
		str.Params = objtype.ParamMap{1: "text"}
		mc.objs[8] = str
		main := lookup.invs[testInvMain]
		main.Set(0, &inventory.Item{Id: 7, Count: 4})
		main.Set(1, &inventory.Item{Id: 8, Count: 2})
		main.Set(2, &inventory.Item{Id: testObjCoin, Count: 10})

		st, err := execInvOp(v.op, []int{testInvMain, 1}, lookup, mc, nil)
		if err != nil {
			t.Fatalf("%s: unexpected error: %v", v.op, err)
		}
		if got := st.PopInt(); got != v.want {
			t.Errorf("%s: got %d, want %d", v.op, got, v.want)
		}
	}
}
