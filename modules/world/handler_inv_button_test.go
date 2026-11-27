package world

import (
	"testing"

	"github.com/zsrv/goscape/pkg/inventory"
	io2 "github.com/zsrv/goscape/pkg/io/isaac"
	"github.com/zsrv/goscape/pkg/objtype"
	"github.com/zsrv/goscape/pkg/script"
)

// invButtonPayload encodes a 6-byte INV_BUTTON1-5 payload (obj:G2 slot:G2 com:G2).
func invButtonPayload(obj, slot, com int) []byte {
	return []byte{
		byte(obj >> 8), byte(obj),
		byte(slot >> 8), byte(slot),
		byte(com >> 8), byte(com),
	}
}

// invButtonDPayload encodes a 7-byte INV_BUTTOND payload
// (component:G2 slot:G2 targetSlot:G2 mode:G1).
// TS InvButtonDDecoder.ts (244): added trailing mode g1, size 6→7.
func invButtonDPayload(com, slot, targetSlot int) []byte {
	return invButtonDPayloadWithMode(com, slot, targetSlot, 0)
}

// invButtonDPayloadWithMode encodes a 7-byte INV_BUTTOND payload with an
// explicit mode byte. TS InvButtonDDecoder.ts (244): mode is the 7th byte.
func invButtonDPayloadWithMode(com, slot, targetSlot, mode int) []byte {
	return []byte{
		byte(com >> 8), byte(com),
		byte(slot >> 8), byte(slot),
		byte(targetSlot >> 8), byte(targetSlot),
		byte(mode),
	}
}

// setupInvButtonServer returns a Server + Player pre-wired with a world inv at
// invType=93, com=149, source=-1. Item id=555, count=1 lives at slot=3.
func setupInvButtonServer(t *testing.T) (*Server, *Player) {
	t.Helper()
	s := newTestServer(t)
	s.scriptProvider = script.NewProvider()
	s.configsView = serverConfigsView{s: s}
	s.invLookup = invLookupView{s: s}
	s.npcLookup = serverNpcLookup{s: s}
	s.invs = make(map[int]*inventory.Inventory)
	inv := inventory.New(93, 28, inventory.StackNormal)
	inv.Items[3] = &inventory.Item{Id: 555, Count: 1}
	s.invs[93] = inv
	p, _ := newTestPlayer(t)
	p.client.server = s
	p.invListenOnCom(93, 149, -1)
	return s, p
}

// --- INV_BUTTON1-5 tests ---

// TestHandleInvButtonDelayed pins that a delayed player causes a drop.
// At the 254 pin the delayed check is FIRST (TS InvButtonHandler.ts:15-18
// @2e3bcf43; 244 had it after validation).
func TestHandleInvButtonDelayed(t *testing.T) {
	s, p := setupInvButtonServer(t)
	seedComponentTypes(t, s, map[int]*objtype.ComponentType{
		149: {RootLayer: 149, InventoryOptions: []string{"option1", "", "", "", ""}},
	})
	p.tabs[0] = 149
	s.currentTick = 5
	p.delayed = true
	p.delayedUntil = 10

	_, _ = s.handleInvButton(p, invButtonPayload(555, 3, 149), 1)

	if p.lastItem != -1 {
		t.Errorf("lastItem: got %d, want -1 (not set when delayed)", p.lastItem)
	}
	if p.lastSlot != -1 {
		t.Errorf("lastSlot: got %d, want -1 (not set when delayed)", p.lastSlot)
	}
}

// TestHandleInvButtonShortPayload pins that payloads under 6 bytes are dropped.
func TestHandleInvButtonShortPayload(t *testing.T) {
	s, p := setupInvButtonServer(t)

	_, _ = s.handleInvButton(p, []byte{0, 0, 0, 0}, 1)

	if p.lastItem != -1 || p.lastSlot != -1 {
		t.Error("state mutated on short payload")
	}
}

