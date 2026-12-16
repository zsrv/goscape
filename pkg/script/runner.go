package script

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// Init creates a fresh ScriptState ready to execute script.
//
// int/string arguments are copied into the script's local arrays in declaration
// order (index 0 = first arg). self is wired to Self and PtrActivePlayer is set
// if self != nil. PtrProtectedActivePlayer is set when protect=true and self != nil.
//
// The PC starts at 0; the first instruction is executed on the first Execute tick.
func Init(script *ScriptFile, self ActivePlayer, protect bool, intArgs []int, stringArgs []string) *ScriptState {
	// PERF-3: the three fixed-capacity buffers come from the pool
	// (pool.go); a fresh-from-New bundle is zeroed by make, a recycled one
	// has stringStack/frames cleared by Release and an intentionally-dirty
	// intStack (unobservable — see pool.go). Locals stay freshly allocated:
	// RuneScript reads them before writing and relies on zero-init.
	b := buffersPool.Get().(*scriptBuffers)
	s := &ScriptState{
		Script:    script,
		PC:        0,
		Execution: Running,

		// A fresh TS ScriptState has no split mesanim and no db row
		// (`splitMesanim: number = -1`, `dbRow: number = -1`,
		// ScriptState.ts:109,116 @e1dea19f). Left at Go's zero, a
		// SPLIT_GETANIM before any SPLIT_INIT answered mesanim 0's
		// length instead of -1.
		SplitMesanim: -1,
		DbRow:        -1,

		IntStack:    b.intStack,
		StringStack: b.stringStack,

		IntLocals:    make([]int, max(int(script.IntLocalCount), len(intArgs))),
		StringLocals: make([]string, max(int(script.StringLocalCount), len(stringArgs))),

		Frames: b.frames,

		Self:    self,
		Starter: self,
		buf:     b,
	}

	copy(s.IntLocals, intArgs)
	copy(s.StringLocals, stringArgs)

	if self != nil {
		s.Pointers |= PtrActivePlayer
		if protect {
			s.Pointers |= PtrProtectedActivePlayer
		}
	}

	return s
}

// Execute runs s until s.Execution != Running.
//
// Returns nil when execution completes normally (Execution == Finished after
// OpReturn with an empty frame stack). Returns a non-nil error on any runtime
// fault, with Execution set to Aborted.
//
// The error's text is the `err.message` Engine-TS ends up with in the catch
// of ScriptRunner.execute (ScriptRunner.ts:137-186 @e1dea19f): the message
// thrown — by a handler, a validator, the JavaScript engine, or the loop
// itself — with the name of the opcode at state.pc in lower case and a space
// in front of it, and a '.' in front of that for a secondary operand. And
// s.PC is left where TS leaves state.pc, which is the instruction the
// backtrace reports (Backtrace).
//
// The loop's own throws, in TS order:
//
//	if (state.pc >= opcodes.length || state.pc < -1)
//	    throw new Error('Invalid program counter: ' + state.pc + ', max expected: ' + opcodes.length);
//	if (state.opcount > 500_000)
//	    throw new Error('Too many instructions');
//	state.opcount++;
//	const opcode = opcodes[++state.pc];
//	const handler = ScriptRunner.HANDLERS[opcode];
//	if (!handler)
//	    throw new Error(`Unhandled command ${ScriptOpcodeNameMap.get(opcode) ?? opcode}`);
//
// TS's pc is the instruction last executed and is advanced before the fetch;
// s.PC is the instruction about to execute, one more. So the first two are
// thrown with state.pc = s.PC-1 — the previous instruction, whose name the
// catch then puts in front ("branch Too many instructions") unless that pc
// is itself outside the script — and the third with state.pc = s.PC. A
// script that runs off its end fetches `undefined`, which has no handler:
// "Unhandled command undefined", with no opcode in front because pc is then
// the script's length.
//
// Branch convention: handlers that modify PC set s.PC to (target - 1) so that
// the post-handler s.PC++ lands on the correct instruction. This mirrors the TS
// ScriptRunner convention where handlers leave pc pointing one before the next
// instruction and the loop's ++pc advances to it.
func Execute(s *ScriptState) error {
	for s.Execution == Running {
		n := len(s.Script.Opcodes)
		if s.PC > n || s.PC < 0 {
			s.PC--
			return s.abort(fmt.Errorf("Invalid program counter: %d, max expected: %d", s.PC, n))
		}
		// `opcount > 500_000` is tested before the `opcount++`, so 500_001
		// opcodes run before the abort.
		if s.OpCount > OpCountLimit {
			s.PC--
			return s.abort(errors.New("Too many instructions"))
		}
		s.OpCount++

		if s.PC == n {
			return s.abort(errors.New("Unhandled command undefined"))
		}
		op := s.Script.Opcodes[s.PC]
		h, ok := handlers[op]
		if !ok {
			if name, named := opcodeName(op); named {
				return s.abort(errors.New("Unhandled command " + name))
			}
			return s.abort(fmt.Errorf("Unhandled command %d", op))
		}

		if err := h(s); err != nil {
			return s.abort(err)
		}

		s.PC++
	}
	return nil
}

