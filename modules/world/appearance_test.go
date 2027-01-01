package world

import (
	"bytes"
	"testing"

	"github.com/zsrv/goscape/pkg/inventory"
	"github.com/zsrv/goscape/pkg/objtype"
	"github.com/zsrv/goscape/pkg/rsbuf"
)

func synthesizeTypes(t *testing.T) (*objtype.ObjTypeConfigs, *objtype.InvTypeConfigs) {
	t.Helper()
	objs := &objtype.ObjTypeConfigs{
		Configs:     make([]*objtype.ObjType, 10),
		ConfigNames: map[string]int{},
	}
	// id=1: platebody (wearPos=4, wearPos2=6, wearPos3=-1) - hides arms
	objs.Configs[1] = &objtype.ObjType{
		ID: 1, DebugName: "platebody",
		WearPos: 4, WearPos2: 6, WearPos3: -1,
	}
	// id=2: full helm (wearPos=8, wearPos2=0, wearPos3=1)
	objs.Configs[2] = &objtype.ObjType{
		ID: 2, DebugName: "full_helm",
		WearPos: 8, WearPos2: 0, WearPos3: 1,
	}

	invs := &objtype.InvTypeConfigs{
		Configs:     make([]*objtype.InvType, 2),
		ConfigNames: map[string]int{"worn": 0},
		Worn:        0,
	}
	invs.Configs[0] = &objtype.InvType{
		ID: 0, DebugName: "worn",
		Size: 14,
	}
	return objs, invs
}

// appearanceServer is a world with these types and nothing else.
func appearanceServer(objs *objtype.ObjTypeConfigs, invs *objtype.InvTypeConfigs, tick int) *Server {
	return &Server{objTypes: objs, invTypes: invs, invs: map[int]*inventory.Inventory{}, currentTick: tick}
}

func TestGenerateAppearanceNakedPlayer(t *testing.T) {
	objs, invs := synthesizeTypes(t)
	p, _ := newTestPlayer(t)
	p.invs = map[int]*inventory.Inventory{
		invs.Worn: inventory.FromType(invs.Configs[invs.Worn]),
	}

	appearanceServer(objs, invs, 0).generateAppearance(p)

	if len(p.appearanceBuf) == 0 {
		t.Fatal("appearanceBuf should be non-empty")
	}
	if p.lastAppearance != 0 {
		t.Errorf("lastAppearance: got %d, want 0", p.lastAppearance)
	}
	if p.appearanceBuf[0] != 0 {
		t.Errorf("gender byte: got %d, want 0", p.appearanceBuf[0])
	}
	if p.appearanceBuf[1] != 0 {
		t.Errorf("headicons byte: got %d, want 0", p.appearanceBuf[1])
	}
}

func TestGenerateAppearancePlatebodyEquipped(t *testing.T) {
	objs, invs := synthesizeTypes(t)
	p, _ := newTestPlayer(t)
	p.invs = map[int]*inventory.Inventory{
		invs.Worn: inventory.FromType(invs.Configs[invs.Worn]),
	}
	// Equip platebody at slot 4
	p.invs[invs.Worn].Items[4] = &inventory.Item{Id: 1, Count: 1}

	appearanceServer(objs, invs, 0).generateAppearance(p)

	if len(p.appearanceBuf) == 0 {
		t.Fatal("appearanceBuf should be non-empty")
	}
}

// TestGenerateAppearance_UnboundInvDrawsNoEquipment pins TS
// Player.generateAppearance's `let worn = this.getInventory(
// this.appearanceInv)` (Player.ts:1363 @1d25566c) for the default
// appearanceInv of -1 (Player.ts:398): no inventory, so nothing worn is
// drawn — the player shows body parts only until the [login] script binds
// an inventory with buildappearance. goscape used to fall back to the worn
// inventory.
func TestGenerateAppearance_UnboundInvDrawsNoEquipment(t *testing.T) {
	objs, invs := synthesizeTypes(t)
	p, _ := newTestPlayer(t)
	if p.appearanceInv != -1 {
		t.Fatalf("setup: p.appearanceInv should default to -1, got %d", p.appearanceInv)
	}
	p.invs = map[int]*inventory.Inventory{
		invs.Worn: inventory.FromType(invs.Configs[invs.Worn]),
	}
	// A platebody is equipped at slot 4, but no appearance inventory is bound.
	p.invs[invs.Worn].Items[4] = &inventory.Item{Id: 1, Count: 1}

	appearanceServer(objs, invs, 0).generateAppearance(p)

	if len(p.appearanceBuf) == 0 {
		t.Fatal("appearanceBuf should be non-empty")
	}
	// Equipped items use the 2-byte form 0x0200 + id.
	hi, lo := byte((0x200+1)>>8), byte((0x200+1)&0xFF)
	if bytes.Contains(p.appearanceBuf, []byte{hi, lo}) {
		t.Error("appearanceBuf contains the platebody although appearanceInv is unbound (-1)")
	}

	// Bound, the same inventory is drawn.
	p.appearanceInv = invs.Worn
	appearanceServer(objs, invs, 0).generateAppearance(p)
	if !bytes.Contains(p.appearanceBuf, []byte{hi, lo}) {
		t.Error("appearanceBuf missing the platebody after binding appearanceInv to the worn inventory")
	}
}

