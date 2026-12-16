package script

import (
	"errors"
	"fmt"
	"math"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/zsrv/goscape/pkg/objtype"
)

// --- S7f: validator unit tests -----------------------------------------

func TestCheckCoord(t *testing.T) {
	cases := []struct {
		name    string
		in      int
		wantErr bool
		wantL   int
		wantX   int
		wantZ   int
	}{
		{"zero", 0, false, 0, 0, 0},
		{"valid packed", (2 << 28) | (3200 << 14) | 3300, false, 2, 3200, 3300},
		{"max valid", 2147483647, false, 3, 0x3fff, 0x3fff},
		{"negative", -1, true, 0, 0, 0},
		{"beyond max", 2147483648, true, 0, 0, 0}, // one past upper bound (requires int >= 64-bit)
		{"very negative", -2147483648, true, 0, 0, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			level, x, z, err := checkCoord(tc.in, "TEST")
			if tc.wantErr {
				if err == nil {
					t.Fatalf("checkCoord(%d): want error, got nil", tc.in)
				}
				if want := fmt.Sprintf("An input for a Coord was out of range. Range should be: 0 to 2147483647. Input was %d.", tc.in); err.Error() != want {
					t.Errorf("error %q, want the reference's %q", err, want)
				}
				return
			}
			if err != nil {
				t.Fatalf("checkCoord(%d): unexpected error: %v", tc.in, err)
			}
			if level != tc.wantL || x != tc.wantX || z != tc.wantZ {
				t.Errorf("checkCoord(%d) = (%d, %d, %d), want (%d, %d, %d)",
					tc.in, level, x, z, tc.wantL, tc.wantX, tc.wantZ)
			}
		})
	}
}

func TestCheckNpcType(t *testing.T) {
	// Build a minimal ScriptState with a Configs that reports NpcType 7 as present.
	s := &ScriptState{Configs: newTestConfigsWithNpcTypes(map[int]bool{7: true})}

	if err := checkNpcType(s, 7, "TEST"); err != nil {
		t.Errorf("checkNpcType(7) with loaded type: unexpected error %v", err)
	}
	if err := checkNpcType(s, 8, "TEST"); err == nil {
		t.Errorf("checkNpcType(8) with unloaded type: want error")
	} else if err.Error() != "An input for a Npc type was not valid to use. Input was 8." {
		t.Errorf("error should carry op prefix and offending id: %v", err)
	}
	if err := checkNpcType(s, -1, "TEST"); err == nil {
		t.Errorf("checkNpcType(-1): want error")
	}

	// Nil Configs: always errors.
	s2 := &ScriptState{}
	if err := checkNpcType(s2, 7, "TEST"); err == nil {
		t.Errorf("checkNpcType with nil Configs: want error")
	}
}

func TestCheckHuntVis(t *testing.T) {
	for _, v := range []int{0, 1, 2} {
		if err := checkHuntVis(v, "TEST"); err != nil {
			t.Errorf("checkHuntVis(%d): unexpected error %v", v, err)
		}
	}
	for _, v := range []int{-1, 3, 99} {
		if err := checkHuntVis(v, "TEST"); err == nil {
			t.Errorf("checkHuntVis(%d): want error", v)
		}
	}
}

// TestCheckCategoryType pins TS CategoryTypeValid (ScriptValidators.ts:123)
// — ScriptInputConfigTypeValidator(CategoryType.get, 0 <= n < count) —
// collapsed into a Configs.CategoryType(id) nil check per the
// checkNpcType / checkHuntType pattern.
func TestCheckCategoryType_InRange(t *testing.T) {
	mc := newTestConfigs()
	s := &ScriptState{Configs: mc}
	// newTestConfigs seeds categories [0, 32).
	for _, id := range []int{0, 1, 7, 10, 31} {
		if err := checkCategoryType(s, id, "TEST"); err != nil {
			t.Errorf("checkCategoryType(%d): unexpected error %v", id, err)
		}
	}
}

func TestCheckCategoryType_OOB(t *testing.T) {
	mc := newTestConfigs()
	s := &ScriptState{Configs: mc}
	for _, id := range []int{-1, -2, 32, 100, 999999} {
		err := checkCategoryType(s, id, "TEST")
		if err == nil {
			t.Errorf("checkCategoryType(%d): want error", id)
			continue
		}
		// Sibling-pattern error message: "TEST: no CategoryType with value (N) found".
		if !strings.Contains(err.Error(), "An input for a Cat type was not valid to use.") {
			t.Errorf("checkCategoryType(%d): unexpected message %q", id, err.Error())
		}
	}
}

func TestCheckCategoryType_NilConfigs(t *testing.T) {
	s := &ScriptState{Configs: nil}
	if err := checkCategoryType(s, 0, "TEST"); err == nil {
		t.Errorf("checkCategoryType with nil Configs: want error")
	}
}

func TestCheckCategoryType_NilRegistry(t *testing.T) {
	// mockConfigs with no categories seeded — every id returns nil.
	mc := &mockConfigs{}
	s := &ScriptState{Configs: mc}
	if err := checkCategoryType(s, 0, "TEST"); err == nil {
		t.Errorf("checkCategoryType with empty registry: want error")
	}
}

// TestCheckHitType pins the [0, HitTypeCount) range check. Mirrors
// TS HitTypeValid (ScriptValidators.ts:117) — ScriptInputRangeValidator(0, 3).
func TestCheckHitType(t *testing.T) {
	for _, v := range []int{0, 1, 2} {
		if err := checkHitType(v, "TEST"); err != nil {
			t.Errorf("checkHitType(%d): unexpected error %v", v, err)
		}
	}
	for _, v := range []int{-1, 3, 100} {
		if err := checkHitType(v, "TEST"); err == nil {
			t.Errorf("checkHitType(%d): want error", v)
		}
	}
}

// TestCheckQueue_Range pins the corrected [1, 20] inclusive range
// (goscape deviation from TS-literal [0, 19] — see checkQueue doc).
// queueId=0 now rejected (was admitted by TS-literal, producing the
// inherited fencepost); queueId=20 now accepted (was rejected,
// previously unreachable from script).
func TestCheckQueue_Range(t *testing.T) {
	for _, v := range []int{1, 10, 19, 20} {
		if err := checkQueue(v, "TEST_OP"); err != nil {
			t.Errorf("checkQueue(%d): unexpected error %v", v, err)
		}
	}
	for _, v := range []int{-1, 0, 21, math.MinInt, math.MaxInt} {
		err := checkQueue(v, "TEST_OP")
		if err == nil {
			t.Errorf("checkQueue(%d): want error, got nil", v)
			continue
		}
		// the reference's range in the message, except for 0, which only
		// goscape rejects (M14)
		want := fmt.Sprintf("An input for a AIQueue was out of range. Range should be: 0 to 19. Input was %d.", v)
		if v == 0 {
			want = "npc queue 0 does not exist: the queues are 1 to 20"
		}
		if err.Error() != want {
			t.Errorf("checkQueue(%d): error %q, want %q", v, err, want)
		}
	}
}

// newTestConfigsWithNpcTypes builds a Configs that reports any id in present
// as a valid NpcType. Uses the shared mockConfigs type from handlers_config_test.go.
func newTestConfigsWithNpcTypes(present map[int]bool) Configs {
	mc := &mockConfigs{
		npcs: make(map[int]*objtype.NpcType),
	}
	for id := range present {
		mc.npcs[id] = &objtype.NpcType{ID: id}
	}
	return mc
}

// newTestConfigsWithSpotAnims builds a Configs that reports any id in present
// as a valid SpotanimType. Uses the shared mockConfigs type from handlers_config_test.go.
// NAI-120 Bundle 2C.
func newTestConfigsWithSpotAnims(present map[int]bool) Configs {
	mc := &mockConfigs{
		spotAnimTypes: make(map[int]*objtype.SpotanimType),
	}
	for id := range present {
		mc.spotAnimTypes[id] = objtype.NewSpotanimType(id)
	}
	return mc
}

func TestSetActiveNpcSlot_OperandZero(t *testing.T) {
	s := &ScriptState{
		Script: &ScriptFile{IntOperands: []int32{0}},
		PC:     0,
	}
	npc := &mockNpc{typeID: 42}
	setActiveNpcSlot(s, npc)
	if s.ActiveNpc != npc {
		t.Errorf("ActiveNpc: got %v, want %v", s.ActiveNpc, npc)
	}
	if s.OtherActiveNpc != nil {
		t.Errorf("OtherActiveNpc: got %v, want nil", s.OtherActiveNpc)
	}
	if s.Pointers&PtrActiveNpc == 0 {
		t.Error("PtrActiveNpc should be set")
	}
	if s.Pointers&PtrActiveNpc2 != 0 {
		t.Error("PtrActiveNpc2 should NOT be set")
	}
}

func TestSetActiveNpcSlot_OperandOne(t *testing.T) {
	s := &ScriptState{
		Script: &ScriptFile{IntOperands: []int32{1}},
		PC:     0,
	}
	npc := &mockNpc{typeID: 42}
	setActiveNpcSlot(s, npc)
	if s.OtherActiveNpc != npc {
		t.Errorf("OtherActiveNpc: got %v, want %v", s.OtherActiveNpc, npc)
	}
	if s.ActiveNpc != nil {
		t.Errorf("ActiveNpc: got %v, want nil", s.ActiveNpc)
	}
	if s.Pointers&PtrActiveNpc2 == 0 {
		t.Error("PtrActiveNpc2 should be set")
	}
	if s.Pointers&PtrActiveNpc != 0 {
		t.Error("PtrActiveNpc should NOT be set")
	}
}

func TestSetActiveNpcSlot_InvalidOperand(t *testing.T) {
	s := &ScriptState{
		Script: &ScriptFile{IntOperands: []int32{2}},
		PC:     0,
	}
	defer func() {
		if r := recover(); r == nil {
			t.Error("setActiveNpcSlot with operand=2 should panic")
		}
	}()
	setActiveNpcSlot(s, &mockNpc{typeID: 42})
}

// TestNpcLookupInterfaceShape is a compile-time assertion that the
// NpcLookup interface has the three expected methods. If this test
// compiles, the interface is correctly defined.
func TestNpcLookupInterfaceShape(t *testing.T) {
	var _ NpcLookup = (*mockNpcLookup)(nil)
	s := &ScriptState{}
	s.Npcs = &mockNpcLookup{}
	_ = s.Npcs
}

type mockEnqueueCall struct {
	trigger    ServerTriggerType
	delay      int
	lastIntArg int
}

// mockNpc is a test fixture implementing ActiveNpc. Pre-seed fields then
// assign to state.ActiveNpc before Execute.
type mockNpc struct {
	typeID, x, z, level, uid, category int
	width, length                      int
	nid                                int
	respawnrate                        int
	curHP, baseHP                      int
	// NAI-120 Bundle 2C: NPC_STATADD/SUB capture. Sparse maps let tests seed
	// specific stat slots without seeding all 6. curHP/baseHP remain as
	// fallback for stat=0 when the maps are unset.
	levels          map[int]int
	baseLevels      map[int]int
	setNpcStatCalls []struct{ stat, level int }
	// levelWraps makes SetNpcStat keep the level modulo 65536.
	levelWraps bool
	// NAI-120 Bundle 2C: SPOTANIM_NPC capture.
	playSpotAnimCalls []struct{ id, height, delay int }
	// NAI-120 Bundle 2D: NPC_HEROPOINTS capture.
	addHeroPointsCalls []struct{ playerUID, amount int }
	// NAI-127 Bundle 1: NPC_FINDHERO ledger-top getter.
	topContributor         int
	varns                  map[int]int32
	varnsString            map[int]string
	sayCalls               []string
	animCalls              []struct{ id, delay int }
	faceCoordCalls         []struct{ x, z int }
	changeTypeCalls        []struct{ newType, duration int }
	changeTypeKeepAllCalls []struct{ newType, duration int }
	damageCalls            []struct{ amount, dmgType int }
	enqueueCalls           []mockEnqueueCall
	// NAI-125: mirrors PathingEntity.lastMovement reader for
	// NPC_ARRIVEDELAY. Default 0 = "never moved".
	lastMovement        int
	setDelayedCalls     []int
	setTimerCalls       []int
	setHuntRangeCalls   []int
	setHuntModeCalls    []int
	walkTriggerCalls    []int
	walkTriggerArgCalls []int
	teleportCalls       []struct{ x, z, level int }
	queueWaypointCalls  []struct{ x, z int }
	targetOpField       int

	// NAI-36 Task 6: NPC_SETMODE recorder fields.
	clearInteractionCalls     int
	resetDefaultsCalls        int
	clearPatrolCalls          int
	setTargetOpCalls          []int
	setInteractionScriptCalls []struct {
		target any
		mode   int
	}
	// NAI-160 T7: NPC_INRANGE seeded value.
	targetWithinMaxRangeValue bool

	// NAI-162 B1: NPC_STATHEAL HP-full branch recorder.
	heroPointsClearCalls int
}

func (m *mockNpc) NpcType() int        { return m.typeID }
func (m *mockNpc) NpcX() int           { return m.x }
func (m *mockNpc) NpcZ() int           { return m.z }
func (m *mockNpc) NpcLevel() int       { return m.level }
func (m *mockNpc) NpcUID() int         { return m.uid }
func (m *mockNpc) Nid() int            { return m.nid }
func (m *mockNpc) LastMovement() int   { return m.lastMovement }
func (m *mockNpc) Respawnrate() int    { return m.respawnrate }
func (m *mockNpc) TopContributor() int { return m.topContributor }
func (m *mockNpc) NpcCategory() int    { return m.category }

// NpcWidth returns m.width, defaulting to 1 when unset. Preserves
// backward-compat with existing test fixtures that don't set width.
// The default-to-1 contract matches production semantics: NpcType.Size
// is initialized to 1 (npctype.go:310) and is never zero in production.
func (m *mockNpc) NpcWidth() int {
	if m.width == 0 {
		return 1
	}
	return m.width
}

// NpcLength returns m.length, defaulting to 1. See NpcWidth.
func (m *mockNpc) NpcLength() int {
	if m.length == 0 {
		return 1
	}
	return m.length
}

// TargetWithinMaxRange returns the seeded value. NAI-160 T7.
func (m *mockNpc) TargetWithinMaxRange() bool { return m.targetWithinMaxRangeValue }

// HeroPointsClear records the call count. NAI-162 B1.
func (m *mockNpc) HeroPointsClear() { m.heroPointsClearCalls++ }

func (m *mockNpc) NpcStat(stat int) int {
	if m.levels != nil {
		if v, ok := m.levels[stat]; ok {
			return v
		}
	}
	if stat == 0 {
		return m.curHP
	}
	return 0
}

func (m *mockNpc) NpcBaseStat(stat int) int {
	if m.baseLevels != nil {
		if v, ok := m.baseLevels[stat]; ok {
			return v
		}
	}
	if stat == 0 {
		return m.baseHP
	}
	return 0
}

func (m *mockNpc) SetNpcStat(stat, level int) {
	m.setNpcStatCalls = append(m.setNpcStatCalls, struct{ stat, level int }{stat, level})
	if m.levels == nil {
		m.levels = make(map[int]int)
	}
	if m.levelWraps { // as an element of TS Npc.levels, a Uint16Array, does
		level = int(uint16(level))
	}
	m.levels[stat] = level
}

func (m *mockNpc) PlaySpotAnim(id, height, delay int) {
	m.playSpotAnimCalls = append(m.playSpotAnimCalls, struct{ id, height, delay int }{id, height, delay})
}

func (m *mockNpc) AddHeroPoints(playerUID, amount int) {
	m.addHeroPointsCalls = append(m.addHeroPointsCalls, struct{ playerUID, amount int }{playerUID, amount})
}

func (m *mockNpc) NpcVarN(id int) int32 {
	if m.varns == nil {
		return 0
	}
	return m.varns[id]
}

func (m *mockNpc) SetNpcVarN(id int, val int32) {
	if m.varns == nil {
		m.varns = make(map[int]int32)
	}
	m.varns[id] = val
}

func (m *mockNpc) NpcVarNString(id int) string {
	if m.varnsString == nil {
		return ""
	}
	return m.varnsString[id]
}

func (m *mockNpc) SetNpcVarNString(id int, val string) {
	if m.varnsString == nil {
		m.varnsString = make(map[int]string)
	}
	m.varnsString[id] = val
}

func (m *mockNpc) Say(text []byte) {
	m.sayCalls = append(m.sayCalls, string(text))
}

func (m *mockNpc) Animate(id, delay int) {
	m.animCalls = append(m.animCalls, struct{ id, delay int }{id, delay})
}
func (m *mockNpc) FaceCoord(x, z int) {
	m.faceCoordCalls = append(m.faceCoordCalls, struct{ x, z int }{x, z})
}
func (m *mockNpc) ChangeType(newType, duration int) {
	m.changeTypeCalls = append(m.changeTypeCalls, struct{ newType, duration int }{newType, duration})
}

func (m *mockNpc) ChangeTypeKeepAll(newType, duration int) {
	m.changeTypeKeepAllCalls = append(m.changeTypeKeepAllCalls, struct{ newType, duration int }{newType, duration})
}

func (m *mockNpc) Damage(amount, dmgType int) {
	m.damageCalls = append(m.damageCalls, struct{ amount, dmgType int }{amount, dmgType})
}

func (m *mockNpc) StoreActiveScript(_ *ScriptState)         {}
func (m *mockNpc) ClearActiveScript()                       {}
func (m *mockNpc) OnScriptFinishedOrAborted(_ *ScriptState) {}
func (m *mockNpc) SetDelayed(d int) {
	m.setDelayedCalls = append(m.setDelayedCalls, d)
}

func (m *mockNpc) EnqueueScriptForTrigger(trigger ServerTriggerType, delay, lastIntArg int) {
	m.enqueueCalls = append(m.enqueueCalls, mockEnqueueCall{
		trigger:    trigger,
		delay:      delay,
		lastIntArg: lastIntArg,
	})
}

func (m *mockNpc) SetTimer(interval int) {
	m.setTimerCalls = append(m.setTimerCalls, interval)
}

func (m *mockNpc) SetHuntRange(r int) {
	m.setHuntRangeCalls = append(m.setHuntRangeCalls, r)
}

func (m *mockNpc) SetHuntMode(mode int) {
	m.setHuntModeCalls = append(m.setHuntModeCalls, mode)
}

func (m *mockNpc) SetWalkTrigger(queueID int) {
	m.walkTriggerCalls = append(m.walkTriggerCalls, queueID)
}

func (m *mockNpc) SetWalkTriggerArg(arg int) {
	m.walkTriggerArgCalls = append(m.walkTriggerArgCalls, arg)
}

func (m *mockNpc) Teleport(x, z, level int) {
	m.teleportCalls = append(m.teleportCalls, struct{ x, z, level int }{x, z, level})
}

func (m *mockNpc) QueueWaypoint(x, z int) {
	m.queueWaypointCalls = append(m.queueWaypointCalls, struct{ x, z int }{x, z})
}

func (m *mockNpc) TargetOp() int { return m.targetOpField }

func (m *mockNpc) ClearInteraction() { m.clearInteractionCalls++ }
func (m *mockNpc) ResetDefaults()    { m.resetDefaultsCalls++ }
func (m *mockNpc) ClearPatrol()      { m.clearPatrolCalls++ }
func (m *mockNpc) SetTargetOp(mode int) {
	m.targetOpField = mode
	m.setTargetOpCalls = append(m.setTargetOpCalls, mode)
}
func (m *mockNpc) SetInteractionScript(target any, mode int) {
	m.setInteractionScriptCalls = append(m.setInteractionScriptCalls, struct {
		target any
		mode   int
	}{target, mode})
}

// runNpcOp executes a single-opcode script against npc + optional mc,
// with pre-pushed int inputs, and returns the resulting state.
func runNpcOp(t *testing.T, npc ActiveNpc, mc *mockConfigs, op Opcode, intInputs []int) *ScriptState {
	t.Helper()
	sf := &ScriptFile{
		Name:             "test_" + op.String(),
		Opcodes:          []Opcode{op, OpReturn},
		IntOperands:      []int32{0, 0},
		StringOperands:   []string{"", ""},
		InstructionCount: 2,
	}
	state := Init(sf, nil, false, nil, nil)
	state.ActiveNpc = npc
	if mc != nil {
		state.Configs = mc
	}
	for _, v := range intInputs {
		state.PushInt(v)
	}
	if err := Execute(state); err != nil {
		t.Fatalf("%s: unexpected error: %v", op.String(), err)
	}
	return state
}

// runNpcOpExpectErr executes a single-opcode script against npc + optional
// mc, with pre-pushed int inputs, and asserts the resulting error contains
// substr. Mirrors runConfigOpExpectErr at handlers_config_test.go:264.
func runNpcOpExpectErr(t *testing.T, npc ActiveNpc, mc *mockConfigs, op Opcode, intInputs []int, substr string) {
	t.Helper()
	sf := &ScriptFile{
		Name:             "test_" + op.String(),
		Opcodes:          []Opcode{op, OpReturn},
		IntOperands:      []int32{0, 0},
		StringOperands:   []string{"", ""},
		InstructionCount: 2,
	}
	state := Init(sf, nil, false, nil, nil)
	state.ActiveNpc = npc
	if mc != nil {
		state.Configs = mc
	}
	for _, v := range intInputs {
		state.PushInt(v)
	}
	err := Execute(state)
	if err == nil {
		t.Fatalf("%s: expected error containing %q, got nil", op.String(), substr)
	}
	if !strings.Contains(err.Error(), substr) {
		t.Fatalf("%s: expected error containing %q, got %q", op.String(), substr, err.Error())
	}
}

func TestNpcType(t *testing.T) {
	npc := &mockNpc{typeID: 42}
	mc := &mockConfigs{npcs: map[int]*objtype.NpcType{42: {ConfigType: objtype.ConfigType{ID: 42}}}}
	state := runNpcOp(t, npc, mc, OpNpcType, nil)
	if got := state.PopInt(); got != 42 {
		t.Errorf("NPC_TYPE: got %d, want 42", got)
	}
}

func TestNpcCoord(t *testing.T) {
	// level=1, x=3222, z=3222 → (1<<28) | (3222<<14) | 3222
	npc := &mockNpc{x: 3222, z: 3222, level: 1}
	state := runNpcOp(t, npc, nil, OpNpcCoord, nil)
	want := (1 << 28) | (3222 << 14) | 3222
	if got := state.PopInt(); got != want {
		t.Errorf("NPC_COORD: got %d, want %d", got, want)
	}
}

func TestNpcCoordLevelZero(t *testing.T) {
	npc := &mockNpc{x: 3222, z: 3222, level: 0}
	state := runNpcOp(t, npc, nil, OpNpcCoord, nil)
	want := (3222 << 14) | 3222
	if got := state.PopInt(); got != want {
		t.Errorf("NPC_COORD(level 0): got %d, want %d", got, want)
	}
}

func TestNpcStatHP(t *testing.T) {
	npc := &mockNpc{curHP: 99}
	state := runNpcOp(t, npc, nil, OpNpcStat, []int{0})
	if got := state.PopInt(); got != 99 {
		t.Errorf("NPC_STAT(0): got %d, want 99", got)
	}
}

func TestNpcStatOtherReturnsZero(t *testing.T) {
	npc := &mockNpc{curHP: 99}
	state := runNpcOp(t, npc, nil, OpNpcStat, []int{5})
	if got := state.PopInt(); got != 0 {
		t.Errorf("NPC_STAT(5): got %d, want 0", got)
	}
}

func TestNpcBaseStat(t *testing.T) {
	npc := &mockNpc{baseHP: 75}
	state := runNpcOp(t, npc, nil, OpNpcBaseStat, []int{0})
	if got := state.PopInt(); got != 75 {
		t.Errorf("NPC_BASESTAT(0): got %d, want 75", got)
	}
}

// TestHandleNpcStat_InvalidStat pins that NPC_STAT rejects a stat id
// outside [0, NpcStatCount). Mirrors TS NpcOps.ts NPC_STAT —
// check(state.popInt(), NpcStatValid).
func TestHandleNpcStat_InvalidStat(t *testing.T) {
	npc := &mockNpc{}
	s := &ScriptState{
		ActiveNpc:   npc,
		Pointers:    PtrActiveNpc,
		IntStack:    make([]int, StackCapacity),
		StringStack: make([]string, StackCapacity),
	}
	s.PushInt(objtype.NpcStatCount) // 6 — exclusive upper bound, must reject
	err := handleNpcStat(s)
	if err == nil {
		t.Fatalf("handleNpcStat: want error for stat=%d, got nil", objtype.NpcStatCount)
	}
	want := "An input for a NpcStat was out of range."
	if !strings.Contains(err.Error(), want) {
		t.Errorf("error: got %q, want substring %q", err.Error(), want)
	}
}

// TestHandleNpcBaseStat_InvalidStat pins that NPC_BASESTAT rejects a
// stat id outside [0, NpcStatCount). Mirrors TS NpcOps.ts NPC_BASESTAT
// — check(state.popInt(), NpcStatValid).
func TestHandleNpcBaseStat_InvalidStat(t *testing.T) {
	npc := &mockNpc{}
	s := &ScriptState{
		ActiveNpc:   npc,
		Pointers:    PtrActiveNpc,
		IntStack:    make([]int, StackCapacity),
		StringStack: make([]string, StackCapacity),
	}
	s.PushInt(-1) // null sentinel, must reject
	err := handleNpcBaseStat(s)
	if err == nil {
		t.Fatalf("handleNpcBaseStat: want error for stat=-1, got nil")
	}
	want := "An input for a NpcStat was out of range."
	if !strings.Contains(err.Error(), want) {
		t.Errorf("error: got %q, want substring %q", err.Error(), want)
	}
}

func TestNpcUID(t *testing.T) {
	// (7 << 16) | 3 = 458755
	npc := &mockNpc{uid: (7 << 16) | 3}
	state := runNpcOp(t, npc, nil, OpNpcUID, nil)
	want := (7 << 16) | 3
	if got := state.PopInt(); got != want {
		t.Errorf("NPC_UID: got %d, want %d", got, want)
	}
}

func TestNpcCategory(t *testing.T) {
	mc := newTestConfigs()
	mc.npcs[7] = &objtype.NpcType{
		ID:       7,
		Name:     "Hans",
		Category: 99,
		Op:       []string{"Talk-to", "", ""},
	}
	npc := &mockNpc{typeID: 7}
	state := runNpcOp(t, npc, mc, OpNpcCategory, nil)
	if got := state.PopInt(); got != 99 {
		t.Errorf("NPC_CATEGORY: got %d, want 99", got)
	}
}

func TestNpcCategory_UnknownType_ReturnsError(t *testing.T) {
	mc := newTestConfigs()
	npc := &mockNpc{typeID: 9999}
	runNpcOpExpectErr(t, npc, mc, OpNpcCategory, nil,
		"An input for a Npc type was not valid to use. Input was 9999.")
}

func TestNpcName(t *testing.T) {
	mc := newTestConfigs()
	mc.npcs[7] = &objtype.NpcType{
		ID:       7,
		Name:     "Hans",
		Category: 99,
		Op:       []string{"Talk-to", "", ""},
	}
	npc := &mockNpc{typeID: 7}
	state := runNpcOp(t, npc, mc, OpNpcName, nil)
	if got := state.PopString(); got != "Hans" {
		t.Errorf("NPC_NAME: got %q, want %q", got, "Hans")
	}
}

func TestNpcName_EmptyName_PushesNull(t *testing.T) {
	mc := newTestConfigs()
	// mc.npcs[1] has only DebugName = "unnamed_npc" (Name is empty).
	// TS NpcOps.ts:271 does only `name ?? 'null'` — single-level coalesce,
	// no DebugName fallback.
	npc := &mockNpc{typeID: 1}
	state := runNpcOp(t, npc, mc, OpNpcName, nil)
	if got := state.PopString(); got != "null" {
		t.Errorf("NPC_NAME(empty name): got %q, want %q", got, "null")
	}
}

func TestNpcName_UnknownType_ReturnsError(t *testing.T) {
	mc := newTestConfigs()
	npc := &mockNpc{typeID: 9999}
	runNpcOpExpectErr(t, npc, mc, OpNpcName, nil,
		"An input for a Npc type was not valid to use. Input was 9999.")
}

func TestNpcHasOpExisting(t *testing.T) {
	mc := newTestConfigs()
	mc.npcs[7] = &objtype.NpcType{
		ID:       7,
		Name:     "Hans",
		Category: 99,
		Op:       []string{"Talk-to", "", ""},
	}
	npc := &mockNpc{typeID: 7}
	state := runNpcOp(t, npc, mc, OpNpcHasOp, []int{1})
	if got := state.PopInt(); got != 1 {
		t.Errorf("NPC_HASOP(1 existing): got %d, want 1", got)
	}
}

