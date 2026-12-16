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
		// ScriptState.ts:109,116 @3c16994c). Left at Go's zero, a
		// SPLIT_GETANIM before any SPLIT_INIT answered mesanim 0's
		// length instead of -1.
		SplitMesanim: -1,
		DbRow:        -1,

		IntStack:    b.intStack,
		StringStack: b.stringStack,

		IntLocals:    make([]int, max(int(script.IntLocalCount), len(intArgs))),
		StringLocals: make([]string, max(int(script.StringLocalCount), len(stringArgs))),

		Frames:      b.frames,
		DebugFrames: b.debugFrames[:0],

		Self: self,
		buf:  b,
	}

	copy(s.IntLocals, intArgs)
	copy(s.StringLocals, stringArgs)

	if self != nil {
		s.OwnerPlayer = self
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
// fault, with Execution set to Aborted. The error's text is the `err.message`
// the catch of TS ScriptRunner.execute ends up with (ScriptRunner.ts:136-185
// @3c16994c) — what follows "script error: " on a player's screen and in the
// log — and s.PC is then the reference's `state.pc`, the index its backtrace
// takes the line number of.
//
// Branch convention: handlers that modify PC set s.PC to (target - 1) so that
// the post-handler s.PC++ lands on the correct instruction. This mirrors the TS
// ScriptRunner convention where handlers leave pc pointing one before the next
// instruction and the loop's ++pc advances to it. Between two instructions
// TS's pc is therefore the LAST instruction executed, where s.PC is the next
// one to run: s.PC == state.pc + 1.
func Execute(s *ScriptState) error {
	for s.Execution == Running {
		n := len(s.Script.Opcodes)
		// `if (state.pc >= opcodes.length || state.pc < -1) throw new
		// Error('Invalid program counter: ' + state.pc + ', max expected: ' +
		// opcodes.length)` (ScriptRunner.ts:138-140), tested before the
		// instruction limit.
		if s.PC > n || s.PC < 0 {
			s.PC--
			return s.abort(fmt.Errorf("Invalid program counter: %d, max expected: %d", s.PC, n))
		}
		// TS (ScriptRunner.ts:142-144) checks `opcount > 500_000` before the
		// post-check `opcount++`, so it executes 500_001 opcodes before
		// aborting. `>=` here would abort one opcode early.
		if s.OpCount > OpCountLimit {
			s.PC--
			return s.abort(errors.New("Too many instructions"))
		}
		s.OpCount++

		// `const opcode = opcodes[++state.pc]`: a script that runs off its
		// end reads undefined, which has no handler (ScriptRunner.ts:148-152).
		if s.PC == n {
			return s.abort(errors.New("Unknown opcode undefined"))
		}
		op := s.Script.Opcodes[s.PC]
		h, ok := handlers[op]
		if !ok {
			return s.abort(fmt.Errorf("Unknown opcode %d", uint16(op)))
		}

		if err := h(s); err != nil {
			return s.abort(err)
		}

		s.PC++
	}
	return nil
}

// abort is the head of the catch of TS ScriptRunner.execute
// (ScriptRunner.ts:169-185 @3c16994c): the script is aborted and the message
// gets the name of the instruction at pc in front —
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
// — whatever threw: a handler (pc is its instruction), the instruction limit
// (pc is the last instruction that ran), an opcode without a handler. An
// opcode that has no name either is "undefined". `secondary` is the whole
// int operand for every opcode above POP_ARRAY_INT, so any instruction with
// a non-zero operand is printed with the dot.
//
// The returned error has that text and unwraps to cause.
func (s *ScriptState) abort(cause error) error {
	s.Execution = Aborted
	msg := cause.Error()
	if s.PC >= 0 && s.PC < len(s.Script.Opcodes) {
		op := s.Script.Opcodes[s.PC]
		name := "undefined"
		if _, named := opcodeNames[op]; named {
			name = strings.ToLower(op.String())
		}
		// IntOperands may be shorter than Opcodes in a hand-built script.
		var operand int32
		if s.PC < len(s.Script.IntOperands) {
			operand = s.Script.IntOperands[s.PC]
		}
		secondary := operand
		switch {
		case op == OpPopVarp || op == OpPopVarn || op == OpPushVarp || op == OpPushVarn:
			secondary = (operand >> 16) & 0x1
		case op <= OpPopArrayInt:
			secondary = 0
		}
		msg = name + " " + msg
		if secondary != 0 {
			msg = "." + msg
		}
	}
	return &refError{msg: msg, class: cause}
}

// opcodeNames is the set of opcodes ScriptOpcodeNameMap has a name for
// (ScriptOpcode.ts:879-881): the reverse of ScriptOpcodeMap.
var opcodeNames = func() map[Opcode]struct{} {
	m := make(map[Opcode]struct{}, len(ScriptOpcodeMap))
	for _, op := range ScriptOpcodeMap {
		m[op] = struct{}{}
	}
	return m
}()

// Backtrace returns the lines a script-error report prints after the error
// and the file (ScriptRunner.ts:192-199, 220-226 @3c16994c): the literal
// header "stack backtrace:", then "    1: <name> - <fileName>:<line>" for the
// script that was running (state.script at state.pc), then one line per
// debug frame from the most recent down to index 1:
//
//	let trace = 1;
//	for (let i = state.debugFp - 1; i > 0; i--) {
//	    const frame = state.debugFrames[i];
//	    ... `    ${++trace}: ${frame.script.name} - ${frame.script.fileName}:${frame.script.lineNumber(frame.pc)}`
//	}
//
// Debug frame 0 — the first gosub or jump the state ever made — is never
// printed (the loop was `i >= 0` at rev-225). The debug frames are not the
// gosub frames: a JUMP empties the gosub stack and still leaves a debug
// frame, so a backtrace shows the scripts that were jumped away from
// (ScriptState.DebugFrames).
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
	for i := s.DebugFP - 1; i > max(0, s.DebugFP-1-maxDebugFrames); i-- {
		f := s.DebugFrames[i]
		trace++
		out = append(out, fmt.Sprintf("    %d: %s - %s:%s",
			trace, f.Script.Name, f.Script.FileName, lineText(f.Script, f.PC)))
	}
	return out
}

// lineText is `${script.lineNumber(pc)}` (ScriptRunner.ts:193,198): the
// line, or "undefined" where the script's line table has none for pc.
func lineText(f *ScriptFile, pc int) string {
	if line, ok := f.LineNumberOK(pc); ok {
		return strconv.Itoa(line)
	}
	return "undefined"
}
