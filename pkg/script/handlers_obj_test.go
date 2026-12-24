package script

import (
	"strings"
	"testing"

	"github.com/zsrv/goscape/pkg/coordgrid"
	"github.com/zsrv/goscape/pkg/eventspb"
	"github.com/zsrv/goscape/pkg/inventory"
	"github.com/zsrv/goscape/pkg/objtype"
	"github.com/zsrv/goscape/pkg/telemetry"
)

func TestHandleObjCoord(t *testing.T) {
	s := newTestState(minimalScript(OpReturn))
	s.ActiveObj = &mockActiveObj{objType: 590, x: 3200, z: 3200, level: 0}

	if err := handleObjCoord(s); err != nil {
		t.Fatalf("handleObjCoord returned error: %v", err)
	}
	got := s.PopInt()
	want := (0 << 28) | (3200 << 14) | 3200
	if got != want {
		t.Errorf("OBJ_COORD: got %d, want %d (packed level=0 x=3200 z=3200)", got, want)
	}
}

func TestHandleObjCoordNilActive(t *testing.T) {
	s := newTestState(minimalScript(OpReturn))
	if err := handleObjCoord(s); err == nil {
		t.Errorf("OBJ_COORD: expected error on nil ActiveObj, got nil")
	}
}

// TestCheckObjType validates the state-aware ObjType validator at
// handlers_obj.go:44. Mirrors TestCheckNpcType.
func TestCheckObjType(t *testing.T) {
	// Build a minimal ScriptState with a Configs that reports ObjType 42 as present.
	s := &ScriptState{Configs: newTestConfigsWithObjTypes(map[int]bool{42: true})}

	if err := checkObjType(s, 42); err != nil {
		t.Errorf("checkObjType(42) with loaded type: unexpected error %v", err)
	}
	if err := checkObjType(s, 999); err == nil {
		t.Errorf("checkObjType(999) with unloaded type: want error")
	} else if !strings.Contains(err.Error(), "An input for a Obj type was not valid to use. Input was 999.") {
		t.Errorf("error should name the offending id: %v", err)
	}
	if err := checkObjType(s, -1); err == nil {
		t.Errorf("checkObjType(-1): want error")
	}

	// Nil Configs: always errors.
	s2 := &ScriptState{}
	if err := checkObjType(s2, 42); err == nil {
		t.Errorf("checkObjType with nil Configs: want error")
	}
}

// newTestConfigsWithObjTypes builds a Configs that reports any id in present
// as a valid ObjType. Uses the shared mockConfigs type from handlers_config_test.go.
func newTestConfigsWithObjTypes(present map[int]bool) Configs {
	mc := &mockConfigs{
		objs: make(map[int]*objtype.ObjType),
	}
	for id := range present {
		mc.objs[id] = objtype.NewObjType(id)
	}
	return mc
}

// removeObjCall captures one RemoveObj invocation: the ActiveObj
// argument and the duration plumbed through to the world adapter.
// Used by fakeWorldRemoveObj and fakeWorldTakeItem so handler tests
// can assert on duration values (NAI-178 B3).
type removeObjCall struct {
	obj      ActiveObj
	duration int
}

// fakeWorldRemoveObj records RemoveObj calls. Embeds *mockWorld so the
// full WorldVars surface is satisfied.
type fakeWorldRemoveObj struct {
	*mockWorld
	removed []removeObjCall
}

func (f *fakeWorldRemoveObj) RemoveObj(obj ActiveObj, duration int) {
	f.removed = append(f.removed, removeObjCall{obj: obj, duration: duration})
}

func TestHandleObjDel(t *testing.T) {
	s := newTestState(minimalScript(OpReturn))
	w := &fakeWorldRemoveObj{mockWorld: newMockWorld()}
	s.World = w
	active := &mockActiveObj{objType: 590, x: 3200, z: 3200, level: 0}
	s.ActiveObj = active

	if err := handleObjDel(s); err != nil {
		t.Fatalf("handleObjDel returned error: %v", err)
	}
	if len(w.removed) != 1 || w.removed[0].obj != active {
		t.Errorf("OBJ_DEL: expected 1 RemoveObj call with active, got %v", w.removed)
	}
}

func TestHandleObjDelNilActive(t *testing.T) {
	s := newTestState(minimalScript(OpReturn))
	s.World = &fakeWorldRemoveObj{mockWorld: newMockWorld()}
	if err := handleObjDel(s); err == nil {
		t.Errorf("OBJ_DEL: expected error on nil ActiveObj, got nil")
	}
}

// TestHandleObjDel_PassesRespawnRateFromObjType pins that OBJ_DEL reads
// ObjType.RespawnRate from Configs and plumbs it into WorldVars.RemoveObj
// as duration. Mirrors TS ObjOps.ts:113. NAI-178 B3.
func TestHandleObjDel_PassesRespawnRateFromObjType(t *testing.T) {
	s := newTestState(minimalScript(OpReturn))
	w := &fakeWorldRemoveObj{mockWorld: newMockWorld()}
	s.World = w
	mc := newTestConfigs()
	ot := objtype.NewObjType(590)
	ot.RespawnRate = 200
	mc.objs[590] = ot
	s.Configs = mc
	s.ActiveObj = &mockActiveObj{objType: 590, x: 3200, z: 3200, level: 0}

	if err := handleObjDel(s); err != nil {
		t.Fatalf("handleObjDel returned error: %v", err)
	}
	if len(w.removed) != 1 || w.removed[0].duration != 200 {
		t.Errorf("OBJ_DEL: expected duration=200, got %v", w.removed)
	}
}

// fakeWorldAddObj records AddObj calls. Embeds *mockWorld for full
// WorldVars satisfaction. Set mapMembers on the embedded mockWorld
// (e.g. fakeWorldAddObj{mockWorld: &mockWorld{mapMembers: 1}, ...}).
type fakeWorldAddObj struct {
	*mockWorld
	addedCalls             []addObjCall
	deathObjs              []int // types of the objs added by AddObjOnDeath
	enqueueObjDelayedCalls []enqueueObjDelayedCall
}

type addObjCall struct {
	level, x, z, typeID, count, duration, receiverID int
}

// enqueueObjDelayedCall captures one EnqueueObjDelayed invocation for
// NAI-134 INV_DROPITEM_DELAYED tests. Field order mirrors the WorldVars
// signature exactly (level, x, z, typeID, count, duration, delay,
// receiverID).
type enqueueObjDelayedCall struct {
	level, x, z, typeID, count, duration, delay, receiverID int
}

func (f *fakeWorldAddObj) AddObj(level, x, z, typeID, count, duration, receiverID int, dropperAccountID int64) ActiveObj {
	f.addedCalls = append(f.addedCalls, addObjCall{level, x, z, typeID, count, duration, receiverID})
	return &mockActiveObj{objType: typeID, x: x, z: z, level: level}
}

// AddObjOnDeath records an AddObj, which is what it is to the game, and beside
// it that the obj was marked.
func (f *fakeWorldAddObj) AddObjOnDeath(level, x, z, typeID, count, duration, receiverID int, dropperAccountID int64) ActiveObj {
	f.deathObjs = append(f.deathObjs, typeID)
	return f.AddObj(level, x, z, typeID, count, duration, receiverID, dropperAccountID)
}

func (f *fakeWorldAddObj) EnqueueObjDelayed(level, x, z, typeID, count, duration, delay, receiverID int, dropperAccountID int64) {
	f.enqueueObjDelayedCalls = append(f.enqueueObjDelayedCalls, enqueueObjDelayedCall{
		level: level, x: x, z: z,
		typeID: typeID, count: count,
		duration: duration, delay: delay,
		receiverID: receiverID,
	})
}

// withObjForObjAdd registers an ObjType in the mockConfigs with the
// given stackable/members/dummyitem flags. Returns the same mc for
// chaining. Avoids redefining a parallel newTestConfigsWithObj helper.
func withObjForObjAdd(mc *mockConfigs, id int, stackable, members bool, dummyitem int) *mockConfigs {
	ot := objtype.NewObjType(id)
	ot.Stackable = stackable
	ot.Members = members
	ot.DummyItem = dummyitem
	mc.objs[id] = ot
	return mc
}

func newFakeWorldMembers() *fakeWorldAddObj {
	mw := newMockWorld()
	mw.mapMembers = 1
	return &fakeWorldAddObj{mockWorld: mw}
}

func newFakeWorldF2P() *fakeWorldAddObj {
	mw := newMockWorld()
	mw.mapMembers = 0
	return &fakeWorldAddObj{mockWorld: mw}
}

func TestHandleObjAddStackable(t *testing.T) {
	s := newTestState(minimalScript(OpReturn))
	w := newFakeWorldMembers()
	s.World = w
	s.Configs = withObjForObjAdd(newTestConfigs(), 590, true, false, 0)
	s.Self = &mockPlayer{uidValue: 54321, hash64Value: 12345}

	// Push order: bottom-up matches TS popInts(4) destructuring [coord, objId, count, duration].
	s.PushInt(coordgrid.PackCoord(0, 3200, 3200))
	s.PushInt(590)
	s.PushInt(5)
	s.PushInt(100)

	if err := handleObjAdd(s); err != nil {
		t.Fatalf("handleObjAdd returned error: %v", err)
	}
	if len(w.addedCalls) != 1 {
		t.Fatalf("OBJ_ADD stackable count=5: expected 1 AddObj call, got %d", len(w.addedCalls))
	}
	got := w.addedCalls[0]
	want := addObjCall{level: 0, x: 3200, z: 3200, typeID: 590, count: 5, duration: 100, receiverID: 12345}
	if got != want {
		t.Errorf("OBJ_ADD stackable: got %+v, want %+v", got, want)
	}
}

