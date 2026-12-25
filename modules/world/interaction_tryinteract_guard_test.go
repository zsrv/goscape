package world

import (
	"testing"

	"github.com/zsrv/goscape/pkg/inventory"
	"github.com/zsrv/goscape/pkg/objtype"
	"github.com/zsrv/goscape/pkg/script"
)

// NAI-147 T5 — TS Player.ts:1114 3-part guard
// `!target || !hasInteraction() || !canAccess()`. Pins the new
// short-circuit branch + regression-fences existing happy paths.
//
// NAI-155: the `!canAccess()` arm was removed from the tryInteract inner
// guard (gate moved to processInteraction call sites). Tests in this file
// now pin the remaining !target and !hasInteraction() guards. The delayed/
// canAccess behavior at the call-site level is pinned by
// interaction_canaccess_gate_test.go.

func TestTryInteract_FollowOp_ShortCircuits(t *testing.T) {
	s := newTestServer(t)
	p, wait := makeInteractionPlayer(t, s, 100, 100, 0)
	defer wait()
	other, otherWait := makeInteractionPlayer(t, s, 101, 100, 0)
	defer otherWait()

	// Follow-op: targetOp=3, target=*Player. isFollowOp returns true,
	// HasInteraction returns false.
	p.SetInteraction(InteractionEngine, other, 3, -1)
	priorApRange := p.apRange

	got := p.tryInteract(false)

	if got {
		t.Errorf("tryInteract: got true, want false (follow-op short-circuit)")
	}
	if p.apRange != priorApRange {
		t.Errorf("apRange: got %d, want %d unchanged (no branch-3 mutation under guard)", p.apRange, priorApRange)
	}
}

func TestTryInteract_NotFollowOp_NotShortCircuited(t *testing.T) {
	s := newTestServer(t)
	s.scriptProvider = script.NewProvider()
	npcType := &objtype.NpcType{ID: 7}
	noopScript := &script.ScriptFile{
		Name:      "[opnpc1,_]",
		LookupKey: script.LookupKeyForType(script.TriggerOpNpc1, 7),
	}
	s.scriptProvider.Register(noopScript)

	p, wait := makeInteractionPlayer(t, s, 100, 100, 0)
	defer wait()
	npc := makeInteractionNpc(t, s, 1, 101, 100, 0) // adjacent — inOperableDistance requires dx or dz > 0
	npc.typ = npcType
	npc.typeId = 7
	p.SetInteraction(InteractionEngine, npc, 1, -1)

	if !p.CanAccess() {
		t.Fatal("test setup invalid: CanAccess should be true")
	}

	got := p.tryInteract(false)
	if !got {
		t.Errorf("tryInteract: got false, want true (non-follow-op proceeds to branch 1)")
	}
	if !p.interacted {
		t.Errorf("interacted: got false, want true (branch 1 fired)")
	}
}

func TestTryInteract_NoTarget_ShortCircuits(t *testing.T) {
	s := newTestServer(t)
	p, wait := makeInteractionPlayer(t, s, 100, 100, 0)
	defer wait()

	got := p.tryInteract(false)
	if got {
		t.Errorf("tryInteract: got true, want false (no target)")
	}
}

// TestTryInteract_FollowOpDelayed_BothGatesGuard verifies tryInteract returns
// false when follow-op + delayed are combined. Post-NAI-155 the test passes
// via !HasInteraction() alone (follow-op sets isFollowOp=true, HasInteraction
// returns false). The delayed guard has moved up to processInteraction's call
// sites; p.delayed here exercises the HasInteraction short-circuit, not a
// CanAccess arm.
func TestTryInteract_FollowOpDelayed_BothGatesGuard(t *testing.T) {
	s := newTestServer(t)
	s.currentTick = 0
	p, wait := makeInteractionPlayer(t, s, 100, 100, 0)
	defer wait()
	other, otherWait := makeInteractionPlayer(t, s, 101, 100, 0)
	defer otherWait()
	p.SetInteraction(InteractionEngine, other, 3, -1)
	p.delayed = true
	p.delayedUntil = 1

	defer func() {
		if r := recover(); r != nil {
			t.Errorf("tryInteract panicked under combined guard: %v", r)
		}
	}()

	got := p.tryInteract(false)
	if got {
		t.Errorf("tryInteract: got true, want false")
	}
}

