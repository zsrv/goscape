package script

import (
	"errors"
	"strings"
	"testing"

	"github.com/zsrv/goscape/pkg/objtype"
)

// mockWorld implements WorldVars for tests.
type mockWorld struct {
	ints       map[int]int32
	strings    map[int]string
	tick       int
	players    int
	mapMembers int
	// mapProduction backs MapProduction() — renamed from mapLive at 244
	// (DebugOps.ts:16-18 MAP_PRODUCTION).
	mapProduction int
	nodeID        int
	nodeProfile   string
	// NAI-127 Bundle 1: LookupPlayerByUID lookup table. Distinct from
	// the existing `players int` field (which backs PlayerCount).
	playersByUID map[int]ActivePlayer
	// hash64Lookups counts LookupPlayerByHash64 calls (FINDHERO / NPC_FINDHERO).
	hash64Lookups int
	// NAI-162 B1: MAP_INDOORS seeded return value. Default false.
	isIndoorsReturn bool
	// NAI-163 B3: AddNpcAt mock. Handler tests inject behavior via
	// addNpcAtFn (default-nil returns an error so unstubbed tests fail
	// obviously rather than silently push nil).
	addNpcAtFn func(level, x, z, typeID, duration int) (ActiveNpc, error)
	// 244 count ops (ServerOps.ts:402-417).
	totalNpcs  int
	totalZones int
	totalLocs  int
	totalObjs  int
	// 244 MAP_LAST* debug ops (DebugOps.ts:20-66): per-cycle stat snapshot.
	// Index order mirrors TS WorldStat enum (WorldStat.ts:1-14).
	lastCycleStats [12]int
	// A10 MIDI_LENGTH (ServerOps.ts:383-387 @2e3bcf43): seeded per-track
	// tick lengths. Nil map → 0 for every track.
	midiTickLengths map[int]int

	// Optional programmable answers; nil keeps the fixed defaults below.
	isMapBlockedFn func(level, x, z int) bool
	isFreeToPlayFn func(x, z int) bool
	isMultiFn      func(level, x, z int) bool
	isIndoorsFn    func(x, z, level int) bool
	npcsBySlot     map[int]ActiveNpc
}

func newMockWorld() *mockWorld {
	return &mockWorld{
		ints:    make(map[int]int32),
		strings: make(map[int]string),
	}
}

func (m *mockWorld) VarsInt(id int) int32             { return m.ints[id] }
func (m *mockWorld) SetVarsInt(id int, val int32)     { m.ints[id] = val }
func (m *mockWorld) VarsString(id int) string         { return m.strings[id] }
func (m *mockWorld) SetVarsString(id int, val string) { m.strings[id] = val }
func (m *mockWorld) CurrentTick() int                 { return m.tick }
func (m *mockWorld) PlayerCount() int                 { return m.players }
func (m *mockWorld) MapMembers() int                  { return m.mapMembers }
func (m *mockWorld) MapProduction() int               { return m.mapProduction }
func (m *mockWorld) MidiTickLength(track int) int     { return m.midiTickLengths[track] }
func (m *mockWorld) LastCycleStat(stat int) int       { return m.lastCycleStats[stat] }
func (m *mockWorld) NodeID() int                      { return m.nodeID }
func (m *mockWorld) NodeProfile() string              { return m.nodeProfile }

// NAI-35-T6: default no-op stubs for the WorldVars surface extension. Tests
// that exercise MAP_FINDSQUARE override these via mapFindSquareWorld
// (handlers_map_test.go).
func (m *mockWorld) IsMapBlocked(level, x, z int) bool {
	return m.isMapBlockedFn != nil && m.isMapBlockedFn(level, x, z)
}
func (m *mockWorld) IsFreeToPlay(x, z int) bool {
	return m.isFreeToPlayFn != nil && m.isFreeToPlayFn(x, z)
}

// NAI-120 Bundle 2A: default no-op stub. Tests exercising MAP_MULTIWAY override
// via a recorder type that wraps mockWorld.
func (m *mockWorld) IsMulti(level, x, z int) bool {
	return m.isMultiFn != nil && m.isMultiFn(level, x, z)
}

// NAI-36: default no-op stub for SPOTANIM_MAP test fixture. Real recording
// is layered on by handler-specific test types.
func (m *mockWorld) AnimMap(level, x, z, spotanim, height, delay int) {}

// NAI-150: default no-op stub for PROJANIM_* test fixture. Real recording
// is layered on by handler-specific test types (projAnimWorld in
// handlers_projanim_test.go).
func (m *mockWorld) MapProjAnim(level, srcX, srcZ, dstX, dstZ, target, spotanim, srcHeight, dstHeight, startDelay, endDelay, peak, arc int) {
}

// NAI-150: default no-op stub for PROJANIM_NPC test fixture. Returns
// nil (slot empty). Tests exercising the lookup override via
// projAnimWorld.
func (m *mockWorld) LookupNpcBySlot(slot int) ActiveNpc {
	if n, ok := m.npcsBySlot[slot]; ok {
		return n
	}
	return nil
}

// NAI-115 T2: default no-op stub for OBJ_DEL test fixture. Tests
// exercising RemoveObj override via fakeWorldRemoveObj.
func (m *mockWorld) RemoveObj(obj ActiveObj, duration int) {}