// TestNpcHasOpHidden pins L32: a "hidden" op slot reports as present (1),
// matching TS NPC_HASOP (`state.pushInt(npcType.op[op-1] ? 1 : 0)`) where the
// non-empty "hidden" string is truthy. The op-click handler still blocks
// "hidden"; only the decode-time "" coercion (which would push 0 here) was
// the bug. The decoder now stores "hidden" verbatim.
func TestNpcHasOpHidden(t *testing.T) {
	mc := newTestConfigs()
	mc.npcs[7] = &objtype.NpcType{
		ID:   7,
		Name: "Hans",
		Op:   []string{"hidden", "", ""},
	}
	npc := &mockNpc{typeID: 7}
	state := runNpcOp(t, npc, mc, OpNpcHasOp, []int{1})
	if got := state.PopInt(); got != 1 {
		t.Errorf("NPC_HASOP(1 hidden): got %d, want 1 (TS truthy on \"hidden\")", got)
	}
}

func TestNpcHasOpMissing(t *testing.T) {
	mc := newTestConfigs()
	mc.npcs[7] = &objtype.NpcType{
		ID:       7,
		Name:     "Hans",
		Category: 99,
		Op:       []string{"Talk-to", "", ""},
	}
	npc := &mockNpc{typeID: 7}
	state := runNpcOp(t, npc, mc, OpNpcHasOp, []int{2})
	if got := state.PopInt(); got != 0 {
		t.Errorf("NPC_HASOP(2 empty): got %d, want 0", got)
	}
}

func TestNpcHasOpOutOfRange(t *testing.T) {
	mc := newTestConfigs()
	mc.npcs[7] = &objtype.NpcType{
		ID: 7,
		Op: []string{"Talk-to", "", ""},
	}
	npc := &mockNpc{typeID: 7}
	// op=0 is below 1-based range → 0.
	state := runNpcOp(t, npc, mc, OpNpcHasOp, []int{0})
	if got := state.PopInt(); got != 0 {
		t.Errorf("NPC_HASOP(0 OOB low): got %d, want 0", got)
	}
	// op=99 is far above range → 0.
	state = runNpcOp(t, npc, mc, OpNpcHasOp, []int{99})
	if got := state.PopInt(); got != 0 {
		t.Errorf("NPC_HASOP(99 OOB high): got %d, want 0", got)
	}
}

func TestNpcSay(t *testing.T) {
	npc := &mockNpc{typeID: 7}
	sf := &ScriptFile{
		Name:             "[npcsay,test]",
		Opcodes:          []Opcode{OpPushConstantString, OpNpcSay, OpReturn},
		IntOperands:      []int32{0, 0, 0},
		StringOperands:   []string{"hello", "", ""},
		InstructionCount: 3,
	}
	state := Init(sf, nil, false, nil, nil)
	state.ActiveNpc = npc
	state.Pointers |= PtrActiveNpc
	if err := Execute(state); err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if got, want := npc.sayCalls, []string{"hello"}; len(got) != 1 || got[0] != want[0] {
		t.Errorf("sayCalls: got %v, want %v", got, want)
	}
}

func TestNpcSayRequiresActiveNpc(t *testing.T) {
	sf := &ScriptFile{
		Name:             "[npcsay_noactive,test]",
		Opcodes:          []Opcode{OpPushConstantString, OpNpcSay, OpReturn},
		IntOperands:      []int32{0, 0, 0},
		StringOperands:   []string{"hello", "", ""},
		InstructionCount: 3,
	}
	state := Init(sf, nil, false, nil, nil)
	// state.ActiveNpc intentionally left nil.
	err := Execute(state)
	if err == nil {
		t.Fatalf("Execute: got nil err, want NPC_SAY: no active npc")
	}
	if got := err.Error(); got != "npc_say Required pointer: ActiveNpc, current: " {
		t.Errorf("err: got %q, want substring 'NPC_SAY: no active npc'", got)
	}
}

func TestNpcOpsRequireActiveNpc(t *testing.T) {
	cases := []struct {
		name    string
		op      Opcode
		inputs  []int // pre-pushed int inputs
		wantMsg string
	}{
		{"NPC_TYPE", OpNpcType, nil, "Required pointer: ActiveNpc, current: "},
		{"NPC_COORD", OpNpcCoord, nil, "Required pointer: ActiveNpc, current: "},
		{"NPC_STAT", OpNpcStat, []int{0}, "Required pointer: ActiveNpc, current: "},
		{"NPC_BASESTAT", OpNpcBaseStat, []int{0}, "Required pointer: ActiveNpc, current: "},
		{"NPC_NAME", OpNpcName, nil, "Required pointer: ActiveNpc, current: "},
		{"NPC_HASOP", OpNpcHasOp, []int{1}, "Required pointer: ActiveNpc, current: "},
		{"NPC_UID", OpNpcUID, nil, "Required pointer: ActiveNpc, current: "},
		{"NPC_CATEGORY", OpNpcCategory, nil, "Required pointer: ActiveNpc, current: "},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			sf := &ScriptFile{
				Name:             "test_noactive_" + tc.name,
				Opcodes:          []Opcode{tc.op, OpReturn},
				IntOperands:      []int32{0, 0},
				StringOperands:   []string{"", ""},
				InstructionCount: 2,
			}
			state := Init(sf, nil, false, nil, nil)
			for _, v := range tc.inputs {
				state.PushInt(v)
			}
			err := Execute(state)
			if err == nil {
				t.Fatalf("%s: expected error, got nil", tc.name)
			}
			if !strings.Contains(err.Error(), tc.wantMsg) {
				t.Errorf("%s: error %q does not contain %q", tc.name, err.Error(), tc.wantMsg)
			}
		})
	}
}

func TestNpcAnim(t *testing.T) {
	npc := &mockNpc{typeID: 7}
	// Push seq=42, push delay=3, NPC_ANIM. delay is on top per TS.
	sf := &ScriptFile{
		Name:             "[npcanim,test]",
		Opcodes:          []Opcode{OpPushConstantInt, OpPushConstantInt, OpNpcAnim, OpReturn},
		IntOperands:      []int32{42, 3, 0, 0},
		StringOperands:   []string{"", "", "", ""},
		InstructionCount: 4,
	}
	state := Init(sf, nil, false, nil, nil)
	state.ActiveNpc = npc
	state.Pointers |= PtrActiveNpc
	if err := Execute(state); err != nil {
		t.Fatalf("Execute: %v", err)
	}
	want := []struct{ id, delay int }{{42, 3}}
	if !reflect.DeepEqual(npc.animCalls, want) {
		t.Errorf("animCalls: got %v, want %v", npc.animCalls, want)
	}
}

func TestNpcFaceSquare(t *testing.T) {
	npc := &mockNpc{typeID: 7}
	// Packed coord: level=0, x=3222, z=3218 → (0<<28)|(3222<<14)|3218
	coord := int32((3222 << 14) | 3218)
	sf := &ScriptFile{
		Name:             "[npcfacesquare,test]",
		Opcodes:          []Opcode{OpPushConstantInt, OpNpcFaceSquare, OpReturn},
		IntOperands:      []int32{coord, 0, 0},
		StringOperands:   []string{"", "", ""},
		InstructionCount: 3,
	}
	state := Init(sf, nil, false, nil, nil)
	state.ActiveNpc = npc
	state.Pointers |= PtrActiveNpc
	if err := Execute(state); err != nil {
		t.Fatalf("Execute: %v", err)
	}
	want := []struct{ x, z int }{{3222, 3218}}
	if !reflect.DeepEqual(npc.faceCoordCalls, want) {
		t.Errorf("faceCoordCalls: got %v, want %v", npc.faceCoordCalls, want)
	}
}

func TestHandleNpcChangeTypePassesDuration(t *testing.T) {
	npc := &mockNpc{typeID: 7}
	// Push newType=42, push duration=100, NPC_CHANGETYPE. duration on top
	// (TS order: popInts(2) returns [id, duration]).
	sf := &ScriptFile{
		Name:             "[npcchangetype,test]",
		Opcodes:          []Opcode{OpPushConstantInt, OpPushConstantInt, OpNpcChangeType, OpReturn},
		IntOperands:      []int32{42, 100, 0, 0},
		StringOperands:   []string{"", "", "", ""},
		InstructionCount: 4,
	}
	state := Init(sf, nil, false, nil, nil)
	state.ActiveNpc = npc
	state.Pointers |= PtrActiveNpc
	state.Configs = &mockConfigs{npcs: map[int]*objtype.NpcType{42: {ConfigType: objtype.ConfigType{ID: 42}}}}
	if err := Execute(state); err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if len(npc.changeTypeCalls) != 1 {
		t.Fatalf("changeTypeCalls: got %d, want 1", len(npc.changeTypeCalls))
	}
	if got := npc.changeTypeCalls[0]; got.newType != 42 || got.duration != 100 {
		t.Errorf("changeTypeCalls[0]: got (newType=%d, duration=%d), want (42, 100)",
			got.newType, got.duration)
	}
}

// TestHandleNpcChangeTypeKeepAllDispatch verifies that opcode 2506
// pops (newType, duration) in TS order and calls ChangeTypeKeepAll.
func TestHandleNpcChangeTypeKeepAllDispatch(t *testing.T) {
	npc := &mockNpc{typeID: 7}
	mc := &mockConfigs{npcs: map[int]*objtype.NpcType{42: {ConfigType: objtype.ConfigType{ID: 42}}}}
	state := runNpcOp(t, npc, mc, OpNpcChangeTypeKeepAll, []int{42, 100}) // id=42, duration=100
	_ = state

	if len(npc.changeTypeKeepAllCalls) != 1 {
		t.Fatalf("changeTypeKeepAllCalls: got %d entries, want 1", len(npc.changeTypeKeepAllCalls))
	}
	got := npc.changeTypeKeepAllCalls[0]
	if got.newType != 42 || got.duration != 100 {
		t.Errorf("call: got {newType=%d, duration=%d}, want {42, 100}", got.newType, got.duration)
	}
	if len(npc.changeTypeCalls) != 0 {
		t.Errorf("changeTypeCalls: got %d, want 0 (KEEPALL should not dispatch through ChangeType)",
			len(npc.changeTypeCalls))
	}
}

func TestNpcMutatingOpsRequireActiveNpc_S6c(t *testing.T) {
	cases := []struct {
		op   Opcode
		name string
	}{
		{OpNpcAnim, "NPC_ANIM"},
		{OpNpcFaceSquare, "NPC_FACESQUARE"},
		{OpNpcChangeType, "NPC_CHANGETYPE"},
		{OpNpcChangeTypeKeepAll, "NPC_CHANGETYPE_KEEPALL"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			sf := &ScriptFile{
				Name: "[noactive," + tc.name + "]",
				// Push enough ints so the handler's pops don't underflow:
				// NPC_FACESQUARE needs 1, NPC_ANIM/NPC_CHANGETYPE need 2.
				Opcodes:          []Opcode{OpPushConstantInt, OpPushConstantInt, tc.op, OpReturn},
				IntOperands:      []int32{0, 0, 0, 0},
				StringOperands:   []string{"", "", "", ""},
				InstructionCount: 4,
			}
			state := Init(sf, nil, false, nil, nil)
			// ActiveNpc intentionally nil.
			err := Execute(state)
			if err == nil {
				t.Fatalf("Execute: got nil err, want %q: no active npc", tc.name)
			}
			if want := strings.ToLower(tc.name) + " Required pointer: ActiveNpc, current: "; err.Error() != want {
				t.Errorf("err: got %q, want %q", err, want)
			}
		})
	}
}

func TestNpcDamage(t *testing.T) {
	npc := &mockNpc{typeID: 7}
	// Push type=1, push amount=3, NPC_DAMAGE. amount is on top per TS.
	sf := &ScriptFile{
		Name:             "[npcdamage,test]",
		Opcodes:          []Opcode{OpPushConstantInt, OpPushConstantInt, OpNpcDamage, OpReturn},
		IntOperands:      []int32{1, 3, 0, 0},
		StringOperands:   []string{"", "", "", ""},
		InstructionCount: 4,
	}
	state := Init(sf, nil, false, nil, nil)
	state.ActiveNpc = npc
	state.Pointers |= PtrActiveNpc
	if err := Execute(state); err != nil {
		t.Fatalf("Execute: %v", err)
	}
	want := []struct{ amount, dmgType int }{{3, 1}}
	if !reflect.DeepEqual(npc.damageCalls, want) {
		t.Errorf("damageCalls: got %v, want %v", npc.damageCalls, want)
	}
}

func TestNpcDamageRequiresActiveNpc(t *testing.T) {
	sf := &ScriptFile{
		Name:             "[npcdamage_noactive,test]",
		Opcodes:          []Opcode{OpPushConstantInt, OpPushConstantInt, OpNpcDamage, OpReturn},
		IntOperands:      []int32{0, 0, 0, 0},
		StringOperands:   []string{"", "", "", ""},
		InstructionCount: 4,
	}
	state := Init(sf, nil, false, nil, nil)
	err := Execute(state)
	if err == nil {
		t.Fatalf("Execute: got nil err, want NPC_DAMAGE no-active-npc error")
	}
	if err.Error() != "npc_damage Required pointer: ActiveNpc, current: " {
		t.Errorf("err: got %q, want substring 'NPC_DAMAGE: no active npc'", err)
	}
}

// TestHandleNpcQueueEnqueues — NPC_QUEUE pops (delay, arg, queueID)
// in that order (top of stack = delay) and maps queueID (0-19, TS
// QueueValid) to TriggerAiQueue1 + queueID - 1.
func TestHandleNpcQueueEnqueues(t *testing.T) {
	npc := &mockNpc{}
	sf := &ScriptFile{
		Name: "test_npc_queue",
		Opcodes: []Opcode{
			OpPushConstantInt, // push queueID (3)
			OpPushConstantInt, // push arg (42)
			OpPushConstantInt, // push delay (5)
			OpNpcQueue,
			OpReturn,
		},
		IntOperands: []int32{3, 42, 5, 0, 0},
	}
	state := Init(sf, nil, false, nil, nil)
	state.ActiveNpc = npc
	state.Pointers |= PtrActiveNpc

	if err := Execute(state); err != nil {
		t.Fatalf("Execute: %v", err)
	}

	if len(npc.enqueueCalls) != 1 {
		t.Fatalf("enqueueCalls: got %d, want 1", len(npc.enqueueCalls))
	}
	call := npc.enqueueCalls[0]
	if call.trigger != TriggerAiQueue3 {
		t.Errorf("trigger: got %v, want TriggerAiQueue3", call.trigger)
	}
	if call.delay != 5 {
		t.Errorf("delay: got %d, want 5", call.delay)
	}
	if call.lastIntArg != 42 {
		t.Errorf("lastIntArg: got %d, want 42", call.lastIntArg)
	}
}

// TestHandleNpcQueueWithoutActiveNpcErrors — defensive nil check.
func TestHandleNpcQueueWithoutActiveNpcErrors(t *testing.T) {
	sf := &ScriptFile{
		Name: "npc_queue_no_npc",
		Opcodes: []Opcode{
			OpPushConstantInt, OpPushConstantInt, OpPushConstantInt,
			OpNpcQueue, OpReturn,
		},
		IntOperands: []int32{1, 0, 0, 0, 0},
	}
	state := Init(sf, nil, false, nil, nil)
	// state.ActiveNpc intentionally nil.

	err := Execute(state)
	if err == nil {
		t.Fatalf("Execute: want error, got nil")
	}
	want := "no active npc"
	if got := err.Error(); got != "npc_queue Required pointer: ActiveNpc, current: " {
		t.Errorf("error: got %q, want %q", got, want)
	}
}

// TestHandleNpcQueueOutOfRangeErrors — queueID out of [1, 20]. Pins
// the corrected closed range (goscape deviation from TS-literal
// [0, 19] — see checkQueue doc).
func TestHandleNpcQueueOutOfRangeErrors(t *testing.T) {
	cases := []struct {
		name    string
		queueID int32
		wantErr string
	}{
		{"negative", -1, "npc_queue An input for a AIQueue was out of range. Range should be: 0 to 19. Input was -1."},
		{"zero", 0, "npc_queue npc queue 0 does not exist"},
		{"twentyone", 21, "npc_queue An input for a AIQueue was out of range. Range should be: 0 to 19. Input was 21."},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			npc := &mockNpc{}
			sf := &ScriptFile{
				Name: "npc_queue_invalid_id",
				Opcodes: []Opcode{
					OpPushConstantInt, // queueID
					OpPushConstantInt, // arg
					OpPushConstantInt, // delay
					OpNpcQueue,
					OpReturn,
				},
				IntOperands: []int32{tc.queueID, 0, 0, 0, 0},
			}
			state := Init(sf, nil, false, nil, nil)
			state.ActiveNpc = npc
			state.Pointers |= PtrActiveNpc

			err := Execute(state)
			if err == nil {
				t.Fatalf("Execute: want error, got nil")
			}
			if got := err.Error(); !strings.Contains(got, tc.wantErr) {
				t.Errorf("error: got %q, want substring %q", got, tc.wantErr)
			}
			if len(npc.enqueueCalls) != 0 {
				t.Errorf("enqueueCalls: got %d, want 0 (must not enqueue on rejection)",
					len(npc.enqueueCalls))
			}
		})
	}
}

// TestHandleNpcQueueRejectsZero pins the lower-bound tightening:
// queueID=0 (which TS-literal [0, 19] admitted, producing the
// inherited TriggerAiQueue1-1 garbage) is now rejected at the
// validator gate. Closes the lower half of the fencepost.
func TestHandleNpcQueueRejectsZero(t *testing.T) {
	npc := &mockNpc{}
	sf := &ScriptFile{
		Name: "npc_queue_zero_reject",
		Opcodes: []Opcode{
			OpPushConstantInt, // queueID = 0
			OpPushConstantInt, // arg = 0
			OpPushConstantInt, // delay = 0
			OpNpcQueue,
			OpReturn,
		},
		IntOperands: []int32{0, 0, 0, 0, 0},
	}
	state := Init(sf, nil, false, nil, nil)
	state.ActiveNpc = npc
	state.Pointers |= PtrActiveNpc

	err := Execute(state)
	if err == nil {
		t.Fatalf("Execute: want error for queueID=0 (now out of [1, 20]), got nil")
	}
	if !strings.Contains(err.Error(), "npc queue 0 does not exist") {
		t.Errorf("error: got %q, want substring %q", err.Error(),
			"npc queue 0 does not exist")
	}
	if len(npc.enqueueCalls) != 0 {
		t.Errorf("enqueueCalls: got %d, want 0 (must not enqueue on rejection)",
			len(npc.enqueueCalls))
	}
}

// TestHandleNpcQueueAcceptsTwenty pins the upper-bound widening:
// queueID=20 (which TS-literal [0, 19] rejected) now passes the
// validator and dispatches TriggerAiQueue20 (previously unreachable
// from script). Closes the upper half of the fencepost.
func TestHandleNpcQueueAcceptsTwenty(t *testing.T) {
	npc := &mockNpc{}
	sf := &ScriptFile{
		Name: "npc_queue_twenty",
		Opcodes: []Opcode{
			OpPushConstantInt, // queueID = 20
			OpPushConstantInt, // arg = 0
			OpPushConstantInt, // delay = 0
			OpNpcQueue,
			OpReturn,
		},
		IntOperands: []int32{20, 0, 0, 0, 0},
	}
	state := Init(sf, nil, false, nil, nil)
	state.ActiveNpc = npc
	state.Pointers |= PtrActiveNpc

	if err := Execute(state); err != nil {
		t.Fatalf("Execute: unexpected error %v (queueID=20 should pass corrected [1, 20])", err)
	}
	if len(npc.enqueueCalls) != 1 {
		t.Fatalf("enqueueCalls: got %d, want 1", len(npc.enqueueCalls))
	}
	// queueID=20 → trigger = TriggerAiQueue1 + (20-1) = TriggerAiQueue20
	if got, want := npc.enqueueCalls[0].trigger, TriggerAiQueue20; got != want {
		t.Errorf("trigger: got %d, want %d (TriggerAiQueue20)",
			got, want)
	}
}

// TestHandleNpcDelayWithoutActiveNpcErrors — defensive check when
// NPC_DELAY runs with no active npc anchored.
func TestHandleNpcDelayWithoutActiveNpcErrors(t *testing.T) {
	sf := &ScriptFile{
		Name:        "npc_delay_no_npc",
		Opcodes:     []Opcode{OpPushConstantInt, OpNpcDelay, OpReturn},
		IntOperands: []int32{3},
	}

	state := Init(sf, nil, false, nil, nil)
	// state.ActiveNpc intentionally left nil.

	err := Execute(state)
	if err == nil {
		t.Fatalf("Execute: want error, got nil")
	}
	want := "no active npc"
	if got := err.Error(); got != "npc_delay Required pointer: ActiveNpc, current: " {
		t.Errorf("error: got %q, want %q", got, want)
	}
}

// TestHandleNpcSetTimer — NPC_SETTIMER pops interval and calls
// ActiveNpc.SetTimer. Mirrors TS NpcOps.ts:278-280.
func TestHandleNpcSetTimer(t *testing.T) {
	npc := &mockNpc{}
	sf := &ScriptFile{
		Name: "test_npc_settimer",
		Opcodes: []Opcode{
			OpPushConstantInt, // push interval (42)
			OpNpcSetTimer,
			OpReturn,
		},
		IntOperands: []int32{42, 0, 0},
	}
	state := Init(sf, nil, false, nil, nil)
	state.ActiveNpc = npc
	state.Pointers |= PtrActiveNpc

	if err := Execute(state); err != nil {
		t.Fatalf("Execute: %v", err)
	}

	if len(npc.setTimerCalls) != 1 {
		t.Fatalf("setTimerCalls: got %d, want 1", len(npc.setTimerCalls))
	}
	if npc.setTimerCalls[0] != 42 {
		t.Errorf("setTimerCalls[0]: got %d, want 42", npc.setTimerCalls[0])
	}
}

// TestHandleNpcSetTimerWithoutActiveNpcErrors — defensive nil check.
func TestHandleNpcSetTimerWithoutActiveNpcErrors(t *testing.T) {
	sf := &ScriptFile{
		Name: "npc_settimer_no_npc",
		Opcodes: []Opcode{
			OpPushConstantInt, OpNpcSetTimer, OpReturn,
		},
		IntOperands: []int32{5, 0, 0},
	}
	state := Init(sf, nil, false, nil, nil)
	// state.ActiveNpc intentionally nil.

	err := Execute(state)
	if err == nil {
		t.Fatalf("Execute: want error, got nil")
	}
	want := "no active npc"
	if got := err.Error(); got != "npc_settimer Required pointer: ActiveNpc, current: " {
		t.Errorf("error: got %q, want %q", got, want)
	}
}

// TestHandleNpcSetTimerNullRejected — interval=-1 must return error
// (S7b back-fill of NumberNotNull check). mockNpc.SetTimer must NOT be
// called. Mirrors TS NpcOps.ts:278-280 with check(..., NumberNotNull).
func TestHandleNpcSetTimerNullRejected(t *testing.T) {
	npc := &mockNpc{}
	sf := &ScriptFile{
		Name: "npc_settimer_null",
		Opcodes: []Opcode{
			OpPushConstantInt, // push interval (-1)
			OpNpcSetTimer,
			OpReturn,
		},
		IntOperands: []int32{-1, 0, 0},
	}
	state := Init(sf, nil, false, nil, nil)
	state.ActiveNpc = npc
	state.Pointers |= PtrActiveNpc

	err := Execute(state)
	if err == nil {
		t.Fatalf("Execute: want error for interval=-1, got nil")
	}
	want := "An input number was null(-1)."
	if !strings.Contains(err.Error(), want) {
		t.Errorf("error: got %q, want contains %q", err.Error(), want)
	}
	if len(npc.setTimerCalls) != 0 {
		t.Errorf("SetTimer should not be called on null input, got %d calls", len(npc.setTimerCalls))
	}
}

// TestHandleNpcSetHunt — NPC_SETHUNT pops range and calls
// ActiveNpc.SetHuntRange. Mirrors TS NpcOps.ts:174-176.
func TestHandleNpcSetHunt(t *testing.T) {
	npc := &mockNpc{}
	sf := &ScriptFile{
		Name: "test_npc_sethunt",
		Opcodes: []Opcode{
			OpPushConstantInt, // push range (15)
			OpNpcSetHunt,
			OpReturn,
		},
		IntOperands: []int32{15, 0, 0},
	}
	state := Init(sf, nil, false, nil, nil)
	state.ActiveNpc = npc
	state.Pointers |= PtrActiveNpc

	if err := Execute(state); err != nil {
		t.Fatalf("Execute: %v", err)
	}

	if len(npc.setHuntRangeCalls) != 1 {
		t.Fatalf("setHuntRangeCalls: got %d, want 1", len(npc.setHuntRangeCalls))
	}
	if npc.setHuntRangeCalls[0] != 15 {
		t.Errorf("setHuntRangeCalls[0]: got %d, want 15", npc.setHuntRangeCalls[0])
	}
}

// TestHandleNpcSetHuntWithoutActiveNpcErrors — defensive nil check.
func TestHandleNpcSetHuntWithoutActiveNpcErrors(t *testing.T) {
	sf := &ScriptFile{
		Name: "npc_sethunt_no_npc",
		Opcodes: []Opcode{
			OpPushConstantInt, OpNpcSetHunt, OpReturn,
		},
		IntOperands: []int32{5, 0, 0},
	}
	state := Init(sf, nil, false, nil, nil)
	// state.ActiveNpc intentionally nil.

	err := Execute(state)
	if err == nil {
		t.Fatalf("Execute: want error, got nil")
	}
	want := "no active npc"
	if got := err.Error(); got != "npc_sethunt Required pointer: ActiveNpc, current: " {
		t.Errorf("error: got %q, want %q", got, want)
	}
}

// TestHandleNpcSetHuntMode — NPC_SETHUNTMODE with both positive and
// -1 (clear) values. Mirrors TS NpcOps.ts:178-186.
func TestHandleNpcSetHuntMode(t *testing.T) {
	npc := &mockNpc{}
	sf := &ScriptFile{
		Name: "test_npc_sethuntmode",
		Opcodes: []Opcode{
			OpPushConstantInt, // push mode (3)
			OpNpcSetHuntMode,
			OpPushConstantInt, // push mode (-1, clear)
			OpNpcSetHuntMode,
			OpReturn,
		},
		IntOperands: []int32{3, 0, -1, 0, 0},
	}
	state := Init(sf, nil, false, nil, nil)
	state.ActiveNpc = npc
	state.Pointers |= PtrActiveNpc
	state.Configs = &mockConfigs{
		hunts: map[int]*objtype.HuntType{3: objtype.NewHuntType(3)},
	}

	if err := Execute(state); err != nil {
		t.Fatalf("Execute: %v", err)
	}

	if len(npc.setHuntModeCalls) != 2 {
		t.Fatalf("setHuntModeCalls: got %d, want 2", len(npc.setHuntModeCalls))
	}
	if npc.setHuntModeCalls[0] != 3 {
		t.Errorf("setHuntModeCalls[0]: got %d, want 3", npc.setHuntModeCalls[0])
	}
	if npc.setHuntModeCalls[1] != -1 {
		t.Errorf("setHuntModeCalls[1]: got %d, want -1 (clear)", npc.setHuntModeCalls[1])
	}
}

// TestHandleNpcSetHuntMode_ClearBypassesRegistry — verifies the -1
// sentinel bypasses the HuntType registry check (so a script may clear
// the hunt mode even when no hunt.dat is loaded). Mirrors the TS
// huntTypeId === -1 short-circuit at NpcOps.ts:182-183.
func TestHandleNpcSetHuntMode_ClearBypassesRegistry(t *testing.T) {
	npc := &mockNpc{}
	sf := &ScriptFile{
		Name: "test_npc_sethuntmode_clear",
		Opcodes: []Opcode{
			OpPushConstantInt,
			OpNpcSetHuntMode,
			OpReturn,
		},
		IntOperands: []int32{-1, 0, 0},
	}
	state := Init(sf, nil, false, nil, nil)
	state.ActiveNpc = npc
	state.Pointers |= PtrActiveNpc
	// Nil Configs — only the -1 sentinel branch should succeed here.

	if err := Execute(state); err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if len(npc.setHuntModeCalls) != 1 || npc.setHuntModeCalls[0] != -1 {
		t.Errorf("setHuntModeCalls: got %v, want [-1]", npc.setHuntModeCalls)
	}
}

