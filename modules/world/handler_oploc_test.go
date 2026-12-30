package world

import (
	"net"
	"testing"

	entitypkg "github.com/zsrv/goscape/pkg/entity"
	"github.com/zsrv/goscape/pkg/inventory"
	io2 "github.com/zsrv/goscape/pkg/io/isaac"
	"github.com/zsrv/goscape/pkg/objtype"
	"github.com/zsrv/goscape/pkg/zone"
)

// makeOpLocFixture creates a server + player + loc adjacent to the player,
// with a LocType registered, ready for handleOpLoc tests.
// Player at (99, 100, 0); loc at (100, 100, 0) — Chebyshev=1 (adjacent).
// Player originX/originZ = (100, 100) so viewport gate accepts coords
// within [-52, +52] of (100, 100).
// Returns (server, player, loc, clientConn) — pass clientConn to drainConn
// when the test needs to observe bytes written to the player.
func makeOpLocFixture(t *testing.T) (*Server, *Player, *entitypkg.Loc, net.Conn) {
	t.Helper()
	s := newTestServer(t)
	s.zoneMap = zone.NewZoneMap()
	s.configsView = serverConfigsView{s: s}

	// Register LocType 42.
	s.locTypes = &objtype.LocTypeConfigs{
		Configs: make([]*objtype.LocType, 43),
	}
	s.locTypes.Configs[42] = &objtype.LocType{
		ID: 42, DebugName: "test_loc",
		Category: 7,
		Width:    1,
		Length:   1,
		// All 5 slots populated so pre-S6k tests (delayed, viewport,
		// boundary, etc.) don't regress under the S6k op-validation gate.
		// Tests that want to exercise the gate override individual slots.
		Op: []string{"op1", "op2", "op3", "op4", "op5"},
	}

	loc := entitypkg.NewLoc(0, 100, 100, 1, 1, entitypkg.LifecycleForever, 42, 10, 0)
	zn := s.zoneMap.Get(0, 100, 100)
	zn.Locs = append(zn.Locs, loc)
	loc.IsActive = true // raw-append leaves IsActive=false; Server.GetLoc filter (TS Zone.ts:471-477) would strip it.

	p, cc := newTestPlayer(t)
	p.client.server = s
	p.client.encryptor = io2.New([4]uint32{1, 2, 3, 4})
	p.x, p.z, p.level = 99, 100, 0
	p.originX, p.originZ = 100, 100

	return s, p, loc, cc
}

// p2x3Payload encodes (x: u16, z: u16, locId: u16) into 6 bytes big-endian.
func p2x3Payload(x, z, locId int) []byte {
	return []byte{
		byte(x >> 8), byte(x),
		byte(z >> 8), byte(z),
		byte(locId >> 8), byte(locId),
	}
}

// TestHandleOpLoc1SetsInteraction verifies a valid request sets interaction state.
func TestHandleOpLoc1SetsInteraction(t *testing.T) {
	_, p, loc, _ := makeOpLocFixture(t)

	if _, err := handleOpLoc1(p, p2x3Payload(100, 100, 42)); err != nil {
		t.Fatalf("handleOpLoc1: %v", err)
	}

	if p.target != loc {
		t.Errorf("target: got %v, want loc", p.target)
	}
	if p.targetOp != 1 {
		t.Errorf("targetOp: got %d, want 1", p.targetOp)
	}
	if p.interactionKind != InteractionEngine {
		t.Errorf("interactionKind: got %v, want InteractionEngine", p.interactionKind)
	}
	if p.targetSubject.typ != 42 {
		t.Errorf("targetSubject.typ: got %d, want 42", p.targetSubject.typ)
	}
	if p.targetSubject.x != 100 || p.targetSubject.z != 100 || p.targetSubject.level != 0 {
		t.Errorf("targetSubject coords: got (%d, %d, %d), want (100, 100, 0)",
			p.targetSubject.x, p.targetSubject.z, p.targetSubject.level)
	}
}

// TestHandleOpLocDelayedPlayerRejected verifies delayed player gets UnsetMapFlag, no state change.
func TestHandleOpLocDelayedPlayerRejected(t *testing.T) {
	s, p, _, cc := makeOpLocFixture(t)
	p.delayed = true
	p.delayedUntil = 999
	s.currentTick = 0

	received := drainConn(t, cc)
	_, _ = handleOpLoc1(p, p2x3Payload(100, 100, 42))
	p.client.flushWrite()
	got := <-received

	if len(got) == 0 {
		t.Fatal("expected UnsetMapFlag for delayed player, got nothing")
	}
	if p.target != nil {
		t.Error("target should remain nil for delayed player")
	}
}

// TestHandleOpLocShortPayloadRejected verifies < 6 byte payload emits UnsetMapFlag.
func TestHandleOpLocShortPayloadRejected(t *testing.T) {
	_, p, _, cc := makeOpLocFixture(t)

	received := drainConn(t, cc)
	_, _ = handleOpLoc1(p, []byte{0x01, 0x02, 0x03}) // only 3 bytes
	p.client.flushWrite()
	got := <-received

	if len(got) == 0 {
		t.Fatal("expected UnsetMapFlag for short payload, got nothing")
	}
	if p.target != nil {
		t.Error("target should remain nil for short payload")
	}
}

// TestHandleOpLocOutOfViewportRejected verifies coords > 52 tiles from origin emits UnsetMapFlag.
func TestHandleOpLocOutOfViewportRejected(t *testing.T) {
	_, p, _, cc := makeOpLocFixture(t) // origin = (100, 100)

	received := drainConn(t, cc)
	_, _ = handleOpLoc1(p, p2x3Payload(250, 100, 42)) // dx = 150 > 52
	p.client.flushWrite()
	got := <-received

	if len(got) == 0 {
		t.Fatal("expected UnsetMapFlag for out-of-viewport click, got nothing")
	}
	if p.target != nil {
		t.Error("target should remain nil for out-of-viewport click")
	}
}

// TestHandleOpLocCoordValidationBoundary verifies exactly 52-tile distance accepted, 53 rejected.
func TestHandleOpLocCoordValidationBoundary(t *testing.T) {
	s, p, _, cc := makeOpLocFixture(t) // origin = (100, 100)

	// Extend locTypes to cover id 42 at index 152 is not needed — we reuse type 42.
	// Place a loc at (152, 100, 0), exactly 52 tiles from origin.
	boundaryLoc := entitypkg.NewLoc(0, 152, 100, 1, 1, entitypkg.LifecycleForever, 42, 10, 0)
	zn := s.zoneMap.Get(0, 152, 100)
	zn.Locs = append(zn.Locs, boundaryLoc)
	boundaryLoc.IsActive = true // see :44 for rationale (Server.GetLoc isActive filter).

	if _, err := handleOpLoc1(p, p2x3Payload(152, 100, 42)); err != nil {
		t.Fatalf("handleOpLoc1 at boundary: %v", err)
	}
	if p.target != boundaryLoc {
		t.Errorf("dx=52 should be accepted; target = %v, want boundaryLoc", p.target)
	}

	// Reset and try dx = 53 → reject.
	p.ClearInteraction()
	received := drainConn(t, cc)
	_, _ = handleOpLoc1(p, p2x3Payload(153, 100, 42))
	p.client.flushWrite()
	got := <-received
	if len(got) == 0 {
		t.Fatal("expected UnsetMapFlag for dx=53")
	}
	if p.target != nil {
		t.Error("target should remain nil for dx=53")
	}
}

