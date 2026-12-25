package server

import "testing"

// TestServerProt289Table pins every server opcode/size against the 289 TS
// contract (Engine-TS@d27dc320 ServerGameProt.ts + ServerGameZoneProt.ts).
//
// The four DATA_* packets were removed at 244 (maps move to engine
// OnDemand in Bundle 3); their vars and senders are deleted.
// FRIENDLIST_LOADED and SET_PLAYER_OP are new at 254.
// MINIMAP_TOGGLE is new at 274; ENABLE_TRACKING/FINISH_TRACKING were
// deleted at 274 (rows absent from ServerGameProt.ts @dee467c8).
func TestServerProt289Table(t *testing.T) {
	cases := []struct {
		name   string
		op     Op
		opcode byte
		size   int
	}{
		// interfaces
		{"IF_OPENCHAT", OpIfOpenChat, 81, 2},
		{"IF_OPENMAIN_SIDE", OpIfOpenMainSide, 55, 4},
		{"IF_CLOSE", OpIfClose, 23, 0},
		{"IF_SETTAB", OpIfSetTab, 63, 3},
		{"IF_SETTAB_ACTIVE", OpIfSetTabActive, 189, 1},
		{"IF_OPENMAIN", OpIfOpenMain, 119, 2},
		{"IF_OPENSIDE", OpIfOpenSide, 252, 2},
		{"IF_OPENOVERLAY", OpIfOpenOverlay, 127, 2},
		// interface setters
		{"IF_SETCOLOUR", OpIfSetColour, 160, 4},
		{"IF_SETHIDE", OpIfSetHide, 138, 3},
		{"IF_SETOBJECT", OpIfSetObject, 18, 6},
		{"IF_SETMODEL", OpIfSetModel, 222, 4},
		// IF_SETRECOL absent from ServerGameProt.ts @dee467c8 — removed at 244;
		// encoder/model deleted upstream; see docs/PORTING.md §B2/§B4.
		{"IF_SETANIM", OpIfSetAnim, 211, 4},
		{"IF_SETPLAYERHEAD", OpIfSetPlayerHead, 30, 2},
		{"IF_SETTEXT", OpIfSetText, 59, -2},
		{"IF_SETNPCHEAD", OpIfSetNpcHead, 244, 4},
		{"IF_SETPOSITION", OpIfSetPosition, 79, 6},
		{"IF_SETSCROLLPOS", OpIfSetScrollPos, 184, 4}, // new in 245.2
		// tutorial area
		{"TUT_FLASH", OpTutFlash, 181, 1},
		{"TUT_OPEN", OpTutOpen, 12, 2},
		// inventory
		{"UPDATE_INV_STOP_TRANSMIT", OpUpdateInvStopTransmit, 28, 2},
		{"UPDATE_INV_FULL", OpUpdateInvFull, 107, -2},
		{"UPDATE_INV_PARTIAL", OpUpdateInvPartial, 76, -2},
		// camera
		{"CAM_LOOKAT", OpCamLookAt, 82, 6},
		{"CAM_SHAKE", OpCamShake, 208, 4},
		{"CAM_MOVETO", OpCamMoveTo, 73, 6},
		{"CAM_RESET", OpCamReset, 133, 0},
		// entity updates
		{"NPC_INFO", OpNpcInfo, 65, -2},
		{"PLAYER_INFO", OpPlayerInfo, 188, -2},
		// ENABLE_TRACKING / FINISH_TRACKING deleted at 274 — rows absent
		// from ServerGameProt.ts @dee467c8.
		// social
		{"FRIENDLIST_LOADED", OpFriendlistLoaded, 235, 1}, // new in 254
		{"MESSAGE_GAME", OpMessageGame, 196, -1},
		{"UPDATE_IGNORELIST", OpUpdateIgnoreList, 47, -2},
		{"CHAT_FILTER_SETTINGS", OpChatFilterSettings, 13, 3},
		{"MESSAGE_PRIVATE", OpMessagePrivate, 243, -1},
		{"UPDATE_FRIENDLIST", OpUpdateFriendList, 168, 9},
		// misc
		{"UNSET_MAP_FLAG", OpUnsetMapFlag, 164, 0},
		{"UPDATE_RUNWEIGHT", OpUpdateRunWeight, 46, 2},
		{"HINT_ARROW", OpHintArrow, 115, 6},
		{"UPDATE_REBOOT_TIMER", OpUpdateRebootTimer, 204, 2},
		{"UPDATE_STAT", OpUpdateStat, 154, 6},
		{"UPDATE_RUNENERGY", OpUpdateRunEnergy, 195, 1},
		{"RESET_ANIMS", OpResetAnims, 201, 0},
		{"LOGOUT", OpLogout, 121, 0},
		{"P_COUNTDIALOG", OpPCountDialog, 35, 0},
		{"SET_MULTIWAY", OpSetMultiway, 247, 1},
		{"SET_PLAYER_OP", OpSetPlayerOp, 21, -1},    // new in 254
		{"MINIMAP_TOGGLE", OpMinimapToggle, 136, 1}, // new in 274
		// varps
		{"VARP_SMALL", OpVarpSmall, 75, 3},
		{"VARP_LARGE", OpVarpLarge, 97, 6},
		{"RESET_CLIENT_VARCACHE", OpResetClientVarCache, 172, 0},
		// audio (non-deferred)
		{"SYNTH_SOUND", OpSynthSound, 177, 5},
		// zone outer
		{"UPDATE_ZONE_PARTIAL_FOLLOWS", OpUpdateZonePartialFollows, 155, 2},
		{"UPDATE_ZONE_FULL_FOLLOWS", OpUpdateZoneFullFollows, 144, 2},
		{"UPDATE_ZONE_PARTIAL_ENCLOSED", OpUpdateZonePartialEnclosed, 112, -2},
		// zone nested (ServerGameZoneProt.ts 289)
		{"LOC_MERGE", OpLocMerge, 83, 14},
		{"LOC_ANIM", OpLocAnim, 106, 4},
		{"OBJ_DEL", OpObjDel, 71, 3},
		{"OBJ_REVEAL", OpObjReveal, 176, 7},
		{"LOC_ADD_CHANGE", OpLocAddChange, 90, 4},
		{"MAP_PROJANIM", OpMapProjAnim, 87, 15},
		{"LOC_DEL", OpLocDel, 194, 2},
		{"OBJ_COUNT", OpObjCount, 117, 7},
		{"MAP_ANIM", OpMapAnim, 233, 6},
		{"OBJ_ADD", OpObjAdd, 60, 5},

		// TS ServerGameProt.ts (289): UPDATE_PID=120/3
		{"UPDATE_PID", OpUpdatePid, 120, 3},
		// TS ServerGameProt.ts (289): LAST_LOGIN_INFO=253/10
		{"LAST_LOGIN_INFO", OpLastLoginInfo, 253, 10},
		// TS ServerGameProt.ts (289): REBUILD_NORMAL=219/4
		{"REBUILD_NORMAL", OpRebuildNormal, 219, 4},
		// TS ServerGameProt.ts (289): MIDI_SONG=187/2
		{"MIDI_SONG", OpMidiSong, 187, 2},
		// TS ServerGameProt.ts (289): MIDI_JINGLE=29/4
		{"MIDI_JINGLE", OpMidiJingle, 29, 4},
	}
	for _, tc := range cases {
		if tc.op.Opcode != tc.opcode {
			t.Errorf("%s: Opcode = %d, want %d", tc.name, tc.op.Opcode, tc.opcode)
		}
		if tc.op.PayloadSize != tc.size {
			t.Errorf("%s: PayloadSize = %d, want %d", tc.name, tc.op.PayloadSize, tc.size)
		}
	}
	// An op declared in the var block but omitted from AllOps() would be
	// invisible to external decoders; anchor the registry size to the table.
	if got := len(AllOps()); got != len(cases) {
		t.Errorf("AllOps len = %d, want %d (missing or duplicate entry)", got, len(cases))
	}
}

