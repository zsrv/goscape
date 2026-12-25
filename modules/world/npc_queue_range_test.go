package world

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/zsrv/goscape/pkg/objtype"
	"github.com/zsrv/goscape/pkg/script"
)

// TestNpcQueueRange_Reference takes npc_queue and npc_walktrigger at the ends
// of their range to the npc's own turn, as the pin was RUN
// (pkg/script/testdata/ts289gen/aiqueue.mts): which trigger the npc then
// looks a script up for and which script runs. Every [ai_queue1,_] to
// [ai_queue20,_] exists here. Queue id 0 must end in no lookup or an empty
// one — REVIEW (M14, queue-range), see checkQueue in pkg/script.
func TestNpcQueueRange_Reference(t *testing.T) {
	data, err := os.ReadFile("../../pkg/script/testdata/ts289_aiqueue.txt")
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for line := range strings.SplitSeq(strings.TrimSpace(string(data)), "\n") {
		if strings.HasPrefix(line, "#") {
			continue
		}
		f := strings.Split(line, "\t")
		n++
		t.Run(f[0]+" "+f[1], func(t *testing.T) {
			id, err := strconv.Atoi(f[1])
			if err != nil {
				t.Fatal(err)
			}
			s := newTestServer(t)
			s.vars = make([]int32, 1)
			s.worldVars = worldVarsView{s: s}
			s.scriptProvider = script.NewProvider()
			// each [ai_queueN,_] leaves N in a shared var
			for q := range 20 {
				trigger := script.TriggerAiQueue1 + script.ServerTriggerType(q)
				s.scriptProvider.Register(&script.ScriptFile{
					Name: fmt.Sprintf("[ai_queue%d,_]", q+1), LookupKey: uint32(trigger),
					Opcodes:        []script.Opcode{script.OpPushConstantInt, script.OpPopVars, script.OpReturn},
					IntOperands:    []int32{int32(q + 1), 0, 0},
					StringOperands: []string{"", "", ""},
				})
			}
			npc := NewNpc(1, 0, 3200, 3200, 0, &objtype.NpcType{ID: 0, DebugName: "test", Size: 1, Category: -1})
			npc.server = s
			args := []int32{int32(id), 7}
			if f[0] == "NPC_QUEUE" {
				args = append(args, 0)
			}
			sf := &script.ScriptFile{Name: "[proc,q]", LookupKey: 0xffffffff}
			for _, a := range args {
				sf.Opcodes, sf.IntOperands = append(sf.Opcodes, script.OpPushConstantInt), append(sf.IntOperands, a)
			}
			sf.Opcodes, sf.IntOperands = append(sf.Opcodes, script.ScriptOpcodeMap[f[0]], script.OpReturn), append(sf.IntOperands, 0, 0)
			s.runNpcScript(sf, npc, nil, script.TriggerProc, nil, nil)

			if f[0] == "NPC_QUEUE" {
				var stored []string
				for _, r := range npc.queue {
					stored = append(stored, strconv.Itoa(int(r.Trigger)))
				}
				if got := strings.Join(stored, ","); got != f[3] {
					t.Errorf("queued %q, want %q", got, f[3])
				}
				s.processNpcQueue(npc)
				if len(npc.queue) != 0 {
					t.Errorf("%d requests left on the queue", len(npc.queue))
				}
			} else {
				if got := strconv.Itoa(npc.walktrigger); got != f[3] {
					t.Errorf("walktrigger %s, want %s", got, f[3])
				}
				npc.queueWaypoints([]int{3201<<14 | 3200})
				npc.updateMovement(s)
			}
			ran := "none"
			if s.vars[0] != 0 {
				ran = fmt.Sprintf("[ai_queue%d,_]", s.vars[0])
			}
			want := "none" // "-": no lookup at all
			if _, name, ok := strings.Cut(f[4], "="); ok {
				want = name
			}
			if ran != want {
				t.Errorf("ran %s, want %s", ran, want)
			}
		})
	}
	if n != 12 {
		t.Errorf("%d cases, want 12", n)
	}
}
