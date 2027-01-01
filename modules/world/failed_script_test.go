package world

import (
	"slices"
	"testing"

	"github.com/zsrv/goscape/pkg/script"
)

// A script that was paused and then fails leaves the player's windows open,
// and the buttons it waited for as they were; one that ends closes a dialogue.
// Engine-TS does not get to closing after an error, because ScriptState.ABORTED
// is the number that Player.executeScript takes for "no protected access".
func TestPausedScript_WindowsAfterItsEnd(t *testing.T) {
	for _, tc := range []struct {
		name  string
		last  script.Opcode
		state int
		close bool
	}{
		{"ends", script.OpReturn, modalStateNone, true},
		{"fails", script.OpPOpHeld, modalStateSide | modalStateTut, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newTestServer(t)
			p, _ := newTestPlayer(t)
			p.client.server = s
			sf := &script.ScriptFile{
				Name:           "[proc,waits]",
				Opcodes:        []script.Opcode{script.OpPushConstantInt, script.OpPDelay, tc.last},
				IntOperands:    []int32{0, 0, 0},
				StringOperands: []string{"", "", ""},
			}
			s.runScript(sf, p, nil, script.TriggerProc, true, nil, nil)
			if p.activeScript == nil || !p.delayed {
				t.Fatal("the script is not paused on the player")
			}
			p.modalState = modalStateSide | modalStateTut
			p.modalSide, p.modalTutorial = 100, 200
			p.resumeButtons = []int{300}
			p.refreshModalClose = false

			s.currentTick = p.delayedUntil
			s.resumePlayerScript(p)

			if p.activeScript != nil {
				t.Error("a script is still paused on the player")
			}
			if p.modalState != tc.state || p.refreshModalClose != tc.close {
				t.Errorf("open windows %b, told to close %v; want %b, %v", p.modalState, p.refreshModalClose, tc.state, tc.close)
			}
			if kept := slices.Equal(p.resumeButtons, []int{300}); kept == tc.close {
				t.Errorf("resume buttons: %v", p.resumeButtons)
			}
			if p.protect {
				t.Error("the player is still protected")
			}
		})
	}
}
