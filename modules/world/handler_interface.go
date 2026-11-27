package world

import (
	"github.com/zsrv/goscape/pkg/objtype"
	"github.com/zsrv/goscape/pkg/script"
)

// designBodyColorCount holds the number of valid color values per body-part
// slot. Mirrors the lengths of TS Player.DESIGN_BODY_COLORS
// (Engine-TS/src/engine/entity/Player.ts:102-108).
var designBodyColorCount = [5]int{12, 16, 16, 6, 8}

// lookupComponent returns the registered component for id, or nil if
// the registry is unloaded or the id is out of range. Mirrors TS
// Component.get (Component.ts:252-254) which reads sparse-array slots
// returning undefined on miss.
func (s *Server) lookupComponent(id int) *objtype.ComponentType {
	if s.componentTypes == nil || id < 0 || id >= len(s.componentTypes.Configs) {
		return nil
	}
	return s.componentTypes.Configs[id]
}

// handleIfButton handles client opcode 155 (IF_BUTTON).
// Body: u16 component-id.
//
// Gates per TS IfButtonHandler.ts:14-22:
//   - Component must be registered AND have buttonType != NO_BUTTON
//   - Component must be IsComponentVisible to the player
//
// On pass, sets lastCom and either resumes a PauseButton-suspended script
// or fires [if_button,<comId>]. The trigger fires with protect = !root.Overlay
// (root = rootLayer's component).
func (s *Server) handleIfButton(p *Player, payload []byte) (bool, error) {
	if len(payload) < 2 {
		return false, nil
	}
	comId := int(uint16(payload[0])<<8 | uint16(payload[1]))

	com := s.lookupComponent(comId)
	if com == nil || com.ButtonType == objtype.ButtonNone {
		return false, nil // IfButtonHandler.ts:17
	}
	if !p.IsComponentVisible(com) {
		return false, nil // IfButtonHandler.ts:20
	}

	p.lastCom = comId

	for _, b := range p.resumeButtons {
		if b == comId {
			if p.activeScript != nil && p.activeScript.Execution == script.PauseButton {
				p.activeScript.Execution = script.Running
				s.resumeOrFinish(p.activeScript, p)
			}
			// A resume button is accepted whether or not a script was
			// paused on it (IfButtonHandler.ts:25-28 → :40).
			return true, nil
		}
	}

	if s.scriptProvider == nil {
		return true, nil
	}
	sf := s.scriptProvider.GetByTriggerSpecific(script.TriggerIfButton, comId, -1)
	if sf == nil {
		// TS IfButtonHandler.ts:35-37.
		s.debugNoTrigger(p, script.TriggerIfButton, com.ComName)
		return true, nil
	}
	root := s.lookupComponent(com.RootLayer)
	protect := root == nil || !root.Overlay
	s.runScript(sf, p, nil, script.TriggerIfButton, protect, nil, nil)
	return true, nil
}

// debugNoTrigger is the arm six TS packet handlers share for an input that no
// script answers:
//
//	if (script) {
//	    player.executeScript(...);
//	} else if (Environment.NODE_DEBUG) {
//	    player.messageGame(`No trigger for [${trigger},${subject}]`);
//	}
//
// (IfButtonHandler.ts:35-37, InvButtonHandler.ts:56-58, InvButtonDHandler.ts:
// 53-55, OpHeldHandler.ts:71-73, OpHeldTHandler.ts:67-69, OpHeldUHandler.ts:
// 122-124 @e1dea19f). On a debug world the player — a developer — is told
// which trigger the content is missing; on any other, nothing. The name is
// the lower-cased trigger (ServerTriggerType.toString) and the subject the
// component's or obj's debug name.
func (s *Server) debugNoTrigger(p *Player, trigger script.ServerTriggerType, subject string) {
	if s.cfg.NodeDebug {
		p.MessageGame("No trigger for [" + trigger.String() + "," + subject + "]")
	}
}

// handleIdkSaveDesign handles client opcode 52 (IDK_SAVEDESIGN).
// Body: u8 gender | u8[7] idkit (255 → -1) | u8[5] color.
//
// Validates allowDesign, gender ≤ 1, idk disable+type (via IdkType registry),
// and color ranges. On pass: updates p.gender/body/colors and calls
// SetAppearanceInv to flag MaskAppearance.
// Mirrors TS IdkSaveDesignHandler.ts:7-38.
func (s *Server) handleIdkSaveDesign(p *Player, payload []byte) (bool, error) {
	if len(payload) < 13 {
		return false, nil
	}
	if !p.allowDesign {
		return false, nil
	}

	gender := int(payload[0])
	if gender > 1 {
		return false, nil
	}

	var idkit [7]int
	for i := range 7 {
		v := int(payload[1+i])
		if v == 255 {
			v = -1
		}
		idkit[i] = v
	}

	// IdkType validation — mirrors TS IdkSaveDesignHandler.ts:18-35.
	// TS calls IdkType.get(idkit[i]) which returns falsy when the
	// registry has no entry for that id — the `!idk` arm then drops
	// the design. net-client-h-social-5: goscape pre-fix wrapped the
	// loop in `if s.idkTypes != nil`, silently accepting any design
	// when the registry hadn't been populated (the TS-unsafe inverse
	// of "always validate"). Threading through a nil-safe configs
	// slice keeps the nil-registry rejection equivalent to TS's
	// IdkType.get → undefined → !idk.
	var configs []*objtype.IdkType
	if s.idkTypes != nil {
		configs = s.idkTypes.Configs
	}
	for i := range 7 {
		typ := i + gender*7
		if typ == 8 && idkit[i] == -1 { // female jaw exception (TS L25-28)
			continue
		}
		if idkit[i] < 0 || idkit[i] >= len(configs) {
			return false, nil
		}
		idk := configs[idkit[i]]
		if idk.Disable || idk.Type != typ {
			return false, nil
		}
	}

	var color [5]int
	for i := range 5 {
		color[i] = int(payload[8+i])
	}

	for i, c := range color {
		if c >= designBodyColorCount[i] {
			return false, nil
		}
	}

	p.gender = gender
	p.body = idkit
	p.colors = color
	p.SetAppearanceInv(p.appearanceInv)
	return true, nil
}

// handleTutClickSide handles client opcode 175 (TUT_CLICKSIDE).
// Body: u8 sidebar tab index. Fires [tutorial] if tab is in [0,13].
// Mirrors TS TutClickSideHandler.ts.
func (s *Server) handleTutClickSide(p *Player, payload []byte) (bool, error) {
	if len(payload) < 1 {
		return false, nil
	}
	tab := int(payload[0])
	if tab < 0 || tab > 13 { // tab < 0 unreachable (byte→int ≥ 0); preserved from TS source
		return false, nil
	}
	sf := s.scriptProvider.GetByTriggerSpecific(script.TriggerTutorial, -1, -1)
	s.runScript(sf, p, nil, script.TriggerTutorial, true, nil, nil)
	return true, nil
}
