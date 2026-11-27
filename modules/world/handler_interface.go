package world

import (
	"slices"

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

// handleIfButton handles client opcode 39 (IF_BUTTON).
// Body: u16 component-id.
//
// Gates per TS IfButtonHandler.ts:15-22 @2e3bcf43:
//   - Component must be registered AND not buttonType NO_BUTTON (the
//     NO_BUTTON gate was dropped at 9aadcec4/244 and RE-ADDED by 7efd4827
//     in the 254 pin range): `if (typeof com === 'undefined' ||
//     com.buttonType === Component.NO_BUTTON) { return false; }` — "bad
//     client: component is not acceptable for this packet". NO_BUTTON = 0;
//     the unconfigured default is -1 in both engines, so only an explicit
//     buttontype=0 rejects.
//   - Component must be IsComponentVisible to the player.
//
// On pass, sets lastCom and either resumes a PauseButton-suspended script
// (comId in resumeButtons — TS IfButtonHandler.ts:26-29) or fires
// [if_button,<comId>]. The trigger fires with protect = !root.Overlay
// (root = rootLayer's component).
func (s *Server) handleIfButton(p *Player, payload []byte) (bool, error) {
	if len(payload) < 2 {
		return false, nil
	}
	comId := int(uint16(payload[0])<<8 | uint16(payload[1]))

	com := s.lookupComponent(comId)
	if com == nil || com.ButtonType == objtype.ButtonNone || !p.IsComponentVisible(com) {
		return false, nil
	}

	p.lastCom = comId

	if slices.Contains(p.resumeButtons, comId) {
		if p.activeScript != nil && p.activeScript.Execution == script.PauseButton {
			p.activeScript.Execution = script.Running
			s.resumeOrFinish(p.activeScript, p)
		}
		return true, nil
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
//	} else if (Environment.node.debug) {
//	    player.messageGame(`No trigger for [${trigger},${subject}]`);
//	}
//
// (IfButtonHandler.ts:35-37, InvButtonHandler.ts:55-57, InvButtonDHandler.ts:
// 53-55, OpHeldHandler.ts:69-71, OpHeldTHandler.ts:65-67, OpHeldUHandler.ts:
// 120-122 @1d25566c). On a debug world the player — a developer — is told
// which trigger the content is missing; on any other, nothing. The name is
// the lower-cased trigger (ServerTriggerType.toString) and the subject the
// component's or obj's debug name.
func (s *Server) debugNoTrigger(p *Player, trigger script.ServerTriggerType, subject string) {
	if s.cfg.NodeDebug {
		p.MessageGame("No trigger for [" + trigger.String() + "," + subject + "]")
	}
}

// handleIfPlayerDesign handles client opcode 8 (IF_PLAYERDESIGN).
// Body: u8 gender | u8[7] idkit (255 → -1) | u8[5] color.
//
// Validates allowDesign, gender ≤ 1, idk disable+type (via IdkType registry),
// and color ranges. On pass: updates p.gender/body/colors and calls
// SetAppearanceInv with the Worn inv id to flag MaskAppearance.
// Mirrors TS IfPlayerDesignHandler.ts:8-57 (9aadcec4).
func (s *Server) handleIfPlayerDesign(p *Player, payload []byte) (bool, error) {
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

	// IdkType validation — mirrors TS IfPlayerDesignHandler.ts:15-39.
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
	// 254 pin (TS IdkSaveDesignHandler.ts:55 @2e3bcf43):
	// buildAppearance(player.appearanceInv) — reverts the 244-era
	// buildAppearance(InvType.WORN). appearanceInv is already Worn at
	// login (client.go); the -1 sentinel maps to Worn in appearance.go.
	p.SetAppearanceInv(p.appearanceInv)
	return true, nil
}

// handleTutorialClickSide handles client opcode 233 (TUTORIAL_CLICKSIDE).
// Body: u8 sidebar tab index. Fires [tutorial] if tab is in [0,13].
// Mirrors TS TutorialClickSideHandler.ts (9aadcec4).
func (s *Server) handleTutorialClickSide(p *Player, payload []byte) (bool, error) {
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
