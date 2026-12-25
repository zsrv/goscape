package client

import "testing"

// TestClientProt289 pins the full 289 client opcode table against the TS
// ClientGameProt.ts contract at the 289 pin (d27dc320). All 82 entries must
// be present with correct opcode, name, size, and category. 289 renumbers
// every client->server opcode but MAP_BUILD_COMPLETE; packets and sizes are
// those of 274.
// Categories: the TS ctor is (id, length) only — categories come from the
// model files (CLIENT_EVENT for the EVENT_* split packets per
// model/EventMouseClick.ts etc.); MAP_BUILD_COMPLETE has no TS model
// (ClientEvent by precedent).
func TestClientProt289(t *testing.T) {
	type row struct {
		opcode   uint8
		name     string
		size     int
		category int
	}

	c := CategoryClientEvent
	u := CategoryUserEvent

	want := []row{
		{OpcNoTimeout, "NO_TIMEOUT", 0, c},

		{OpcIdleTimer, "IDLE_TIMER", 0, c},
		{OpcEventMouseClick, "EVENT_MOUSE_CLICK", 4, c},
		{OpcEventMouseMove, "EVENT_MOUSE_MOVE", -1, c},
		{OpcEventAppletFocus, "EVENT_APPLET_FOCUS", 1, c},
		{OpcEventCameraPosition, "EVENT_CAMERA_POSITION", 4, c},

		{OpcAnticheatOplogic1, "ANTICHEAT_OPLOGIC1", 4, c},
		{OpcAnticheatOplogic2, "ANTICHEAT_OPLOGIC2", 2, c},
		{OpcAnticheatOplogic3, "ANTICHEAT_OPLOGIC3", 4, c},
		{OpcAnticheatOplogic4, "ANTICHEAT_OPLOGIC4", 1, c},
		{OpcAnticheatOplogic5, "ANTICHEAT_OPLOGIC5", 1, c},
		{OpcAnticheatOplogic6, "ANTICHEAT_OPLOGIC6", 2, c},
		{OpcAnticheatOplogic7, "ANTICHEAT_OPLOGIC7", 4, c},
		{OpcAnticheatOplogic8, "ANTICHEAT_OPLOGIC8", 1, c},
		{OpcAnticheatOplogic9, "ANTICHEAT_OPLOGIC9", 3, c},

		{OpcAnticheatCyclelogic1, "ANTICHEAT_CYCLELOGIC1", -1, c},
		{OpcAnticheatCyclelogic2, "ANTICHEAT_CYCLELOGIC2", -1, c},
		{OpcAnticheatCyclelogic3, "ANTICHEAT_CYCLELOGIC3", 1, c},
		{OpcAnticheatCyclelogic4, "ANTICHEAT_CYCLELOGIC4", 1, c},
		{OpcAnticheatCyclelogic5, "ANTICHEAT_CYCLELOGIC5", 0, c},
		{OpcAnticheatCyclelogic6, "ANTICHEAT_CYCLELOGIC6", 1, c},
		{OpcAnticheatCyclelogic7, "ANTICHEAT_CYCLELOGIC7", 0, c},

		{OpcOpObj1, "OPOBJ1", 6, u},
		{OpcOpObj2, "OPOBJ2", 6, u},
		{OpcOpObj3, "OPOBJ3", 6, u},
		{OpcOpObj4, "OPOBJ4", 6, u},
		{OpcOpObj5, "OPOBJ5", 6, u},
		{OpcOpObjT, "OPOBJT", 8, u},
		{OpcOpObjU, "OPOBJU", 12, u},

		{OpcOpNpc1, "OPNPC1", 2, u},
		{OpcOpNpc2, "OPNPC2", 2, u},
		{OpcOpNpc3, "OPNPC3", 2, u},
		{OpcOpNpc4, "OPNPC4", 2, u},
		{OpcOpNpc5, "OPNPC5", 2, u},
		{OpcOpNpcT, "OPNPCT", 4, u},
		{OpcOpNpcU, "OPNPCU", 8, u},

		{OpcOpLoc1, "OPLOC1", 6, u},
		{OpcOpLoc2, "OPLOC2", 6, u},
		{OpcOpLoc3, "OPLOC3", 6, u},
		{OpcOpLoc4, "OPLOC4", 6, u},
		{OpcOpLoc5, "OPLOC5", 6, u},
		{OpcOpLocT, "OPLOCT", 8, u},
		{OpcOpLocU, "OPLOCU", 12, u},

		{OpcOpPlayer1, "OPPLAYER1", 2, u},
		{OpcOpPlayer2, "OPPLAYER2", 2, u},
		{OpcOpPlayer3, "OPPLAYER3", 2, u},
		{OpcOpPlayer4, "OPPLAYER4", 2, u},
		{OpcOpPlayer5, "OPPLAYER5", 2, u},
		{OpcOpPlayerT, "OPPLAYERT", 4, u},
		{OpcOpPlayerU, "OPPLAYERU", 8, u},

		{OpcOpHeld1, "OPHELD1", 6, u},
		{OpcOpHeld2, "OPHELD2", 6, u},
		{OpcOpHeld3, "OPHELD3", 6, u},
		{OpcOpHeld4, "OPHELD4", 6, u},
		{OpcOpHeld5, "OPHELD5", 6, u},
		{OpcOpHeldT, "OPHELDT", 8, u},
		{OpcOpHeldU, "OPHELDU", 12, u},

		{OpcInvButton1, "INV_BUTTON1", 6, u},
		{OpcInvButton2, "INV_BUTTON2", 6, u},
		{OpcInvButton3, "INV_BUTTON3", 6, u},
		{OpcInvButton4, "INV_BUTTON4", 6, u},
		{OpcInvButton5, "INV_BUTTON5", 6, u},

		{OpcIfButton, "IF_BUTTON", 2, u},
		{OpcResumePauseButton, "RESUME_PAUSEBUTTON", 2, u},
		{OpcCloseModal, "CLOSE_MODAL", 0, u},
		{OpcResumePCountdialog, "RESUME_P_COUNTDIALOG", 4, u},
		{OpcTutorialClickSide, "TUTORIAL_CLICKSIDE", 1, u},

		{OpcMapBuildComplete, "MAP_BUILD_COMPLETE", 0, c},
		{OpcMoveOpClick, "MOVE_OPCLICK", -1, u},
		{OpcReportAbuse, "REPORT_ABUSE", 10, u},
		{OpcMoveMinimapClick, "MOVE_MINIMAPCLICK", -1, u},
		{OpcInvButtonD, "INV_BUTTOND", 7, u},
		{OpcIgnorelistDel, "IGNORELIST_DEL", 8, u},
		{OpcIgnorelistAdd, "IGNORELIST_ADD", 8, u},
		{OpcIfPlayerDesign, "IF_PLAYERDESIGN", 13, u},
		{OpcChatSetmode, "CHAT_SETMODE", 3, u},
		{OpcMessagePrivate, "MESSAGE_PRIVATE", -1, u},
		{OpcFriendlistDel, "FRIENDLIST_DEL", 8, u},
		{OpcFriendlistAdd, "FRIENDLIST_ADD", 8, u},
		{OpcClientCheat, "CLIENT_CHEAT", -1, u},
		{OpcMessagePublic, "MESSAGE_PUBLIC", -1, u},
		{OpcMoveGameClick, "MOVE_GAMECLICK", -1, u},
	}

	// Pin the exact 289 wire opcode for every row (constants alone would let
	// a const+table double-swap pass).
	wantOpcode := map[string]uint8{
		"NO_TIMEOUT": 181,

		"IDLE_TIMER":            145,
		"EVENT_MOUSE_CLICK":     224,
		"EVENT_MOUSE_MOVE":      229,
		"EVENT_APPLET_FOCUS":    149,
		"EVENT_CAMERA_POSITION": 193,

		"ANTICHEAT_OPLOGIC1": 195,
		"ANTICHEAT_OPLOGIC2": 81,
		"ANTICHEAT_OPLOGIC3": 122,
		"ANTICHEAT_OPLOGIC4": 49,
		"ANTICHEAT_OPLOGIC5": 46,
		"ANTICHEAT_OPLOGIC6": 73,
		"ANTICHEAT_OPLOGIC7": 133,
		"ANTICHEAT_OPLOGIC8": 168,
		"ANTICHEAT_OPLOGIC9": 88,

		"ANTICHEAT_CYCLELOGIC1": 130,
		"ANTICHEAT_CYCLELOGIC2": 154,
		"ANTICHEAT_CYCLELOGIC3": 125,
		"ANTICHEAT_CYCLELOGIC4": 137,
		"ANTICHEAT_CYCLELOGIC5": 85,
		"ANTICHEAT_CYCLELOGIC6": 255,
		"ANTICHEAT_CYCLELOGIC7": 232,

		"OPOBJ1": 97,
		"OPOBJ2": 4,
		"OPOBJ3": 110,
		"OPOBJ4": 147,
		"OPOBJ5": 22,
		"OPOBJT": 241,
		"OPOBJU": 55,

		"OPNPC1": 252,
		"OPNPC2": 21,
		"OPNPC3": 178,
		"OPNPC4": 30,
		"OPNPC5": 247,
		"OPNPCT": 108,
		"OPNPCU": 160,

		"OPLOC1": 10,
		"OPLOC2": 45,
		"OPLOC3": 196,
		"OPLOC4": 53,
		"OPLOC5": 126,
		"OPLOCT": 218,
		"OPLOCU": 184,

		"OPPLAYER1": 220,
		"OPPLAYER2": 51,
		"OPPLAYER3": 13,
		"OPPLAYER4": 189,
		"OPPLAYER5": 69,
		"OPPLAYERT": 138,
		"OPPLAYERU": 16,

		"OPHELD1": 76,
		"OPHELD2": 177,
		"OPHELD3": 40,
		"OPHELD4": 191,
		"OPHELD5": 79,
		"OPHELDT": 112,
		"OPHELDU": 200,

		"INV_BUTTON1": 44,
		"INV_BUTTON2": 111,
		"INV_BUTTON3": 124,
		"INV_BUTTON4": 248,
		"INV_BUTTON5": 227,

		"IF_BUTTON":            86,
		"RESUME_PAUSEBUTTON":   166,
		"CLOSE_MODAL":          93,
		"RESUME_P_COUNTDIALOG": 180,
		"TUTORIAL_CLICKSIDE":   146,

		"MAP_BUILD_COMPLETE": 214,
		"MOVE_OPCLICK":       67,
		"REPORT_ABUSE":       94,
		"MOVE_MINIMAPCLICK":  236,
		"INV_BUTTOND":        253,
		"IGNORELIST_DEL":     251,
		"IGNORELIST_ADD":     192,
		"IF_PLAYERDESIGN":    27,
		"CHAT_SETMODE":       161,
		"MESSAGE_PRIVATE":    107,
		"FRIENDLIST_DEL":     203,
		"FRIENDLIST_ADD":     235,
		"CLIENT_CHEAT":       34,
		"MESSAGE_PUBLIC":     156,
		"MOVE_GAMECLICK":     234,
	}
	if len(wantOpcode) != len(want) {
		t.Fatalf("wantOpcode has %d entries, want rows = %d", len(wantOpcode), len(want))
	}

	// Verify each expected row.
	for _, w := range want {
		if wire, ok := wantOpcode[w.name]; !ok {
			t.Errorf("%s: missing wire-opcode pin", w.name)
		} else if wire != w.opcode {
			t.Errorf("%s: opcode constant = %d, want wire value %d (TS 289 pin)", w.name, w.opcode, wire)
		}
		op := Ops[w.opcode]
		if op.Name != w.name {
			t.Errorf("Ops[%d].Name = %q, want %q", w.opcode, op.Name, w.name)
		}
		if op.PayloadSize != w.size {
			t.Errorf("Ops[%d] (%s): PayloadSize = %d, want %d", w.opcode, w.name, op.PayloadSize, w.size)
		}
		if op.Category != w.category {
			t.Errorf("Ops[%d] (%s): Category = %d, want %d", w.opcode, w.name, op.Category, w.category)
		}
	}

	// Count non-empty entries; must equal exactly 82.
	count := 0
	for i := range Ops {
		if Ops[i].Name != "" {
			count++
		}
	}
	if count != 82 {
		t.Errorf("Ops non-empty count = %d, want 82 (stale entries or missing 289 entries)", count)
	}

	// Names removed/renamed before 289 must not appear anywhere in the table.
	oldNames := map[string]bool{
		"REBUILD_GETMAPS": true, // removed at 244
		"IDK_SAVEDESIGN":  true, // renamed at 244 (IF_PLAYERDESIGN)
		"TUT_CLICKSIDE":   true, // renamed at 244 (TUTORIAL_CLICKSIDE)
		"EVENT_TRACKING":  true, // deleted at 274 (no replacement)
	}
	for i := range Ops {
		if oldNames[Ops[i].Name] {
			t.Errorf("Ops[%d].Name = %q: pre-289 name must not appear in 289 table", i, Ops[i].Name)
		}
	}
}