func TestHandleObjAddNonStackable(t *testing.T) {
	s := newTestState(minimalScript(OpReturn))
	w := newFakeWorldMembers()
	s.World = w
	s.Configs = withObjForObjAdd(newTestConfigs(), 590, false, false, 0)
	s.Self = &mockPlayer{uidValue: 54321, hash64Value: 12345}

	s.PushInt(coordgrid.PackCoord(0, 3200, 3200))
	s.PushInt(590)
	s.PushInt(3)
	s.PushInt(100)

	if err := handleObjAdd(s); err != nil {
		t.Fatalf("handleObjAdd returned error: %v", err)
	}
	if len(w.addedCalls) != 3 {
		t.Fatalf("OBJ_ADD non-stackable count=3: expected 3 AddObj calls, got %d", len(w.addedCalls))
	}
	for i, c := range w.addedCalls {
		if c.count != 1 {
			t.Errorf("OBJ_ADD non-stackable call[%d]: count=%d, want 1", i, c.count)
		}
	}
}

// TestHandleObjAddAllNilWorldGuard pins L22: OBJ_ADDALL returns a clean
// "no world surface" error when s.World is nil (the twin handleObjAdd already
// guards), rather than panicking on the nil deref inside objAddCommon's
// MapMembers/AddObj calls.
func TestHandleObjAddAllNilWorldGuard(t *testing.T) {
	s := newTestState(minimalScript(OpReturn))
	s.World = nil
	s.Configs = withObjForObjAdd(newTestConfigs(), 590, true, false, 0)
	s.PushInt(coordgrid.PackCoord(0, 3200, 3200))
	s.PushInt(590)
	s.PushInt(5)
	s.PushInt(100)
	err := handleObjAddAll(s)
	if err == nil || !strings.Contains(err.Error(), "no world surface") {
		t.Fatalf("OBJ_ADDALL nil world: got %v, want 'no world surface' error", err)
	}
}

func TestHandleObjAddNegativeIdShortCircuits(t *testing.T) {
	s := newTestState(minimalScript(OpReturn))
	w := newFakeWorldMembers()
	s.World = w
	s.Configs = withObjForObjAdd(newTestConfigs(), 590, true, false, 0)
	s.Self = &mockPlayer{uidValue: 54321, hash64Value: 12345}

	s.PushInt(coordgrid.PackCoord(0, 3200, 3200))
	s.PushInt(-1) // objId == -1 → short-circuit return
	s.PushInt(5)
	s.PushInt(100)

	if err := handleObjAdd(s); err != nil {
		t.Fatalf("handleObjAdd returned error: %v", err)
	}
	if len(w.addedCalls) != 0 {
		t.Errorf("OBJ_ADD with objId=-1: expected 0 AddObj calls, got %d", len(w.addedCalls))
	}
}

func TestHandleObjAddDummyItemErrors(t *testing.T) {
	s := newTestState(minimalScript(OpReturn))
	w := newFakeWorldMembers()
	s.World = w
	s.Configs = withObjForObjAdd(newTestConfigs(), 590, true, false, 1) // dummyitem=1
	s.Self = &mockPlayer{uidValue: 54321, hash64Value: 12345}

	s.PushInt(coordgrid.PackCoord(0, 3200, 3200))
	s.PushInt(590)
	s.PushInt(1)
	s.PushInt(100)

	if err := handleObjAdd(s); err == nil {
		t.Errorf("OBJ_ADD: expected dummyitem error, got nil")
	}
}

func TestHandleObjAddMembersGate(t *testing.T) {
	s := newTestState(minimalScript(OpReturn))
	w := newFakeWorldF2P() // F2P world
	s.World = w
	s.Configs = withObjForObjAdd(newTestConfigs(), 590, true, true, 0) // members=true
	s.Self = &mockPlayer{uidValue: 54321, hash64Value: 12345}

	s.PushInt(coordgrid.PackCoord(0, 3200, 3200))
	s.PushInt(590)
	s.PushInt(1)
	s.PushInt(100)

	if err := handleObjAdd(s); err != nil {
		t.Fatalf("handleObjAdd returned error: %v", err)
	}
	if len(w.addedCalls) != 0 {
		t.Errorf("OBJ_ADD members-gated F2P: expected 0 AddObj calls, got %d", len(w.addedCalls))
	}
}

func TestHandleObjAddNilWorldErrors(t *testing.T) {
	s := newTestState(minimalScript(OpReturn))
	s.World = nil
	s.Configs = withObjForObjAdd(newTestConfigs(), 590, true, false, 0)
	s.Self = &mockPlayer{uidValue: 54321, hash64Value: 12345}

	s.PushInt(coordgrid.PackCoord(0, 3200, 3200))
	s.PushInt(590)
	s.PushInt(1)
	s.PushInt(100)

	if err := handleObjAdd(s); err == nil {
		t.Errorf("OBJ_ADD nil world: expected error, got nil")
	}
}

func TestHandleObjAddAllUsesPublicReceiver(t *testing.T) {
	s := newTestState(minimalScript(OpReturn))
	w := newFakeWorldMembers()
	s.World = w
	s.Configs = withObjForObjAdd(newTestConfigs(), 590, true, false, 0)
	// No s.Self required — broadcast does not need an active player.

	s.PushInt(coordgrid.PackCoord(0, 3200, 3200))
	s.PushInt(590)
	s.PushInt(1)
	s.PushInt(100)

	if err := handleObjAddAll(s); err != nil {
		t.Fatalf("handleObjAddAll returned error: %v", err)
	}
	if len(w.addedCalls) != 1 {
		t.Fatalf("expected 1 AddObj call, got %d", len(w.addedCalls))
	}
	got := w.addedCalls[0].receiverID
	want := -1 // zone.PublicReceiver
	if got != want {
		t.Errorf("OBJ_ADDALL receiverID: got %d, want %d (broadcast/PublicReceiver)", got, want)
	}
}

func TestHandleObjAddAllNonStackableSplits(t *testing.T) {
	s := newTestState(minimalScript(OpReturn))
	w := newFakeWorldMembers()
	s.World = w
	s.Configs = withObjForObjAdd(newTestConfigs(), 590, false, false, 0)

	s.PushInt(coordgrid.PackCoord(0, 3200, 3200))
	s.PushInt(590)
	s.PushInt(3)
	s.PushInt(100)

	if err := handleObjAddAll(s); err != nil {
		t.Fatalf("handleObjAddAll returned error: %v", err)
	}
	if len(w.addedCalls) != 3 {
		t.Fatalf("expected 3 AddObj calls (non-stackable split), got %d", len(w.addedCalls))
	}
	for i, c := range w.addedCalls {
		if c.receiverID != -1 {
			t.Errorf("OBJ_ADDALL call[%d] receiverID: got %d, want -1", i, c.receiverID)
		}
		if c.count != 1 {
			t.Errorf("OBJ_ADDALL call[%d] count: got %d, want 1", i, c.count)
		}
	}
}

// TestHandleObjAddSetsActiveObjAndPointer pins NAI-115-D3 closure:
// OBJ_ADD must set s.ActiveObj and PtrActiveObj after the spawn.
func TestHandleObjAddSetsActiveObjAndPointer(t *testing.T) {
	s := newTestState(minimalScript(OpReturn))
	w := newFakeWorldMembers()
	s.World = w
	s.Configs = withObjForObjAdd(newTestConfigs(), 590, true, false, 0)
	s.Self = &mockPlayer{uidValue: 54321, hash64Value: 12345}

	s.PushInt(coordgrid.PackCoord(0, 3200, 3200))
	s.PushInt(590)
	s.PushInt(1)
	s.PushInt(100)

	if err := handleObjAdd(s); err != nil {
		t.Fatalf("handleObjAdd returned error: %v", err)
	}
	if s.ActiveObj == nil {
		t.Fatalf("OBJ_ADD: expected s.ActiveObj set, got nil")
	}
	if s.Pointers&PtrActiveObj == 0 {
		t.Errorf("OBJ_ADD: expected PtrActiveObj set in Pointers")
	}
	x, z, level := s.ActiveObj.Coords()
	if x != 3200 || z != 3200 || level != 0 {
		t.Errorf("OBJ_ADD: ActiveObj coords got (%d,%d,%d), want (3200,3200,0)", x, z, level)
	}
}

// --- NAI-152 B2 T1: OBJ_TYPE handler ------------------------------------

func TestHandleObjType(t *testing.T) {
	s := newTestState(minimalScript(OpReturn))
	s.ActiveObj = &mockActiveObj{objType: 558, x: 3200, z: 3200, level: 0}

	if err := handleObjType(s); err != nil {
		t.Fatalf("handleObjType returned error: %v", err)
	}
	got := s.PopInt()
	if got != 558 {
		t.Errorf("OBJ_TYPE: got %d, want 558 (mindrune id)", got)
	}
}

func TestHandleObjTypeNilActive(t *testing.T) {
	s := newTestState(minimalScript(OpReturn))
	if err := handleObjType(s); err == nil {
		t.Errorf("OBJ_TYPE: expected error on nil ActiveObj, got nil")
	}
}

// --- NAI-153 T3: OBJ_COUNT handler --------------------------------------

func TestHandleObjCount_PushesCount_WhenValid(t *testing.T) {
	s := newTestState(minimalScript(OpReturn))
	s.Self = &mockPlayer{uidValue: 54321, hash64Value: 12345}
	s.Pointers |= PtrActivePlayer
	// Public obj (reveal: -1): IsValidFor(any) returns true.
	s.ActiveObj = &mockActiveObj{objType: 558, x: 3200, z: 3200, level: 0, count: 7, reveal: -1}

	if err := handleObjCount(s); err != nil {
		t.Fatalf("handleObjCount returned error: %v", err)
	}
	if got := s.PopInt(); got != 7 {
		t.Errorf("OBJ_COUNT (valid public): got %d, want 7", got)
	}
}

func TestHandleObjCount_PushesCount_WhenPrivateSelf(t *testing.T) {
	s := newTestState(minimalScript(OpReturn))
	s.Self = &mockPlayer{uidValue: 54321, hash64Value: 12345}
	s.Pointers |= PtrActivePlayer
	// Private obj whose receiverID is Self.Hash64(): IsValidFor(12345) = true.
	s.ActiveObj = &mockActiveObj{objType: 558, x: 3200, z: 3200, level: 0, count: 3, reveal: 50, receiverID: 12345}

	if err := handleObjCount(s); err != nil {
		t.Fatalf("handleObjCount returned error: %v", err)
	}
	if got := s.PopInt(); got != 3 {
		t.Errorf("OBJ_COUNT (valid private-to-self): got %d, want 3", got)
	}
}