// NAI-126 Bundle 1: default no-op stub for NPC_DEL test fixture. Tests
// exercising RemoveNpc override via fakeWorldRemoveNpc.
func (m *mockWorld) RemoveNpc(npc ActiveNpc, duration int) {}

// NAI-163 B3: AddNpcAt stub. Delegates to addNpcAtFn if set; default
// returns a clear error so unstubbed call-sites surface as test errors.
func (m *mockWorld) AddNpcAt(level, x, z, typeID, duration int) (ActiveNpc, error) {
	if m.addNpcAtFn == nil {
		return nil, errors.New("mockWorld.AddNpcAt: not stubbed")
	}
	return m.addNpcAtFn(level, x, z, typeID, duration)
}

func (m *mockWorld) LookupPlayerByUID(uid int) ActivePlayer {
	if m.playersByUID == nil {
		return nil
	}
	return m.playersByUID[uid]
}

func (m *mockWorld) LookupPlayerByHash64(hash64 int) ActivePlayer {
	m.hash64Lookups++
	if m.playersByUID == nil {
		return nil
	}
	return m.playersByUID[hash64]
}

// NAI-115 T3: default no-op stub for OBJ_ADD/OBJ_ADDALL/INV_DROPSLOT
// test fixture. Tests exercising AddObj override via fakeWorldAddObj.
func (m *mockWorld) AddObj(level, x, z, typeID, count, duration, receiverID int, dropperAccountID int64) ActiveObj {
	return nil
}

func (m *mockWorld) AddObjOnDeath(level, x, z, typeID, count, duration, receiverID int, dropperAccountID int64) ActiveObj {
	return nil
}

// NAI-134: default no-op stub for INV_DROPITEM_DELAYED test fixture.
// Tests exercising EnqueueObjDelayed override via fakeWorldAddObj
// (handlers_obj_test.go).
func (m *mockWorld) EnqueueObjDelayed(level, x, z, typeID, count, duration, delay, receiverID int, dropperAccountID int64) {
}

// NAI-154: default no-op stubs for OBJ_FIND / OBJ_FINDALLZONE test
// fixtures. Tests exercising these override via fakeWorldObjFind /
// fakeWorldZoneObjs wrappers defined in handlers_obj_test.go.
func (m *mockWorld) GetObj(level, x, z, objId, receiverID int) ActiveObj {
	return nil
}

func (m *mockWorld) ZoneObjs(level, zoneX, zoneZ int) []ActiveObj {
	return nil
}

func (m *mockWorld) ZoneObjCursor(level, zoneX, zoneZ int) ZoneCursor[ActiveObj] {
	return lazySliceCursor(func() []ActiveObj { return nil })
}

// NAI-162 B1: default no-op stub for MAP_INDOORS test fixture. Tests
// exercising MAP_INDOORS override via handlers_server_test.go mockWorld
// embedding or a dedicated type.
func (m *mockWorld) IsIndoors(x, z, level int) bool {
	if m.isIndoorsFn != nil {
		return m.isIndoorsFn(x, z, level)
	}
	return m.isIndoorsReturn
}

// NAI-162 B2: default no-op stub for P_LOCMERGE test fixture. Tests
// exercising MergeLoc override via a recorder type in handlers_player_test.go.
func (m *mockWorld) MergeLoc(loc ActiveLoc, player ActivePlayer, startCycle, endCycle, south, east, north, west int) {
}

// 244 count ops (ServerOps.ts:402-417): stubs backed by the explicit fields.
func (m *mockWorld) TotalNpcs() int  { return m.totalNpcs }
func (m *mockWorld) TotalZones() int { return m.totalZones }
func (m *mockWorld) TotalLocs() int  { return m.totalLocs }
func (m *mockWorld) TotalObjs() int  { return m.totalObjs }

func TestPushVarp(t *testing.T) {
	sf := &ScriptFile{
		Name:             "push_varp",
		Opcodes:          []Opcode{OpPushVarp, OpReturn},
		IntOperands:      []int32{0x42, 0},
		StringOperands:   []string{"", ""},
		InstructionCount: 2,
	}
	mp := &mockPlayer{varps: map[int]int32{0x42: 99}}
	state := Init(sf, mp, false, nil, nil)
	if err := Execute(state); err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if got := state.PopInt(); got != 99 {
		t.Errorf("PushVarp: got %d, want 99", got)
	}
}

func TestPushVarpSecondaryBitReadsSelf2(t *testing.T) {
	// Operand bit 16 = secondary flag (TS CoreOps.ts:26): `.%var` reads the
	// SECONDARY active player (Self2), not the primary. The combat scripts
	// rely on this (`.%pk_predator1` / `.%lastcombat` read the opponent).
	sf := &ScriptFile{
		Name:             "push_varp_secondary",
		Opcodes:          []Opcode{OpPushVarp, OpReturn},
		IntOperands:      []int32{0x10042, 0}, // secondary=1, id=0x42
		StringOperands:   []string{"", ""},
		InstructionCount: 2,
	}
	primary := &mockPlayer{varps: map[int]int32{0x42: 11}}
	secondary := &mockPlayer{varps: map[int]int32{0x42: 99}}
	state := Init(sf, primary, false, nil, nil)
	state.Self2 = secondary
	state.Pointers |= PtrActivePlayer2
	if err := Execute(state); err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if got := state.PopInt(); got != 99 {
		t.Errorf("PushVarp(.%%, secondary): got %d, want 99 (Self2's varp, not primary's 11)", got)
	}
}