// TestGenerateAppearanceCustomInvIdHonored pins NAI-21 Task (d) S7c-D1
// closure: when p.appearanceInv is set to a non-Worn inv id, the reader
// must read FROM that inv (not from invs.Worn). This is the actual S7c-D1
// bug-fix proof — the pre-fix reader at appearance.go:27 read p.invs[invs.Worn]
// regardless of p.appearanceInv, so custom-outfit scripts had no effect.
func TestGenerateAppearanceCustomInvIdHonored(t *testing.T) {
	objs, invs := synthesizeTypes(t)

	// Extend the synthesized invs to add a "custom" inv at id=1 (Worn is id=0).
	// synthesizeTypes pre-allocates Configs with len=2, slots [0]=Worn and [1]=nil.
	// Populate slot [1] in place (don't append, which would push to index 2).
	customInvId := 1
	invs.Configs[customInvId] = &objtype.InvType{
		ID: customInvId, DebugName: "custom",
		Size: 14,
	}

	p, _ := newTestPlayer(t)
	p.invs = map[int]*inventory.Inventory{
		invs.Worn:   inventory.FromType(invs.Configs[invs.Worn]), // empty
		customInvId: inventory.FromType(invs.Configs[customInvId]),
	}
	// Worn is empty; custom has a platebody at slot 4.
	p.invs[customInvId].Items[4] = &inventory.Item{Id: 1, Count: 1}
	p.appearanceInv = customInvId

	appearanceServer(objs, invs, 0).generateAppearance(p)

	// The platebody must surface in the appearance buffer because the
	// reader read from p.invs[customInvId], NOT from p.invs[invs.Worn].
	wantSlot4Hi := byte((0x200 | (1 & 0x1FF)) >> 8)
	wantSlot4Lo := byte((0x200 | (1 & 0x1FF)) & 0xFF)
	if !bytes.Contains(p.appearanceBuf, []byte{wantSlot4Hi, wantSlot4Lo}) {
		t.Errorf("appearanceBuf missing platebody from custom inv; reader is " +
			"still reading from invs.Worn (S7c-D1 NOT closed)")
	}
}

// A script can name any inventory: one the player has not used yet, which is
// made (TS Player.getInventory), or one that is the world's.
func TestGenerateAppearance_InventoryOfTheWorldOrNotUsedYet(t *testing.T) {
	objs, invs := synthesizeTypes(t)
	invs.Configs[1] = &objtype.InvType{ID: 1, DebugName: "outfit", Scope: objtype.InvTypeScopeTemp, Size: 14}
	invs.Configs = append(invs.Configs, &objtype.InvType{ID: 2, DebugName: "shop_window", Scope: objtype.InvTypeScopeShared, Size: 14})
	s := appearanceServer(objs, invs, 0)

	shown := inventory.FromType(invs.Configs[2])
	shown.Items[4] = &inventory.Item{Id: 1, Count: 1}
	s.invs[2] = shown

	p, _ := newTestPlayer(t)
	p.appearanceInv = 2
	s.generateAppearance(p)
	if !bytes.Contains(p.appearanceBuf, []byte{0x02, 0x01}) {
		t.Error("the platebody in the world's inventory is not drawn")
	}

	p.appearanceInv = 1
	s.generateAppearance(p)
	if bytes.Contains(p.appearanceBuf, []byte{0x02, 0x01}) {
		t.Error("the platebody is still drawn")
	}
	if p.invs[1] == nil {
		t.Error("the inventory was not made")
	}
}