// TestHandleOpLocMissingLocRejected verifies Server.GetLoc returning nil emits UnsetMapFlag.
func TestHandleOpLocMissingLocRejected(t *testing.T) {
	_, p, _, cc := makeOpLocFixture(t)

	received := drainConn(t, cc)
	_, _ = handleOpLoc1(p, p2x3Payload(100, 100, 999)) // wrong locId
	p.client.flushWrite()
	got := <-received

	if len(got) == 0 {
		t.Fatal("expected UnsetMapFlag for missing loc, got nothing")
	}
	if p.target != nil {
		t.Error("target should remain nil for missing loc")
	}
}

// TestHandleOpLocMissingLocTypeRejected verifies LocType not registered emits UnsetMapFlag.
func TestHandleOpLocMissingLocTypeRejected(t *testing.T) {
	s, p, _, cc := makeOpLocFixture(t)

	// Place a second loc whose typeID has no LocType registered.
	// locTypes slice has length 43 (indices 0..42), so index 77 is out of range.
	missingTypeLoc := entitypkg.NewLoc(0, 100, 100, 1, 1, entitypkg.LifecycleForever, 77, 10, 0)
	zn := s.zoneMap.Get(0, 100, 100)
	zn.Locs = append(zn.Locs, missingTypeLoc)
	// Must be IsActive for the test to reach the loctype-missing gate;
	// the new GetLoc isActive filter (TS Zone.ts:471-477) would otherwise
	// short-circuit at the getloc_nil gate first.
	missingTypeLoc.IsActive = true

	received := drainConn(t, cc)
	_, _ = handleOpLoc1(p, p2x3Payload(100, 100, 77))
	p.client.flushWrite()
	got := <-received

	if len(got) == 0 {
		t.Fatal("expected UnsetMapFlag for missing locType, got nothing")
	}
	if p.target != nil {
		t.Error("target should remain nil for missing locType")
	}
}

// TestHandleOpLocAllFiveOpsRouteIndependently runs op 1..5 and confirms targetOp matches.
func TestHandleOpLocAllFiveOpsRouteIndependently(t *testing.T) {
	type opCase struct {
		op   int
		fn   gameHandler
		name string
	}
	cases := []opCase{
		{1, handleOpLoc1, "OpLoc1"},
		{2, handleOpLoc2, "OpLoc2"},
		{3, handleOpLoc3, "OpLoc3"},
		{4, handleOpLoc4, "OpLoc4"},
		{5, handleOpLoc5, "OpLoc5"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, p, _, _ := makeOpLocFixture(t)
			if _, err := c.fn(p, p2x3Payload(100, 100, 42)); err != nil {
				t.Fatalf("%s: %v", c.name, err)
			}
			if p.targetOp != c.op {
				t.Errorf("targetOp: got %d, want %d", p.targetOp, c.op)
			}
		})
	}
}

// TestHandleOpLocRejectsEmptyOpSlot verifies that clicking an op slot
// whose Op string is "" emits UnsetMapFlag and leaves state untouched.
// Closes S6j-D1 coverage.
func TestHandleOpLocRejectsEmptyOpSlot(t *testing.T) {
	s, p, _, cc := makeOpLocFixture(t)
	// Clear Op[0] so op=1 should reject.
	s.locTypes.Configs[42].Op[0] = ""

	received := drainConn(t, cc)
	_, _ = handleOpLoc1(p, p2x3Payload(100, 100, 42))
	p.client.flushWrite()
	got := <-received

	if len(got) == 0 {
		t.Fatal("expected UnsetMapFlag for empty Op slot, got nothing")
	}
	if p.target != nil {
		t.Error("target should remain nil when Op slot is empty")
	}
}

// TestHandleOpLocRejectsHiddenOpSlot — RE-OVERTURNED at 2e3bcf43: the
// explicit 'hidden' comparison is BACK (TS OpLocHandler.ts:39:
// `!locType.op || locType.op[message.op - 1] === null ||
// locType.op[message.op - 1] === 'hidden'`). A 'hidden' op REJECTS with
// no interaction (the 244 truthy-accept posture is gone).
func TestHandleOpLocRejectsHiddenOpSlot(t *testing.T) {
	s, p, _, _ := makeOpLocFixture(t)
	s.locTypes.Configs[42].Op[0] = "hidden"

	if _, err := handleOpLoc1(p, p2x3Payload(100, 100, 42)); err != nil {
		t.Fatalf("handleOpLoc1: %v", err)
	}
	if p.target != nil {
		t.Errorf("target: got %v, want nil ('hidden' op rejects at 2e3bcf43)", p.target)
	}
	if p.targetOp == 1 {
		t.Error("targetOp: interaction must not be set for a 'hidden' op")
	}
}

// TestShownInstead: what a player is shown in place of a loc or an npc goes by
// their varbit; by their varp if there is no varbit (TS OpLocHandler.ts:37-49,
// OpNpcHandler.ts:39-51 @4da090de).
func TestShownInstead(t *testing.T) {
	s, p, _, _ := makeOpLocFixture(t)
	s.varpTypes = &objtype.VarpTypeConfigs{Configs: []*objtype.VarPlayerType{{}, {}}}
	s.varbitTypes = &objtype.VarBitTypeConfigs{Configs: []*objtype.VarBitType{{Basevar: 0, Startbit: 4, Endbit: 7}}}
	types := []int{40, -1, 42}
	for _, tc := range []struct {
		name         string
		varp0, varp1 int32
		varbit, varp int
		types        []int
		want         int
	}{
		{"by the varbit", 2 << 4, 0, 0, -1, types, 42},
		{"by the varp", 0, 2, -1, 1, types, 42},
		{"the varbit comes first", 0, 2, 0, 1, types, 40},
		{"none for the value", 0, 1, -1, 1, types, -1},
		{"a value past the last", 0, 3, -1, 1, types, -1},
		{"a value below the first", 0, -1, -1, 1, types, -1},
		{"no variable", 0, 0, -1, -1, types, -1},
		{"no others", 0, 0, 0, -1, nil, -1},
	} {
		p.varps = []int32{tc.varp0, tc.varp1}
		if got := p.shownInstead(tc.varbit, tc.varp, tc.types); got != tc.want {
			t.Errorf("%s: got %d, want %d", tc.name, got, tc.want)
		}
	}
}

