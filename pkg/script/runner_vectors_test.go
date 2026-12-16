package script

import (
	_ "embed"
	"encoding/json"
	"strconv"
	"strings"
	"testing"

	"github.com/zsrv/goscape/pkg/objtype"
)

//go:embed testdata/ts225_runner_vectors.txt
var runnerVectors string

// runnerCase is one case of testdata/ts225_runner_vectors.txt: a few small
// scripts, the first of which Engine-TS ran with ScriptRunner.execute, and
// what happened (the file's header explains the fields).
type runnerCase struct {
	Name    string
	Self    string `json:"self"`
	Setup   string `json:"setup"`
	Scripts []struct {
		ID    int               `json:"id"`
		Name  string            `json:"name"`
		File  string            `json:"file"`
		Ops   []json.RawMessage `json:"ops"`
		PCs   []uint32          `json:"pcs"`
		Lines []uint32          `json:"lines"`
		Ints  int               `json:"ints"`
		Strs  int               `json:"strs"`
		IL    *int              `json:"il"`
		SL    *int              `json:"sl"`
	} `json:"scripts"`
	Varp *struct {
		ID      int    `json:"id"`
		Name    string `json:"name"`
		Protect bool   `json:"protect"`
	} `json:"varp"`

	Want struct {
		Exec    string   `json:"exec"`
		Script  int      `json:"script"`
		PC      int      `json:"pc"`
		OpCount int      `json:"opcount"`
		Wrapped []string `json:"wrapped"`
		Sent    []string `json:"sent"`
		Console []string `json:"console"`
		At      string   `json:"at"`
	}
}

// parseRunnerVectors parses the runner vectors: the cases, the opcode names
// of the reference's ScriptOpcodeNameMap, and the opcodes its handler table
// has a handler for.
func parseRunnerVectors(t *testing.T) (cases []*runnerCase, names map[int]string, handled map[int]bool) {
	t.Helper()
	names = map[int]string{}
	handled = map[int]bool{}
	for i, line := range strings.Split(runnerVectors, "\n") {
		if rest, ok := strings.CutPrefix(line, "#name "); ok {
			num, name, _ := strings.Cut(rest, " ")
			n, err := strconv.Atoi(num)
			if err != nil {
				t.Fatalf("line %d: %v", i+1, err)
			}
			names[n] = name
			continue
		}
		if rest, ok := strings.CutPrefix(line, "#handlers "); ok {
			for num := range strings.FieldsSeq(rest) {
				n, err := strconv.Atoi(num)
				if err != nil {
					t.Fatalf("line %d: %v", i+1, err)
				}
				handled[n] = true
			}
			continue
		}
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		f := strings.Split(line, "\t")
		if len(f) != 3 {
			t.Fatalf("line %d: %d fields", i+1, len(f))
		}
		c := &runnerCase{Name: f[0]}
		if err := json.Unmarshal([]byte(f[1]), c); err != nil {
			t.Fatalf("line %d: %v", i+1, err)
		}
		if err := json.Unmarshal([]byte(f[2]), &c.Want); err != nil {
			t.Fatalf("line %d: %v", i+1, err)
		}
		cases = append(cases, c)
	}
	return cases, names, handled
}

// build makes the case's scripts and a state on the first, with the case's
// set-up bound.
func (c *runnerCase) build(t *testing.T) (*ScriptState, map[*ScriptFile]int) {
	t.Helper()
	provider := NewProvider()
	ids := map[*ScriptFile]int{}
	var files []*ScriptFile
	for _, d := range c.Scripts {
		f := &ScriptFile{
			Name: d.Name, FileName: d.File, PCs: d.PCs, Lines: d.Lines,
			IntArgCount: uint16(d.Ints), StringArgCount: uint16(d.Strs),
			IntLocalCount: uint16(d.Ints), StringLocalCount: uint16(d.Strs),
		}
		if d.IL != nil {
			f.IntLocalCount = uint16(*d.IL)
		}
		if d.SL != nil {
			f.StringLocalCount = uint16(*d.SL)
		}
		for _, raw := range d.Ops {
			var op []any
			if err := json.Unmarshal(raw, &op); err != nil {
				t.Fatal(err)
			}
			name := op[0].(string)
			var code Opcode
			if num, ok := strings.CutPrefix(name, "#"); ok {
				n, err := strconv.Atoi(num)
				if err != nil {
					t.Fatal(err)
				}
				code = Opcode(n)
			} else if code, ok = ScriptOpcodeMap[name]; !ok {
				t.Fatalf("%s: no opcode %s", c.Name, name)
			}
			var operand int32
			if len(op) > 1 && op[1] != nil {
				operand = int32(op[1].(float64))
			}
			text := ""
			if len(op) > 2 && op[2] != nil {
				text = op[2].(string)
			}
			f.Opcodes = append(f.Opcodes, code)
			f.IntOperands = append(f.IntOperands, operand)
			f.StringOperands = append(f.StringOperands, text)
		}
		f.InstructionCount = uint32(len(f.Opcodes))
		provider.RegisterAt(uint32(d.ID), f)
		ids[f] = d.ID
		files = append(files, f)
	}
	s := Init(files[0], nil, false, nil, nil)
	s.Provider = provider
	mc := &mockConfigs{varps: map[int]*objtype.VarPlayerType{}, varss: map[int]*objtype.VarSharedType{}}
	if c.Varp != nil {
		v := objtype.NewVarPlayerType(c.Varp.ID)
		v.Protect, v.DebugName = c.Varp.Protect, c.Varp.Name
		mc.varps[c.Varp.ID] = v
	}
	s.Configs = &runnerConfigs{mc}
	w := newMockWorld()
	w.tick = 100
	s.World = w
	for _, b := range c.Setup {
		switch b {
		case 'p':
			s.Self = &mockPlayer{uidValue: 1, hash64Value: 1}
			s.Pointers |= PtrActivePlayer
		case 'P':
			s.Pointers |= PtrProtectedActivePlayer
		case 'q':
			s.Self2 = &mockPlayer{uidValue: 2, hash64Value: 2}
			s.Pointers |= PtrActivePlayer2
		case 'Q':
			s.Pointers |= PtrProtectedActivePlayer2
		case 'n':
			s.ActiveNpc = &mockActiveNpc{}
			s.Pointers |= PtrActiveNpc
		}
	}
	return s, ids
}

