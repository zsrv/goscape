package script

// Operand-aware active-player resolution.
//
// In RuneScript a player command may be written bare (`mes`, `uid`) or with a
// leading `.` (`.mes`, `.uid`). The compiler encodes that prefix as the
// instruction's int operand: 0 → primary active player, 1 → secondary. TS
// resolves this through the ScriptState.activePlayer getter
// (ScriptState.ts:214-241); every PlayerOps handler that operates on "the
// active player" reads that getter rather than a fixed field.
//
// goscape stores the two players in Self (primary) and Self2 (secondary). The
// helpers below resolve the operand so handlers can mirror TS by calling
// s.activePlayer() instead of touching s.Self directly. For operand 0 (the
// overwhelmingly common, non-`.`-prefixed case) activePlayer() == Self, so
// converting a handler from s.Self to s.activePlayer() is behaviourally a
// no-op there and only changes the previously-broken operand-1 path.

// intOperand returns the int operand of the instruction at the current PC.
// Mirrors TS ScriptState.intOperand (ScriptState.ts:309-311). Defaults to 0
// (primary active player) when the script/PC are not in a dispatchable state
// — production handlers always run with a valid Script and in-bounds PC, but
// unit tests that invoke a handler directly may construct a bare ScriptState;
// operand 0 keeps those on the primary slot, matching the pre-operand-aware
// behaviour.
func (s *ScriptState) intOperand() int32 {
	if s.Script == nil || s.PC < 0 || s.PC >= len(s.Script.IntOperands) {
		return 0
	}
	return s.Script.IntOperands[s.PC]
}

// activePlayer returns the operand-resolved primary active player: Self for
// operand 0, Self2 for operand 1. Mirrors TS ScriptState.activePlayer getter
// (ScriptState.ts:214-221).
func (s *ScriptState) activePlayer() ActivePlayer {
	if s.intOperand() == 0 {
		return s.Self
	}
	return s.Self2
}

// activePlayer2 returns the operand-resolved SECONDARY active player: Self2
// for operand 0, Self for operand 1 (the inverse of activePlayer). Mirrors
// the TS ScriptState.activePlayer2 getter restored at 2e3bcf43
// (ScriptState.ts:223-229):
//
//	get activePlayer2() {
//	    const player = this.intOperand === 0 ? this._activePlayer2 : this._activePlayer;
//	    if (player === null) throw new Error('Attempt to access null active_player');
//	    return player;
//	}
//
// Callers gate on requireActivePlayer2 first (goscape's typed-error
// equivalent of the TS null-throw).
func (s *ScriptState) activePlayer2() ActivePlayer {
	if s.intOperand() == 0 {
		return s.Self2
	}
	return s.Self
}

// requireActivePlayer2 is the secondary-slot dual of requireActivePlayer:
// it checks PtrActivePlayer2 / s.Self2 (primary-slot convention — see the
// requireActivePlayer rationale in handlers_player.go; the operand-1
// inversion is handled by activePlayer2()). Reintroduced at the 254
// pin-advance for HINT_PL (its only production caller, mirroring the
// restored TS activePlayer2 getter).
func requireActivePlayer2(s *ScriptState, op string) error {
	if s.Self2 == nil {
		return errNullActivePlayer(ErrNoActivePlayer2)
	}
	if s.Pointers&PtrActivePlayer2 == 0 {
		// bound, but the pointer bit is not set: goscape's guard only
		// (DEVIATION SYNC289-D5), in its own words
		guardRefusals.Add(1)
		return ErrNoActivePlayer2
	}
	return nil
}

// activePlayerPointer returns the pointer-flag bit for the operand-resolved
// primary active-player slot (PtrActivePlayer for operand 0, PtrActivePlayer2
// for operand 1).
func (s *ScriptState) activePlayerPointer() Pointer {
	if s.intOperand() == 0 {
		return PtrActivePlayer
	}
	return PtrActivePlayer2
}

// setActivePlayer writes p into the operand-resolved primary slot and sets the
// matching pointer flag. Mirrors TS ScriptState.activePlayer setter
// (ScriptState.ts:235-241). Used by FINDUID/P_FINDUID.
func (s *ScriptState) setActivePlayer(p ActivePlayer) {
	if s.intOperand() == 0 {
		s.Self = p
		s.Pointers |= PtrActivePlayer
	} else {
		s.Self2 = p
		s.Pointers |= PtrActivePlayer2
	}
}

// activeNpc returns the operand-resolved active npc: ActiveNpc for operand 0,
// OtherActiveNpc for operand 1. Mirrors TS ScriptState.activeNpc getter
// (ScriptState.ts:246-252) — the `.npc` / `.npc2` selector that every NpcOps
// read/mutate handler resolves via checkedHandler(ActiveNpc[intOperand]).
// Returns nil when the resolved slot is unset; callers gate on
// requireActiveNpc first.
func (s *ScriptState) activeNpc() ActiveNpc {
	if s.intOperand() == 0 {
		return s.ActiveNpc
	}
	return s.OtherActiveNpc
}

// activeLoc returns the operand-resolved active loc: ActiveLoc for operand 0,
// OtherActiveLoc for operand 1. Mirrors TS ScriptState.activeLoc getter
// (ScriptState.ts:269-279) — the `.loc` / `.loc2` selector. Returns nil when
// the resolved slot is unset; callers gate on requireActiveLoc first.
func (s *ScriptState) activeLoc() ActiveLoc {
	if s.intOperand() == 0 {
		return s.ActiveLoc
	}
	return s.OtherActiveLoc
}

// activeObj returns the operand-resolved active obj: ActiveObj for operand 0,
// OtherActiveObj for operand 1. Mirrors TS ScriptState.activeObj getter
// (ScriptState.ts:289-299) — the `.obj` / `.obj2` selector. Returns nil when
// the resolved slot is unset; callers gate on requireActiveObj first.
func (s *ScriptState) activeObj() ActiveObj {
	if s.intOperand() == 0 {
		return s.ActiveObj
	}
	return s.OtherActiveObj
}

// suspendOperand is the int operand of the instruction that suspended the
// script. Execute advances PC past a handler that returns nil — including
// one that has just set a suspended Execution state — so that instruction is
// at PC-1.
func (s *ScriptState) suspendOperand() int32 {
	pc := s.PC - 1
	if s.Script == nil || pc < 0 || pc >= len(s.Script.IntOperands) {
		return 0
	}
	return s.Script.IntOperands[pc]
}

// SuspendPlayer is the player a script that has just suspended (p_delay,
// p_arrivedelay, p_pausebutton, p_countdialog) must be parked on: the
// operand-resolved player of the suspending instruction — Self for the plain
// command, Self2 for the `.`-prefixed one.
//
// TS stores the continuation with `script.activePlayer.activeScript = script`
// (Player.ts:2216-2218, Npc.ts:230-233, World.ts:548-549 @1d25566c), and
// script.activePlayer is the operand-aware getter evaluated at the suspending
// instruction (TS leaves pc on it). So after `.p_delay(4)` it is the DELAYED
// player who holds the script and resumes it when their delay ends — not the
// player who ran it.
func (s *ScriptState) SuspendPlayer() ActivePlayer {
	if s.suspendOperand() == 0 {
		return s.Self
	}
	return s.Self2
}

// SuspendNpc is SuspendPlayer for npc_delay / npc_arrivedelay: the
// operand-resolved npc of the suspending instruction (TS
// `script.activeNpc.activeScript = script`).
func (s *ScriptState) SuspendNpc() ActiveNpc {
	if s.suspendOperand() == 0 {
		return s.ActiveNpc
	}
	return s.OtherActiveNpc
}