// TestHandleInvButtonDShortPayload pins that payloads under 7 bytes are
// dropped. INV_BUTTOND grew from 6 to 7 bytes in 244 (trailing mode G1).
// A 6-byte payload must be rejected before any state change even when all
// other conditions (component, listener, inv) are valid.
// TS InvButtonDDecoder.ts (244).
func TestHandleInvButtonDShortPayload(t *testing.T) {
	s, p := setupInvButtonServer(t)
	seedComponentTypes(t, s, map[int]*objtype.ComponentType{
		149: {RootLayer: 149, Draggable: true},
	})
	p.tabs[0] = 149

	// 6-byte payload is now short (244: size=7); encode component=149 so the
	// component gate cannot mask the size rejection
	payload6 := []byte{
		byte(149 >> 8), byte(149),
		byte(3 >> 8), byte(3),
		byte(5 >> 8), byte(5),
	}
	_, _ = s.handleInvButtonD(p, payload6)

	if p.lastSlot != -1 {
		t.Error("state mutated on 6-byte payload (need 7; size gate should reject)")
	}
}

// TestHandleInvButtonDModeByteParsed pins that a 7-byte INV_BUTTOND payload
// is accepted (mode byte read, handler proceeds past short-payload gate).
// TS InvButtonDDecoder.ts (244): mode=g1() added as 7th byte. The handler
// currently has "// todo: pass message.mode to script" — mode is decoded but
// not yet forwarded to the script.
func TestHandleInvButtonDModeByteParsed(t *testing.T) {
	s, p := setupInvButtonServer(t)
	seedComponentTypes(t, s, map[int]*objtype.ComponentType{
		149: {RootLayer: 149, Draggable: true},
	})
	p.tabs[0] = 149
	sf := &script.ScriptFile{
		Name:        "[inv_buttond,149]",
		LookupKey:   script.LookupKeyForType(script.TriggerInvButtonD, 149),
		Opcodes:     []script.Opcode{script.OpReturn},
		IntOperands: []int32{0}, StringOperands: []string{""}, InstructionCount: 1,
	}
	s.scriptProvider.Register(sf)

	// mode=2 in the trailing byte; handler accepts it and runs the script
	_, _ = s.handleInvButtonD(p, invButtonDPayloadWithMode(149, 3, 5, 2))

	if p.lastSlot != 3 {
		t.Errorf("lastSlot: got %d, want 3 (7-byte payload with mode=2 must be accepted)", p.lastSlot)
	}
	if p.lastTargetSlot != 5 {
		t.Errorf("lastTargetSlot: got %d, want 5", p.lastTargetSlot)
	}
}

// TestHandleInvButtonNoListener pins that a comId absent from invListeners
// causes a drop (mirrors TS InvButtonHandler.ts:24-27).
func TestHandleInvButtonNoListener(t *testing.T) {
	s, p := setupInvButtonServer(t)
	seedComponentTypes(t, s, map[int]*objtype.ComponentType{
		999: {RootLayer: 999, InventoryOptions: []string{"option1", "", "", "", ""}},
	})
	p.tabs[0] = 999

	// com=999 not registered as inv listener
	_, _ = s.handleInvButton(p, invButtonPayload(555, 3, 999), 1)

	if p.lastItem != -1 {
		t.Error("lastItem mutated despite no listener")
	}
}

// TestHandleInvButtonNilInv pins that a listener whose inv cannot be resolved
// causes a drop (mirrors TS InvButtonHandler.ts:29-32).
func TestHandleInvButtonNilInv(t *testing.T) {
	s, p := setupInvButtonServer(t)
	seedComponentTypes(t, s, map[int]*objtype.ComponentType{
		149: {RootLayer: 149, InventoryOptions: []string{"option1", "", "", "", ""}},
	})
	p.tabs[0] = 149
	delete(s.invs, 93) // break the world-inv so resolveListenerInv returns nil

	_, _ = s.handleInvButton(p, invButtonPayload(555, 3, 149), 1)

	if p.lastItem != -1 {
		t.Error("lastItem mutated despite nil inventory")
	}
}

// TestHandleInvButtonItemMismatch pins that HasAt(slot, obj) false causes a
// drop (mirrors TS InvButtonHandler.ts:29-32: validSlot + hasAt checks).
func TestHandleInvButtonItemMismatch(t *testing.T) {
	s, p := setupInvButtonServer(t)
	seedComponentTypes(t, s, map[int]*objtype.ComponentType{
		149: {RootLayer: 149, InventoryOptions: []string{"option1", "", "", "", ""}},
	})
	p.tabs[0] = 149

	// obj=9999 is not at slot 3 (inv has id=555)
	_, _ = s.handleInvButton(p, invButtonPayload(9999, 3, 149), 1)

	if p.lastItem != -1 {
		t.Error("lastItem mutated despite item mismatch")
	}
}