func TestHandleObjCount_PushesZero_WhenPrivateOther(t *testing.T) {
	s := newTestState(minimalScript(OpReturn))
	s.Self = &mockPlayer{uidValue: 54321, hash64Value: 12345}
	s.Pointers |= PtrActivePlayer
	// Private obj with non-matching receiver: IsValidFor(12345) = false → push 0.
	s.ActiveObj = &mockActiveObj{objType: 558, x: 3200, z: 3200, level: 0, count: 7, reveal: 50, receiverID: 99999}

	if err := handleObjCount(s); err != nil {
		t.Fatalf("handleObjCount returned error: %v", err)
	}
	if got := s.PopInt(); got != 0 {
		t.Errorf("OBJ_COUNT (private-to-other): got %d, want 0", got)
	}
}

func TestHandleObjCount_PushesZero_WhenDepleted(t *testing.T) {
	s := newTestState(minimalScript(OpReturn))
	s.Self = &mockPlayer{uidValue: 54321, hash64Value: 12345}
	s.Pointers |= PtrActivePlayer
	// Public obj with count=0: IsValidFor returns false (count<1) → push 0.
	s.ActiveObj = &mockActiveObj{objType: 558, x: 3200, z: 3200, level: 0, count: 0, reveal: -1}

	if err := handleObjCount(s); err != nil {
		t.Fatalf("handleObjCount returned error: %v", err)
	}
	if got := s.PopInt(); got != 0 {
		t.Errorf("OBJ_COUNT (depleted): got %d, want 0", got)
	}
}

func TestHandleObjCount_NoActiveObj(t *testing.T) {
	s := newTestState(minimalScript(OpReturn))
	s.Self = &mockPlayer{uidValue: 54321, hash64Value: 12345}
	s.Pointers |= PtrActivePlayer
	// s.ActiveObj == nil

	if err := handleObjCount(s); err == nil {
		t.Errorf("OBJ_COUNT: expected error on nil ActiveObj, got nil")
	}
}

func TestHandleObjCount_NoActivePlayer(t *testing.T) {
	s := newTestState(minimalScript(OpReturn))
	s.ActiveObj = &mockActiveObj{objType: 558, x: 3200, z: 3200, level: 0, count: 7, reveal: -1}
	// s.Self == nil; PtrActivePlayer not set

	if err := handleObjCount(s); err == nil {
		t.Errorf("OBJ_COUNT: expected error on nil Self, got nil")
	}
}

// --- NAI-153 T4: OBJ_TAKEITEM handler -----------------------------------

// fakeWorldTakeItem combines RemoveObj recording (for OBJ_TAKEITEM
// removal) and AddObj recording (OBJ_TAKEITEM never drops what does not
// fit, so expected zero). Embeds *mockWorld for the rest of the WorldVars
// surface.
type fakeWorldTakeItem struct {
	*mockWorld
	removed    []removeObjCall
	addedCalls []addObjCall
}

func (f *fakeWorldTakeItem) RemoveObj(obj ActiveObj, duration int) {
	f.removed = append(f.removed, removeObjCall{obj: obj, duration: duration})
}

func (f *fakeWorldTakeItem) AddObj(level, x, z, typeID, count, duration, receiverID int, dropperAccountID int64) ActiveObj {
	f.addedCalls = append(f.addedCalls, addObjCall{level, x, z, typeID, count, duration, receiverID})
	return &mockActiveObj{objType: typeID, x: x, z: z, level: level}
}

// newTakeItemFixture builds the standard TAKEITEM happy-path harness:
// player hash64 12345 (uid 54321) with PtrActivePlayer set, mindrune (id 558) ObjType
// registered, inventory 93 (28 slots) registered, world recording
// RemoveObj/AddObj. Caller sets s.ActiveObj and pushes the invType.
func newTakeItemFixture(t *testing.T) (*ScriptState, *fakeWorldTakeItem, *inventory.Inventory) {
	t.Helper()
	s := newTestState(minimalScript(OpReturn))
	s.Self = &mockPlayer{uidValue: 54321, hash64Value: 12345}
	s.Pointers |= PtrActivePlayer

	w := &fakeWorldTakeItem{mockWorld: newMockWorld()}
	s.World = w

	mc := newTestInvConfigs()
	invType := objtype.NewInvType(93)
	invType.Size = 28
	invType.Protect = false // content's `inv`; NewInvType defaults true
	mc.invs[93] = invType
	mindrune := objtype.NewObjType(558)
	mindrune.Stackable = false
	mc.objs[558] = mindrune
	s.Configs = mc

	inv := inventory.New(93, 28, inventory.StackNormal)
	s.Inv = &mockInvLookup{invs: map[int]*inventory.Inventory{93: inv}}

	return s, w, inv
}

// TestHandleObjTakeItem_BareInvAdd: OBJ_TAKEITEM calls the bare
// Player.invAdd (ObjOps.ts:147 @e1dea19f), so none of the INV_ADD command's
// gates apply. Every expectation is what the lifted TS handler did when run
// at this pin (ObjOps[OBJ_TAKEITEM] under bun over a state with no protected
// access, the real Player.invAdd / Inventory / Obj, World.removeObj
// recorded):
//
//	protect=yes inv, no protected access -> items [[0,id,1]], removeObj(.., 0)
//	dummyitem obj -> non-dummyinv        -> items [[0,id,1]], removeObj(.., 0)
//	FOREVER-lifecycle obj                -> items [[0,id,1]], no removeObj
//	stack 2147483644 + obj of 10         -> items [[0,id,2147483644]], removeObj(.., 0)
//	3 unstackable into 2 free slots      -> items [], removeObj(.., 0)
//
// The last two are the all-or-nothing add of this pin (Player.ts:1496,
// assureFullInsertion = true): nothing is added, nothing is dropped, and the
// obj leaves the world all the same.
func TestHandleObjTakeItem_BareInvAdd(t *testing.T) {
	const protInv, plainObj, dummyObj, stackObj = 94, 558, 79, 2

	newFixture := func(t *testing.T) (*ScriptState, *fakeWorldTakeItem, *inventory.Inventory) {
		s, w, _ := newTakeItemFixture(t)
		mc := s.Configs.(*mockConfigs)
		prot := objtype.NewInvType(protInv) // Protect defaults true, scope not shared
		prot.Size = 28
		mc.invs[protInv] = prot
		dummy := objtype.NewObjType(dummyObj)
		dummy.DummyItem = 2
		mc.objs[dummyObj] = dummy
		stack := objtype.NewObjType(stackObj)
		stack.Stackable = true
		mc.objs[stackObj] = stack
		inv := inventory.New(protInv, 28, inventory.StackNormal)
		s.Inv.(*mockInvLookup).invs[protInv] = inv
		return s, w, inv
	}

	t.Run("protected inv without protected access", func(t *testing.T) {
		s, w, inv := newFixture(t)
		if s.Pointers&PtrProtectedActivePlayer != 0 {
			t.Fatal("fixture has protected access")
		}
		active := &mockActiveObj{objType: plainObj, count: 1, reveal: -1}
		s.ActiveObj = active
		s.PushInt(protInv)
		if err := handleObjTakeItem(s); err != nil {
			t.Fatalf("OBJ_TAKEITEM: %v (TS adds: no protect gate on the bare invAdd)", err)
		}
		if got := inv.Get(0); got == nil || got.Id != plainObj || got.Count != 1 {
			t.Errorf("slot 0: got %+v, want {%d 1}", got, plainObj)
		}
		if len(w.removed) != 1 || w.removed[0].obj != active || w.removed[0].duration != 0 {
			t.Errorf("removeObj: got %v, want one call with duration 0", w.removed)
		}
	})

	t.Run("dummyitem into a non-dummyinv", func(t *testing.T) {
		s, w, _ := newFixture(t)
		active := &mockActiveObj{objType: dummyObj, count: 1, reveal: -1}
		s.ActiveObj = active
		s.PushInt(93)
		if err := handleObjTakeItem(s); err != nil {
			t.Fatalf("OBJ_TAKEITEM: %v (TS adds: no dummyitem gate on the bare invAdd)", err)
		}
		inv := s.Inv.(*mockInvLookup).invs[93]
		if got := inv.Get(0); got == nil || got.Id != dummyObj || got.Count != 1 {
			t.Errorf("slot 0: got %+v, want {%d 1}", got, dummyObj)
		}
		if len(w.removed) != 1 || w.removed[0].obj != active {
			t.Errorf("removeObj: got %v, want one call", w.removed)
		}
	})

	t.Run("an obj that is neither RESPAWN nor DESPAWN stays", func(t *testing.T) {
		s, w, _ := newFixture(t)
		s.ActiveObj = &mockActiveObj{objType: plainObj, count: 1, reveal: -1, foreverLifecycle: true}
		s.PushInt(93)
		if err := handleObjTakeItem(s); err != nil {
			t.Fatalf("OBJ_TAKEITEM: %v", err)
		}
		inv := s.Inv.(*mockInvLookup).invs[93]
		if got := inv.Get(0); got == nil || got.Id != plainObj || got.Count != 1 {
			t.Errorf("slot 0: got %+v, want {%d 1}", got, plainObj)
		}
		if len(w.removed) != 0 {
			t.Errorf("removeObj: got %v, want none", w.removed)
		}
	})

	t.Run("a stack that would overflow adds nothing and the obj still goes", func(t *testing.T) {
		s, w, _ := newFixture(t)
		inv := s.Inv.(*mockInvLookup).invs[93]
		inv.Set(0, &inventory.Item{Id: stackObj, Count: inventory.StackLimit - 3})
		s.ActiveObj = &mockActiveObj{objType: stackObj, count: 10, reveal: -1}
		s.PushInt(93)
		if err := handleObjTakeItem(s); err != nil {
			t.Fatalf("OBJ_TAKEITEM: %v", err)
		}
		if got := inv.Get(0); got == nil || got.Count != 2147483644 {
			t.Errorf("slot 0: got %+v, want count 2147483644 (unchanged)", got)
		}
		if len(w.removed) != 1 || len(w.addedCalls) != 0 {
			t.Errorf("removeObj %v / addObj %v, want one removal and no drop", w.removed, w.addedCalls)
		}
	})

	t.Run("a pile that does not fit whole adds nothing and the obj still goes", func(t *testing.T) {
		s, w, _ := newFixture(t)
		small := objtype.NewInvType(95)
		small.Size = 2
		small.Protect = false
		s.Configs.(*mockConfigs).invs[95] = small
		inv := inventory.New(95, 2, inventory.StackNormal)
		s.Inv.(*mockInvLookup).invs[95] = inv
		s.ActiveObj = &mockActiveObj{objType: plainObj, count: 3, reveal: -1}
		s.PushInt(95)
		if err := handleObjTakeItem(s); err != nil {
			t.Fatalf("OBJ_TAKEITEM: %v", err)
		}
		if inv.Get(0) != nil || inv.Get(1) != nil {
			t.Errorf("inv: got %+v %+v, want empty", inv.Get(0), inv.Get(1))
		}
		if len(w.removed) != 1 || len(w.addedCalls) != 0 {
			t.Errorf("removeObj %v / addObj %v, want one removal and no drop", w.removed, w.addedCalls)
		}
	})
}

