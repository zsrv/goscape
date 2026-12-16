package script

// checkedPointers: the opcodes whose handler Engine-TS wraps in
// checkedHandler(pointer, handler) at this pin (3c16994c), with the pointer
// the wrapper tests for operand 0 and operand 1 (ScriptPointer.ts:35-56;
// the handler tables of InvOps.ts, LocOps.ts, NpcOps.ts, PlayerOps.ts — READ,
// and held by the handler vectors, which call every opcode with nothing
// bound). NPC_HEROPOINTS is wrapped in [ActivePlayer, ActiveNpc, ActiveNpc2]
// (NpcOps.ts:427).
var checkedPointers = func() map[Opcode][2]Pointer {
	m := map[Opcode][2]Pointer{}
	add := func(pair [2]Pointer, names ...string) {
		for _, name := range names {
			op, ok := ScriptOpcodeMap[name]
			if !ok {
				panic("checkedPointers: no opcode " + name)
			}
			m[op] = pair
		}
	}
	// InvOps.ts: checkedHandler(ActivePlayer, ...)
	add([2]Pointer{PtrActivePlayer, PtrActivePlayer2},
		"INV_ADD", "INV_CHANGESLOT", "INV_CLEAR", "INV_DEL", "INV_DELSLOT", "INV_DROPITEM",
		"INV_DROPITEM_DELAYED", "INV_DROPSLOT", "INV_FREESPACE", "INV_GETNUM", "INV_GETOBJ", "INV_ITEMSPACE",
		"INV_ITEMSPACE2", "INV_MOVEFROMSLOT", "INV_MOVETOSLOT", "BOTH_MOVEINV", "INV_MOVEITEM", "INV_MOVEITEM_CERT",
		"INV_MOVEITEM_UNCERT", "INV_SETSLOT", "INV_TOTAL", "INV_TOTALCAT", "INV_TRANSMIT", "INVOTHER_TRANSMIT",
		"INV_STOPTRANSMIT", "BOTH_DROPSLOT", "INV_DROPALL", "INV_TOTALPARAM", "INV_TOTALPARAM_STACK",
	)
	// PlayerOps.ts: checkedHandler(ActivePlayer, ...)
	add([2]Pointer{PtrActivePlayer, PtrActivePlayer2},
		"STRONGQUEUE", "STRONGQUEUE*", "WEAKQUEUE", "WEAKQUEUE*", "QUEUE", "QUEUE*",
		"LONGQUEUE", "LONGQUEUE*", "ANIM", "BUFFER_FULL", "BUILDAPPEARANCE", "CAM_LOOKAT",
		"CAM_MOVETO", "CAM_SHAKE", "CAM_RESET", "COORD", "DISPLAYNAME", "FACESQUARE",
		"IF_CLOSE", "MES", "NAME", "SAY", "SOUND_SYNTH", "STAFFMODLEVEL",
		"STAT", "STAT_BASE", "STAT_ADD", "STAT_SUB", "STAT_BOOST", "STAT_DRAIN",
		"STAT_RANDOM", "SPOTANIM_PL", "STAT_HEAL", "UID", "IF_SETCOLOUR", "IF_OPENCHAT",
		"IF_OPENMAIN_SIDE", "IF_SETHIDE", "IF_SETOBJECT", "IF_SETTABACTIVE", "IF_SETMODEL", "TUT_FLASH",
		"IF_SETANIM", "IF_SETTAB", "IF_OPENMAIN", "IF_OPENOVERLAY", "TUT_OPEN", "IF_OPENSIDE",
		"IF_SETPLAYERHEAD", "IF_SETTEXT", "IF_SETNPCHEAD", "IF_SETPOSITION", "IF_SETSCROLLPOS", "STAT_ADVANCE", "IF_SETRESUMEBUTTONS",
		"TEXT_GENDER", "SOFTTIMER", "CLEARSOFTTIMER", "SETTIMER", "CLEARTIMER", "GETTIMER",
		"FINDHERO", "BOTH_HEROPOINTS", "RUNENERGY", "SESSION_LOG", "WEALTH_EVENT", "PLAYERMEMBER",
	)
	// PlayerOps.ts: checkedHandler(ProtectedActivePlayer, ...)
	add([2]Pointer{PtrProtectedActivePlayer, PtrProtectedActivePlayer2},
		"P_APRANGE", "P_ARRIVEDELAY", "P_COUNTDIALOG", "P_DELAY", "P_OPHELD", "P_OPLOC",
		"P_OPNPC", "P_OPNPCT", "P_PAUSEBUTTON", "P_STOPACTION", "P_CLEARPENDINGACTION", "P_TELEJUMP",
		"P_TELEPORT", "P_WALK", "P_LOGOUT", "P_PREVENTLOGOUT", "P_EXACTMOVE", "P_LOCMERGE",
		"P_OPOBJ", "P_OPPLAYER", "P_OPPLAYERT", "P_ANIMPROTECT", "WEIGHT", "P_RUN",
	)
	// NpcOps.ts: checkedHandler(ActiveNpc, ...)
	add([2]Pointer{PtrActiveNpc, PtrActiveNpc2},
		"NPC_ANIM", "NPC_BASESTAT", "NPC_CATEGORY", "NPC_COORD", "NPC_DEL", "NPC_DELAY",
		"NPC_FACESQUARE", "NPC_FINDHERO", "NPC_PARAM", "NPC_QUEUE", "NPC_RANGE", "NPC_SAY",
		"NPC_SETHUNT", "NPC_SETHUNTMODE", "NPC_SETMODE", "NPC_STAT", "NPC_STATHEAL", "NPC_TYPE",
		"NPC_DAMAGE", "NPC_NAME", "NPC_UID", "NPC_SETTIMER", "SPOTANIM_NPC", "NPC_TELE",
		"NPC_WALK", "NPC_CHANGETYPE", "NPC_CHANGETYPE_KEEPALL", "NPC_GETMODE", "NPC_WALKTRIGGER", "NPC_STATADD",
		"NPC_STATSUB", "NPC_ATTACKRANGE", "NPC_HASOP", "NPC_ARRIVEDELAY", "NPC_INRANGE",
	)
	// LocOps.ts: checkedHandler(ActiveLoc, ...)
	add([2]Pointer{PtrActiveLoc, PtrActiveLoc2},
		"LOC_ANGLE", "LOC_ANIM", "LOC_CATEGORY", "LOC_CHANGE", "LOC_COORD", "LOC_DEL",
		"LOC_PARAM", "LOC_TYPE", "LOC_NAME", "LOC_SHAPE",
	)
	add([2]Pointer{PtrActivePlayer, PtrActiveNpc}, "NPC_HEROPOINTS")
	return m
}()
