package world

import (
	"github.com/zsrv/goscape/pkg/io/packet"
	"github.com/zsrv/goscape/pkg/script"
)

// handleInvButton is the shared implementation for INV_BUTTON1..INV_BUTTON5.
// op is 1..5. Wire format: obj:G2 | slot:G2 | com:G2 (6 bytes).
//
// Gates per TS InvButtonHandler.ts:
//  1. delayed player → drop
//  2. payload < 6 bytes → drop
//  3. nil component or !IsComponentVisible → drop
//  4. com.Iop nil → drop (a blank option is NOT a missing one)
//  5. comId not in invListeners → drop
//  6. listener's inventory unresolved → drop
//  7. inv.HasAt(slot, obj) false → drop
//
// On pass: set p.lastItem=obj, p.lastSlot=slot, look up
// [inv_button<op>,<comId>] via GetByTrigger and run with
// protect = !rootLayer.Overlay (rootLayer nil → protect=true).
func (s *Server) handleInvButton(p *Player, payload []byte, op int) (bool, error) {
	if p.delayed {
		return false, nil
	}
	if len(payload) < 6 {
		return false, nil
	}
	r := packet.NewPacket(payload)
	obj := int(r.G2())
	slot := int(r.G2())
	comId := int(r.G2())

	com := s.lookupComponent(comId)
	if com == nil {
		return false, nil
	}
	if !p.IsComponentVisible(com) {
		return false, nil
	}
	// Gate 4: iop slot. TS InvButtonHandler.ts:29-32 @e1dea19f:
	// `!com.iop || com.iop[message.op - 1] === null`.
	//
	// At this pin every decoded iop entry is a string — `com.iop[i] =
	// dat.gjstr()` (Component.ts:140-143, 208-211 @e1dea19f), which yields ''
	// for a blank option, never null — so the `=== null` half only rejects a
	// component built without options at all. A BLANK option is accepted
	// and its [inv_buttonN] script runs: content hides an option's menu
	// text while still handling the click. goscape also rejected "".
	if com.Iop == nil {
		return false, nil
	}

	listener, ok := p.invListeners[comId]
	if !ok {
		return false, nil
	}
	inv := resolveListenerInv(s, listener)
	if inv == nil {
		return false, nil
	}
	if !inv.HasAt(slot, obj) {
		return false, nil
	}

	p.lastItem = obj
	p.lastSlot = slot

	trigger := script.TriggerInvButton1 + script.ServerTriggerType(op-1)
	sf := s.scriptProvider.GetByTrigger(trigger, comId, -1)
	if sf == nil {
		// TS InvButtonHandler.ts:56-58.
		s.debugNoTrigger(p, trigger, com.ComName)
		return true, nil
	}
	root := s.lookupComponent(com.RootLayer)
	protect := root == nil || !root.Overlay
	s.runScript(sf, p, nil, trigger, protect, nil, nil)
	return true, nil
}

// handleInvButtonD is the handler for INV_BUTTOND (opcode 159, 6-byte payload).
// Inventory drag-and-drop. Wire format: com:G2 | slot:G2 | targetSlot:G2.
//
// Gates per TS InvButtonDHandler.ts (note: visual-revert delayed-gate is
// AFTER inv-listener gates, matching TS):
//  1. payload < 6 bytes → drop
//  2. nil component or !Draggable → drop
//  3. !IsComponentVisible → drop
//  4. comId not in invListeners → drop
//  5. listener's inventory unresolved → drop
//  6. slot or targetSlot out of inv.Capacity bounds → drop
//  7. source slot empty (inv.Get(slot)==nil) → drop
//  8. player delayed → sendUpdateInvPartial to revert visual, then drop
//
// On pass: set p.lastSlot, p.lastTargetSlot, look up [inv_buttond,<comId>]
// and run with protect = !rootLayer.Overlay.
func (s *Server) handleInvButtonD(p *Player, payload []byte) (bool, error) {
	if len(payload) < 6 {
		return false, nil
	}
	r := packet.NewPacket(payload)
	comId := int(r.G2())
	slot := int(r.G2())
	targetSlot := int(r.G2())

	com := s.lookupComponent(comId)
	if com == nil || !com.Draggable {
		return false, nil
	}
	if !p.IsComponentVisible(com) {
		return false, nil
	}

	listener, ok := p.invListeners[comId]
	if !ok {
		return false, nil
	}
	inv := resolveListenerInv(s, listener)
	if inv == nil {
		return false, nil
	}
	if slot < 0 || slot >= inv.Capacity || targetSlot < 0 || targetSlot >= inv.Capacity {
		return false, nil
	}
	if inv.Get(slot) == nil {
		return false, nil
	}

	if p.delayed {
		sendUpdateInvPartial(p, comId, inv, slot, targetSlot)
		return false, nil
	}

	p.lastSlot = slot
	p.lastTargetSlot = targetSlot

	sf := s.scriptProvider.GetByTrigger(script.TriggerInvButtonD, comId, -1)
	if sf == nil {
		// TS InvButtonDHandler.ts:53-55.
		s.debugNoTrigger(p, script.TriggerInvButtonD, com.ComName)
		return true, nil
	}
	root := s.lookupComponent(com.RootLayer)
	protect := root == nil || !root.Overlay
	s.runScript(sf, p, nil, script.TriggerInvButtonD, protect, nil, nil)
	return true, nil
}
