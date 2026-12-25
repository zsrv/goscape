package world

import (
	"testing"

	"github.com/zsrv/goscape/pkg/coordgrid"
	"github.com/zsrv/goscape/pkg/io/packet"
	"github.com/zsrv/goscape/pkg/objtype"
	"github.com/zsrv/goscape/pkg/script"
)

// An NPC's script that takes a player with p_finduid, suspends on the player
// and goes on with protected commands — [ai_timer,nora_t_hagg] of the
// reference content: "Stop! Thief!", p_delay(1), the curse, p_delay(3),
// p_teleport — must run to its end.
//
// Engine-TS (RUN, tools/serverdiff scenario `witch`, both seeds): the player
// is thrown out of the garden. Npc.executeScript's tail removes
// ProtectedActivePlayer from the suspended state (Npc.ts:239-242 @1d25566c);
// World.ts:696 resumes it with player.executeScript(activeScript, true, true),
// which adds the pointer again (Player.ts:2178-2181) — and no command tests
// it anyway.
//
// goscape resumed the state as the suspension left it, without protected
// access, and its run-time pointer guard (DEVIATION SYNC289-D5) aborted the
// script at the second p_delay: "P_DELAY: script not protected".
func TestNpcScriptSuspendedOnPlayerResumesWithProtectedAccess(t *testing.T) {
	s := newTestServer(t)
	s.worldVars = worldVarsView{s: s}
	s.currentTick = 100

	typ := &objtype.NpcType{ID: 0, DebugName: "test_npc", Size: 1}
	npc := NewNpc(1, 0, 3200, 3200, 0, typ)
	npc.nid = 1
	npc.server = s
	s.npcs[1] = npc

	p, _ := newTestPlayer(t)
	p.client.server = s

	dest := coordgrid.PackCoord(0, 3210, 3215)
	sf := &script.ScriptFile{
		Name: "[ai_timer,witch]",
		Opcodes: []script.Opcode{
			script.OpPushConstantInt, script.OpPDelay, // p_delay(1)
			script.OpPushConstantInt, script.OpPDelay, // p_delay(3)
			script.OpPushConstantInt, script.OpPTeleJump, // p_telejump(dest)
			script.OpReturn,
		},
		IntOperands: []int32{1, 0, 3, 0, int32(dest), 0, 0},
	}
	state := s.buildNpcScriptState(sf, npc, p, script.TriggerAiOpPlayer1, nil, nil)
	state.GrantProtected(false) // a successful p_finduid
	refused := script.GuardRefusals()

	s.resumeOrFinishNpc(state, npc)
	if state.Execution != script.Suspended || p.activeScript != state {
		t.Fatalf("after the first p_delay: execution %v, stored on the player %v", state.Execution, p.activeScript == state)
	}
	// TS Npc.executeScript's tail: the pointer is removed, the player is not
	// left protected.
	if state.Pointers&script.PtrProtectedActivePlayer != 0 || p.protect {
		t.Fatalf("after the NPC's run: protected pointer set %v, player.protect %v; want neither",
			state.Pointers&script.PtrProtectedActivePlayer != 0, p.protect)
	}

	// the delay runs out: the player's tick resumes the script
	s.currentTick += 5
	s.resumePlayerScript(p)
	if state.Execution != script.Suspended {
		t.Fatalf("after the resume: execution %v, want Suspended at the second p_delay (the guard refused it?)", state.Execution)
	}
	// Player.executeScript: script.activePlayer.protect = protect (true)
	if !p.protect {
		t.Error("suspended again by its own resume: player.protect = false, want true")
	}

	s.currentTick += 5
	s.resumePlayerScript(p)
	if state.Execution != script.Finished {
		t.Fatalf("after the second resume: execution %v, want Finished", state.Execution)
	}
	if p.x != 3210 || p.z != 3215 {
		t.Errorf("player at %d,%d, want 3210,3215: p_telejump did not run", p.x, p.z)
	}
	if n := script.GuardRefusals() - refused; n != 0 {
		t.Errorf("pointer guard refusals = %d, want 0", n)
	}
}

// A dialogue opened by an NPC's script ([ai_opplayer2,gujuo] and the fight
// arena's ai_queue3 scripts of the reference content): p_pausebutton suspends
// on the player, RESUME_PAUSEBUTTON resumes with protected access.
func TestNpcScriptPausedOnPlayerResumesWithProtectedAccess(t *testing.T) {
	s := newTestServer(t)
	s.worldVars = worldVarsView{s: s}
	s.currentTick = 100

	typ := &objtype.NpcType{ID: 0, DebugName: "test_npc", Size: 1}
	npc := NewNpc(1, 0, 3200, 3200, 0, typ)
	npc.nid = 1
	npc.server = s
	s.npcs[1] = npc

	p, _ := newTestPlayer(t)
	p.client.server = s

	dest := coordgrid.PackCoord(0, 3210, 3215)
	sf := &script.ScriptFile{
		Name: "[ai_opplayer2,talker]",
		Opcodes: []script.Opcode{
			script.OpPPauseButton,
			script.OpPushConstantInt, script.OpPTeleJump,
			script.OpReturn,
		},
		IntOperands: []int32{0, int32(dest), 0, 0},
	}
	state := s.buildNpcScriptState(sf, npc, p, script.TriggerAiOpPlayer2, nil, nil)
	state.GrantProtected(false)

	s.resumeOrFinishNpc(state, npc)
	if state.Execution != script.PauseButton || p.activeScript != state {
		t.Fatalf("after p_pausebutton: execution %v, stored on the player %v", state.Execution, p.activeScript == state)
	}
	if handled, err := s.handleResumePauseButton(p, packet.NewPacket([]byte{0, 0})); !handled || err != nil {
		t.Fatalf("RESUME_PAUSEBUTTON: handled %v, err %v", handled, err)
	}
	if state.Execution != script.Finished || p.x != 3210 || p.z != 3215 {
		t.Fatalf("after the resume: execution %v, player at %d,%d; want Finished at 3210,3215", state.Execution, p.x, p.z)
	}
}