func TestServerOpValues(t *testing.T) {
	cases := []struct {
		op     Op
		opcode byte
		size   int
	}{
		{OpIfClose, 23, 0},
		{OpIfOpenMain, 119, 2},
		{OpIfOpenChat, 81, 2},
		{OpIfOpenSide, 252, 2},
		{OpIfOpenMainSide, 55, 4},
		{OpLogout, 121, 0},
	}
	for _, tc := range cases {
		if tc.op.Opcode != tc.opcode {
			t.Errorf("%v: Opcode = %d, want %d", tc.op, tc.op.Opcode, tc.opcode)
		}
		if tc.op.PayloadSize != tc.size {
			t.Errorf("%v: PayloadSize = %d, want %d", tc.op, tc.op.PayloadSize, tc.size)
		}
	}
}

func TestSubSpec3AOpcodes(t *testing.T) {
	cases := []struct {
		op     Op
		opcode byte
		size   int
	}{
		{OpRebuildNormal, 219, 4}, // TS ServerGameProt.ts (289): REBUILD_NORMAL=219/4
		{OpUpdateInvFull, 107, -2},
		{OpUpdateInvPartial, 76, -2},
	}
	for _, tc := range cases {
		if tc.op.Opcode != tc.opcode {
			t.Errorf("%+v: Opcode = %d, want %d", tc.op, tc.op.Opcode, tc.opcode)
		}
		if tc.op.PayloadSize != tc.size {
			t.Errorf("%+v: PayloadSize = %d, want %d", tc.op, tc.op.PayloadSize, tc.size)
		}
	}
}

