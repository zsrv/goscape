package script

// The pointer check in front of a command handler.
//
// At this pin Engine-TS wraps most player, inv, npc and loc commands in
// checkedHandler(pointer, handler) (ScriptPointer.ts:47-56 @e1dea19f):
//
//	if (typeof pointer === 'number') {
//	    state.pointerCheck(pointer);
//	} else {
//	    state.pointerCheck(pointer[state.intOperand]);
//	}
//	handler(state);
//
// and pointerCheck (ScriptState.ts:187-194) throws
//
//	Required pointer: <the pointer's name>, current: <the names of those set>
//
// before the handler has popped anything. A command that is NOT wrapped
// finds out where it reads `state.activePlayer` / activeNpc / activeLoc /
// activeObj, whose getters throw "Attempt to access null active_player"
// (ScriptState.ts:214-295) — that is the handler bodies' requireActive*.
//
// checkedPointers is that wrapping, command by command, READ off the
// handler tables (PlayerOps.ts, InvOps.ts, NpcOps.ts, LocOps.ts; the other
// tables wrap nothing) and RUN: every row of the handler vectors with a
// pointer missing carries the message.

var (
	checkedActivePlayer          = []Pointer{PtrActivePlayer, PtrActivePlayer2}
	checkedProtectedActivePlayer = []Pointer{PtrProtectedActivePlayer, PtrProtectedActivePlayer2}
	checkedActiveNpc             = []Pointer{PtrActiveNpc, PtrActiveNpc2}
	checkedActiveLoc             = []Pointer{PtrActiveLoc, PtrActiveLoc2}
	// NPC_HEROPOINTS is wrapped in checkedHandler([ScriptPointer.ActivePlayer,
	// ...ActiveNpc], ...) (NpcOps.ts:478): the plain command asks for
	// ActivePlayer, the `.` command for ActiveNpc — the primary one.
	checkedHeroPoints = []Pointer{PtrActivePlayer, PtrActiveNpc, PtrActiveNpc2}
)

// pointerCheck is TS ScriptState.pointerCheck for one pointer
// (ScriptState.ts:187-194 @e1dea19f).
func pointerCheck(s *ScriptState, required Pointer) error {
	if s.Pointers&required == required {
		return nil
	}
	return refErr(pointerClass(s, required),
		"Required pointer: "+pointerPrint(required)+", current: "+pointerPrint(s.Pointers))
}

// pointerClass is the errors.Is class of a missing pointer: protected
// access missing from a player that is bound is ErrScriptNotProtected, any
// other missing player pointer ErrNoActivePlayer / ErrNoActivePlayer2.
func pointerClass(s *ScriptState, required Pointer) error {
	switch required {
	case PtrActivePlayer:
		return ErrNoActivePlayer
	case PtrActivePlayer2:
		return ErrNoActivePlayer2
	case PtrProtectedActivePlayer:
		if s.Pointers&PtrActivePlayer != 0 {
			return ErrScriptNotProtected
		}
		return ErrNoActivePlayer
	case PtrProtectedActivePlayer2:
		if s.Pointers&PtrActivePlayer2 != 0 {
			return ErrScriptNotProtected
		}
		return ErrNoActivePlayer2
	case PtrActiveNpc, PtrActiveNpc2:
		return ErrNoActiveNpc
	case PtrActiveLoc, PtrActiveLoc2:
		return ErrNoActiveLoc
	case PtrActiveObj, PtrActiveObj2:
		return ErrNoActiveObj
	}
	return nil
}

// operandPointer is `pointer[state.intOperand]` (ScriptPointer.ts:52). An
// operand the list does not reach indexes to undefined, and pointerCheck's
// `1 << undefined` is 1: the command then asks for ActivePlayer, whatever it
// is a command of. The compiler writes 0 or 1 there; this is what a
// hand-made operand gets (RUN: operand 2 in the vectors).
func operandPointer(pointers []Pointer, operand int32) Pointer {
	if operand >= 0 && int(operand) < len(pointers) {
		return pointers[operand]
	}
	return PtrActivePlayer
}

// checkedHandler is TS checkedHandler (ScriptPointer.ts:47-56 @e1dea19f).
func checkedHandler(pointers []Pointer, handler func(*ScriptState) error) func(*ScriptState) error {
	return func(s *ScriptState) error {
		if err := pointerCheck(s, operandPointer(pointers, s.intOperand())); err != nil {
			return err
		}
		return handler(s)
	}
}

func init() {
	for op, pointers := range checkedPointers {
		handler, ok := handlers[op]
		if !ok {
			panic("script: checkedPointers names " + op.String() + ", which has no handler")
		}
		handlers[op] = checkedHandler(pointers, handler)
	}
}

