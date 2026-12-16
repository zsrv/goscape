package world

import (
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/zsrv/goscape/pkg/objtype"
	"github.com/zsrv/goscape/pkg/script"
)

// TestNpcQueueNumber_Reference replays testdata/ts245_npcqueue.txt: npc_queue
// and npc_walktrigger with queue numbers at and past both ends of the
// reference's range, RUN on its own Npc and command handlers
// (tools/serverdiff/ts/lift/npcqueue.ts) — the script's end and its error,
// what the command left on the npc, and which trigger is looked up when the
// npc's queue runs or the npc steps; and which one a hunt with
// find_newmode=queueN runs. REVIEW (M14, queue-range): the range is
// 0 to 19 while the numbers mean 1 to 20 (script.checkQueue).
//
// npc_queue(0) looks up trigger 116, [queue,...]: player queue scripts, which
// are found by id and have no lookup key. The reference finds one for none of
// its npc types (the last column); here such a script is registered and must
// not run.
func TestNpcQueueNumber_Reference(t *testing.T) {
	data, err := os.ReadFile("testdata/ts245_npcqueue.txt")
	if err != nil {
		t.Fatal(err)
	}
	cases := 0
	for line := range strings.Lines(string(data)) {
		line = strings.TrimSuffix(line, "\n")
		if line == "" || line[0] == '#' {
			continue
		}
		cases++
		f := strings.Split(line, " | ")
		var n int
		command, arg, _ := strings.Cut(f[0], "(")
		if arg == "" {
			command, arg, _ = strings.Cut(f[0], "=queue") // find_newmode=queueN
		}
		if _, err := fmt.Sscanf(arg, "%d", &n); err != nil {
			t.Fatalf("bad line %q: %v", line, err)
		}
		t.Run(f[0], func(t *testing.T) {
			s := newTestServer(t)
			s.worldVars = worldVarsView{s: s}
			s.configsView = serverConfigsView{s: s}
			s.currentTick = 100
			s.varnTypes = &objtype.VarnTypeConfigs{Configs: []*objtype.VarNpcType{objtype.NewVarNpcType(0)}}
			npc := NewNpc(1, 0, 3200, 3200, 0, &objtype.NpcType{ID: 0, DebugName: "test_npc", Size: 1, Category: -1})
			npc.server = s
			npc.varns = make([]int32, 1)
			s.npcs[1] = npc

			mk := func(name string, key uint32, operands []int32, ops ...script.Opcode) *script.ScriptFile {
				return &script.ScriptFile{Name: name, LookupKey: key, Opcodes: ops, IntOperands: operands, StringOperands: make([]string, len(ops))}
			}
			// a script for every ai_queue trigger, each leaving its trigger in
			// varn 0; and a player's [queue,...] script, which has no key
			s.scriptProvider = script.NewProvider()
			for tr := script.TriggerAiQueue1; tr <= script.TriggerAiQueue20; tr++ {
				s.scriptProvider.Register(mk(fmt.Sprintf("[ai_queue%d,_]", tr-script.TriggerAiQueue1+1), uint32(tr), []int32{int32(tr), 0, 0}, script.OpPushConstantInt, script.OpPopVarn, script.OpReturn))
			}
			s.scriptProvider.Register(mk("[queue,player]", 0xFFFFFFFF, []int32{1, 0, 0}, script.OpPushConstantInt, script.OpPopVarn, script.OpReturn))

			if command == "find_newmode" { // a hunt that found something
				s.huntTypes = &objtype.HuntTypeConfigs{Configs: []*objtype.HuntType{{Type: objtype.HuntModePlayer, FindNewMode: objtype.NPCModeQueue1 + n - 1}}}
				npc.huntMode, npc.huntTarget = 0, npc
				s.consumeHuntTarget(npc)
				if got, want := fmt.Sprint(npc.varns[0]), strings.Fields(f[3])[0]; got != want {
					t.Errorf("the script that ran is trigger %s's, want %s", got, want)
				}
				return
			}

			sf := mk("[proc,lift]", 0xFFFFFFFF, []int32{int32(n), 7, 0, 0}, script.OpPushConstantInt, script.OpPushConstantInt, script.OpNpcWalkTrigger, script.OpReturn)
			if command == "npc_queue" {
				sf = mk("[proc,lift]", 0xFFFFFFFF, []int32{int32(n), 7, 0, 0, 0}, script.OpPushConstantInt, script.OpPushConstantInt, script.OpPushConstantInt, script.OpNpcQueue, script.OpReturn)
			}
			state := s.buildNpcScriptState(sf, npc, nil, script.TriggerProc, nil, nil)
			execErr := script.Execute(state)
			end := map[script.Execution]string{script.Aborted: "ABORTED", script.Finished: "FINISHED"}[state.Execution]
			if execErr != nil {
				end += fmt.Sprintf(" %q", "script error: "+execErr.Error())
			}
			left := fmt.Sprintf("walktrigger %d arg %d", npc.walktrigger, npc.walktriggerArg)
			if command == "npc_queue" {
				var q []string
				for _, r := range npc.queue {
					q = append(q, fmt.Sprintf("%d delay %d arg %d", r.Trigger, r.Delay, r.LastInt))
				}
				left = "queue [" + strings.Join(q, ", ") + "]"
			}
			if end != f[1] || left != f[2] {
				t.Errorf("\n got  %s | %s\n want %s | %s", end, left, f[1], f[2])
			}

			if command == "npc_queue" {
				s.processNpcQueue(npc)
			} else {
				npc.QueueWaypoint(3202, 3200)
				npc.updateMovement(s)
			}
			// the trigger that fired, "0" for none; trigger 116 fires nothing
			want, _, _ := strings.Cut(f[3], " ")
			if want == "-" || want == "116" {
				want = "0"
			}
			if got := fmt.Sprint(npc.varns[0]); got != want {
				t.Errorf("the script that ran is trigger %s's, want %s", got, want)
			}
			if len(npc.queue) != 0 || npc.walktrigger != -1 {
				t.Errorf("left after firing: queue %v, walktrigger %d", npc.queue, npc.walktrigger)
			}
		})
	}
	if cases != 17 {
		t.Errorf("replayed %d cases, want 17", cases)
	}
}