// abort ends the script and returns err the way the catch of TS
// ScriptRunner.execute rewrites err.message (ScriptRunner.ts:172-186
// @e1dea19f):
//
//	if (state.pc >= 0 && state.pc < state.script.opcodes.length) {
//	    const opcode = state.script.opcodes[state.pc];
//	    let secondary = state.intOperand;
//	    if (opcode === POP_VARP || opcode === POP_VARN || opcode === PUSH_VARP || opcode === PUSH_VARN) {
//	        secondary = (state.intOperand >> 16) & 0x1;
//	    } else if (opcode <= ScriptOpcode.POP_ARRAY_INT) {
//	        secondary = 0;
//	    }
//	    err.message = ScriptOpcodeNameMap.get(opcode)?.toLowerCase() + ' ' + err.message;
//	    if (secondary) {
//	        err.message = '.' + err.message;
//	    }
//	}
//
// An opcode the name map does not have is `undefined + ' '`: "undefined ".
// For any command above POP_ARRAY_INT the whole int operand is the
// "secondary" flag, so any non-zero operand gets the '.'.
func (s *ScriptState) abort(err error) error {
	s.Execution = Aborted
	if s.PC < 0 || s.PC >= len(s.Script.Opcodes) {
		return err
	}
	op := s.Script.Opcodes[s.PC]
	name := "undefined"
	if n, ok := opcodeName(op); ok {
		name = strings.ToLower(n)
	}

	// IntOperands may be shorter than Opcodes in test fixtures that omit
	// the operand for a single-byte opcode; a missing one reads as 0.
	var operand int32
	if s.PC < len(s.Script.IntOperands) {
		operand = s.Script.IntOperands[s.PC]
	}
	secondary := operand != 0
	switch {
	case op == OpPushVarp || op == OpPopVarp || op == OpPushVarn || op == OpPopVarn:
		secondary = (operand>>16)&0x1 != 0
	case op <= OpPopArrayInt:
		secondary = false
	}
	prefix := name + " "
	if secondary {
		prefix = "." + prefix
	}
	return fmt.Errorf("%s%w", prefix, err)
}

// opcodeName is TS `ScriptOpcodeNameMap.get(opcode)`: the name the compiler
// knows the command by, and whether there is one.
func opcodeName(op Opcode) (string, bool) {
	name := op.String()
	return name, !strings.HasPrefix(name, "opcode_")
}

// Backtrace returns the lines of the stack backtrace a script error is
// reported with: the header "stack backtrace:", then
// "    N: <name> - <fileName>:<line>" — 1 is the script that was running
// (state.Script at state.PC), 2..N the scripts it came through, most recent
// first. Mirrors TS ScriptRunner.ts:194-201 (to the player) and :219-226 (to
// the console), which are the same text:
//
//	`    1: ${state.script.name} - ${state.script.fileName}:${state.script.lineNumber(state.pc)}`
//	let trace = 1;
//	for (let i = state.debugFp - 1; i >= 0; i--) {
//	    const frame = state.debugFrames[i];
//	    `    ${++trace}: ${frame.script.name} - ${frame.script.fileName}:${frame.script.lineNumber(frame.pc)}`
//	}
//
// The frames are the DEBUG frames, not the call stack: a gosub's caller and
// also every script left with a jump (`@label`), which the call stack
// forgets. goscape listed the call stack, so an error behind a jump — in a
// dialogue, most of them — came with a backtrace of one line where the
// reference lists the way there.
//
// It lists at most maxDebugFrames of them (DEVIATION BACKTRACE-CAP).
//
// Safe on a partially-initialised state — a nil/empty Script.PCs gives
// ":undefined" entries, as the reference's lineNumber does on an empty table.
func Backtrace(s *ScriptState) []string {
	if s == nil || s.Script == nil {
		return nil
	}
	out := []string{"stack backtrace:"}
	out = append(out, fmt.Sprintf("    1: %s - %s:%s",
		s.Script.Name, s.Script.FileName, lineText(s.Script, s.PC)))
	trace := 1
	for i := len(s.debugFrames) - 1; i >= max(0, len(s.debugFrames)-maxDebugFrames); i-- {
		f := s.debugFrames[i]
		if f.Script == nil {
			continue
		}
		trace++
		out = append(out, fmt.Sprintf("    %d: %s - %s:%s",
			trace, f.Script.Name, f.Script.FileName, lineText(f.Script, f.PC)))
	}
	return out
}

// lineText is `${script.lineNumber(pc)}` (ScriptRunner.ts:195,200 and
// :220,225 @e1dea19f): the line, or "undefined" where the script's line
// table has none for pc.
func lineText(f *ScriptFile, pc int) string {
	if line, ok := f.LineNumberOK(pc); ok {
		return strconv.Itoa(line)
	}
	return "undefined"
}
