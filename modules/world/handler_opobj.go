package world

import (
	"github.com/zsrv/goscape/pkg/io/packet"
	"github.com/zsrv/goscape/pkg/objtype"
)

// handleOpObj is the shared implementation for OPOBJ1..OPOBJ5.
// op is 1..5. Payload = 6 bytes: (x: G2, z: G2, objId: G2).
//
// Validation gates (mirrors TS OpObjHandler.ts:14-42):
//  1. nil client/server guard
//  2. p.delayed → UnsetMapFlag
//  3. payload < 6 bytes → UnsetMapFlag
//  4. viewport gate: |x-originX| > 52 || |z-originZ| > 52 → UnsetMapFlag
//  5. Server.GetObj returns nil → UnsetMapFlag
//  6. ObjType not registered → UnsetMapFlag
//  7. per-op gate: Op[op-1] is "" or "hidden" → UnsetMapFlag
//
// On success: ClearPendingAction → SetInteraction(Engine, obj, op, -1)
// → opcalled=true → targetSubject snapshot.
func handleOpObj(p *Player, payload []byte, op int) (bool, error) {
	if p.client == nil || p.client.server == nil {
		return false, nil
	}
	s := p.client.server

	if p.delayed {
		sendUnsetMapFlag(p)
		return false, nil
	}

	if len(payload) < 6 {
		sendUnsetMapFlag(p)
		return false, nil
	}

	r := packet.NewPacket(payload)
	x := int(r.G2())
	z := int(r.G2())
	objId := int(r.G2())

	dx := x - p.originX
	if dx < 0 {
		dx = -dx
	}
	dz := z - p.originZ
	if dz < 0 {
		dz = -dz
	}
	if dx > 52 || dz > 52 {
		sendUnsetMapFlag(p)
		return false, nil
	}

	obj := s.GetObj(p.level, x, z, objId, p.Hash64())
	if obj == nil {
		sendUnsetMapFlag(p)
		return false, nil
	}

	if s.objTypes == nil || objId < 0 || objId >= len(s.objTypes.Configs) {
		sendUnsetMapFlag(p)
		return false, nil
	}
	objType := s.objTypes.Configs[objId]
	if objType == nil {
		sendUnsetMapFlag(p)
		return false, nil
	}
	// TS OpObjHandler.ts:38 rejects op == null || op == "hidden". The
	// decoder stores "hidden" verbatim, so both are checked here.
	if len(objType.Op) < op || objType.Op[op-1] == "" || objType.Op[op-1] == "hidden" {
		sendUnsetMapFlag(p)
		return false, nil
	}

	p.ClearPendingAction()
	p.SetInteraction(InteractionEngine, obj, op, -1)
	p.opcalled = true
	p.targetSubject.typ = obj.Type
	p.targetSubject.x = obj.X
	p.targetSubject.z = obj.Z
	p.targetSubject.level = obj.Level
	return true, nil
}

func handleOpObj1(p *Player, payload []byte) (bool, error) { return handleOpObj(p, payload, 1) }
func handleOpObj2(p *Player, payload []byte) (bool, error) { return handleOpObj(p, payload, 2) }
func handleOpObj3(p *Player, payload []byte) (bool, error) { return handleOpObj(p, payload, 3) }
func handleOpObj4(p *Player, payload []byte) (bool, error) { return handleOpObj(p, payload, 4) }
func handleOpObj5(p *Player, payload []byte) (bool, error) { return handleOpObj(p, payload, 5) }

// handleOpObjT is the handler for OPOBJT (opcode 138, 8-byte payload).
// Spell-on-obj: player casts a spell onto a ground item.
// Payload = (x:G2, z:G2, objId:G2, spellCom:G2).
//
// Gates per TS OpObjTHandler.ts:
//  1. delayed player → UnsetMapFlag
//  2. payload too short → UnsetMapFlag
//  3. spellCom: nil or ActionTarget&OBJ == 0 → UnsetMapFlag
//  4. spellCom: !IsComponentVisible → UnsetMapFlag
//  5. coords outside viewport (52-tile half-extent) → UnsetMapFlag
//  6. Server.GetObj returns nil → UnsetMapFlag
//  7. ObjType not registered → UnsetMapFlag  (goscape defensive; TS skips this check)
func handleOpObjT(p *Player, payload []byte) (bool, error) {
	if p.client == nil || p.client.server == nil {
		return false, nil
	}
	s := p.client.server

	if p.delayed {
		sendUnsetMapFlag(p)
		return false, nil
	}

	if len(payload) < 8 {
		sendUnsetMapFlag(p)
		return false, nil
	}

	r := packet.NewPacket(payload)
	x := int(r.G2())
	z := int(r.G2())
	objId := int(r.G2())
	spellCom := int(r.G2())

	com := s.lookupComponent(spellCom)
	if com == nil || (com.ActionTarget&objtype.ComActionTargetObj) == 0 {
		sendUnsetMapFlag(p)
		return false, nil
	}
	if !p.IsComponentVisible(com) {
		sendUnsetMapFlag(p)
		return false, nil
	}

	dx := x - p.originX
	if dx < 0 {
		dx = -dx
	}
	dz := z - p.originZ
	if dz < 0 {
		dz = -dz
	}
	if dx > 52 || dz > 52 {
		sendUnsetMapFlag(p)
		return false, nil
	}

	obj := s.GetObj(p.level, x, z, objId, p.Hash64())
	if obj == nil {
		sendUnsetMapFlag(p)
		return false, nil
	}

	if s.objTypes == nil || objId < 0 || objId >= len(s.objTypes.Configs) || s.objTypes.Configs[objId] == nil {
		sendUnsetMapFlag(p)
		return false, nil
	}

	p.ClearPendingAction()
	p.SetInteraction(InteractionEngine, obj, targetOpObjT, spellCom)
	p.opcalled = true
	p.targetSubject.typ = obj.Type
	p.targetSubject.x = obj.X
	p.targetSubject.z = obj.Z
	p.targetSubject.level = obj.Level
	return true, nil
}

