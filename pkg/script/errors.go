package script

import (
	"errors"
	"fmt"
)

// Script errors carry the reference's words.
//
// What a handler, a validator or the runner returns for a condition Engine-TS
// throws on is an error whose text IS the message Engine-TS throws
// (`err.message`), character for character: script.Execute puts the opcode
// in front of it the way the catch of ScriptRunner.execute does
// (ScriptRunner.ts:172-186 @e1dea19f), and the result is what a player on a
// debug world is sent as "script error: ..." and what the server logs. The
// texts are pinned by the handler vectors (testdata/ts225_*_vectors.txt: the
// message of every call that threw, RUN on the reference) and by
// tools/serverdiff `probe-errors`.
//
// A message the JavaScript engine words itself — reading a property of
// undefined is a TypeError — is the text bun's JavaScriptCore gives at the
// pin, as RUN ("undefined is not an object (evaluating 'table.debugname')").
//
// The sentinels below are CLASSES, for errors.Is: an error made by refErr
// has the reference's text and unwraps to its class. An error for a
// condition the reference cannot be in — no World bound, no Configs — has
// goscape's own words; nothing compares them.

// scriptError is an error with the reference's text and, optionally, a
// class sentinel it unwraps to.
type scriptError struct {
	msg   string
	class error
}

func (e *scriptError) Error() string { return e.msg }
func (e *scriptError) Unwrap() error { return e.class }

// refErr returns an error whose text is msg — the reference's message —
// and which errors.Is reports as class (nil for none).
func refErr(class error, msg string) error {
	return &scriptError{msg: msg, class: class}
}

// refErrf is refErr with a format.
func refErrf(class error, format string, args ...any) error {
	return &scriptError{msg: fmt.Sprintf(format, args...), class: class}
}

// errConfigType is the failure of a TS ScriptInputConfigTypeValidator
// (ScriptValidators.ts:57-72 @e1dea19f): `An input for a ${name} type was
// not valid to use. Input was ${input}.`
func errConfigType(name string, input int) error {
	return refErrf(ErrInvalidInput, "An input for a %s type was not valid to use. Input was %d.", name, input)
}

// errRange is the failure of a TS ScriptInputRangeValidator
// (ScriptValidators.ts:74-92 @e1dea19f): `An input for a ${name} was out of
// range. Range should be: ${min} to ${max}. Input was ${input}.`
func errRange(name string, lo, hi, input int) error {
	return refErrf(ErrInvalidInput, "An input for a %s was out of range. Range should be: %d to %d. Input was %d.", name, lo, hi, input)
}

// errTypeError is a JavaScript TypeError of the reference: msg is the text
// JavaScriptCore gives it at the pin, as RUN.
func errTypeError(msg string) error {
	return refErr(ErrReferenceTypeError, msg)
}

// printName is a config's debug name as a TS template string prints it: a
// config the pack gives no name has `debugname: string | null = null`
// (ConfigType.ts:6 @e1dea19f), which prints "null". READ.
func printName(name string) string {
	if name == "" {
		return "null"
	}
	return name
}

// Package-level sentinel errors: the classes of script error callers and
// tests ask about with errors.Is. Where the reference throws, a handler
// returns them wrapped in its message (refErr), and bare only when their own
// text is that message (ErrTriggerUnsafe, ErrNoNpcSpace).
var (
	// ErrNoActivePlayer: the script has no active_player bound — a missing
	// pointer (checkedHandler) or a null `state.activePlayer`.
	ErrNoActivePlayer = errors.New("no active player")

	// ErrNoActivePlayer2 is the secondary-slot dual of ErrNoActivePlayer.
	// NAI-39.
	ErrNoActivePlayer2 = errors.New("no active player2")

	// ErrScriptNotProtected: the player is bound and the script does not
	// hold protected access to it. A protected command with no player at
	// all is ErrNoActivePlayer (pointerClass).
	ErrScriptNotProtected = errors.New("script not protected")

	// ErrNoActiveNpc: the script has no active_npc bound.
	ErrNoActiveNpc = errors.New("no active npc")

	// ErrNoWorld is returned by handlers that need a World reference
	// (tick counter, surface lookup, member-flag, etc.) but have
	// s.World == nil.
	ErrNoWorld = errors.New("no world")

	// ErrNoProvider is returned by control-flow handlers (GOSUB, JUMP,
	// JUMP_WITH_PARAMS, GOSUB_WITH_PARAMS) when s.Provider is unbound.
	// The same sentinel covers the variant "Provider not set on
	// ScriptState" used by GOSUB_WITH_PARAMS — wrappers preserve the
	// opcode tag.
	ErrNoProvider = errors.New("no provider")

	// ErrTriggerUnsafe is returned by LAST_* dialog opcodes when invoked
	// from a trigger whose allowlist does not include them; its text is the
	// reference's (PlayerOps.ts:275, 298, 317, 336, 1029 @e1dea19f).
	ErrTriggerUnsafe = errors.New("is not safe to use in this trigger")

	// ErrNoActiveLoc and ErrNoActiveObj are the loc and obj duals of
	// ErrNoActiveNpc.
	ErrNoActiveLoc = errors.New("no active loc")
	ErrNoActiveObj = errors.New("no active obj")

	// ErrNoNpcSpace is what WorldVars.AddNpcAt returns when every npc id is
	// taken. Its text is the reference's: NPC_ADD asks World.getNextNid()
	// for an id, and EntityList.next() throws this when there is none
	// (EntityList.ts:33 @e1dea19f).
	ErrNoNpcSpace = errors.New("[EntityList] no space for new entities")

	// ErrInvalidInput is the class of a failed TS validator (`check(input,
	// XValid)`, ScriptValidators.ts): an id no config has, a number outside
	// a range, a null number or string.
	ErrInvalidInput = errors.New("invalid input")

	// ErrReferenceTypeError marks an abort that stands for a JavaScript
	// TypeError in the reference: the TS handler, given the same input,
	// dies reading a property of undefined (an out-of-range page of
	// splitPages, a column a dbtable does not have, ...). ScriptRunner.execute
	// catches that like any other throw and aborts the script, so the Go
	// handler returns an error wrapping this one instead of answering.
	ErrReferenceTypeError = errors.New("reference TypeError")
)