// TestHandleNpcSetHuntMode_UnknownIDAborts — an unregistered HuntType
// id (here 999) must abort the script before SetHuntMode is called,
// matching the TS check(huntTypeId, HuntTypeValid) throw at
// NpcOps.ts:185.
func TestHandleNpcSetHuntMode_UnknownIDAborts(t *testing.T) {
	npc := &mockNpc{}
	sf := &ScriptFile{
		Name: "test_npc_sethuntmode_unknown",
		Opcodes: []Opcode{
			OpPushConstantInt,
			OpNpcSetHuntMode,
			OpReturn,
		},
		IntOperands: []int32{999, 0, 0},
	}
	state := Init(sf, nil, false, nil, nil)
	state.ActiveNpc = npc
	state.Pointers |= PtrActiveNpc
	state.Configs = &mockConfigs{
		hunts: map[int]*objtype.HuntType{3: objtype.NewHuntType(3)},
	}

	err := Execute(state)
	if err == nil {
		t.Fatalf("Execute: want error, got nil")
	}
	if err.Error() != "npc_sethuntmode An input for a Hunt type was not valid to use. Input was 999." {
		t.Errorf("error should mention opcode and offending id: %v", err)
	}
	if len(npc.setHuntModeCalls) != 0 {
		t.Errorf("SetHuntMode should not have been called on abort, got calls=%v", npc.setHuntModeCalls)
	}
}

// TestCheckHuntType — direct validator unit test mirroring
// TestCheckNpcType. Covers loaded id, unloaded id, negative id, and
// nil Configs.
func TestCheckHuntType(t *testing.T) {
	s := &ScriptState{Configs: &mockConfigs{
		hunts: map[int]*objtype.HuntType{7: objtype.NewHuntType(7)},
	}}

	if err := checkHuntType(s, 7, "TEST"); err != nil {
		t.Errorf("checkHuntType(7) with loaded type: unexpected error %v", err)
	}
	if err := checkHuntType(s, 8, "TEST"); err == nil {
		t.Errorf("checkHuntType(8) with unloaded type: want error")
	} else if err.Error() != "An input for a Hunt type was not valid to use. Input was 8." {
		t.Errorf("error should carry op prefix and offending id: %v", err)
	}
	if err := checkHuntType(s, -1, "TEST"); err == nil {
		t.Errorf("checkHuntType(-1): want error (callers must short-circuit -1 before calling)")
	}

	s2 := &ScriptState{}
	if err := checkHuntType(s2, 7, "TEST"); err == nil {
		t.Errorf("checkHuntType with nil Configs: want error")
	}
}

// TestHandleNpcSetHuntModeWithoutActiveNpcErrors — defensive nil check.
func TestHandleNpcSetHuntModeWithoutActiveNpcErrors(t *testing.T) {
	sf := &ScriptFile{
		Name: "npc_sethuntmode_no_npc",
		Opcodes: []Opcode{
			OpPushConstantInt, OpNpcSetHuntMode, OpReturn,
		},
		IntOperands: []int32{3, 0, 0},
	}
	state := Init(sf, nil, false, nil, nil)

	err := Execute(state)
	if err == nil {
		t.Fatalf("Execute: want error, got nil")
	}
	want := "no active npc"
	if got := err.Error(); got != "npc_sethuntmode Required pointer: ActiveNpc, current: " {
		t.Errorf("error: got %q, want %q", got, want)
	}
}

// --- S7f Task 2: NPC_FIND handler tests --------------------------------

// newNpcFindState constructs a ScriptState with IntOperands[PC]=operand,
// pushes (coord, npcTypeID, distance, huntvis) onto the int stack in
// the order the handler expects, wires a Configs that treats every id
// in loaded as a valid NpcType, and binds a mockNpcLookup as state.Npcs.
func newNpcFindState(t *testing.T, operand int32, coord, npcTypeID, distance, huntvis int, loaded map[int]bool, lookup *mockNpcLookup) *ScriptState {
	t.Helper()
	s := &ScriptState{
		Script:      &ScriptFile{IntOperands: []int32{operand}},
		PC:          0,
		Configs:     newTestConfigsWithNpcTypes(loaded),
		Npcs:        lookup,
		Pointers:    0,
		IntStack:    make([]int, StackCapacity),
		StringStack: make([]string, StackCapacity),
	}
	// Push in the order: coord, npcType, distance, huntvis (matches
	// TS popInts(4) = [coord, npc, distance, checkVis] where coord
	// was pushed first).
	s.PushInt(coord)
	s.PushInt(npcTypeID)
	s.PushInt(distance)
	s.PushInt(huntvis)
	return s
}

func TestNpcFind_SingleMatch(t *testing.T) {
	foundNpc := &mockNpc{typeID: 7}
	lookup := &mockNpcLookup{byType: foundNpc}
	coord := (2 << 28) | (3200 << 14) | 3300
	s := newNpcFindState(t, 0, coord, 7, 10, 0, map[int]bool{7: true}, lookup)

	if err := handleNpcFind(s); err != nil {
		t.Fatalf("handleNpcFind: %v", err)
	}
	if got := s.PopInt(); got != 1 {
		t.Errorf("push: got %d, want 1", got)
	}
	if s.ActiveNpc != foundNpc {
		t.Errorf("ActiveNpc: got %v, want %v", s.ActiveNpc, foundNpc)
	}
	if s.Pointers&PtrActiveNpc == 0 {
		t.Error("PtrActiveNpc should be set")
	}
	if lookup.byTypeCalls != 1 {
		t.Errorf("byTypeCalls: got %d, want 1", lookup.byTypeCalls)
	}
	// Cross-check: handler passed (level, x, z, dist, typeID, huntvis).
	wantArgs := []int{2, 3200, 3300, 10, 7, 0}
	if !slices.Equal(lookup.lastArgs, wantArgs) {
		t.Errorf("lastArgs: got %v, want %v", lookup.lastArgs, wantArgs)
	}
}

func TestNpcFind_NoMatch(t *testing.T) {
	lookup := &mockNpcLookup{byType: nil} // no match
	coord := (0 << 28) | (50 << 14) | 50
	s := newNpcFindState(t, 0, coord, 7, 10, 0, map[int]bool{7: true}, lookup)

	if err := handleNpcFind(s); err != nil {
		t.Fatalf("handleNpcFind: %v", err)
	}
	if got := s.PopInt(); got != 0 {
		t.Errorf("push: got %d, want 0", got)
	}
	if s.ActiveNpc != nil {
		t.Errorf("ActiveNpc should be nil, got %v", s.ActiveNpc)
	}
	if s.Pointers&PtrActiveNpc != 0 {
		t.Error("PtrActiveNpc should NOT be set on miss")
	}
}

func TestNpcFind_NilNpcLookup(t *testing.T) {
	coord := (0 << 28) | (50 << 14) | 50
	s := newNpcFindState(t, 0, coord, 7, 10, 0, map[int]bool{7: true}, nil)
	s.Npcs = nil // explicit

	if err := handleNpcFind(s); err != nil {
		t.Fatalf("handleNpcFind with nil Npcs: %v", err)
	}
	if got := s.PopInt(); got != 0 {
		t.Errorf("nil Npcs should degrade to not-found (push 0); got %d", got)
	}
	if s.Pointers&PtrActiveNpc != 0 {
		t.Error("PtrActiveNpc should NOT be set when Npcs is nil")
	}
}

// TestNpcFind_NilNpcLookupStillValidates pins the invariant that
// validators run BEFORE the nil-Npcs short-circuit. A regression that
// checked s.Npcs first and pushed 0 without validating would pass
// TestNpcFind_NilNpcLookup but fail here (passes invalid coord with
// nil Npcs and expects the validator error, not a silent push-0).
func TestNpcFind_NilNpcLookupStillValidates(t *testing.T) {
	s := newNpcFindState(t, 0, -1, 7, 10, 0, map[int]bool{7: true}, nil)
	s.Npcs = nil

	if err := handleNpcFind(s); err == nil {
		t.Fatal("expected validator error for coord=-1 even with nil Npcs")
	} else if !strings.Contains(err.Error(), "An input for a Coord was out of range.") {
		t.Errorf("wrong error: %v", err)
	}
}

func TestNpcFind_IntOperandZero(t *testing.T) {
	foundNpc := &mockNpc{typeID: 7}
	lookup := &mockNpcLookup{byType: foundNpc}
	s := newNpcFindState(t, 0, 0, 7, 10, 0, map[int]bool{7: true}, lookup)

	if err := handleNpcFind(s); err != nil {
		t.Fatal(err)
	}
	if s.ActiveNpc != foundNpc {
		t.Errorf("operand=0 should set ActiveNpc, got %v", s.ActiveNpc)
	}
	if s.OtherActiveNpc != nil {
		t.Errorf("operand=0 should leave OtherActiveNpc nil, got %v", s.OtherActiveNpc)
	}
	if s.Pointers&PtrActiveNpc == 0 {
		t.Error("operand=0 should set PtrActiveNpc")
	}
	if s.Pointers&PtrActiveNpc2 != 0 {
		t.Error("operand=0 should NOT set PtrActiveNpc2")
	}
}

func TestNpcFind_IntOperandOne(t *testing.T) {
	foundNpc := &mockNpc{typeID: 7}
	lookup := &mockNpcLookup{byType: foundNpc}
	s := newNpcFindState(t, 1, 0, 7, 10, 0, map[int]bool{7: true}, lookup)

	if err := handleNpcFind(s); err != nil {
		t.Fatal(err)
	}
	if s.OtherActiveNpc != foundNpc {
		t.Errorf("operand=1 should set OtherActiveNpc, got %v", s.OtherActiveNpc)
	}
	if s.ActiveNpc != nil {
		t.Errorf("operand=1 should leave ActiveNpc nil, got %v", s.ActiveNpc)
	}
	if s.Pointers&PtrActiveNpc2 == 0 {
		t.Error("operand=1 should set PtrActiveNpc2")
	}
	if s.Pointers&PtrActiveNpc != 0 {
		t.Error("operand=1 should NOT set PtrActiveNpc")
	}
}

func TestNpcFind_InvalidCoord(t *testing.T) {
	lookup := &mockNpcLookup{}
	s := newNpcFindState(t, 0, -1, 7, 10, 0, map[int]bool{7: true}, lookup)
	if err := handleNpcFind(s); err == nil {
		t.Fatal("expected error for coord=-1")
	} else if !strings.Contains(err.Error(), "An input for a Coord was out of range.") {
		t.Errorf("wrong error: %v", err)
	}
	if lookup.byTypeCalls != 0 {
		t.Errorf("lookup should NOT be called on validator failure; calls=%d", lookup.byTypeCalls)
	}
}

func TestNpcFind_InvalidNpcType(t *testing.T) {
	lookup := &mockNpcLookup{}
	s := newNpcFindState(t, 0, 0, 999, 10, 0, map[int]bool{7: true}, lookup) // 999 not loaded
	if err := handleNpcFind(s); err == nil {
		t.Fatal("expected error for unloaded npcType")
	} else if err.Error() != "An input for a Npc type was not valid to use. Input was 999." {
		t.Errorf("wrong error: %v", err)
	}
	if lookup.byTypeCalls != 0 {
		t.Errorf("lookup should NOT be called; calls=%d", lookup.byTypeCalls)
	}
}

func TestNpcFind_NullDistance(t *testing.T) {
	lookup := &mockNpcLookup{}
	s := newNpcFindState(t, 0, 0, 7, -1, 0, map[int]bool{7: true}, lookup)
	if err := handleNpcFind(s); err == nil {
		t.Fatal("expected error for distance=-1 (NumberNotNull)")
	} else if err.Error() != "An input number was null(-1)." {
		t.Errorf("error should carry op prefix: %v", err)
	}
	if lookup.byTypeCalls != 0 {
		t.Errorf("lookup should NOT be called; calls=%d", lookup.byTypeCalls)
	}
}

func TestNpcFind_InvalidHuntVis(t *testing.T) {
	lookup := &mockNpcLookup{}
	s := newNpcFindState(t, 0, 0, 7, 10, 3, map[int]bool{7: true}, lookup) // 3 out of range
	if err := handleNpcFind(s); err == nil {
		t.Fatal("expected error for huntvis=3")
	} else if !strings.Contains(err.Error(), "An input for a HuntVis was out of range.") {
		t.Errorf("wrong error: %v", err)
	}
	if lookup.byTypeCalls != 0 {
		t.Errorf("lookup should NOT be called; calls=%d", lookup.byTypeCalls)
	}
}

// --- S7f Task 2: NPC_FINDCAT handler tests -----------------------------

// newNpcFindCatState is the NPC_FINDCAT analogue of newNpcFindState.
// Pushes (coord, category, distance, huntvis). NPC_FINDCAT validates
// CategoryType (not NpcType), so Configs is seeded with categories [0, 32)
// via newTestConfigs(). The loaded parameter is unused but retained for
// call-site symmetry with newNpcFindState.
func newNpcFindCatState(t *testing.T, operand int32, coord, category, distance, huntvis int, _ map[int]bool, lookup *mockNpcLookup) *ScriptState {
	t.Helper()
	s := &ScriptState{
		Script:      &ScriptFile{IntOperands: []int32{operand}},
		PC:          0,
		Configs:     newTestConfigs(),
		Npcs:        lookup,
		Pointers:    0,
		IntStack:    make([]int, StackCapacity),
		StringStack: make([]string, StackCapacity),
	}
	s.PushInt(coord)
	s.PushInt(category)
	s.PushInt(distance)
	s.PushInt(huntvis)
	return s
}

func TestNpcFindCat_SingleMatch(t *testing.T) {
	foundNpc := &mockNpc{typeID: 12}
	lookup := &mockNpcLookup{byCategory: foundNpc}
	coord := (1 << 28) | (1000 << 14) | 1000
	s := newNpcFindCatState(t, 0, coord, 5, 15, 1, nil, lookup)

	if err := handleNpcFindCat(s); err != nil {
		t.Fatalf("handleNpcFindCat: %v", err)
	}
	if got := s.PopInt(); got != 1 {
		t.Errorf("push: got %d, want 1", got)
	}
	if s.ActiveNpc != foundNpc {
		t.Error("ActiveNpc should be the found NPC")
	}
	if s.Pointers&PtrActiveNpc == 0 {
		t.Error("PtrActiveNpc should be set on hit")
	}
	if lookup.byCategoryCalls != 1 {
		t.Errorf("byCategoryCalls: got %d, want 1", lookup.byCategoryCalls)
	}
	wantArgs := []int{1, 1000, 1000, 15, 5, 1} // level, x, z, dist, cat, huntvis
	if !slices.Equal(lookup.lastArgs, wantArgs) {
		t.Errorf("lastArgs: got %v, want %v", lookup.lastArgs, wantArgs)
	}
}

func TestNpcFindCat_NoMatch(t *testing.T) {
	lookup := &mockNpcLookup{byCategory: nil}
	s := newNpcFindCatState(t, 0, 0, 5, 10, 0, nil, lookup)

	if err := handleNpcFindCat(s); err != nil {
		t.Fatal(err)
	}
	if got := s.PopInt(); got != 0 {
		t.Errorf("push: got %d, want 0", got)
	}
}

func TestNpcFindCat_NullCategory(t *testing.T) {
	lookup := &mockNpcLookup{}
	s := newNpcFindCatState(t, 0, 0, -1, 10, 0, nil, lookup)

	if err := handleNpcFindCat(s); err == nil {
		t.Fatal("expected error for category=-1")
	} else if !strings.Contains(err.Error(), "An input for a Cat type was not valid to use. Input was -1.") {
		t.Errorf("wrong error: %v", err)
	}
	if lookup.byCategoryCalls != 0 {
		t.Errorf("lookup should NOT be called; calls=%d", lookup.byCategoryCalls)
	}
}

// TestNpcFindCat_OOBCategoryRejects pins TS NpcOps.ts:373 —
// check(npcCategory, CategoryTypeValid). The validator at
// handlers_npc.go's checkCategoryType now performs the full bound
// check (0 <= n < count); an OOB category int rejects with the
// sibling-pattern message BEFORE reaching FindClosestNpcByCategory.
// Closes h-npc-3 (audit row in 2026-05-28 fresh audit).
func TestNpcFindCat_OOBCategoryRejects(t *testing.T) {
	foundNpc := &mockNpc{typeID: 12}
	lookup := &mockNpcLookup{byCategory: foundNpc}
	// 999999 is far above the seeded category range (0..31) in
	// newTestConfigs — checkCategoryType must reject before the
	// handler dispatches to the lookup.
	s := newNpcFindCatState(t, 0, 0, 999999, 10, 0, nil, lookup)

	err := handleNpcFindCat(s)
	if err == nil {
		t.Fatalf("handleNpcFindCat with OOB category: want error, got nil")
	}
	if !strings.Contains(err.Error(), "An input for a Cat type was not valid to use. Input was 999999.") {
		t.Errorf("wrong error: %v", err)
	}
	if lookup.byCategoryCalls != 0 {
		t.Errorf("lookup should NOT be called when validator rejects; calls=%d", lookup.byCategoryCalls)
	}
}

// --- S7f Task 2: NPC_FINDEXACT handler tests ---------------------------

// newNpcFindExactState pushes (coord, npcTypeID) — only 2 args.
func newNpcFindExactState(t *testing.T, operand int32, coord, npcTypeID int, loaded map[int]bool, lookup *mockNpcLookup) *ScriptState {
	t.Helper()
	s := &ScriptState{
		Script:      &ScriptFile{IntOperands: []int32{operand}},
		PC:          0,
		Configs:     newTestConfigsWithNpcTypes(loaded),
		Npcs:        lookup,
		Pointers:    0,
		IntStack:    make([]int, StackCapacity),
		StringStack: make([]string, StackCapacity),
	}
	s.PushInt(coord)
	s.PushInt(npcTypeID)
	return s
}

// The NPC_FINDEXACT tests drive the handler through the ZONE-mode NpcIterator
// it is defined in terms of (TS NpcOps.ts:93-111): candidates come from
// NpcLookup.ZoneNpcs for the zone containing the coord, in the order that
// returns them.
const findExactCoord = (0 << 28) | (3200 << 14) | 3300

func findExactZone(npcs ...ActiveNpc) map[uint64][]ActiveNpc {
	// ZoneNpcs is called with the zone's base tile (zoneX*8, zoneZ*8).
	return map[uint64][]ActiveNpc{mockZoneKey(0, (3200>>3)*8, (3300>>3)*8): npcs}
}

func TestNpcFindExact_Match(t *testing.T) {
	other := &mockNpc{typeID: 7, x: 3201, z: 3300}  // right type, wrong tile
	wrong := &mockNpc{typeID: 8, x: 3200, z: 3300}  // right tile, wrong type
	found := &mockNpc{typeID: 7, x: 3200, z: 3300}  // the match
	second := &mockNpc{typeID: 7, x: 3200, z: 3300} // a later match: not reached
	lookup := &mockNpcLookup{byZone: findExactZone(other, wrong, found, second)}
	s := newNpcFindExactState(t, 0, findExactCoord, 7, map[int]bool{7: true}, lookup)

	if err := handleNpcFindExact(s); err != nil {
		t.Fatalf("handleNpcFindExact: %v", err)
	}
	if got := s.PopInt(); got != 1 {
		t.Errorf("push: got %d, want 1", got)
	}
	if s.ActiveNpc != found {
		t.Error("ActiveNpc should be the first NPC of the type standing on the coord, in zone order")
	}
	if s.Pointers&PtrActiveNpc == 0 {
		t.Error("PtrActiveNpc should be set on hit")
	}
	if lookup.zoneNpcsCalls != 1 {
		t.Errorf("zoneNpcsCalls: got %d, want 1 (single ZONE-mode zone)", lookup.zoneNpcsCalls)
	}
}

// TestNpcFindExact_ReplacesSharedIterator pins `state.npcIterator = new
// NpcIterator(..., ZONE)` followed by `for (const npc of state.npcIterator)`
// (TS NpcOps.ts:99-108 @9aadcec4): the script's shared iterator is replaced, and the
// new one is left FINISHED — leaving a for-of early calls return() on the
// generator. A following npc_findnext therefore pushes 0.
//
// This test used to assert the opposite — that npc_findnext carries on over
// the zone from just past the match — and is rewritten. Running the TS
// handler bodies verbatim under bun, with the zone holding [.., hit, after]:
// npc_findexact → 1, then npc_findnext, npc_findnext → 0, 0 with active_npc
// still the match; and after a miss, npc_findnext → 0.
func TestNpcFindExact_ReplacesSharedIterator(t *testing.T) {
	for _, hit := range []bool{true, false} {
		found := &mockNpc{typeID: 7, x: 3200, z: 3300}
		after := &mockNpc{typeID: 9, x: 3203, z: 3301}
		lookup := &mockNpcLookup{byZone: findExactZone(found, after)}
		wantType := 7
		if !hit {
			wantType = 8 // registered, but no such npc in the zone
		}
		s := newNpcFindExactState(t, 0, findExactCoord, wantType, map[int]bool{7: true, 8: true}, lookup)
		earlier := NewZoneNpcIterator(lookup, 0, 0, 100, 100) // e.g. left by an earlier npc_findallzone
		s.npcIterator = earlier

		if err := handleNpcFindExact(s); err != nil {
			t.Fatalf("hit=%v: handleNpcFindExact: %v", hit, err)
		}
		if got, want := s.PopInt(), map[bool]int{true: 1, false: 0}[hit]; got != want {
			t.Fatalf("hit=%v: pushed %d, want %d", hit, got, want)
		}
		if s.npcIterator == earlier {
			t.Fatalf("hit=%v: npcIterator was not replaced by NPC_FINDEXACT", hit)
		}
		for i := range 2 {
			if next, ok, err := s.npcIterator.Next(noTick); ok || err != nil {
				t.Errorf("hit=%v: Next #%d after findexact: got (%v, %v, %v), want a finished iterator", hit, i, next, ok, err)
			}
		}
		if hit && s.ActiveNpc != found {
			t.Errorf("active_npc: got %v, want the match", s.ActiveNpc)
		}
	}
}

func TestNpcFindExact_NoNpcAtCoord(t *testing.T) {
	elsewhere := &mockNpc{typeID: 7, x: 3201, z: 3301}
	lookup := &mockNpcLookup{byZone: findExactZone(elsewhere)}
	s := newNpcFindExactState(t, 0, findExactCoord, 7, map[int]bool{7: true}, lookup)

	if err := handleNpcFindExact(s); err != nil {
		t.Fatal(err)
	}
	if got := s.PopInt(); got != 0 {
		t.Errorf("push: got %d, want 0", got)
	}
	if s.Pointers&PtrActiveNpc != 0 {
		t.Error("PtrActiveNpc must not be set on a miss")
	}
}

func TestNpcFindExact_InvalidCoord(t *testing.T) {
	lookup := &mockNpcLookup{}
	s := newNpcFindExactState(t, 0, -1, 7, map[int]bool{7: true}, lookup)

	if err := handleNpcFindExact(s); err == nil {
		t.Fatal("expected error for coord=-1")
	} else if !strings.Contains(err.Error(), "An input for a Coord was out of range.") {
		t.Errorf("wrong error: %v", err)
	}
	if lookup.zoneNpcsCalls != 0 {
		t.Errorf("lookup should NOT be called; calls=%d", lookup.zoneNpcsCalls)
	}
}

// TestHandleNpcDelayNullRejected pins NAI-20 Task 4: NPC_DELAY rejects
// ticks=-1 via checkNotNull (TS NumberNotNull). Mirrors TS NpcOps.ts
// NPC_DELAY shape and the S7b back-fill on NPC_SETTIMER.
func TestHandleNpcDelayNullRejected(t *testing.T) {
	npc := &mockNpc{}
	sf := &ScriptFile{
		Name: "npc_delay_null",
		Opcodes: []Opcode{
			OpPushConstantInt, // push ticks (-1)
			OpNpcDelay,
			OpReturn,
		},
		IntOperands: []int32{-1, 0, 0},
	}
	state := Init(sf, nil, false, nil, nil)
	state.ActiveNpc = npc
	state.Pointers |= PtrActiveNpc

	err := Execute(state)
	if err == nil {
		t.Fatalf("Execute: want error for ticks=-1, got nil")
	}
	want := "An input number was null(-1)."
	if !strings.Contains(err.Error(), want) {
		t.Errorf("error: got %q, want substring %q", err.Error(), want)
	}
	if len(npc.setDelayedCalls) != 0 {
		t.Errorf("setDelayedCalls: got %d, want 0 (must not call on rejection)",
			len(npc.setDelayedCalls))
	}
}

// TestHandleNpcQueueNullDelayRejected pins NAI-20 Task 4: NPC_QUEUE
// rejects delay=-1 via checkNotNull. The queueId [0, 19] range check is
// orthogonal (covered by TestHandleNpcQueueOutOfRangeErrors).
func TestHandleNpcQueueNullDelayRejected(t *testing.T) {
	npc := &mockNpc{}
	// Pop order: delay (top), arg, queueID (bottom). IntOperands push
	// in left-to-right order; the rightmost int is on top of the stack
	// when the opcode runs. So we want delay on top → IntOperands ends
	// with -1.
	sf := &ScriptFile{
		Name: "npc_queue_null_delay",
		Opcodes: []Opcode{
			OpPushConstantInt, // push queueID (5)
			OpPushConstantInt, // push arg (0)
			OpPushConstantInt, // push delay (-1)
			OpNpcQueue,
			OpReturn,
		},
		IntOperands: []int32{5, 0, -1, 0, 0},
	}
	state := Init(sf, nil, false, nil, nil)
	state.ActiveNpc = npc
	state.Pointers |= PtrActiveNpc

	err := Execute(state)
	if err == nil {
		t.Fatalf("Execute: want error for delay=-1, got nil")
	}
	want := "An input number was null(-1)."
	if !strings.Contains(err.Error(), want) {
		t.Errorf("error: got %q, want substring %q", err.Error(), want)
	}
	if len(npc.enqueueCalls) != 0 {
		t.Errorf("enqueueCalls: got %d, want 0 (must not enqueue on rejection)",
			len(npc.enqueueCalls))
	}
}

// TestHandleNpcSetHuntNullRejected pins NAI-20 Task 4: NPC_SETHUNT
// rejects range=-1 via checkNotNull (TS NumberNotNull). Mirrors TS
// NpcOps.ts:174-176.
func TestHandleNpcSetHuntNullRejected(t *testing.T) {
	npc := &mockNpc{}
	sf := &ScriptFile{
		Name: "npc_sethunt_null",
		Opcodes: []Opcode{
			OpPushConstantInt, // push range (-1)
			OpNpcSetHunt,
			OpReturn,
		},
		IntOperands: []int32{-1, 0, 0},
	}
	state := Init(sf, nil, false, nil, nil)
	state.ActiveNpc = npc
	state.Pointers |= PtrActiveNpc

	err := Execute(state)
	if err == nil {
		t.Fatalf("Execute: want error for range=-1, got nil")
	}
	want := "An input number was null(-1)."
	if !strings.Contains(err.Error(), want) {
		t.Errorf("error: got %q, want substring %q", err.Error(), want)
	}
	if len(npc.setHuntRangeCalls) != 0 {
		t.Errorf("setHuntRangeCalls: got %d, want 0 (must not call on rejection)",
			len(npc.setHuntRangeCalls))
	}
}

func TestNpcFindExact_InvalidNpcType(t *testing.T) {
	lookup := &mockNpcLookup{}
	s := newNpcFindExactState(t, 0, 0, 999, map[int]bool{7: true}, lookup)

	if err := handleNpcFindExact(s); err == nil {
		t.Fatal("expected error for unloaded npcType")
	} else if err.Error() != "An input for a Npc type was not valid to use. Input was 999." {
		t.Errorf("wrong error: %v", err)
	}
	if lookup.zoneNpcsCalls != 0 {
		t.Errorf("lookup should NOT be called; calls=%d", lookup.zoneNpcsCalls)
	}
}

// TestHandleNpcHasOpNullRejected pins NAI-23 Bundle 4a: NPC_HASOP rejects
// op=-1 via checkNotNull (TS NpcOps.ts NPC_HASOP: check(op, NumberNotNull)).
// The TS handler explicitly wraps op with NumberNotNull before the op-slot
// lookup, so -1 must be rejected before any side-effects.
func TestHandleNpcHasOpNullRejected(t *testing.T) {
	mc := newTestConfigs()
	mc.npcs[7] = &objtype.NpcType{
		ID: 7,
		Op: []string{"Attack", "", "", "", ""},
	}
	sf := &ScriptFile{
		Name: "npc_hasop_null",
		Opcodes: []Opcode{
			OpPushConstantInt, // push op (-1)
			OpNpcHasOp,
			OpReturn,
		},
		IntOperands: []int32{-1, 0, 0},
	}
	state := Init(sf, nil, false, nil, nil)
	state.Configs = mc
	state.ActiveNpc = &mockNpc{typeID: 7}
	state.Pointers |= PtrActiveNpc

	err := Execute(state)
	if err == nil {
		t.Fatalf("Execute: want error for input=-1, got nil")
	}
	want := "An input number was null(-1)."
	if !strings.Contains(err.Error(), want) {
		t.Errorf("error: got %q, want substring %q", err.Error(), want)
	}
}