// TestHandleInvButtonSetsStateAndRunsScript pins the happy path: valid payload
// sets lastItem/lastSlot and fires the matching [inv_button1,<com>] script
// (mirrors TS InvButtonHandler.ts:49-58).
func TestHandleInvButtonSetsStateAndRunsScript(t *testing.T) {
	s, p := setupInvButtonServer(t)
	seedComponentTypes(t, s, map[int]*objtype.ComponentType{
		149: {RootLayer: 149, InventoryOptions: []string{"option1", "", "", "", ""}},
	})
	p.tabs[0] = 149
	sf := &script.ScriptFile{
		Name:        "[inv_button1,149]",
		LookupKey:   script.LookupKeyForType(script.TriggerInvButton1, 149),
		Opcodes:     []script.Opcode{script.OpReturn},
		IntOperands: []int32{0}, StringOperands: []string{""}, InstructionCount: 1,
	}
	s.scriptProvider.Register(sf)

	_, _ = s.handleInvButton(p, invButtonPayload(555, 3, 149), 1)

	if p.lastItem != 555 {
		t.Errorf("lastItem: got %d, want 555", p.lastItem)
	}
	if p.lastSlot != 3 {
		t.Errorf("lastSlot: got %d, want 3", p.lastSlot)
	}
	// Script returns immediately — no suspension.
	if p.activeScript != nil {
		t.Error("activeScript: want nil after RETURN, got non-nil")
	}
}

// TestHandleInvButtonOpVariant pins that op=2 looks up TriggerInvButton2
// (not TriggerInvButton1). Registers a Button2-specific script and
// confirms it fires for op=2.
func TestHandleInvButtonOpVariant(t *testing.T) {
	s, p := setupInvButtonServer(t)
	seedComponentTypes(t, s, map[int]*objtype.ComponentType{
		149: {RootLayer: 149, InventoryOptions: []string{"o1", "o2", "", "", ""}},
	})
	p.tabs[0] = 149
	sf := &script.ScriptFile{
		Name:        "[inv_button2,149]",
		LookupKey:   script.LookupKeyForType(script.TriggerInvButton2, 149),
		Opcodes:     []script.Opcode{script.OpReturn},
		IntOperands: []int32{0}, StringOperands: []string{""}, InstructionCount: 1,
	}
	s.scriptProvider.Register(sf)

	_, _ = s.handleInvButton(p, invButtonPayload(555, 3, 149), 2)

	// Confirm handler reached the dispatch block (state was mutated).
	if p.lastItem != 555 {
		t.Errorf("lastItem: got %d, want 555 (handler must reach dispatch branch)", p.lastItem)
	}
	if p.lastSlot != 3 {
		t.Errorf("lastSlot: got %d, want 3 (handler must reach dispatch branch)", p.lastSlot)
	}
	// Script for Button2 fired and returned — no suspension.
	if p.activeScript != nil {
		t.Error("activeScript: want nil after RETURN (Button2 script should have fired)")
	}
}

// --- INV_BUTTOND tests ---

// TestHandleInvButtonDNoListener pins that a comId absent from invListeners
// causes a drop (mirrors TS InvButtonDHandler.ts:18-22).
func TestHandleInvButtonDNoListener(t *testing.T) {
	s, p := setupInvButtonServer(t)
	seedComponentTypes(t, s, map[int]*objtype.ComponentType{
		999: {RootLayer: 999, Draggable: true},
	})
	p.tabs[0] = 999

	_, _ = s.handleInvButtonD(p, invButtonDPayload(999, 3, 5))

	if p.lastSlot != -1 {
		t.Error("lastSlot mutated despite no listener")
	}
}

// TestHandleInvButtonDNilInv pins that an unresolvable inv causes a drop.
func TestHandleInvButtonDNilInv(t *testing.T) {
	s, p := setupInvButtonServer(t)
	seedComponentTypes(t, s, map[int]*objtype.ComponentType{
		149: {RootLayer: 149, Draggable: true},
	})
	p.tabs[0] = 149
	delete(s.invs, 93)

	_, _ = s.handleInvButtonD(p, invButtonDPayload(149, 3, 5))

	if p.lastSlot != -1 {
		t.Error("lastSlot mutated despite nil inventory")
	}
}