// TestSetAppearanceInvBindsId pins NAI-22 Bundle 3: SetAppearanceInv
// writes the id to Player.appearanceInv and flips MaskAppearance.
// This is the existing setter (player_script.go:365); the test pins
// its contract independently of integration through client.go login
// wiring (which is harder to unit-test).
func TestSetAppearanceInvBindsId(t *testing.T) {
	p, _ := newTestPlayer(t)
	if p.appearanceInv != -1 {
		t.Fatalf("setup: p.appearanceInv should default to -1, got %d", p.appearanceInv)
	}

	p.SetAppearanceInv(42)

	if p.appearanceInv != 42 {
		t.Errorf("p.appearanceInv: got %d, want 42 (setter must bind id)", p.appearanceInv)
	}
	if p.masks&rsbuf.MaskAppearance == 0 {
		t.Errorf("p.masks: MaskAppearance bit unset (setter must flag for regeneration)")
	}
}

// TestGenerateAppearanceHighItemIdAdditive pins the bitwise-OR-vs-additive bug
// at appearance.go:77. TS Player.ts:1359 uses `p2(0x200 + equip.id)`; the
// pre-fix Go used `0x200 | (equip.Id & 0x1FF)` which silently masks ids >= 512.
// An item id of 600 must encode to 0x0200 + 600 = 0x0458, NOT 0x0200 | (600 & 0x1FF) = 0x0258.
func TestGenerateAppearanceHighItemIdAdditive(t *testing.T) {
	objs, invs := synthesizeTypes(t)
	// Extend Configs to hold id=600.
	bigger := make([]*objtype.ObjType, 700)
	copy(bigger, objs.Configs)
	objs.Configs = bigger
	// id=600: wearPos=4, no hides (wearPos2/3 = -1).
	objs.Configs[600] = &objtype.ObjType{
		ID: 600, DebugName: "high_id_torso",
		WearPos: 4, WearPos2: -1, WearPos3: -1,
	}

	p, _ := newTestPlayer(t)
	p.appearanceInv = invs.Worn // as buildappearance(worn) binds it
	p.invs = map[int]*inventory.Inventory{
		invs.Worn: inventory.FromType(invs.Configs[invs.Worn]),
	}
	p.invs[invs.Worn].Items[4] = &inventory.Item{Id: 600, Count: 1}

	appearanceServer(objs, invs, 0).generateAppearance(p)

	// Expected additive encoding: 0x200 + 600 = 0x458 → high=0x04, low=0x58.
	wantHi := byte((0x200 + 600) >> 8)
	wantLo := byte((0x200 + 600) & 0xFF)
	if !bytes.Contains(p.appearanceBuf, []byte{wantHi, wantLo}) {
		t.Errorf("appearanceBuf missing additive-encoded high item id 600 "+
			"(want 0x%02x 0x%02x); encoder is masking with 0x1FF instead of adding",
			wantHi, wantLo)
	}
	// Negative assertion: the buggy masked form must NOT appear in slot 4
	// (slot 4 is at offset 2 + 4*size; but mask collision with naked-slot zero
	// bytes can produce false positives — assert by direct slot-4 byte readback).
	// Layout: byte 0 gender, 1 headicons, then slots 0..11 each variable-width.
	// All slots 0..3 are -1 body parts → 1 byte (0) each. Slot 4 starts at offset 6.
	gotHi := p.appearanceBuf[6]
	gotLo := p.appearanceBuf[7]
	if gotHi != wantHi || gotLo != wantLo {
		t.Errorf("slot 4 bytes: got 0x%02x 0x%02x, want 0x%02x 0x%02x",
			gotHi, gotLo, wantHi, wantLo)
	}
}