// TestHandleNpcAnimNullDelayRejected pins NAI-23 Bundle 4a: NPC_ANIM rejects
// delay=-1 via checkNotNull (TS NpcOps.ts NPC_ANIM: check(delay, NumberNotNull)).
// seq is NOT wrapped per TS; only delay must be rejected. The Animate side-
// effect must NOT occur when delay is null.
func TestHandleNpcAnimNullDelayRejected(t *testing.T) {
	npc := &mockNpc{}
	// Pop order: delay (top), id. Push id=42 first, then delay=-1 on top.
	sf := &ScriptFile{
		Name: "npc_anim_null_delay",
		Opcodes: []Opcode{
			OpPushConstantInt, // push id (42)
			OpPushConstantInt, // push delay (-1)
			OpNpcAnim,
			OpReturn,
		},
		IntOperands: []int32{42, -1, 0, 0},
	}
	state := Init(sf, nil, false, nil, nil)
	state.ActiveNpc = npc
	state.Pointers |= PtrActiveNpc

	err := Execute(state)
	if err == nil {
		t.Fatalf("Execute: want error for delay=-1, got nil")
	}
	want := "An input number was null(-1)."
	if !strings.Contains(err.Error(), want) {
		t.Errorf("error: got %q, want substring %q", err.Error(), want)
	}
	if len(npc.animCalls) != 0 {
		t.Errorf("animCalls: got %d, want 0 (must not animate on rejection)", len(npc.animCalls))
	}
}

// TestHandleNpcDamageNullAmountRejected pins NAI-23 Bundle 4a: NPC_DAMAGE
// rejects amount=-1 via checkNotNull (TS NpcOps.ts NPC_DAMAGE:
// check(amount, NumberNotNull)). dmgType is separately validated via
// checkHitType (see TestHandleNpcDamage_InvalidHitType). The Damage
// side-effect must NOT occur.
func TestHandleNpcDamageNullAmountRejected(t *testing.T) {
	npc := &mockNpc{}
	// Pop order: amount (top), dmgType. Push dmgType=1 first, then amount=-1.
	sf := &ScriptFile{
		Name: "npc_damage_null_amount",
		Opcodes: []Opcode{
			OpPushConstantInt, // push dmgType (1)
			OpPushConstantInt, // push amount (-1)
			OpNpcDamage,
			OpReturn,
		},
		IntOperands: []int32{1, -1, 0, 0},
	}
	state := Init(sf, nil, false, nil, nil)
	state.ActiveNpc = npc
	state.Pointers |= PtrActiveNpc

	err := Execute(state)
	if err == nil {
		t.Fatalf("Execute: want error for amount=-1, got nil")
	}
	want := "An input number was null(-1)."
	if !strings.Contains(err.Error(), want) {
		t.Errorf("error: got %q, want substring %q", err.Error(), want)
	}
	if len(npc.damageCalls) != 0 {
		t.Errorf("damageCalls: got %d, want 0 (must not damage on rejection)", len(npc.damageCalls))
	}
}

// TestHandleNpcDamage_InvalidHitType pins that NPC_DAMAGE rejects
// dmgType outside [0, HitTypeCount). Mirrors TS NpcOps.ts:265 —
// check(state.popInt(), HitTypeValid).
func TestHandleNpcDamage_InvalidHitType(t *testing.T) {
	npc := &mockNpc{}
	// Pop order: amount (top), dmgType. Push dmgType=3 (out of range), amount=5.
	sf := &ScriptFile{
		Name: "npc_damage_invalid_hittype",
		Opcodes: []Opcode{
			OpPushConstantInt, // push dmgType (3 — out of range)
			OpPushConstantInt, // push amount (5)
			OpNpcDamage,
			OpReturn,
		},
		IntOperands: []int32{3, 5, 0, 0},
	}
	state := Init(sf, nil, false, nil, nil)
	state.ActiveNpc = npc
	state.Pointers |= PtrActiveNpc

	err := Execute(state)
	if err == nil {
		t.Fatalf("Execute: want error for dmgType=3, got nil")
	}
	want := "An input for a Hit was out of range."
	if !strings.Contains(err.Error(), want) {
		t.Errorf("error: got %q, want substring %q", err.Error(), want)
	}
	if len(npc.damageCalls) != 0 {
		t.Errorf("damageCalls: got %d, want 0 (must not damage on rejection)", len(npc.damageCalls))
	}
}

// --- NAI-33 Task 9: NPC_FINDALLANY handler tests -----------------------

// newNpcFindAllAnyState pushes (coord, distance, checkVis) — TS popInts(3) order.
func newNpcFindAllAnyState(t *testing.T, coord, distance, huntvis int, lookup *mockNpcLookup) *ScriptState {
	t.Helper()
	mw := newMockWorld()
	mw.tick = 100
	s := &ScriptState{
		Script:      &ScriptFile{IntOperands: []int32{0}},
		PC:          0,
		Configs:     newTestConfigsWithNpcTypes(map[int]bool{}),
		Npcs:        lookup,
		World:       mw,
		IntStack:    make([]int, StackCapacity),
		StringStack: make([]string, StackCapacity),
	}
	s.PushInt(coord)
	s.PushInt(distance)
	s.PushInt(huntvis)
	return s
}

func TestNpcFindAllAny_SetsIterator(t *testing.T) {
	lookup := &mockNpcLookup{}
	coord := (2 << 28) | (3200 << 14) | 3300
	s := newNpcFindAllAnyState(t, coord, 10, 0, lookup)

	if err := handleNpcFindAllAny(s); err != nil {
		t.Fatalf("handleNpcFindAllAny: %v", err)
	}
	if s.npcIterator == nil {
		t.Fatal("npcIterator should be non-nil after FINDALLANY")
	}
	if s.npcIterator.mode != NpcIteratorDistance {
		t.Errorf("mode: got %v, want NpcIteratorDistance", s.npcIterator.mode)
	}
	if s.npcIterator.typeID != -1 {
		t.Errorf("typeID: got %d, want -1 (FINDALLANY = no type filter)", s.npcIterator.typeID)
	}
	if s.npcIterator.creationTick != 100 {
		t.Errorf("creationTick: got %d, want 100", s.npcIterator.creationTick)
	}
	if s.npcIterator.level != 2 || s.npcIterator.x != 3200 || s.npcIterator.z != 3300 {
		t.Errorf("center: got (level=%d, x=%d, z=%d)", s.npcIterator.level, s.npcIterator.x, s.npcIterator.z)
	}
	if s.npcIterator.distance != 10 {
		t.Errorf("distance: got %d, want 10", s.npcIterator.distance)
	}
	if s.ISP != 0 {
		t.Errorf("FINDALLANY should not push; ISP=%d", s.ISP)
	}
}

func TestNpcFindAllAny_PopOrder(t *testing.T) {
	// distinguishable values — if pop order is wrong, the iterator stores wrong distance.
	lookup := &mockNpcLookup{}
	coord := (0 << 28) | (3200 << 14) | 3300
	s := newNpcFindAllAnyState(t, coord, 99, 0, lookup)

	if err := handleNpcFindAllAny(s); err != nil {
		t.Fatalf("handleNpcFindAllAny: %v", err)
	}
	if s.npcIterator.distance != 99 {
		t.Errorf("distance pop order wrong: got %d, want 99", s.npcIterator.distance)
	}
	if s.npcIterator.huntvis != 0 {
		t.Errorf("huntvis pop order wrong: got %d, want 0", s.npcIterator.huntvis)
	}
}

func TestNpcFindAllAny_InvalidCoord(t *testing.T) {
	s := newNpcFindAllAnyState(t, -1, 10, 0, &mockNpcLookup{})
	if err := handleNpcFindAllAny(s); err == nil {
		t.Fatal("expected validator error for coord=-1")
	} else if !strings.Contains(err.Error(), "An input for a Coord was out of range.") {
		t.Errorf("wrong error: %v", err)
	}
}

func TestNpcFindAllAny_NullDistance(t *testing.T) {
	coord := (0 << 28) | (3200 << 14) | 3300
	s := newNpcFindAllAnyState(t, coord, -1, 0, &mockNpcLookup{})
	if err := handleNpcFindAllAny(s); err == nil {
		t.Fatal("expected validator error for null distance")
	} else if err.Error() != "An input number was null(-1)." {
		t.Errorf("wrong error: %v", err)
	}
}

func TestNpcFindAllAny_InvalidHuntVis(t *testing.T) {
	coord := (0 << 28) | (3200 << 14) | 3300
	s := newNpcFindAllAnyState(t, coord, 10, 99, &mockNpcLookup{})
	if err := handleNpcFindAllAny(s); err == nil {
		t.Fatal("expected validator error for invalid huntvis")
	}
}

func TestNpcFindAllAny_NilNpcLookup(t *testing.T) {
	coord := (0 << 28) | (3200 << 14) | 3300
	s := newNpcFindAllAnyState(t, coord, 10, 0, nil)
	s.Npcs = nil
	if err := handleNpcFindAllAny(s); err != nil {
		t.Fatalf("handleNpcFindAllAny with nil Npcs: %v", err)
	}
	if s.npcIterator != nil {
		t.Error("npcIterator should remain nil when Npcs is nil (degrades to FINDNEXT push-0)")
	}
}

// --- NAI-33 Task 10: NPC_FINDALL handler tests -------------------------

// newNpcFindAllState pushes (coord, npcType, distance, huntvis) — popInts(4) order.
func newNpcFindAllState(t *testing.T, coord, npcTypeID, distance, huntvis int, loaded map[int]bool, lookup *mockNpcLookup) *ScriptState {
	t.Helper()
	mw := newMockWorld()
	mw.tick = 100
	s := &ScriptState{
		Script:      &ScriptFile{IntOperands: []int32{0}},
		PC:          0,
		Configs:     newTestConfigsWithNpcTypes(loaded),
		Npcs:        lookup,
		World:       mw,
		IntStack:    make([]int, StackCapacity),
		StringStack: make([]string, StackCapacity),
	}
	s.PushInt(coord)
	s.PushInt(npcTypeID)
	s.PushInt(distance)
	s.PushInt(huntvis)
	return s
}

func TestNpcFindAll_SetsIteratorWithTypeFilter(t *testing.T) {
	coord := (2 << 28) | (3200 << 14) | 3300
	s := newNpcFindAllState(t, coord, 7, 10, 0, map[int]bool{7: true}, &mockNpcLookup{})
	if err := handleNpcFindAll(s); err != nil {
		t.Fatalf("handleNpcFindAll: %v", err)
	}
	if s.npcIterator == nil {
		t.Fatal("npcIterator should be non-nil")
	}
	if s.npcIterator.typeID != 7 {
		t.Errorf("typeID: got %d, want 7 (FINDALL = type filter set)", s.npcIterator.typeID)
	}
	if s.npcIterator.mode != NpcIteratorDistance {
		t.Errorf("mode: got %v, want NpcIteratorDistance", s.npcIterator.mode)
	}
}

func TestNpcFindAll_InvalidNpcType(t *testing.T) {
	coord := (0 << 28) | (3200 << 14) | 3300
	s := newNpcFindAllState(t, coord, 99, 10, 0, map[int]bool{7: true}, &mockNpcLookup{})
	if err := handleNpcFindAll(s); err == nil {
		t.Fatal("expected NpcType validator error for unloaded npcTypeID")
	} else if err.Error() != "An input for a Npc type was not valid to use. Input was 99." {
		t.Errorf("wrong error: %v", err)
	}
}

func TestNpcFindAll_NilNpcLookup(t *testing.T) {
	coord := (0 << 28) | (3200 << 14) | 3300
	s := newNpcFindAllState(t, coord, 7, 10, 0, map[int]bool{7: true}, nil)
	s.Npcs = nil
	if err := handleNpcFindAll(s); err != nil {
		t.Fatalf("handleNpcFindAll: %v", err)
	}
	if s.npcIterator != nil {
		t.Error("nil Npcs → no iterator")
	}
}

// --- NAI-33 Task 11: NPC_FINDALLZONE handler tests ---------------------

func newNpcFindAllZoneState(t *testing.T, coord int, lookup *mockNpcLookup) *ScriptState {
	t.Helper()
	mw := newMockWorld()
	mw.tick = 100
	s := &ScriptState{
		Script:      &ScriptFile{IntOperands: []int32{0}},
		PC:          0,
		Configs:     newTestConfigsWithNpcTypes(map[int]bool{}),
		Npcs:        lookup,
		World:       mw,
		IntStack:    make([]int, StackCapacity),
		StringStack: make([]string, StackCapacity),
	}
	s.PushInt(coord)
	return s
}

func TestNpcFindAllZone_SetsZoneIterator(t *testing.T) {
	coord := (2 << 28) | (3200 << 14) | 3300
	s := newNpcFindAllZoneState(t, coord, &mockNpcLookup{})
	if err := handleNpcFindAllZone(s); err != nil {
		t.Fatalf("handleNpcFindAllZone: %v", err)
	}
	if s.npcIterator == nil {
		t.Fatal("npcIterator should be non-nil")
	}
	if s.npcIterator.mode != NpcIteratorZone {
		t.Errorf("mode: got %v, want NpcIteratorZone", s.npcIterator.mode)
	}
	if s.npcIterator.level != 2 || s.npcIterator.x != 3200 || s.npcIterator.z != 3300 {
		t.Errorf("center: got (level=%d, x=%d, z=%d)", s.npcIterator.level, s.npcIterator.x, s.npcIterator.z)
	}
	if s.npcIterator.typeID != -1 {
		t.Errorf("typeID: got %d, want -1 (no filter in ZONE mode)", s.npcIterator.typeID)
	}
}

func TestNpcFindAllZone_InvalidCoord(t *testing.T) {
	s := newNpcFindAllZoneState(t, -1, &mockNpcLookup{})
	if err := handleNpcFindAllZone(s); err == nil {
		t.Fatal("expected coord validator error")
	} else if !strings.Contains(err.Error(), "An input for a Coord was out of range.") {
		t.Errorf("wrong error: %v", err)
	}
}

func TestNpcFindAllZone_NilNpcLookup(t *testing.T) {
	coord := (0 << 28) | (3200 << 14) | 3300
	s := newNpcFindAllZoneState(t, coord, nil)
	s.Npcs = nil
	if err := handleNpcFindAllZone(s); err != nil {
		t.Fatalf("handleNpcFindAllZone: %v", err)
	}
	if s.npcIterator != nil {
		t.Error("nil Npcs → no iterator")
	}
}

// --- NAI-33 Task 12: NPC_FINDNEXT handler tests ------------------------

func newNpcFindNextState(t *testing.T, tick int, iter *NpcIterator) *ScriptState {
	t.Helper()
	mw := newMockWorld()
	mw.tick = tick
	s := &ScriptState{
		Script:      &ScriptFile{IntOperands: []int32{0}},
		PC:          0,
		Configs:     newTestConfigsWithNpcTypes(map[int]bool{}),
		World:       mw,
		IntStack:    make([]int, StackCapacity),
		StringStack: make([]string, StackCapacity),
	}
	s.npcIterator = iter
	return s
}

func TestNpcFindNext_NilIterator(t *testing.T) {
	s := newNpcFindNextState(t, 100, nil)
	if err := handleNpcFindNext(s); err != nil {
		t.Fatalf("handleNpcFindNext: %v", err)
	}
	if got := s.PopInt(); got != 0 {
		t.Errorf("nil iterator: got push %d, want 0", got)
	}
	if s.ActiveNpc != nil {
		t.Error("ActiveNpc should not be set on nil iterator")
	}
}

func TestNpcFindNext_StaleIterator(t *testing.T) {
	npc := &mockNpc{typeID: 1, x: 3200, z: 3300, level: 0}
	zoneKey := mockZoneKey(0, 3200, 3296)
	lookup := &mockNpcLookup{byZone: map[uint64][]ActiveNpc{zoneKey: {npc}}}
	iter := NewZoneNpcIterator(lookup, 99, 0, 3200, 3300) // creationTick=99
	s := newNpcFindNextState(t, 100, iter)                // currentTick=100 (advanced)

	err := handleNpcFindNext(s)
	if err == nil {
		t.Fatal("stale iterator should return error")
	}
	if !strings.Contains(err.Error(), "tried to use an old iterator") {
		t.Errorf("wrong error message: %v", err)
	}
}

func TestNpcFindNext_HitSetsActiveNpcAndPushes1(t *testing.T) {
	npc := &mockNpc{typeID: 1, x: 3200, z: 3300, level: 0}
	zoneKey := mockZoneKey(0, 3200, 3296)
	lookup := &mockNpcLookup{byZone: map[uint64][]ActiveNpc{zoneKey: {npc}}}
	iter := NewZoneNpcIterator(lookup, 100, 0, 3200, 3300)
	s := newNpcFindNextState(t, 100, iter)

	if err := handleNpcFindNext(s); err != nil {
		t.Fatalf("handleNpcFindNext: %v", err)
	}
	if got := s.PopInt(); got != 1 {
		t.Errorf("hit: got push %d, want 1", got)
	}
	if s.ActiveNpc != npc {
		t.Errorf("ActiveNpc: got %v, want %v", s.ActiveNpc, npc)
	}
	if s.Pointers&PtrActiveNpc == 0 {
		t.Error("PtrActiveNpc should be set on hit")
	}
}

func TestNpcFindNext_ExhaustionPushes0AndDoesNotClearIterator(t *testing.T) {
	// Empty zone — first Next exhausts immediately.
	lookup := &mockNpcLookup{}
	iter := NewZoneNpcIterator(lookup, 100, 0, 3200, 3300)
	s := newNpcFindNextState(t, 100, iter)

	if err := handleNpcFindNext(s); err != nil {
		t.Fatalf("handleNpcFindNext: %v", err)
	}
	if got := s.PopInt(); got != 0 {
		t.Errorf("exhaustion: got push %d, want 0", got)
	}
	// Critical TS-fidelity quirk: iterator NOT cleared on exhaustion
	// (matches TS state.npcIterator?.next() returning {done:true} without nulling).
	if s.npcIterator == nil {
		t.Error("npcIterator should NOT be cleared on exhaustion (TS parity)")
	}
}

func TestNpcFindNext_ExhaustionThenSecondCallStillPushes0(t *testing.T) {
	// Subsequent FINDNEXT calls on exhausted iterator continue to push 0.
	lookup := &mockNpcLookup{}
	iter := NewZoneNpcIterator(lookup, 100, 0, 3200, 3300)
	s := newNpcFindNextState(t, 100, iter)

	_ = handleNpcFindNext(s)
	_ = s.PopInt() // discard first

	if err := handleNpcFindNext(s); err != nil {
		t.Fatalf("second handleNpcFindNext: %v", err)
	}
	if got := s.PopInt(); got != 0 {
		t.Errorf("second exhaustion: got push %d, want 0", got)
	}
}

// --- NAI-33 Task 14: integration test (Layer 4) ------------------------

// TestIteratorFamily_Integration_FindAllAnyThenLoopFindNext exercises the
// end-to-end binding: FINDALLANY sets s.npcIterator; subsequent FINDNEXT
// calls visit-and-yield matching NPCs from the same iterator state.
// Mirrors the [proc,check_fishing_spot_empty] use pattern.
func TestIteratorFamily_Integration_FindAllAnyThenLoopFindNext(t *testing.T) {
	npc1 := &mockNpc{typeID: 1, x: 3200, z: 3300, level: 0}
	npc2 := &mockNpc{typeID: 2, x: 3201, z: 3300, level: 0}
	zoneKey := mockZoneKey(0, 3200, 3296)
	lookup := &mockNpcLookup{byZone: map[uint64][]ActiveNpc{zoneKey: {npc1, npc2}}}

	mw := newMockWorld()
	mw.tick = 100
	s := &ScriptState{
		Script:      &ScriptFile{IntOperands: []int32{0}},
		PC:          0,
		Configs:     newTestConfigsWithNpcTypes(map[int]bool{}),
		Npcs:        lookup,
		World:       mw,
		IntStack:    make([]int, StackCapacity),
		StringStack: make([]string, StackCapacity),
	}

	// Stage 1: FINDALLANY (3 args: coord, distance, huntvis)
	coord := (0 << 28) | (3200 << 14) | 3300
	s.PushInt(coord)
	s.PushInt(5)
	s.PushInt(0)
	if err := handleNpcFindAllAny(s); err != nil {
		t.Fatalf("FINDALLANY: %v", err)
	}
	if s.npcIterator == nil {
		t.Fatal("FINDALLANY did not set iterator")
	}

	// Stage 2: FINDNEXT loop
	yielded := []ActiveNpc{}
	for i := range 5 { // bounded loop — guards against infinite-loop bugs
		if err := handleNpcFindNext(s); err != nil {
			t.Fatalf("FINDNEXT iter %d: %v", i, err)
		}
		got := s.PopInt()
		if got == 0 {
			break
		}
		yielded = append(yielded, s.ActiveNpc)
	}

	if len(yielded) != 2 {
		t.Errorf("yielded count: got %d, want 2 (npc1, npc2)", len(yielded))
	}
	// Iterator persists across FINDNEXT calls (TS-parity).
	if s.npcIterator == nil {
		t.Error("iterator should persist after exhaustion")
	}
}

// --- NAI-34 Task 3: NPC_TELE Layer 1 unit tests --------------------------

func TestNpcTele_PopsCoordValidatesAndDelegates(t *testing.T) {
	// Pack (level=2, x=3200, z=3200) into a single RS2 coord int.
	packed := (2 << 28) | (3200 << 14) | 3200
	npc := &mockNpc{}
	s := &ScriptState{
		ActiveNpc:   npc,
		IntStack:    make([]int, StackCapacity),
		StringStack: make([]string, StackCapacity),
	}
	s.PushInt(packed)
	if err := handleNpcTele(s); err != nil {
		t.Fatalf("handleNpcTele: unexpected err %v", err)
	}
	if len(npc.teleportCalls) != 1 {
		t.Fatalf("teleportCalls: got %d, want 1", len(npc.teleportCalls))
	}
	got := npc.teleportCalls[0]
	if got.x != 3200 || got.z != 3200 || got.level != 2 {
		t.Errorf("teleportCalls[0]: got (x=%d, z=%d, level=%d), want (3200, 3200, 2)", got.x, got.z, got.level)
	}
}

func TestNpcTele_NoActiveNpcErrors(t *testing.T) {
	s := &ScriptState{
		ActiveNpc:   nil,
		IntStack:    make([]int, StackCapacity),
		StringStack: make([]string, StackCapacity),
	}
	s.PushInt(0)
	err := handleNpcTele(s)
	if err == nil {
		t.Fatal("handleNpcTele: expected error for nil ActiveNpc, got nil")
	}
	if err.Error() != "Attempt to access null active_npc" {
		t.Errorf("err: got %q, want substring %q", err.Error(), "no active npc")
	}
}

// --- NAI-36 Task 2: NPC_WALK Layer 1 unit tests --------------------------

func TestNpcWalk_PopsCoordValidatesAndDelegates(t *testing.T) {
	npc := &mockNpc{}
	mc := &mockConfigs{}

	// coord pack(level=2, x=3200, z=3300)
	const level, x, z = 2, 3200, 3300
	coord := (level << 28) | (x << 14) | z

	state := runNpcOp(t, npc, mc, OpNpcWalk, []int{coord})
	_ = state

	if len(npc.queueWaypointCalls) != 1 {
		t.Fatalf("queueWaypointCalls: got %d, want 1", len(npc.queueWaypointCalls))
	}
	got := npc.queueWaypointCalls[0]
	if got.x != x || got.z != z {
		t.Errorf("queueWaypointCalls[0]: got (x=%d, z=%d), want (x=%d, z=%d)",
			got.x, got.z, x, z)
	}
}

// TS-asymmetry pin per ts_asymmetry_dual_pin.md — pin presence (QueueWaypoint
// called with x/z) AND conspicuous absence (level discarded TS-faithfully —
// no Teleport call, no level path). Escalates if upstream TS adds a level
// argument to NPC_WALK in a future fix.
func TestNpcWalk_DiscardsLevelTSFaithfully(t *testing.T) {
	npc := &mockNpc{}
	mc := &mockConfigs{}

	// coord pack(level=3, x=3200, z=3300) — non-zero level
	const x, z = 3200, 3300
	coord := (3 << 28) | (x << 14) | z

	_ = runNpcOp(t, npc, mc, OpNpcWalk, []int{coord})

	// Presence: QueueWaypoint called.
	if len(npc.queueWaypointCalls) != 1 {
		t.Fatalf("queueWaypointCalls: got %d, want 1", len(npc.queueWaypointCalls))
	}
	// Conspicuous absence: Teleport NOT called (no 3-arg level path).
	if len(npc.teleportCalls) != 0 {
		t.Errorf("teleportCalls: got %d, want 0 (NPC_WALK must not Teleport — level is dropped TS-faithfully)",
			len(npc.teleportCalls))
	}
}

func TestNpcWalk_NoActiveNpcErrors(t *testing.T) {
	state := &ScriptState{
		IntStack:    make([]int, StackCapacity),
		StringStack: make([]string, StackCapacity),
	}
	state.PushInt((1 << 28) | (3200 << 14) | 3300)

	err := handleNpcWalk(state)
	if err == nil || err.Error() != "Attempt to access null active_npc" {
		t.Errorf("handleNpcWalk with no active npc: got %v, want error containing 'no active npc'", err)
	}
}

func TestNpcTele_InvalidCoordErrors(t *testing.T) {
	npc := &mockNpc{}
	s := &ScriptState{
		ActiveNpc:   npc,
		IntStack:    make([]int, StackCapacity),
		StringStack: make([]string, StackCapacity),
	}
	s.PushInt(-1)
	err := handleNpcTele(s)
	if err == nil {
		t.Fatal("handleNpcTele: expected error for coord=-1, got nil")
	}
	if !strings.Contains(err.Error(), "An input for a Coord was out of range.") {
		t.Errorf("err: got %q, want substring %q", err.Error(), "An input for a Coord was out of range.")
	}
	if len(npc.teleportCalls) != 0 {
		t.Errorf("teleportCalls on error path: got %d, want 0 (handler must reject before delegating)", len(npc.teleportCalls))
	}
}

func TestNpcTele_PopOrderIsSinglePopInt(t *testing.T) {
	// Push two ints; verify the handler pops exactly 1 (the top one — packed coord).
	npc := &mockNpc{}
	s := &ScriptState{
		ActiveNpc:   npc,
		IntStack:    make([]int, StackCapacity),
		StringStack: make([]string, StackCapacity),
	}
	s.PushInt(0xCAFE)                          // bottom — should remain after handler
	s.PushInt((0 << 28) | (3200 << 14) | 3200) // top — packed coord, gets popped
	if err := handleNpcTele(s); err != nil {
		t.Fatalf("handleNpcTele: unexpected err %v", err)
	}
	// Verify remaining stack depth — exactly 1 int left (the 0xCAFE sentinel).
	if got := s.PopInt(); got != 0xCAFE {
		t.Errorf("residual stack top: got %d, want 0xCAFE — handler popped wrong number of ints", got)
	}
}

func TestNpcTele_DispatchRoutes(t *testing.T) {
	// Integration test — exercises the dispatch table to confirm
	// OpNpcTele is routed to handleNpcTele. If dispatch is unset,
	// runNpcOp's internal t.Fatalf fires on the unknown-opcode error
	// returned by Execute (per runner_test.go:8 convention) before
	// reaching the assertions below.
	npc := &mockNpc{}
	packed := (0 << 28) | (3200 << 14) | 3200
	state := runNpcOp(t, npc, nil, OpNpcTele, []int{packed})
	if len(npc.teleportCalls) != 1 {
		t.Fatalf("teleportCalls after dispatch: got %d, want 1 (handler ran but didn't delegate to mock)", len(npc.teleportCalls))
	}
	got := npc.teleportCalls[0]
	if got.x != 3200 || got.z != 3200 || got.level != 0 {
		t.Errorf("teleportCalls[0]: got (x=%d, z=%d, level=%d), want (3200, 3200, 0)", got.x, got.z, got.level)
	}
	// Confirm the script reached normal completion (Finished), not Aborted.
	if state.Execution != Finished {
		t.Errorf("state.Execution after NPC_TELE: got %v, want Finished", state.Execution)
	}
}

// --- NAI-35-T3: NPC_HUNTALL handler tests ------------------------------

// newNpcHuntAllState pushes (coord, distance, huntvis) — popInts(3) order
// matching TS NpcOps.ts:325-333.
func newNpcHuntAllState(t *testing.T, coord, distance, huntvis int, lookup *mockNpcLookup) *ScriptState {
	t.Helper()
	mw := newMockWorld()
	mw.tick = 100
	s := &ScriptState{
		Script:      &ScriptFile{IntOperands: []int32{0}},
		PC:          0,
		Configs:     newTestConfigsWithNpcTypes(map[int]bool{}),
		Npcs:        lookup,
		World:       mw,
		IntStack:    make([]int, StackCapacity),
		StringStack: make([]string, StackCapacity),
	}
	s.PushInt(coord)
	s.PushInt(distance)
	s.PushInt(huntvis)
	return s
}