// TestHandleOpLocMultiLoc: for a loc with a multivarbit the ops looked at are
// those of the loc the player's varbit selects (TS OpLocHandler.ts:37-44
// @d27dc320) — what the client drew. The interaction stays with the loc that
// is in the world, whatever its ops say.
func TestHandleOpLocMultiLoc(t *testing.T) {
	for _, tc := range []struct {
		name  string
		state int32
		want  bool
	}{
		{"state 0: the selected loc has the op", 0, true},
		{"state 1: the selected loc does not", 1, false},
		{"state 2: no loc for the value, the loc itself has no op", 2, false},
		{"state 3: beyond the list, the loc itself has no op", 3, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, p, loc, _ := makeOpLocFixture(t)
			s.varpTypes = &objtype.VarpTypeConfigs{Configs: []*objtype.VarPlayerType{{}}}
			s.varbitTypes = &objtype.VarBitTypeConfigs{Configs: []*objtype.VarBitType{{Basevar: 0, Startbit: 4, Endbit: 7}}}
			p.varps = []int32{tc.state << 4}
			s.locTypes.Configs = append(s.locTypes.Configs,
				&objtype.LocType{ID: 43, MultiVarBit: -1, MultiVarp: -1, Op: []string{"Open", "", "", "", ""}},
				&objtype.LocType{ID: 44, MultiVarBit: -1, MultiVarp: -1})
			s.locTypes.Configs[42].Op = nil
			s.locTypes.Configs[42].MultiVarBit = 0
			s.locTypes.Configs[42].MultiLoc = []int{43, 44, -1}

			handled, err := handleOpLoc1(p, p2x3Payload(100, 100, 42))
			if err != nil {
				t.Fatalf("handleOpLoc1: %v", err)
			}
			if handled != tc.want {
				t.Fatalf("handled: got %v, want %v", handled, tc.want)
			}
			if tc.want && (p.target != loc || p.targetSubject.typ != 42) {
				t.Errorf("target: got %v type %d, want the loc in the world, type 42", p.target, p.targetSubject.typ)
			}
			if !tc.want && p.target != nil {
				t.Errorf("target: got %v, want nil", p.target)
			}
		})
	}

	t.Run("without a loc for the value its own ops count", func(t *testing.T) {
		s, p, loc, _ := makeOpLocFixture(t)
		s.varpTypes = &objtype.VarpTypeConfigs{Configs: []*objtype.VarPlayerType{{}}}
		s.varbitTypes = &objtype.VarBitTypeConfigs{Configs: []*objtype.VarBitType{{Basevar: 0, Startbit: 0, Endbit: 3}}}
		p.varps = []int32{0}
		s.locTypes.Configs[42].MultiVarBit = 0
		s.locTypes.Configs[42].MultiLoc = []int{-1}
		if handled, err := handleOpLoc1(p, p2x3Payload(100, 100, 42)); err != nil || !handled || p.target != loc {
			t.Errorf("got handled %v, err %v, target %v; want the interaction", handled, err, p.target)
		}
	})
}

// TestHandleOpLocViewportClearsPendingAction pins the 244 delta: viewport
// rejects now call clearPendingAction (TS OpLocHandler.ts:25).
func TestHandleOpLocViewportClearsPendingAction(t *testing.T) {
	_, p, _, cc := makeOpLocFixture(t) // origin = (100, 100)
	p.targetOp = 7                     // stale pending action sentinel

	received := drainConn(t, cc)
	_, _ = handleOpLoc1(p, p2x3Payload(250, 100, 42)) // dx = 150 > 52
	p.client.flushWrite()
	got := <-received

	if len(got) == 0 {
		t.Fatal("expected UnsetMapFlag for out-of-viewport, got nothing")
	}
	if p.targetOp == -1 {
		t.Errorf("targetOp cleared to -1; 254 @2e3bcf43: rejection branches no longer clearPendingAction (was: clearPendingAction at 244 viewport reject)")
	}
}

// TestHandleOpLocGetLocClearsPendingAction pins the 244 delta: GetLoc nil
// rejects now call clearPendingAction (TS OpLocHandler.ts:32).
func TestHandleOpLocGetLocClearsPendingAction(t *testing.T) {
	_, p, _, cc := makeOpLocFixture(t)
	p.targetOp = 7 // stale pending action sentinel

	received := drainConn(t, cc)
	_, _ = handleOpLoc1(p, p2x3Payload(100, 100, 999)) // unknown locId
	p.client.flushWrite()
	got := <-received

	if len(got) == 0 {
		t.Fatal("expected UnsetMapFlag for missing loc, got nothing")
	}
	if p.targetOp == -1 {
		t.Errorf("targetOp cleared to -1; 254 @2e3bcf43: rejection branches no longer clearPendingAction (was: clearPendingAction at 244 getloc reject)")
	}
}

// TestHandleOpLocOpGateClearsPendingAction pins the 244 delta: the op-slot
// reject now calls clearPendingAction (TS OpLocHandler.ts:39).
func TestHandleOpLocOpGateClearsPendingAction(t *testing.T) {
	s, p, _, cc := makeOpLocFixture(t)
	s.locTypes.Configs[42].Op[0] = "" // empty → falsy → rejected
	p.targetOp = 7                    // stale pending action sentinel

	received := drainConn(t, cc)
	_, _ = handleOpLoc1(p, p2x3Payload(100, 100, 42))
	p.client.flushWrite()
	got := <-received

	if len(got) == 0 {
		t.Fatal("expected UnsetMapFlag for empty Op slot, got nothing")
	}
	if p.targetOp == -1 {
		t.Errorf("targetOp cleared to -1; 254 @2e3bcf43: rejection branches no longer clearPendingAction (was: clearPendingAction at 244 op-gate reject)")
	}
}

// TestHandleOpLocAcceptsPopulatedOpSlot verifies that clicking a
// populated Op slot proceeds through the handler normally. Provides
// positive coverage for the S6k gate.
func TestHandleOpLocAcceptsPopulatedOpSlot(t *testing.T) {
	s, p, loc, _ := makeOpLocFixture(t)
	s.locTypes.Configs[42].Op[0] = "Chop"

	if _, err := handleOpLoc1(p, p2x3Payload(100, 100, 42)); err != nil {
		t.Fatalf("handleOpLoc1: %v", err)
	}

	if p.target != loc {
		t.Errorf("target: got %v, want loc", p.target)
	}
	if p.targetOp != 1 {
		t.Errorf("targetOp: got %d, want 1", p.targetOp)
	}
}