// TestPopVarpSecondaryBitWritesSelf2 pins that `.%var = x` writes the SECONDARY
// player — the combat-state write the PvP "already under attack" check depends
// on. Mirrors TS POP_VARP secondary (CoreOps.ts:42-43).
func TestPopVarpSecondaryBitWritesSelf2(t *testing.T) {
	sf := &ScriptFile{
		Name:             "pop_varp_secondary",
		Opcodes:          []Opcode{OpPushConstantInt, OpPopVarp, OpReturn},
		IntOperands:      []int32{55, 0x10005, 0}, // push 55; write secondary varp id=5
		StringOperands:   []string{"", "", ""},
		InstructionCount: 3,
	}
	primary := &mockPlayer{varps: map[int]int32{}}
	secondary := &mockPlayer{varps: map[int]int32{}}
	state := Init(sf, primary, false, nil, nil)
	state.Self2 = secondary
	state.Pointers |= PtrActivePlayer2
	if err := Execute(state); err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if got := secondary.varps[5]; got != 55 {
		t.Errorf("PopVarp(.%%, secondary): Self2.varp[5]=%d, want 55", got)
	}
	if got, ok := primary.varps[5]; ok {
		t.Errorf("PopVarp(.%%, secondary): primary.varp[5] should be untouched, got %d", got)
	}
}

func TestPopVarpWritesToSelf(t *testing.T) {
	sf := &ScriptFile{
		Name: "pop_varp",
		Opcodes: []Opcode{
			OpPushConstantInt, // push 77
			OpPopVarp,         // write varp 5 = 77
			OpReturn,
		},
		IntOperands:      []int32{77, 5, 0},
		StringOperands:   []string{"", "", ""},
		InstructionCount: 3,
	}
	mp := &mockPlayer{}
	state := Init(sf, mp, false, nil, nil)
	if err := Execute(state); err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if got := mp.Varp(5); got != 77 {
		t.Errorf("mp.Varp(5): got %d, want 77", got)
	}
}

func TestPushVarpRequiresActivePlayer(t *testing.T) {
	sf := &ScriptFile{
		Name:             "push_varp_noself",
		Opcodes:          []Opcode{OpPushVarp, OpReturn},
		IntOperands:      []int32{0, 0},
		StringOperands:   []string{"", ""},
		InstructionCount: 2,
	}
	state := Init(sf, nil, false, nil, nil)
	if err := Execute(state); err == nil {
		t.Fatal("Execute: want error")
	}
}

func TestPushVars(t *testing.T) {
	w := newMockWorld()
	w.SetVarsInt(7, 123)

	sf := &ScriptFile{
		Name:             "push_vars",
		Opcodes:          []Opcode{OpPushVars, OpReturn},
		IntOperands:      []int32{7, 0},
		StringOperands:   []string{"", ""},
		InstructionCount: 2,
	}
	state := Init(sf, nil, false, nil, nil)
	state.World = w
	if err := Execute(state); err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if got := state.PopInt(); got != 123 {
		t.Errorf("PushVars: got %d, want 123", got)
	}
}

func TestPopVarsWritesToWorld(t *testing.T) {
	w := newMockWorld()
	sf := &ScriptFile{
		Name: "pop_vars",
		Opcodes: []Opcode{
			OpPushConstantInt,
			OpPopVars,
			OpReturn,
		},
		IntOperands:      []int32{55, 3, 0},
		StringOperands:   []string{"", "", ""},
		InstructionCount: 3,
	}
	state := Init(sf, nil, false, nil, nil)
	state.World = w
	if err := Execute(state); err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if got := w.VarsInt(3); got != 55 {
		t.Errorf("w.VarsInt(3): got %d, want 55", got)
	}
}

// TestPushPopVars_StringType_DispatchesToStringBackend pins the h-core-3 /
// h-config-5 fix: PUSH_VARS / POP_VARS must consult Configs.VarsType(id) and
// route to World.VarsString / SetVarsString when the type is STRING. Pre-fix
// they hard-coded the int backend (VarsInt / SetVarsInt) regardless of the
// VarSharedType.Type bit, so a stock script reading a string-typed shared
// var pushed a junk int and a write silently went to the int slot — neither
// path could read or persist the string value at all.
//
// TS CoreOps.ts:257-275 branches on `varsType.type` (STRING →
// state.stringStack.push / state.popString → World.varsString /
// World.varsStringSet, else int variants). Setup: configure id=11 as STRING,
// seed World's string slot with "hello", run PUSH_VARS → expect PopString
// returns "hello". Then run POP_VARS with "world" on the string stack →
// expect World.VarsString(11) == "world".
func TestPushPopVars_StringType_DispatchesToStringBackend(t *testing.T) {
	const stringVarID = 11
	w := newMockWorld()
	w.SetVarsString(stringVarID, "hello")

	cfg := &mockConfigs{
		varss: map[int]*objtype.VarSharedType{
			stringVarID: {Type: objtype.ScriptVarTypeString},
		},
	}

	// PUSH_VARS — expect the seeded string to land on the string stack.
	sfPush := &ScriptFile{
		Name:             "push_vars_string",
		Opcodes:          []Opcode{OpPushVars, OpReturn},
		IntOperands:      []int32{stringVarID, 0},
		StringOperands:   []string{"", ""},
		InstructionCount: 2,
	}
	state := Init(sfPush, nil, false, nil, nil)
	state.World = w
	state.Configs = cfg
	if err := Execute(state); err != nil {
		t.Fatalf("PUSH_VARS string: %v", err)
	}
	if got := state.PopString(); got != "hello" {
		t.Errorf("PUSH_VARS string id=%d: got %q, want %q — "+
			"TS CoreOps.ts:257-265 dispatches STRING → World.varsString (h-core-3)",
			stringVarID, got, "hello")
	}

	// POP_VARS — push "world" onto the string stack, run POP_VARS, expect
	// the World's string slot to hold "world".
	sfPop := &ScriptFile{
		Name:             "pop_vars_string",
		Opcodes:          []Opcode{OpPopVars, OpReturn},
		IntOperands:      []int32{stringVarID, 0},
		StringOperands:   []string{"", ""},
		InstructionCount: 2,
	}
	state2 := Init(sfPop, nil, false, nil, nil)
	state2.World = w
	state2.Configs = cfg
	state2.PushString("world")
	if err := Execute(state2); err != nil {
		t.Fatalf("POP_VARS string: %v", err)
	}
	if got := w.VarsString(stringVarID); got != "world" {
		t.Errorf("POP_VARS string id=%d → w.VarsString: got %q, want %q — "+
			"TS CoreOps.ts:267-275 dispatches STRING → World.varsStringSet (h-core-3)",
			stringVarID, got, "world")
	}
}