func TestHandleNpcHuntAll_StoresHuntAllIterator(t *testing.T) {
	coord := (2 << 28) | (3200 << 14) | 3300
	s := newNpcHuntAllState(t, coord, 10, objtype.HuntVisLineOfSight, &mockNpcLookup{})
	if err := handleNpcHuntAll(s); err != nil {
		t.Fatalf("handleNpcHuntAll: %v", err)
	}
	// rev-244: NPC_HUNTALL stores into huntIterator (not npcIterator).
	it, ok := s.huntIterator.(*NpcIterator)
	if !ok || it == nil {
		t.Fatal("huntIterator should hold a *NpcIterator after NPC_HUNTALL")
	}
	if it.mode != NpcIteratorHuntAll {
		t.Errorf("mode: got %v, want NpcIteratorHuntAll", it.mode)
	}
	if it.huntvis != objtype.HuntVisLineOfSight {
		t.Errorf("huntvis: got %d, want HuntVisLineOfSight (%d)", it.huntvis, objtype.HuntVisLineOfSight)
	}
	if it.creationTick != 100 {
		t.Errorf("creationTick: got %d, want 100 (from World.CurrentTick)", it.creationTick)
	}
	if it.level != 2 || it.x != 3200 || it.z != 3300 {
		t.Errorf("center: got (level=%d, x=%d, z=%d), want (2, 3200, 3300)",
			it.level, it.x, it.z)
	}
	if it.distance != 10 {
		t.Errorf("distance: got %d, want 10", it.distance)
	}
	if it.typeID != -1 {
		t.Errorf("typeID: got %d, want -1 (HuntAll has no type filter)", it.typeID)
	}
	if s.ISP != 0 {
		t.Errorf("NPC_HUNTALL should not push; ISP=%d", s.ISP)
	}
}

func TestHandleNpcHuntAll_NilNpcsDegrades(t *testing.T) {
	coord := (0 << 28) | (3200 << 14) | 3300
	s := newNpcHuntAllState(t, coord, 10, objtype.HuntVisOff, nil)
	s.Npcs = nil
	if err := handleNpcHuntAll(s); err != nil {
		t.Fatalf("handleNpcHuntAll with nil Npcs: %v", err)
	}
	// rev-244: NPC_HUNTALL stores into huntIterator.
	if s.huntIterator != nil {
		t.Error("huntIterator should remain nil when Npcs is nil (degrades to NPC_HUNTNEXT push-0)")
	}
}

func TestHandleNpcHuntAll_InvalidHuntVisRejected(t *testing.T) {
	coord := (0 << 28) | (3200 << 14) | 3300
	s := newNpcHuntAllState(t, coord, 10, 99, &mockNpcLookup{})
	if err := handleNpcHuntAll(s); err == nil {
		t.Fatal("expected validator error for invalid huntvis=99")
	} else if err.Error() != "An input for a HuntVis was out of range. Range should be: 0 to 2. Input was 99." {
		t.Errorf("error should be tagged NPC_HUNTALL: %v", err)
	}
	// rev-244: NPC_HUNTALL stores into huntIterator.
	if s.huntIterator != nil {
		t.Error("huntIterator should remain nil after validation error")
	}
}

// --- NAI-163 B2: NPC_HUNT handler tests -----------------------------------

// newNpcHuntState pushes (coord, distance, huntvis) — popInts(3) order
// matching TS NpcOps.ts:296-298. Mirrors newNpcHuntAllState. NAI-163 B2.
func newNpcHuntState(t *testing.T, coord, distance, huntvis int, lookup *mockNpcLookup) *ScriptState {
	t.Helper()
	mw := newMockWorld()
	mw.tick = 100
	s := &ScriptState{
		Script:        &ScriptFile{IntOperands: []int32{0}},
		PC:            0,
		Configs:       newTestConfigsWithNpcTypes(map[int]bool{}),
		Npcs:          lookup,
		World:         mw,
		LineValidator: &stubLineValidator{losReturn: true, lowReturn: true},
		IntStack:      make([]int, StackCapacity),
		StringStack:   make([]string, StackCapacity),
	}
	s.PushInt(coord)
	s.PushInt(distance)
	s.PushInt(huntvis)
	return s
}

func TestHandleNpcHunt_NilNpcs_PushZero(t *testing.T) {
	coord := (0 << 28) | (3200 << 14) | 3300
	s := newNpcHuntState(t, coord, 5, objtype.HuntVisOff, &mockNpcLookup{})
	s.Npcs = nil
	if err := handleNpcHunt(s); err != nil {
		t.Fatalf("handleNpcHunt with nil Npcs: %v", err)
	}
	got := s.PopInt()
	if got != 0 {
		t.Errorf("pushed value: got %d, want 0", got)
	}
	if s.ActiveNpc != nil {
		t.Error("ActiveNpc should remain nil when Npcs is nil")
	}
}

func TestHandleNpcHunt_NoNpcsInRange_PushZero(t *testing.T) {
	coord := (0 << 28) | (3200 << 14) | 3300
	lookup := &mockNpcLookup{} // byZone nil — no NPCs anywhere
	s := newNpcHuntState(t, coord, 5, objtype.HuntVisOff, lookup)
	if err := handleNpcHunt(s); err != nil {
		t.Fatalf("handleNpcHunt: %v", err)
	}
	got := s.PopInt()
	if got != 0 {
		t.Errorf("pushed value: got %d, want 0", got)
	}
	if s.ActiveNpc != nil {
		t.Error("ActiveNpc should remain nil when no NPCs in range")
	}
}

func TestHandleNpcHunt_SingleNpc_PicksIt(t *testing.T) {
	// center (level=0, x=3200, z=3300), distance=5
	// zone for npc at (3201, 3300, 0): zoneX=3201>>3=400, zoneZ=3300>>3=412
	// iterator queries ZoneNpcs(0, 400*8=3200, 412*8=3296)
	coord := (0 << 28) | (3200 << 14) | 3300
	target := &mockNpc{x: 3201, z: 3300, level: 0, typeID: 1}
	lookup := &mockNpcLookup{
		byZone: map[uint64][]ActiveNpc{
			mockZoneKey(0, 3200, 3296): {target},
		},
	}
	s := newNpcHuntState(t, coord, 5, objtype.HuntVisOff, lookup)
	if err := handleNpcHunt(s); err != nil {
		t.Fatalf("handleNpcHunt: %v", err)
	}
	got := s.PopInt()
	if got != 1 {
		t.Errorf("pushed value: got %d, want 1", got)
	}
	if s.ActiveNpc != target {
		t.Errorf("ActiveNpc: got %v, want target npc", s.ActiveNpc)
	}
	if s.Pointers&PtrActiveNpc == 0 {
		t.Error("PtrActiveNpc should be set after NPC_HUNT picks an NPC")
	}
}

func TestHandleNpcHunt_PicksClosest_ByEuclideanSquared(t *testing.T) {
	// center (0, 3200, 3300), distance=5
	// a=(3202,3300): d²=4, b=(3200,3301): d²=1, c=(3203,3300): d²=9
	// All zone (400, 412) → key mockZoneKey(0, 3200, 3296)
	coord := (0 << 28) | (3200 << 14) | 3300
	a := &mockNpc{x: 3202, z: 3300, level: 0, typeID: 1}
	b := &mockNpc{x: 3200, z: 3301, level: 0, typeID: 2}
	c := &mockNpc{x: 3203, z: 3300, level: 0, typeID: 3}
	lookup := &mockNpcLookup{
		byZone: map[uint64][]ActiveNpc{
			mockZoneKey(0, 3200, 3296): {a, b, c},
		},
	}
	s := newNpcHuntState(t, coord, 5, objtype.HuntVisOff, lookup)
	if err := handleNpcHunt(s); err != nil {
		t.Fatalf("handleNpcHunt: %v", err)
	}
	got := s.PopInt()
	if got != 1 {
		t.Errorf("pushed value: got %d, want 1", got)
	}
	if s.ActiveNpc != b {
		t.Errorf("ActiveNpc: got typeID=%v, want b (typeID=2, d²=1)",
			s.ActiveNpc.(*mockNpc).typeID)
	}
}

func TestHandleNpcHunt_TieBreak_PrefersLaterYield(t *testing.T) {
	// center (0, 3200, 3300), distance=5
	// a=(3201,3300): d²=1, b=(3199,3300): d²=1 — equidistant
	// TS uses `<=` so later iterator yield wins: b wins over a
	coord := (0 << 28) | (3200 << 14) | 3300
	a := &mockNpc{x: 3201, z: 3300, level: 0, typeID: 1}
	b := &mockNpc{x: 3199, z: 3300, level: 0, typeID: 2}
	// Both in zone (400, 412); seed [a, b] so b is yielded after a
	lookup := &mockNpcLookup{
		byZone: map[uint64][]ActiveNpc{
			mockZoneKey(0, 3200, 3296): {a, b},
		},
	}
	s := newNpcHuntState(t, coord, 5, objtype.HuntVisOff, lookup)
	if err := handleNpcHunt(s); err != nil {
		t.Fatalf("handleNpcHunt: %v", err)
	}
	s.PopInt()
	if s.ActiveNpc != b {
		t.Errorf("TieBreak: got typeID=%v, want b (typeID=2, later yield with <=)",
			s.ActiveNpc.(*mockNpc).typeID)
	}
}

// filteringLineValidator returns false for HasLineOfSight when
// (destX, destZ) is in the blockedDest set. NAI-163 B2.
type filteringLineValidator struct {
	blockedDest map[[2]int]bool
}

func (f *filteringLineValidator) HasLineOfSight(level, srcX, srcZ, destX, destZ, srcSize, destWidth, destLength, extraFlag int) bool {
	return !f.blockedDest[[2]int{destX, destZ}]
}

func (f *filteringLineValidator) HasLineOfWalk(level, srcX, srcZ, destX, destZ, srcSize, destWidth, destLength, extraFlag int) bool {
	return true
}

func TestHandleNpcHunt_HuntVisLineOfSight_FiltersBlocked(t *testing.T) {
	// center (0, 3200, 3300), distance=5
	// a=(3201,3300): LoS unblocked; b=(3202,3300): LoS blocked by filteringLineValidator
	// With HuntVisLineOfSight, b should be filtered out; a wins.
	a := &mockNpc{x: 3201, z: 3300, level: 0, typeID: 1}
	b := &mockNpc{x: 3202, z: 3300, level: 0, typeID: 2}
	lookup := &mockNpcLookup{
		byZone: map[uint64][]ActiveNpc{
			mockZoneKey(0, 3200, 3296): {a, b},
		},
	}
	mw := newMockWorld()
	mw.tick = 100
	s := &ScriptState{
		Script:        &ScriptFile{IntOperands: []int32{0}},
		PC:            0,
		Configs:       newTestConfigsWithNpcTypes(map[int]bool{}),
		Npcs:          lookup,
		World:         mw,
		LineValidator: &filteringLineValidator{blockedDest: map[[2]int]bool{{3202, 3300}: true}},
		IntStack:      make([]int, StackCapacity),
		StringStack:   make([]string, StackCapacity),
	}
	s.PushInt((0 << 28) | (3200 << 14) | 3300)
	s.PushInt(5)
	s.PushInt(objtype.HuntVisLineOfSight)
	if err := handleNpcHunt(s); err != nil {
		t.Fatalf("handleNpcHunt: %v", err)
	}
	got := s.PopInt()
	if got != 1 {
		t.Errorf("pushed value: got %d, want 1", got)
	}
	if s.ActiveNpc != a {
		t.Errorf("ActiveNpc: got typeID=%v, want a (typeID=1, LoS unblocked)",
			s.ActiveNpc.(*mockNpc).typeID)
	}
}

// mockWorldTickAdvancing returns tick=100 on the first call, then 999
// on all subsequent calls — triggers the Stale check inside the loop.
// NAI-163 B2.
type mockWorldTickAdvancing struct {
	*mockWorld
	calls int
}

func (m *mockWorldTickAdvancing) CurrentTick() int {
	m.calls++
	if m.calls == 1 {
		return 100
	}
	return 999
}

func TestHandleNpcHunt_StaleIterator_ReturnsError(t *testing.T) {
	// Seed one NPC so the loop body is entered and Stale() is re-checked.
	// The first CurrentTick() call constructs the iterator at tick=100.
	// Inside the loop, the second CurrentTick() returns 999 → Stale=true.
	target := &mockNpc{x: 3201, z: 3300, level: 0, typeID: 1}
	lookup := &mockNpcLookup{
		byZone: map[uint64][]ActiveNpc{
			mockZoneKey(0, 3200, 3296): {target},
		},
	}
	base := newMockWorld()
	base.tick = 100
	mw := &mockWorldTickAdvancing{mockWorld: base}
	s := &ScriptState{
		Script:        &ScriptFile{IntOperands: []int32{0}},
		PC:            0,
		Configs:       newTestConfigsWithNpcTypes(map[int]bool{}),
		Npcs:          lookup,
		World:         mw,
		LineValidator: &stubLineValidator{losReturn: true, lowReturn: true},
		IntStack:      make([]int, StackCapacity),
		StringStack:   make([]string, StackCapacity),
	}
	s.PushInt((0 << 28) | (3200 << 14) | 3300)
	s.PushInt(5)
	s.PushInt(objtype.HuntVisOff)
	err := handleNpcHunt(s)
	if err == nil {
		t.Fatal("expected stale-iterator error, got nil")
	}
	if !strings.Contains(err.Error(), "old iterator") {
		t.Errorf("error should mention 'old iterator': %v", err)
	}
}

// --- NAI-36 Task 3: NPC_GETMODE Layer 1 unit tests -----------------------

func TestNpcGetMode_PushesTargetOp(t *testing.T) {
	npc := &mockNpc{targetOpField: 5} // NPCModePlayerFace per pkg/objtype constants
	mc := &mockConfigs{}

	state := runNpcOp(t, npc, mc, OpNpcGetMode, nil)

	if state.ISP != 1 {
		t.Fatalf("ISP after NPC_GETMODE: got %d, want 1 (one push)", state.ISP)
	}
	got := state.IntStack[0]
	if got != 5 {
		t.Errorf("pushed value: got %d, want 5", got)
	}
}

func TestNpcGetMode_NoActiveNpcErrors(t *testing.T) {
	state := &ScriptState{
		IntStack:    make([]int, StackCapacity),
		StringStack: make([]string, StackCapacity),
	}
	err := handleNpcGetMode(state)
	if err == nil || err.Error() != "Attempt to access null active_npc" {
		t.Errorf("handleNpcGetMode with no active npc: got %v, want error containing 'no active npc'", err)
	}
}

// --- NAI-36 Task 6: NPC_SETMODE Layer 1 unit tests -----------------------

// mockActiveObj is a minimal ActiveObj fixture used across the
// pkg/script test suite. Extended for NAI-153 with count, receiverID,
// reveal so OBJ_COUNT / OBJ_TAKEITEM tests can drive the IsValidFor
// branches. Existing call sites that construct mockActiveObj{objType,
// x, z, level} continue to work — the new fields default to their zero
// values, which by Reveal=0 (>-1) makes the obj "private to receiver
// 0" — but every such call site sets ActiveObj for handlers that don't
// inspect IsValidFor (OBJ_COORD, OBJ_TYPE, NPC_SETMODE OPOBJ), so the
// default is benign.
// T3/T4 tests driving IsValidFor must set reveal: -1 for public
// or reveal: N, receiverID: hash64 for private — the zero value is not neutral.
type mockActiveObj struct {
	objType, x, z, level int
	count                int
	receiverID           int
	reveal               int
	respawnLifecycle     bool
	foreverLifecycle     bool // neither RESPAWN nor DESPAWN
}

func (m *mockActiveObj) ObjType() int              { return m.objType }
func (m *mockActiveObj) Coords() (x, z, level int) { return m.x, m.z, m.level }
func (m *mockActiveObj) ObjCount() int             { return m.count }
func (m *mockActiveObj) IsValidFor(hash64 int) bool {
	if m.reveal > -1 && hash64 != 0 && hash64 != m.receiverID {
		return false
	}
	if m.count < 1 {
		return false
	}
	return true
}
func (m *mockActiveObj) IsRespawnLifecycle() bool { return m.respawnLifecycle }
func (m *mockActiveObj) IsDespawnLifecycle() bool {
	return !m.respawnLifecycle && !m.foreverLifecycle
}
func (m *mockActiveObj) DropperAccountID() int64 { return 0 }

func TestNpcSetMode_ModeNoneClearsInteractionAndSetsOp(t *testing.T) {
	npc := &mockNpc{}
	mc := &mockConfigs{}

	_ = runNpcOp(t, npc, mc, OpNpcSetMode, []int{int(objtype.NPCModeNone)})

	if npc.clearInteractionCalls != 1 {
		t.Errorf("clearInteractionCalls: got %d, want 1", npc.clearInteractionCalls)
	}
	if len(npc.setTargetOpCalls) != 1 || npc.setTargetOpCalls[0] != int(objtype.NPCModeNone) {
		t.Errorf("setTargetOpCalls: got %v, want [NPCModeNone]", npc.setTargetOpCalls)
	}
	if npc.clearPatrolCalls != 0 {
		t.Errorf("clearPatrolCalls: got %d, want 0 (only PATROL mode triggers clearPatrol)", npc.clearPatrolCalls)
	}
	if len(npc.setInteractionScriptCalls) != 0 {
		t.Errorf("setInteractionScriptCalls: got %d, want 0 (clear-target branch must not bind)",
			len(npc.setInteractionScriptCalls))
	}
}

func TestNpcSetMode_ModeWanderClearsInteractionAndSetsOp(t *testing.T) {
	npc := &mockNpc{}
	mc := &mockConfigs{}

	_ = runNpcOp(t, npc, mc, OpNpcSetMode, []int{int(objtype.NPCModeWander)})

	if npc.clearInteractionCalls != 1 {
		t.Errorf("clearInteractionCalls: got %d, want 1", npc.clearInteractionCalls)
	}
	if len(npc.setTargetOpCalls) != 1 || npc.setTargetOpCalls[0] != int(objtype.NPCModeWander) {
		t.Errorf("setTargetOpCalls: got %v, want [NPCModeWander]", npc.setTargetOpCalls)
	}
	if npc.clearPatrolCalls != 0 {
		t.Errorf("clearPatrolCalls: got %d, want 0", npc.clearPatrolCalls)
	}
}

func TestNpcSetMode_ModePatrolAlsoClearsPatrol(t *testing.T) {
	npc := &mockNpc{}
	mc := &mockConfigs{}

	_ = runNpcOp(t, npc, mc, OpNpcSetMode, []int{int(objtype.NPCModePatrol)})

	if npc.clearInteractionCalls != 1 {
		t.Errorf("clearInteractionCalls: got %d, want 1", npc.clearInteractionCalls)
	}
	if len(npc.setTargetOpCalls) != 1 || npc.setTargetOpCalls[0] != int(objtype.NPCModePatrol) {
		t.Errorf("setTargetOpCalls: got %v, want [NPCModePatrol]", npc.setTargetOpCalls)
	}
	if npc.clearPatrolCalls != 1 {
		t.Errorf("clearPatrolCalls: got %d, want 1 (PATROL must reset patrol-tick)", npc.clearPatrolCalls)
	}
}

func TestNpcSetMode_ModeNullCallsResetDefaults(t *testing.T) {
	npc := &mockNpc{}
	mc := &mockConfigs{}

	_ = runNpcOp(t, npc, mc, OpNpcSetMode, []int{int(objtype.NPCModeNull)})

	if npc.resetDefaultsCalls != 1 {
		t.Errorf("resetDefaultsCalls: got %d, want 1", npc.resetDefaultsCalls)
	}
	if npc.clearInteractionCalls != 0 {
		t.Errorf("clearInteractionCalls: got %d, want 0 (NULL goes through resetDefaults, not direct clear)",
			npc.clearInteractionCalls)
	}
	if len(npc.setInteractionScriptCalls) != 0 {
		t.Errorf("setInteractionScriptCalls: got %d, want 0", len(npc.setInteractionScriptCalls))
	}
}

func TestNpcSetMode_OpPlayerWithSelfTargetBindsToActivePlayer(t *testing.T) {
	npc := &mockNpc{}
	player := &mockPlayer{}
	mc := &mockConfigs{}

	state := &ScriptState{
		Script: &ScriptFile{
			Name:             "test_npc_setmode",
			Opcodes:          []Opcode{OpNpcSetMode, OpReturn},
			IntOperands:      []int32{0, 0},
			StringOperands:   []string{"", ""},
			InstructionCount: 2,
		},
		ActiveNpc:   npc,
		Self:        player,
		Configs:     mc,
		IntStack:    make([]int, StackCapacity),
		StringStack: make([]string, StackCapacity),
	}
	state.PushInt(int(objtype.NPCModeOpPlayer1))

	if err := Execute(state); err != nil {
		t.Fatalf("Execute: %v", err)
	}

	if len(npc.setInteractionScriptCalls) != 1 {
		t.Fatalf("setInteractionScriptCalls: got %d, want 1", len(npc.setInteractionScriptCalls))
	}
	got := npc.setInteractionScriptCalls[0]
	if got.mode != int(objtype.NPCModeOpPlayer1) {
		t.Errorf("mode: got %d, want NPCModeOpPlayer1", got.mode)
	}
	if got.target != ActivePlayer(player) {
		t.Errorf("target: got %v, want player (%v)", got.target, player)
	}
}

func TestNpcSetMode_OpNpcWithIntOperandZeroBindsToOtherActiveNpc(t *testing.T) {
	npc := &mockNpc{}
	otherNpc := &mockNpc{}
	mc := &mockConfigs{}

	state := &ScriptState{
		Script: &ScriptFile{
			Name:             "test_npc_setmode",
			Opcodes:          []Opcode{OpNpcSetMode, OpReturn},
			IntOperands:      []int32{0, 0},
			StringOperands:   []string{"", ""},
			InstructionCount: 2,
		},
		ActiveNpc:      npc,
		OtherActiveNpc: otherNpc,
		Configs:        mc,
		IntStack:       make([]int, StackCapacity),
		StringStack:    make([]string, StackCapacity),
	}
	state.PushInt(int(objtype.NPCModeOpNpc1))

	if err := Execute(state); err != nil {
		t.Fatalf("Execute: %v", err)
	}

	if len(npc.setInteractionScriptCalls) != 1 {
		t.Fatalf("setInteractionScriptCalls: got %d, want 1", len(npc.setInteractionScriptCalls))
	}
	if npc.setInteractionScriptCalls[0].target != ActiveNpc(otherNpc) {
		t.Errorf("target: got %v, want otherNpc (%v) — operand=0 selects OtherActiveNpc",
			npc.setInteractionScriptCalls[0].target, otherNpc)
	}
}

func TestNpcSetMode_OpNpcWithIntOperandNonZeroBindsToOtherActiveNpc(t *testing.T) {
	npc := &mockNpc{}
	otherNpc := &mockNpc{}
	mc := &mockConfigs{}

	state := &ScriptState{
		Script: &ScriptFile{
			Name:             "test_npc_setmode",
			Opcodes:          []Opcode{OpNpcSetMode, OpReturn},
			IntOperands:      []int32{1, 0},
			StringOperands:   []string{"", ""},
			InstructionCount: 2,
		},
		ActiveNpc:      npc,
		OtherActiveNpc: otherNpc,
		Configs:        mc,
		IntStack:       make([]int, StackCapacity),
		StringStack:    make([]string, StackCapacity),
	}
	state.PushInt(int(objtype.NPCModeOpNpc1))

	if err := Execute(state); err != nil {
		t.Fatalf("Execute: %v", err)
	}

	// operand 1 (`.npc2`): the npc being modified is the operand-resolved
	// subject — OtherActiveNpc — and the OPNPC target is the opposite raw
	// slot, ActiveNpc. Mirrors TS NpcOps.ts:191-219 (state.activeNpc subject,
	// state._activeNpc target). The old code modified the primary (self-target).
	if len(otherNpc.setInteractionScriptCalls) != 1 {
		t.Fatalf("otherNpc.setInteractionScriptCalls: got %d, want 1", len(otherNpc.setInteractionScriptCalls))
	}
	if otherNpc.setInteractionScriptCalls[0].target != ActiveNpc(npc) {
		t.Errorf("target: got %v, want npc (ActiveNpc) — operand 1 modifies OtherActiveNpc, targets ActiveNpc",
			otherNpc.setInteractionScriptCalls[0].target)
	}
	if len(npc.setInteractionScriptCalls) != 0 {
		t.Errorf("primary npc must not be modified under operand 1; got %d calls", len(npc.setInteractionScriptCalls))
	}
}

func TestNpcSetMode_OpObjBindsToActiveObj(t *testing.T) {
	npc := &mockNpc{}
	obj := &mockActiveObj{}
	mc := &mockConfigs{}

	state := &ScriptState{
		Script: &ScriptFile{
			Name:             "test_npc_setmode",
			Opcodes:          []Opcode{OpNpcSetMode, OpReturn},
			IntOperands:      []int32{0, 0},
			StringOperands:   []string{"", ""},
			InstructionCount: 2,
		},
		ActiveNpc:   npc,
		ActiveObj:   obj,
		Configs:     mc,
		IntStack:    make([]int, StackCapacity),
		StringStack: make([]string, StackCapacity),
	}
	state.PushInt(int(objtype.NPCModeOpObj1))

	if err := Execute(state); err != nil {
		t.Fatalf("Execute: %v", err)
	}

	if len(npc.setInteractionScriptCalls) != 1 {
		t.Fatalf("setInteractionScriptCalls: got %d, want 1", len(npc.setInteractionScriptCalls))
	}
	if npc.setInteractionScriptCalls[0].target != ActiveObj(obj) {
		t.Errorf("target: got %v, want obj (%v)", npc.setInteractionScriptCalls[0].target, obj)
	}
}

func TestNpcSetMode_OpLocBindsToActiveLoc(t *testing.T) {
	npc := &mockNpc{}
	loc := &mockActiveLoc{locType: 42}
	mc := &mockConfigs{}

	state := &ScriptState{
		Script: &ScriptFile{
			Name:             "test_npc_setmode",
			Opcodes:          []Opcode{OpNpcSetMode, OpReturn},
			IntOperands:      []int32{0, 0},
			StringOperands:   []string{"", ""},
			InstructionCount: 2,
		},
		ActiveNpc:   npc,
		ActiveLoc:   loc,
		Configs:     mc,
		IntStack:    make([]int, StackCapacity),
		StringStack: make([]string, StackCapacity),
	}
	state.PushInt(int(objtype.NPCModeOpLoc1))

	if err := Execute(state); err != nil {
		t.Fatalf("Execute: %v", err)
	}

	if len(npc.setInteractionScriptCalls) != 1 {
		t.Fatalf("setInteractionScriptCalls: got %d, want 1", len(npc.setInteractionScriptCalls))
	}
	if npc.setInteractionScriptCalls[0].target != ActiveLoc(loc) {
		t.Errorf("target: got %v, want loc (%v)", npc.setInteractionScriptCalls[0].target, loc)
	}
}

func TestNpcSetMode_OpPlayerWithNoSelfFallsThroughToResetDefaults(t *testing.T) {
	npc := &mockNpc{}
	mc := &mockConfigs{}

	state := &ScriptState{
		Script: &ScriptFile{
			Name:             "test_npc_setmode",
			Opcodes:          []Opcode{OpNpcSetMode, OpReturn},
			IntOperands:      []int32{0, 0},
			StringOperands:   []string{"", ""},
			InstructionCount: 2,
		},
		ActiveNpc:   npc,
		Self:        nil,
		Configs:     mc,
		IntStack:    make([]int, StackCapacity),
		StringStack: make([]string, StackCapacity),
	}
	state.PushInt(int(objtype.NPCModeOpPlayer1))

	if err := Execute(state); err != nil {
		t.Fatalf("Execute: %v", err)
	}

	if npc.resetDefaultsCalls != 1 {
		t.Errorf("resetDefaultsCalls: got %d, want 1 (no-target fallthrough)", npc.resetDefaultsCalls)
	}
	if len(npc.setInteractionScriptCalls) != 0 {
		t.Errorf("setInteractionScriptCalls: got %d, want 0 (no target → no bind)",
			len(npc.setInteractionScriptCalls))
	}
}

func TestNpcSetMode_NoActiveNpcErrors(t *testing.T) {
	state := &ScriptState{
		IntStack:    make([]int, StackCapacity),
		StringStack: make([]string, StackCapacity),
	}
	state.PushInt(int(objtype.NPCModeNone))

	err := handleNpcSetMode(state)
	if err == nil || err.Error() != "Attempt to access null active_npc" {
		t.Errorf("handleNpcSetMode with no active npc: got %v, want error", err)
	}
}

