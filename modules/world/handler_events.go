package world

import (
	"github.com/zsrv/goscape/pkg/io/packet"
)

// 254 client event packets. The windowed EVENT_TRACKING upload was
// replaced upstream by four discrete event packets appended into the
// InputTracking accumulation buffer (see input_tracking.go). Each
// handler is a thin decode+dispatch mirroring its one-line TS handler
// (`player.input.<method>(message)`); all recording gates (Active,
// overflow flush) live in InputTracking. The login reply's third byte
// (=1) is what tells the 254 client to send these events.

// handleEventMouseClick handles EVENT_MOUSE_CLICK (opcode 234, 4
// bytes). Decode per TS EventMouseClickDecoder.ts @43e02957: info = g4.
// Dispatch per EventMouseClickHandler.ts: player.input.mouseClick.
func handleEventMouseClick(p *Player, payload []byte) (bool, error) {
	if p.input == nil {
		return false, nil
	}
	buf := packet.NewPacket(payload)
	p.input.MouseClick(buf.G4())
	return true, nil
}

// handleEventMouseMove handles EVENT_MOUSE_MOVE (opcode 232, 1-byte
// length prefix). Decode per TS EventMouseMoveDecoder.ts @43e02957:
// data = the remaining payload bytes (gdata of len). Dispatch per
// EventMouseMoveHandler.ts: player.input.mouseMove.
func handleEventMouseMove(p *Player, payload []byte) (bool, error) {
	if p.input == nil {
		return false, nil
	}
	p.input.MouseMove(payload)
	return true, nil
}

// handleEventAppletFocus handles EVENT_APPLET_FOCUS (opcode 8, 1 byte).
// Decode per TS EventAppletFocusDecoder.ts @43e02957: focus = g1.
// Dispatch per EventAppletFocusHandler.ts: player.input.appletFocus.
func handleEventAppletFocus(p *Player, payload []byte) (bool, error) {
	if p.input == nil {
		return false, nil
	}
	buf := packet.NewPacket(payload)
	p.input.AppletFocus(buf.G1())
	return true, nil
}

// handleEventCameraPosition handles EVENT_CAMERA_POSITION (opcode 91,
// 4 bytes). Decode per TS EventCameraPositionDecoder.ts @43e02957:
// pitch = g2, yaw = g2. Dispatch per EventCameraPositionHandler.ts:
// player.input.cameraPosition.
func handleEventCameraPosition(p *Player, payload []byte) (bool, error) {
	if p.input == nil {
		return false, nil
	}
	buf := packet.NewPacket(payload)
	pitch := buf.G2()
	yaw := buf.G2()
	p.input.CameraPosition(pitch, yaw)
	return true, nil
}