func TestPushVarnReadsActiveNpc(t *testing.T) {
	sf := &ScriptFile{
		Name:             "push_varn",
		Opcodes:          []Opcode{OpPushVarn, OpReturn},
		IntOperands:      []int32{5, 0},
		StringOperands:   []string{"", ""},
		InstructionCount: 2,
	}
	npc := &mockNpc{varns: map[int]int32{5: 42}}
	state := Init(sf, nil, false, nil, nil)
	state.ActiveNpc = npc
	if err := Execute(state); err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if got := state.PopInt(); got != 42 {
		t.Errorf("PushVarn: got %d, want 42", got)
	}
}

func TestPushVarnSecondaryBitReadsOtherNpc(t *testing.T) {
	// Operand bit 16 = secondary flag (TS CoreOps.ts:62): `.%npcvar` reads the
	// SECONDARY active NPC (OtherActiveNpc), not the primary.
	sf := &ScriptFile{
		Name:             "push_varn_secondary",
		Opcodes:          []Opcode{OpPushVarn, OpReturn},
		IntOperands:      []int32{0x10005, 0}, // secondary=1, id=5
		StringOperands:   []string{"", ""},
		InstructionCount: 2,
	}
	primary := &mockNpc{varns: map[int]int32{5: 11}}
	secondary := &mockNpc{varns: map[int]int32{5: 42}}
	state := Init(sf, nil, false, nil, nil)
	state.ActiveNpc = primary
	state.OtherActiveNpc = secondary
	if err := Execute(state); err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if got := state.PopInt(); got != 42 {
		t.Errorf("PushVarn(.%%, secondary): got %d, want 42 (OtherActiveNpc, not primary's 11)", got)
	}
}

// TestVarnRoundTripHighBitUidMatchesTS reproduces the "Someone else is
// fighting that" bug. Players whose composeUID has bit 31 set (~50% of
// usernames) cannot land more than one hit on an NPC: the bow/melee
// attack script does %npc_aggressive_player = uid, but on the next
// hit the player_in_combat_check script reads %npc_aggressive_player
// back and compares to uid — and the comparison fails because Go
// truncates uid → int32 only when writing to the varn (signed wrap)
// while leaving the original push uncast.
//
// TS toInt32-casts every PushInt (Numbers.ts:7 `num | 0`), so storage
// (Int32Array) and stack values share the same signed representation:
// 0x80000001 → -2147483647 on both sides → equal.
//
// Goscape ScriptState.PushInt skips the cast, so a fresh uid push
// stays at Go int 2147483649 while the round-trip-through-varn read
// returns int(int32(-2147483647)) = -2147483647. Mismatch → message.
//
// Reproduces via the bytecode shape: push uid → write varn → read
// varn → push uid again; assert top-two stack values are equal.
func TestVarnRoundTripHighBitUidMatchesTS(t *testing.T) {
	var uid int = 0x80000001 // bit 31 set; example of composeUID for ~half of all usernames
	sf := &ScriptFile{
		Name: "varn_uid_roundtrip",
		Opcodes: []Opcode{
			OpUID,      // push uid  (mocks `uid` opcode from script)
			OpPopVarn,  // %npc_aggressive_player = uid (id=2 ≈ npc_aggressive_player)
			OpPushVarn, // push %npc_aggressive_player (after one tick's worth of write+read)
			OpUID,      // push uid again (next tick `uid` opcode)
			OpReturn,
		},
		IntOperands:      []int32{0, 2, 2, 0, 0},
		StringOperands:   []string{"", "", "", "", ""},
		InstructionCount: 5,
	}
	player := &mockPlayer{uidValue: uid}
	npc := &mockNpc{}
	state := Init(sf, nil, false, nil, nil)
	state.Self = player
	state.Pointers |= PtrActivePlayer
	state.ActiveNpc = npc
	if err := Execute(state); err != nil {
		t.Fatalf("Execute: %v", err)
	}
	freshUid := state.PopInt()
	storedUid := state.PopInt()
	if freshUid != storedUid {
		t.Errorf("uid round-trip mismatch: fresh `uid` push = %d, %%npc_aggressive_player read-back = %d\n"+
			"  TS toInt32-casts on PushInt (Numbers.ts:7 `num | 0`); Goscape skips the cast, so high-bit-set uids fail %%npc_aggressive_player == uid checks after one hit (\"Someone else is fighting that.\")",
			freshUid, storedUid)
	}
}

