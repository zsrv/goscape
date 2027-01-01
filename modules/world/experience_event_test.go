package world

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"net"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"google.golang.org/protobuf/proto"

	"github.com/goscape/goscape-services/pkg/eventspb"
	"github.com/goscape/goscape-services/pkg/telemetry"
	"github.com/zsrv/goscape/pkg/coordgrid"
	"github.com/zsrv/goscape/pkg/io/protocol/revision"
	"github.com/zsrv/goscape/pkg/objtype"
	"github.com/zsrv/goscape/pkg/script"
)

// progress returns the captured envelopes that carry an ExperienceEvent or a
// LevelUpEvent, in the order they were sent.
func (c *captureEmitter) progress() []*eventspb.WorldEnvelope {
	c.mu.Lock()
	defer c.mu.Unlock()
	var out []*eventspb.WorldEnvelope
	for _, e := range c.worldEnvs {
		if e.GetExperience() != nil || e.GetLevelUp() != nil {
			out = append(out, e)
		}
	}
	return out
}

// xpTestPlayer is a level-3 player with an account at a known place, on a
// world whose xp rate is 3, and the events they cause.
func xpTestPlayer(t *testing.T) (*Player, net.Conn, *Server, *captureEmitter) {
	t.Helper()
	p, cc, s := teleTestPlayer(t)
	go io.Copy(io.Discard, cc)
	s.cfg.NodeID = 7
	s.cfg.NodeProfile = "beta"
	s.cfg.NodeXPRate = 3
	p.accountID = 991
	p.playtime = 6000
	p.staffModLevel = 3
	for stat := range objtype.PlayerStatCount {
		p.SetStat(stat, 1)
	}
	p.SetStat(objtype.PlayerStatHitpoints, 10)
	events := &captureEmitter{}
	telemetry.Set(events)
	t.Cleanup(telemetry.Reset)
	return p, cc, s, events
}

// wantProgress checks the payloads of what was captured, and that every
// envelope says whose event it is and where it comes from.
func wantProgress(t *testing.T, events *captureEmitter, want ...proto.Message) {
	t.Helper()
	got := events.progress()
	if len(got) != len(want) {
		t.Fatalf("%d events, want %d: %v", len(got), len(want), got)
	}
	for i, env := range got {
		if env.AccountId != 991 || env.WorldId != 7 || env.Profile != "beta" || env.Revision != revision.Expected ||
			env.EventId == "" || env.Ts == nil || env.SchemaVersion != 1 {
			t.Errorf("event %d: incomplete envelope: %v", i, env)
		}
		var payload proto.Message = env.GetExperience()
		if env.GetLevelUp() != nil {
			payload = env.GetLevelUp()
		}
		if !proto.Equal(payload, want[i]) {
			t.Errorf("event %d:\n got %v\nwant %v", i, payload, want[i])
		}
	}
}

// awardScript is a script that awards xp tenths of experience in stat.
func awardScript(name string, stat, xp int) *script.ScriptFile {
	return &script.ScriptFile{
		Name: name,
		Opcodes: []script.Opcode{
			script.OpPushConstantInt, script.OpPushConstantInt, script.OpStatAdvance, script.OpReturn,
		},
		IntOperands:      []int32{int32(stat), int32(xp), 0, 0},
		StringOperands:   []string{"", "", "", ""},
		InstructionCount: 4,
	}
}

// An award by a script leaves an event with the amount after the world's
// multiplier, and one more when it raised the level. It goes through the real
// run path, so this also pins that the opcode reports at all.
func TestExperience_ScriptAward(t *testing.T) {
	p, _, s, events := xpTestPlayer(t)
	coord := int32(coordgrid.PackCoord(0, 3094, 3106))
	tree := awardScript("[oploc1,_tree]", objtype.PlayerStatWoodcutting, 250)

	s.runScript(tree, p, nil, script.TriggerOpLoc1, true, nil, nil)
	wantProgress(t, events, &eventspb.ExperienceEvent{
		Skill: "woodcutting", Gained: 750, Total: 750, Level: 1, Rate: 3, Script: "[oploc1,_tree]", Coord: coord,
	})

	// 83 points make level 2: the second award crosses it.
	events.worldEnvs = nil
	s.runScript(tree, p, nil, script.TriggerOpLoc1, true, nil, nil)
	wantProgress(t, events,
		&eventspb.ExperienceEvent{
			Skill: "woodcutting", Gained: 750, Total: 1500, Level: 2, Rate: 3, Script: "[oploc1,_tree]", Coord: coord,
		},
		// 18 skills at 1, hitpoints at 10, woodcutting now at 2.
		&eventspb.LevelUpEvent{
			Skill: "woodcutting", FromLevel: 1, ToLevel: 2, TotalLevel: 29, CombatLevel: 3, PlayedTicks: 6000, Coord: coord,
		})
}

