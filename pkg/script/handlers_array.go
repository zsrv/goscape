package script

import "errors"

// The three array opcodes are not implemented by the reference at this pin
// (CoreOps.ts:232-242 @3c16994c):
//
//	[ScriptOpcode.DEFINE_ARRAY]: () => { throw new Error('unimplemented'); },
//	[ScriptOpcode.PUSH_ARRAY_INT]: () => { throw new Error('unimplemented'); },
//	[ScriptOpcode.POP_ARRAY_INT]: () => { throw new Error('unimplemented'); },
//
// A script that declares an array aborts on its first array instruction,
// with nothing popped. goscape used to run them (five int arrays per script,
// out-of-range reads answering 0), which no revision of the engine does.
var errUnimplemented = errors.New("unimplemented")

// GOSUB / GOSUB_WITH_PARAMS past 50 frames (CoreOps.ts:195-197, 206-208).
var errStackOverflow = errors.New("stack overflow")

// A GOSUB or JUMP to an id no script has: `throw new Error(`+"`unable to find proc ${proc}`"+`)`
// where proc is what ScriptProvider.get answered — undefined
// (CoreOps.ts:198-201, 209-212, 217-220, 225-228).
var errNoProc = errors.New("unable to find proc undefined")

func handleDefineArray(*ScriptState) error  { return errUnimplemented }
func handlePushArrayInt(*ScriptState) error { return errUnimplemented }
func handlePopArrayInt(*ScriptState) error  { return errUnimplemented }

// handleSwitch looks up the popped key in the per-instruction switch
// table and advances PC by the table's offset when that offset is
// non-zero. Falls through on miss.
//
// TS (CoreOps.ts:244) reads `const result = table[key]` and branches on
// `if (result)` — truthy, not key-presence. A missing key yields
// undefined (falsy → fall through); a present key with offset 0 is also
// falsy → fall through. Go's map zero-value is 0, so reading the offset
// directly and testing `!= 0` reproduces both cases exactly (a present
// 0-offset would have been a no-op `PC += 0` under the old key-presence
// test, so behaviour is unchanged in practice — this just mirrors TS).
func handleSwitch(s *ScriptState) error {
	key := int32(s.PopInt())
	tableIdx := int(s.Script.IntOperands[s.PC])
	if tableIdx < 0 || tableIdx >= len(s.Script.SwitchTables) {
		return nil
	}
	if offset := s.Script.SwitchTables[tableIdx][key]; offset != 0 {
		s.PC += int(offset)
	}
	return nil
}