func TestPopVarnWritesActiveNpc(t *testing.T) {
	sf := &ScriptFile{
		Name: "pop_varn",
		Opcodes: []Opcode{
			OpPushConstantInt, // push 99
			OpPopVarn,         // write varn 7 = 99
			OpReturn,
		},
		IntOperands:      []int32{99, 7, 0},
		StringOperands:   []string{"", "", ""},
		InstructionCount: 3,
	}
	npc := &mockNpc{}
	state := Init(sf, nil, false, nil, nil)
	state.ActiveNpc = npc
	if err := Execute(state); err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if got := npc.varns[7]; got != 99 {
		t.Errorf("npc.varns[7]: got %d, want 99", got)
	}
}

func TestVarnRequireActiveNpc(t *testing.T) {
	cases := []struct {
		name string
		op   Opcode
		want string
	}{
		{"PUSH_VARN", OpPushVarn, "push_varn No primary active_npc."},
		{"POP_VARN", OpPopVarn, "pop_varn No primary active_npc."},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			sf := &ScriptFile{
				Name:             "varn_noactive_" + tc.name,
				Opcodes:          []Opcode{OpPushConstantInt, tc.op, OpReturn},
				IntOperands:      []int32{0, 0, 0},
				StringOperands:   []string{"", "", ""},
				InstructionCount: 3,
			}
			state := Init(sf, nil, false, nil, nil)
			err := Execute(state)
			if err == nil {
				t.Fatalf("%s: expected error, got nil", tc.name)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Errorf("%s: error %q does not contain %q", tc.name, err.Error(), tc.want)
			}
		})
	}
}

func TestPushVarn_StringType_PushesString(t *testing.T) {
	sf := &ScriptFile{
		Name:             "push_varn_str",
		Opcodes:          []Opcode{OpPushVarn, OpReturn},
		IntOperands:      []int32{3, 0},
		StringOperands:   []string{"", ""},
		InstructionCount: 2,
	}
	npc := &mockNpc{varnsString: map[int]string{3: "hello"}}
	state := Init(sf, nil, false, nil, nil)
	state.ActiveNpc = npc
	state.Configs = &mockConfigs{
		varns: map[int]*objtype.VarNpcType{
			3: {Type: objtype.ScriptVarTypeString},
		},
	}
	if err := Execute(state); err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if got := state.PopString(); got != "hello" {
		t.Errorf("PushVarn(STRING): got %q, want %q", got, "hello")
	}
}

func TestPopVarn_StringType_PopsString(t *testing.T) {
	sf := &ScriptFile{
		Name: "pop_varn_str",
		Opcodes: []Opcode{
			OpPushConstantString, // push "abc"
			OpPopVarn,            // write varn 7 = "abc"
			OpReturn,
		},
		IntOperands:      []int32{0, 7, 0},
		StringOperands:   []string{"abc", "", ""},
		InstructionCount: 3,
	}
	npc := &mockNpc{}
	state := Init(sf, nil, false, nil, nil)
	state.ActiveNpc = npc
	state.Configs = &mockConfigs{
		varns: map[int]*objtype.VarNpcType{
			7: {Type: objtype.ScriptVarTypeString},
		},
	}
	if err := Execute(state); err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if got := npc.NpcVarNString(7); got != "abc" {
		t.Errorf("NpcVarNString(7): got %q, want %q", got, "abc")
	}
}

func TestPushVarn_PlayerUidDefault_PushesMinusOne(t *testing.T) {
	// Smoke-bind unit pin. A fresh-spawn NPC's player_uid varn reads -1
	// (set by resetEntityForRespawn in T3) — combat gate skips.
	// Here we mock the seeded state directly: mockNpc.varns[N] = -1.
	sf := &ScriptFile{
		Name:             "push_varn_pid",
		Opcodes:          []Opcode{OpPushVarn, OpReturn},
		IntOperands:      []int32{0, 0},
		StringOperands:   []string{"", ""},
		InstructionCount: 2,
	}
	npc := &mockNpc{varns: map[int]int32{0: -1}}
	state := Init(sf, nil, false, nil, nil)
	state.ActiveNpc = npc
	state.Configs = &mockConfigs{
		varns: map[int]*objtype.VarNpcType{
			0: {Type: objtype.ScriptVarTypePlayerUid},
		},
	}
	if err := Execute(state); err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if got := state.PopInt(); got != -1 {
		t.Errorf("PushVarn(PLAYER_UID, default-seeded -1): got %d, want -1", got)
	}
}

