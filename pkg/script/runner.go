package script

import (
	"fmt"
	"slices"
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
		// ScriptState.ts:109,116 @1d25566c). Left at Go's zero, a
		// SPLIT_GETANIM before any SPLIT_INIT answered mesanim 0's
		// length instead of -1.
		SplitMesanim: -1,
		DbRow:        -1,

		IntStack:    b.intStack,
		StringStack: b.stringStack,

		IntLocals:    make([]int, max(int(script.IntLocalCount), len(intArgs))),
		StringLocals: make([]string, max(int(script.StringLocalCount), len(stringArgs))),

		Frames: b.frames,

		Self: self,
		buf:  b,
	}

	copy(s.IntLocals, intArgs)
	copy(s.StringLocals, stringArgs)

	if self != nil {
		s.OwnerPlayer = self
		s.Pointers |= PtrActivePlayer
		if protect {
			s.GrantProtected(false)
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
// The error's text is the `err.message` ScriptRunner.execute ends up with in
// its catch block (ScriptRunner.ts:170-186 @1d25566c) — what the reference
// sends the player after "script error: " and prints to its log: the thrown
// message with the name of the opcode at state.pc in lower case and a space
// in front, and a '.' in front of that for a secondary operand. s.PC is left
// where the reference's state.pc is when it catches, so Backtrace reads the
// same line.
//
// Branch convention: handlers that modify PC set s.PC to (target - 1) so that
// the post-handler s.PC++ lands on the correct instruction. This mirrors the TS
// ScriptRunner convention where handlers leave pc pointing one before the next
// instruction and the loop's ++pc advances to it.
func Execute(s *ScriptState) error {
	for s.Execution == Running {
		// goscape's PC is the instruction about to run; the reference's
		// state.pc is the one that ran last (it starts at -1 and is
		// incremented as the opcode is fetched), so state.pc == s.PC-1 here.
		//
		//	if (state.pc >= opcodes.length || state.pc < -1)
		//	    throw new Error('Invalid program counter: ' + state.pc + ', max expected: ' + opcodes.length);
		//	if (state.opcount > 500_000) throw new Error('Too many instructions');
		//	state.opcount++;
		//	const opcode = opcodes[++state.pc];
		//	const handler = ScriptRunner.HANDLERS[opcode];
		//	if (!handler) throw new Error(`Unhandled command ${ScriptOpcodeNameMap.get(opcode) ?? opcode}`);
		//
		// (ScriptRunner.ts:137-154 @1d25566c), in that order.
		n := len(s.Script.Opcodes)
		if s.PC > n || s.PC < 0 {
			s.PC--
			return s.caught(throwf("Invalid program counter: %d, max expected: %d", s.PC, n))
		}
		// `opcount > 500_000` is tested before the post-check `opcount++`,
		// so 500_001 opcodes run before the abort. The message is prefixed
		// with the name of the last instruction that DID run.
		if s.OpCount > OpCountLimit {
			s.PC--
			return s.caught(throwf("Too many instructions"))
		}
		s.OpCount++

		if s.PC == n {
			// one past the end: `opcodes[++state.pc]` is undefined, no
			// handler is, and the message prints it
			return s.caught(throwf("Unhandled command undefined"))
		}
		op := s.Script.Opcodes[s.PC]
		h, ok := handlers[op]
		if !ok {
			return s.caught(throwf("Unhandled command %s", opcodeNameOrNumber(op)))
		}

		if err := h(s); err != nil {
			return s.caught(err)
		}

		s.PC++
	}
	return nil
}

// caught is the catch block of ScriptRunner.execute as far as the message
// goes (ScriptRunner.ts:170-186 @1d25566c): the script is aborted and the
// error gets the opcode at s.PC in front.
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
//	    if (secondary) err.message = '.' + err.message;
//	}
//
// The prefix is unconditional: a handler's error never names its opcode
// itself. An error that is not a RefError — a condition only goscape raises —
// is framed the same way.
func (s *ScriptState) caught(err error) error {
	s.Execution = Aborted
	return fmt.Errorf("%s%w", scriptOpcodePrefix(s), err)
}

// opcodeNameOrNumber returns the uppercase mnemonic for op when it is a
// known opcode, else the bare decimal number. Mirrors the TS fallback in
// ScriptRunner.ts @2e3bcf43:
//
//	`Unhandled command ${ScriptOpcodeNameMap.get(opcode) ?? opcode}`
//
// Opcode.String()'s "opcode_<n>" synthetic form is the Go map-miss marker;
// TS prints the raw number there.
func opcodeNameOrNumber(op Opcode) string {
	if name, known := opcodeName(op); known {
		return name
	}
	return strconv.Itoa(int(op))
}

// opcodeName is ScriptOpcodeNameMap.get(op): the mnemonic, and whether the
// map has one.
func opcodeName(op Opcode) (string, bool) {
	name := op.String()
	if strings.HasPrefix(name, "opcode_") {
		return "", false
	}
	return name, true
}

// scriptOpcodePrefix returns the lowercased opcode mnemonic at the current
// PC followed by a single space, preceded by '.' for a secondary operand;
// the empty string when the PC is outside the script (see caught).
//
// The secondary-flag derivation maps 1:1 to the TS switch:
//   - PUSH_VARP / POP_VARP / PUSH_VARN / POP_VARN: secondary = (op>>16)&1
//   - opcode <= POP_ARRAY_INT: secondary forced to 0
//   - any higher opcode: secondary = state.intOperand (any non-zero operand
//     trips the '.' prefix).
//
// An opcode the name map does not have prints as "undefined":
// `ScriptOpcodeNameMap.get(opcode)?.toLowerCase() + ' '`.
func scriptOpcodePrefix(s *ScriptState) string {
	if s.PC < 0 || s.PC >= len(s.Script.Opcodes) {
		return ""
	}
	op := s.Script.Opcodes[s.PC]
	name := "undefined"
	if n, known := opcodeName(op); known {
		name = strings.ToLower(n)
	}

	// IntOperands may be shorter than Opcodes in test fixtures that omit
	// the operand for a single-byte opcode; default to 0 so the secondary
	// derivation degrades gracefully.
	var operand int32
	if s.PC < len(s.Script.IntOperands) {
		operand = s.Script.IntOperands[s.PC]
	}
	var secondary int
	switch op {
	case OpPushVarp, OpPopVarp, OpPushVarn, OpPopVarn:
		secondary = int((operand >> 16) & 0x1)
	default:
		if op <= OpPopArrayInt {
			secondary = 0
		} else {
			secondary = int(operand)
		}
	}

	if secondary != 0 {
		return "." + name + " "
	}
	return name + " "
}

// ErrorLines is the report of a script the engine could not finish, as the
// catch block of ScriptRunner.execute makes it (ScriptRunner.ts:184-188
// @fba2f4a3):
//
//	const lines = [`script error: ${err.message}`, `    1: ${state.script.name} - ${state.script.fileName}:${state.script.lineNumber(state.pc)}`];
//	for (let i = state.debugFp - 1; i >= 0; i--) {
//	    const frame = state.debugFrames[i];
//	    lines.push(`    ${lines.length}: ${frame.script.name} - ${frame.script.fileName}:${frame.script.lineNumber(frame.pc)}`);
//	}
//
// err is the error Execute returned: its text is the reference's
// err.message, opcode prefix included. Frame 1 is the script that was running,
// frames 2..N the debug frames from the most recent down to the oldest. The
// debug frames are not the call stack: a JUMP leaves one behind although
// nothing returns to it (see ScriptState.DebugFrames). At most maxDebugFrames
// of them are listed (DEVIATION BACKTRACE-CAP).
//
// Safe on a partially-initialised state — a nil/empty Script.PCs gives
// ":undefined" entries, as the reference's lineNumber does on an empty table.
func ErrorLines(s *ScriptState, err error) []string {
	out := []string{"script error: " + err.Error()}
	if s == nil || s.Script == nil {
		return out
	}
	frame := func(f *ScriptFile, pc int) {
		out = append(out, fmt.Sprintf("    %d: %s - %s:%s", len(out), f.Name, f.FileName, lineText(f, pc)))
	}
	frame(s.Script, s.PC)
	frames := s.DebugFrames[max(0, len(s.DebugFrames)-maxDebugFrames):] // DEVIATION BACKTRACE-CAP
	for _, f := range slices.Backward(frames) {
		if f.Script != nil {
			frame(f.Script, f.PC)
		}
	}
	return out
}

// lineText is `${script.lineNumber(pc)}` (ScriptRunner.ts:184-187
// @fba2f4a3): the line, or "undefined" where the script's line
// table has none for pc.
func lineText(f *ScriptFile, pc int) string {
	if line, ok := f.LineNumberOK(pc); ok {
		return strconv.Itoa(line)
	}
	return "undefined"
}