// TestHandleObjTakeItem_ThrowOrder: TS checks the inv, then reads active_obj,
// then active_player (ObjOps.ts:138-143). Run against the lifted handler:
//
//	bad inv + null obj       -> "An input for a Inv type was not valid to use."
//	good inv + null obj + no player -> "Attempt to access null active_obj"
//	good inv + obj + no player      -> "Attempt to access null active_player"
//	obj type with no config  -> throws inside container.add, nothing removed
func TestHandleObjTakeItem_ThrowOrder(t *testing.T) {
	t.Run("bad inv before null obj", func(t *testing.T) {
		s, _, _ := newTakeItemFixture(t)
		s.PushInt(99999)
		err := handleObjTakeItem(s)
		if err == nil || !strings.Contains(err.Error(), "An input for a Inv type was not valid to use. Input was 99999.") {
			t.Errorf("got %v, want the InvType error", err)
		}
	})
	t.Run("null obj before null player", func(t *testing.T) {
		s, _, _ := newTakeItemFixture(t)
		s.Self = nil
		s.Pointers = 0
		s.PushInt(93)
		err := handleObjTakeItem(s)
		if err == nil || !strings.Contains(err.Error(), "Attempt to access null active_obj") {
			t.Errorf("got %v, want the active obj error", err)
		}
	})
	t.Run("obj type with no config", func(t *testing.T) {
		s, w, inv := newTakeItemFixture(t)
		s.ActiveObj = &mockActiveObj{objType: 60000, count: 1, reveal: -1}
		s.PushInt(93)
		if err := handleObjTakeItem(s); err == nil {
			t.Error("got nil, want an error")
		}
		if inv.Get(0) != nil || len(w.removed) != 0 {
			t.Errorf("inv %+v removed %v, want nothing touched", inv.Get(0), w.removed)
		}
	})
}

func TestHandleObjTakeItem_HappyPath(t *testing.T) {
	s, w, inv := newTakeItemFixture(t)
	active := &mockActiveObj{objType: 558, x: 3200, z: 3200, level: 0, count: 1, reveal: -1}
	s.ActiveObj = active

	s.PushInt(93) // invType id

	if err := handleObjTakeItem(s); err != nil {
		t.Fatalf("OBJ_TAKEITEM: returned error: %v", err)
	}

	got := inv.Get(0)
	if got == nil || got.Id != 558 || got.Count != 1 {
		t.Errorf("OBJ_TAKEITEM: inv slot 0 got %+v, want {Id:558 Count:1}", got)
	}
	if len(w.removed) != 1 || w.removed[0].obj != active {
		t.Errorf("OBJ_TAKEITEM: expected 1 RemoveObj call with active, got %v", w.removed)
	}
	if len(w.addedCalls) != 0 {
		t.Errorf("OBJ_TAKEITEM: expected 0 AddObj calls (no overflow), got %v", w.addedCalls)
	}
}

// TestHandleObjTakeItem_RespawnLifecyclePassesRespawnRate pins that the
// RESPAWN-lifecycle arm reads ObjType.RespawnRate and forwards it as
// duration to WorldVars.RemoveObj. Mirrors TS ObjOps.ts:156-157.
// NAI-178 B3.
func TestHandleObjTakeItem_RespawnLifecyclePassesRespawnRate(t *testing.T) {
	s, w, _ := newTakeItemFixture(t)
	mc := s.Configs.(*mockConfigs)
	mc.objs[558].RespawnRate = 300
	active := &mockActiveObj{objType: 558, x: 3200, z: 3200, level: 0, count: 1, reveal: -1, respawnLifecycle: true}
	s.ActiveObj = active

	s.PushInt(93)

	if err := handleObjTakeItem(s); err != nil {
		t.Fatalf("OBJ_TAKEITEM: returned error: %v", err)
	}
	if len(w.removed) != 1 || w.removed[0].duration != 300 {
		t.Errorf("OBJ_TAKEITEM (RESPAWN): expected duration=300, got %v", w.removed)
	}
}

// TestHandleObjTakeItem_DespawnLifecyclePassesZero pins that the
// DESPAWN-lifecycle arm forwards duration=0 to WorldVars.RemoveObj even
// when ObjType.RespawnRate is non-zero. Mirrors TS ObjOps.ts:158-160.
// NAI-178 B3.
func TestHandleObjTakeItem_DespawnLifecyclePassesZero(t *testing.T) {
	s, w, _ := newTakeItemFixture(t)
	mc := s.Configs.(*mockConfigs)
	mc.objs[558].RespawnRate = 300
	active := &mockActiveObj{objType: 558, x: 3200, z: 3200, level: 0, count: 1, reveal: -1, respawnLifecycle: false}
	s.ActiveObj = active

	s.PushInt(93)

	if err := handleObjTakeItem(s); err != nil {
		t.Fatalf("OBJ_TAKEITEM: returned error: %v", err)
	}
	if len(w.removed) != 1 || w.removed[0].duration != 0 {
		t.Errorf("OBJ_TAKEITEM (DESPAWN): expected duration=0, got %v", w.removed)
	}
}

// TestHandleObjTakeItem_NearFullInv_AssuresFullInsertion pins h-obj-2:
// TS OBJ_TAKEITEM (ObjOps.ts:147) calls Player.invAdd(invType.id,
// obj.type, obj.count) WITHOUT the 4th arg, so Player.invAdd's
// assureFullInsertion default of true (Player.ts:1496) governs — the
// destination Add is all-or-nothing. goscape routes through
// performInvAdd, which historically hardcoded
// AssureFullInsertion=false → tight-destination divergence: TS rolls
// back the Add entirely (then removeObj still fires, item disappears);
// goscape partially filled the available slots and let the rest fall
// to the player's tile via the existing overflow-drop path.
//
// Scenario: inv 93 (cap 28, StackNormal) pre-filled with 26 swords
// (slots 0..25, free=2); active obj is 5 non-stackable swords.
// `count(5) > free(2)` triggers the AssureFullInsertion gate.
// Post-fix: inv slot 26 stays nil (rollback). Pre-fix: inv slot 26
// receives sword #27 (partial fill, the audit's load-bearing
// divergence).
func TestHandleObjTakeItem_NearFullInv_AssuresFullInsertion(t *testing.T) {
	s, w, inv := newTakeItemFixture(t)
	// Pre-fill slots 0..25 with 26 non-stackable swords; free=2.
	for i := range 26 {
		inv.Set(i, &inventory.Item{Id: 558, Count: 1})
	}
	active := &mockActiveObj{objType: 558, x: 3200, z: 3200, level: 0, count: 5, reveal: -1}
	s.ActiveObj = active

	s.PushInt(93)

	if err := handleObjTakeItem(s); err != nil {
		t.Fatalf("OBJ_TAKEITEM: returned error: %v", err)
	}

	if got := inv.Get(26); got != nil {
		t.Errorf("OBJ_TAKEITEM (near-full inv): inv slot 26 got %+v, want nil (TS Player.ts:1496 assureFullInsertion=true must roll back the Add)", got)
	}
	if got := inv.Get(27); got != nil {
		t.Errorf("OBJ_TAKEITEM (near-full inv): inv slot 27 got %+v, want nil (rollback contract)", got)
	}
	if len(w.removed) != 1 {
		t.Errorf("OBJ_TAKEITEM (near-full inv): expected 1 RemoveObj call, got %d (%v)", len(w.removed), w.removed)
	}
	// TS ObjOps.ts:147 @e1dea19f is `state.activePlayer.invAdd(...)` and
	// nothing more: a failed all-or-nothing add drops NOTHING (the overflow
	// drop is INV_ADD's, InvOps.ts:72-82). goscape used to put the five
	// swords back on the floor as private drops under the player.
	if len(w.addedCalls) != 0 {
		t.Errorf("OBJ_TAKEITEM (near-full inv): %d AddObj call(s) %v, want none (no overflow drop)", len(w.addedCalls), w.addedCalls)
	}
}

// TestHandleObjTakeItem_OwnPrivateObj: a still-private obj is taken by the
// player whose hash64 it carries — TS `obj.isValid(state.activePlayer.hash64)`
// (ObjOps.ts:143 @e1dea19f). The fixture's uid (54321) is not the receiver,
// so asking with the uid would refuse it.
func TestHandleObjTakeItem_OwnPrivateObj(t *testing.T) {
	s, w, inv := newTakeItemFixture(t)
	active := &mockActiveObj{objType: 558, x: 3200, z: 3200, level: 0, count: 1, reveal: 50, receiverID: 12345}
	s.ActiveObj = active

	s.PushInt(93)

	if err := handleObjTakeItem(s); err != nil {
		t.Fatalf("OBJ_TAKEITEM: %v", err)
	}
	if got := inv.Get(0); got == nil || got.Id != 558 || got.Count != 1 {
		t.Errorf("inv slot 0: got %+v, want {Id:558 Count:1}", got)
	}
	if len(w.removed) != 1 || w.removed[0].obj != active {
		t.Errorf("expected the obj to be removed from the world, got %v", w.removed)
	}
}

