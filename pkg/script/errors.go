package script

import (
	"errors"
	"fmt"
	"strings"
)

// The text of a script error is the reference's.
//
// What a handler, a validator or the runner returns for a condition is the
// message Engine-TS throws for the same condition at this pin (9aadcec4),
// character for character: `throw new Error('...')` sites, the validators of
// ScriptValidators.ts, pointerCheck's "Required pointer: ..., current: ..."
// (ScriptState.ts:182-189), the active-entity getters, and — for the aborts
// that stand for an error the JavaScript engine raises by itself — the text
// JavaScriptCore gives it under bun, as RUN. Execute prefixes the opcode's
// name the way the catch of ScriptRunner.execute does (ScriptRunner.ts:
// 170-185), and that line is what a player on a debug world is sent and
// what the log carries. The handler-vector replay (*_vectors_test.go) holds
// every one of them to the recorded reference message.
//
// A handler error therefore carries NO opcode tag of its own and no goscape
// wording. The sentinels below are classes: an error built with refErr /
// refErrf has the reference's text and still answers errors.Is(err, class).
//
// The few conditions the reference cannot be in (a ScriptState without a
// World, a Provider, Configs — only a hand-built state has none) keep a
// goscape text ("no world", "no provider", "Configs not set on ScriptState",
// "no inv for type ...", ...), and so do the spots where goscape deliberately
// refuses what the reference does (marked DEVIATION).
var (
	// ErrNoActivePlayer: the active_player the instruction addresses — the
	// primary, or the secondary of a `.`-prefixed command — is not bound
	// (pointerCheck(ActivePlayer), `state.activePlayer`).
	ErrNoActivePlayer = errors.New("no active player")

	// ErrNoActivePlayer2: a var instruction's secondary player is not bound
	// ("No secondary active_player.", CoreOps.ts:30, 46).
	ErrNoActivePlayer2 = errors.New("no active player2")

	// ErrScriptNotProtected: the player is bound but the script holds no
	// protected access to it (pointerCheck(ProtectedActivePlayer) with
	// ActivePlayer present; a protected varp or inv written without it).
	ErrScriptNotProtected = errors.New("script not protected")

	// ErrNoActiveNpc: the active_npc the instruction addresses is not bound.
	ErrNoActiveNpc = errors.New("no active npc")

	// ErrNoActiveLoc / ErrNoActiveObj: likewise for active_loc, active_obj.
	ErrNoActiveLoc = errors.New("no active loc")
	ErrNoActiveObj = errors.New("no active obj")

	// ErrNoWorld is returned by handlers that need a World reference
	// (tick counter, surface lookup, member-flag, etc.) but have
	// s.World == nil. The reference always has a World: goscape's text.
	ErrNoWorld = errors.New("no world")

	// ErrNoProvider is returned by control-flow handlers (GOSUB, JUMP,
	// JUMP_WITH_PARAMS, GOSUB_WITH_PARAMS) when s.Provider is unbound.
	// The reference always has a provider: goscape's text.
	ErrNoProvider = errors.New("no provider")

	// ErrTriggerUnsafe is returned by LAST_* dialog opcodes when invoked
	// from a trigger whose allowlist does not include them. The text is the
	// reference's whole message (PlayerOps.ts:278, 301, 320, 339, 1023).
	ErrTriggerUnsafe = errors.New("is not safe to use in this trigger")

	// ErrReferenceTypeError marks an abort that stands for a JavaScript
	// TypeError in the reference: the TS handler, given the same input,
	// dies reading a property of undefined (an out-of-range page of
	// splitPages, a column a dbtable does not have, ...). ScriptRunner.execute
	// catches that like any other throw and aborts the script, so the Go
	// handler returns an error of this class instead of answering; its text
	// is JavaScriptCore's ("undefined is not an object (evaluating '...')"),
	// as bun prints it at the pin.
	ErrReferenceTypeError = errors.New("reference TypeError")

	// ErrReferenceRangeError: the same for a JavaScript RangeError.
	ErrReferenceRangeError = errors.New("reference RangeError")
)

// errTypeErrorUndefined is JavaScriptCore's TypeError for a property read of
// undefined: "undefined is not an object (evaluating '<source text>')",
// where the source text is the member expression as it stands in the
// reference's source — the text bun prints at this pin, as RUN.
func errTypeErrorUndefined(expr string) error {
	return refErr(ErrReferenceTypeError, "undefined is not an object (evaluating '"+expr+"')")
}

// refError is an error with the reference's text and a goscape class.
type refError struct {
	msg   string
	class error
}

func (e *refError) Error() string { return e.msg }
func (e *refError) Unwrap() error { return e.class }

// refErr is an error whose text is msg and which errors.Is(class).
func refErr(class error, msg string) error { return &refError{msg: msg, class: class} }

// refErrf is refErr with a format.
func refErrf(class error, format string, a ...any) error {
	return &refError{msg: fmt.Sprintf(format, a...), class: class}
}