// TestHandleInvButtonDSlotOOB pins that a slot or targetSlot outside
// inv.Capacity causes a drop (mirrors TS InvButtonDHandler.ts:27:
// validSlot(slot) || validSlot(targetSlot) false).
func TestHandleInvButtonDSlotOOB(t *testing.T) {
	s, p := setupInvButtonServer(t)
	seedComponentTypes(t, s, map[int]*objtype.ComponentType{
		149: {RootLayer: 149, Draggable: true},
	})
	p.tabs[0] = 149

	// inv capacity=28; slot=28 is OOB
	_, _ = s.handleInvButtonD(p, invButtonDPayload(149, 28, 5))

	if p.lastSlot != -1 {
		t.Error("lastSlot mutated despite OOB slot")
	}
}

// TestHandleInvButtonDSourceEmpty pins that an empty source slot causes a drop
// (mirrors TS InvButtonDHandler.ts:27: inv.get(slot) falsy).
func TestHandleInvButtonDSourceEmpty(t *testing.T) {
	s, p := setupInvButtonServer(t)
	seedComponentTypes(t, s, map[int]*objtype.ComponentType{
		149: {RootLayer: 149, Draggable: true},
	})
	p.tabs[0] = 149

	// slot=10 has no item (only slot 3 is populated)
	_, _ = s.handleInvButtonD(p, invButtonDPayload(149, 10, 5))

	if p.lastSlot != -1 {
		t.Error("lastSlot mutated despite empty source slot")
	}
}

// TestHandleInvButtonDDelayedRevert pins that a delayed player triggers
// an UpdateInvPartial revert packet and does NOT set lastSlot/lastTargetSlot
// (mirrors TS InvButtonDHandler.ts:31-35: UpdateInvPartial + return false).
func TestHandleInvButtonDDelayedRevert(t *testing.T) {
	s := newTestServer(t)
	s.scriptProvider = script.NewProvider()
	s.configsView = serverConfigsView{s: s}
	s.invs = make(map[int]*inventory.Inventory)
	s.currentTick = 5
	inv := inventory.New(93, 28, inventory.StackNormal)
	inv.Items[3] = &inventory.Item{Id: 555, Count: 1}
	s.invs[93] = inv

	p, cc := newTestPlayer(t)
	p.client.server = s
	p.client.encryptor = io2.New([4]uint32{1, 2, 3, 4})
	p.invListenOnCom(93, 149, -1)
	seedComponentTypes(t, s, map[int]*objtype.ComponentType{
		149: {RootLayer: 149, Draggable: true},
	})
	p.tabs[0] = 149
	p.delayed = true
	p.delayedUntil = 10

	received := drainConn(t, cc)
	_, _ = s.handleInvButtonD(p, invButtonDPayload(149, 3, 5))
	p.client.flushWrite()
	got := <-received

	if len(got) == 0 {
		t.Error("delayed INV_BUTTOND: want UpdateInvPartial revert packet, got none")
	}
	if p.lastSlot != -1 {
		t.Errorf("lastSlot: got %d, want -1 (not set when delayed)", p.lastSlot)
	}
	if p.lastTargetSlot != -1 {
		t.Errorf("lastTargetSlot: got %d, want -1 (not set when delayed)", p.lastTargetSlot)
	}
}

// TestHandleInvButtonDSetsStateAndRunsScript pins the happy path: valid payload
// sets lastSlot/lastTargetSlot and fires [inv_buttond,<com>]
// (mirrors TS InvButtonDHandler.ts:37-51).
func TestHandleInvButtonDSetsStateAndRunsScript(t *testing.T) {
	s, p := setupInvButtonServer(t)
	seedComponentTypes(t, s, map[int]*objtype.ComponentType{
		149: {RootLayer: 149, Draggable: true},
	})
	p.tabs[0] = 149
	sf := &script.ScriptFile{
		Name:        "[inv_buttond,149]",
		LookupKey:   script.LookupKeyForType(script.TriggerInvButtonD, 149),
		Opcodes:     []script.Opcode{script.OpReturn},
		IntOperands: []int32{0}, StringOperands: []string{""}, InstructionCount: 1,
	}
	s.scriptProvider.Register(sf)

	_, _ = s.handleInvButtonD(p, invButtonDPayload(149, 3, 5))

	if p.lastSlot != 3 {
		t.Errorf("lastSlot: got %d, want 3", p.lastSlot)
	}
	if p.lastTargetSlot != 5 {
		t.Errorf("lastTargetSlot: got %d, want 5", p.lastTargetSlot)
	}
	if p.activeScript != nil {
		t.Error("activeScript: want nil after RETURN, got non-nil")
	}
}