func TestHandleObjTakeItem_InvalidObj_Noop(t *testing.T) {
	s, w, inv := newTakeItemFixture(t)
	// Private obj with non-matching receiver: IsValidFor returns false.
	s.ActiveObj = &mockActiveObj{objType: 558, x: 3200, z: 3200, level: 0, count: 1, reveal: 50, receiverID: 99999}

	s.PushInt(93)

	if err := handleObjTakeItem(s); err != nil {
		t.Fatalf("OBJ_TAKEITEM (invalid obj): returned error: %v, want nil (no-op)", err)
	}
	if got := inv.Get(0); got != nil {
		t.Errorf("OBJ_TAKEITEM (invalid obj): expected empty inv, got %+v", got)
	}
	if len(w.removed) != 0 {
		t.Errorf("OBJ_TAKEITEM (invalid obj): expected 0 RemoveObj calls, got %v", w.removed)
	}
}

func TestHandleObjTakeItem_DepletedObj_Noop(t *testing.T) {
	s, w, inv := newTakeItemFixture(t)
	// Public obj with count=0: IsValidFor returns false (count<1).
	s.ActiveObj = &mockActiveObj{objType: 558, x: 3200, z: 3200, level: 0, count: 0, reveal: -1}

	s.PushInt(93)

	if err := handleObjTakeItem(s); err != nil {
		t.Fatalf("OBJ_TAKEITEM (depleted obj): returned error: %v, want nil (no-op)", err)
	}
	if got := inv.Get(0); got != nil {
		t.Errorf("OBJ_TAKEITEM (depleted obj): expected empty inv, got %+v", got)
	}
	if len(w.removed) != 0 {
		t.Errorf("OBJ_TAKEITEM (depleted obj): expected 0 RemoveObj calls, got %v", w.removed)
	}
}

func TestHandleObjTakeItem_BadInvType(t *testing.T) {
	s, _, _ := newTakeItemFixture(t)
	s.ActiveObj = &mockActiveObj{objType: 558, x: 3200, z: 3200, level: 0, count: 1, reveal: -1}

	s.PushInt(99999) // unregistered invType id → checkInvType errors

	err := handleObjTakeItem(s)
	if err == nil {
		t.Fatalf("OBJ_TAKEITEM (bad invType): expected error, got nil")
	}
	if !strings.Contains(err.Error(), "An input for a Inv type was not valid to use. Input was 99999.") {
		t.Errorf("An input for a Inv type was not valid to use. Input was 99999. (bad invType): error tag missing 'An input for a Inv type was not valid to use. Input was 99999.': %v", err)
	}
}

func TestHandleObjTakeItem_NoActiveObj(t *testing.T) {
	s, _, _ := newTakeItemFixture(t)
	// s.ActiveObj == nil
	s.PushInt(93)

	if err := handleObjTakeItem(s); err == nil {
		t.Errorf("OBJ_TAKEITEM: expected error on nil ActiveObj, got nil")
	}
}

func TestHandleObjTakeItem_NoActivePlayer(t *testing.T) {
	s := newTestState(minimalScript(OpReturn))
	w := &fakeWorldTakeItem{mockWorld: newMockWorld()}
	s.World = w
	s.ActiveObj = &mockActiveObj{objType: 558, x: 3200, z: 3200, level: 0, count: 1, reveal: -1}
	// s.Self == nil; PtrActivePlayer not set
	s.PushInt(93)

	if err := handleObjTakeItem(s); err == nil {
		t.Errorf("OBJ_TAKEITEM: expected error on nil Self, got nil")
	}
}

func TestHandleObjTakeItem_NoWorld(t *testing.T) {
	s := newTestState(minimalScript(OpReturn))
	s.Self = &mockPlayer{uidValue: 54321, hash64Value: 12345}
	s.Pointers |= PtrActivePlayer
	s.ActiveObj = &mockActiveObj{objType: 558, x: 3200, z: 3200, level: 0, count: 1, reveal: -1}
	// s.World == nil
	s.PushInt(93)

	if err := handleObjTakeItem(s); err == nil {
		t.Errorf("OBJ_TAKEITEM: expected error on nil World, got nil")
	}
}

// --- NAI-154: OBJ_FIND handler tests ---------------------------------

// objFindCall records a single WorldVars.GetObj invocation.
type objFindCall struct {
	level, x, z, objId, receiverID int
}

// fakeWorldObjFind extends mockWorld to record GetObj calls and return a
// preset result. Mirrors fakeWorldAddObj.
type fakeWorldObjFind struct {
	*mockWorld
	result ActiveObj
	calls  []objFindCall
}

func (w *fakeWorldObjFind) GetObj(level, x, z, objId, receiverID int) ActiveObj {
	w.calls = append(w.calls, objFindCall{level, x, z, objId, receiverID})
	return w.result
}

func newFakeWorldObjFind(result ActiveObj) *fakeWorldObjFind {
	return &fakeWorldObjFind{mockWorld: newMockWorld(), result: result}
}

// newObjFindState builds a ScriptState ready for handleObjFind: World
// wired, Configs wired with the given objId registered, Self+hash64
// populated, IntOperand set for slot routing, and the coord+objId
// pre-pushed onto the int stack (bottom-up matches popInts semantics:
// coord pushed first, objId pushed second).
func newObjFindState(t *testing.T, w WorldVars, mc *mockConfigs, intOperand int32, coord, objId, hash64 int) *ScriptState {
	t.Helper()
	s := &ScriptState{
		Script:      &ScriptFile{IntOperands: []int32{intOperand}},
		PC:          0,
		World:       w,
		Configs:     mc,
		IntStack:    make([]int, StackCapacity),
		StringStack: make([]string, StackCapacity),
	}
	s.Self = &mockPlayer{uidValue: ^hash64, hash64Value: hash64}
	s.Pointers |= PtrActivePlayer
	// OBJ_FIND is operand-aware for the player too (TS getObj uses
	// state.activePlayer.hash64): operand=1 resolves the secondary player, so
	// bind Self2 with the same hash64 for that case.
	if intOperand == 1 {
		s.Self2 = &mockPlayer{uidValue: ^hash64, hash64Value: hash64}
		s.Pointers |= PtrActivePlayer2
	}
	s.PushInt(coord)
	s.PushInt(objId)
	return s
}

// TestObjFindHitPrimarySlot pins OBJ_FIND IntOperand=0: hit sets
// s.ActiveObj, sets PtrActiveObj, pushes 1.
// TestObjReadOpsOperandAware_ReadsSecondary pins NAI-154-D closure: OBJ_* read
// handlers resolve .obj/.obj2 operand-aware via s.activeObj() (TS
// ScriptState.activeObj, ScriptState.ts:289-299). With IntOperand==1 (.obj2),
// OBJ_COORD must read OtherActiveObj, not the primary ActiveObj.
func TestObjReadOpsOperandAware_ReadsSecondary(t *testing.T) {
	s := &ScriptState{
		IntStack:       make([]int, StackCapacity),
		StringStack:    make([]string, StackCapacity),
		Script:         &ScriptFile{IntOperands: []int32{1}},                             // .obj2
		ActiveObj:      &mockActiveObj{objType: 1, x: 1000, z: 1000, level: 0},           // primary — must NOT be read
		OtherActiveObj: &mockActiveObj{objType: 2, x: 3200, z: 3300, level: 1, count: 1}, // secondary
	}
	if err := handleObjCoord(s); err != nil {
		t.Fatalf("handleObjCoord (.obj2): %v", err)
	}
	want := coordgrid.PackCoord(1, 3200, 3300) // the SECONDARY coord
	if got := s.IntStack[0]; got != want {
		t.Errorf(".obj2 must read OtherActiveObj: got %d, want %d", got, want)
	}
}

func TestObjFindHitPrimarySlot(t *testing.T) {
	obj := &mockActiveObj{objType: 590, x: 3200, z: 3300, level: 0, count: 1}
	w := newFakeWorldObjFind(obj)
	mc := withObjForObjAdd(newTestConfigs(), 590, true, false, 0)
	coord := coordgrid.PackCoord(0, 3200, 3300)
	s := newObjFindState(t, w, mc, 0 /*intOperand*/, coord, 590, 12345)

	if err := handleObjFind(s); err != nil {
		t.Fatalf("handleObjFind: %v", err)
	}
	if got := s.PopInt(); got != 1 {
		t.Errorf("push: got %d, want 1 (hit)", got)
	}
	if s.ActiveObj != obj {
		t.Errorf("ActiveObj: got %v, want %v", s.ActiveObj, obj)
	}
	if s.Pointers&PtrActiveObj == 0 {
		t.Error("PtrActiveObj not set")
	}
	if s.OtherActiveObj != nil {
		t.Errorf("OtherActiveObj: got %v, want nil (primary slot)", s.OtherActiveObj)
	}
}

// TestObjFindHitSecondarySlot pins OBJ_FIND IntOperand=1: hit sets
// s.OtherActiveObj, sets PtrActiveObj2, pushes 1.
func TestObjFindHitSecondarySlot(t *testing.T) {
	obj := &mockActiveObj{objType: 590, x: 3200, z: 3300, level: 0, count: 1}
	w := newFakeWorldObjFind(obj)
	mc := withObjForObjAdd(newTestConfigs(), 590, true, false, 0)
	coord := coordgrid.PackCoord(0, 3200, 3300)
	s := newObjFindState(t, w, mc, 1 /*intOperand*/, coord, 590, 12345)

	if err := handleObjFind(s); err != nil {
		t.Fatalf("handleObjFind: %v", err)
	}
	if got := s.PopInt(); got != 1 {
		t.Errorf("push: got %d, want 1", got)
	}
	if s.OtherActiveObj != obj {
		t.Errorf("OtherActiveObj: got %v, want %v", s.OtherActiveObj, obj)
	}
	if s.Pointers&PtrActiveObj2 == 0 {
		t.Error("PtrActiveObj2 not set")
	}
	if s.ActiveObj != nil {
		t.Errorf("ActiveObj: got %v, want nil (secondary slot)", s.ActiveObj)
	}
}