// p2x4Payload encodes (x: u16, z: u16, locId: u16, com: u16) into 8 bytes big-endian.
// Used by OpLocT payload construction.
func p2x4Payload(x, z, locId, com int) []byte {
	return []byte{
		byte(x >> 8), byte(x),
		byte(z >> 8), byte(z),
		byte(locId >> 8), byte(locId),
		byte(com >> 8), byte(com),
	}
}

// TestHandleOpLocTSetsInteraction verifies OpLocT decodes a valid payload
// and routes through SetInteraction with targetOp=targetOpLocT and
// targetSubject.com=spellCom.
func TestHandleOpLocTSetsInteraction(t *testing.T) {
	s, p, loc, _ := makeOpLocFixture(t)

	// gate satisfaction: register spellCom with passing ActionTarget bit and visibility.
	seedComponentTypes(t, s, map[int]*objtype.ComponentType{
		7777: {RootLayer: 7777, ActionTarget: objtype.ComActionTargetLoc},
	})
	p.tabs[0] = 7777

	if _, err := handleOpLocT(p, p2x4Payload(100, 100, 42, 7777)); err != nil {
		t.Fatalf("handleOpLocT: %v", err)
	}

	if p.target != loc {
		t.Errorf("target: got %v, want loc", p.target)
	}
	if p.targetOp != targetOpLocT {
		t.Errorf("targetOp: got %d, want targetOpLocT (%d)", p.targetOp, targetOpLocT)
	}
	if p.targetSubject.com != 7777 {
		t.Errorf("targetSubject.com: got %d, want 7777 (spellCom)", p.targetSubject.com)
	}
	if p.targetSubject.typ != 42 || p.targetSubject.x != 100 || p.targetSubject.z != 100 || p.targetSubject.level != 0 {
		t.Errorf("targetSubject snapshot: got (typ=%d,x=%d,z=%d,level=%d), want (42,100,100,0)",
			p.targetSubject.typ, p.targetSubject.x, p.targetSubject.z, p.targetSubject.level)
	}
	if p.interactionKind != InteractionEngine {
		t.Errorf("interactionKind: got %v, want InteractionEngine", p.interactionKind)
	}
}

// TestHandleOpLocTDelayedPlayerRejected verifies delayed → UnsetMapFlag.
func TestHandleOpLocTDelayedPlayerRejected(t *testing.T) {
	s, p, _, cc := makeOpLocFixture(t)
	p.delayed = true
	p.delayedUntil = 999
	s.currentTick = 0

	received := drainConn(t, cc)
	_, _ = handleOpLocT(p, p2x4Payload(100, 100, 42, 7777))
	p.client.flushWrite()
	got := <-received

	if len(got) == 0 {
		t.Fatal("expected UnsetMapFlag for delayed player, got nothing")
	}
	if p.target != nil {
		t.Error("target should remain nil for delayed player")
	}
}

// TestHandleOpLocTShortPayloadRejected verifies <8 bytes → UnsetMapFlag.
func TestHandleOpLocTShortPayloadRejected(t *testing.T) {
	_, p, _, cc := makeOpLocFixture(t)

	received := drainConn(t, cc)
	_, _ = handleOpLocT(p, []byte{0x00, 0x64, 0x00, 0x64}) // only 4 bytes
	p.client.flushWrite()
	got := <-received

	if len(got) == 0 {
		t.Fatal("expected UnsetMapFlag for short payload, got nothing")
	}
	if p.target != nil {
		t.Error("target should remain nil for short payload")
	}
}

// TestHandleOpLocTComponentClearsPendingAction pins the 244 delta: combined
// component check now includes clearPendingAction (TS OpLocTHandler.ts:21-24).
func TestHandleOpLocTComponentClearsPendingAction(t *testing.T) {
	_, p, _, cc := makeOpLocFixture(t)
	// No component seeded → component gate fires.
	p.targetOp = 7 // stale pending action sentinel

	received := drainConn(t, cc)
	_, _ = handleOpLocT(p, p2x4Payload(100, 100, 42, 7777))
	p.client.flushWrite()
	got := <-received

	if len(got) == 0 {
		t.Fatal("expected UnsetMapFlag for nil component, got nothing")
	}
	if p.targetOp == -1 {
		t.Errorf("targetOp cleared to -1; 254 @2e3bcf43: rejection branches no longer clearPendingAction (was: clearPendingAction at 244 component reject)")
	}
}

// TestHandleOpLocTOutOfViewportRejected verifies dx > 52 → UnsetMapFlag + clearPendingAction.
// Fix: seeds the spell component so the discriminating gate is the viewport check,
// not the component-nil gate (T8/T9 fix pattern for wrong-gate tests).
func TestHandleOpLocTOutOfViewportRejected(t *testing.T) {
	s, p, _, cc := makeOpLocFixture(t)
	// Seed spellCom so the component gate passes; viewport gate is discriminating.
	seedComponentTypes(t, s, map[int]*objtype.ComponentType{
		7777: {RootLayer: 7777, ActionTarget: objtype.ComActionTargetLoc},
	})
	p.tabs[0] = 7777
	p.targetOp = 7 // stale pending action sentinel

	// origin is (100, 100); dx = 250-100 = 150 > 52.
	received := drainConn(t, cc)
	_, _ = handleOpLocT(p, p2x4Payload(250, 100, 42, 7777))
	p.client.flushWrite()
	got := <-received

	if len(got) == 0 {
		t.Fatal("expected UnsetMapFlag for out-of-viewport, got nothing")
	}
	if p.target != nil {
		t.Error("target should remain nil for out-of-viewport")
	}
	if p.targetOp == -1 {
		t.Errorf("targetOp cleared to -1; 254 @2e3bcf43: rejection branches no longer clearPendingAction (was: clearPendingAction at 244 viewport reject)")
	}
}

// TestHandleOpLocTMissingLocRejected verifies Server.GetLoc nil → moveClickRequest=false +
// clearPendingAction (no UnsetMapFlag at 244). TS OpLocTHandler.ts:37-40 (244).
// Fix: seeds the spell component so the discriminating gate is the missing-loc check,
// not the component-nil gate (T8/T9 fix pattern for wrong-gate tests).
func TestHandleOpLocTMissingLocRejected(t *testing.T) {
	s, p, _, cc := makeOpLocFixture(t)
	// Seed spellCom so the component gate passes; missing-loc gate is discriminating.
	seedComponentTypes(t, s, map[int]*objtype.ComponentType{
		7777: {RootLayer: 7777, ActionTarget: objtype.ComActionTargetLoc},
	})
	p.tabs[0] = 7777
	p.moveClickRequest = true // sentinel: must stay true (254 drops the reset)
	p.targetOp = 7            // stale pending action sentinel

	received := drainConn(t, cc)
	// locId 999 is not registered in the fixture zone.
	_, _ = handleOpLocT(p, p2x4Payload(100, 100, 999, 7777))
	p.client.flushWrite()
	// 2e3bcf43: missing loc writes UnsetMapFlag like the rest of the
	// family (TS OpLocTHandler.ts:42-47); the 244-era
	// moveClickRequest=false + clearPendingAction branch is gone.
	got := <-received
	if len(got) == 0 {
		t.Fatal("254 @2e3bcf43: missing loc must write UnsetMapFlag (TS OpLocTHandler.ts:42-47)")
	}

	if p.target != nil {
		t.Error("target should remain nil for missing loc")
	}
	if !p.moveClickRequest {
		t.Error("moveClickRequest: must be untouched at 2e3bcf43 (the 244 reset is gone)")
	}
	if p.targetOp == -1 {
		t.Errorf("targetOp cleared to -1; 254 @2e3bcf43: rejection branches no longer clearPendingAction")
	}
}

