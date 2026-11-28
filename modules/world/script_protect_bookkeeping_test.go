package world

import (
	"testing"

	"github.com/zsrv/goscape/pkg/objtype"
	"github.com/zsrv/goscape/pkg/script"
)

// protectProbe is a player with a protected varp (id 0, "cookquest") on a
// server whose script state builder is wired, for the scripts below.
func protectProbe(t *testing.T) (*Server, *Player) {
	t.Helper()
	s := newTestServer(t)
	s.worldVars = worldVarsView{s: s}
	s.configsView = serverConfigsView{s: s}
	s.currentTick = 100
	s.varpTypes = &objtype.VarpTypeConfigs{Configs: []*objtype.VarPlayerType{
		{ID: 0, DebugName: "cookquest", Type: objtype.ScriptVarTypeInt, Protect: true},
	}}
	p, _ := newTestPlayer(t)
	p.client.server = s
	p.varps = make([]int32, 1)
	return s, p
}

// toldPlayer is a player that records the game messages it is sent: the
// script's starter in the tests of who a script error is reported to.
type toldPlayer struct {
	*Player
	told []string
}

func (r *toldPlayer) MessageGame(msg string) { r.told = append(r.told, msg) }

// The reverse direction: a script a PLAYER starts with protected access does
// not carry it out of the player's run. Player.runScript's tail removes
// ProtectedActivePlayer after every run (Player.ts:2112-2120 @e1dea19f), so
// when the WORLD resumes the script after world_delay a protected varp write
// throws.
//
// RUN on both servers (tools/serverdiff `probe-protect`, a script pack built
// by the reference's own packer with tools/serverdiff/probe/zz_probe.rs2):
//
//	[debugproc,zzworld]  p_finduid(uid); world_delay(1); %cookquest = 1;
//	Engine-TS: "script error: pop_varp %cookquest requires protected access"
//	goscape before: wrote the varp
func TestPlayerScriptResumedByTheWorldHasNoProtectedAccess(t *testing.T) {
	s, p := protectProbe(t)
	sf := &script.ScriptFile{
		Name: "[debugproc,zzworld]",
		Opcodes: []script.Opcode{
			script.OpPushConstantInt, script.OpWorldDelay, // world_delay(1)
			script.OpPushConstantInt, script.OpPopVarp, // %cookquest = 1
			script.OpReturn,
		},
		IntOperands: []int32{1, 0, 1, 0, 0},
	}
	state := s.buildPlayerScriptState(sf, p, nil, script.TriggerDebugProc, false, nil, nil)
	state.Pointers |= script.PtrProtectedActivePlayer // a successful p_finduid(uid)
	s.resumeOrFinish(state, p, false)
	if state.Execution != script.WorldSuspended {
		t.Fatalf("after world_delay: execution %v", state.Execution)
	}
	if state.Pointers&script.PtrProtectedActivePlayer != 0 || p.protect {
		t.Fatalf("after the player's run: protected pointer set %v, player.protect %v; want neither",
			state.Pointers&script.PtrProtectedActivePlayer != 0, p.protect)
	}
	for range 3 {
		s.processWorldQueue()
	}
	if state.Execution != script.Aborted {
		t.Fatalf("after the world's resume: execution %v, want Aborted (the varp needs protected access)", state.Execution)
	}
	if p.varps[0] != 0 {
		t.Errorf("the protected varp was written: %d", p.varps[0])
	}
}

