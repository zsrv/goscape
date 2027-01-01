package world

import (
	"errors"
	"strings"
	"testing"

	"github.com/goscape/goscape-services/pkg/eventspb"
	"github.com/goscape/goscape-services/pkg/telemetry"
	"github.com/zsrv/goscape/pkg/coordgrid"
	"github.com/zsrv/goscape/pkg/io/protocol/revision"
	"github.com/zsrv/goscape/pkg/script"
)

// scriptErrors returns the captured envelopes that carry a ScriptErrorEvent.
func (c *captureEmitter) scriptErrors() []*eventspb.WorldEnvelope {
	c.mu.Lock()
	defer c.mu.Unlock()
	var out []*eventspb.WorldEnvelope
	for _, e := range c.worldEnvs {
		if e.GetScriptError() != nil {
			out = append(out, e)
		}
	}
	return out
}

// brokenScript is a script whose only instruction is one the engine does not
// know, so running it raises an error.
func brokenScript(name string) *script.ScriptFile {
	return &script.ScriptFile{
		Name:        name,
		FileName:    "broken.rs2",
		Opcodes:     []script.Opcode{script.Opcode(65000)},
		IntOperands: []int32{0}, StringOperands: []string{""}, InstructionCount: 1,
	}
}

// A player's script that throws leaves an event naming the player, the
// session a recording of them is stored under, where they stood, and what
// the server printed. It goes through the real run path, so this also pins
// that the path reports at all.
func TestScriptError_PlayerScriptEmitsAnEvent(t *testing.T) {
	s := newTestServer(t)
	s.cfg.NodeID = 7
	s.cfg.NodeProfile = "beta"
	s.currentTick = 4242
	p, _ := newTestPlayer(t)
	p.client.server = s
	p.username = "alice"
	p.accountID = 991
	p.session = "uuid-sess-1"
	p.x, p.z, p.level = 3222, 3218, 1
	cap := &captureEmitter{}
	telemetry.Set(cap)
	t.Cleanup(telemetry.Reset)

	s.runScript(brokenScript("[proc,broken]"), p, nil, script.TriggerProc, true, nil, nil)

	got := cap.scriptErrors()
	if len(got) != 1 {
		t.Fatalf("%d script error events, want 1", len(got))
	}
	env, ev := got[0], got[0].GetScriptError()
	if env.AccountId != 991 || env.WorldId != 7 || env.Profile != "beta" || env.Revision != revision.Expected {
		t.Errorf("envelope: account %d world %d profile %q revision %d; want 991, 7, beta, %d",
			env.AccountId, env.WorldId, env.Profile, env.Revision, revision.Expected)
	}
	if env.EventId == "" || env.Ts == nil || env.SchemaVersion != 1 {
		t.Errorf("envelope is missing its id, time or schema version: %v", env)
	}
	if ev.Subject != eventspb.ScriptErrorEvent_SUBJECT_PLAYER {
		t.Errorf("subject = %v, want the player", ev.Subject)
	}
	if ev.Script != "[proc,broken]" || ev.RootScript != "[proc,broken]" || ev.File != "broken.rs2" {
		t.Errorf("script %q root %q file %q; want [proc,broken] twice and broken.rs2", ev.Script, ev.RootScript, ev.File)
	}
	if ev.Error == "" {
		t.Error("the event has no error text")
	}
	if ev.SessionUuid != "uuid-sess-1" {
		t.Errorf("session = %q, want uuid-sess-1", ev.SessionUuid)
	}
	if want := int32(coordgrid.PackCoord(1, 3222, 3218)); ev.Coord != want {
		t.Errorf("coord = %d, want %d", ev.Coord, want)
	}
	if ev.Tick != 4242 {
		t.Errorf("tick = %d, want 4242", ev.Tick)
	}
	// The report is the server's own printout, the same text the log carries.
	for _, want := range []string{"Player alice script error: " + ev.Error + "\n", " - broken.rs2:"} {
		if !strings.Contains(ev.Report, want) {
			t.Errorf("report lacks %q:\n%s", want, ev.Report)
		}
	}
	if ev.NpcId != 0 || ev.NpcType != 0 {
		t.Errorf("a player's event names an npc: id %d type %d", ev.NpcId, ev.NpcType)
	}
}

