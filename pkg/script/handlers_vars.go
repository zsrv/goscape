package script

import (
	"strconv"

	"github.com/zsrv/goscape/pkg/objtype"
)

// varOperandID returns the low 16 bits of the int operand at the
// current PC — that's the VAR id. Bit 16 (0x10000) flags the "secondary
// active player/npc" (_activePlayer2 / _activeNpc2) and is consumed by
// varSecondary; this masks it off to leave the id.
func varOperandID(s *ScriptState) int {
	return int(uint32(s.Script.IntOperands[s.PC]) & 0xffff)
}

// varnType, varpType and varsType answer the type of the var the operand
// names, or the error TS's validator throws for an id that names none
// (`check(state.intOperand & 0xffff, VarNpcValid)` and its two siblings,
// CoreOps.ts:33,49,69,85,258,268 @e1dea19f). A nil Configs — a unit fixture; TS has no such
// state — is every id being a valid int var.
func (s *ScriptState) varnType(id int, op string) (objtype.ScriptVarType, error) {
	if s.Configs == nil {
		return objtype.ScriptVarTypeInt, nil
	}
	typ, ok := s.Configs.VarnType(id)
	if !ok {
		return typ, errConfigType("Varn", id)
	}
	return typ, nil
}

func (s *ScriptState) varpType(id int, op string) (objtype.ScriptVarType, bool, error) {
	if s.Configs == nil {
		return objtype.ScriptVarTypeInt, false, nil
	}
	typ, protect, ok := s.Configs.VarpType(id)
	if !ok {
		return typ, false, errConfigType("Varp", id)
	}
	return typ, protect, nil
}

func (s *ScriptState) varsType(id int, op string) (objtype.ScriptVarType, error) {
	if s.Configs == nil {
		return objtype.ScriptVarTypeInt, nil
	}
	typ, ok := s.Configs.VarsType(id)
	if !ok {
		return typ, errConfigType("Vars", id)
	}
	return typ, nil
}

// varSecondary reports whether a VARP/VARN opcode targets the SECONDARY
// active player/npc. The flag lives in bit 16 of the int operand (TS
// CoreOps.ts:26/62 `(intOperand >> 16) & 0x1`) — distinct from the simple 0/1
// operand the `.`-prefix uses for ordinary player commands — so `.%var` (e.g.
// the combat scripts' `.%pk_predator1` / `.%lastcombat`) reads/writes the
// second entity. The var id is the low 16 bits (varOperandID).
func varSecondary(s *ScriptState) bool {
	return (s.intOperand()>>16)&0x1 == 1
}

// errNoVarEntity is the throw of PUSH_VARP / POP_VARP / PUSH_VARN / POP_VARN
// for an entity that is not bound (CoreOps.ts:29-31, 45-47, 65-67, 81-83
// @e1dea19f): `No ${secondary ? 'secondary' : 'primary'} active_player.`
// (or active_npc).
func errNoVarEntity(secondary bool, entity string) error {
	which := "primary"
	class := ErrNoActivePlayer
	if secondary {
		which = "secondary"
		class = ErrNoActivePlayer2
	}
	if entity == "npc" {
		class = ErrNoActiveNpc
	}
	return refErr(class, "No "+which+" active_"+entity+".")
}

// handlePushVarp reads per-player variable `id` from the active player
// (Self, or Self2 when the secondary bit is set) and pushes it. Dispatches on
// Configs.VarpType(id): STRING calls PushString, else PushInt.
func handlePushVarp(s *ScriptState) error {
	player := s.Self
	if varSecondary(s) {
		player = s.Self2
	}
	if player == nil {
		return errNoVarEntity(varSecondary(s), "player")
	}
	id := varOperandID(s)
	typ, _, err := s.varpType(id, "PUSH_VARP")
	if err != nil {
		return err
	}
	if typ == objtype.ScriptVarTypeString {
		s.PushString(player.VarpString(id))
	} else {
		s.PushInt(int(player.Varp(id)))
	}
	return nil
}