// runnerConfigs is mockConfigs with the varp's debug name.
type runnerConfigs struct{ *mockConfigs }

func (c *runnerConfigs) VarpName(id int) (string, bool) {
	if v := c.varps[id]; v != nil {
		return v.DebugName, true
	}
	return "", false
}

// TestExecute_ReferenceVectors replays testdata/ts225_runner_vectors.txt:
// ScriptRunner.execute of Engine-TS at the pin, RUN under bun on small
// scripts that fail in every way the interpreter loop and its catch know —
// a program counter outside the script, the instruction limit, a command
// without a handler, running off the end, and a handler's own throw with a
// plain, a secondary and a core opcode — and that reach the failure through
// procs, labels and returns.
//
// For each case goscape must stop in the same execution state, in the same
// script at the same pc after the same number of instructions; the error's
// text must be the reference's `err.message` ("script error: " + it is the
// first line of the report); and Backtrace must list the reference's lines.
// The reference prints the same report to the console and, wrapped at the
// chat box's width, to the player; modules/world replays that part.
func TestExecute_ReferenceVectors(t *testing.T) {
	cases, _, _ := parseRunnerVectors(t)
	if len(cases) != 43 {
		t.Errorf("%d cases, want 43", len(cases))
	}
	for _, c := range cases {
		t.Run(c.Name, func(t *testing.T) {
			s, ids := c.build(t)
			err := Execute(s)

			if got := vecExecNames[s.Execution]; got != c.Want.Exec {
				t.Errorf("execution = %s, want %s", got, c.Want.Exec)
			}
			if got := ids[s.Script]; got != c.Want.Script {
				t.Errorf("stopped in script %d, want %d", got, c.Want.Script)
			}
			if c.Want.Exec != "ABORTED" {
				if err != nil {
					t.Errorf("err = %v, want none", err)
				}
				return
			}
			if s.PC != c.Want.PC {
				t.Errorf("pc = %d, want %d", s.PC, c.Want.PC)
			}
			if s.OpCount != c.Want.OpCount {
				t.Errorf("opcount = %d, want %d", s.OpCount, c.Want.OpCount)
			}
			if err == nil {
				t.Fatal("no error")
			}
			// console: [printError ...,] "script error: <message>", "file: <file>", "", "stack backtrace:", "    1: ...", ...
			console := c.Want.Console
			if len(console) > 0 && strings.HasPrefix(console[0], "printError ") {
				console = console[1:]
			}
			got := append([]string{"script error: " + err.Error(), "file: " + s.Script.FileName, ""}, Backtrace(s)...)
			if strings.Join(got, "\n") != strings.Join(console, "\n") {
				t.Errorf("report (thrown at %s):\n got  %q\n want %q", c.Want.At, got, console)
			}
		})
	}
}

// TestOpcodeNames_Reference: the name the catch of ScriptRunner.execute puts
// in front of a message is ScriptOpcodeNameMap's, in lower case. Every name
// of that map — RUN: the "#name" lines of the runner vectors — is the name
// goscape has for the opcode, and goscape names no opcode the map does not.
func TestOpcodeNames_Reference(t *testing.T) {
	_, names, _ := parseRunnerVectors(t)
	if len(names) < 390 {
		t.Fatalf("%d names", len(names))
	}
	for n, want := range names {
		if got, ok := opcodeName(Opcode(n)); !ok || got != want {
			t.Errorf("opcode %d: goscape's name is %q (named: %v), the reference's %q", n, got, ok, want)
		}
	}
	for n := range 1 << 16 {
		if got, ok := opcodeName(Opcode(n)); ok && names[n] == "" {
			t.Errorf("opcode %d: goscape names it %q, the reference has no name for it", n, got)
		}
	}
}

// TestHandlerTable_Reference: goscape has a handler for exactly the opcodes
// ScriptRunner.HANDLERS has one for at the pin (RUN: the "#handlers" line of
// the runner vectors). An opcode without one is "Unhandled command <NAME>"
// on both sides. goscape used to give five named opcodes the reference does
// not handle — PUSH_VARBIT, POP_VARBIT, LC_OP, OC_IOP, OC_OP — a stub that
// failed with "unimplemented", and to handle an opcode 3014 (a LOC_OP) the
// reference does not have at all.
func TestHandlerTable_Reference(t *testing.T) {
	_, _, handled := parseRunnerVectors(t)
	if len(handled) < 380 {
		t.Fatalf("%d handlers", len(handled))
	}
	for n := range handled {
		if _, ok := handlers[Opcode(n)]; !ok {
			t.Errorf("opcode %d (%s): the reference has a handler, goscape has none", n, Opcode(n))
		}
	}
	for op := range handlers {
		if !handled[int(op)] {
			t.Errorf("opcode %d (%s): goscape has a handler, the reference has none", op, op)
		}
	}
}
