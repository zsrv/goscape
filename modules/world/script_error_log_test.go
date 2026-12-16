package world

import (
	"fmt"
	"log/slog"
	"testing"

	"github.com/zsrv/goscape/pkg/script"
)

// TestScriptError_Log pins the record of a script error: what the catch of
// the reference's ScriptRunner.execute prints (ScriptRunner.ts:186-226
// @9aadcec4), for a script started on a player, on an npc, and one the npc
// started that fails in the player's hands — the owner is who is named. The
// texts are the reference's as RUN on both servers by tools/serverdiff
// `probe-error`, whose errlog.py compares the two logs.
func TestScriptError_Log(t *testing.T) {
	fx := newProtectFixture(t)
	rec := &capturingHandler{}
	fx.s.logScript = slog.New(rec)
	sf := &script.ScriptFile{
		Name: "[proc,lift]", FileName: "lift.rs2", LookupKey: 0xFFFFFFFF,
		Opcodes: []script.Opcode{script.OpPushConstantString, script.OpError}, IntOperands: []int32{0, 0}, StringOperands: []string{"boom", ""},
		PCs: []uint32{0, 1}, Lines: []uint32{7, 8},
	}
	player := fmt.Sprintf("Player script error - pid:%d name:%s", fx.p.Slot(), fx.p.Username())
	npc := fmt.Sprintf("NPC script error - nid:%d type:%d", fx.npc.Nid(), fx.npc.NpcType())

	run := func(name, want string, report func(*script.ScriptState, error), state *script.ScriptState) {
		before := len(rec.snapshot())
		err := script.Execute(state)
		if err == nil {
			t.Fatalf("%s: no error", name)
		}
		report(state, err)
		recs := rec.snapshot()[before:]
		if len(recs) != 1 {
			t.Fatalf("%s: %d records, want 1", name, len(recs))
		}
		attrs := map[string]string{}
		recs[0].Attrs(func(a slog.Attr) bool { attrs[a.Key] = a.Value.String(); return true })
		got := fmt.Sprintf("%s | %s | %s | %s", recs[0].Message, attrs["err"], attrs["file"], attrs["backtrace"])
		if want := want + " | error boom | lift.rs2 | [stack backtrace:     1: [proc,lift] - lift.rs2:8]"; got != want {
			t.Errorf("%s:\n got  %s\n want %s", name, got, want)
		}
	}
	byPlayer := func(st *script.ScriptState, err error) { fx.s.reportScriptError(st, err, fx.p, nil) }
	byNpc := func(st *script.ScriptState, err error) { fx.s.reportScriptError(st, err, nil, fx.npc) }
	run("a player's script", player, byPlayer, fx.s.buildPlayerScriptState(sf, fx.p, nil, script.TriggerProc, false, nil, nil))
	run("an npc's script", npc, byNpc, fx.s.buildNpcScriptState(sf, fx.npc, nil, script.TriggerProc, nil, nil))
	run("an npc's script resumed by a player", npc, byPlayer, fx.s.buildNpcScriptState(sf, fx.npc, nil, script.TriggerProc, nil, nil))
}