// TestGenerateAppearanceHighBodyPartIdAdditive pins the bitwise-OR-vs-additive
// bug at appearance.go:85. TS Player.ts:1298 uses `0x100 + part`; the pre-fix
// Go used `0x100 | (part & 0xFF)` which silently masks body-part ids >= 256.
// A body-part id of 300 must encode to 0x0100 + 300 = 0x022C, NOT 0x0100 | (300 & 0xFF) = 0x012C.
func TestGenerateAppearanceHighBodyPartIdAdditive(t *testing.T) {
	objs, invs := synthesizeTypes(t)
	p, _ := newTestPlayer(t)
	p.invs = map[int]*inventory.Inventory{
		invs.Worn: inventory.FromType(invs.Configs[invs.Worn]),
	}
	// Set body[2] (slot 4 / torso) to a high idkit id 300.
	p.body[2] = 300

	appearanceServer(objs, invs, 0).generateAppearance(p)

	wantHi := byte((0x100 + 300) >> 8)
	wantLo := byte((0x100 + 300) & 0xFF)
	if !bytes.Contains(p.appearanceBuf, []byte{wantHi, wantLo}) {
		t.Errorf("appearanceBuf missing additive-encoded high body-part id 300 "+
			"(want 0x%02x 0x%02x); encoder is masking with 0xFF instead of adding",
			wantHi, wantLo)
	}
	// Slot 4 starts at offset 6 (see test above).
	gotHi := p.appearanceBuf[6]
	gotLo := p.appearanceBuf[7]
	if gotHi != wantHi || gotLo != wantLo {
		t.Errorf("slot 4 bytes: got 0x%02x 0x%02x, want 0x%02x 0x%02x",
			gotHi, gotLo, wantHi, wantLo)
	}
}

// TestGenerateAppearanceTailCombatThenSkillLevel pins rev-274 T7: the
// appearance stream ends with p1(combatLevel) immediately followed by
// p2(skillLevel) (big-endian), matching TS Player.ts:1422-1423 @dee467c8
// (stream.p1(this.combatLevel); stream.p2(this.skillLevel)). The 8-byte
// username37 (p8) precedes the combat-level byte, so the buffer's last
// 3 bytes are [combatLevel, skillLevelHi, skillLevelLo].
func TestGenerateAppearanceTailCombatThenSkillLevel(t *testing.T) {
	objs, invs := synthesizeTypes(t)

	// Case 1: default skillLevel (0). combatLevel defaults to 3 in newPlayer.
	p, _ := newTestPlayer(t)
	p.invs = map[int]*inventory.Inventory{
		invs.Worn: inventory.FromType(invs.Configs[invs.Worn]),
	}
	if p.combatLevel != 3 {
		t.Fatalf("setup: combatLevel default got %d, want 3", p.combatLevel)
	}
	if p.skillLevel != 0 {
		t.Fatalf("setup: skillLevel default got %d, want 0", p.skillLevel)
	}
	appearanceServer(objs, invs, 0).generateAppearance(p)

	n := len(p.appearanceBuf)
	if n < 3 {
		t.Fatalf("appearanceBuf too short: %d", n)
	}
	gotTail := p.appearanceBuf[n-3:]
	wantTail := []byte{3, 0x00, 0x00} // combatLevel=3, skillLevel=0 (BE)
	if !bytes.Equal(gotTail, wantTail) {
		t.Errorf("tail bytes: got % 02x, want % 02x (combatLevel p1 then skillLevel p2)",
			gotTail, wantTail)
	}

	// Case 2: non-zero skillLevel 1500 must emit big-endian 0x05 0xDC.
	p2, _ := newTestPlayer(t)
	p2.invs = map[int]*inventory.Inventory{
		invs.Worn: inventory.FromType(invs.Configs[invs.Worn]),
	}
	p2.skillLevel = 1500
	appearanceServer(objs, invs, 0).generateAppearance(p2)

	n2 := len(p2.appearanceBuf)
	if n2 < 3 {
		t.Fatalf("appearanceBuf too short: %d", n2)
	}
	gotTail2 := p2.appearanceBuf[n2-3:]
	wantTail2 := []byte{3, 0x05, 0xDC} // combatLevel=3, skillLevel=1500 (BE)
	if !bytes.Equal(gotTail2, wantTail2) {
		t.Errorf("tail bytes (skillLevel=1500): got % 02x, want % 02x",
			gotTail2, wantTail2)
	}

	// The skillLevel write must add exactly 2 bytes over the default-0 case
	// (both default-0 and 1500 produce equal-length buffers; only the value differs).
	if n != n2 {
		t.Errorf("buffer length changed with skillLevel value: %d vs %d", n, n2)
	}
}

func TestGenerateAppearance_SetsLastAppearanceToCurrentTick(t *testing.T) {
	objs, invs := synthesizeTypes(t)
	p, _ := newTestPlayer(t)
	p.invs = map[int]*inventory.Inventory{
		invs.Worn: inventory.FromType(invs.Configs[invs.Worn]),
	}
	// Pre-condition: default -1.
	if p.lastAppearance != -1 {
		t.Fatalf("default lastAppearance: got %d, want -1", p.lastAppearance)
	}
	appearanceServer(objs, invs, 42).generateAppearance(p)
	if p.lastAppearance != 42 {
		t.Errorf("after generateAppearance(_,_,42): got %d, want 42", p.lastAppearance)
	}
	appearanceServer(objs, invs, 100).generateAppearance(p)
	if p.lastAppearance != 100 {
		t.Errorf("after generateAppearance(_,_,100): got %d, want 100", p.lastAppearance)
	}
}