// --- InvButton component gate + protect tests ---

// TestHandleInvButton_NilComponentRejects pins that registry-empty for comId
// causes the handler to bail before reading lastItem/lastSlot.
func TestHandleInvButton_NilComponentRejects(t *testing.T) {
	s, p := setupInvButtonServer(t)
	// no seedComponentTypes call → registry empty for com=149
	if _, err := s.handleInvButton(p, invButtonPayload(555, 3, 149), 1); err != nil {
		t.Fatalf("handleInvButton: %v", err)
	}
	if p.lastItem != -1 {
		t.Errorf("lastItem: got %d, want -1 (nil component should reject)", p.lastItem)
	}
}

// TestHandleInvButton_BlankOptionIsAccepted pins TS InvButtonHandler.ts:29-32
// @2e3bcf43 — `if (!com.iop || com.iop[message.op - 1] === null) return false;`
// — together with how iop is decoded (`com.iop[i] = dat.gjstr()`,
// Component.ts:142-145): a blank option is the string ”, not null, so it
// passes the gate. Only a component with no option array is rejected.
func TestHandleInvButton_BlankOptionIsAccepted(t *testing.T) {
	s, p := setupInvButtonServer(t)
	seedComponentTypes(t, s, map[int]*objtype.ComponentType{
		149: {RootLayer: 149, InventoryOptions: []string{"option1", "", "", "", ""}},
	})
	p.tabs[0] = 149

	// op=2 → InventoryOptions[1]="" → accepted
	if _, err := s.handleInvButton(p, invButtonPayload(555, 3, 149), 2); err != nil {
		t.Fatalf("handleInvButton: %v", err)
	}
	if p.lastItem != 555 {
		t.Errorf("lastItem: got %d, want 555 (a blank option is not a missing one)", p.lastItem)
	}
}

// TestHandleInvButton_NoOptionArrayRejects: `!com.iop`.
func TestHandleInvButton_NoOptionArrayRejects(t *testing.T) {
	s, p := setupInvButtonServer(t)
	seedComponentTypes(t, s, map[int]*objtype.ComponentType{
		149: {RootLayer: 149},
	})
	p.tabs[0] = 149

	if _, err := s.handleInvButton(p, invButtonPayload(555, 3, 149), 2); err != nil {
		t.Fatalf("handleInvButton: %v", err)
	}
	if p.lastItem != -1 {
		t.Errorf("lastItem: got %d, want -1 (component has no inventory options)", p.lastItem)
	}
}

// TestHandleInvButton_NotVisibleRejects pins that root-not-in-tabs rejects.
func TestHandleInvButton_NotVisibleRejects(t *testing.T) {
	s, p := setupInvButtonServer(t)
	seedComponentTypes(t, s, map[int]*objtype.ComponentType{
		149: {RootLayer: 999, InventoryOptions: []string{"option1", "", "", "", ""}},
	})
	// p.tabs left at default — 999 not visible

	if _, err := s.handleInvButton(p, invButtonPayload(555, 3, 149), 1); err != nil {
		t.Fatalf("handleInvButton: %v", err)
	}
	if p.lastItem != -1 {
		t.Errorf("lastItem: got %d, want -1 (not visible should reject)", p.lastItem)
	}
}

// runInvButtonProtectScript wraps runProtectScript with InvButton specifics.
func runInvButtonProtectScript(t *testing.T, op int, rootOverlay, includeRoot bool) bool {
	t.Helper()
	const comId = 149
	const rootLayer = 100
	return runProtectScript(t,
		script.TriggerInvButton1+script.ServerTriggerType(op-1), comId,
		rootLayer, rootOverlay, includeRoot,
		func(s *Server, p *Player) {
			if s.invs == nil {
				s.invs = make(map[int]*inventory.Inventory)
			}
			inv := inventory.New(93, 28, inventory.StackNormal)
			inv.Items[3] = &inventory.Item{Id: 555, Count: 1}
			s.invs[93] = inv
			p.invListenOnCom(93, comId, -1)
		},
		func(s *Server, p *Player) error {
			_, err := s.handleInvButton(p, invButtonPayload(555, 3, comId), op)
			return err
		},
		&objtype.ComponentType{InventoryOptions: []string{"option1", "", "", "", ""}},
	)
}

