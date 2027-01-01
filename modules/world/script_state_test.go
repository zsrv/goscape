package world

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	entitypkg "github.com/zsrv/goscape/pkg/entity"
	"github.com/zsrv/goscape/pkg/script"
)

// A script that somebody starts by a click on an npc, a loc or an obj finds
// other players as any other script does. Engine-TS's commands ask the world
// (World.getPlayerByUid); ours ask what the state was given.
func TestInteractionScripts_FindOtherPlayers(t *testing.T) {
	npc := func(t *testing.T) (*Server, *Player, entity) {
		s, p, target := newApTriggerNpcFixture(t)
		return s, p, target
	}
	loc := func(t *testing.T) (*Server, *Player, entity) {
		s, p, target, _ := makeApTriggerFixture(t)
		return s, p, target
	}
	obj := func(t *testing.T) (*Server, *Player, entity) {
		s, p, target, _ := makeApObjTriggerFixture(t)
		return s, p, target
	}
	for _, tc := range []struct {
		name    string
		trigger script.ServerTriggerType
		fixture func(t *testing.T) (*Server, *Player, entity)
		fire    func(p *Player, s *Server, target entity)
	}{
		{"opnpc", script.TriggerOpNpc1, npc, func(p *Player, s *Server, e entity) { fireOpTriggerNpc(p, s, e.(*Npc)) }},
		{"apnpc", script.TriggerApNpc1, npc, func(p *Player, s *Server, e entity) { fireApTriggerNpc(p, s, e.(*Npc)) }},
		{"oploc", script.TriggerOpLoc1, loc, func(p *Player, s *Server, e entity) { fireOpTriggerLoc(p, s, e.(*entitypkg.Loc)) }},
		{"aploc", script.TriggerApLoc1, loc, func(p *Player, s *Server, e entity) { fireApTriggerLoc(p, s, e.(*entitypkg.Loc)) }},
		{"opobj", script.TriggerOpObj1, obj, func(p *Player, s *Server, e entity) { fireOpTriggerObj(p, s, e.(*entitypkg.Obj)) }},
		{"apobj", script.TriggerApObj1, obj, func(p *Player, s *Server, e entity) { fireApTriggerObj(p, s, e.(*entitypkg.Obj)) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, p, target := tc.fixture(t)
			other, _ := newTestPlayer(t)
			other.client.server = s
			other.username37 = 12345
			if err := s.addPlayer(other); err != nil {
				t.Fatal(err)
			}

			// if (.finduid(<other>) = true) walktrigger(77);
			s.scriptProvider.Register(&script.ScriptFile{
				Name:      "[" + tc.name + "1,_]",
				LookupKey: script.LookupKeyForGlobal(tc.trigger),
				Opcodes: []script.Opcode{
					script.OpPushConstantInt, script.OpFindUID, script.OpPushConstantInt, script.OpBranchNot,
					script.OpPushConstantInt, script.OpWalkTrigger, script.OpReturn,
				},
				IntOperands:      []int32{int32(other.uid), 1, 1, 2, 77, 0, 0},
				StringOperands:   make([]string, 7),
				InstructionCount: 7,
			})
			p.walktrigger = -1
			tc.fire(p, s, target)
			if p.walktrigger != 77 {
				t.Error("the script did not find the other player")
			}
		})
	}
}

// What a script can ask of the world is put into its state in one place for
// a player's scripts and in one for an npc's. A state made elsewhere lacks
// whatever was added there later, and the commands say nothing about it.
func TestScriptStatesAreMadeInOnePlace(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	call := regexp.MustCompile(`\bscript\.Init\(|\bscript\.ScriptState\{`)
	var found []string
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for range call.FindAllIndex(src, -1) {
			found = append(found, f)
		}
	}
	if got := strings.Join(found, " "); got != "npc_script.go script.go" {
		t.Errorf("script states are made in %s; want buildPlayerScriptState (script.go) and buildNpcScriptState (npc_script.go) alone", got)
	}
}