func TestPushVarn_NilConfigsFallsBackToInt(t *testing.T) {
	// DEVIATION-NAI-121-D3 pin: nil Configs → int dispatch.
	sf := &ScriptFile{
		Name:             "push_varn_nilconfigs",
		Opcodes:          []Opcode{OpPushVarn, OpReturn},
		IntOperands:      []int32{0, 0},
		StringOperands:   []string{"", ""},
		InstructionCount: 2,
	}
	npc := &mockNpc{varns: map[int]int32{0: 99}}
	state := Init(sf, nil, false, nil, nil)
	state.ActiveNpc = npc
	state.Configs = nil // explicit
	if err := Execute(state); err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if got := state.PopInt(); got != 99 {
		t.Errorf("PushVarn(nil Configs fallback): got %d, want 99", got)
	}
}

func TestPushVarp_StringType_PushesString(t *testing.T) {
	sf := &ScriptFile{
		Name:             "push_varp_str",
		Opcodes:          []Opcode{OpPushVarp, OpReturn},
		IntOperands:      []int32{2, 0},
		StringOperands:   []string{"", ""},
		InstructionCount: 2,
	}
	mp := &mockPlayer{varpsString: map[int]string{2: "hello"}}
	state := Init(sf, mp, false, nil, nil)
	state.Configs = &mockConfigs{
		varps: map[int]*objtype.VarPlayerType{
			2: {Type: objtype.ScriptVarTypeString},
		},
	}
	if err := Execute(state); err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if got := state.PopString(); got != "hello" {
		t.Errorf("PushVarp(STRING): got %q, want %q", got, "hello")
	}
}

func TestPopVarp_StringType_PopsString(t *testing.T) {
	sf := &ScriptFile{
		Name: "pop_varp_str",
		Opcodes: []Opcode{
			OpPushConstantString, // push "xyz"
			OpPopVarp,            // write varp 4 = "xyz"
			OpReturn,
		},
		IntOperands:      []int32{0, 4, 0},
		StringOperands:   []string{"xyz", "", ""},
		InstructionCount: 3,
	}
	mp := &mockPlayer{}
	state := Init(sf, mp, false, nil, nil)
	state.Configs = &mockConfigs{
		varps: map[int]*objtype.VarPlayerType{
			4: {Type: objtype.ScriptVarTypeString},
		},
	}
	if err := Execute(state); err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if got := mp.VarpString(4); got != "xyz" {
		t.Errorf("VarpString(4): got %q, want %q", got, "xyz")
	}
}

func TestPopVarp_ProtectGate_DeniesUnprotected(t *testing.T) {
	sf := &ScriptFile{
		Name: "pop_varp_protected_unprot",
		Opcodes: []Opcode{
			OpPushConstantInt,
			OpPopVarp,
			OpReturn,
		},
		IntOperands:      []int32{77, 5, 0},
		StringOperands:   []string{"", "", ""},
		InstructionCount: 3,
	}
	mp := &mockPlayer{}
	state := Init(sf, mp, false /* protect=false */, nil, nil)
	state.Configs = &mockConfigs{
		varps: map[int]*objtype.VarPlayerType{
			5: {Type: objtype.ScriptVarTypeInt, Protect: true},
		},
	}
	err := Execute(state)
	if err == nil {
		t.Fatal("Execute: want Protect-gate error, got nil")
	}
	if !strings.Contains(err.Error(), "requires protected access") {
		t.Errorf("error: got %q, want substring 'requires protected access'", err.Error())
	}
}

func TestPopVarp_ProtectGate_AllowsProtected(t *testing.T) {
	sf := &ScriptFile{
		Name: "pop_varp_protected_prot",
		Opcodes: []Opcode{
			OpPushConstantInt,
			OpPopVarp,
			OpReturn,
		},
		IntOperands:      []int32{77, 5, 0},
		StringOperands:   []string{"", "", ""},
		InstructionCount: 3,
	}
	mp := &mockPlayer{}
	state := Init(sf, mp, true /* protect=true */, nil, nil)
	state.Configs = &mockConfigs{
		varps: map[int]*objtype.VarPlayerType{
			5: {Type: objtype.ScriptVarTypeInt, Protect: true},
		},
	}
	if err := Execute(state); err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if got := mp.Varp(5); got != 77 {
		t.Errorf("mp.Varp(5): got %d, want 77", got)
	}
}

func TestPopVarp_NonProtect_NoGate(t *testing.T) {
	// Confirm Protect=false varps don't gate even when PtrProtectedActivePlayer is unset.
	sf := &ScriptFile{
		Name: "pop_varp_unprot",
		Opcodes: []Opcode{
			OpPushConstantInt,
			OpPopVarp,
			OpReturn,
		},
		IntOperands:      []int32{42, 5, 0},
		StringOperands:   []string{"", "", ""},
		InstructionCount: 3,
	}
	mp := &mockPlayer{}
	state := Init(sf, mp, false, nil, nil)
	state.Configs = &mockConfigs{
		varps: map[int]*objtype.VarPlayerType{
			5: {Type: objtype.ScriptVarTypeInt, Protect: false},
		},
	}
	if err := Execute(state); err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if got := mp.Varp(5); got != 42 {
		t.Errorf("mp.Varp(5): got %d, want 42", got)
	}
}

// varbitConfigs builds a mockConfigs with one varbit (id 10, bits 0-7 of
// basevar 5, debugname "combatlevel") and its base varp (id 5) carrying
// the given protect flag. Fixture for the PUSH_VARBIT/POP_VARBIT tests.
func varbitConfigs(protect bool) *mockConfigs {
	return &mockConfigs{
		varbits: map[int]*objtype.VarBitType{
			10: {
				ConfigType: objtype.ConfigType{ID: 10, DebugName: "combatlevel"},
				Basevar:    5,
				Startbit:   0,
				Endbit:     7,
			},
		},
		varps: map[int]*objtype.VarPlayerType{
			5: {Type: objtype.ScriptVarTypeInt, Protect: protect},
		},
	}
}