// nameText is a config's debugname in a message: `${type.debugname}` is
// "null" for one that has none (ConfigType.ts:6), which goscape holds as "".
func nameText(debugName string) string {
	if debugName == "" {
		return "null"
	}
	return debugName
}

// errConfigType is ScriptInputConfigTypeValidator's throw
// (ScriptValidators.ts:75): name is the validator's ('Obj', 'Npc', 'Varp', ...).
func errConfigType(name string, input int) error {
	return fmt.Errorf("An input for a %s type was not valid to use. Input was %d.", name, input)
}

// errRange is ScriptInputRangeValidator's throw (ScriptValidators.ts:94, 103).
func errRange(name string, lo, hi, input int) error {
	return fmt.Errorf("An input for a %s was out of range. Range should be: %d to %d. Input was %d.", name, lo, hi, input)
}

// The validators without a parameter (ScriptValidators.ts:39, 46, 53).
var (
	errNumberNull     = errors.New("An input number was null(-1).")
	errNumberNegative = errors.New("An input number was negative.")
	errStringNull     = errors.New("An input string was null(-1).")
)

// The active-entity getters (ScriptState.ts:214-220, 238-244, 262-268,
// 285-291): `state.activePlayer` and its kin throw when the slot the operand
// selects holds nothing.
var (
	errNullActivePlayer = refErr(ErrNoActivePlayer, "Attempt to access null active_player")
	errNullActiveNpc    = refErr(ErrNoActiveNpc, "Attempt to access null active_npc")
	errNullActiveLoc    = refErr(ErrNoActiveLoc, "Attempt to access null active_loc")
	errNullActiveObj    = refErr(ErrNoActiveObj, "Attempt to access null active_obj")
)

// pointerNames are ScriptPointerNameMap's (ScriptPointer.ts:21-33), by bit.
var pointerNames = [...]string{
	"ActivePlayer", "ActivePlayer2", "ProtectedActivePlayer", "ProtectedActivePlayer2",
	"ActiveNpc", "ActiveNpc2", "ActiveLoc", "ActiveLoc2", "ActiveObj", "ActiveObj2",
}

// pointerPrint is ScriptState.pointerPrint (ScriptState.ts:196-204): the
// names of the set flags, ", "-separated. PtrFindDb, which the reference's
// enum does not have, is not printed.
func pointerPrint(flags Pointer) string {
	var b strings.Builder
	for i, name := range pointerNames {
		if flags&(1<<i) != 0 {
			if b.Len() > 0 {
				b.WriteString(", ")
			}
			b.WriteString(name)
		}
	}
	return b.String()
}

// pointerCheck is ScriptState.pointerCheck for one pointer
// (ScriptState.ts:182-189): "Required pointer: <name>, current: <names>".
// The class is that of the entity that is missing: for a Protected* pointer,
// ErrScriptNotProtected when the plain player pointer is there.
func (s *ScriptState) pointerCheck(p Pointer) error {
	if s.Pointers&p == p {
		return nil
	}
	var class error
	switch p {
	case PtrActivePlayer, PtrActivePlayer2:
		class = ErrNoActivePlayer
	case PtrProtectedActivePlayer:
		class = ErrScriptNotProtected
		if s.Pointers&PtrActivePlayer == 0 {
			class = ErrNoActivePlayer
		}
	case PtrProtectedActivePlayer2:
		class = ErrScriptNotProtected
		if s.Pointers&PtrActivePlayer2 == 0 {
			class = ErrNoActivePlayer
		}
	case PtrActiveNpc, PtrActiveNpc2:
		class = ErrNoActiveNpc
	case PtrActiveLoc, PtrActiveLoc2:
		class = ErrNoActiveLoc
	case PtrActiveObj, PtrActiveObj2:
		class = ErrNoActiveObj
	}
	return refErrf(class, "Required pointer: %s, current: %s", pointerPrint(p), pointerPrint(s.Pointers))
}

// errNoEntity is what the instruction at PC throws when an entity it needs
// is not there. At this pin most handlers are wrapped in
// checkedHandler(pointer, handler) (ScriptPointer.ts:47-56), which runs
// `state.pointerCheck(pointer[state.intOperand])` before the handler body: a
// wrapped opcode whose pointer is not set dies there, with pointerCheck's
// text. Otherwise the body's own read of the entity is what throws, and
// getter is that read's error (`state.activePlayer` and its kin).
func (s *ScriptState) errNoEntity(getter error) error {
	if s.Script != nil && s.PC >= 0 && s.PC < len(s.Script.Opcodes) {
		if pair, ok := checkedPointers[s.Script.Opcodes[s.PC]]; ok {
			// `pointer[state.intOperand]` with an operand that is neither 0
			// nor 1 is undefined, and `1 << undefined` is 1: ActivePlayer.
			p := PtrActivePlayer
			if operand := s.intOperand(); operand == 0 || operand == 1 {
				p = pair[operand]
			}
			if err := s.pointerCheck(p); err != nil {
				return err
			}
		}
	}
	return getter
}