func TestSubSpec3BOpcodes(t *testing.T) {
	if OpPlayerInfo.Opcode != 188 {
		t.Errorf("OpPlayerInfo.Opcode = %d, want 188", OpPlayerInfo.Opcode)
	}
	if OpPlayerInfo.PayloadSize != -2 {
		t.Errorf("OpPlayerInfo.PayloadSize = %d, want -2", OpPlayerInfo.PayloadSize)
	}
}

func TestSubSpec3COpcodes(t *testing.T) {
	if OpNpcInfo.Opcode != 65 {
		t.Errorf("OpNpcInfo.Opcode = %d, want 65", OpNpcInfo.Opcode)
	}
	if OpNpcInfo.PayloadSize != -2 {
		t.Errorf("OpNpcInfo.PayloadSize = %d, want -2", OpNpcInfo.PayloadSize)
	}
}

// TestIfSetRecolRemoved244 asserts that IF_SETRECOL is absent from
// the AllOps name table. TS 244 deletes IfSetRecolEncoder.ts + its model;
// the wire row remains absent from ServerGameProt.ts @dee467c8 as well
// (verified with grep — no IF_SETRECOL line exists at the 274 pin).
// See docs/PORTING.md §B2/§B4 for context.
func TestIfSetRecolRemoved244(t *testing.T) {
	for _, e := range AllOps() {
		if e.Name == "IF_SETRECOL" {
			t.Fatalf("IF_SETRECOL wire row still registered")
		}
	}
}

// TestTrackingOpsRemoved274 asserts that ENABLE_TRACKING and
// FINISH_TRACKING are absent from the AllOps name table. The rows are
// gone from TS ServerGameProt.ts @dee467c8 (274); the 254 table had kept
// them registered with no sender (NAI-73). Their Op vars are deleted.
func TestTrackingOpsRemoved274(t *testing.T) {
	for _, e := range AllOps() {
		if e.Name == "ENABLE_TRACKING" || e.Name == "FINISH_TRACKING" {
			t.Fatalf("%s wire row still registered — deleted at 274", e.Name)
		}
	}
}