// The same for an NPC's resume after npc_delay — and the error goes to the
// player who STARTED the script (TS `state.self`), not to the npc that was
// running it: Engine-TS sends the player "script error: p_delay Required
// pointer: ProtectedActivePlayer, current: ActivePlayer, ActiveNpc" (RUN,
// `probe-protect`, [debugproc,zznpcdelay]; the reference's COMPILER refuses
// protected access after npc_delay — "Attempt to access corrupted pointer
// [ 'p_active_player' ]" — so the probe was compiled with that one rule
// relaxed). goscape before: the p_delay ran.
func TestPlayerScriptResumedByAnNpcHasNoProtectedAccess(t *testing.T) {
	s, p := protectProbe(t)
	typ := &objtype.NpcType{ID: 0, DebugName: "test_npc", Size: 1}
	npc := NewNpc(1, 0, 3200, 3200, 0, typ)
	npc.nid = 1
	npc.server = s
	s.npcs[1] = npc

	sf := &script.ScriptFile{
		Name: "[debugproc,zznpcdelay]",
		Opcodes: []script.Opcode{
			script.OpPushConstantInt, script.OpNpcDelay, // npc_delay(1)
			script.OpPushConstantInt, script.OpPDelay, // p_delay(0)
			script.OpReturn,
		},
		IntOperands: []int32{1, 0, 0, 0, 0},
	}
	state := s.buildPlayerScriptState(sf, p, npc, script.TriggerDebugProc, false, nil, nil)
	state.Pointers |= script.PtrProtectedActivePlayer
	s.resumeOrFinish(state, p, false)
	if state.Execution != script.NpcSuspended || npc.activeScript != state {
		t.Fatalf("after npc_delay: execution %v, stored on the npc %v", state.Execution, npc.activeScript == state)
	}
	if state.Pointers&script.PtrProtectedActivePlayer != 0 {
		t.Fatal("the protected pointer survived the player's run")
	}
	starter := &toldPlayer{Player: p}
	state.Starter = starter
	state.Execution = script.Running
	s.resumeOrFinishNpc(state, npc)
	if state.Execution != script.Aborted {
		t.Fatalf("after the npc's resume: execution %v, want Aborted at p_delay", state.Execution)
	}
	want := "script error: p_delay Required pointer: ProtectedActivePlayer, current: ActivePlayer, ActiveNpc"
	if len(starter.told) == 0 || starter.told[0] != want {
		t.Errorf("the starting player was told %q, want first %q", starter.told, want)
	}
}

// After p_delay only the PRIMARY protected pointer is put back: the
// secondary player's protected access (.p_finduid) is gone.
//
// RUN (`probe-protect`, [debugproc,zzsec]): `.%cookquest = 5` before
// p_delay(1) is written, `.%cookquest = 6` after it is "script error:
// .pop_varp %cookquest requires protected access" in Engine-TS; goscape
// before: written.
func TestSecondaryProtectedAccessDoesNotSurviveADelay(t *testing.T) {
	s, p := protectProbe(t)
	sf := &script.ScriptFile{
		Name: "[debugproc,zzsec]",
		Opcodes: []script.Opcode{
			script.OpPushConstantInt, script.OpPopVarp, // .%cookquest = 5
			script.OpPushConstantInt, script.OpPDelay, // p_delay(1)
			script.OpPushConstantInt, script.OpPopVarp, // .%cookquest = 6
			script.OpReturn,
		},
		IntOperands: []int32{5, 1 << 16, 1, 0, 6, 1 << 16, 0},
	}
	state := s.buildPlayerScriptState(sf, p, nil, script.TriggerDebugProc, false, nil, nil)
	state.Self2 = p // .p_finduid(uid)
	state.Pointers |= script.PtrProtectedActivePlayer | script.PtrActivePlayer2 | script.PtrProtectedActivePlayer2
	starter := &toldPlayer{Player: p}
	state.Starter = starter
	s.resumeOrFinish(state, p, false)
	if state.Execution != script.Suspended || p.varps[0] != 5 {
		t.Fatalf("after p_delay: execution %v, varp %d; want Suspended and 5", state.Execution, p.varps[0])
	}
	if state.Pointers&(script.PtrProtectedActivePlayer|script.PtrProtectedActivePlayer2) != 0 {
		t.Fatalf("protected pointers survived the run: %b", state.Pointers)
	}
	// Player.executeScript: script.activePlayer.protect = protect — this run
	// was not a protected one (a debugproc)
	if p.protect {
		t.Error("player.protect = true after an unprotected run suspended on the player")
	}
	s.currentTick += 5
	s.resumePlayerScript(p)
	if state.Execution != script.Aborted || p.varps[0] != 5 {
		t.Fatalf("after the resume: execution %v, varp %d; want Aborted and still 5", state.Execution, p.varps[0])
	}
	want := "script error: .pop_varp %cookquest requires protected access"
	if len(starter.told) == 0 || starter.told[0] != want {
		t.Errorf("the player was told %q, want first %q", starter.told, want)
	}
}