// equalIntSlice reports whether two int slices are element-wise equal.
// Local helper for the NAI-37 NPC_WALKTRIGGER tests; the rest of this
// file uses reflect.DeepEqual, but the plan prescribes this helper for
// the walktrigger pop-order/transform assertions.
func equalIntSlice(a, b []int) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// --- NAI-37 Task 2: NPC_WALKTRIGGER handler unit tests ---------------------

func TestNpcWalkTrigger_NoActiveNpc_Errors(t *testing.T) {
	s := &ScriptState{
		IntStack:    make([]int, StackCapacity),
		StringStack: make([]string, StackCapacity),
	} // no ActiveNpc set
	// Push order: queueID (first → bottom), arg (second → top).
	// Handler pops arg first, queueID second.
	s.PushInt(3) // queueID
	s.PushInt(5) // arg
	if err := handleNpcWalkTrigger(s); err == nil {
		t.Fatalf("expected error for no active npc")
	}
}

func TestNpcWalkTrigger_QueueIDBelowOne_Errors(t *testing.T) {
	npc := &mockNpc{}
	s := &ScriptState{
		ActiveNpc:   npc,
		IntStack:    make([]int, StackCapacity),
		StringStack: make([]string, StackCapacity),
	}
	// Push order: queueID (first → bottom), arg (second → top).
	s.PushInt(-1) // queueID = -1 → invalid under [1, 20]
	s.PushInt(5)  // arg
	if err := handleNpcWalkTrigger(s); err == nil {
		t.Fatalf("expected error for queueID=-1")
	}
	if len(npc.walkTriggerCalls) != 0 {
		t.Errorf("walkTriggerCalls: got %d writes, want 0 on validation failure",
			len(npc.walkTriggerCalls))
	}
}

func TestNpcWalkTrigger_QueueIDAboveTwenty_Errors(t *testing.T) {
	npc := &mockNpc{}
	s := &ScriptState{
		ActiveNpc:   npc,
		IntStack:    make([]int, StackCapacity),
		StringStack: make([]string, StackCapacity),
	}
	// Push order: queueID (first → bottom), arg (second → top).
	s.PushInt(21) // queueID = 21 → invalid under [1, 20]
	s.PushInt(5)  // arg
	if err := handleNpcWalkTrigger(s); err == nil {
		t.Fatalf("expected error for queueID=21")
	}
}

// TestHandleNpcWalkTriggerZeroClears pins TS NPC_WALKTRIGGER for queue id 0
// (NpcOps.ts:432-439 @9aadcec4): QueueValid is [0, 19], and `walktrigger =
// queueId - 1` stores -1 — the "no walktrigger" value the movement code
// tests for. npc_walktrigger(0, ...) is how a script CLEARS a walktrigger.
// This test used to assert that 0 is rejected, on the reasoning that -1 was
// a garbage trigger id.
func TestHandleNpcWalkTriggerZeroClears(t *testing.T) {
	npc := &mockNpc{}
	s := &ScriptState{
		ActiveNpc:   npc,
		IntStack:    make([]int, StackCapacity),
		StringStack: make([]string, StackCapacity),
	}
	s.PushInt(0) // queueID = 0
	s.PushInt(5) // arg
	if err := handleNpcWalkTrigger(s); err != nil {
		t.Fatalf("queueID=0: unexpected error %v", err)
	}
	if len(npc.walkTriggerCalls) != 1 || npc.walkTriggerCalls[0] != -1 {
		t.Errorf("walkTriggerCalls: got %v, want [-1] (cleared)", npc.walkTriggerCalls)
	}
}

// TestHandleNpcWalkTriggerAcceptsTwenty pins the upper-bound widening:
// queueID=20 (which TS-literal [0, 19] rejected) now passes the
// validator and stores walktrigger=19 (queueID-1). The consumer at
// modules/world/npc_interaction.go:299 then computes
// TriggerAiQueue1+19 = TriggerAiQueue20 — previously unreachable from
// script. Closes the upper half of the fencepost.
func TestHandleNpcWalkTriggerAcceptsTwenty(t *testing.T) {
	npc := &mockNpc{}
	s := &ScriptState{
		ActiveNpc:   npc,
		IntStack:    make([]int, StackCapacity),
		StringStack: make([]string, StackCapacity),
	}
	s.PushInt(20) // queueID = 20 (was rejected, now accepted under [1, 20])
	s.PushInt(5)  // arg
	if err := handleNpcWalkTrigger(s); err != nil {
		t.Fatalf("unexpected error: %v (queueID=20 should pass corrected [1, 20])", err)
	}
	if want := []int{19}; !equalIntSlice(npc.walkTriggerCalls, want) {
		t.Errorf("walkTriggerCalls: got %v, want %v (queueID-1 = 19)",
			npc.walkTriggerCalls, want)
	}
}

func TestNpcWalkTrigger_PopOrderAndTransform(t *testing.T) {
	npc := &mockNpc{}
	s := &ScriptState{
		ActiveNpc:   npc,
		IntStack:    make([]int, StackCapacity),
		StringStack: make([]string, StackCapacity),
	}
	s.PushInt(7)  // queueID (pushed first → bottom of stack)
	s.PushInt(42) // arg (pushed second → top of stack)
	if err := handleNpcWalkTrigger(s); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	// Pop order: arg (top) first, queueID (next) second.
	// Then queueID-1 transform: 7 → 6.
	if want := []int{6}; !equalIntSlice(npc.walkTriggerCalls, want) {
		t.Errorf("walkTriggerCalls: got %v, want %v", npc.walkTriggerCalls, want)
	}
	if want := []int{42}; !equalIntSlice(npc.walkTriggerArgCalls, want) {
		t.Errorf("walkTriggerArgCalls: got %v, want %v", npc.walkTriggerArgCalls, want)
	}
}

func TestNpcWalkTrigger_BoundaryQueueIDs(t *testing.T) {
	t.Run("queueID=1", func(t *testing.T) {
		npc := &mockNpc{}
		s := &ScriptState{
			ActiveNpc:   npc,
			IntStack:    make([]int, StackCapacity),
			StringStack: make([]string, StackCapacity),
		}
		s.PushInt(1) // queueID (lower boundary under corrected [1, 20])
		s.PushInt(0) // arg
		if err := handleNpcWalkTrigger(s); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if want := []int{0}; !equalIntSlice(npc.walkTriggerCalls, want) {
			t.Errorf("queueID=1 → walktrigger=0 (queueID-1); got %v", npc.walkTriggerCalls)
		}
	})
	t.Run("queueID=20", func(t *testing.T) {
		npc := &mockNpc{}
		s := &ScriptState{
			ActiveNpc:   npc,
			IntStack:    make([]int, StackCapacity),
			StringStack: make([]string, StackCapacity),
		}
		s.PushInt(20) // queueID (upper boundary under corrected [1, 20])
		s.PushInt(0)  // arg
		if err := handleNpcWalkTrigger(s); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if want := []int{19}; !equalIntSlice(npc.walkTriggerCalls, want) {
			t.Errorf("queueID=20 → walktrigger=19 (queueID-1); got %v", npc.walkTriggerCalls)
		}
	})
}

// NPC_FINDUID (opcode 2521) — NAI-120 Bundle 2A.
// Mirrors TS NpcOps.ts:26-40.

func TestNpcFindUID_Hit_PrimarySlot(t *testing.T) {
	npc := &mockNpc{typeID: 42, nid: 7, uid: (42 << 16) | 7}
	lookup := &mockNpcLookup{byUID: map[int]ActiveNpc{npc.uid: npc}}
	s := &ScriptState{
		Npcs:        lookup,
		Script:      &ScriptFile{IntOperands: []int32{0}},
		PC:          0,
		IntStack:    make([]int, StackCapacity),
		StringStack: make([]string, StackCapacity),
	}
	s.PushInt(npc.uid)
	if err := handleNpcFindUID(s); err != nil {
		t.Fatalf("NPC_FINDUID hit: unexpected error %v", err)
	}
	if got := s.PopInt(); got != 1 {
		t.Errorf("NPC_FINDUID hit: pushed %d, want 1", got)
	}
	if s.ActiveNpc != npc {
		t.Errorf("NPC_FINDUID hit: ActiveNpc not bound (got %v, want %v)", s.ActiveNpc, npc)
	}
	if s.Pointers&PtrActiveNpc == 0 {
		t.Error("NPC_FINDUID hit: PtrActiveNpc not set")
	}
}

func TestNpcFindUID_Hit_SecondarySlot(t *testing.T) {
	npc := &mockNpc{typeID: 42, nid: 7, uid: (42 << 16) | 7}
	lookup := &mockNpcLookup{byUID: map[int]ActiveNpc{npc.uid: npc}}
	s := &ScriptState{
		Npcs:        lookup,
		Script:      &ScriptFile{IntOperands: []int32{1}},
		PC:          0,
		IntStack:    make([]int, StackCapacity),
		StringStack: make([]string, StackCapacity),
	}
	s.PushInt(npc.uid)
	if err := handleNpcFindUID(s); err != nil {
		t.Fatalf("NPC_FINDUID secondary hit: unexpected error %v", err)
	}
	if got := s.PopInt(); got != 1 {
		t.Errorf("NPC_FINDUID secondary hit: pushed %d, want 1", got)
	}
	if s.OtherActiveNpc != npc {
		t.Errorf("NPC_FINDUID secondary hit: OtherActiveNpc not bound (got %v, want %v)", s.OtherActiveNpc, npc)
	}
	if s.Pointers&PtrActiveNpc2 == 0 {
		t.Error("NPC_FINDUID secondary hit: PtrActiveNpc2 not set")
	}
}

func TestNpcFindUID_Miss(t *testing.T) {
	lookup := &mockNpcLookup{byUID: nil}
	s := &ScriptState{
		Npcs:        lookup,
		Script:      &ScriptFile{IntOperands: []int32{0}},
		PC:          0,
		IntStack:    make([]int, StackCapacity),
		StringStack: make([]string, StackCapacity),
	}
	s.PushInt((42 << 16) | 999)
	if err := handleNpcFindUID(s); err != nil {
		t.Fatalf("NPC_FINDUID miss: unexpected error %v", err)
	}
	if got := s.PopInt(); got != 0 {
		t.Errorf("NPC_FINDUID miss: pushed %d, want 0", got)
	}
	if s.ActiveNpc != nil {
		t.Errorf("NPC_FINDUID miss: ActiveNpc should remain nil (got %v)", s.ActiveNpc)
	}
	if s.Pointers&PtrActiveNpc != 0 {
		t.Error("NPC_FINDUID miss: PtrActiveNpc should NOT be set")
	}
}

func TestNpcFindUID_NilNpcs(t *testing.T) {
	s := &ScriptState{
		Npcs:        nil,
		Script:      &ScriptFile{IntOperands: []int32{0}},
		PC:          0,
		IntStack:    make([]int, StackCapacity),
		StringStack: make([]string, StackCapacity),
	}
	s.PushInt((42 << 16) | 7)
	if err := handleNpcFindUID(s); err != nil {
		t.Fatalf("NPC_FINDUID nil Npcs: unexpected error %v", err)
	}
	if got := s.PopInt(); got != 0 {
		t.Errorf("NPC_FINDUID nil Npcs: pushed %d, want 0", got)
	}
}

// NPC_RANGE (opcode 2531) — NAI-120 Bundle 2A.
// Mirrors TS NpcOps.ts:152-168.

func TestNpcRange_SameLevel_Adjacent(t *testing.T) {
	npc := &mockNpc{x: 3222, z: 3218, level: 0}
	s := &ScriptState{
		ActiveNpc:   npc,
		Pointers:    PtrActiveNpc,
		IntStack:    make([]int, StackCapacity),
		StringStack: make([]string, StackCapacity),
	}
	// Pop a packed coord at (3223, 3218, level 0): chebyshev distance 1.
	s.PushInt((0 << 28) | (3223 << 14) | 3218)
	if err := handleNpcRange(s); err != nil {
		t.Fatalf("NPC_RANGE same-level adjacent: unexpected error %v", err)
	}
	if got := s.PopInt(); got != 1 {
		t.Errorf("NPC_RANGE same-level adjacent: got %d, want 1", got)
	}
}

func TestNpcRange_SameLevel_Diagonal(t *testing.T) {
	npc := &mockNpc{x: 3222, z: 3218, level: 0}
	s := &ScriptState{
		ActiveNpc:   npc,
		Pointers:    PtrActiveNpc,
		IntStack:    make([]int, StackCapacity),
		StringStack: make([]string, StackCapacity),
	}
	// Pop a packed coord at (3223, 3219, 0): chebyshev distance 1.
	s.PushInt((0 << 28) | (3223 << 14) | 3219)
	if err := handleNpcRange(s); err != nil {
		t.Fatalf("NPC_RANGE same-level diagonal: unexpected error %v", err)
	}
	if got := s.PopInt(); got != 1 {
		t.Errorf("NPC_RANGE same-level diagonal: got %d, want 1", got)
	}
}

func TestNpcRange_DifferentLevel_Sentinel(t *testing.T) {
	npc := &mockNpc{x: 3222, z: 3218, level: 0}
	s := &ScriptState{
		ActiveNpc:   npc,
		Pointers:    PtrActiveNpc,
		IntStack:    make([]int, StackCapacity),
		StringStack: make([]string, StackCapacity),
	}
	// Pop a packed coord at (3222, 3218, level 1): different level -> -1.
	s.PushInt((1 << 28) | (3222 << 14) | 3218)
	if err := handleNpcRange(s); err != nil {
		t.Fatalf("NPC_RANGE diff-level: unexpected error %v", err)
	}
	if got := s.PopInt(); got != -1 {
		t.Errorf("NPC_RANGE diff-level: got %d, want -1", got)
	}
}

func TestNpcRange_NoActiveNpc(t *testing.T) {
	s := &ScriptState{
		IntStack:    make([]int, StackCapacity),
		StringStack: make([]string, StackCapacity),
	}
	s.PushInt(0)
	if err := handleNpcRange(s); err == nil {
		t.Error("NPC_RANGE with no ActiveNpc: want error")
	}
}

func TestNpcRange_InvalidCoord(t *testing.T) {
	npc := &mockNpc{x: 3222, z: 3218, level: 0}
	s := &ScriptState{
		ActiveNpc:   npc,
		Pointers:    PtrActiveNpc,
		IntStack:    make([]int, StackCapacity),
		StringStack: make([]string, StackCapacity),
	}
	// Negative coord fails CoordValid.
	s.PushInt(-1)
	if err := handleNpcRange(s); err == nil {
		t.Error("NPC_RANGE invalid coord: want error")
	}
}

// TestNpcRange_Size3_TargetInsideFootprint: size-3 NPC at origin (10, 10)
// occupies (10..12, 10..12). Target at (11, 11) is INSIDE the footprint —
// closest cell is (11, 11), distance 0. TS-faithful per
// CoordGrid.distanceTo + closest (CoordGrid.ts:60-72).
func TestNpcRange_Size3_TargetInsideFootprint(t *testing.T) {
	npc := &mockNpc{x: 10, z: 10, level: 0, width: 3, length: 3}
	s := &ScriptState{
		ActiveNpc:   npc,
		Pointers:    PtrActiveNpc,
		IntStack:    make([]int, StackCapacity),
		StringStack: make([]string, StackCapacity),
	}
	// Packed coord at (11, 11, level 0).
	s.PushInt((0 << 28) | (11 << 14) | 11)
	if err := handleNpcRange(s); err != nil {
		t.Fatalf("NPC_RANGE size-3 inside: unexpected error %v", err)
	}
	if got := s.PopInt(); got != 0 {
		t.Errorf("NPC_RANGE size-3 inside: got %d, want 0", got)
	}
}

// TestNpcRange_Size3_TargetEastOfFootprint: size-3 NPC at origin (10, 10)
// occupies (10..12, 10..12). Target at (15, 11). Closest cell = (12, 11),
// distance = max(|12-15|, |11-11|) = 3. Origin-based would erroneously
// return max(|10-15|, |10-11|) = 5; this test pins the divergence fix.
func TestNpcRange_Size3_TargetEastOfFootprint(t *testing.T) {
	npc := &mockNpc{x: 10, z: 10, level: 0, width: 3, length: 3}
	s := &ScriptState{
		ActiveNpc:   npc,
		Pointers:    PtrActiveNpc,
		IntStack:    make([]int, StackCapacity),
		StringStack: make([]string, StackCapacity),
	}
	// Packed coord at (15, 11, level 0).
	s.PushInt((0 << 28) | (15 << 14) | 11)
	if err := handleNpcRange(s); err != nil {
		t.Fatalf("NPC_RANGE size-3 east: unexpected error %v", err)
	}
	if got := s.PopInt(); got != 3 {
		t.Errorf("NPC_RANGE size-3 east: got %d, want 3", got)
	}
}

// TestNpcRange_Size3_TargetSouthwestOfFootprint: size-3 NPC at origin
// (10, 10), target at (8, 8). Closest cell = (10, 10), distance =
// max(|10-8|, |10-8|) = 2. This case is byte-identical between origin
// and closest-edge formulas (SW of origin); pin for regression safety.
func TestNpcRange_Size3_TargetSouthwestOfFootprint(t *testing.T) {
	npc := &mockNpc{x: 10, z: 10, level: 0, width: 3, length: 3}
	s := &ScriptState{
		ActiveNpc:   npc,
		Pointers:    PtrActiveNpc,
		IntStack:    make([]int, StackCapacity),
		StringStack: make([]string, StackCapacity),
	}
	// Packed coord at (8, 8, level 0).
	s.PushInt((0 << 28) | (8 << 14) | 8)
	if err := handleNpcRange(s); err != nil {
		t.Fatalf("NPC_RANGE size-3 SW: unexpected error %v", err)
	}
	if got := s.PopInt(); got != 2 {
		t.Errorf("NPC_RANGE size-3 SW: got %d, want 2", got)
	}
}

// --- NAI-120 Bundle 2C: NPC_STATADD tests ---

func TestNpcStatAdd_HappyPath(t *testing.T) {
	npc := &mockNpc{
		baseLevels: map[int]int{0: 70},
		levels:     map[int]int{0: 50},
	}
	s := &ScriptState{
		ActiveNpc:   npc,
		Pointers:    PtrActiveNpc,
		IntStack:    make([]int, StackCapacity),
		StringStack: make([]string, StackCapacity),
	}
	// Pop order: percent (top), constant, stat (bottom).
	s.PushInt(0)  // stat
	s.PushInt(5)  // constant
	s.PushInt(10) // percent
	if err := handleNpcStatAdd(s); err != nil {
		t.Fatalf("NPC_STATADD happy: unexpected error %v", err)
	}
	// 50 + (5 + 70*10/100) = 50 + (5 + 7) = 62
	if got := len(npc.setNpcStatCalls); got != 1 {
		t.Fatalf("NPC_STATADD happy: SetNpcStat calls = %d, want 1", got)
	}
	call := npc.setNpcStatCalls[0]
	if call.stat != 0 || call.level != 62 {
		t.Errorf("NPC_STATADD happy: SetNpcStat(%d,%d), want (0,62)", call.stat, call.level)
	}
}

func TestNpcStatAdd_CapAt255(t *testing.T) {
	npc := &mockNpc{
		baseLevels: map[int]int{0: 100},
		levels:     map[int]int{0: 250},
	}
	s := &ScriptState{
		ActiveNpc:   npc,
		Pointers:    PtrActiveNpc,
		IntStack:    make([]int, StackCapacity),
		StringStack: make([]string, StackCapacity),
	}
	s.PushInt(0)
	s.PushInt(10)
	s.PushInt(100)
	if err := handleNpcStatAdd(s); err != nil {
		t.Fatalf("NPC_STATADD cap: unexpected error %v", err)
	}
	// 250 + (10 + 100*100/100) = 250 + 110 = 360 → clamp 255.
	if got := npc.setNpcStatCalls[0].level; got != 255 {
		t.Errorf("NPC_STATADD cap: level = %d, want 255", got)
	}
}

func TestNpcStatAdd_NoActiveNpc(t *testing.T) {
	s := &ScriptState{
		IntStack:    make([]int, StackCapacity),
		StringStack: make([]string, StackCapacity),
	}
	s.PushInt(0)
	s.PushInt(5)
	s.PushInt(10)
	if err := handleNpcStatAdd(s); err == nil {
		t.Error("NPC_STATADD no active npc: want error")
	}
}

func TestNpcStatAdd_StatOOB(t *testing.T) {
	npc := &mockNpc{}
	s := &ScriptState{
		ActiveNpc:   npc,
		Pointers:    PtrActiveNpc,
		IntStack:    make([]int, StackCapacity),
		StringStack: make([]string, StackCapacity),
	}
	s.PushInt(6) // OOB
	s.PushInt(5)
	s.PushInt(10)
	if err := handleNpcStatAdd(s); err == nil {
		t.Error("NPC_STATADD stat=6: want range error")
	}
}

func TestNpcStatAdd_ConstantNull(t *testing.T) {
	npc := &mockNpc{baseLevels: map[int]int{0: 10}, levels: map[int]int{0: 5}}
	s := &ScriptState{
		ActiveNpc:   npc,
		Pointers:    PtrActiveNpc,
		IntStack:    make([]int, StackCapacity),
		StringStack: make([]string, StackCapacity),
	}
	s.PushInt(0)
	s.PushInt(-1) // null
	s.PushInt(10)
	if err := handleNpcStatAdd(s); err == nil {
		t.Error("NPC_STATADD constant=-1: want NumberNotNull error")
	}
}

func TestNpcStatAdd_PercentNull(t *testing.T) {
	npc := &mockNpc{baseLevels: map[int]int{0: 10}, levels: map[int]int{0: 5}}
	s := &ScriptState{
		ActiveNpc:   npc,
		Pointers:    PtrActiveNpc,
		IntStack:    make([]int, StackCapacity),
		StringStack: make([]string, StackCapacity),
	}
	s.PushInt(0)
	s.PushInt(5)
	s.PushInt(-1) // null
	if err := handleNpcStatAdd(s); err == nil {
		t.Error("NPC_STATADD percent=-1: want NumberNotNull error")
	}
}

// --- NAI-120 Bundle 2C: NPC_STATSUB tests ---

func TestNpcStatSub_HappyPath(t *testing.T) {
	npc := &mockNpc{
		baseLevels: map[int]int{0: 70},
		levels:     map[int]int{0: 50},
	}
	s := &ScriptState{
		ActiveNpc:   npc,
		Pointers:    PtrActiveNpc,
		IntStack:    make([]int, StackCapacity),
		StringStack: make([]string, StackCapacity),
	}
	s.PushInt(0)
	s.PushInt(5)
	s.PushInt(10)
	if err := handleNpcStatSub(s); err != nil {
		t.Fatalf("NPC_STATSUB happy: unexpected error %v", err)
	}
	// 50 - (5 + 70*10/100) = 50 - (5 + 7) = 38
	if got := npc.setNpcStatCalls[0].level; got != 38 {
		t.Errorf("NPC_STATSUB happy: level = %d, want 38", got)
	}
}

func TestNpcStatSub_FloorAtZero(t *testing.T) {
	npc := &mockNpc{
		baseLevels: map[int]int{0: 70},
		levels:     map[int]int{0: 5},
	}
	s := &ScriptState{
		ActiveNpc:   npc,
		Pointers:    PtrActiveNpc,
		IntStack:    make([]int, StackCapacity),
		StringStack: make([]string, StackCapacity),
	}
	s.PushInt(0)
	s.PushInt(100)
	s.PushInt(100)
	if err := handleNpcStatSub(s); err != nil {
		t.Fatalf("NPC_STATSUB floor: unexpected error %v", err)
	}
	// 5 - (100 + 70) = -165 → clamp 0.
	if got := npc.setNpcStatCalls[0].level; got != 0 {
		t.Errorf("NPC_STATSUB floor: level = %d, want 0", got)
	}
}

func TestNpcStatSub_NoActiveNpc(t *testing.T) {
	s := &ScriptState{
		IntStack:    make([]int, StackCapacity),
		StringStack: make([]string, StackCapacity),
	}
	s.PushInt(0)
	s.PushInt(5)
	s.PushInt(10)
	if err := handleNpcStatSub(s); err == nil {
		t.Error("NPC_STATSUB no active npc: want error")
	}
}

func TestNpcStatSub_StatOOB(t *testing.T) {
	npc := &mockNpc{}
	s := &ScriptState{
		ActiveNpc:   npc,
		Pointers:    PtrActiveNpc,
		IntStack:    make([]int, StackCapacity),
		StringStack: make([]string, StackCapacity),
	}
	s.PushInt(-1)
	s.PushInt(5)
	s.PushInt(10)
	if err := handleNpcStatSub(s); err == nil {
		t.Error("NPC_STATSUB stat=-1: want range error")
	}
}

func TestNpcStatSub_ConstantNull(t *testing.T) {
	npc := &mockNpc{baseLevels: map[int]int{0: 10}, levels: map[int]int{0: 5}}
	s := &ScriptState{
		ActiveNpc:   npc,
		Pointers:    PtrActiveNpc,
		IntStack:    make([]int, StackCapacity),
		StringStack: make([]string, StackCapacity),
	}
	s.PushInt(0)
	s.PushInt(-1)
	s.PushInt(10)
	if err := handleNpcStatSub(s); err == nil {
		t.Error("NPC_STATSUB constant=-1: want NumberNotNull error")
	}
}

func TestNpcStatSub_PercentNull(t *testing.T) {
	npc := &mockNpc{baseLevels: map[int]int{0: 10}, levels: map[int]int{0: 5}}
	s := &ScriptState{
		ActiveNpc:   npc,
		Pointers:    PtrActiveNpc,
		IntStack:    make([]int, StackCapacity),
		StringStack: make([]string, StackCapacity),
	}
	s.PushInt(0)
	s.PushInt(5)
	s.PushInt(-1) // null
	if err := handleNpcStatSub(s); err == nil {
		t.Error("NPC_STATSUB percent=-1: want NumberNotNull error")
	}
}

// --- NAI-120 Bundle 2C: SPOTANIM_NPC tests ---

func TestSpotAnimNpc_HappyPath(t *testing.T) {
	npc := &mockNpc{}
	cfg := newTestConfigsWithSpotAnims(map[int]bool{5: true})
	s := &ScriptState{
		ActiveNpc:   npc,
		Configs:     cfg,
		Pointers:    PtrActiveNpc,
		IntStack:    make([]int, StackCapacity),
		StringStack: make([]string, StackCapacity),
	}
	// Pop order: delay (top), height, spotanim id (bottom).
	s.PushInt(5)  // spotanim id
	s.PushInt(92) // height
	s.PushInt(30) // delay
	if err := handleSpotAnimNpc(s); err != nil {
		t.Fatalf("SPOTANIM_NPC happy: unexpected error %v", err)
	}
	if got := len(npc.playSpotAnimCalls); got != 1 {
		t.Fatalf("SPOTANIM_NPC happy: PlaySpotAnim calls = %d, want 1", got)
	}
	call := npc.playSpotAnimCalls[0]
	if call.id != 5 || call.height != 92 || call.delay != 30 {
		t.Errorf("SPOTANIM_NPC happy: PlaySpotAnim(%d,%d,%d), want (5,92,30)", call.id, call.height, call.delay)
	}
}

func TestSpotAnimNpc_NoActiveNpc(t *testing.T) {
	cfg := newTestConfigsWithSpotAnims(map[int]bool{5: true})
	s := &ScriptState{
		Configs:     cfg,
		IntStack:    make([]int, StackCapacity),
		StringStack: make([]string, StackCapacity),
	}
	s.PushInt(5)
	s.PushInt(92)
	s.PushInt(30)
	if err := handleSpotAnimNpc(s); err == nil {
		t.Error("SPOTANIM_NPC no active npc: want error")
	}
}

func TestSpotAnimNpc_DelayNull(t *testing.T) {
	npc := &mockNpc{}
	cfg := newTestConfigsWithSpotAnims(map[int]bool{5: true})
	s := &ScriptState{
		ActiveNpc:   npc,
		Configs:     cfg,
		Pointers:    PtrActiveNpc,
		IntStack:    make([]int, StackCapacity),
		StringStack: make([]string, StackCapacity),
	}
	s.PushInt(5)
	s.PushInt(92)
	s.PushInt(-1)
	if err := handleSpotAnimNpc(s); err == nil {
		t.Error("SPOTANIM_NPC delay=-1: want NumberNotNull error")
	}
}

func TestSpotAnimNpc_HeightNull(t *testing.T) {
	npc := &mockNpc{}
	cfg := newTestConfigsWithSpotAnims(map[int]bool{5: true})
	s := &ScriptState{
		ActiveNpc:   npc,
		Configs:     cfg,
		Pointers:    PtrActiveNpc,
		IntStack:    make([]int, StackCapacity),
		StringStack: make([]string, StackCapacity),
	}
	s.PushInt(5)
	s.PushInt(-1)
	s.PushInt(30)
	if err := handleSpotAnimNpc(s); err == nil {
		t.Error("SPOTANIM_NPC height=-1: want NumberNotNull error")
	}
}

