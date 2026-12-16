package script

import "strings"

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
)

// NAI-11 aliases for the reserved *2 slot flags, named after TS's
// runNpcScript semantics.
const (
	// PtrOtherActiveNpc aliases PtrActiveNpc2. Used by NAI-11's
	// runNpcScript target type-dispatch for NPC→NPC AI targets.
	PtrOtherActiveNpc = PtrActiveNpc2
)

// ReleaseProtected is the tail of Player.runScript and of Npc.executeScript
// (Player.ts, Npc.ts @2e3bcf43), run after EVERY run of a script by a player
// or an npc, however it ended:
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
// resume by the world queue or by an npc grants nothing.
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

// pointerNames are the names TS prints for each pointer, in ordinal order
// (ScriptPointerNameMap, ScriptPointer.ts:22-34 @2e3bcf43).
var pointerNames = [...]string{
	"ActivePlayer", "ActivePlayer2", "ProtectedActivePlayer", "ProtectedActivePlayer2",
	"ActiveNpc", "ActiveNpc2", "ActiveLoc", "ActiveLoc2", "ActiveObj", "ActiveObj2",
}

// pointerPrint is ScriptState.pointerPrint (ScriptState.ts @2e3bcf43): the
// names of the set pointers, ", " between them, in ordinal order.
func pointerPrint(flags Pointer) string {
	var names []string
	for i, name := range pointerNames {
		if flags&(1<<i) != 0 {
			names = append(names, name)
		}
	}
	return strings.Join(names, ", ")
}

// errRequiredPointer is pointerCheck's throw, what checkedHandler makes of a
// missing pointer before the handler runs:
//
//	throw new Error(`Required pointer: ${ScriptState.pointerPrint(flag)}, current: ${ScriptState.pointerPrint(this.pointers)}`);
func errRequiredPointer(s *ScriptState, required Pointer, class error) error {
	return throwAs(class, "Required pointer: %s, current: %s", pointerPrint(required), pointerPrint(s.Pointers))
}

// slotPointer is `pointer[state.intOperand]` for the pair primary and the one
// after it.
func (s *ScriptState) slotPointer(primary Pointer) Pointer {
	if s.intOperand() != 0 {
		return primary << 1
	}
	return primary
}