// The script named is the one the run began with, not the one that happens to
// hold the award: every fight ends in the same procedure. That is so behind a
// call and behind a jump, which forgets the scripts it came from.
func TestExperience_NamesTheScriptTheRunBeganWith(t *testing.T) {
	p, _, _, events := xpTestPlayer(t)
	run := script.Init(awardScript("[opnpc2,_goblin]", 0, 0), p, false, nil, nil)
	award := func() { p.AwardXP(objtype.PlayerStatAttack, 40, run) }

	award()
	run.GosubCall(awardScript("[proc,player_melee_attack]", 0, 0), nil, nil)
	award()
	run.JumpCall(awardScript("[label,player_melee_hit]", 0, 0), nil, nil)
	award()

	got := events.progress()
	if len(got) != 3 {
		t.Fatalf("%d events, want 3", len(got))
	}
	for i, e := range got {
		if name := e.GetExperience().GetScript(); name != "[opnpc2,_goblin]" {
			t.Errorf("award %d names %q, want [opnpc2,_goblin]", i, name)
		}
	}
}

// What was gained is what the total changed by: less than was awarded where
// the cap cut it off, and no event at all once the cap is reached.
func TestExperience_AtTheCap(t *testing.T) {
	p, _, s, events := xpTestPlayer(t)
	p.SetStat(objtype.PlayerStatMining, 99)
	p.stats[objtype.PlayerStatMining] = objtype.MaxXP - 100
	rock := awardScript("[oploc1,_rock]", objtype.PlayerStatMining, 250)

	s.runScript(rock, p, nil, script.TriggerOpLoc1, true, nil, nil)
	s.runScript(rock, p, nil, script.TriggerOpLoc1, true, nil, nil)

	wantProgress(t, events, &eventspb.ExperienceEvent{
		Skill: "mining", Gained: 100, Total: objtype.MaxXP, Level: 99, Rate: 3, Script: "[oploc1,_rock]",
		Coord: int32(coordgrid.PackCoord(0, 3094, 3106)),
	})
}

// A player without an account still gets their experience, and leaves nothing.
func TestExperience_NoAccountNoEvent(t *testing.T) {
	p, _, s, events := xpTestPlayer(t)
	p.accountID = 0
	s.runScript(awardScript("[oploc1,_tree]", objtype.PlayerStatWoodcutting, 5000), p, nil, script.TriggerOpLoc1, true, nil, nil)
	if p.stats[objtype.PlayerStatWoodcutting] != 15000 {
		t.Errorf("xp = %d, want 15000", p.stats[objtype.PlayerStatWoodcutting])
	}
	if got := events.progress(); len(got) != 0 {
		t.Errorf("events for a player without an account: %v", got)
	}
}