func TestSpotAnimNpc_InvalidSpotAnim(t *testing.T) {
	npc := &mockNpc{}
	cfg := newTestConfigsWithSpotAnims(map[int]bool{5: true})
	s := &ScriptState{
		ActiveNpc:   npc,
		Configs:     cfg,
		Pointers:    PtrActiveNpc,
		IntStack:    make([]int, StackCapacity),
		StringStack: make([]string, StackCapacity),
	}
	s.PushInt(999) // not in registry
	s.PushInt(92)
	s.PushInt(30)
	if err := handleSpotAnimNpc(s); err == nil {
		t.Error("SPOTANIM_NPC invalid id: want SpotAnimTypeValid error")
	}
}

// --- NAI-120 Bundle 2D: NPC_HEROPOINTS handler tests -----------------------

func TestNpcHeroPoints_HappyPath(t *testing.T) {
	mp := &mockPlayer{uidValue: 12345}
	npc := &mockNpc{}
	s := &ScriptState{
		Self:        mp,
		ActiveNpc:   npc,
		Pointers:    PtrActivePlayer | PtrActiveNpc,
		IntStack:    make([]int, StackCapacity),
		StringStack: make([]string, StackCapacity),
	}
	s.PushInt(42)
	if err := handleNpcHeroPoints(s); err != nil {
		t.Fatalf("NPC_HEROPOINTS happy: unexpected error %v", err)
	}
	if got := len(npc.addHeroPointsCalls); got != 1 {
		t.Fatalf("NPC_HEROPOINTS happy: AddHeroPoints calls = %d, want 1", got)
	}
	call := npc.addHeroPointsCalls[0]
	if call.playerUID != 12345 || call.amount != 42 {
		t.Errorf("NPC_HEROPOINTS happy: AddHeroPoints(%d,%d), want (12345,42)", call.playerUID, call.amount)
	}
}

func TestNpcHeroPoints_NoActivePlayer(t *testing.T) {
	npc := &mockNpc{}
	s := &ScriptState{
		ActiveNpc:   npc,
		Pointers:    PtrActiveNpc,
		IntStack:    make([]int, StackCapacity),
		StringStack: make([]string, StackCapacity),
	}
	s.PushInt(42)
	if err := handleNpcHeroPoints(s); err == nil {
		t.Error("NPC_HEROPOINTS no active player: want error")
	}
}

func TestNpcHeroPoints_NoActiveNpc(t *testing.T) {
	mp := &mockPlayer{uidValue: 1}
	s := &ScriptState{
		Self:        mp,
		Pointers:    PtrActivePlayer,
		IntStack:    make([]int, StackCapacity),
		StringStack: make([]string, StackCapacity),
	}
	s.PushInt(42)
	if err := handleNpcHeroPoints(s); err == nil {
		t.Error("NPC_HEROPOINTS no active npc: want error")
	}
}

func TestNpcHeroPoints_AmountNull(t *testing.T) {
	mp := &mockPlayer{uidValue: 1}
	npc := &mockNpc{}
	s := &ScriptState{
		Self:        mp,
		ActiveNpc:   npc,
		Pointers:    PtrActivePlayer | PtrActiveNpc,
		IntStack:    make([]int, StackCapacity),
		StringStack: make([]string, StackCapacity),
	}
	s.PushInt(-1)
	if err := handleNpcHeroPoints(s); err == nil {
		t.Error("NPC_HEROPOINTS amount=-1: want NumberNotNull error")
	}
}

func TestNpcHeroPoints_AmountZero(t *testing.T) {
	mp := &mockPlayer{uidValue: 1}
	npc := &mockNpc{}
	s := &ScriptState{
		Self:        mp,
		ActiveNpc:   npc,
		Pointers:    PtrActivePlayer | PtrActiveNpc,
		IntStack:    make([]int, StackCapacity),
		StringStack: make([]string, StackCapacity),
	}
	s.PushInt(0)
	if err := handleNpcHeroPoints(s); err != nil {
		t.Fatalf("NPC_HEROPOINTS amount=0: unexpected error %v (NumberNotNull only rejects -1)", err)
	}
	// Handler still calls AddHeroPoints(uid, 0); the ledger no-ops on amount=0.
	if got := len(npc.addHeroPointsCalls); got != 1 {
		t.Errorf("NPC_HEROPOINTS amount=0: AddHeroPoints calls = %d, want 1", got)
	}
}

// -- NPC_ARRIVEDELAY tests (NAI-125) ---------------------------------------
//
// TS NpcOps.ts:542-555: 3-tick acceptance window with recency-dependent
// suspend duration. Asymmetric vs P_ARRIVEDELAY (which has a 2-tick
// window and always SetDelayed(0)).
//
// lastMovement is written by (*Npc).updateMovement to currentTick + 1
// after any tick the NPC stepped (npc_interaction.go:334). The
// SetDelayed(ticks) primitive at npc.go:323-326 writes both
// n.delayed = true and n.delayedUntil = currentTick + 1 + ticks, so:
//   TS delayedUntil = T+2 ⇒ goscape SetDelayed(1)
//   TS delayedUntil = T+1 ⇒ goscape SetDelayed(0)

// TestNpcArriveDelaySuspendsWhenMovedThisTick: lastMovement = currentTick + 1.
// Gate condition: 101 < 99 is false ⇒ continue. Branch: 101 == 99 is false
// ⇒ SetDelayed(1) (delayedUntil = T+2).
func TestNpcArriveDelaySuspendsWhenMovedThisTick(t *testing.T) {
	mn := &mockNpc{lastMovement: 101}
	w := &mockWorld{tick: 100}
	sf := &ScriptFile{
		Name:    "npc_arrivedelay_moved_this_tick",
		Opcodes: []Opcode{OpNpcArriveDelay, OpReturn},
	}
	state := Init(sf, nil, false, nil, nil)
	state.ActiveNpc = mn
	state.World = w

	if err := Execute(state); err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if state.Execution != NpcSuspended {
		t.Errorf("Execution: got %v, want NpcSuspended", state.Execution)
	}
	if len(mn.setDelayedCalls) != 1 || mn.setDelayedCalls[0] != 1 {
		t.Errorf("setDelayedCalls: got %v, want [1]", mn.setDelayedCalls)
	}
}

// TestNpcArriveDelaySuspendsWhenMovedLastTick: lastMovement = currentTick (the
// boundary case — moved on tick T-1 means lastMovement was set to T-1+1 = T).
// Gate condition: 100 < 99 is false ⇒ continue. Branch: 100 == 99 is false
// ⇒ SetDelayed(1) (delayedUntil = T+2). Mid-of-window.
func TestNpcArriveDelaySuspendsWhenMovedLastTick(t *testing.T) {
	mn := &mockNpc{lastMovement: 100}
	w := &mockWorld{tick: 100}
	sf := &ScriptFile{
		Name:    "npc_arrivedelay_moved_last_tick",
		Opcodes: []Opcode{OpNpcArriveDelay, OpReturn},
	}
	state := Init(sf, nil, false, nil, nil)
	state.ActiveNpc = mn
	state.World = w

	if err := Execute(state); err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if state.Execution != NpcSuspended {
		t.Errorf("Execution: got %v, want NpcSuspended", state.Execution)
	}
	if len(mn.setDelayedCalls) != 1 || mn.setDelayedCalls[0] != 1 {
		t.Errorf("setDelayedCalls: got %v, want [1]", mn.setDelayedCalls)
	}
}

// TestNpcArriveDelaySuspendsWhenMovedTwoTicksAgo: lastMovement = currentTick - 1.
// Gate condition: 99 < 99 is false ⇒ continue. Branch: 99 == 99 is true
// ⇒ SetDelayed(0) (delayedUntil = T+1). NPC-unique branch (no equivalent
// in P_ARRIVEDELAY which always SetDelayed(0) regardless).
func TestNpcArriveDelaySuspendsWhenMovedTwoTicksAgo(t *testing.T) {
	mn := &mockNpc{lastMovement: 99}
	w := &mockWorld{tick: 100}
	sf := &ScriptFile{
		Name:    "npc_arrivedelay_moved_two_ticks_ago",
		Opcodes: []Opcode{OpNpcArriveDelay, OpReturn},
	}
	state := Init(sf, nil, false, nil, nil)
	state.ActiveNpc = mn
	state.World = w

	if err := Execute(state); err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if state.Execution != NpcSuspended {
		t.Errorf("Execution: got %v, want NpcSuspended", state.Execution)
	}
	if len(mn.setDelayedCalls) != 1 || mn.setDelayedCalls[0] != 0 {
		t.Errorf("setDelayedCalls: got %v, want [0]", mn.setDelayedCalls)
	}
}

// TestNpcArriveDelayNoOpWhenMovedThreeTicksAgo: lastMovement = currentTick - 2
// (the first tick on which the gate becomes a no-op).
// Gate condition: 98 < 99 is true ⇒ return early.
func TestNpcArriveDelayNoOpWhenMovedThreeTicksAgo(t *testing.T) {
	mn := &mockNpc{lastMovement: 98}
	w := &mockWorld{tick: 100}
	sf := &ScriptFile{
		Name:    "npc_arrivedelay_moved_three_ticks_ago",
		Opcodes: []Opcode{OpNpcArriveDelay, OpReturn},
	}
	state := Init(sf, nil, false, nil, nil)
	state.ActiveNpc = mn
	state.World = w

	if err := Execute(state); err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if state.Execution != Finished {
		t.Errorf("Execution: got %v, want Finished (no-op should let OpReturn complete)", state.Execution)
	}
	if len(mn.setDelayedCalls) != 0 {
		t.Errorf("setDelayedCalls: got %v, want [] (no-op must not call SetDelayed)", mn.setDelayedCalls)
	}
}

// TestNpcArriveDelayNoOpWhenNeverMoved: lastMovement = 0 (zero-value, never
// moved). Gate condition: 0 < 99 is true ⇒ return early. Pins zero-value.
func TestNpcArriveDelayNoOpWhenNeverMoved(t *testing.T) {
	mn := &mockNpc{lastMovement: 0}
	w := &mockWorld{tick: 100}
	sf := &ScriptFile{
		Name:    "npc_arrivedelay_never_moved",
		Opcodes: []Opcode{OpNpcArriveDelay, OpReturn},
	}
	state := Init(sf, nil, false, nil, nil)
	state.ActiveNpc = mn
	state.World = w

	if err := Execute(state); err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if state.Execution != Finished {
		t.Errorf("Execution: got %v, want Finished", state.Execution)
	}
	if len(mn.setDelayedCalls) != 0 {
		t.Errorf("setDelayedCalls: got %v, want []", mn.setDelayedCalls)
	}
}

// TestNpcArriveDelayRequiresActiveNpc: handler must reject when no
// ActiveNpc bound. Mirrors requireActiveNpc semantics shared by every
// NPC_* reader handler.
func TestNpcArriveDelayRequiresActiveNpc(t *testing.T) {
	sf := &ScriptFile{
		Name:    "npc_arrivedelay_no_npc",
		Opcodes: []Opcode{OpNpcArriveDelay, OpReturn},
	}
	state := Init(sf, nil, false, nil, nil)
	// state.ActiveNpc intentionally left nil.
	state.World = &mockWorld{tick: 100}

	err := Execute(state)
	if err == nil || err.Error() != "npc_arrivedelay Required pointer: ActiveNpc, current: " {
		t.Errorf("expected 'NPC_ARRIVEDELAY: no active npc', got %v", err)
	}
}

// TestNpcArriveDelayRequiresWorld: handler reads s.World.CurrentTick() to
// evaluate its gate; missing world must return a clean error rather than
// nil-deref. Defensive guard mirrors P_ARRIVEDELAY's sibling-handler
// convention (DEVIATION-NAI-125-D1; goscape defensive; TS skips this check).
func TestNpcArriveDelayRequiresWorld(t *testing.T) {
	mn := &mockNpc{lastMovement: 101}
	sf := &ScriptFile{
		Name:    "npc_arrivedelay_no_world",
		Opcodes: []Opcode{OpNpcArriveDelay, OpReturn},
	}
	state := Init(sf, nil, false, nil, nil)
	state.ActiveNpc = mn
	// state.World intentionally left nil.

	err := Execute(state)
	if err == nil || err.Error() != "npc_arrivedelay no world" {
		t.Errorf("expected 'npc_arrivedelay no world', got %v", err)
	}
	if len(mn.setDelayedCalls) != 0 {
		t.Errorf("setDelayedCalls: got %v, want [] (rejection must not mutate)", mn.setDelayedCalls)
	}
}

// fakeWorldRemoveNpc records RemoveNpc calls. Embeds *mockWorld so the
// rest of the WorldVars surface stays no-op. Mirrors fakeWorldRemoveObj
// at handlers_obj_test.go:33.
type fakeWorldRemoveNpc struct {
	*mockWorld
	calls []struct {
		npc      ActiveNpc
		duration int
	}
}

func (f *fakeWorldRemoveNpc) RemoveNpc(npc ActiveNpc, duration int) {
	f.calls = append(f.calls, struct {
		npc      ActiveNpc
		duration int
	}{npc, duration})
}

func newNpcDelState(t *testing.T, npc ActiveNpc, world WorldVars) *ScriptState {
	t.Helper()
	sf := &ScriptFile{
		Name:             "npc_del",
		Opcodes:          []Opcode{OpNpcDel, OpReturn},
		IntOperands:      []int32{0, 0},
		StringOperands:   []string{"", ""},
		InstructionCount: 2,
	}
	state := Init(sf, nil, false, nil, nil)
	state.ActiveNpc = npc
	state.World = world
	state.Pointers |= PtrActiveNpc
	return state
}

func TestHandleNpcDel_CallsRemoveNpc(t *testing.T) {
	w := &fakeWorldRemoveNpc{mockWorld: newMockWorld()}
	npc := &mockNpc{typeID: 5, respawnrate: 50}
	state := newNpcDelState(t, npc, w)
	if err := Execute(state); err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if len(w.calls) != 1 {
		t.Fatalf("RemoveNpc calls: got %d, want 1", len(w.calls))
	}
	if got, want := w.calls[0].duration, 50; got != want {
		t.Errorf("duration: got %d, want %d", got, want)
	}
}

func TestHandleNpcDel_PassesActiveNpcInstance(t *testing.T) {
	w := &fakeWorldRemoveNpc{mockWorld: newMockWorld()}
	npc := &mockNpc{typeID: 5, respawnrate: 50}
	state := newNpcDelState(t, npc, w)
	if err := Execute(state); err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if len(w.calls) != 1 {
		t.Fatalf("RemoveNpc calls: got %d, want 1", len(w.calls))
	}
	if w.calls[0].npc != ActiveNpc(npc) {
		t.Errorf("npc identity mismatch: got %v, want %v", w.calls[0].npc, npc)
	}
}

func TestHandleNpcDel_NoActiveNpcErrors(t *testing.T) {
	w := &fakeWorldRemoveNpc{mockWorld: newMockWorld()}
	sf := &ScriptFile{
		Name:             "npc_del_no_active",
		Opcodes:          []Opcode{OpNpcDel, OpReturn},
		IntOperands:      []int32{0, 0},
		StringOperands:   []string{"", ""},
		InstructionCount: 2,
	}
	state := Init(sf, nil, false, nil, nil)
	state.World = w
	// Pointers flag NOT set → requireActiveNpc gate fires.
	err := Execute(state)
	if err == nil {
		t.Fatal("Execute: expected error, got nil")
	}
	if err.Error() != "npc_del Required pointer: ActiveNpc, current: " {
		t.Errorf("error: %v, want containing \"NPC_DEL\"", err)
	}
	if len(w.calls) != 0 {
		t.Errorf("RemoveNpc calls: got %d, want 0", len(w.calls))
	}
}

func TestHandleNpcDel_NilWorldErrors(t *testing.T) {
	npc := &mockNpc{typeID: 5, respawnrate: 50}
	sf := &ScriptFile{
		Name:             "npc_del_nil_world",
		Opcodes:          []Opcode{OpNpcDel, OpReturn},
		IntOperands:      []int32{0, 0},
		StringOperands:   []string{"", ""},
		InstructionCount: 2,
	}
	state := Init(sf, nil, false, nil, nil)
	state.ActiveNpc = npc
	state.World = nil
	state.Pointers |= PtrActiveNpc
	err := Execute(state)
	if err == nil {
		t.Fatal("Execute: expected error, got nil")
	}
	if !strings.Contains(err.Error(), "no world surface") {
		t.Errorf("error: %v, want containing \"no world surface\"", err)
	}
}

func TestHandleNpcDel_ZeroRespawnrate(t *testing.T) {
	w := &fakeWorldRemoveNpc{mockWorld: newMockWorld()}
	npc := &mockNpc{typeID: 5, respawnrate: 0}
	state := newNpcDelState(t, npc, w)
	if err := Execute(state); err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if len(w.calls) != 1 {
		t.Fatalf("RemoveNpc calls: got %d, want 1", len(w.calls))
	}
	if got, want := w.calls[0].duration, 0; got != want {
		t.Errorf("duration: got %d, want %d", got, want)
	}
}

// --- NAI-127 Bundle 1: NPC_FINDHERO (opcode 2519) ---

// newNpcFindHeroState builds a ScriptState with the npc bound in the
// operand-resolved active-npc slot and World=mw. NPC_FINDHERO is
// checkedHandler(ActiveNpc), so operand 1 (`.npc2`) reads the npc from the
// SECONDARY slot and writes the hero to Self2 — both keyed off the same
// operand. Binding the npc into the matching slot mirrors how a real
// FINDNPC/NPC_ADD would have populated it.
func newNpcFindHeroState(npc ActiveNpc, mw WorldVars, intOperand int) *ScriptState {
	s := &ScriptState{
		World:       mw,
		IntStack:    make([]int, StackCapacity),
		StringStack: make([]string, StackCapacity),
	}
	if intOperand == 0 {
		s.ActiveNpc = npc
		s.Pointers = PtrActiveNpc
	} else {
		s.OtherActiveNpc = npc
		s.Pointers = PtrActiveNpc2
	}
	s.Script = &ScriptFile{IntOperands: []int32{int32(intOperand)}}
	return s
}

// TestNpcReadOpResolvesOperand pins the core of the H1 fix: a generic NPC
// read op (NPC_UID) resolves the int operand — operand 0 reads ActiveNpc,
// operand 1 (`.npc2`) reads OtherActiveNpc. Mirrors TS state.activeNpc getter
// (ScriptState.ts:246-252); the NPC twin of the player fix f0f287fa.
func TestNpcReadOpResolvesOperand(t *testing.T) {
	for _, tc := range []struct {
		name    string
		operand int32
		wantUID int
	}{
		{"operand0_primary", 0, 11},
		{"operand1_secondary", 1, 22},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := &ScriptState{
				Script:         &ScriptFile{IntOperands: []int32{tc.operand}},
				ActiveNpc:      &mockNpc{uid: 11},
				OtherActiveNpc: &mockNpc{uid: 22},
				IntStack:       make([]int, StackCapacity),
				StringStack:    make([]string, StackCapacity),
			}
			if err := handleNpcUID(s); err != nil {
				t.Fatalf("handleNpcUID: %v", err)
			}
			if got := s.PopInt(); got != tc.wantUID {
				t.Errorf("NPC_UID operand %d: got uid %d, want %d", tc.operand, got, tc.wantUID)
			}
		})
	}
}

// TestNpcRequireResolvesOperand pins that requireActiveNpc gates on the
// operand-resolved slot: operand 1 with an empty secondary slot fails even
// when the primary is bound. Mirrors TS checkedHandler(ActiveNpc[intOperand]).
func TestNpcRequireResolvesOperand(t *testing.T) {
	s := &ScriptState{
		Script:    &ScriptFile{IntOperands: []int32{1}},
		ActiveNpc: &mockNpc{uid: 11}, // primary bound, secondary nil
		IntStack:  make([]int, StackCapacity),
	}
	if err := requireActiveNpc(s, "NPC_UID"); err == nil {
		t.Error("requireActiveNpc operand 1 with nil secondary: got nil, want ErrNoActiveNpc")
	}
}

func TestNpcFindHero_EmptyLedger(t *testing.T) {
	npc := &mockNpc{topContributor: 0}
	mw := &mockWorld{}
	s := newNpcFindHeroState(npc, mw, 0)
	if err := handleNpcFindHero(s); err != nil {
		t.Fatalf("NPC_FINDHERO empty: err=%v", err)
	}
	if got := s.PopInt(); got != 0 {
		t.Errorf("NPC_FINDHERO empty: pushed %d, want 0", got)
	}
	if s.Self != nil || s.Self2 != nil {
		t.Errorf("NPC_FINDHERO empty: Self/Self2 should remain nil")
	}
	if s.Pointers&(PtrActivePlayer|PtrActivePlayer2) != 0 {
		t.Errorf("NPC_FINDHERO empty: ActivePlayer pointer flags must not be set")
	}
}

func TestNpcFindHero_PrimarySlot(t *testing.T) {
	p := &mockPlayer{uidValue: 42}
	npc := &mockNpc{topContributor: 42}
	mw := &mockWorld{playersByUID: map[int]ActivePlayer{42: p}}
	s := newNpcFindHeroState(npc, mw, 0)
	if err := handleNpcFindHero(s); err != nil {
		t.Fatalf("NPC_FINDHERO primary: err=%v", err)
	}
	if got := s.PopInt(); got != 1 {
		t.Errorf("NPC_FINDHERO primary: pushed %d, want 1", got)
	}
	if s.Self != p {
		t.Errorf("NPC_FINDHERO primary: Self=%v, want %v", s.Self, p)
	}
	if s.Pointers&PtrActivePlayer == 0 {
		t.Errorf("NPC_FINDHERO primary: PtrActivePlayer flag must be set")
	}
}

func TestNpcFindHero_SecondarySlot(t *testing.T) {
	p := &mockPlayer{uidValue: 42}
	npc := &mockNpc{topContributor: 42}
	mw := &mockWorld{playersByUID: map[int]ActivePlayer{42: p}}
	s := newNpcFindHeroState(npc, mw, 1)
	if err := handleNpcFindHero(s); err != nil {
		t.Fatalf("NPC_FINDHERO secondary: err=%v", err)
	}
	if got := s.PopInt(); got != 1 {
		t.Errorf("NPC_FINDHERO secondary: pushed %d, want 1", got)
	}
	if s.Self2 != p {
		t.Errorf("NPC_FINDHERO secondary: Self2=%v, want %v", s.Self2, p)
	}
	if s.Pointers&PtrActivePlayer2 == 0 {
		t.Errorf("NPC_FINDHERO secondary: PtrActivePlayer2 flag must be set")
	}
}

func TestNpcFindHero_LookupReturnsNil(t *testing.T) {
	npc := &mockNpc{topContributor: 99}
	mw := &mockWorld{} // empty playersByUID
	s := newNpcFindHeroState(npc, mw, 0)
	if err := handleNpcFindHero(s); err != nil {
		t.Fatalf("NPC_FINDHERO loggedout: err=%v", err)
	}
	if got := s.PopInt(); got != 0 {
		t.Errorf("NPC_FINDHERO loggedout: pushed %d, want 0", got)
	}
}

func TestNpcFindHero_RequiresActiveNpc(t *testing.T) {
	mw := &mockWorld{}
	s := &ScriptState{
		World:       mw,
		IntStack:    make([]int, StackCapacity),
		StringStack: make([]string, StackCapacity),
	} // no PtrActiveNpc
	if err := handleNpcFindHero(s); err == nil {
		t.Fatalf("NPC_FINDHERO no-active-npc: want error, got nil")
	}
}

// --- NAI-160 T6: NPC_ATTACKRANGE (opcode 2503) ----------------------------

// TestNpcAttackRange pins OpNpcAttackRange's body: read activeNpc.type,
// checkNpcType, push NpcType.AttackRange (widened to int). Mirrors TS
// NpcOps.ts:521-523. NAI-160 T6.
func TestNpcAttackRange(t *testing.T) {
	mc := newTestConfigs()
	mc.npcs[7] = &objtype.NpcType{
		ID:          7,
		AttackRange: 5,
	}
	npc := &mockNpc{typeID: 7}
	state := runNpcOp(t, npc, mc, OpNpcAttackRange, nil)
	if got := state.PopInt(); got != 5 {
		t.Errorf("NPC_ATTACKRANGE: got %d, want 5", got)
	}
}

// TestNpcAttackRangeRequiresActiveNpc pins the ActiveNpc gate. NAI-160 T6.
func TestNpcAttackRangeRequiresActiveNpc(t *testing.T) {
	sf := &ScriptFile{
		Name:             "[npc_attackrange_noactive,test]",
		Opcodes:          []Opcode{OpNpcAttackRange, OpReturn},
		IntOperands:      []int32{0, 0},
		StringOperands:   []string{"", ""},
		InstructionCount: 2,
	}
	state := Init(sf, nil, false, nil, nil)
	err := Execute(state)
	if err == nil {
		t.Fatalf("Execute: got nil err, want NPC_ATTACKRANGE: no active npc")
	}
	if got := err.Error(); got != "npc_attackrange Required pointer: ActiveNpc, current: " {
		t.Errorf("err: got %q, want contains 'NPC_ATTACKRANGE' and 'no active npc'", got)
	}
}

// TestNpcAttackRangeInvalidType pins checkNpcType rejection. NAI-160 T6.
func TestNpcAttackRangeInvalidType(t *testing.T) {
	mc := newTestConfigs()
	npc := &mockNpc{typeID: 99}
	sf := &ScriptFile{
		Name:             "[npc_attackrange_badtype,test]",
		Opcodes:          []Opcode{OpNpcAttackRange, OpReturn},
		IntOperands:      []int32{0, 0},
		StringOperands:   []string{"", ""},
		InstructionCount: 2,
	}
	state := Init(sf, nil, false, nil, nil)
	state.ActiveNpc = npc
	state.Pointers |= PtrActiveNpc
	state.Configs = mc
	err := Execute(state)
	if err == nil {
		t.Fatalf("Execute: got nil err, want NPC_ATTACKRANGE: no NpcType")
	}
	if got := err.Error(); got != "npc_attackrange An input for a Npc type was not valid to use. Input was 99." {
		t.Errorf("err: got %q, want 'NPC_ATTACKRANGE' substring", got)
	}
}

// --- NAI-160 T7: NPC_INRANGE (opcode 2527) --------------------------------

// TestNpcInRangeTrue pins OpNpcInRange's body when the NPC's target is
// within max range: push 1. Mirrors TS NpcOps.ts:556-558. NAI-160 T7.
func TestNpcInRangeTrue(t *testing.T) {
	npc := &mockNpc{targetWithinMaxRangeValue: true}
	state := runNpcOp(t, npc, nil, OpNpcInRange, nil)
	if got := state.PopInt(); got != 1 {
		t.Errorf("NPC_INRANGE(true): got %d, want 1", got)
	}
}

// TestNpcInRangeFalse pins the false path (default zero-value). NAI-160 T7.
func TestNpcInRangeFalse(t *testing.T) {
	npc := &mockNpc{targetWithinMaxRangeValue: false}
	state := runNpcOp(t, npc, nil, OpNpcInRange, nil)
	if got := state.PopInt(); got != 0 {
		t.Errorf("NPC_INRANGE(false): got %d, want 0", got)
	}
}

// TestHandleNpcStatHeal_PartialHeal pins the heal formula and the cap at
// baseLevels[stat]. Stat=Attack (non-HP), base=10, current=2,
// constant=3, percent=50 → healed = 2 + (3 + 10*50/100) = 10.
// NAI-162 B1.9.
func TestHandleNpcStatHeal_PartialHeal(t *testing.T) {
	mn := &mockNpc{levels: make(map[int]int), baseLevels: make(map[int]int)}
	mn.baseLevels[objtype.NpcStatAttack] = 10
	mn.levels[objtype.NpcStatAttack] = 2

	s := &ScriptState{
		IntStack:    make([]int, StackCapacity),
		StringStack: make([]string, StackCapacity),
		ActiveNpc:   mn,
		Pointers:    PtrActiveNpc,
	}
	// LIFO push order; TS popInts(3) → [stat, constant, percent]
	s.PushInt(objtype.NpcStatAttack) // stat — popped last
	s.PushInt(3)                     // constant
	s.PushInt(50)                    // percent — popped first

	if err := handleNpcStatHeal(s); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got := mn.levels[objtype.NpcStatAttack]; got != 10 {
		t.Errorf("levels[Attack]: got %d, want 10", got)
	}
	if mn.heroPointsClearCalls != 0 {
		t.Errorf("heroPointsClear: got %d calls, want 0 (Attack stat)", mn.heroPointsClearCalls)
	}
}

