package script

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

// pointerNames are the names TS prints for each pointer, in ordinal order
// (ScriptPointerNameMap, ScriptPointer.ts:21-33 @e1dea19f).
var pointerNames = [...]string{
	"ActivePlayer", "ActivePlayer2", "ProtectedActivePlayer", "ProtectedActivePlayer2",
	"ActiveNpc", "ActiveNpc2", "ActiveLoc", "ActiveLoc2", "ActiveObj", "ActiveObj2",
}

// pointerPrint is TS ScriptState.pointerPrint (ScriptState.ts:201-209): the
// names of the set pointers, ", "-separated, in ordinal order.
func pointerPrint(flags Pointer) string {
	text := ""
	for i, name := range pointerNames {
		if flags&(1<<i) != 0 {
			if text != "" {
				text += ", "
			}
			text += name
		}
	}
	return text
}

// RefError is an error that also carries the message Engine-TS gives the
// player for it. goscape's handlers word their errors their own way ("P_DELAY:
// script not protected"), and tests and logs hold them to that; where the
// reference's wording is known the handler returns a RefError, and the
// script-error report to the player (modules/world handlePlayerScriptError)
// uses Ref — which is what the client receives, a MESSAGE_GAME that the
// whole-server comparison compares.
//
// Ref is the reference's err.message as the handler throws it; the runner
// puts the opcode in front of it the way ScriptRunner.execute's catch does
// (ScriptRunner.ts:172-186: `<opcode name, lower case> <message>`, with a
// leading '.' for a secondary operand).
type RefError struct {
	Err error
	Ref string
}

func (e *RefError) Error() string { return e.Err.Error() }
func (e *RefError) Unwrap() error { return e.Err }

// requiredPointerError is the failure of TS ScriptState.pointerCheck
// (ScriptState.ts:187-194): "Required pointer: X, current: A, B".
func requiredPointerError(s *ScriptState, required Pointer, err error) error {
	return &RefError{Err: err, Ref: "Required pointer: " + pointerPrint(required) + ", current: " + pointerPrint(s.Pointers)}
}
