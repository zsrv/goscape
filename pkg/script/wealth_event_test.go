package script

import (
	"slices"
	"testing"

	"github.com/goscape/goscape-services/pkg/telemetry"
	"github.com/zsrv/goscape/pkg/coordgrid"
	"github.com/zsrv/goscape/pkg/inventory"
	"github.com/zsrv/goscape/pkg/objtype"
)

// The two goscape extensions to the wealth events: a duel's stake changing
// hands, and the mark on an item somebody lost by dying.

func captureWealth(t *testing.T) *capturingWealthEmitter {
	t.Helper()
	rec := &capturingWealthEmitter{}
	telemetry.Set(rec)
	t.Cleanup(telemetry.Reset)
	return rec
}

// duelFixture is a duel's end as the scripts run it: the loser is the active
// player, the winner the secondary one, and the loser's offer moves over.
func duelFixture() (*twoPlayerInvLookup, *mockPlayer, *mockPlayer, *mockConfigs) {
	mc := newTestInvConfigs()
	mc.invs[testInvMain].DebugName = "dueloffer"
	mc.invs[testInvMain].Protect = false
	mc.invs[testInvBank].Protect = false
	for id, cost := range map[int]int{testObjSword: 100, testObjCoin: 1} {
		obj := objtype.NewObjType(id)
		obj.Cost = cost
		obj.Stackable = id == testObjCoin
		mc.objs[id] = obj
	}
	lookup, loser, winner := newTwoPlayerInvFixture()
	loser.accountIDValue = 101
	winner.accountIDValue = 202
	return lookup, loser, winner, mc
}

func TestDuelStakeEmitsStakeLost(t *testing.T) {
	rec := captureWealth(t)
	lookup, loser, winner, mc := duelFixture()
	lookup.selfInvs[testInvMain].Items[0] = &inventory.Item{Id: testObjSword, Count: 1}
	lookup.selfInvs[testInvMain].Items[3] = &inventory.Item{Id: testObjCoin, Count: 5000}
	// What the winner staked stays theirs and must not show up.
	lookup.self2Invs[testInvMain].Items[0] = &inventory.Item{Id: testObjCoin, Count: 70}

	runBothMoveInv(t, 0, []int{testInvMain, testInvBank}, lookup, mc,
		&fakeWorldAddObj{mockWorld: newMockWorld()}, loser, winner, false)

	if len(rec.wealthCalls) != 1 {
		t.Fatalf("wealth events = %d, want 1", len(rec.wealthCalls))
	}
	env := rec.wealthCalls[0]
	if env.GetAccountId() != 101 {
		t.Errorf("account_id = %d, want the loser 101", env.GetAccountId())
	}
	stake := env.GetStakeLost()
	if stake == nil {
		t.Fatalf("payload = %T, want StakeLost", env.GetPayload())
	}
	if stake.GetWinnerAccountId() != 202 {
		t.Errorf("winner_account_id = %d, want 202", stake.GetWinnerAccountId())
	}
	var items [][2]int
	for _, it := range stake.GetItems() {
		items = append(items, [2]int{int(it.GetItemId()), int(it.GetQty())})
	}
	if want := [][2]int{{testObjSword, 1}, {testObjCoin, 5000}}; !slices.Equal(items, want) {
		t.Errorf("items = %v, want %v", items, want)
	}
	if stake.GetValue() != 5100 {
		t.Errorf("value = %d, want 5100", stake.GetValue())
	}
}

func TestDuelWithoutAStakeEmitsNothing(t *testing.T) {
	rec := captureWealth(t)
	lookup, loser, winner, mc := duelFixture()
	lookup.self2Invs[testInvMain].Items[0] = &inventory.Item{Id: testObjCoin, Count: 70}

	runBothMoveInv(t, 0, []int{testInvMain, testInvBank}, lookup, mc,
		&fakeWorldAddObj{mockWorld: newMockWorld()}, loser, winner, false)

	if len(rec.wealthCalls) != 0 {
		t.Errorf("wealth events = %v, want none: the loser staked nothing", rec.wealthCalls)
	}
}

