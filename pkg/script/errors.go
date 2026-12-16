package script

import (
	"errors"
	"fmt"
)

// RefError is what a handler, a validator or the runner returns where the
// reference throws: an error whose text IS the message of the Error that
// Engine-TS throws for the same condition, word for word, before
// ScriptRunner.execute puts the opcode's name in front of it
// (ScriptRunner.ts:170-186 @2e3bcf43). That text is observable — a player
// on a debug world is sent "script error: <message>", and the server logs
// the same line — so it is ported like any other behaviour.
//
// Class is the sentinel a caller tests with errors.Is (ErrNoActivePlayer,
// ErrReferenceTypeError, ...); it says what kind of failure this is and has
// no part in the text. It may be nil.
//
// An error of a handler that is NOT a RefError is a condition the reference
// does not raise at all (a nil World on a test fixture, a DB_FINDNEXT without
// a find before it, ...): its wording is goscape's own.
type RefError struct {
	Text  string
	Class error
}

func (e *RefError) Error() string { return e.Text }
func (e *RefError) Unwrap() error { return e.Class }

// throwf is `throw new Error(...)` with the reference's message.
func throwf(format string, a ...any) error {
	return &RefError{Text: fmt.Sprintf(format, a...)}
}

// throwAs is throwf with the class a caller can test for.
func throwAs(class error, format string, a ...any) error {
	return &RefError{Text: fmt.Sprintf(format, a...), Class: class}
}

// The messages of ScriptValidators.ts @2e3bcf43. A number is printed as
// JavaScript prints the int32 the handler popped.

// errConfigInput is ScriptInputConfigTypeValidator's throw
// (ScriptValidators.ts:71); name is the validator's ('Loc', 'Varp', ...).
func errConfigInput(name string, input int) error {
	return throwAs(ErrInvalidInput, "An input for a %s type was not valid to use. Input was %d.", name, input)
}

// errRangeInput is ScriptInputRangeValidator's throw (ScriptValidators.ts:90,
// :99 for a coord).
func errRangeInput(name string, lo, hi, input int) error {
	return throwAs(ErrInvalidInput, "An input for a %s was out of range. Range should be: %d to %d. Input was %d.", name, lo, hi, input)
}

// errNumberNull, errNumberNegative and errStringNull are NumberNotNull,
// NumberPositive and StringNotNull (ScriptValidators.ts:40, :47, :54).
func errNumberNull() error { return throwAs(ErrInvalidInput, "An input number was null(-1).") }
func errNumberNegative() error {
	return throwAs(ErrInvalidInput, "An input number was negative.")
}
func errStringNull() error { return throwAs(ErrInvalidInput, "An input string was null(-1).") }

// The ScriptState getters' throws (ScriptState.ts:214-295 @2e3bcf43).
func errNullActivePlayer(class error) error {
	return throwAs(class, "Attempt to access null active_player")
}
func errNullActiveNpc() error { return throwAs(ErrNoActiveNpc, "Attempt to access null active_npc") }
func errNullActiveLoc() error { return throwAs(ErrNoActiveLoc, "Attempt to access null active_loc") }
func errNullActiveObj() error { return throwAs(ErrNoActiveObj, "Attempt to access null active_obj") }

// errTypeError stands for a TypeError the JavaScript engine itself raises in
// the reference's handler; text is what the pin's runtime prints
// (JavaScriptCore under bun at this pin), as RUN.
func errTypeError(format string, a ...any) error {
	return throwAs(ErrReferenceTypeError, format, a...)
}

// errUndefined is JavaScriptCore's message for reading a property of
// undefined. It quotes the source: expr is the expression of the reference's
// handler, as written there.
func errUndefined(expr string) error {
	return errTypeError("undefined is not an object (evaluating '%s')", expr)
}