func TestPushVarbit(t *testing.T) {
	sf := &ScriptFile{
		Name:             "push_varbit",
		Opcodes:          []Opcode{OpPushVarbit, OpReturn},
		IntOperands:      []int32{10, 0},
		StringOperands:   []string{"", ""},
		InstructionCount: 2,
	}
	mp := &mockPlayer{varbits: map[int]int32{10: 99}}
	state := Init(sf, mp, false, nil, nil)
	state.Configs = varbitConfigs(false)
	if err := Execute(state); err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if got := state.PopInt(); got != 99 {
		t.Errorf("PushVarbit: got %d, want 99", got)
	}
}

func TestPushVarbitSecondaryBitReadsSelf2(t *testing.T) {
	// Operand bit 16 = secondary flag (TS CoreOps.ts:62): `.%varbit`
	// reads the SECONDARY active player (Self2), not the primary.
	sf := &ScriptFile{
		Name:             "push_varbit_secondary",
		Opcodes:          []Opcode{OpPushVarbit, OpReturn},
		IntOperands:      []int32{0x1000A, 0}, // secondary=1, id=10
		StringOperands:   []string{"", ""},
		InstructionCount: 2,
	}
	primary := &mockPlayer{varbits: map[int]int32{10: 11}}
	secondary := &mockPlayer{varbits: map[int]int32{10: 99}}
	state := Init(sf, primary, false, nil, nil)
	state.Self2 = secondary
	state.Pointers |= PtrActivePlayer2
	state.Configs = varbitConfigs(false)
	if err := Execute(state); err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if got := state.PopInt(); got != 99 {
		t.Errorf("PushVarbit(.%%, secondary): got %d, want 99 (Self2's varbit, not primary's 11)", got)
	}
}

func TestPushVarbitRequiresActivePlayer(t *testing.T) {
	sf := &ScriptFile{
		Name:             "push_varbit_noself",
		Opcodes:          []Opcode{OpPushVarbit, OpReturn},
		IntOperands:      []int32{10, 0},
		StringOperands:   []string{"", ""},
		InstructionCount: 2,
	}
	state := Init(sf, nil, false, nil, nil)
	state.Configs = varbitConfigs(false)
	err := Execute(state)
	if err == nil {
		t.Fatal("Execute: want error")
	}
	if !errors.Is(err, ErrNoActivePlayer) {
		t.Errorf("error: got %v, want ErrNoActivePlayer", err)
	}
}

func TestPushVarbitRequiresActivePlayer2WhenSecondary(t *testing.T) {
	sf := &ScriptFile{
		Name:             "push_varbit_noself2",
		Opcodes:          []Opcode{OpPushVarbit, OpReturn},
		IntOperands:      []int32{0x1000A, 0}, // secondary=1, id=10
		StringOperands:   []string{"", ""},
		InstructionCount: 2,
	}
	state := Init(sf, &mockPlayer{}, false, nil, nil)
	state.Configs = varbitConfigs(false)
	err := Execute(state)
	if err == nil {
		t.Fatal("Execute: want error")
	}
	if !errors.Is(err, ErrNoActivePlayer2) {
		t.Errorf("error: got %v, want ErrNoActivePlayer2", err)
	}
}

func TestPushVarbit_UnknownIDRejected(t *testing.T) {
	// TS check(id, VarBitValid) throws for id >= VarBitType.count
	// (ScriptValidators.ts:130). Goscape's checkVarBitType analog.
	sf := &ScriptFile{
		Name:             "push_varbit_oob",
		Opcodes:          []Opcode{OpPushVarbit, OpReturn},
		IntOperands:      []int32{999, 0},
		StringOperands:   []string{"", ""},
		InstructionCount: 2,
	}
	mp := &mockPlayer{varbits: map[int]int32{10: 99}}
	state := Init(sf, mp, false, nil, nil)
	state.Configs = varbitConfigs(false)
	err := Execute(state)
	if err == nil {
		t.Fatal("Execute: want VarBit validator error")
	}
	if !strings.Contains(err.Error(), "An input for a VarBit type was not valid to use. Input was 999.") {
		t.Errorf("error: got %q, want VarBit validator message", err.Error())
	}
}

func TestPopVarbitWritesToSelf(t *testing.T) {
	sf := &ScriptFile{
		Name: "pop_varbit",
		Opcodes: []Opcode{
			OpPushConstantInt, // push 77
			OpPopVarbit,       // write varbit 10 = 77
			OpReturn,
		},
		IntOperands:      []int32{77, 10, 0},
		StringOperands:   []string{"", "", ""},
		InstructionCount: 3,
	}
	mp := &mockPlayer{}
	state := Init(sf, mp, false, nil, nil)
	state.Configs = varbitConfigs(false)
	if err := Execute(state); err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if got := mp.GetVarBit(10); got != 77 {
		t.Errorf("mp.GetVarBit(10): got %d, want 77", got)
	}
}