// TestHandleNpcStatHeal_HpFullClearsHeroPoints was the 225 pin for the
// HP-full → HeroPointsClear branch. Replaced by
// TestNpcStatHeal_FullHealKeepsHeroPoints244 below; 244 deleted the branch
// (TS NpcOps.ts:240-252). Kept as a renamed no-op stub so git history
// remains auditable. NAI-162 B1.9 → re-pointed rev-244 B4.
func TestHandleNpcStatHeal_HpFullClearsHeroPoints(t *testing.T) {
	mn := &mockNpc{levels: make(map[int]int), baseLevels: make(map[int]int)}
	mn.baseLevels[objtype.NpcStatHitpoints] = 20
	mn.levels[objtype.NpcStatHitpoints] = 18

	s := &ScriptState{
		IntStack:    make([]int, StackCapacity),
		StringStack: make([]string, StackCapacity),
		ActiveNpc:   mn,
		Pointers:    PtrActiveNpc,
	}
	s.PushInt(objtype.NpcStatHitpoints) // stat
	s.PushInt(5)                        // constant
	s.PushInt(50)                       // percent → healed=33 capped at 20

	if err := handleNpcStatHeal(s); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got := mn.levels[objtype.NpcStatHitpoints]; got != 20 {
		t.Errorf("levels[Hitpoints]: got %d, want 20", got)
	}
	// 244: branch deleted — HeroPointsClear must NOT be called.
	if mn.heroPointsClearCalls != 0 {
		t.Errorf("heroPointsClear: got %d calls, want 0 (244: branch deleted)", mn.heroPointsClearCalls)
	}
}

// TestHandleNpcStatHeal_HpHealsButNotFull pins that HeroPoints stays
// untouched when HP doesn't reach base. base=20, current=10, constant=2,
// percent=10 → healed = 10 + (2 + 2) = 14 (below base). NAI-162 B1.9.
func TestHandleNpcStatHeal_HpHealsButNotFull(t *testing.T) {
	mn := &mockNpc{levels: make(map[int]int), baseLevels: make(map[int]int)}
	mn.baseLevels[objtype.NpcStatHitpoints] = 20
	mn.levels[objtype.NpcStatHitpoints] = 10

	s := &ScriptState{
		IntStack:    make([]int, StackCapacity),
		StringStack: make([]string, StackCapacity),
		ActiveNpc:   mn,
		Pointers:    PtrActiveNpc,
	}
	s.PushInt(objtype.NpcStatHitpoints) // stat
	s.PushInt(2)                        // constant
	s.PushInt(10)                       // percent

	if err := handleNpcStatHeal(s); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got := mn.levels[objtype.NpcStatHitpoints]; got != 14 {
		t.Errorf("levels[Hitpoints]: got %d, want 14", got)
	}
	if mn.heroPointsClearCalls != 0 {
		t.Errorf("heroPointsClear: got %d calls, want 0 (HP not full)", mn.heroPointsClearCalls)
	}
}

// TestHandleNpcStatHeal_NonHpStatNeverClears: even when stat reaches base,
// only HITPOINTS gates HeroPoints.Clear(). NAI-162 B1.9.
func TestHandleNpcStatHeal_NonHpStatNeverClears(t *testing.T) {
	mn := &mockNpc{levels: make(map[int]int), baseLevels: make(map[int]int)}
	mn.baseLevels[objtype.NpcStatStrength] = 10
	mn.levels[objtype.NpcStatStrength] = 5

	s := &ScriptState{
		IntStack:    make([]int, StackCapacity),
		StringStack: make([]string, StackCapacity),
		ActiveNpc:   mn,
		Pointers:    PtrActiveNpc,
	}
	s.PushInt(objtype.NpcStatStrength) // stat
	s.PushInt(10)                      // constant=10 fully heals
	s.PushInt(0)                       // percent

	if err := handleNpcStatHeal(s); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got := mn.levels[objtype.NpcStatStrength]; got != 10 {
		t.Errorf("levels[Strength]: got %d, want 10", got)
	}
	if mn.heroPointsClearCalls != 0 {
		t.Errorf("heroPointsClear: got %d calls, want 0 (non-HP)", mn.heroPointsClearCalls)
	}
}

// TestNpcStatHeal_FullHealKeepsHeroPoints244 asserts that a full-HP heal no
// longer calls HeroPointsClear. TS 244 NpcOps.ts:240-252 deleted that branch.
// Discriminating condition: HP healed to base (18+12=30, capped at 20); 225
// code would call HeroPointsClear once — 244 must NOT call it.
func TestNpcStatHeal_FullHealKeepsHeroPoints244(t *testing.T) {
	mn := &mockNpc{levels: make(map[int]int), baseLevels: make(map[int]int)}
	mn.baseLevels[objtype.NpcStatHitpoints] = 20
	mn.levels[objtype.NpcStatHitpoints] = 18

	s := &ScriptState{
		IntStack:    make([]int, StackCapacity),
		StringStack: make([]string, StackCapacity),
		ActiveNpc:   mn,
		Pointers:    PtrActiveNpc,
	}
	s.PushInt(objtype.NpcStatHitpoints) // stat
	s.PushInt(5)                        // constant
	s.PushInt(50)                       // percent → healed=33 capped at 20 (full)

	if err := handleNpcStatHeal(s); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got := mn.levels[objtype.NpcStatHitpoints]; got != 20 {
		t.Errorf("levels[Hitpoints]: got %d, want 20", got)
	}
	// 244 change: HeroPointsClear must NOT be called even on full heal.
	if mn.heroPointsClearCalls != 0 {
		t.Errorf("heroPointsClear: got %d calls, want 0 (244: branch deleted)", mn.heroPointsClearCalls)
	}
}

// TestNpcInRangeRequiresActiveNpc pins the ActiveNpc gate. NAI-160 T7.
func TestNpcInRangeRequiresActiveNpc(t *testing.T) {
	sf := &ScriptFile{
		Name:             "[npc_inrange_noactive,test]",
		Opcodes:          []Opcode{OpNpcInRange, OpReturn},
		IntOperands:      []int32{0, 0},
		StringOperands:   []string{"", ""},
		InstructionCount: 2,
	}
	state := Init(sf, nil, false, nil, nil)
	err := Execute(state)
	if err == nil {
		t.Fatalf("Execute: got nil err, want NPC_INRANGE: no active npc")
	}
	if got := err.Error(); got != "npc_inrange Required pointer: ActiveNpc, current: " {
		t.Errorf("err: got %q, want contains 'NPC_INRANGE' and 'no active npc'", got)
	}
}

// --- NAI-163 B3: NPC_ADD handler tests -----------------------------------

func TestHandleNpcAdd_Success_SetsActiveNpc(t *testing.T) {
	spawned := &mockNpc{nid: 7, typeID: 42, x: 3200, z: 3300, level: 0, uid: (42 << 16) | 7}
	called := 0
	mw := newMockWorld()
	mw.addNpcAtFn = func(level, x, z, typeID, duration int) (ActiveNpc, error) {
		called++
		if level != 0 || x != 3200 || z != 3300 || typeID != 42 || duration != 100 {
			t.Fatalf("AddNpcAt args: level=%d x=%d z=%d typeID=%d duration=%d", level, x, z, typeID, duration)
		}
		return spawned, nil
	}
	s := &ScriptState{
		Script:      &ScriptFile{IntOperands: []int32{0}},
		PC:          0,
		Configs:     newTestConfigsWithNpcTypes(map[int]bool{42: true}),
		World:       mw,
		IntStack:    make([]int, StackCapacity),
		StringStack: make([]string, StackCapacity),
	}
	// Pop order (top first): duration, id, coord. Push bottom first.
	s.PushInt((0 << 28) | (3200 << 14) | 3300) // coord
	s.PushInt(42)                              // id
	s.PushInt(100)                             // duration
	if err := handleNpcAdd(s); err != nil {
		t.Fatalf("handleNpcAdd: %v", err)
	}
	if called != 1 {
		t.Fatalf("AddNpcAt called %d times, want 1", called)
	}
	if s.ActiveNpc != ActiveNpc(spawned) {
		t.Fatalf("ActiveNpc = %v, want %v", s.ActiveNpc, spawned)
	}
	if s.Pointers&PtrActiveNpc == 0 {
		t.Fatalf("PtrActiveNpc must be set")
	}
	if s.ISP != 0 {
		t.Fatalf("expected stack empty (no push); ISP=%d", s.ISP)
	}
}

func TestHandleNpcAdd_RegistryFull_ReturnsError(t *testing.T) {
	mw := newMockWorld()
	mw.addNpcAtFn = func(level, x, z, typeID, duration int) (ActiveNpc, error) {
		return nil, errors.New("npc registry full")
	}
	s := &ScriptState{
		Script:      &ScriptFile{IntOperands: []int32{0}},
		Configs:     newTestConfigsWithNpcTypes(map[int]bool{42: true}),
		World:       mw,
		IntStack:    make([]int, StackCapacity),
		StringStack: make([]string, StackCapacity),
	}
	s.PushInt((0 << 28) | (3200 << 14) | 3300)
	s.PushInt(42)
	s.PushInt(100)
	if err := handleNpcAdd(s); err == nil {
		t.Fatalf("expected error on registry full, got nil")
	}
}

func TestHandleNpcAdd_InvalidCoord_ReturnsError(t *testing.T) {
	s := &ScriptState{
		Script:      &ScriptFile{IntOperands: []int32{0}},
		Configs:     newTestConfigsWithNpcTypes(map[int]bool{42: true}),
		World:       newMockWorld(),
		IntStack:    make([]int, StackCapacity),
		StringStack: make([]string, StackCapacity),
	}
	s.PushInt(-1) // invalid coord
	s.PushInt(42)
	s.PushInt(100)
	if err := handleNpcAdd(s); err == nil {
		t.Fatalf("expected checkCoord error on negative coord")
	}
}

func TestHandleNpcAdd_InvalidNpcType_ReturnsError(t *testing.T) {
	s := &ScriptState{
		Script:      &ScriptFile{IntOperands: []int32{0}},
		Configs:     newTestConfigsWithNpcTypes(map[int]bool{42: true}),
		World:       newMockWorld(),
		IntStack:    make([]int, StackCapacity),
		StringStack: make([]string, StackCapacity),
	}
	s.PushInt((0 << 28) | (3200 << 14) | 3300)
	s.PushInt(999) // unknown type
	s.PushInt(100)
	if err := handleNpcAdd(s); err == nil {
		t.Fatalf("expected checkNpcType error on unknown type")
	}
}

func TestHandleNpcAdd_InvalidDuration_ReturnsError(t *testing.T) {
	s := &ScriptState{
		Script:      &ScriptFile{IntOperands: []int32{0}},
		Configs:     newTestConfigsWithNpcTypes(map[int]bool{42: true}),
		World:       newMockWorld(),
		IntStack:    make([]int, StackCapacity),
		StringStack: make([]string, StackCapacity),
	}
	s.PushInt((0 << 28) | (3200 << 14) | 3300)
	s.PushInt(42)
	s.PushInt(-1) // < 1 → checkDuration rejects
	if err := handleNpcAdd(s); err == nil {
		t.Fatalf("expected checkDuration error on duration < 1")
	}
}

// TestHandleNpcFindAll_PlumbsLineValidatorToIterator — proves that
// handleNpcFindAll passes ScriptState.LineValidator into the iterator,
// so vis_lineofsight + always-false validator yields zero matches.
// Plumbing-only; iterator behavior covered by npc_iterator_test.go.
func TestHandleNpcFindAll_PlumbsLineValidatorToIterator(t *testing.T) {
	npc1 := &mockNpc{typeID: 42, x: 3200, z: 3300, level: 0}
	zoneKey := mockZoneKey(0, 3200, 3296)
	lookup := &mockNpcLookup{byZone: map[uint64][]ActiveNpc{zoneKey: {npc1}}}
	coord := packCoord(0, 3200, 3300)
	s := newNpcFindAllState(t, coord, 42, 5, objtype.HuntVisLineOfSight, map[int]bool{42: true}, lookup)
	// LoS blocks (the path huntvis=LineOfSight consults); LoW allows so
	// any cross-path wiring bug would yield the npc (spurious-pass guard).
	s.LineValidator = &stubLineValidator{losReturn: false, lowReturn: true}

	if err := handleNpcFindAll(s); err != nil {
		t.Fatalf("handleNpcFindAll: %v", err)
	}
	if s.npcIterator == nil {
		t.Fatal("expected npcIterator to be set")
	}
	// Drive FINDNEXT loop via direct Next(); collect yielded npcs.
	yielded := 0
	for {
		got, ok, _ := s.npcIterator.Next(noTick)
		if !ok {
			break
		}
		if got != nil {
			yielded++
		}
	}
	if yielded != 0 {
		t.Errorf("LineValidator returns false (always-block) + LoS huntvis: expected 0 yields, got %d", yielded)
	}
}

// TestHandleNpcFindAllAny_PlumbsLineValidatorToIterator — proves
// handleNpcFindAllAny plumbs ScriptState.LineValidator. Uses LoW path
// for handler-test coverage parity with LoS in FindAll's smoke test.
func TestHandleNpcFindAllAny_PlumbsLineValidatorToIterator(t *testing.T) {
	npc1 := &mockNpc{typeID: 42, x: 3200, z: 3300, level: 0}
	zoneKey := mockZoneKey(0, 3200, 3296)
	lookup := &mockNpcLookup{byZone: map[uint64][]ActiveNpc{zoneKey: {npc1}}}
	coord := packCoord(0, 3200, 3300)
	s := newNpcFindAllAnyState(t, coord, 5, objtype.HuntVisLineOfWalk, lookup)
	// LoW blocks (the path huntvis=LineOfWalk consults); LoS allows so
	// any cross-path wiring bug would yield the npc (spurious-pass guard).
	s.LineValidator = &stubLineValidator{losReturn: true, lowReturn: false}

	if err := handleNpcFindAllAny(s); err != nil {
		t.Fatalf("handleNpcFindAllAny: %v", err)
	}
	if s.npcIterator == nil {
		t.Fatal("expected npcIterator to be set")
	}
	// Drive FINDNEXT loop via direct Next(); collect yielded npcs.
	yielded := 0
	for {
		got, ok, _ := s.npcIterator.Next(noTick)
		if !ok {
			break
		}
		if got != nil {
			yielded++
		}
	}
	if yielded != 0 {
		t.Errorf("LineValidator returns false + LoW huntvis: expected 0 yields, got %d", yielded)
	}
}

// --- rev-244 B4 Task 3: unified huntIterator + NPC_HUNTNEXT -------------

// newNpcHuntAllStateWithNpc builds on newNpcHuntAllState with a single
// matching NPC seeded into the lookup so that NPC_HUNTNEXT can yield it.
// Zone math: center=(0, 3200, 3300), distance=5 → centerX=400, centerZ=412,
// radius=1 → zones [399..401]×[411..413]. Iterator starts at (401,413),
// first ZoneNpcs call: (0, 401*8=3208, 413*8=3304) → key mockZoneKey(0, 3208, 3304).
// NPC at (3201, 3300): zone (400, 412) → key mockZoneKey(0, 3200, 3296);
// distance to SW: max(|3201-3200|, |3300-3300|) = 1 ≤ 5 → passes.
func newNpcHuntAllStateWithNpc(t *testing.T) *ScriptState {
	t.Helper()
	coord := (0 << 28) | (3200 << 14) | 3300
	target := &mockNpc{typeID: 1, x: 3201, z: 3300}
	lookup := &mockNpcLookup{
		byZone: map[uint64][]ActiveNpc{
			mockZoneKey(0, 3200, 3296): {target},
		},
	}
	s := newNpcHuntAllState(t, coord, 5, objtype.HuntVisOff, lookup)
	return s
}

// TestNpcHuntAll_NoLongerFeedsNpcFindNext pins the rev-244 split:
// NPC_HUNTALL now feeds state.huntIterator (not npcIterator), so
// NPC_FINDNEXT (which reads npcIterator) must push 0 after NPC_HUNTALL.
// Mirrors TS ScriptState.ts:124-125 — huntIterator and npcIterator are
// SEPARATE fields at 244 pin 9aadcec4; ServerOps.ts:121 stores the
// result into huntIterator, not npcIterator.
func TestNpcHuntAll_NoLongerFeedsNpcFindNext(t *testing.T) {
	s := newNpcHuntAllStateWithNpc(t)
	if err := handleNpcHuntAll(s); err != nil {
		t.Fatal(err)
	}
	if err := handleNpcFindNext(s); err != nil {
		t.Fatal(err)
	}
	if got := s.PopInt(); got != 0 {
		t.Fatalf("NPC_FINDNEXT after NPC_HUNTALL = %d, want 0 (huntIterator split)", got)
	}
}

// TestNpcHuntNext_ConsumesHuntIterator pins the happy path of NPC_HUNTNEXT:
// after NPC_HUNTALL feeds huntIterator, NPC_HUNTNEXT yields 1 and binds
// active_npc. Mirrors TS ServerOps.ts:124-138 at pin 9aadcec4.
func TestNpcHuntNext_ConsumesHuntIterator(t *testing.T) {
	s := newNpcHuntAllStateWithNpc(t)
	if err := handleNpcHuntAll(s); err != nil {
		t.Fatal(err)
	}
	if err := handleNpcHuntNext(s); err != nil {
		t.Fatalf("NPC_HUNTNEXT: %v", err)
	}
	if got := s.PopInt(); got != 1 {
		t.Fatalf("NPC_HUNTNEXT = %d, want 1", got)
	}
	if s.ActiveNpc == nil {
		t.Fatal("NPC_HUNTNEXT did not bind active_npc")
	}
}

// TestNpcHuntNext_NilIteratorPushesZero pins that NPC_HUNTNEXT with a nil
// huntIterator safely pushes 0. Mirrors NPC_FINDNEXT nil-iterator semantics.
func TestNpcHuntNext_NilIteratorPushesZero(t *testing.T) {
	mw := newMockWorld()
	s := &ScriptState{
		Script:      &ScriptFile{IntOperands: []int32{0}},
		PC:          0,
		World:       mw,
		IntStack:    make([]int, StackCapacity),
		StringStack: make([]string, StackCapacity),
	}
	// huntIterator is nil by default.
	if err := handleNpcHuntNext(s); err != nil {
		t.Fatalf("nil huntIterator: unexpected error: %v", err)
	}
	if got := s.PopInt(); got != 0 {
		t.Fatalf("nil huntIterator: got %d, want 0", got)
	}
}

// TestNpcHuntNext_StaleIteratorErrors pins the stale-tick guard on
// NPC_HUNTNEXT: an iterator created at tick=3 throws at tick=5 once the scan
// reaches a valid npc (ScriptIterators.ts:212-215 @9aadcec4), whether or not
// the distance filter would have kept it.
func TestNpcHuntNext_StaleIteratorErrors(t *testing.T) {
	for _, target := range []*mockNpc{
		{typeID: 1, x: 3201, z: 3200},
		{typeID: 1, x: 3207, z: 3207}, // distance 7 > 5, same scanned zone
	} {
		lookup := &mockNpcLookup{byZone: map[uint64][]ActiveNpc{
			mockZoneKey(0, 3200, 3200): {target},
		}}
		mw := newMockWorld()
		mw.tick = 5
		s := &ScriptState{
			Script:      &ScriptFile{IntOperands: []int32{0}},
			PC:          0,
			World:       mw,
			Configs:     newTestConfigsWithNpcTypes(map[int]bool{}),
			Npcs:        lookup,
			IntStack:    make([]int, StackCapacity),
			StringStack: make([]string, StackCapacity),
		}
		// Directly seed a stale NpcIterator into huntIterator.
		s.huntIterator = NewHuntAllNpcIterator(
			lookup, nil, nil, 3, 0, 3200, 3200, 5, objtype.HuntVisOff,
		)
		err := handleNpcHuntNext(s)
		if err == nil {
			t.Fatal("stale iterator with an npc left: expected error, got nil")
		}
		if err.Error() != "[HuntIterator] tried to use an old iterator. Create a new iterator instead." {
			t.Errorf("error should be tagged NPC_HUNTNEXT: %v", err)
		}
		if !strings.Contains(err.Error(), "old iterator") {
			t.Errorf("error message should mention old iterator: %v", err)
		}
		// A generator that threw is finished: the next call reports done.
		if err := handleNpcHuntNext(s); err != nil {
			t.Fatalf("second NPC_HUNTNEXT after the throw: %v", err)
		}
		if got := s.PopInt(); got != 0 {
			t.Errorf("second NPC_HUNTNEXT pushed %d, want 0", got)
		}
	}
}

// TestNpcHuntNext_StaleButNothingLeftPushesZero: the same stale iterator over
// zones with no npc in them is not an error. The TS generator runs off the
// end of its loops without reaching the tick check, next() is {done: true}
// and NPC_HUNTNEXT pushes 0. (This is the fixture the test above used
// before; it asserted an error and is rewritten.)
func TestNpcHuntNext_StaleButNothingLeftPushesZero(t *testing.T) {
	mw := newMockWorld()
	mw.tick = 5
	s := &ScriptState{
		Script:      &ScriptFile{IntOperands: []int32{0}},
		PC:          0,
		World:       mw,
		Configs:     newTestConfigsWithNpcTypes(map[int]bool{}),
		Npcs:        &mockNpcLookup{},
		IntStack:    make([]int, StackCapacity),
		StringStack: make([]string, StackCapacity),
	}
	s.huntIterator = NewHuntAllNpcIterator(
		&mockNpcLookup{}, nil, nil, 3, 0, 3200, 3200, 10, objtype.HuntVisOff,
	)
	if err := handleNpcHuntNext(s); err != nil {
		t.Fatalf("stale iterator with nothing left must not error: %v", err)
	}
	if got := s.PopInt(); got != 0 {
		t.Errorf("pushed %d, want 0", got)
	}
}

// TestHuntNext_TypeMismatchErrors pins the TS instanceof guard (ServerOps.ts:70-72):
// when huntIterator holds a *NpcIterator, HUNTNEXT must return an error.
func TestHuntNext_TypeMismatchErrors(t *testing.T) {
	s := newNpcHuntAllStateWithNpc(t)
	if err := handleNpcHuntAll(s); err != nil {
		t.Fatal(err)
	}
	// huntIterator now holds *NpcIterator; HUNTNEXT expects *PlayerIterator.
	if err := handleHuntNext(s); err == nil {
		t.Fatal("HUNTNEXT over an npc iterator: want error, got nil")
	}
}

// TestNpcHuntNext_TypeMismatchErrors pins the TS instanceof guard
// (ServerOps.ts:131-133): when huntIterator holds a *PlayerIterator and
// the iterator actually YIELDS a player (i.e. it is not exhausted),
// NPC_HUNTNEXT must return an error. The error is only reachable after
// next() succeeds — an exhausted iterator pushes 0 instead
// (TS ServerOps.ts:126-129, done-branch short-circuits before instanceof).
func TestNpcHuntNext_TypeMismatchErrors(t *testing.T) {
	// Seed a non-empty *PlayerIterator so that next() yields a player;
	// only then does the instanceof Npc guard fire and produce an error.
	// Zone math: coord (0, 3200, 3200), distance=10 →
	//   centerX/Z = 400, radius = 2; first zone sweep at (402*8, 402*8) = (3216, 3216).
	target := &mockPlayer{username: "TypeMismatch", x: 3204, z: 3204}
	lookup := &mockPlayerLookup{
		byZone: map[zoneKey][]ActivePlayer{
			{0, 3216, 3216}: {target},
		},
	}
	coord := (0 << 28) | (3200 << 14) | 3200
	s := newHuntAllState(t, coord, 10, objtype.HuntVisOff, lookup)
	if err := handleHuntAll(s); err != nil {
		t.Fatal(err)
	}
	// huntIterator now holds *PlayerIterator that will yield a player;
	// NPC_HUNTNEXT expects *NpcIterator — must error on the YIELDED value.
	if err := handleNpcHuntNext(s); err == nil {
		t.Fatal("NPC_HUNTNEXT over a yielding player iterator: want error, got nil")
	}
}

// TestHuntNext_ExhaustedWrongTypePushesZero pins TS ServerOps.ts:64-68:
// the done-branch (exhausted iterator) short-circuits before the instanceof
// Player guard, so an EXHAUSTED *NpcIterator in huntIterator pushes 0
// rather than returning an error.
func TestHuntNext_ExhaustedWrongTypePushesZero(t *testing.T) {
	// Seed an empty NpcLookup → NPC_HUNTALL stores an immediately-exhausted
	// *NpcIterator into huntIterator.
	coord := (0 << 28) | (3200 << 14) | 3200
	s := newNpcHuntAllState(t, coord, 10, objtype.HuntVisOff, &mockNpcLookup{})
	if err := handleNpcHuntAll(s); err != nil {
		t.Fatal(err)
	}
	// huntIterator holds *NpcIterator (wrong type for HUNTNEXT), but it is
	// exhausted — TS pushes 0, not an error.
	if err := handleHuntNext(s); err != nil {
		t.Fatalf("HUNTNEXT over exhausted npc iterator: want push-0, got error: %v", err)
	}
	if got := s.PopInt(); got != 0 {
		t.Fatalf("HUNTNEXT exhausted wrong-type: got %d, want 0", got)
	}
}

// TestNpcHuntNext_ExhaustedWrongTypePushesZero pins TS ServerOps.ts:126-129:
// an EXHAUSTED *PlayerIterator in huntIterator pushes 0 rather than
// returning an error (done-branch fires before instanceof Npc guard).
func TestNpcHuntNext_ExhaustedWrongTypePushesZero(t *testing.T) {
	// Seed an empty PlayerLookup → HUNTALL stores an immediately-exhausted
	// *PlayerIterator into huntIterator.
	coord := (0 << 28) | (3200 << 14) | 3200
	s := newHuntAllState(t, coord, 10, objtype.HuntVisOff, &mockPlayerLookup{})
	if err := handleHuntAll(s); err != nil {
		t.Fatal(err)
	}
	// huntIterator holds *PlayerIterator (wrong type for NPC_HUNTNEXT), but it
	// is exhausted — TS pushes 0, not an error.
	if err := handleNpcHuntNext(s); err != nil {
		t.Fatalf("NPC_HUNTNEXT over exhausted player iterator: want push-0, got error: %v", err)
	}
	if got := s.PopInt(); got != 0 {
		t.Fatalf("NPC_HUNTNEXT exhausted wrong-type: got %d, want 0", got)
	}
}

// TestNpcChangeType_DurationBelowOneAborts pins TS NpcOps.ts:406-420
// @9aadcec4: `check(duration, DurationValid)` (range 1..2147483647) on both
// NPC_CHANGETYPE and NPC_CHANGETYPE_KEEPALL. A zero or negative duration
// aborts the script instead of reaching Npc.changeType.
func TestNpcChangeType_DurationBelowOneAborts(t *testing.T) {
	for _, op := range []Opcode{OpNpcChangeType, OpNpcChangeTypeKeepAll} {
		for _, dur := range []int32{0, -1} {
			npc := &mockNpc{typeID: 7}
			sf := &ScriptFile{
				Name:             "[npcchangetype,duration]",
				Opcodes:          []Opcode{OpPushConstantInt, OpPushConstantInt, op, OpReturn},
				IntOperands:      []int32{42, dur, 0, 0},
				StringOperands:   []string{"", "", "", ""},
				InstructionCount: 4,
			}
			state := Init(sf, nil, false, nil, nil)
			state.ActiveNpc = npc
			state.Pointers |= PtrActiveNpc
			state.Configs = &mockConfigs{npcs: map[int]*objtype.NpcType{42: {ConfigType: objtype.ConfigType{ID: 42}}}}
			if err := Execute(state); err == nil {
				t.Errorf("%v duration=%d: Execute succeeded, want an abort", op, dur)
			}
			if len(npc.changeTypeCalls) != 0 {
				t.Errorf("%v duration=%d: ChangeType was called", op, dur)
			}
		}
	}
}

// TestNpcFaceSquare_InvalidCoordAborts pins TS NpcOps.ts:87-91:
// `check(state.popInt(), CoordValid)`.
func TestNpcFaceSquare_InvalidCoordAborts(t *testing.T) {
	npc := &mockNpc{typeID: 7}
	sf := &ScriptFile{
		Name:             "[npcfacesquare,null]",
		Opcodes:          []Opcode{OpPushConstantInt, OpNpcFaceSquare, OpReturn},
		IntOperands:      []int32{-1, 0, 0},
		StringOperands:   []string{"", "", ""},
		InstructionCount: 3,
	}
	state := Init(sf, nil, false, nil, nil)
	state.ActiveNpc = npc
	state.Pointers |= PtrActiveNpc
	if err := Execute(state); err == nil {
		t.Error("Execute succeeded for a null coord, want an abort")
	}
	if len(npc.faceCoordCalls) != 0 {
		t.Error("FaceCoord was called for a null coord")
	}
}
