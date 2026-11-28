package script

import "sync/atomic"

// Pointer is a bitmask of active-entity slot flags. Handlers assert the required
// pointer is set before accessing the corresponding active entity.
type Pointer uint32

// Bit positions mirror the TS ScriptPointer enum ordinals
// (ScriptPointer.ts:8-18) exactly, where TS stores the mask as
// `1 << ScriptPointer` (ScriptState.ts:165). The mask is internal-only
// (never serialized to wire or disk), but matching TS keeps the
// citations literally true and avoids confusion. PtrFindDb is a goscape
// extension — TS has no DB pointer in the enum — so it takes the first
// free bit after TS's _LAST sentinel (ordinal 10).
const (
	PtrActivePlayer  Pointer = 1 << 0 // TS ScriptPointer.ActivePlayer (ordinal 0)
	PtrActivePlayer2 Pointer = 1 << 1 // TS ActivePlayer2 (ordinal 1)

	// PtrProtectedActivePlayer is the slot-0 protect flag — TS
	// ProtectedActivePlayer (ordinal 2). Set by `Init` when
	// `protect=true` and `self != nil`, by P_FINDUID success on
	// intOperand=0, and cleared by Player.CloseModal. NAI-133.
	PtrProtectedActivePlayer Pointer = 1 << 2

	// PtrProtectedActivePlayer2 is the slot-1 protect flag — TS
	// ProtectedActivePlayer2 (ordinal 3). Set ONLY by P_FINDUID success
	// on intOperand=1; TS never sets this from the engine. NAI-133.
	PtrProtectedActivePlayer2 Pointer = 1 << 3

	PtrActiveNpc  Pointer = 1 << 4 // TS ActiveNpc (ordinal 4)
	PtrActiveNpc2 Pointer = 1 << 5 // TS ActiveNpc2 (ordinal 5)
	PtrActiveLoc  Pointer = 1 << 6 // TS ActiveLoc (ordinal 6)
	PtrActiveLoc2 Pointer = 1 << 7 // TS ActiveLoc2 (ordinal 7)
	PtrActiveObj  Pointer = 1 << 8 // TS ActiveObj (ordinal 8)
	PtrActiveObj2 Pointer = 1 << 9 // TS ActiveObj2 (ordinal 9)

	// PtrFindDb is goscape-only (no TS enum slot). S7g: DB_FIND* /
	// DB_LISTALL* set it; DB_FINDNEXT / DB_FIND_REFINE require it.
	PtrFindDb Pointer = 1 << 10

	// PtrGuardProtected and PtrGuardProtected2 are goscape-only (no TS
	// slot): what the run-time guard of DEVIATION SYNC289-D5
	// (requireProtectedActivePlayer) accepts besides the protected bit
	// itself. GrantProtected sets one together with the protected bit, and
	// nothing clears it for the rest of the script state's life.
	//
	// The guard has no counterpart in Engine-TS at this pin, where a
	// command's pointer requirements are the compiler's business alone; it
	// must therefore never refuse what the compiler accepted. For the
	// compiler a script holds p_active_player from the moment its trigger or
	// a successful p_finduid grants it until NPC_DELAY / NPC_ARRIVEDELAY /
	// FINDUID "corrupt" it — in particular across p_delay, p_pausebutton,
	// p_countdialog and world_delay. The protected BIT does not live that
	// long: every run of a script by a player or an npc ends by removing it
	// (ReleaseProtected), a player-side resume grants the primary one again,
	// and a resume by the world queue or by an npc grants nothing. The
	// reference content relies on the compiler's view in 55 places — an NPC's
	// script that takes a player with p_finduid, suspends on the player and
	// goes on with protected commands ([ai_timer,nora_t_hagg]: "Stop!
	// Thief!", p_delay(1), the curse, p_delay(3), p_teleport) — and goscape,
	// testing the bit, aborted each of them at the first protected command
	// after the suspension ("P_DELAY: script not protected"); Engine-TS runs
	// them (RUN: tools/serverdiff scenario `witch`). The guard bit is a
	// superset of the compiler's p_active_player, so no accepted script is
	// refused; TestPointerFlow_ReferenceContent walks every script of the
	// reference pack to check it.
	//
	// What Engine-TS itself tests at run time — a protected varp or inv, the
	// p_finduid short cut — still reads the protected bit, not this one.
	PtrGuardProtected  Pointer = 1 << 11
	PtrGuardProtected2 Pointer = 1 << 12
)

// GrantProtected gives the script protected access to its primary active
// player (secondary == false: TS pointerAdd(ProtectedActivePlayer)) or its
// secondary one, and records the grant for the run-time guard.
func (s *ScriptState) GrantProtected(secondary bool) {
	if secondary {
		s.Pointers |= PtrProtectedActivePlayer2 | PtrGuardProtected2
		return
	}
	s.Pointers |= PtrProtectedActivePlayer | PtrGuardProtected
}

// NAI-11 aliases for the reserved *2 slot flags, named after TS's
// runNpcScript semantics.
const (
	// PtrOtherActiveNpc aliases PtrActiveNpc2. Used by NAI-11's
	// runNpcScript target type-dispatch for NPC→NPC AI targets.
	PtrOtherActiveNpc = PtrActiveNpc2
)

// ReleaseProtected is the tail of Player.runScript and of Npc.executeScript
// (Player.ts:2189-2197, Npc.ts:239-247 @1d25566c), run after EVERY run of a
// script by a player or an npc, however it ended:
//
//	if (script.pointerGet(ProtectedActivePlayer) && script._activePlayer) {
//	    script.pointerRemove(ProtectedActivePlayer);
//	    script._activePlayer.protect = false;
//	}
//	(the same for ProtectedActivePlayer2 and _activePlayer2)
//
// It removes the pointers and returns the players whose protect flag the
// caller must clear (nil where the pointer was not held). A script that is
// suspended therefore holds no protected access while it waits; a player-side
// resume grants the primary one again (Player.runScript, protect = true), a
// resume by the world queue or by an npc grants nothing. The guard's record of
// the grant (PtrGuardProtected) stays: it follows the compiler, for which
// p_active_player survives every suspension but npc_delay.
func (s *ScriptState) ReleaseProtected() (primary, secondary ActivePlayer) {
	if s.Pointers&PtrProtectedActivePlayer != 0 && s.Self != nil {
		s.Pointers &^= PtrProtectedActivePlayer
		primary = s.Self
	}
	if s.Pointers&PtrProtectedActivePlayer2 != 0 && s.Self2 != nil {
		s.Pointers &^= PtrProtectedActivePlayer2
		secondary = s.Self2
	}
	return primary, secondary
}

// guardRefusals counts the times the run-time pointer guard (DEVIATION
// SYNC289-D5) stopped a script at a point where Engine-TS tests nothing: a
// protected command without protected access, an active-player command whose
// player is bound but whose pointer is not, DB_FINDNEXT / DB_FIND_REFINE
// without find_db. (A command whose entity is simply not there is not
// counted: TS throws on that too, 'Attempt to access null active_player'.)
//
// On compiled content it must stay 0 — the compiler has checked every one of
// these — so any other value is a script that goscape aborts and Engine-TS
// runs. tools/serverdiff prints it after every scenario.
var guardRefusals atomic.Uint64

// GuardRefusals returns the count; see guardRefusals.
func GuardRefusals() uint64 { return guardRefusals.Load() }