func TestHandleInvButton_OverlayRootSetsProtectFalse(t *testing.T) {
	if got := runInvButtonProtectScript(t, 1, true, true); got {
		t.Errorf("script suspended: got true, want false (Overlay=true → protect=false)")
	}
}

func TestHandleInvButton_NonOverlayRootSetsProtectTrue(t *testing.T) {
	if got := runInvButtonProtectScript(t, 1, false, true); !got {
		t.Errorf("script suspended: got false, want true (Overlay=false → protect=true)")
	}
}

func TestHandleInvButton_NilRootSetsProtectTrue(t *testing.T) {
	if got := runInvButtonProtectScript(t, 1, false, false); !got {
		t.Errorf("script suspended: got false, want true (nil root → protect=true)")
	}
}

// --- InvButtonD component gate + protect tests ---

func TestHandleInvButtonD_NilComponentRejects(t *testing.T) {
	s, p := setupInvButtonServer(t)
	if _, err := s.handleInvButtonD(p, invButtonDPayload(149, 3, 5)); err != nil {
		t.Fatalf("handleInvButtonD: %v", err)
	}
	if p.lastSlot != -1 {
		t.Errorf("lastSlot: got %d, want -1 (nil component should reject)", p.lastSlot)
	}
}

func TestHandleInvButtonD_NotDraggableRejects(t *testing.T) {
	s, p := setupInvButtonServer(t)
	seedComponentTypes(t, s, map[int]*objtype.ComponentType{
		149: {RootLayer: 149, Draggable: false},
	})
	p.tabs[0] = 149
	if _, err := s.handleInvButtonD(p, invButtonDPayload(149, 3, 5)); err != nil {
		t.Fatalf("handleInvButtonD: %v", err)
	}
	if p.lastSlot != -1 {
		t.Errorf("lastSlot: got %d, want -1 (Draggable=false should reject)", p.lastSlot)
	}
}

func TestHandleInvButtonD_NotVisibleRejects(t *testing.T) {
	s, p := setupInvButtonServer(t)
	seedComponentTypes(t, s, map[int]*objtype.ComponentType{
		149: {RootLayer: 999, Draggable: true},
	})
	if _, err := s.handleInvButtonD(p, invButtonDPayload(149, 3, 5)); err != nil {
		t.Fatalf("handleInvButtonD: %v", err)
	}
	if p.lastSlot != -1 {
		t.Errorf("lastSlot: got %d, want -1 (not visible should reject)", p.lastSlot)
	}
}

func runInvButtonDProtectScript(t *testing.T, rootOverlay, includeRoot bool) bool {
	t.Helper()
	const comId = 149
	const rootLayer = 100
	return runProtectScript(t,
		script.TriggerInvButtonD, comId,
		rootLayer, rootOverlay, includeRoot,
		func(s *Server, p *Player) {
			if s.invs == nil {
				s.invs = make(map[int]*inventory.Inventory)
			}
			inv := inventory.New(93, 28, inventory.StackNormal)
			inv.Items[3] = &inventory.Item{Id: 555, Count: 1}
			s.invs[93] = inv
			p.invListenOnCom(93, comId, -1)
		},
		func(s *Server, p *Player) error {
			_, err := s.handleInvButtonD(p, invButtonDPayload(comId, 3, 5))
			return err
		},
		&objtype.ComponentType{Draggable: true},
	)
}

func TestHandleInvButtonD_OverlayRootSetsProtectFalse(t *testing.T) {
	if got := runInvButtonDProtectScript(t, true, true); got {
		t.Errorf("script suspended: got true, want false (Overlay=true → protect=false)")
	}
}

func TestHandleInvButtonD_NonOverlayRootSetsProtectTrue(t *testing.T) {
	if got := runInvButtonDProtectScript(t, false, true); !got {
		t.Errorf("script suspended: got false, want true (Overlay=false → protect=true)")
	}
}

func TestHandleInvButtonD_NilRootSetsProtectTrue(t *testing.T) {
	if got := runInvButtonDProtectScript(t, false, false); !got {
		t.Errorf("script suspended: got false, want true (nil root → protect=true)")
	}
}