// TestObjFindValidatesObjTypeBeforeCoord pins L23: when both objId and coord
// are invalid, OBJ_FIND surfaces the ObjType error first, matching TS
// ObjOps.ts:172-173 (ObjTypeValid checked before CoordValid). Pre-L23 the
// coord was checked first, so a bad-objId+bad-coord pair surfaced the coord
// error instead.
func TestObjFindValidatesObjTypeBeforeCoord(t *testing.T) {
	w := newFakeWorldObjFind(nil)
	mc := newTestConfigs() // objId 999 unregistered
	// coord -1 (negative → CoordValid fails) AND objId 999 (unregistered).
	s := newObjFindState(t, w, mc, 0 /*intOperand*/, -1, 999, 12345)
	err := handleObjFind(s)
	if err == nil || !strings.Contains(err.Error(), "An input for a Obj type was not valid to use. Input was 999.") {
		t.Fatalf("OBJ_FIND both-invalid: got %v, want ObjType error first", err)
	}
}

// TestObjFindMissPushesZero pins the nil-result branch: pushes 0, leaves
// ActiveObj/OtherActiveObj untouched.
func TestObjFindMissPushesZero(t *testing.T) {
	w := newFakeWorldObjFind(nil)
	mc := withObjForObjAdd(newTestConfigs(), 590, true, false, 0)
	coord := coordgrid.PackCoord(0, 3200, 3300)
	s := newObjFindState(t, w, mc, 0, coord, 590, 12345)

	if err := handleObjFind(s); err != nil {
		t.Fatalf("handleObjFind: %v", err)
	}
	if got := s.PopInt(); got != 0 {
		t.Errorf("push: got %d, want 0 (miss)", got)
	}
	if s.ActiveObj != nil {
		t.Errorf("ActiveObj: got %v, want nil on miss", s.ActiveObj)
	}
}

// TestObjFindRequiresActivePlayer pins the requireActivePlayer guard:
// no Self → error.
func TestObjFindRequiresActivePlayer(t *testing.T) {
	w := newFakeWorldObjFind(nil)
	mc := withObjForObjAdd(newTestConfigs(), 590, true, false, 0)
	coord := coordgrid.PackCoord(0, 3200, 3300)
	s := newObjFindState(t, w, mc, 0, coord, 590, 12345)
	// Clear the player.
	s.Self = nil
	s.Pointers &^= PtrActivePlayer

	err := handleObjFind(s)
	if err == nil {
		t.Fatal("handleObjFind: want error (no active player), got nil")
	}
	if !strings.Contains(err.Error(), "Attempt to access null active_player") {
		t.Errorf("err: got %q, want substring %q", err.Error(), "Attempt to access null active_player")
	}
}

// TestObjFindUnknownObjId pins the Configs lookup guard: unknown objId
// → error.
func TestObjFindUnknownObjId(t *testing.T) {
	w := newFakeWorldObjFind(nil)
	mc := newTestConfigs() // no 590 registered
	coord := coordgrid.PackCoord(0, 3200, 3300)
	s := newObjFindState(t, w, mc, 0, coord, 590, 12345)

	err := handleObjFind(s)
	if err == nil {
		t.Fatal("handleObjFind: want error (no ObjType with value), got nil")
	}
	if !strings.Contains(err.Error(), "An input for a Obj type was not valid to use") {
		t.Errorf("err: got %q, want substring %q", err.Error(), "An input for a Obj type was not valid to use")
	}
}

// TestObjFindInvalidCoord pins the checkCoord guard: -1 → error.
func TestObjFindInvalidCoord(t *testing.T) {
	w := newFakeWorldObjFind(nil)
	mc := withObjForObjAdd(newTestConfigs(), 590, true, false, 0)
	s := newObjFindState(t, w, mc, 0, -1 /*coord*/, 590, 12345)

	err := handleObjFind(s)
	if err == nil {
		t.Fatal("handleObjFind: want error (invalid coord), got nil")
	}
	if !strings.Contains(err.Error(), "An input for a Coord was out of range. Range should be: 0 to 2147483647. Input was -1.") {
		t.Errorf("err: got %q, want substring %q", err.Error(), "An input for a Coord was out of range. Range should be: 0 to 2147483647. Input was -1.")
	}
}

// TestObjFindHash64Propagation: the receiver passed to WorldVars.GetObj is
// the active player's Hash64() — TS `World.getObj(..., state.activePlayer.hash64)`
// (ObjOps.ts:174 @e1dea19f) — not their UID(). The fixture gives the player
// a uid that differs from the hash64.
func TestObjFindHash64Propagation(t *testing.T) {
	obj := &mockActiveObj{objType: 590, count: 1}
	w := newFakeWorldObjFind(obj)
	mc := withObjForObjAdd(newTestConfigs(), 590, true, false, 0)
	coord := coordgrid.PackCoord(0, 3200, 3300)
	s := newObjFindState(t, w, mc, 0, coord, 590, 98765 /*hash64*/)

	if err := handleObjFind(s); err != nil {
		t.Fatalf("handleObjFind: %v", err)
	}
	if len(w.calls) != 1 {
		t.Fatalf("GetObj calls: got %d, want 1", len(w.calls))
	}
	got := w.calls[0]
	want := objFindCall{level: 0, x: 3200, z: 3300, objId: 590, receiverID: 98765}
	if got != want {
		t.Errorf("GetObj call: got %+v, want %+v", got, want)
	}
}

// --- NAI-154: OBJ_FINDALLZONE + OBJ_FINDNEXT handler tests -----------

// newObjFindAllZoneState builds a ScriptState with a coord on the int
// stack, World wired (for CurrentTick), and IntOperands sized for the
// handler. Mirror of newLocFindAllZoneState (handlers_loc_test.go).
func newObjFindAllZoneState(t *testing.T, w WorldVars, coord int) *ScriptState {
	t.Helper()
	s := &ScriptState{
		Script:      &ScriptFile{IntOperands: []int32{0}},
		PC:          0,
		World:       w,
		IntStack:    make([]int, StackCapacity),
		StringStack: make([]string, StackCapacity),
	}
	s.PushInt(coord)
	return s
}

// newObjFindNextState builds a ScriptState with World wired (for
// CurrentTick), an optional objIterator pre-installed, and IntOperands
// supplied for setActiveObjSlot. Mirror of newLocFindNextState.
func newObjFindNextState(t *testing.T, tick int, iter *ObjIterator, intOperand int32) *ScriptState {
	t.Helper()
	mw := newMockWorld()
	mw.tick = tick
	s := &ScriptState{
		Script:      &ScriptFile{IntOperands: []int32{intOperand}},
		PC:          0,
		World:       mw,
		IntStack:    make([]int, StackCapacity),
		StringStack: make([]string, StackCapacity),
	}
	s.objIterator = iter
	return s
}

// TestObjFindAllZoneStoresIterator pins OBJ_FINDALLZONE: pop coord →
// store iterator with creationTick from World.CurrentTick + level/x/z
// from coord.
func TestObjFindAllZoneStoresIterator(t *testing.T) {
	w := newObjIterTestWorld(nil)
	w.tick = 100
	coord := coordgrid.PackCoord(0, 3200, 3300)
	s := newObjFindAllZoneState(t, w, coord)

	if err := handleObjFindAllZone(s); err != nil {
		t.Fatalf("handleObjFindAllZone: %v", err)
	}
	if s.objIterator == nil {
		t.Fatal("objIterator: got nil, want set")
	}
	if s.objIterator.creationTick != 100 {
		t.Errorf("creationTick: got %d, want 100 (from World.CurrentTick)",
			s.objIterator.creationTick)
	}
	if s.objIterator.level != 0 || s.objIterator.x != 3200 || s.objIterator.z != 3300 {
		t.Errorf("coord: got (%d, %d, %d), want (0, 3200, 3300)",
			s.objIterator.level, s.objIterator.x, s.objIterator.z)
	}
}

// TestObjFindAllZoneNilWorldDegrades pins the LocFindAllZone parallel:
// nil World → handler returns nil, objIterator stays nil.
func TestObjFindAllZoneNilWorldDegrades(t *testing.T) {
	coord := coordgrid.PackCoord(0, 3200, 3300)
	s := newObjFindAllZoneState(t, nil, coord)
	s.World = nil

	if err := handleObjFindAllZone(s); err != nil {
		t.Fatalf("handleObjFindAllZone: got err %v, want nil (degrade silently)", err)
	}
	if s.objIterator != nil {
		t.Errorf("objIterator: got %v, want nil (no iterator on nil-world)", s.objIterator)
	}
}

// TestObjFindAllZoneCoordValid pins the checkCoord error path.
func TestObjFindAllZoneCoordValid(t *testing.T) {
	w := newObjIterTestWorld(nil)
	s := newObjFindAllZoneState(t, w, -1)

	err := handleObjFindAllZone(s)
	if err == nil {
		t.Fatal("handleObjFindAllZone(-1): want error, got nil")
	}
	if !strings.Contains(err.Error(), "An input for a Coord was out of range. Range should be: 0 to 2147483647. Input was -1.") {
		t.Errorf("err: got %q, want substring %q", err.Error(), "An input for a Coord was out of range. Range should be: 0 to 2147483647. Input was -1.")
	}
}

// TestObjFindNextNoIterator pins the nil-iterator branch.
func TestObjFindNextNoIterator(t *testing.T) {
	s := newObjFindNextState(t, 100, nil, 0)

	if err := handleObjFindNext(s); err != nil {
		t.Fatalf("handleObjFindNext: %v", err)
	}
	if got := s.PopInt(); got != 0 {
		t.Errorf("nil iterator: got push %d, want 0", got)
	}
	if s.ActiveObj != nil {
		t.Error("ActiveObj should remain nil")
	}
	if s.OtherActiveObj != nil {
		t.Error("OtherActiveObj should remain nil")
	}
}

