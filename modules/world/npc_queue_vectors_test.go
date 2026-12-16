package world

import (
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/zsrv/goscape/pkg/script"
)

// TestNpcQueueIDs_Reference replays testdata/ts225_npcqueue.txt: what
// npc_queue(id, ..) and npc_walktrigger(id, ..) do for every id from -1 to 21,
// RUN on the reference's handlers and Npc class
// (tools/serverdiff/ts/lift/npcqueue.ts) — the message of an id that is
// rejected, the trigger enqueued or the walktrigger stored, and which
// trigger's script runs when the queue and the walk step are processed, with
// a script for every trigger number from 100 to 140.
//
// The edges (REVIEW M14, pkg/script checkQueue): 20 is a script error; 0 is
// accepted — npc_queue(0, ..) enqueues trigger 116, the players' QUEUE, and
// npc_walktrigger(0, ..) clears the walktrigger. The "pack" line has that no
// script of the packed content has a lookup key of trigger 116, so for an npc
// of the real world npc_queue(0, ..) runs nothing: the second half of the
// test, where no script is registered.
func TestNpcQueueIDs_Reference(t *testing.T) {
	data, err := os.ReadFile("testdata/ts225_npcqueue.txt")
	if err != nil {
		t.Fatal(err)
	}
	rows := 0
	for line := range strings.SplitSeq(strings.TrimSuffix(string(data), "\n"), "\n") {
		f := strings.Split(line, "\t")
		if strings.HasPrefix(line, "#") || f[0] == "pack" {
			continue
		}
		if len(f) != 5 {
			t.Fatalf("bad line %q", line)
		}
		rows++
		id, err := strconv.Atoi(f[1])
		if err != nil {
			t.Fatal(err)
		}
		for _, scripts := range []bool{true, false} {
			ran := "-"
			s := newTestServer(t)
			s.scriptProvider = script.NewProvider()
			if scripts {
				for trigger := 100; trigger <= 140; trigger++ {
					s.scriptProvider.RegisterAt(uint32(trigger), &script.ScriptFile{
						Name: "[trigger" + strconv.Itoa(trigger) + ",_]", LookupKey: uint32(trigger),
						Opcodes:     []script.Opcode{script.OpPushConstantInt, script.OpPopVarn, script.OpReturn},
						IntOperands: []int32{int32(trigger), 0, 0}, StringOperands: []string{"", "", ""},
						InstructionCount: 3,
					})
				}
			}
			n := newNpcForScriptTest(t)
			n.server = s
			n.varns = []int32{-1}
			n.walktrigger = 7

			op := script.ScriptOpcodeMap[f[0]]
			sf := &script.ScriptFile{Name: "q", Opcodes: []script.Opcode{op, script.OpReturn}, IntOperands: []int32{0, 0}, StringOperands: []string{"", ""}, InstructionCount: 2}
			state := script.Init(sf, nil, false, nil, nil)
			state.ActiveNpc = n
			state.Pointers |= script.PtrActiveNpc
			state.PushInt(id)
			state.PushInt(5)
			if op == script.OpNpcQueue {
				state.PushInt(0)
			}
			outcome, stored := "ok", "-"
			if err := script.Execute(state); err != nil {
				outcome = strings.TrimPrefix(err.Error(), strings.ToLower(f[0])+" ")
			} else if op == script.OpNpcQueue {
				if len(n.queue) != 1 {
					t.Fatalf("%s(%d): %d requests", f[0], id, len(n.queue))
				}
				stored = strconv.Itoa(int(n.queue[0].Trigger))
				s.processNpcQueue(n)
				if len(n.queue) != 0 {
					t.Errorf("%s(%d): the request is still queued", f[0], id)
				}
			} else {
				stored = strconv.Itoa(n.walktrigger)
				n.QueueWaypoint(n.x+1, n.z)
				n.updateMovement(s)
				if n.walktrigger != -1 {
					t.Errorf("%s(%d): walktrigger %d after the step, want -1", f[0], id, n.walktrigger)
				}
			}
			if n.varns[0] != -1 {
				ran = strconv.Itoa(int(n.varns[0]))
			}
			want := f[4]
			if !scripts {
				want = "-"
			}
			if outcome != f[2] || stored != f[3] || ran != want {
				t.Errorf("%s(%d), scripts %v: got %q, stored %s, ran %s; want %q, %s, %s", f[0], id, scripts, outcome, stored, ran, f[2], f[3], want)
			}
		}
	}
	if rows != 46 {
		t.Errorf("%d rows, want 46", rows)
	}
}