// TestHandleOpLocTMissingLocTypeRejected — OVERTURNED at 244.
// At 225 there was a goscape-defensive locType check after GetLoc. At 244 the
// TS OpLocTHandler.ts has no such check and goscape follows suit.
// The handler now succeeds for a loc whose typeID has no registered LocType.
// We seed the component so the component gate passes, and the loc is active.
func TestHandleOpLocTMissingLocTypeRejected(t *testing.T) {
	s, p, _, _ := makeOpLocFixture(t)

	// Seed spellCom so the component gate passes.
	seedComponentTypes(t, s, map[int]*objtype.ComponentType{
		7777: {RootLayer: 7777, ActionTarget: objtype.ComActionTargetLoc},
	})
	p.tabs[0] = 7777

	// Place a second loc at (100, 100) with typeID 77, but don't register
	// LocType 77 — the loctype check is gone at 244.
	extraLoc := entitypkg.NewLoc(0, 100, 100, 1, 1, entitypkg.LifecycleForever, 77, 10, 0)
	zn := s.zoneMap.Get(0, 100, 100)
	zn.Locs = append(zn.Locs, extraLoc)
	extraLoc.IsActive = true

	// 244: no locType check — handler must set interaction normally.
	if _, err := handleOpLocT(p, p2x4Payload(100, 100, 77, 7777)); err != nil {
		t.Fatalf("handleOpLocT: %v", err)
	}
	if p.target != extraLoc {
		t.Errorf("target: got %v, want extraLoc (loctype check dropped at 244)", p.target)
	}
	if p.targetOp != targetOpLocT {
		t.Errorf("targetOp: got %d, want targetOpLocT (%d)", p.targetOp, targetOpLocT)
	}
}

// p2x6Payload encodes (x, z, locId, useObj, useSlot, useCom) into 12 bytes big-endian.
// Used by OpLocU payload construction.
func p2x6Payload(x, z, locId, useObj, useSlot, useCom int) []byte {
	return []byte{
		byte(x >> 8), byte(x),
		byte(z >> 8), byte(z),
		byte(locId >> 8), byte(locId),
		byte(useObj >> 8), byte(useObj),
		byte(useSlot >> 8), byte(useSlot),
		byte(useCom >> 8), byte(useCom),
	}
}

// TestHandleOpLocUSetsInteraction verifies OpLocU decodes a valid payload
// and routes through SetInteraction with targetOp=targetOpLocU. useObj
// and useSlot land on p.lastUseItem/lastUseSlot; useCom is gated
// against the component registry and used for listener lookup.
func TestHandleOpLocUSetsInteraction(t *testing.T) {
	s, p, loc, _ := makeOpLocFixture(t)

	// Seed component so the component gate passes.
	seedComponentTypes(t, s, map[int]*objtype.ComponentType{
		149: {RootLayer: 149, Interactable: true, Usable: true},
	})
	p.tabs[0] = 149

	// Register listener at com=149 pointing at world-shared inv type 93,
	// and populate that inv with the claimed item (1511) at the claimed
	// slot (3). Required after S6p-3's validation gate.
	if s.invs == nil {
		s.invs = make(map[int]*inventory.Inventory)
	}
	inv := inventory.New(93, 28, inventory.StackNormal)
	inv.Items[3] = &inventory.Item{Id: 1511, Count: 1}
	s.invs[93] = inv
	p.invListenOnCom(93, 149, -1)

	if _, err := handleOpLocU(p, p2x6Payload(100, 100, 42, 1511, 3, 149)); err != nil {
		t.Fatalf("handleOpLocU: %v", err)
	}

	if p.target != loc {
		t.Errorf("target: got %v, want loc", p.target)
	}
	if p.targetOp != targetOpLocU {
		t.Errorf("targetOp: got %d, want targetOpLocU (%d)", p.targetOp, targetOpLocU)
	}
	if p.lastUseItem != 1511 {
		t.Errorf("lastUseItem: got %d, want 1511 (useObj)", p.lastUseItem)
	}
	if p.lastUseSlot != 3 {
		t.Errorf("lastUseSlot: got %d, want 3", p.lastUseSlot)
	}
	if p.targetSubject.com != -1 {
		t.Errorf("targetSubject.com: got %d, want -1 (OpLocU passes -1)", p.targetSubject.com)
	}
	if p.targetSubject.typ != 42 || p.targetSubject.x != 100 || p.targetSubject.z != 100 || p.targetSubject.level != 0 {
		t.Errorf("targetSubject snapshot: got (typ=%d,x=%d,z=%d,level=%d), want (42,100,100,0)",
			p.targetSubject.typ, p.targetSubject.x, p.targetSubject.z, p.targetSubject.level)
	}
}

// TestHandleOpLocUDelayedPlayerRejected verifies delayed → UnsetMapFlag,
// and that lastUseItem is NOT clobbered (defensive: delayed rejection
// happens before any player-state mutation).
func TestHandleOpLocUDelayedPlayerRejected(t *testing.T) {
	s, p, _, cc := makeOpLocFixture(t)
	p.delayed = true
	p.delayedUntil = 999
	s.currentTick = 0
	p.lastUseItem = 42 // sentinel: must stay unchanged

	received := drainConn(t, cc)
	_, _ = handleOpLocU(p, p2x6Payload(100, 100, 42, 1511, 3, 149))
	p.client.flushWrite()
	got := <-received

	if len(got) == 0 {
		t.Fatal("expected UnsetMapFlag for delayed player, got nothing")
	}
	if p.target != nil {
		t.Error("target should remain nil for delayed player")
	}
	if p.lastUseItem != 42 {
		t.Errorf("lastUseItem leaked through rejected handler: got %d, want 42", p.lastUseItem)
	}
}

