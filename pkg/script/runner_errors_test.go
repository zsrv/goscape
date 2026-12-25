package script

import (
	_ "embed"
	"encoding/json"
	"path"
	"slices"
	"strings"
	"testing"
)

//go:embed testdata/ts225_runner_errors.txt
var runnerErrorVectors string

// runnerErrorCase is one line of testdata/ts225_runner_errors.txt (the
// header of testdata/ts225gen/runner.mts describes the fields).
type runnerErrorCase struct {
	Name    string `json:"name"`
	Self    string `json:"self"`
	Scripts []struct {
		ID    uint32  `json:"id"`
		Name  string  `json:"name"`
		Path  string  `json:"path"`
		PCs   []int32 `json:"pcs"`
		Lines []int32 `json:"lines"`
		Ops   [][]any `json:"ops"`
	} `json:"scripts"`
	Exec    string   `json:"exec"`
	PC      int      `json:"pc"`
	Sent    []string `json:"sent"`
	Wrapped []string `json:"wrapped"`
	Quiet   []string `json:"quiet"`
	Log     string   `json:"log"`
}

// TestExecute_ReferenceErrorReports runs, through Execute, the scripts that
// testdata/ts225gen/runner.mts ran through ScriptRunner.execute of Engine-TS
// fba2f4a3, and compares everything the reference's catch block produces:
//
//   - the message — the thrown text with the opcode at state.pc in front,
//     "undefined" for an opcode without a name, a '.' for a secondary operand;
//     no prefix at all when state.pc is outside the script, which is where a
//     backward branch leaves it ("Too many instructions" of a loop that ends
//     in a BRANCH) and where a bad jump puts it ("Invalid program counter");
//   - state.pc, which the backtrace's first line is read from;
//   - the lines (ErrorLines) printed, and sent to the player the script was
//     started on — the backtrace walks the DEBUG frames, which a JUMP adds to
//     and only a RETURN to a caller takes from. Who the report names is the
//     world's part: TestScriptError_ReferenceReport.
//
// It replaces TestBacktrace and TestBacktrace_IncludesFrameZero, which built
// call frames by hand and expected one backtrace line per call frame.
func TestExecute_ReferenceErrorReports(t *testing.T) {
	n := 0
	for line := range strings.SplitSeq(strings.TrimSpace(runnerErrorVectors), "\n") {
		var c runnerErrorCase
		if err := json.Unmarshal([]byte(line), &c); err != nil {
			t.Fatalf("bad case: %v", err)
		}
		n++
		t.Run(c.Name, func(t *testing.T) {
			provider := &Provider{scripts: make([]*ScriptFile, 900010)}
			var files []*ScriptFile
			for _, sc := range c.Scripts {
				f := &ScriptFile{Name: sc.Name, FileName: path.Base(sc.Path)}
				for i := range sc.PCs {
					f.PCs = append(f.PCs, uint32(sc.PCs[i]))
					f.Lines = append(f.Lines, uint32(sc.Lines[i]))
				}
				for _, o := range sc.Ops {
					var op Opcode
					switch v := o[0].(type) {
					case string:
						known, ok := ScriptOpcodeMap[v]
						if !ok {
							t.Fatalf("no opcode %s", v)
						}
						op = known
					case float64:
						op = Opcode(v)
					}
					f.Opcodes = append(f.Opcodes, op)
					f.IntOperands = append(f.IntOperands, int32(o[1].(float64)))
					str := ""
					if len(o) > 2 {
						str = o[2].(string)
					}
					f.StringOperands = append(f.StringOperands, str)
				}
				provider.scripts[sc.ID] = f
				files = append(files, f)
			}
			var self ActivePlayer
			if c.Self == "player" {
				self = &mockPlayer{uidValue: 1, hash64Value: 1}
			}
			s := Init(files[0], self, false, nil, nil)
			s.Provider = provider
			s.Configs = &mockConfigs{}
			s.World = newMockWorld()
			if c.Self == "npc" {
				s.ActiveNpc = &mockActiveNpc{}
				s.Pointers |= PtrActiveNpc
			}

			err := Execute(s)
			if err == nil {
				t.Fatalf("no error; the reference: %q", c.Log)
			}
			if c.Exec != "ABORTED" || s.Execution != Aborted {
				t.Errorf("execution %v, want %s", s.Execution, c.Exec)
			}
			// goscape's PC after a throw is the reference's state.pc
			if s.PC != c.PC {
				t.Errorf("pc %d, want %d", s.PC, c.PC)
			}
			got := ErrorLines(s, err)
			want := strings.Split(c.Log[strings.Index(c.Log, "script error: "):], "\n")
			if !slices.Equal(got, want) {
				t.Errorf("printed:\n got  %q\n want %q", got, want)
			}
			if c.Self == "player" {
				if !slices.Equal(got, c.Sent) {
					t.Errorf("lines sent to the player:\n got  %q\n want %q", got, c.Sent)
				}
			} else if len(c.Sent) != 0 {
				t.Errorf("the reference told a %s: %q", c.Self, c.Sent)
			}
		})
	}
	if n != 30 {
		t.Errorf("%d cases, want 30", n)
	}
}

// TestBacktrace_Cap pins DEVIATION BACKTRACE-CAP: a label that jumps to itself
// until the instruction limit. The reference lists every jump (500,005 lines
// with the three around them, RUN); goscape the newest maxDebugFrames.
func TestBacktrace_Cap(t *testing.T) {
	a := &ScriptFile{
		Name: "[label,a]", FileName: "a.rs2", PCs: []uint32{0}, Lines: []uint32{3},
		Opcodes: []Opcode{OpJumpWithParams, OpReturn}, IntOperands: []int32{1, 0}, StringOperands: []string{"", ""},
	}
	s := Init(a, nil, false, nil, nil)
	s.Provider = NewProvider()
	s.Provider.RegisterAt(1, a)
	err := Execute(s)
	if err == nil || err.Error() != "Too many instructions" {
		t.Fatalf("got %v", err)
	}
	if n := len(s.DebugFrames); n > 2*maxDebugFrames {
		t.Errorf("%d debug frames kept", n)
	}
	got := ErrorLines(s, err)
	if len(got) != 2+maxDebugFrames {
		t.Fatalf("%d lines, want %d", len(got), 2+maxDebugFrames)
	}
	if last, want := got[len(got)-1], "    1001: [label,a] - a.rs2:3"; last != want {
		t.Errorf("last line %q, want %q", last, want)
	}
}