// handlePopVarp pops the top of the appropriate stack and writes it
// to per-player variable `id` on the active player. Dispatches on
// Configs.VarpType(id): STRING calls PopString, else calls PopInt.
// Enforces TS CoreOps.ts:50-52 Protect gate (DEVIATION-NAI-121-D4):
// if the var's type is Protect=true, the script must hold protected
// access (PtrProtectedActivePlayer set) or the handler errors. Returns an error
// if no ActivePlayer is bound.
func handlePopVarp(s *ScriptState) error {
	// Secondary-aware via bit 16 (see varSecondary): `.%var = x` writes the
	// second active player. The protect gate is likewise operand-aware
	// (TS ProtectedActivePlayer[secondary], CoreOps.ts:51).
	secondary := varSecondary(s)
	player := s.Self
	protectFlag := PtrProtectedActivePlayer
	if secondary {
		player = s.Self2
		protectFlag = PtrProtectedActivePlayer2
	}
	if player == nil {
		return errNoVarEntity(secondary, "player")
	}
	id := varOperandID(s)
	typ, protect, err := s.varpType(id, "POP_VARP")
	if err != nil {
		return err
	}
	if protect && s.Pointers&protectFlag == 0 {
		// TS CoreOps.ts:50-52: `%${varpType.debugname} requires protected access`
		name := strconv.Itoa(id)
		if named, ok := s.Configs.(interface{ VarpName(id int) (string, bool) }); ok {
			if n, ok := named.VarpName(id); ok {
				name = printName(n)
			}
		}
		return refErr(ErrScriptNotProtected, "%"+name+" requires protected access")
	}
	if typ == objtype.ScriptVarTypeString {
		player.SetVarpString(id, s.PopString())
	} else {
		player.SetVarp(id, int32(s.PopInt()))
	}
	return nil
}

// handlePushVars reads world-shared variable `id` from the running World
// and pushes it. Dispatches on Configs.VarsType(id): STRING calls
// PushString backed by World.VarsString, else PushInt backed by
// World.VarsInt. Mirrors TS CoreOps.ts:257-265 — `state.intStack.push(...)`
// vs `state.stringStack.push(...)` branches on `varsType.type`.
//
// Pre-h-core-3 always treated shared vars as int regardless of the
// VarSharedType.Type bit, so a stock script reading a string-typed
// shared var (e.g. a debug name surfaced from World) pushed a junk int
// instead of the string and downstream PopString crashed the script.
// h-config-5 is the canonical dup row for this divergence at the same
// file/line.
//
// `check(state.intOperand & 0xffff, VarSharedValid)` comes first: an id no
// vars config has aborts the script (it used to push 0).
func handlePushVars(s *ScriptState) error {
	if s.World == nil {
		return ErrNoWorld
	}
	id := varOperandID(s)
	typ, err := s.varsType(id, "PUSH_VARS")
	if err != nil {
		return err
	}
	if typ == objtype.ScriptVarTypeString {
		s.PushString(s.World.VarsString(id))
	} else {
		s.PushInt(int(s.World.VarsInt(id)))
	}
	return nil
}

// handlePopVars pops the top of the appropriate stack and writes it to
// world-shared variable `id` on the running World. Dispatches on
// Configs.VarsType(id): STRING calls PopString backed by SetVarsString,
// else PopInt backed by SetVarsInt. Mirrors TS CoreOps.ts:267-275.
// See handlePushVars for the pre-h-core-3 always-int divergence note.
func handlePopVars(s *ScriptState) error {
	if s.World == nil {
		return ErrNoWorld
	}
	id := varOperandID(s)
	typ, err := s.varsType(id, "POP_VARS")
	if err != nil {
		return err
	}
	if typ == objtype.ScriptVarTypeString {
		s.World.SetVarsString(id, s.PopString())
	} else {
		s.World.SetVarsInt(id, int32(s.PopInt()))
	}
	return nil
}

// handlePushVarn reads per-NPC variable `id` from the active NPC (ActiveNpc,
// or OtherActiveNpc when the secondary bit is set — TS CoreOps.ts:62-63
// `.%npcvar` reads _activeNpc2) and pushes it.
func handlePushVarn(s *ScriptState) error {
	npc := s.ActiveNpc
	if varSecondary(s) {
		npc = s.OtherActiveNpc
	}
	if npc == nil {
		return errNoVarEntity(varSecondary(s), "npc")
	}
	id := varOperandID(s)
	typ, err := s.varnType(id, "PUSH_VARN")
	if err != nil {
		return err
	}
	if typ == objtype.ScriptVarTypeString {
		s.PushString(npc.NpcVarNString(id))
	} else {
		s.PushInt(int(npc.NpcVarN(id)))
	}
	return nil
}

// handlePopVarn pops the top of the appropriate stack and writes it to per-NPC
// variable `id` on the active NPC (ActiveNpc, or OtherActiveNpc when the
// secondary bit is set). Dispatches on Configs.VarnType(id).
func handlePopVarn(s *ScriptState) error {
	npc := s.ActiveNpc
	if varSecondary(s) {
		npc = s.OtherActiveNpc
	}
	if npc == nil {
		return errNoVarEntity(varSecondary(s), "npc")
	}
	id := varOperandID(s)
	typ, err := s.varnType(id, "POP_VARN")
	if err != nil {
		return err
	}
	if typ == objtype.ScriptVarTypeString {
		npc.SetNpcVarNString(id, s.PopString())
	} else {
		npc.SetNpcVarN(id, int32(s.PopInt()))
	}
	return nil
}