// TestHandleOpLocUShortPayloadRejected verifies <12 bytes → UnsetMapFlag.
func TestHandleOpLocUShortPayloadRejected(t *testing.T) {
	_, p, _, cc := makeOpLocFixture(t)

	received := drainConn(t, cc)
	_, _ = handleOpLocU(p, []byte{0x00, 0x64, 0x00, 0x64, 0x00, 0x2a, 0x05, 0xe7}) // 8 bytes
	p.client.flushWrite()
	got := <-received

	if len(got) == 0 {
		t.Fatal("expected UnsetMapFlag for short payload, got nothing")
	}
	if p.target != nil {
		t.Error("target should remain nil for short payload")
	}
}

// TestHandleOpLocUComponentClearsPendingAction pins the 244 delta: combined
// component check (undefined || !isVisible || !interactable) now includes
// clearPendingAction and fires before the viewport check (TS OpLocUHandler.ts:21-26).
func TestHandleOpLocUComponentClearsPendingAction(t *testing.T) {
	_, p, _, cc := makeOpLocFixture(t)
	// No component seeded → component gate fires.
	p.targetOp = 7 // stale pending action sentinel

	received := drainConn(t, cc)
	_, _ = handleOpLocU(p, p2x6Payload(100, 100, 42, 1511, 3, 149))
	p.client.flushWrite()
	got := <-received

	if len(got) == 0 {
		t.Fatal("expected UnsetMapFlag for nil component, got nothing")
	}
	if p.targetOp == -1 {
		t.Errorf("targetOp cleared to -1; 254 @2e3bcf43: rejection branches no longer clearPendingAction (was: clearPendingAction at 244 component reject)")
	}
}

// TestHandleOpLocUOutOfViewportRejected verifies dx > 52 → UnsetMapFlag + clearPendingAction.
// Fix: seeds the component (Interactable) so the discriminating gate is the viewport check.
// At 244 the component check moves before the viewport check (TS OpLocUHandler.ts:21-26).
func TestHandleOpLocUOutOfViewportRejected(t *testing.T) {
	s, p, _, cc := makeOpLocFixture(t)
	// Seed component (Interactable at 244) so the component gate passes.
	seedComponentTypes(t, s, map[int]*objtype.ComponentType{
		149: {RootLayer: 149, Interactable: true, Usable: true},
	})
	p.tabs[0] = 149
	p.targetOp = 7 // stale pending action sentinel

	// origin (100,100); dx = 250-100 = 150 > 52.
	received := drainConn(t, cc)
	_, _ = handleOpLocU(p, p2x6Payload(250, 100, 42, 1511, 3, 149))
	p.client.flushWrite()
	got := <-received

	if len(got) == 0 {
		t.Fatal("expected UnsetMapFlag for out-of-viewport, got nothing")
	}
	if p.target != nil {
		t.Error("target should remain nil for out-of-viewport")
	}
	if p.targetOp == -1 {
		t.Errorf("targetOp cleared to -1; 254 @2e3bcf43: rejection branches no longer clearPendingAction (was: clearPendingAction at 244 viewport reject)")
	}
}

// TestHandleOpLocUMissingLocRejected verifies Server.GetLoc nil → UnsetMapFlag + clearPendingAction.
// Fix: seeds component + listener + inv so the discriminating gate is the missing-loc check.
// At 244 the loc lookup moves AFTER the inv check (TS OpLocUHandler.ts:52-57).
func TestHandleOpLocUMissingLocRejected(t *testing.T) {
	s, p, _, cc := makeOpLocFixture(t)
	// Seed all prerequisites so the missing-loc gate is discriminating.
	seedComponentTypes(t, s, map[int]*objtype.ComponentType{
		149: {RootLayer: 149, Interactable: true, Usable: true},
	})
	p.tabs[0] = 149
	if s.invs == nil {
		s.invs = make(map[int]*inventory.Inventory)
	}
	inv := inventory.New(93, 28, inventory.StackNormal)
	inv.Items[3] = &inventory.Item{Id: 1511, Count: 1}
	s.invs[93] = inv
	p.invListenOnCom(93, 149, -1)
	p.targetOp = 7 // stale pending action sentinel

	received := drainConn(t, cc)
	// locId 999 is not registered in fixture zone.
	_, _ = handleOpLocU(p, p2x6Payload(100, 100, 999, 1511, 3, 149))
	p.client.flushWrite()
	got := <-received

	if len(got) == 0 {
		t.Fatal("expected UnsetMapFlag for missing loc, got nothing")
	}
	if p.target != nil {
		t.Error("target should remain nil for missing loc")
	}
	if p.targetOp == -1 {
		t.Errorf("targetOp cleared to -1; 254 @2e3bcf43: rejection branches no longer clearPendingAction (was: clearPendingAction at 244 missing-loc reject)")
	}
}

// TestHandleOpLocUMissingLocTypeRejected — OVERTURNED at 244.
// At 225 goscape had a defensive locType check after GetLoc. At 244 the
// TS OpLocUHandler.ts has no such check and goscape follows suit.
// The handler now succeeds for a loc whose typeID has no registered LocType.
// We seed all prerequisites; the interaction must be set normally.
func TestHandleOpLocUMissingLocTypeRejected(t *testing.T) {
	s, p, _, _ := makeOpLocFixture(t)

	// Seed component (Interactable at 244).
	seedComponentTypes(t, s, map[int]*objtype.ComponentType{
		149: {RootLayer: 149, Interactable: true, Usable: true},
	})
	p.tabs[0] = 149
	if s.invs == nil {
		s.invs = make(map[int]*inventory.Inventory)
	}
	inv := inventory.New(93, 28, inventory.StackNormal)
	inv.Items[3] = &inventory.Item{Id: 1511, Count: 1}
	s.invs[93] = inv
	p.invListenOnCom(93, 149, -1)

	// Place a loc with typeID 77 but no registered LocType.
	extraLoc := entitypkg.NewLoc(0, 100, 100, 1, 1, entitypkg.LifecycleForever, 77, 10, 0)
	zn := s.zoneMap.Get(0, 100, 100)
	zn.Locs = append(zn.Locs, extraLoc)
	extraLoc.IsActive = true

	// 244: no locType check — handler must set interaction normally.
	if _, err := handleOpLocU(p, p2x6Payload(100, 100, 77, 1511, 3, 149)); err != nil {
		t.Fatalf("handleOpLocU: %v", err)
	}
	if p.target != extraLoc {
		t.Errorf("target: got %v, want extraLoc (loctype check dropped at 244)", p.target)
	}
	if p.targetOp != targetOpLocU {
		t.Errorf("targetOp: got %d, want targetOpLocU (%d)", p.targetOp, targetOpLocU)
	}
}