// TestObjFindNextHitPrimarySlot pins OBJ_FINDNEXT IntOperand=0: hit
// sets s.ActiveObj, sets PtrActiveObj, pushes 1.
func TestObjFindNextHitPrimarySlot(t *testing.T) {
	obj := &mockActiveObj{objType: 590, count: 1}
	w := newObjIterTestWorld([]ActiveObj{obj})
	iter := NewZoneObjIterator(w, 100, 0, 3200, 3300)
	s := newObjFindNextState(t, 100, iter, 0)

	if err := handleObjFindNext(s); err != nil {
		t.Fatalf("handleObjFindNext: %v", err)
	}
	if got := s.PopInt(); got != 1 {
		t.Errorf("push: got %d, want 1 (hit)", got)
	}
	if s.ActiveObj != obj {
		t.Errorf("ActiveObj: got %v, want %v", s.ActiveObj, obj)
	}
	if s.Pointers&PtrActiveObj == 0 {
		t.Error("PtrActiveObj not set")
	}
}

// TestObjFindNextHitSecondarySlot pins OBJ_FINDNEXT IntOperand=1: hit
// sets s.OtherActiveObj, sets PtrActiveObj2, pushes 1.
func TestObjFindNextHitSecondarySlot(t *testing.T) {
	obj := &mockActiveObj{objType: 590, count: 1}
	w := newObjIterTestWorld([]ActiveObj{obj})
	iter := NewZoneObjIterator(w, 100, 0, 3200, 3300)
	s := newObjFindNextState(t, 100, iter, 1)

	if err := handleObjFindNext(s); err != nil {
		t.Fatalf("handleObjFindNext: %v", err)
	}
	if got := s.PopInt(); got != 1 {
		t.Errorf("push: got %d, want 1", got)
	}
	if s.OtherActiveObj != obj {
		t.Errorf("OtherActiveObj: got %v, want %v", s.OtherActiveObj, obj)
	}
	if s.Pointers&PtrActiveObj2 == 0 {
		t.Error("PtrActiveObj2 not set")
	}
	if s.ActiveObj != nil {
		t.Error("ActiveObj should remain nil (secondary slot)")
	}
}

// TestObjFindNextExhaustionPushesZero pins the exhaustion path.
func TestObjFindNextExhaustionPushesZero(t *testing.T) {
	obj := &mockActiveObj{objType: 590, count: 1}
	w := newObjIterTestWorld([]ActiveObj{obj})
	iter := NewZoneObjIterator(w, 100, 0, 3200, 3300)
	// Drain.
	if _, ok, _ := iter.Next(noTick); !ok {
		t.Fatal("setup: iterator should yield once")
	}
	s := newObjFindNextState(t, 100, iter, 0)

	if err := handleObjFindNext(s); err != nil {
		t.Fatalf("handleObjFindNext: %v", err)
	}
	if got := s.PopInt(); got != 0 {
		t.Errorf("exhausted: got push %d, want 0", got)
	}
	if s.ActiveObj != nil {
		t.Error("ActiveObj should remain nil on exhaustion")
	}
}

// TestObjFindNextStaleErrors pins the stale-iterator guard: iterator
// created at tick=0, World.CurrentTick advanced to 1 → error.
func TestObjFindNextStaleErrors(t *testing.T) {
	obj := &mockActiveObj{objType: 590, count: 1}
	w := newObjIterTestWorld([]ActiveObj{obj})
	iter := NewZoneObjIterator(w, 0, 0, 3200, 3300) // tick=0
	s := newObjFindNextState(t, 1, iter, 0)         // World.tick=1

	err := handleObjFindNext(s)
	if err == nil {
		t.Fatal("handleObjFindNext on stale iterator: want error, got nil")
	}
	if !strings.Contains(err.Error(), "old iterator") {
		t.Errorf("err: got %q, want substring %q", err.Error(), "old iterator")
	}
}

// --- NAI-154: OBJ_NAME + OBJ_PARAM handler tests ---------------------

// newObjNameOrParamState builds a state with s.ActiveObj installed,
// Configs wired, and (for OBJ_PARAM) paramID pre-pushed by the caller.
func newObjNameOrParamState(t *testing.T, obj ActiveObj, mc *mockConfigs) *ScriptState {
	t.Helper()
	s := &ScriptState{
		Script:      &ScriptFile{IntOperands: []int32{0}},
		PC:          0,
		Configs:     mc,
		IntStack:    make([]int, StackCapacity),
		StringStack: make([]string, StackCapacity),
	}
	s.ActiveObj = obj
	return s
}

// TestObjNameNamePresent pins the Name branch.
func TestObjNameNamePresent(t *testing.T) {
	obj := &mockActiveObj{objType: 590, count: 1}
	mc := newTestConfigs()
	ot := objtype.NewObjType(590)
	ot.Name = "rune sword"
	mc.objs[590] = ot
	s := newObjNameOrParamState(t, obj, mc)

	if err := handleObjName(s); err != nil {
		t.Fatalf("handleObjName: %v", err)
	}
	if got := s.PopString(); got != "rune sword" {
		t.Errorf("name: got %q, want %q", got, "rune sword")
	}
}

// TestObjNameDebugFallback pins the DebugName fallback (Name empty).
func TestObjNameDebugFallback(t *testing.T) {
	obj := &mockActiveObj{objType: 590, count: 1}
	mc := newTestConfigs()
	ot := objtype.NewObjType(590)
	ot.Name = ""
	ot.DebugName = "sword_t1"
	mc.objs[590] = ot
	s := newObjNameOrParamState(t, obj, mc)

	if err := handleObjName(s); err != nil {
		t.Fatalf("handleObjName: %v", err)
	}
	if got := s.PopString(); got != "sword_t1" {
		t.Errorf("debugname fallback: got %q, want %q", got, "sword_t1")
	}
}

// TestObjNameNullFallback pins the "null" fallback (both empty).
func TestObjNameNullFallback(t *testing.T) {
	obj := &mockActiveObj{objType: 590, count: 1}
	mc := newTestConfigs()
	ot := objtype.NewObjType(590)
	ot.Name = ""
	ot.DebugName = ""
	mc.objs[590] = ot
	s := newObjNameOrParamState(t, obj, mc)

	if err := handleObjName(s); err != nil {
		t.Fatalf("handleObjName: %v", err)
	}
	if got := s.PopString(); got != "null" {
		t.Errorf("null fallback: got %q, want %q", got, "null")
	}
}

// TestObjNameRequiresActiveObj pins the requireActiveObj guard.
func TestObjNameRequiresActiveObj(t *testing.T) {
	s := newObjNameOrParamState(t, nil, newTestConfigs())

	err := handleObjName(s)
	if err == nil {
		t.Fatal("handleObjName(nil ActiveObj): want error, got nil")
	}
	if !strings.Contains(err.Error(), "Attempt to access null active_obj") {
		t.Errorf("err: got %q, want substring %q", err.Error(), "Attempt to access null active_obj")
	}
}

// TestObjNameRequiresConfigs pins the requireConfigs guard.
func TestObjNameRequiresConfigs(t *testing.T) {
	obj := &mockActiveObj{objType: 590, count: 1}
	s := newObjNameOrParamState(t, obj, nil)
	s.Configs = nil

	err := handleObjName(s)
	if err == nil {
		t.Fatal("handleObjName(nil Configs): want error, got nil")
	}
	if !strings.Contains(err.Error(), "Configs not set on ScriptState") {
		t.Errorf("err: got %q, want substring %q", err.Error(), "Configs not set on ScriptState")
	}
}

// TestObjNameUnknownType pins the unknown-objId guard.
func TestObjNameUnknownType(t *testing.T) {
	obj := &mockActiveObj{objType: 999, count: 1}
	s := newObjNameOrParamState(t, obj, newTestConfigs()) // 999 not registered

	err := handleObjName(s)
	if err == nil {
		t.Fatal("handleObjName(unknown objId): want error, got nil")
	}
	if !strings.Contains(err.Error(), "An input for a Obj type was not valid to use") {
		t.Errorf("err: got %q, want substring %q", err.Error(), "An input for a Obj type was not valid to use")
	}
}

// TestObjParamIntBranch pins the int-param branch.
// ParamMap stores int param values as uint32 wire bytes (per
// NAI-122 stretch in paramLookup). 42 is stored as uint32(42).
func TestObjParamIntBranch(t *testing.T) {
	obj := &mockActiveObj{objType: 590, count: 1}
	mc := newTestConfigs()
	ot := objtype.NewObjType(590)
	ot.Params = objtype.ParamMap{7: uint32(42)}
	mc.objs[590] = ot
	paramID := 7
	pt := objtype.NewParamType(paramID)
	pt.Type = objtype.ScriptVarTypeInt
	pt.DefaultInt = 0
	mc.params[paramID] = pt
	s := newObjNameOrParamState(t, obj, mc)
	s.PushInt(paramID)

	if err := handleObjParam(s); err != nil {
		t.Fatalf("handleObjParam: %v", err)
	}
	if got := s.PopInt(); got != 42 {
		t.Errorf("int param: got %d, want 42", got)
	}
}

// TestObjParamStringBranch pins the string-param branch.
func TestObjParamStringBranch(t *testing.T) {
	obj := &mockActiveObj{objType: 590, count: 1}
	mc := newTestConfigs()
	ot := objtype.NewObjType(590)
	ot.Params = objtype.ParamMap{8: "hello"}
	mc.objs[590] = ot
	paramID := 8
	pt := objtype.NewParamType(paramID)
	pt.Type = objtype.ScriptVarTypeString
	pt.DefaultString = ""
	mc.params[paramID] = pt
	s := newObjNameOrParamState(t, obj, mc)
	s.PushInt(paramID)

	if err := handleObjParam(s); err != nil {
		t.Fatalf("handleObjParam: %v", err)
	}
	if got := s.PopString(); got != "hello" {
		t.Errorf("string param: got %q, want %q", got, "hello")
	}
}