// The event is about the entity the script was started for: an npc's names
// the npc and no account, a script of nobody names neither.
func TestScriptError_NpcAndWorldScripts(t *testing.T) {
	s := newTestServer(t)
	cap := &captureEmitter{}
	telemetry.Set(cap)
	t.Cleanup(telemetry.Reset)
	boom := errors.New("boom")

	n := newTestNpc(55)
	n.typeId = 1
	n.x, n.z, n.level = 3200, 3200, 0
	s.logScriptExecuteError("npc script execute error",
		&script.ScriptState{Script: brokenScript("[ai_queue1,rat]"), OwnerNpc: n}, boom)
	s.logScriptExecuteError("world script execute error",
		&script.ScriptState{Script: brokenScript("[proc,world_thing]")}, boom)

	got := cap.scriptErrors()
	if len(got) != 2 {
		t.Fatalf("%d script error events, want 2", len(got))
	}
	npcEnv, npcEv := got[0], got[0].GetScriptError()
	if npcEv.Subject != eventspb.ScriptErrorEvent_SUBJECT_NPC || npcEv.NpcId != 55 || npcEv.NpcType != 1 {
		t.Errorf("npc event: subject %v id %d type %d; want the npc, 55, 1", npcEv.Subject, npcEv.NpcId, npcEv.NpcType)
	}
	if npcEnv.AccountId != 0 || npcEv.SessionUuid != "" {
		t.Errorf("npc event names a player: account %d session %q", npcEnv.AccountId, npcEv.SessionUuid)
	}
	if want := int32(coordgrid.PackCoord(0, 3200, 3200)); npcEv.Coord != want {
		t.Errorf("npc coord = %d, want %d", npcEv.Coord, want)
	}
	if !strings.HasPrefix(npcEv.Report, "NPC test (nid 55) script error: boom\n") || npcEv.Error != "boom" {
		t.Errorf("npc report/error wrong: %q / %q", npcEv.Report, npcEv.Error)
	}

	worldEnv, worldEv := got[1], got[1].GetScriptError()
	if worldEv.Subject != eventspb.ScriptErrorEvent_SUBJECT_WORLD {
		t.Errorf("world event subject = %v", worldEv.Subject)
	}
	if worldEnv.AccountId != 0 || worldEv.Coord != 0 || worldEv.NpcId != 0 || worldEv.SessionUuid != "" {
		t.Errorf("a script of nobody names somebody: %v", worldEnv)
	}
}

// root_script is the script the run began with, which is not the failing one
// when the error is raised inside a called procedure.
func TestScriptError_RootScriptIsTheOneTheRunBeganWith(t *testing.T) {
	s := newTestServer(t)
	cap := &captureEmitter{}
	telemetry.Set(cap)
	t.Cleanup(telemetry.Reset)

	root := brokenScript("[opnpc1,man]")
	state := &script.ScriptState{
		Script:  brokenScript("[proc,helper]"),
		Frames:  []script.Frame{{Script: root}},
		FrameSP: 1,
	}
	s.logScriptExecuteError("script execute error", state, errors.New("boom"))

	got := cap.scriptErrors()
	if len(got) != 1 {
		t.Fatalf("%d events, want 1", len(got))
	}
	if ev := got[0].GetScriptError(); ev.Script != "[proc,helper]" || ev.RootScript != "[opnpc1,man]" {
		t.Errorf("script %q root %q; want [proc,helper] and [opnpc1,man]", ev.Script, ev.RootScript)
	}
}