// TestHandleOpLocClearsExistingInteraction verifies any pre-existing interaction is cleared.
func TestHandleOpLocClearsExistingInteraction(t *testing.T) {
	s, p, loc, _ := makeOpLocFixture(t)

	// Pre-set an interaction with a fake npc at slot 1.
	typ := &objtype.NpcType{ID: 0, DebugName: "test"}
	npc := NewNpc(1, 0, 100, 100, 0, typ)
	npc.nid = 1
	s.npcs[1] = npc
	p.SetInteraction(InteractionEngine, npc, 3, -1)
	if p.target != npc {
		t.Fatal("setup: pre-existing target should be npc")
	}

	if _, err := handleOpLoc1(p, p2x3Payload(100, 100, 42)); err != nil {
		t.Fatalf("handleOpLoc1: %v", err)
	}

	if p.target != loc {
		t.Errorf("target: got %v, want loc (existing npc interaction should be replaced)", p.target)
	}
	if p.targetOp != 1 {
		t.Errorf("targetOp: got %d, want 1", p.targetOp)
	}
}

// TestHandleOpLocUListenerClearsPendingAction pins the 244 delta: listener-not-found
// reject now calls clearPendingAction (TS OpLocUHandler.ts:38-43).
func TestHandleOpLocUListenerClearsPendingAction(t *testing.T) {
	s, p, _, cc := makeOpLocFixture(t)
	seedComponentTypes(t, s, map[int]*objtype.ComponentType{
		149: {RootLayer: 149, Interactable: true, Usable: true},
	})
	p.tabs[0] = 149
	// No invListenOnCom → listener-missing gate fires.
	p.targetOp = 7 // stale pending action sentinel

	received := drainConn(t, cc)
	_, _ = handleOpLocU(p, p2x6Payload(100, 100, 42, 1511, 3, 149))
	p.client.flushWrite()
	got := <-received

	if len(got) == 0 {
		t.Fatal("expected UnsetMapFlag for missing listener, got nothing")
	}
	if p.targetOp == -1 {
		t.Errorf("targetOp cleared to -1; 254 @2e3bcf43: rejection branches no longer clearPendingAction (was: clearPendingAction at 244 listener reject)")
	}
}

// TestHandleOpLocUMissingListenerRejected verifies that a useCom with no
// registered listener → UnsetMapFlag, no state change.
// S6p closes S6m-D3: per TS OpLocUHandler.ts:50-66, the handler must
// reject wire tuples whose useCom isn't in the player's registered
// listeners.
func TestHandleOpLocUMissingListenerRejected(t *testing.T) {
	s, p, _, cc := makeOpLocFixture(t)
	// Seed component so the component gate passes; listener-missing gate fires next.
	seedComponentTypes(t, s, map[int]*objtype.ComponentType{
		149: {RootLayer: 149, Interactable: true, Usable: true},
	})
	p.tabs[0] = 149
	// NO invListenOnCom — the map stays empty.
	if s.invs == nil {
		s.invs = make(map[int]*inventory.Inventory)
	}
	s.invs[93] = inventory.New(93, 28, inventory.StackNormal)

	p.lastUseItem = 77 // sentinel: must stay unchanged
	received := drainConn(t, cc)
	_, _ = handleOpLocU(p, p2x6Payload(100, 100, 42, 1511, 3, 149))
	p.client.flushWrite()
	got := <-received

	if len(got) == 0 {
		t.Fatal("expected UnsetMapFlag for missing listener, got nothing")
	}
	if p.target != nil {
		t.Error("target should remain nil for missing listener")
	}
	if p.lastUseItem != 77 {
		t.Errorf("lastUseItem leaked through rejected handler: got %d, want 77", p.lastUseItem)
	}
}

// TestHandleOpLocUInvalidSlotRejected verifies useSlot outside the
// registered inv's capacity → UnsetMapFlag. HasAt returns false when
// slot is OOB (pkg/inventory.Inventory.Get bounds-checks).
func TestHandleOpLocUInvalidSlotRejected(t *testing.T) {
	s, p, _, cc := makeOpLocFixture(t)
	// Seed component so the component gate passes; inv-slot-OOB gate fires next.
	seedComponentTypes(t, s, map[int]*objtype.ComponentType{
		149: {RootLayer: 149, Interactable: true, Usable: true},
	})
	p.tabs[0] = 149
	if s.invs == nil {
		s.invs = make(map[int]*inventory.Inventory)
	}
	s.invs[93] = inventory.New(93, 28, inventory.StackNormal) // capacity 28
	p.invListenOnCom(93, 149, -1)

	p.lastUseItem = 77 // sentinel: must stay unchanged
	received := drainConn(t, cc)
	// useSlot = 99, OOB for a capacity-28 inv.
	_, _ = handleOpLocU(p, p2x6Payload(100, 100, 42, 1511, 99, 149))
	p.client.flushWrite()
	got := <-received

	if len(got) == 0 {
		t.Fatal("expected UnsetMapFlag for invalid slot, got nothing")
	}
	if p.target != nil {
		t.Error("target should remain nil for invalid slot")
	}
	if p.lastUseItem != 77 {
		t.Errorf("lastUseItem leaked through rejected handler: got %d, want 77", p.lastUseItem)
	}
}

// TestHandleOpLocUItemMismatchRejected verifies that when slot 3 holds
// a different item id than useObj, the handler rejects.
func TestHandleOpLocUItemMismatchRejected(t *testing.T) {
	s, p, _, cc := makeOpLocFixture(t)
	// Seed component so the component gate passes; item-mismatch gate fires next.
	seedComponentTypes(t, s, map[int]*objtype.ComponentType{
		149: {RootLayer: 149, Interactable: true, Usable: true},
	})
	p.tabs[0] = 149
	if s.invs == nil {
		s.invs = make(map[int]*inventory.Inventory)
	}
	inv := inventory.New(93, 28, inventory.StackNormal)
	inv.Items[3] = &inventory.Item{Id: 9999, Count: 1} // NOT 1511
	s.invs[93] = inv
	p.invListenOnCom(93, 149, -1)

	p.lastUseItem = 77 // sentinel: must stay unchanged
	received := drainConn(t, cc)
	_, _ = handleOpLocU(p, p2x6Payload(100, 100, 42, 1511, 3, 149)) // claims 1511
	p.client.flushWrite()
	got := <-received

	if len(got) == 0 {
		t.Fatal("expected UnsetMapFlag for item mismatch, got nothing")
	}
	if p.target != nil {
		t.Error("target should remain nil for item mismatch")
	}
	if p.lastUseItem != 77 {
		t.Errorf("lastUseItem leaked through rejected handler: got %d, want 77", p.lastUseItem)
	}
}