// checkedPointers lists the commands Engine-TS wraps in checkedHandler at
// this pin, with the pointer list each is wrapped with.
var checkedPointers = map[Opcode][]Pointer{
	// PlayerOps.ts, checkedHandler(ActivePlayer, ...)
	OpStrongQueue:        checkedActivePlayer,
	OpStrongQueueVarArg:  checkedActivePlayer,
	OpWeakQueue:          checkedActivePlayer,
	OpWeakQueueVarArg:    checkedActivePlayer,
	OpQueue:              checkedActivePlayer,
	OpQueueVarArg:        checkedActivePlayer,
	OpLongQueue:          checkedActivePlayer,
	OpLongQueueVarArg:    checkedActivePlayer,
	OpAnim:               checkedActivePlayer,
	OpBuildAppearance:    checkedActivePlayer,
	OpCamLookAt:          checkedActivePlayer,
	OpCamMoveTo:          checkedActivePlayer,
	OpCamShake:           checkedActivePlayer,
	OpCamReset:           checkedActivePlayer,
	OpCoord:              checkedActivePlayer,
	OpDisplayName:        checkedActivePlayer,
	OpFaceSquare:         checkedActivePlayer,
	OpIfClose:            checkedActivePlayer,
	OpMes:                checkedActivePlayer,
	OpName:               checkedActivePlayer,
	OpSay:                checkedActivePlayer,
	OpSoundSynth:         checkedActivePlayer,
	OpStaffModLevel:      checkedActivePlayer,
	OpStat:               checkedActivePlayer,
	OpStatTotal:          checkedActivePlayer,
	OpStatBase:           checkedActivePlayer,
	OpStatAdd:            checkedActivePlayer,
	OpStatSub:            checkedActivePlayer,
	OpStatBoost:          checkedActivePlayer,
	OpStatDrain:          checkedActivePlayer,
	OpStatRandom:         checkedActivePlayer,
	OpSpotAnimPl:         checkedActivePlayer,
	OpStatHeal:           checkedActivePlayer,
	OpUID:                checkedActivePlayer,
	OpIfSetColour:        checkedActivePlayer,
	OpIfOpenChat:         checkedActivePlayer,
	OpIfOpenMainSide:     checkedActivePlayer,
	OpIfSetHide:          checkedActivePlayer,
	OpIfSetObject:        checkedActivePlayer,
	OpIfSetTabActive:     checkedActivePlayer,
	OpIfSetModel:         checkedActivePlayer,
	OpIfSetRecol:         checkedActivePlayer,
	OpTutFlash:           checkedActivePlayer,
	OpIfSetAnim:          checkedActivePlayer,
	OpIfSetTab:           checkedActivePlayer,
	OpIfOpenMain:         checkedActivePlayer,
	OpTutOpen:            checkedActivePlayer,
	OpIfOpenSide:         checkedActivePlayer,
	OpIfSetPlayerHead:    checkedActivePlayer,
	OpIfSetText:          checkedActivePlayer,
	OpIfSetNpcHead:       checkedActivePlayer,
	OpIfSetPosition:      checkedActivePlayer,
	OpStatAdvance:        checkedActivePlayer,
	OpIfSetResumeButtons: checkedActivePlayer,
	OpTextGender:         checkedActivePlayer,
	OpSoftTimer:          checkedActivePlayer,
	OpClearSoftTimer:     checkedActivePlayer,
	OpSetTimer:           checkedActivePlayer,
	OpClearTimer:         checkedActivePlayer,
	OpGetTimer:           checkedActivePlayer,
	OpFindHero:           checkedActivePlayer,
	OpBothHeroPoints:     checkedActivePlayer,
	OpRunEnergy:          checkedActivePlayer,
	OpSessionLog:         checkedActivePlayer,
	OpWealthEvent:        checkedActivePlayer,
	OpPlayerMember:       checkedActivePlayer,
	// PlayerOps.ts, checkedHandler(ProtectedActivePlayer, ...)
	OpPApRange:            checkedProtectedActivePlayer,
	OpPArriveDelay:        checkedProtectedActivePlayer,
	OpPCountDialog:        checkedProtectedActivePlayer,
	OpPDelay:              checkedProtectedActivePlayer,
	OpPOpHeld:             checkedProtectedActivePlayer,
	OpPOpLoc:              checkedProtectedActivePlayer,
	OpPOpNpc:              checkedProtectedActivePlayer,
	OpPOpNpcT:             checkedProtectedActivePlayer,
	OpPPauseButton:        checkedProtectedActivePlayer,
	OpPStopAction:         checkedProtectedActivePlayer,
	OpPClearPendingAction: checkedProtectedActivePlayer,
	OpPTeleJump:           checkedProtectedActivePlayer,
	OpPTeleport:           checkedProtectedActivePlayer,
	OpPWalk:               checkedProtectedActivePlayer,
	OpPLogout:             checkedProtectedActivePlayer,
	OpPPreventLogout:      checkedProtectedActivePlayer,
	OpPExactMove:          checkedProtectedActivePlayer,
	OpPLocMerge:           checkedProtectedActivePlayer,
	OpPOpObj:              checkedProtectedActivePlayer,
	OpPOpPlayer:           checkedProtectedActivePlayer,
	OpPOpPlayerT:          checkedProtectedActivePlayer,
	OpPAnimProtect:        checkedProtectedActivePlayer,
	OpWeight:              checkedProtectedActivePlayer,
	OpPRun:                checkedProtectedActivePlayer,
	// InvOps.ts, checkedHandler(ActivePlayer, ...)
	OpInvAdd:             checkedActivePlayer,
	OpInvChangeSlot:      checkedActivePlayer,
	OpInvClear:           checkedActivePlayer,
	OpInvDel:             checkedActivePlayer,
	OpInvDelSlot:         checkedActivePlayer,
	OpInvDropItem:        checkedActivePlayer,
	OpInvDropItemDelayed: checkedActivePlayer,
	OpInvDropSlot:        checkedActivePlayer,
	OpInvFreeSpace:       checkedActivePlayer,
	OpInvGetNum:          checkedActivePlayer,
	OpInvGetObj:          checkedActivePlayer,
	OpInvItemSpace:       checkedActivePlayer,
	OpInvItemSpace2:      checkedActivePlayer,
	OpInvMoveFromSlot:    checkedActivePlayer,
	OpInvMoveToSlot:      checkedActivePlayer,
	OpBothMoveInv:        checkedActivePlayer,
	OpInvMoveItem:        checkedActivePlayer,
	OpInvMoveItemCert:    checkedActivePlayer,
	OpInvMoveItemUncert:  checkedActivePlayer,
	OpInvSetSlot:         checkedActivePlayer,
	OpInvTotal:           checkedActivePlayer,
	OpInvTotalCat:        checkedActivePlayer,
	OpInvTransmit:        checkedActivePlayer,
	OpInvOtherTransmit:   checkedActivePlayer,
	OpInvStopTransmit:    checkedActivePlayer,
	OpBothDropSlot:       checkedActivePlayer,
	OpInvDropAll:         checkedActivePlayer,
	OpInvTotalParam:      checkedActivePlayer,
	OpInvTotalParamStack: checkedActivePlayer,
	// NpcOps.ts, checkedHandler(ActiveNpc, ...)
	OpNpcAnim:              checkedActiveNpc,
	OpNpcBaseStat:          checkedActiveNpc,
	OpNpcCategory:          checkedActiveNpc,
	OpNpcCoord:             checkedActiveNpc,
	OpNpcDel:               checkedActiveNpc,
	OpNpcDelay:             checkedActiveNpc,
	OpNpcFaceSquare:        checkedActiveNpc,
	OpNpcFindHero:          checkedActiveNpc,
	OpNpcParam:             checkedActiveNpc,
	OpNpcQueue:             checkedActiveNpc,
	OpNpcRange:             checkedActiveNpc,
	OpNpcSay:               checkedActiveNpc,
	OpNpcSetHunt:           checkedActiveNpc,
	OpNpcSetHuntMode:       checkedActiveNpc,
	OpNpcSetMode:           checkedActiveNpc,
	OpNpcStat:              checkedActiveNpc,
	OpNpcStatHeal:          checkedActiveNpc,
	OpNpcType:              checkedActiveNpc,
	OpNpcDamage:            checkedActiveNpc,
	OpNpcName:              checkedActiveNpc,
	OpNpcUID:               checkedActiveNpc,
	OpNpcSetTimer:          checkedActiveNpc,
	OpSpotAnimNpc:          checkedActiveNpc,
	OpNpcTele:              checkedActiveNpc,
	OpNpcWalk:              checkedActiveNpc,
	OpNpcChangeType:        checkedActiveNpc,
	OpNpcChangeTypeKeepAll: checkedActiveNpc,
	OpNpcGetMode:           checkedActiveNpc,
	OpNpcWalkTrigger:       checkedActiveNpc,
	OpNpcStatAdd:           checkedActiveNpc,
	OpNpcStatSub:           checkedActiveNpc,
	OpNpcAttackRange:       checkedActiveNpc,
	OpNpcHasOp:             checkedActiveNpc,
	OpNpcArriveDelay:       checkedActiveNpc,
	OpNpcInRange:           checkedActiveNpc,
	// NpcOps.ts, checkedHandler([ScriptPointer.ActivePlayer, ...ActiveNpc], ...)
	OpNpcHeroPoints: checkedHeroPoints,
	// LocOps.ts, checkedHandler(ActiveLoc, ...)
	OpLocAngle:    checkedActiveLoc,
	OpLocAnim:     checkedActiveLoc,
	OpLocCategory: checkedActiveLoc,
	OpLocChange:   checkedActiveLoc,
	OpLocCoord:    checkedActiveLoc,
	OpLocDel:      checkedActiveLoc,
	OpLocParam:    checkedActiveLoc,
	OpLocType:     checkedActiveLoc,
	OpLocName:     checkedActiveLoc,
	OpLocShape:    checkedActiveLoc,
}