// Inventory 6 of the fixture is one a player keeps (SCOPE_PERM, as inv and worn
// are); inventory 5 is not (as a duel's winnings are not). Obj 20 is tradeable.
func TestDropsOfWhatAPlayerKeepsAreMarkedAsDeaths(t *testing.T) {
	for _, tc := range []struct {
		name string
		inv  int
		want []int
	}{
		{"carried or worn", 6, []int{20}},
		{"any other inventory", 5, nil},
	} {
		t.Run("INV_DROPALL/"+tc.name, func(t *testing.T) {
			inv := inventory.New(tc.inv, 28, inventory.StackNormal)
			inv.Set(0, &inventory.Item{Id: 20, Count: 5})
			world := &fakeWorldAddObj{mockWorld: newMockWorld()}
			s := newInvDropAllState(0, &mockPlayer{hash64Value: 11}, newBothDropSlotConfigs(), inv, tc.inv, world)
			s.PushInt(tc.inv)
			s.PushInt(coordgrid.PackCoord(0, 3200, 3200))
			s.PushInt(50)
			if err := Execute(s); err != nil {
				t.Fatal(err)
			}
			if len(world.addedCalls) != 1 || !slices.Equal(world.deathObjs, tc.want) {
				t.Errorf("added %v, of them on death %v; want 1 and %v", world.addedCalls, world.deathObjs, tc.want)
			}
		})
		t.Run("BOTH_DROPSLOT/"+tc.name, func(t *testing.T) {
			self, killer := &mockPlayer{hash64Value: 11}, &mockPlayer{hash64Value: 22}
			lookup, _, _ := newTwoPlayerInvFixture()
			lookup.self, lookup.self2 = self, killer
			lookup.selfInvs[tc.inv] = inventory.New(tc.inv, 28, inventory.StackNormal)
			lookup.self2Invs[tc.inv] = inventory.New(tc.inv, 28, inventory.StackNormal)
			lookup.selfInvs[tc.inv].Set(0, &inventory.Item{Id: 20, Count: 5})
			world := &fakeWorldAddObj{mockWorld: newMockWorld()}
			s := newBothDropState(0, self, killer, newBothDropSlotConfigs(), lookup, world)
			s.PushInt(tc.inv)
			s.PushInt(coordgrid.PackCoord(0, 3200, 3200))
			s.PushInt(0)
			s.PushInt(50)
			if err := handleBothDropSlot(s); err != nil {
				t.Fatal(err)
			}
			if len(world.addedCalls) != 1 || !slices.Equal(world.deathObjs, tc.want) {
				t.Errorf("added %v, of them on death %v; want 1 and %v", world.addedCalls, world.deathObjs, tc.want)
			}
		})
	}
}

// An item a player drops themselves is not a death's, whatever inventory it
// comes from.
func TestDroppingAnItemIsNotADeath(t *testing.T) {
	mc := newTestInvConfigs()
	mc.invs[testInvMain].Protect = false
	mc.invs[testInvMain].Scope = objtype.InvTypeScopePerm
	lookup := newTestInvLookup()
	lookup.invs[testInvMain].Items[0] = &inventory.Item{Id: testObjCoin, Count: 5}
	world := &fakeWorldAddObj{mockWorld: newMockWorld()}

	runInvOpWithWorld(t, OpInvDropItem,
		[]int{testInvMain, coordgrid.PackCoord(0, 3200, 3200), testObjCoin, 5, 100},
		lookup, mc, world)

	if len(world.addedCalls) != 1 || len(world.deathObjs) != 0 {
		t.Errorf("added %v, of them on death %v; want 1 and none", world.addedCalls, world.deathObjs)
	}
}

func TestPickupReportsWhoseItemAndWhetherTheyDied(t *testing.T) {
	for _, died := range []bool{false, true} {
		rec := captureWealth(t)
		s, _, _ := newTakeItemFixture(t)
		s.ActiveObj = &mockActiveObj{objType: 558, count: 2, reveal: -1, dropperAccountID: 42, droppedOnDeath: died}
		s.PushInt(93)
		if err := handleObjTakeItem(s); err != nil {
			t.Fatal(err)
		}
		if len(rec.wealthCalls) != 1 {
			t.Fatalf("wealth events = %d, want 1", len(rec.wealthCalls))
		}
		pickup := rec.wealthCalls[0].GetItemPickedUp()
		if pickup.GetDroppedByAccountId() != 42 || pickup.GetDroppedOnDeath() != died {
			t.Errorf("dropped_by = %d, dropped_on_death = %t; want 42, %t",
				pickup.GetDroppedByAccountId(), pickup.GetDroppedOnDeath(), died)
		}
	}
}