// TestHandleOpLocUHappyPathWithOtherPlayerInv verifies Source != -1
// (other-player-inv, e.g., bank/trade viewer) also works through
// resolveListenerInv.
func TestHandleOpLocUHappyPathWithOtherPlayerInv(t *testing.T) {
	s, p, loc, _ := makeOpLocFixture(t)

	// Seed component so the component gate passes.
	seedComponentTypes(t, s, map[int]*objtype.ComponentType{
		149: {RootLayer: 149, Interactable: true, Usable: true},
	})
	p.tabs[0] = 149

	// Create a second player at slot 2 with inv type 93 containing
	// the claimed item at the claimed slot.
	other, _ := newTestPlayer(t)
	other.slot = 2
	other.uid = 0xDEADBEEF // arbitrary UID; must use UID not slot in invListenOnCom
	other.active = true
	other.invs = map[int]*inventory.Inventory{}
	inv := inventory.New(93, 28, inventory.StackNormal)
	inv.Items[3] = &inventory.Item{Id: 1511, Count: 1}
	other.invs[93] = inv
	other.slot = 2
	s.players.set(2, other)

	// Register listener pointing at other's uid (not slot) for inv type 93.
	p.invListenOnCom(93, 149, 0xDEADBEEF)

	if _, err := handleOpLocU(p, p2x6Payload(100, 100, 42, 1511, 3, 149)); err != nil {
		t.Fatalf("handleOpLocU: %v", err)
	}
	if p.target != loc {
		t.Errorf("target: got %v, want loc", p.target)
	}
}

// TestHandleOpLocUMembersOnFreeWorldRejected — S6z closes S6m-D4.
func TestHandleOpLocUMembersOnFreeWorldRejected(t *testing.T) {
	s, p, _, cc := makeOpLocFixture(t)
	// Seed component so the component gate passes; members-free-world gate fires next.
	seedComponentTypes(t, s, map[int]*objtype.ComponentType{
		149: {RootLayer: 149, Interactable: true, Usable: true},
	})
	p.tabs[0] = 149
	s.cfg.NodeMembers = false
	if s.objTypes == nil {
		s.objTypes = &objtype.ObjTypeConfigs{Configs: make([]*objtype.ObjType, 2000)}
	}
	s.objTypes.Configs[1511] = &objtype.ObjType{
		ID: 1511, DebugName: "members_item",
		Members: true,
	}
	if s.invs == nil {
		s.invs = make(map[int]*inventory.Inventory)
	}
	inv := inventory.New(93, 28, inventory.StackNormal)
	inv.Items[3] = &inventory.Item{Id: 1511, Count: 1}
	s.invs[93] = inv
	p.invListenOnCom(93, 149, -1)

	received := drainConn(t, cc)
	_, _ = handleOpLocU(p, p2x6Payload(100, 100, 42, 1511, 3, 149))
	p.client.flushWrite()
	got := <-received

	if len(got) == 0 {
		t.Fatal("expected UnsetMapFlag/MessageGame packet; got nothing")
	}
	if p.target != nil {
		t.Error("target should remain nil for members-on-free rejection")
	}
}

// TestHandleOpLocUMembersOnFreeWorldClearsPendingAction — ordering pin:
// ClearPendingAction must fire BEFORE the members-only check, so a stale
// pending action is cleared even when the members reject path fires.
// Matches TS OpLocUHandler.ts:68 (clearPendingAction before members check).
func TestHandleOpLocUMembersOnFreeWorldClearsPendingAction(t *testing.T) {
	s, p, loc, cc := makeOpLocFixture(t)
	// Seed component so the component gate passes; members-free-world gate fires next.
	seedComponentTypes(t, s, map[int]*objtype.ComponentType{
		149: {RootLayer: 149, Interactable: true, Usable: true},
	})
	p.tabs[0] = 149
	s.cfg.NodeMembers = false
	if s.objTypes == nil {
		s.objTypes = &objtype.ObjTypeConfigs{Configs: make([]*objtype.ObjType, 2000)}
	}
	s.objTypes.Configs[1511] = &objtype.ObjType{
		ID: 1511, DebugName: "members_item",
		Members: true,
	}
	if s.invs == nil {
		s.invs = make(map[int]*inventory.Inventory)
	}
	inv := inventory.New(93, 28, inventory.StackNormal)
	inv.Items[3] = &inventory.Item{Id: 1511, Count: 1}
	s.invs[93] = inv
	p.invListenOnCom(93, 149, -1)

	// Pre-seed stale pending action — proves members reject clears it.
	p.targetOp = 99
	p.target = loc

	received := drainConn(t, cc)
	_, _ = handleOpLocU(p, p2x6Payload(100, 100, 42, 1511, 3, 149))
	p.client.flushWrite()
	got := <-received

	if len(got) == 0 {
		t.Fatal("expected MessageGame + UnsetMapFlag for members-on-free, got nothing")
	}
	// Ordering pin: ClearPendingAction must have run before members reject
	// (TS OpLocUHandler.ts:69-75 @2e3bcf43 — unchanged at the 254 pin).
	if p.targetOp != -1 {
		t.Errorf("targetOp: got %d, want -1 (cleared by ClearPendingAction before members reject)", p.targetOp)
	}
	if p.target != nil {
		t.Error("target: want nil (ClearPendingAction precedes the members gate)")
	}
}

// TestHandleOpLoc1SetsOpcalled verifies success path sets p.opcalled=true.
func TestHandleOpLoc1SetsOpcalled(t *testing.T) {
	_, p, _, _ := makeOpLocFixture(t)

	if _, err := handleOpLoc1(p, p2x3Payload(100, 100, 42)); err != nil {
		t.Fatalf("handleOpLoc1: %v", err)
	}

	if !p.opcalled {
		t.Error("opcalled: want true after successful handleOpLoc1, got false")
	}
}

// TestHandleOpLocUMembersOnMembersWorldAllowed — gate only fires on free.
func TestHandleOpLocUMembersOnMembersWorldAllowed(t *testing.T) {
	s, p, loc, _ := makeOpLocFixture(t)
	// Seed component so the component gate passes.
	seedComponentTypes(t, s, map[int]*objtype.ComponentType{
		149: {RootLayer: 149, Interactable: true, Usable: true},
	})
	p.tabs[0] = 149
	s.cfg.NodeMembers = true
	if s.objTypes == nil {
		s.objTypes = &objtype.ObjTypeConfigs{Configs: make([]*objtype.ObjType, 2000)}
	}
	s.objTypes.Configs[1511] = &objtype.ObjType{
		ID: 1511, DebugName: "members_item",
		Members: true,
	}
	if s.invs == nil {
		s.invs = make(map[int]*inventory.Inventory)
	}
	inv := inventory.New(93, 28, inventory.StackNormal)
	inv.Items[3] = &inventory.Item{Id: 1511, Count: 1}
	s.invs[93] = inv
	p.invListenOnCom(93, 149, -1)

	if _, err := handleOpLocU(p, p2x6Payload(100, 100, 42, 1511, 3, 149)); err != nil {
		t.Fatalf("handleOpLocU: %v", err)
	}
	if p.target != loc {
		t.Errorf("target: got %v, want loc (members world should allow)", p.target)
	}
}
