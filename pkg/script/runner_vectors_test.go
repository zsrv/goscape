package script

import (
	_ "embed"
	"encoding/json"
	"path"
	"slices"
	"strings"
	"testing"
)

//go:embed testdata/ts245_runner_vectors.txt
var runnerVectors string

// runnerVector is one case of testdata/ts245_runner_vectors.txt
// (ts245gen/runner.mts): hand-built scripts RUN through the reference's
// ScriptRunner.execute.
type runnerVector struct {
	Name    string `json:"name"`
	Scripts []struct {
		ID    uint32   `json:"id"`
		Name  string   `json:"name"`
		File  string   `json:"file"`
		PCs   []int32  `json:"pcs"`
		Lines []int32  `json:"lines"`
		Ops   [][3]any `json:"ops"` // opcode, int operand, string operand
	} `json:"scripts"`
	PC      int      `json:"pc"`
	OpCount int      `json:"opcount"`
	Self    bool     `json:"self"`
	Exec    string   `json:"exec"`
	PCAfter int      `json:"pcAfter"`
	Console []string `json:"console"`
	Mes     []string `json:"mes"`
}

// TestExecute_ReferenceVectors holds Execute and Backtrace to what the catch
// of the reference's ScriptRunner.execute prints: the runner's own errors
// (an opcode without a handler, a program counter outside the script, the
// instruction limit, a script that runs off its end), the opcode name and
// the dot it puts in front of any message, the file, and the backtrace from
// the debug frames — gosubs, jumps, returns, and line tables with holes.
// The whole report is compared line by line, as text.
func TestExecute_ReferenceVectors(t *testing.T) {
	ran := 0
	for line := range strings.SplitSeq(runnerVectors, "\n") {
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		var v runnerVector
		if err := json.Unmarshal([]byte(line), &v); err != nil {
			t.Fatalf("bad vector: %v", err)
		}
		ran++
		provider := NewProvider()
		var first *ScriptFile
		for _, d := range v.Scripts {
			f := &ScriptFile{Name: d.Name, FileName: path.Base(d.File), LookupKey: 0xFFFFFFFF, InstructionCount: uint32(len(d.Ops))}
			for _, op := range d.Ops {
				f.Opcodes = append(f.Opcodes, Opcode(op[0].(float64)))
				f.IntOperands = append(f.IntOperands, int32(op[1].(float64)))
				f.StringOperands = append(f.StringOperands, op[2].(string))
			}
			for i := range d.PCs {
				f.PCs = append(f.PCs, uint32(d.PCs[i]))
				f.Lines = append(f.Lines, uint32(d.Lines[i]))
			}
			provider.RegisterAt(d.ID, f)
			if first == nil {
				first = f
			}
		}
		var self ActivePlayer
		if v.Self {
			self = &mockPlayer{uidValue: 1, hash64Value: 1}
		}
		s := Init(first, self, false, nil, nil)
		s.Provider = provider
		s.Configs = &mockConfigs{}
		s.World = newMockWorld()
		// the reference's pc is the last instruction executed; PC is the next
		s.PC = v.PC + 1
		s.OpCount = v.OpCount

		var got []string
		err := func() (err error) {
			defer func() {
				if r := recover(); r != nil {
					t.Errorf("%s: PANIC %v", v.Name, r)
				}
			}()
			return Execute(s)
		}()
		exec := map[Execution]string{Aborted: "ABORTED", Finished: "FINISHED", Running: "RUNNING"}[s.Execution]
		if err != nil {
			got = append(got, "script error: "+err.Error(), "file: "+s.Script.FileName, "")
			got = append(got, Backtrace(s)...)
		}
		if exec != v.Exec || !slices.Equal(got, v.Console) {
			t.Errorf("%s:\n   got  %s %q\n   want %s %q", v.Name, exec, got, v.Exec, v.Console)
			continue
		}
		if err != nil && s.PC != v.PCAfter {
			t.Errorf("%s: PC after the abort %d, want the reference's pc %d", v.Name, s.PC, v.PCAfter)
		}
	}
	if ran != 69 {
		t.Errorf("replayed %d cases, want 69", ran)
	}
}