// Sentinels: the CLASS of a failure, for errors.Is. A handler returns a
// RefError that carries the reference's message and unwraps to one of these.
// A sentinel returned bare is a condition only goscape raises (see RefError),
// and then its own text is what is shown.
var (
	// ErrNoActivePlayer is returned by requireActivePlayer when the
	// script has no PtrActivePlayer / s.Self bound. Mirrors TS
	// `checkedHandler(ActivePlayer, ...)`.
	ErrNoActivePlayer = errors.New("no active player")

	// ErrNoActivePlayer2 is the secondary-slot dual of ErrNoActivePlayer,
	// returned by requireActivePlayer2 when PtrActivePlayer2 / s.Self2 is
	// unbound. NAI-39.
	ErrNoActivePlayer2 = errors.New("no active player2")

	// ErrScriptNotProtected is returned by requireProtectedActivePlayer
	// when the script holds an ActivePlayer slot but not the protect
	// flag. Chained after ErrNoActivePlayer so the unprotected-but-bound
	// case reports this; the wholly-unbound case reports
	// ErrNoActivePlayer.
	ErrScriptNotProtected = errors.New("script not protected")

	// ErrNoActiveLoc and ErrNoActiveObj: the activeLoc / activeObj getter
	// found nothing bound (ScriptState.ts:269-295 @2e3bcf43).
	ErrNoActiveLoc = errors.New("no active loc")
	ErrNoActiveObj = errors.New("no active obj")

	// ErrInvalidInput: a ScriptValidators.ts validator rejected an input.
	ErrInvalidInput = errors.New("invalid input")

	// ErrNoScript: a command named a script the pack does not have.
	ErrNoScript = errors.New("no such script")

	// ErrUnimplemented: a command whose handler only throws 'unimplemented'.
	ErrUnimplemented = errors.New("unimplemented")

	// ErrNoActiveNpc is returned by requireActiveNpc when the script has
	// no ActiveNpc bound. Mirrors TS `checkedHandler(ActiveNpc, ...)`.
	ErrNoActiveNpc = errors.New("no active npc")

	// ErrNoWorld is returned by handlers that need a World reference
	// (tick counter, surface lookup, member-flag, etc.) but have
	// s.World == nil.
	ErrNoWorld = errors.New("no world")

	// ErrNoProvider is returned by control-flow handlers (GOSUB, JUMP,
	// JUMP_WITH_PARAMS, GOSUB_WITH_PARAMS) when s.Provider is unbound.
	// The same sentinel covers the variant "Provider not set on
	// ScriptState" of GETTIMER.
	ErrNoProvider = errors.New("no provider")

	// ErrTriggerUnsafe is returned by LAST_* dialog opcodes when invoked
	// from a trigger whose allowlist does not include them. See
	// errTriggerUnsafe.
	ErrTriggerUnsafe = errors.New("is not safe to use in this trigger")

	// ErrReferenceTypeError marks an abort that stands for a JavaScript
	// TypeError in the reference: the TS handler, given the same input,
	// dies reading a property of undefined (an out-of-range page of
	// splitPages, a column a dbtable does not have, ...). ScriptRunner.execute
	// catches that like any other throw and aborts the script, so the Go
	// handler returns an error wrapping this one instead of answering.
	ErrReferenceTypeError = errors.New("reference TypeError")
)

// errTriggerUnsafe is the LAST_* commands' throw outside the triggers that
// set what they read (PlayerOps.ts:278 and on @2e3bcf43).
func errTriggerUnsafe() error {
	return throwAs(ErrTriggerUnsafe, "is not safe to use in this trigger")
}

// errStackOverflow is GOSUB's and GOSUB_WITH_PARAMS's throw at 50 frames
// (CoreOps.ts:227, :238 @2e3bcf43).
func errStackOverflow() error { return throwf("stack overflow") }

// errNoProc is the throw of GOSUB, JUMP and their _WITH_PARAMS forms for a
// script id the provider does not have: `unable to find proc ${proc}` prints
// the missing script itself, which is undefined (CoreOps.ts:231-258
// @2e3bcf43).
func errNoProc() error { return throwAs(ErrNoScript, "unable to find proc undefined") }

// errOldIterator is a script iterator's throw when it is asked for its next
// entity on a later tick than it was made on (ScriptIterators.ts @2e3bcf43);
// name is the class the message names.
func errOldIterator(name string) error {
	return throwAs(ErrOldIterator, "[%s] tried to use an old iterator. Create a new iterator instead.", name)
}

// NoScriptError is the queue and timer commands' throw for a script id the
// provider does not have: `Unable to find ${what} script: ${id}` with what
// "queue" or "timer" (PlayerOps.ts:107-191, :836-865 @2e3bcf43). The id is
// printed as the int32 the handler popped. Exported for the ActivePlayer
// implementation, which makes the same lookup.
func NoScriptError(what string, scriptID uint32) error {
	return throwAs(ErrNoScript, "Unable to find %s script: %d", what, int32(scriptID))
}

// ErrEntityListFull is EntityList.next()'s throw when every npc id is taken
// (EntityList.ts:33 @2e3bcf43): NPC_ADD asks World.getNextNid() for an id
// before anything else is done with the new npc, so a full list aborts the
// script with these words. WorldVars.AddNpcAt returns it.
var ErrEntityListFull error = &RefError{Text: "[EntityList] no space for new entities"}