func TestTryInteract_HasInteractionTrue_ProceedsToBranch1(t *testing.T) {
	s := newTestServer(t)
	s.scriptProvider = script.NewProvider()
	noopScript := &script.ScriptFile{
		Name:      "[opnpc1,_]",
		LookupKey: script.LookupKeyForType(script.TriggerOpNpc1, 7),
	}
	s.scriptProvider.Register(noopScript)

	p, wait := makeInteractionPlayer(t, s, 100, 100, 0)
	defer wait()
	npc := makeInteractionNpc(t, s, 1, 101, 100, 0) // adjacent — inOperableDistance requires dx or dz > 0
	npc.typ = &objtype.NpcType{ID: 7}
	npc.typeId = 7
	p.SetInteraction(InteractionEngine, npc, 1, -1)

	if !p.HasInteraction() {
		t.Fatal("test setup invalid: HasInteraction should be true for non-follow-op")
	}
	if !p.CanAccess() {
		t.Fatal("test setup invalid: CanAccess should be true")
	}

	got := p.tryInteract(false)
	if !got {
		t.Errorf("tryInteract: got false, want true (regression fence — guard must not break happy path)")
	}
}

// An item used on something has to be in the slot it was clicked in when the
// player gets there (Player.ts:1167-1173 @fba2f4a3). If it has gone — dropped,
// eaten, moved — the interaction ends without a script and without "Nothing
// interesting happens.".
func TestTryInteract_UsedItemHasToBeInItsSlot(t *testing.T) {
	const item, slot = 1511, 3
	for _, tc := range []struct {
		name string
		op   int
		inv  func(*inventory.Inventory)
		want bool
	}{
		{"still there", targetOpNpcU, func(inv *inventory.Inventory) { inv.Items[slot] = &inventory.Item{Id: item, Count: 1} }, true},
		{"gone", targetOpNpcU, func(*inventory.Inventory) {}, false},
		{"another item there", targetOpNpcU, func(inv *inventory.Inventory) { inv.Items[slot] = &inventory.Item{Id: 7, Count: 1} }, false},
		{"moved to another slot", targetOpNpcU, func(inv *inventory.Inventory) { inv.Items[slot+1] = &inventory.Item{Id: item, Count: 1} }, false},
		{"no item used", 1, func(*inventory.Inventory) {}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newTestServer(t)
			s.scriptProvider = script.NewProvider()
			for _, trigger := range []script.ServerTriggerType{script.TriggerOpNpcU, script.TriggerOpNpc1} {
				s.scriptProvider.Register(&script.ScriptFile{Name: "[op,_]", LookupKey: script.LookupKeyForType(trigger, 7)})
			}
			s.invTypes = &objtype.InvTypeConfigs{Inv: 93}
			p, wait := makeInteractionPlayer(t, s, 100, 100, 0)
			defer wait()
			npc := makeInteractionNpc(t, s, 1, 101, 100, 0)
			npc.typ = &objtype.NpcType{ID: 7}
			npc.typeId = 7
			inv := inventory.New(93, 28, inventory.StackNormal)
			tc.inv(inv)
			p.invs = map[int]*inventory.Inventory{93: inv}
			p.lastUseItem, p.lastUseSlot = item, slot
			p.SetInteraction(InteractionEngine, npc, tc.op, -1)

			if got := p.tryInteract(false); got != tc.want {
				t.Errorf("tryInteract = %v, want %v", got, tc.want)
			}
			if !tc.want && p.target != nil {
				t.Error("the interaction is still set")
			}
			if p.interacted != tc.want {
				t.Errorf("interacted = %v, want %v", p.interacted, tc.want)
			}
		})
	}
}