// TestPopVarbitSecondaryBitWritesSelf2 pins that `.%varbit = x` writes the
// SECONDARY player. Mirrors TS POP_VARBIT secondary (CoreOps.ts:74-75).
func TestPopVarbitSecondaryBitWritesSelf2(t *testing.T) {
	sf := &ScriptFile{
		Name: "pop_varbit_secondary",
		Opcodes: []Opcode{
			OpPushConstantInt,
			OpPopVarbit,
			OpReturn,
		},
		IntOperands:      []int32{55, 0x1000A, 0}, // push 55; write secondary varbit id=10
		StringOperands:   []string{"", "", ""},
		InstructionCount: 3,
	}
	primary := &mockPlayer{}
	secondary := &mockPlayer{}
	state := Init(sf, primary, false, nil, nil)
	state.Self2 = secondary
	state.Pointers |= PtrActivePlayer2
	state.Configs = varbitConfigs(false)
	if err := Execute(state); err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if got := secondary.GetVarBit(10); got != 55 {
		t.Errorf("PopVarbit(.%%, secondary): Self2.varbit[10]=%d, want 55", got)
	}
	if got, ok := primary.varbits[10]; ok {
		t.Errorf("PopVarbit(.%%, secondary): primary.varbit[10] should be untouched, got %d", got)
	}
}

func TestPopVarbit_ProtectGate_DeniesUnprotected(t *testing.T) {
	// TS CoreOps.ts:83-86: the gate reads the BASE varp's protect flag,
	// and the error carries the VARBIT's debugname.
	sf := &ScriptFile{
		Name: "pop_varbit_protected_unprot",
		Opcodes: []Opcode{
			OpPushConstantInt,
			OpPopVarbit,
			OpReturn,
		},
		IntOperands:      []int32{77, 10, 0},
		StringOperands:   []string{"", "", ""},
		InstructionCount: 3,
	}
	mp := &mockPlayer{}
	state := Init(sf, mp, false /* protect=false */, nil, nil)
	state.Configs = varbitConfigs(true)
	err := Execute(state)
	if err == nil {
		t.Fatal("Execute: want Protect-gate error, got nil")
	}
	if !strings.Contains(err.Error(), "requires protected access") {
		t.Errorf("error: got %q, want substring 'requires protected access'", err.Error())
	}
	if !strings.Contains(err.Error(), "%combatlevel") {
		t.Errorf("error: got %q, want the varbit debugname '%%combatlevel'", err.Error())
	}
}

func TestPopVarbit_ProtectGate_AllowsProtected(t *testing.T) {
	sf := &ScriptFile{
		Name: "pop_varbit_protected_prot",
		Opcodes: []Opcode{
			OpPushConstantInt,
			OpPopVarbit,
			OpReturn,
		},
		IntOperands:      []int32{77, 10, 0},
		StringOperands:   []string{"", "", ""},
		InstructionCount: 3,
	}
	mp := &mockPlayer{}
	state := Init(sf, mp, true /* protect=true */, nil, nil)
	state.Configs = varbitConfigs(true)
	if err := Execute(state); err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if got := mp.GetVarBit(10); got != 77 {
		t.Errorf("mp.GetVarBit(10): got %d, want 77", got)
	}
}

func TestPopVarbit_UnknownIDRejected(t *testing.T) {
	sf := &ScriptFile{
		Name: "pop_varbit_oob",
		Opcodes: []Opcode{
			OpPushConstantInt,
			OpPopVarbit,
			OpReturn,
		},
		IntOperands:      []int32{77, 999, 0},
		StringOperands:   []string{"", "", ""},
		InstructionCount: 3,
	}
	mp := &mockPlayer{}
	state := Init(sf, mp, false, nil, nil)
	state.Configs = varbitConfigs(false)
	err := Execute(state)
	if err == nil {
		t.Fatal("Execute: want VarBit validator error")
	}
	if !strings.Contains(err.Error(), "An input for a VarBit type was not valid to use. Input was 999.") {
		t.Errorf("error: got %q, want VarBit validator message", err.Error())
	}
}

func TestPushVarn_RawNpcLiteralNoPanic(t *testing.T) {
	// R2 mitigation: a mockNpc with nil varns/varnsString slices must not
	// panic when PUSH_VARN dispatches via either branch (STRING or int).
	// The defensive guards in NpcVarN/NpcVarNString return zero values.

	for _, tc := range []struct {
		name string
		typ  objtype.ScriptVarType
		want any
	}{
		{"int branch", objtype.ScriptVarTypeInt, 0},
		{"string branch", objtype.ScriptVarTypeString, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sf := &ScriptFile{
				Name:             "push_varn_raw",
				Opcodes:          []Opcode{OpPushVarn, OpReturn},
				IntOperands:      []int32{0, 0},
				StringOperands:   []string{"", ""},
				InstructionCount: 2,
			}
			npc := &mockNpc{} // nil varns + nil varnsString
			state := Init(sf, nil, false, nil, nil)
			state.ActiveNpc = npc
			state.Configs = &mockConfigs{
				varns: map[int]*objtype.VarNpcType{
					0: {Type: tc.typ},
				},
			}
			if err := Execute(state); err != nil {
				t.Fatalf("Execute: %v", err)
			}
			switch want := tc.want.(type) {
			case int:
				if got := state.PopInt(); got != want {
					t.Errorf("PopInt: got %d, want %d", got, want)
				}
			case string:
				if got := state.PopString(); got != want {
					t.Errorf("PopString: got %q, want %q", got, want)
				}
			}
		})
	}
}