// handleOpObjU is the handler for OPOBJU (opcode 239, 12-byte payload).
// Item-on-obj: player drags an inventory item onto a ground item.
// Payload = (x:G2, z:G2, objId:G2, useObj:G2, useSlot:G2, useCom:G2).
//
// Gates per TS OpObjUHandler.ts:
//  1. delayed player → UnsetMapFlag
//  2. payload too short → UnsetMapFlag
//  3. coords outside viewport (52-tile half-extent) → UnsetMapFlag
//  4. Server.GetObj returns nil → UnsetMapFlag
//  5. ObjType not registered → UnsetMapFlag  (goscape defensive; TS skips this check)
//  6. useCom: nil component or !Usable → UnsetMapFlag
//  7. useCom: !IsComponentVisible → UnsetMapFlag
//  8. useCom not in invListeners → UnsetMapFlag
//  9. listener's inventory unresolved or slot/item mismatch → UnsetMapFlag
//  10. members-only item on free world → MessageGame + UnsetMapFlag
//
// On success: ClearPendingAction (after HasAt reject, before members check)
// → set lastUseItem/Slot → SetInteraction(Engine, obj, targetOpObjU, -1) →
// opcalled=true → targetSubject snapshot.
func handleOpObjU(p *Player, payload []byte) (bool, error) {
	if p.client == nil || p.client.server == nil {
		return false, nil
	}
	s := p.client.server

	if p.delayed {
		sendUnsetMapFlag(p)
		return false, nil
	}

	if len(payload) < 12 {
		sendUnsetMapFlag(p)
		return false, nil
	}

	r := packet.NewPacket(payload)
	x := int(r.G2())
	z := int(r.G2())
	objId := int(r.G2())
	useObj := int(r.G2())
	useSlot := int(r.G2())
	useCom := int(r.G2())

	dx := x - p.originX
	if dx < 0 {
		dx = -dx
	}
	dz := z - p.originZ
	if dz < 0 {
		dz = -dz
	}
	if dx > 52 || dz > 52 {
		sendUnsetMapFlag(p)
		return false, nil
	}

	obj := s.GetObj(p.level, x, z, objId, p.Hash64())
	if obj == nil {
		sendUnsetMapFlag(p)
		return false, nil
	}

	if s.objTypes == nil || objId < 0 || objId >= len(s.objTypes.Configs) || s.objTypes.Configs[objId] == nil {
		sendUnsetMapFlag(p)
		return false, nil
	}

	com := s.lookupComponent(useCom)
	if com == nil || !com.Usable {
		sendUnsetMapFlag(p)
		return false, nil
	}
	if !p.IsComponentVisible(com) {
		sendUnsetMapFlag(p)
		return false, nil
	}

	listener, ok := p.invListeners[useCom]
	if !ok {
		sendUnsetMapFlag(p)
		return false, nil
	}
	inv := resolveListenerInv(s, listener)
	if inv == nil {
		sendUnsetMapFlag(p)
		return false, nil
	}
	if !inv.HasAt(useSlot, useObj) {
		sendUnsetMapFlag(p)
		return false, nil
	}

	p.ClearPendingAction()

	if s.objTypes != nil && useObj >= 0 && useObj < len(s.objTypes.Configs) {
		if useObjType := s.objTypes.Configs[useObj]; useObjType != nil && useObjType.Members && !s.cfg.NodeMembers {
			p.MessageGame("To use this item please login to a members' server.")
			sendUnsetMapFlag(p)
			return false, nil
		}
	}

	p.lastUseItem = useObj
	p.lastUseSlot = useSlot

	p.SetInteraction(InteractionEngine, obj, targetOpObjU, -1)
	p.opcalled = true
	p.targetSubject.typ = obj.Type
	p.targetSubject.x = obj.X
	p.targetSubject.z = obj.Z
	p.targetSubject.level = obj.Level
	return true, nil
}