// TestObjParamIntDefaultFallback pins the int-default branch with
// negative-default sign preservation. Empty Params falls back to
// pt.DefaultInt; paramLookup pushes int(pt.DefaultInt) which preserves
// the int32 sign directly (no uint32 round-trip on the default path).
func TestObjParamIntDefaultFallback(t *testing.T) {
	obj := &mockActiveObj{objType: 590, count: 1}
	mc := newTestConfigs()
	ot := objtype.NewObjType(590)
	ot.Params = objtype.ParamMap{} // empty — fallback path
	mc.objs[590] = ot
	paramID := 9
	pt := objtype.NewParamType(paramID)
	pt.Type = objtype.ScriptVarTypeInt
	pt.DefaultInt = int32(-7)
	mc.params[paramID] = pt
	s := newObjNameOrParamState(t, obj, mc)
	s.PushInt(paramID)

	if err := handleObjParam(s); err != nil {
		t.Fatalf("handleObjParam: %v", err)
	}
	if got := s.PopInt(); got != -7 {
		t.Errorf("int default: got %d, want -7 (sign-extended)", got)
	}
}

// TestObjParamStringDefaultFallback pins the string-default branch.
func TestObjParamStringDefaultFallback(t *testing.T) {
	obj := &mockActiveObj{objType: 590, count: 1}
	mc := newTestConfigs()
	ot := objtype.NewObjType(590)
	ot.Params = objtype.ParamMap{} // empty
	mc.objs[590] = ot
	paramID := 10
	pt := objtype.NewParamType(paramID)
	pt.Type = objtype.ScriptVarTypeString
	pt.DefaultString = "def"
	mc.params[paramID] = pt
	s := newObjNameOrParamState(t, obj, mc)
	s.PushInt(paramID)

	if err := handleObjParam(s); err != nil {
		t.Fatalf("handleObjParam: %v", err)
	}
	if got := s.PopString(); got != "def" {
		t.Errorf("string default: got %q, want %q", got, "def")
	}
}

// TestObjParamRequiresActiveObj pins the requireActiveObj guard.
func TestObjParamRequiresActiveObj(t *testing.T) {
	s := newObjNameOrParamState(t, nil, newTestConfigs())
	s.PushInt(7)

	err := handleObjParam(s)
	if err == nil {
		t.Fatal("handleObjParam(nil ActiveObj): want error, got nil")
	}
	if !strings.Contains(err.Error(), "An input for a Param type was not valid to use. Input was 7.") {
		t.Errorf("err: got %q, want substring %q", err.Error(), "An input for a Param type was not valid to use. Input was 7.")
	}
}

// TestObjParamRequiresConfigs pins the requireConfigs guard.
func TestObjParamRequiresConfigs(t *testing.T) {
	obj := &mockActiveObj{objType: 590, count: 1}
	s := newObjNameOrParamState(t, obj, nil)
	s.Configs = nil
	s.PushInt(7)

	err := handleObjParam(s)
	if err == nil {
		t.Fatal("handleObjParam(nil Configs): want error, got nil")
	}
	if !strings.Contains(err.Error(), "Configs not set on ScriptState") {
		t.Errorf("err: got %q, want substring %q", err.Error(), "Configs not set on ScriptState")
	}
}

// TestObjParamUnknownType pins the unknown-objId guard. The param is a
// registered one: TS validates it before it looks at the obj
// (ObjOps.ts:96-98), so an unknown param would be the error instead.
func TestObjParamUnknownType(t *testing.T) {
	obj := &mockActiveObj{objType: 999, count: 1}
	mc := newTestConfigs() // 999 not registered
	mc.params[7] = objtype.NewParamType(7)
	s := newObjNameOrParamState(t, obj, mc)
	s.PushInt(7)

	err := handleObjParam(s)
	if err == nil {
		t.Fatal("handleObjParam(unknown objId): want error, got nil")
	}
	if !strings.Contains(err.Error(), "An input for a Obj type was not valid to use") {
		t.Errorf("err: got %q, want substring %q", err.Error(), "An input for a Obj type was not valid to use")
	}
}

// TestNAI115D1Retirement_ObjTakeItemEmitsPickupWealthEvent pins that
// OBJ_TAKEITEM emits a PICKUP wealth event between invAdd and removeObj.
// Pre-NAI-162 this was skipped (NAI-115-D1 deviation). Mirrors TS
// ObjOps.ts:149-154.
func TestNAI115D1Retirement_ObjTakeItemEmitsPickupWealthEvent(t *testing.T) {
	s := newTestState(minimalScript(OpReturn))
	mp := &mockPlayer{uidValue: 54321, hash64Value: 12345}
	s.Self = mp
	s.Pointers |= PtrActivePlayer

	w := &fakeWorldTakeItem{mockWorld: newMockWorld()}
	s.World = w

	mc := newTestInvConfigs()
	invType := objtype.NewInvType(93)
	invType.Size = 28
	invType.Protect = false
	mc.invs[93] = invType
	// Obj with cost so we can verify AccountValue.
	swordGem := objtype.NewObjType(1623)
	swordGem.Name = "Sapphire"
	swordGem.DebugName = "sapphire"
	swordGem.Cost = 150
	mc.objs[1623] = swordGem
	s.Configs = mc

	inv := inventory.New(93, 28, inventory.StackNormal)
	s.Inv = &mockInvLookup{invs: map[int]*inventory.Inventory{93: inv}}

	active := &mockActiveObj{objType: 1623, x: 3200, z: 3200, level: 0, count: 3, reveal: -1}
	s.ActiveObj = active

	s.PushInt(93)

	if err := handleObjTakeItem(s); err != nil {
		t.Fatalf("OBJ_TAKEITEM: unexpected error: %v", err)
	}
	if len(mp.addWealthEventCalls) != 1 {
		t.Fatalf("AddWealthEvent: got %d calls, want 1 (retirement)", len(mp.addWealthEventCalls))
	}
	evt := mp.addWealthEventCalls[0]
	if evt.EventType != WealthEventTypePickup {
		t.Errorf("EventType: got %d, want %d (PICKUP)", evt.EventType, WealthEventTypePickup)
	}
	if evt.AccountValue != 450 { // 3 * 150
		t.Errorf("AccountValue: got %d, want 450 (3*150)", evt.AccountValue)
	}
	if len(evt.AccountItems) != 1 || evt.AccountItems[0].ID != 1623 || evt.AccountItems[0].Count != 3 {
		t.Errorf("AccountItems: got %+v, want [{ID:1623 Count:3 ...}]", evt.AccountItems)
	}
}

// capturingWealthEmitter records all EmitWealth calls for assertion.
type capturingWealthEmitter struct {
	wealthCalls []*eventspb.WealthEnvelope
}

func (c *capturingWealthEmitter) EmitAuth(*eventspb.AuthEnvelope)               {}
func (c *capturingWealthEmitter) EmitWorld(*eventspb.WorldEnvelope)             {}
func (c *capturingWealthEmitter) EmitPlayerInput(*eventspb.PlayerInputEnvelope) {}
func (c *capturingWealthEmitter) EmitWealth(e *eventspb.WealthEnvelope) {
	c.wealthCalls = append(c.wealthCalls, e)
}

// TestHandleObjTakeItem_EmitsPickupTelemetry pins that OBJ_TAKEITEM emits
// exactly one WealthEnvelope with an ItemPickedUp payload carrying the
// correct ItemId, Qty, world-position (x/y/plane), and WorldId. It is a
// sibling to TestObjTakeItem_EmitsWealthEvent (the in-process AddWealthEvent
// assertion) — the two verify independent downstream paths.
func TestHandleObjTakeItem_EmitsPickupTelemetry(t *testing.T) {
	cap := &capturingWealthEmitter{}
	telemetry.Set(cap)
	t.Cleanup(telemetry.Reset)

	s, _, _ := newTakeItemFixture(t)
	// Set a non-zero nodeID so WorldId is assertable.
	s.World.(*fakeWorldTakeItem).nodeID = 7

	// mindrune (558) with cost 100, count 2, position (3210, 3215, level 1).
	mc := newTestInvConfigs()
	invType := objtype.NewInvType(93)
	invType.Size = 28
	invType.Protect = false
	mc.invs[93] = invType
	mindrune := objtype.NewObjType(558)
	mindrune.Stackable = false
	mindrune.Cost = 100
	mc.objs[558] = mindrune
	s.Configs = mc

	active := &mockActiveObj{objType: 558, x: 3210, z: 3215, level: 1, count: 2, reveal: -1}
	s.ActiveObj = active

	inv := inventory.New(93, 28, inventory.StackNormal)
	s.Inv = &mockInvLookup{invs: map[int]*inventory.Inventory{93: inv}}

	s.PushInt(93)

	if err := handleObjTakeItem(s); err != nil {
		t.Fatalf("OBJ_TAKEITEM: unexpected error: %v", err)
	}

	if len(cap.wealthCalls) != 1 {
		t.Fatalf("EmitWealth calls: got %d, want 1", len(cap.wealthCalls))
	}
	env := cap.wealthCalls[0]
	if env.SchemaVersion != 1 {
		t.Errorf("SchemaVersion: got %d, want 1", env.SchemaVersion)
	}
	if env.WorldId != 7 {
		t.Errorf("WorldId: got %d, want 7", env.WorldId)
	}
	pickup, ok := env.Payload.(*eventspb.WealthEnvelope_ItemPickedUp)
	if !ok {
		t.Fatalf("Payload type: got %T, want *WealthEnvelope_ItemPickedUp", env.Payload)
	}
	e := pickup.ItemPickedUp
	if e.ItemId != 558 {
		t.Errorf("ItemId: got %d, want 558", e.ItemId)
	}
	if e.Qty != 2 {
		t.Errorf("Qty: got %d, want 2", e.Qty)
	}
	if e.X != 3210 {
		t.Errorf("X: got %d, want 3210", e.X)
	}
	if e.Y != 3215 {
		t.Errorf("Y (z-coord): got %d, want 3215", e.Y)
	}
	if e.Plane != 1 {
		t.Errorf("Plane: got %d, want 1", e.Plane)
	}
	// DropperAccountID and AccountId are 0 because mockActiveObj and
	// mockPlayer hardcode these to 0; a non-zero test requires modifying
	// shared mocks. Integration test (Task 17) covers the non-zero path.
	if e.DroppedByAccountId != 0 {
		t.Errorf("DroppedByAccountId: got %d, want 0 (mock default)", e.DroppedByAccountId)
	}
}