// What staff do to a level with a command is marked as such, whichever way the
// command works, so that nobody mistakes it for play.
func TestExperience_Commands(t *testing.T) {
	const attack = objtype.PlayerStatAttack
	coord := int32(coordgrid.PackCoord(0, 3094, 3106))
	at := func(level int) int32 { return int32(objtype.GetExpByLevel(level)) }

	t.Run("a script's command", func(t *testing.T) {
		p, _, s, events := xpTestPlayer(t)
		s.runScript(awardScript("[debugproc,maxme]", attack, 100), p, nil, script.TriggerDebugProc, false, nil, nil)
		wantProgress(t, events, &eventspb.ExperienceEvent{
			Skill: "attack", Gained: 300, Total: 300, Level: 1, Rate: 3, Script: "[debugproc,maxme]", ByCommand: true, Coord: coord,
		})
	})

	// Sets the level outright.
	t.Run("setstat", func(t *testing.T) {
		p, _, _, events := xpTestPlayer(t)
		dispatchTeleCheat(t, p, "setstat attack 40")
		dispatchTeleCheat(t, p, "setstat attack 30")
		dispatchTeleCheat(t, p, "setstat attack 30")
		wantProgress(t, events,
			&eventspb.ExperienceEvent{
				Skill: "attack", Gained: int64(at(40)), Total: at(40), Level: 40, Rate: 1, Script: "::setstat", ByCommand: true, Coord: coord,
			},
			&eventspb.LevelUpEvent{
				Skill: "attack", FromLevel: 1, ToLevel: 40, TotalLevel: 67, CombatLevel: int32(p.combatLevelAt(attack, 40)),
				PlayedTicks: 6000, ByCommand: true, Coord: coord,
			},
			&eventspb.ExperienceEvent{
				Skill: "attack", Gained: int64(at(30) - at(40)), Total: at(30), Level: 30, Rate: 1, Script: "::setstat", ByCommand: true, Coord: coord,
			})
	})

	// Starts again from nothing on the way: one event, for what came of it.
	t.Run("advancestat", func(t *testing.T) {
		p, _, _, events := xpTestPlayer(t)
		p.SetStat(attack, 40)
		dispatchTeleCheat(t, p, "advancestat attack 50")
		wantProgress(t, events,
			&eventspb.ExperienceEvent{
				Skill: "attack", Gained: int64(at(50) - at(40)), Total: at(50), Level: 50, Rate: 1, Script: "::advancestat", ByCommand: true, Coord: coord,
			},
			&eventspb.LevelUpEvent{
				Skill: "attack", FromLevel: 40, ToLevel: 50, TotalLevel: 77, CombatLevel: int32(p.combatLevelAt(attack, 50)),
				PlayedTicks: 6000, ByCommand: true, Coord: coord,
			})
	})

	t.Run("minme", func(t *testing.T) {
		p, _, _, events := xpTestPlayer(t)
		p.SetStat(attack, 40)
		dispatchTeleCheat(t, p, "minme")
		wantProgress(t, events, &eventspb.ExperienceEvent{
			Skill: "attack", Gained: -int64(at(40)), Total: 0, Level: 1, Rate: 1, Script: "::minme", ByCommand: true, Coord: coord,
		})
	})
}

// combatLevelAt is the combat level the player has with stat at level.
func (p *Player) combatLevelAt(stat, level int) int {
	was := p.baseLevels[stat]
	defer func() { p.baseLevels[stat] = was }()
	p.baseLevels[stat] = uint8(level)
	return p.calcCombatLevel()
}

// Whatever changes a player's experience has to go through recordXP, or the
// record has a hole nobody notices. So outside of it only three things may
// write to the stats: the functions it is there to wrap, and the save file
// being read.
func TestExperienceIsOnlyChangedThroughRecordXP(t *testing.T) {
	changes := []string{"AddXP", "SetStat", "setLevelJS"}
	exempt := append(slices.Clone(changes), "LoadSave")

	files, err := filepath.Glob("*.go")
	if err != nil || len(files) == 0 {
		t.Fatalf("no sources: %v", err)
	}
	fset := token.NewFileSet()
	wrapped := 0
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(fset, name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || slices.Contains(exempt, fn.Name.Name) {
				continue
			}
			ast.Inspect(fn, func(n ast.Node) bool {
				switch n := n.(type) {
				case *ast.CallExpr:
					sel, ok := n.Fun.(*ast.SelectorExpr)
					if !ok {
						return true
					}
					if sel.Sel.Name == "recordXP" {
						wrapped++
						return false
					}
					if slices.Contains(changes, sel.Sel.Name) {
						t.Errorf("%s: %s outside of recordXP", fset.Position(n.Pos()), sel.Sel.Name)
					}
				case *ast.AssignStmt:
					for _, lhs := range n.Lhs {
						at, ok := lhs.(*ast.IndexExpr)
						if !ok {
							continue
						}
						if sel, ok := at.X.(*ast.SelectorExpr); ok && sel.Sel.Name == "stats" {
							t.Errorf("%s: writes to stats outside of recordXP", fset.Position(n.Pos()))
						}
					}
				}
				return true
			})
		}
	}
	if wrapped != 4 {
		t.Errorf("recordXP is called in %d places, want 4: the opcode, setstat, advancestat and minme", wrapped)
	}
}