// TestGenerateAppearanceTransmogrified pins the transmogrification write
// Engine-TS 8139461a added to the appearance block (Player.ts:1390-1395
// @1d25566c). When npcId is set the entire 12-slot equipment region collapses
// to one p2(-1), p2(npcId) pair — the write is inside the loop and breaks
// immediately, so a single pair is emitted, not one per slot.
//
// Wire-visible: the sentinel is what tells the client to render an npc in
// place of the player's equipment.
func TestGenerateAppearanceTransmogrified(t *testing.T) {
	objs, invs := synthesizeTypes(t)
	p, _ := newTestPlayer(t)
	p.invs = map[int]*inventory.Inventory{
		invs.Worn: inventory.FromType(invs.Configs[invs.Worn]),
	}
	// Equip something so the untransmogrified block would be non-trivial.
	p.invs[invs.Worn].Items[4] = &inventory.Item{Id: 1, Count: 1}

	appearanceServer(objs, invs, 0).generateAppearance(p)
	plain := append([]byte(nil), p.appearanceBuf...)

	p.npcId = 42
	appearanceServer(objs, invs, 0).generateAppearance(p)
	transmog := p.appearanceBuf

	// Bytes 0 and 1 are gender and headicons; the equipment region starts at 2.
	if len(transmog) < 6 {
		t.Fatalf("appearanceBuf too short: %d bytes", len(transmog))
	}
	if transmog[0] != plain[0] || transmog[1] != plain[1] {
		t.Errorf("gender/headicons changed: got %v, want %v", transmog[:2], plain[:2])
	}

	// p2(-1) then p2(42), immediately after the two header bytes.
	if transmog[2] != 0xff || transmog[3] != 0xff {
		t.Errorf("transmog sentinel: got %#x %#x, want 0xff 0xff", transmog[2], transmog[3])
	}
	if transmog[4] != 0x00 || transmog[5] != 42 {
		t.Errorf("transmog npc id: got %#x %#x, want 0x00 0x2a", transmog[4], transmog[5])
	}

	// Exactly one pair: the equipment region must be 4 bytes, so the
	// transmogrified buffer is shorter than the equipped one by the
	// difference between 4 and the full 12-slot encoding.
	if len(transmog) >= len(plain) {
		t.Errorf("transmogrified buffer (%d bytes) should be shorter than the equipped one (%d)",
			len(transmog), len(plain))
	}
}

// TestGenerateAppearanceNotTransmogrifiedIsUnchanged pins that the default
// npcId of -1 leaves the equipment encoding byte-identical to what it was
// before transmogrification existed.
func TestGenerateAppearanceNotTransmogrifiedIsUnchanged(t *testing.T) {
	objs, invs := synthesizeTypes(t)
	p, _ := newTestPlayer(t)
	p.invs = map[int]*inventory.Inventory{
		invs.Worn: inventory.FromType(invs.Configs[invs.Worn]),
	}
	p.invs[invs.Worn].Items[4] = &inventory.Item{Id: 1, Count: 1}

	if p.npcId != -1 {
		t.Fatalf("npcId default: got %d, want -1", p.npcId)
	}

	appearanceServer(objs, invs, 0).generateAppearance(p)

	// The transmog write is the FIRST thing the loop emits, so the two bytes
	// immediately after the gender/headicons header are the discriminator.
	// (Scanning further would false-positive on the anim fields below, where
	// 0xffff legitimately encodes a -1 seq id.)
	if len(p.appearanceBuf) < 4 {
		t.Fatalf("appearanceBuf too short: %d bytes", len(p.appearanceBuf))
	}
	if p.appearanceBuf[2] == 0xff && p.appearanceBuf[3] == 0xff {
		t.Error("equipment region opens with the transmog sentinel despite npcId=-1")
	}

	// Slot 0 is empty for this fixture, so the region opens with a P1(0).
	if p.appearanceBuf[2] != 0 {
		t.Errorf("slot 0: got %#x, want 0x00 (empty)", p.appearanceBuf[2])
	}
}
