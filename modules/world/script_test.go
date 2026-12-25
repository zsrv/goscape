package world

import (
	"bytes"
	"slices"
	"strings"
	"testing"
	"time"

	entitypkg "github.com/zsrv/goscape/pkg/entity"
	"github.com/zsrv/goscape/pkg/fonttype"
	"github.com/zsrv/goscape/pkg/inventory"
	io2 "github.com/zsrv/goscape/pkg/io/isaac"
	"github.com/zsrv/goscape/pkg/io/packet"
	gameserver "github.com/zsrv/goscape/pkg/io/protocol/game/server"
	"github.com/zsrv/goscape/pkg/objtype"
	"github.com/zsrv/goscape/pkg/rsbuf"
	"github.com/zsrv/goscape/pkg/script"
)

// buildLoginScript returns a synthetic ScriptFile equivalent to:
//
//	mes "hi"
//	return
func buildLoginScript() *script.ScriptFile {
	return &script.ScriptFile{
		Name:             "[login,test]",
		LookupKey:        script.LookupKeyForGlobal(script.TriggerLogin), // global key
		Opcodes:          []script.Opcode{script.OpPushConstantString, script.OpMes, script.OpReturn},
		IntOperands:      []int32{0, 0, 0},
		StringOperands:   []string{"hi", "", ""},
		InstructionCount: 3,
	}
}

// testProviderWithLogin returns a Provider with exactly one LOGIN script.
func testProviderWithLogin(t *testing.T) *script.Provider {
	t.Helper()
	p := script.NewProvider()
	p.Register(buildLoginScript())
	return p
}

func TestRunScriptNilNoop(t *testing.T) {
	s := newTestServer(t)
	s.scriptProvider = nil
	p, cc := newTestPlayer(t)
	p.client.encryptor = io2.New([4]uint32{1, 2, 3, 4})

	received := drainConn(t, cc)
	s.runScript(nil, p, nil, script.TriggerProc, true, nil, nil)
	p.client.flushWrite()
	got := <-received
	if len(got) != 0 {
		t.Errorf("nil script should produce 0 bytes; got %d", len(got))
	}
}

func TestRunScriptExecutesMesScript(t *testing.T) {
	s := newTestServer(t)
	s.scriptProvider = testProviderWithLogin(t)
	p, cc := newTestPlayer(t)
	p.client.encryptor = io2.New([4]uint32{1, 2, 3, 4})

	sf := s.scriptProvider.GetByTrigger(script.TriggerLogin, -1, -1)
	if sf == nil {
		t.Fatal("provider did not return login script via global lookup")
	}

	received := drainConn(t, cc)
	s.runScript(sf, p, nil, script.TriggerProc, true, nil, nil)
	p.client.flushWrite()
	got := <-received

	// Expect OpMessageGame (opcode 4, -1) with payload PJStrLF("hi") = 3 bytes.
	// Wire = opcode(1) + len(1) + payload(3) = 5 bytes.
	if len(got) != 5 {
		t.Errorf("got %d bytes, want 5 (opcode + len prefix + 'hi\\n')", len(got))
	}
	// Payload bytes 2..4 should be 'h','i',0x0a.
	if string(got[2:4]) != "hi" || got[4] != 0x0a {
		t.Errorf("payload: got %v, want 'hi\\n'", got[2:])
	}
}

func TestRunScriptHandlesError(t *testing.T) {
	s := newTestServer(t)
	p, cc := newTestPlayer(t)
	p.client.encryptor = io2.New([4]uint32{1, 2, 3, 4})

	// Script with an unknown opcode. Execute returns error; runScript must
	// not panic.
	//
	// script-core-1 closure (2026-05-31): post-fix the runner-level error
	// path emits 4+ MessageGame frames to the player ("script error: ...",
	// "file: ...", "stack backtrace:", then per-frame trace lines).
	// Pre-fix this test pinned "0 bytes" as a passive observation of the
	// dropped player/NPC script-error path. The assertion now flips to
	// "non-zero bytes were written" — pinning that the TS-faithful
	// reporter actually emits to the wire. Mirrors TS ScriptRunner.ts:
	// 188-201 Player branch of the catch block.
	bad := &script.ScriptFile{
		Name:             "bad",
		Opcodes:          []script.Opcode{9999},
		IntOperands:      []int32{0},
		StringOperands:   []string{""},
		InstructionCount: 1,
	}

	received := drainConn(t, cc)
	s.runScript(bad, p, nil, script.TriggerProc, true, nil, nil)
	p.client.flushWrite()
	got := <-received
	if len(got) == 0 {
		t.Errorf("bad script should produce script-error MessageGame frames; got 0 bytes (script-core-1 regression)")
	}
}

// TestRunScript_PlayerScriptErrorIsWordWrapped pins that every line of a
// script error reaches the player through wrappedMessageGame, as in TS
// ScriptRunner.ts:191-201 @1d25566c:
//
//	state.self.wrappedMessageGame(`script error: ${err.message}`);
//	state.self.wrappedMessageGame(`file: ${state.script.fileName}`);
//	state.self.wrappedMessageGame('stack backtrace:');
//	state.self.wrappedMessageGame(`    1: ${state.script.name} - ${state.script.fileName}:...`);
//
// i.e. `FontType.get(1).split(mes, 456)`, one MESSAGE_GAME per line.
// goscape sent each as a single MESSAGE_GAME however long it was.
//
// The test font is the zero value: every glyph is 0 wide, so the only breaks
// are split()'s forced ones at '|', which the file name supplies. Expected
// lines are from the TS split, extracted verbatim and run under bun with a
// zero-advance font.
func TestRunScript_PlayerScriptErrorIsWordWrapped(t *testing.T) {
	s := newTestServer(t)
	s.fontTypes = []*fonttype.FontType{{}, {}}
	p, cc := newTestPlayer(t)
	p.client.server = s
	seed := [4]uint32{1, 2, 3, 4}
	p.client.encryptor = io2.New(seed)

	bad := &script.ScriptFile{
		Name:             "bad",
		FileName:         "dir|bad.rs2",
		Opcodes:          []script.Opcode{9999},
		IntOperands:      []int32{0},
		StringOperands:   []string{""},
		InstructionCount: 1,
	}

	received := drainConn(t, cc)
	s.runScript(bad, p, nil, script.TriggerProc, true, nil, nil)
	p.client.flushWrite()

	var got []string
	for _, pk := range decodeGameStream(t, <-received, seed) {
		if pk.name != "MESSAGE_GAME" {
			t.Fatalf("unexpected packet %s", pk.name)
		}
		got = append(got, strings.TrimSuffix(string(pk.payload), "\n"))
	}
	if len(got) == 0 || !strings.HasPrefix(got[0], "script error: ") {
		t.Fatalf("first line: got %q, want the script error", got)
	}
	// The script has no line table, and ScriptFile.lineNumber then returns
	// lines[-1]: `undefined` (ScriptFile.ts:141-149 @1d25566c; RUN,
	// pkg/script/testdata/ts274_linenumber.txt). goscape printed 0.
	want := []string{
		"file: dir", "bad.rs2",
		"stack backtrace:",
		"    1: bad - dir", "bad.rs2:undefined",
	}
	if !slices.Equal(got[1:], want) {
		t.Errorf("lines after the error:\n got  %q\n want %q", got[1:], want)
	}
}

// TestRunScript_PlayerScriptErrorTriggersLogoutInProduction pins the
// production-gated graceful-logout side-effect of the player-anchored
// script-error reaction. Mirrors TS ScriptRunner.ts:203-206:
//
//	if (Environment.NODE_PRODUCTION) {
//	    state.self.logout();
//	    state.self.loggingOut = true;
//	}
//
// goscape does the same: the LOGOUT packet at once, loggingOut set, and no
// logout request.
//
// script-core-1 closure.
func TestRunScript_PlayerScriptErrorTriggersLogoutInProduction(t *testing.T) {
	s := newTestServer(t)
	s.cfg.NodeProduction = true
	p, _ := newTestPlayer(t)
	p.client.encryptor = io2.New([4]uint32{1, 2, 3, 4})

	bad := &script.ScriptFile{
		Name:             "bad",
		Opcodes:          []script.Opcode{9999},
		IntOperands:      []int32{0},
		StringOperands:   []string{""},
		InstructionCount: 1,
	}
	s.runScript(bad, p, nil, script.TriggerProc, true, nil, nil)

	if p.requestLogout {
		t.Errorf("requestLogout: got true, want false (TS sets loggingOut, not requestLogout)")
	}
	if !p.loggingOut {
		t.Errorf("loggingOut: got false, want true (TS state.self.loggingOut=true under NODE_PRODUCTION)")
	}
}

// TestRunScript_PlayerScriptErrorWritesLogoutAtOnce pins the wire side of
// the same catch: `state.self.logout()` writes the LOGOUT packet when the
// error happens, behind the error's messages — not when processLogouts gets
// round to removing the player. And since no logout was REQUESTED, a player
// inside a p_preventlogout window is not sent that window's message.
func TestRunScript_PlayerScriptErrorWritesLogoutAtOnce(t *testing.T) {
	s := newTestServer(t)
	s.cfg.NodeProduction = true
	p, cc := newTestPlayer(t)
	seed := [4]uint32{1, 2, 3, 4}
	p.client.server = s
	p.client.encryptor = io2.New(seed)
	p.preventLogoutUntil = s.currentTick + 100
	p.preventLogoutMessage = "You can't log out yet."

	bad := &script.ScriptFile{
		Name:             "bad",
		Opcodes:          []script.Opcode{9999},
		IntOperands:      []int32{0},
		StringOperands:   []string{""},
		InstructionCount: 1,
	}
	received := drainConn(t, cc)
	s.runScript(bad, p, nil, script.TriggerProc, true, nil, nil)
	p.client.flushWrite()
	names := packetNames(decodeGameStream(t, <-received, seed))

	if n := len(names); n < 2 || names[n-1] != "LOGOUT" || names[n-2] != "MESSAGE_GAME" {
		t.Fatalf("packets after the error: %v, want the messages and then LOGOUT", names)
	}
	if n := slices.Index(names, "LOGOUT"); n != len(names)-1 {
		t.Errorf("LOGOUT at %d of %d packets, want it once, last", n, len(names))
	}

	// The logout pass: the player cannot leave yet, and is not told so.
	s.players.add(1, playerLoopKey(""), p)
	s.processLogouts()
	if p.preventLogoutMessage == "" {
		t.Error("the p_preventlogout message was used up: the error is not a logout request")
	}
	if !s.registered(p) || !p.loggingOut {
		t.Errorf("after the logout pass: in the world %v, loggingOut %v; want both", s.registered(p), p.loggingOut)
	}
}

// TestRunScript_PlayerScriptErrorNoLogoutOutsideProduction pins the
// !NodeProduction arm: the player still receives the error MessageGame
// frames but is NOT logged out. Mirrors TS ScriptRunner.ts:203 gate.
// script-core-1 closure.
func TestRunScript_PlayerScriptErrorNoLogoutOutsideProduction(t *testing.T) {
	s := newTestServer(t)
	s.cfg.NodeProduction = false
	p, _ := newTestPlayer(t)
	p.client.encryptor = io2.New([4]uint32{1, 2, 3, 4})

	bad := &script.ScriptFile{
		Name:             "bad",
		Opcodes:          []script.Opcode{9999},
		IntOperands:      []int32{0},
		StringOperands:   []string{""},
		InstructionCount: 1,
	}
	s.runScript(bad, p, nil, script.TriggerProc, true, nil, nil)

	if p.requestLogout {
		t.Errorf("requestLogout: got true, want false (!NodeProduction must not trigger logout)")
	}
	if p.loggingOut {
		t.Errorf("loggingOut: got true, want false (!NodeProduction must not flag loggingOut)")
	}
}

// buildDelayScript returns a synthetic ScriptFile equivalent to:
//
//	mes "before"
//	p_delay 1
//	mes "after"
//	return
func buildDelayScript() *script.ScriptFile {
	return &script.ScriptFile{
		Name: "[delay,test]",
		Opcodes: []script.Opcode{
			script.OpPushConstantString, // push "before"
			script.OpMes,
			script.OpPushConstantInt, // push 1
			script.OpPDelay,
			script.OpPushConstantString, // push "after"
			script.OpMes,
			script.OpReturn,
		},
		IntOperands:      []int32{0, 0, 1, 0, 0, 0, 0},
		StringOperands:   []string{"before", "", "", "", "after", "", ""},
		InstructionCount: 7,
	}
}

// buildGreetScript is a tiny queued-target script that emits a single
// one-character message.
func buildGreetScript(key uint32, ch string) *script.ScriptFile {
	return &script.ScriptFile{
		Name:             "[greet,test]",
		LookupKey:        key,
		Opcodes:          []script.Opcode{script.OpPushConstantString, script.OpMes, script.OpReturn},
		IntOperands:      []int32{0, 0, 0},
		StringOperands:   []string{ch, "", ""},
		InstructionCount: 3,
	}
}

func TestPDelayStoresActiveScript(t *testing.T) {
	s := newTestServer(t)
	s.scriptProvider = script.NewProvider()
	p, _ := newTestPlayer(t)
	p.client.server = s
	p.client.encryptor = io2.New([4]uint32{1, 2, 3, 4})
	startTick := s.currentTick

	sf := buildDelayScript()
	s.runScript(sf, p, nil, script.TriggerProc, true, nil, nil)

	if p.activeScript == nil {
		t.Fatal("activeScript: got nil, want non-nil")
	}
	if p.activeScript.Execution != script.Suspended {
		t.Errorf("Execution: got %v, want Suspended", p.activeScript.Execution)
	}
	if !p.delayed {
		t.Error("delayed: got false, want true")
	}
	if p.delayedUntil != startTick+2 {
		t.Errorf("delayedUntil: got %d, want %d", p.delayedUntil, startTick+2)
	}
}

func TestResumeAfterDelayExpires(t *testing.T) {
	s := newTestServer(t)
	s.scriptProvider = script.NewProvider()
	p, _ := newTestPlayer(t)
	p.client.server = s
	p.client.encryptor = io2.New([4]uint32{1, 2, 3, 4})
	p.slot = 1
	s.players.set(1, p)

	s.runScript(buildDelayScript(), p, nil, script.TriggerProc, true, nil, nil)
	if p.activeScript == nil {
		t.Fatal("precondition: activeScript should be non-nil after suspension")
	}

	s.currentTick += 3
	s.processActiveScripts()

	if p.activeScript != nil {
		t.Errorf("activeScript after expiry: got %v, want nil", p.activeScript)
	}
	if p.delayed {
		t.Error("delayed after expiry: got true, want false")
	}
}

func TestResumedScriptEmitsMessageGame(t *testing.T) {
	s := newTestServer(t)
	s.scriptProvider = script.NewProvider()
	p, cc := newTestPlayer(t)
	p.client.server = s
	p.client.encryptor = io2.New([4]uint32{1, 2, 3, 4})
	p.slot = 1
	s.players.set(1, p)

	received := drainConn(t, cc)
	s.runScript(buildDelayScript(), p, nil, script.TriggerProc, true, nil, nil)
	p.client.flushWrite()
	first := <-received

	// First packet = PJStrLF("before") payload.
	// Wire = opcode(1) + len(1) + payload(7) = 9 bytes.
	if len(first) != 9 {
		t.Fatalf("first packet: got %d bytes, want 9", len(first))
	}
	if string(first[2:8]) != "before" || first[8] != 0x0a {
		t.Errorf("first payload: got %q, want 'before\\n'", first[2:])
	}

	// Advance ticks and resume. Should emit the "after" MessageGame.
	received2 := drainConn(t, cc)
	s.currentTick += 3
	s.processActiveScripts()
	p.client.flushWrite()
	second := <-received2

	// Wire = opcode(1) + len(1) + PJStrLF("after") = 1+1+6 = 8 bytes.
	if len(second) != 8 {
		t.Fatalf("second packet: got %d bytes, want 8", len(second))
	}
	if string(second[2:7]) != "after" || second[7] != 0x0a {
		t.Errorf("second payload: got %q, want 'after\\n'", second[2:])
	}
}

func TestQueueFiresAtDelayExpiry(t *testing.T) {
	s := newTestServer(t)
	s.scriptProvider = script.NewProvider()
	s.scriptProvider.RegisterAt(0xAAAA, buildGreetScript(0xAAAA, "g"))

	p, cc := newTestPlayer(t)
	p.client.server = s
	p.client.encryptor = io2.New([4]uint32{1, 2, 3, 4})
	p.slot = 1
	s.players.set(1, p)

	received := drainConn(t, cc)
	p.EnqueueScriptArgs(0xAAAA, 1, nil, nil, script.QueueNormal)

	// TS post-decrement (Player.ts:883): delay=1 reads 1 (>0, no fire) and
	// decrements to 0 on the first tick; the second tick reads 0 (<=0) and
	// fires. So an entry with delay=N fires on the (N+1)th tick.
	s.processActiveScripts()
	if len(p.queue) != 1 {
		t.Fatalf("after tick 1: queue len=%d, want 1 (read 1, no fire)", len(p.queue))
	}
	if got := p.queue[0].Delay; got != 0 {
		t.Errorf("after tick 1: Delay=%d, want 0", got)
	}

	s.processActiveScripts()
	p.client.flushWrite()
	got := <-received

	// "g\n" wire = opcode(1) + len(1) + payload(2) = 4 bytes.
	if len(got) != 4 {
		t.Fatalf("queue fire: got %d bytes, want 4", len(got))
	}
	if string(got[2:3]) != "g" || got[3] != 0x0a {
		t.Errorf("queue payload: got %q, want 'g\\n'", got[2:])
	}
	if len(p.queue) != 0 {
		t.Errorf("queue after fire: len=%d, want 0", len(p.queue))
	}
}

func TestQueueZeroDelayFiresSameTick(t *testing.T) {
	s := newTestServer(t)
	s.scriptProvider = script.NewProvider()
	s.scriptProvider.RegisterAt(0xBBBB, buildGreetScript(0xBBBB, "g"))

	p, cc := newTestPlayer(t)
	p.client.server = s
	p.client.encryptor = io2.New([4]uint32{1, 2, 3, 4})
	p.slot = 1
	s.players.set(1, p)

	received := drainConn(t, cc)
	p.EnqueueScriptArgs(0xBBBB, 0, nil, nil, script.QueueNormal)
	s.processActiveScripts()
	p.client.flushWrite()
	got := <-received

	if len(got) != 4 {
		t.Fatalf("zero-delay fire: got %d bytes, want 4", len(got))
	}
	if len(p.queue) != 0 {
		t.Errorf("queue not drained: len=%d, want 0", len(p.queue))
	}
}

func TestQueueMultipleEntriesPreservesOrder(t *testing.T) {
	s := newTestServer(t)
	s.scriptProvider = script.NewProvider()
	s.scriptProvider.RegisterAt(0xCCC1, buildGreetScript(0xCCC1, "1"))
	s.scriptProvider.RegisterAt(0xCCC2, buildGreetScript(0xCCC2, "2"))

	p, cc := newTestPlayer(t)
	p.client.server = s
	p.client.encryptor = io2.New([4]uint32{1, 2, 3, 4})
	p.slot = 1
	s.players.set(1, p)

	received := drainConn(t, cc)
	p.EnqueueScriptArgs(0xCCC1, 0, nil, nil, script.QueueNormal)
	p.EnqueueScriptArgs(0xCCC2, 0, nil, nil, script.QueueNormal)
	s.processActiveScripts()
	p.client.flushWrite()
	got := <-received

	// Each packet = 4 bytes. Both may coalesce into one Read.
	switch len(got) {
	case 8:
		if got[2] != '1' || got[6] != '2' {
			t.Errorf("coalesced order: got %c,%c; want 1,2", got[2], got[6])
		}
	case 4:
		got2 := <-received
		if len(got2) != 4 {
			t.Fatalf("second packet: got %d, want 4", len(got2))
		}
		if got[2] != '1' || got2[2] != '2' {
			t.Errorf("order: got %c,%c; want 1,2", got[2], got2[2])
		}
	default:
		t.Fatalf("unexpected packet length: %d", len(got))
	}
}

// seedVarpTypes installs a minimal VarpTypeConfigs on s with a single
// varp (id 0, debugname "test", transmit as given) so player_varp.go
// wire logic has a config to consult.
func seedVarpTypes(s *Server, transmit bool) {
	t0 := objtype.NewVarPlayerType(0)
	t0.DebugName = "test"
	t0.Transmit = transmit
	s.varpTypes = &objtype.VarpTypeConfigs{
		ConfigNames: map[string]int{"test": 0},
		Configs:     []*objtype.VarPlayerType{t0},
	}
}

// popVarpScript builds: push_constant_int N, pop_varp 0, return.
func popVarpScript(value int32) *script.ScriptFile {
	return &script.ScriptFile{
		Name: "[popvarp,test]",
		Opcodes: []script.Opcode{
			script.OpPushConstantInt,
			script.OpPopVarp,
			script.OpReturn,
		},
		IntOperands:      []int32{value, 0, 0},
		StringOperands:   []string{"", "", ""},
		InstructionCount: 3,
	}
}

func TestVarpWireSyncSmall(t *testing.T) {
	s := newTestServer(t)
	seedVarpTypes(s, true)
	p, cc := newTestPlayer(t)
	p.client.server = s
	p.client.encryptor = io2.New([4]uint32{1, 2, 3, 4})
	p.varps = make([]int32, 1)

	received := drainConn(t, cc)
	s.runScript(popVarpScript(42), p, nil, script.TriggerProc, false, nil, nil)
	p.client.flushWrite()
	got := <-received

	// VARP_SMALL wire = opcode(1) + P2(id=0)(2) + P1(val=42)(1) = 4 bytes.
	if len(got) != 4 {
		t.Fatalf("VARP_SMALL wire: got %d bytes, want 4", len(got))
	}
	if got[1] != 0 || got[2] != 0 {
		t.Errorf("varp id bytes: got %v, want [0 0]", got[1:3])
	}
	if got[3] != 42 {
		t.Errorf("varp value byte: got %d, want 42", got[3])
	}
	if p.varps[0] != 42 {
		t.Errorf("server varps[0]: got %d, want 42", p.varps[0])
	}
}

func TestVarpWireSyncLarge(t *testing.T) {
	s := newTestServer(t)
	seedVarpTypes(s, true)
	p, cc := newTestPlayer(t)
	p.client.server = s
	p.client.encryptor = io2.New([4]uint32{1, 2, 3, 4})
	p.varps = make([]int32, 1)

	received := drainConn(t, cc)
	s.runScript(popVarpScript(10000), p, nil, script.TriggerProc, false, nil, nil)
	p.client.flushWrite()
	got := <-received

	// VARP_LARGE wire = opcode(1) + P2(id=0)(2) + P4(val=10000)(4) = 7 bytes.
	if len(got) != 7 {
		t.Fatalf("VARP_LARGE wire: got %d bytes, want 7", len(got))
	}
	if got[1] != 0 || got[2] != 0 {
		t.Errorf("varp id bytes: got %v, want [0 0]", got[1:3])
	}
	want := []byte{0x00, 0x00, 0x27, 0x10}
	for i, b := range want {
		if got[3+i] != b {
			t.Errorf("varp value byte %d: got %#x, want %#x", i, got[3+i], b)
		}
	}
}

func TestVarpTransmitFalseNoWire(t *testing.T) {
	s := newTestServer(t)
	seedVarpTypes(s, false)
	p, cc := newTestPlayer(t)
	p.client.server = s
	p.client.encryptor = io2.New([4]uint32{1, 2, 3, 4})
	p.varps = make([]int32, 1)

	received := drainConn(t, cc)
	s.runScript(popVarpScript(42), p, nil, script.TriggerProc, false, nil, nil)
	p.client.flushWrite()
	got := <-received

	if len(got) != 0 {
		t.Errorf("transmit=false varp: got %d wire bytes, want 0", len(got))
	}
	if p.varps[0] != 42 {
		t.Errorf("server varps[0]: got %d, want 42 (server-side write must still happen)", p.varps[0])
	}
}

func TestTelejumpViaScript(t *testing.T) {
	s := newTestServer(t)
	s.scriptProvider = script.NewProvider()
	p, _ := newTestPlayer(t)
	p.client.server = s
	p.client.encryptor = io2.New([4]uint32{1, 2, 3, 4})

	// Packed coord: (level=0, x=3222, z=3222) -> (0<<28) | (3222<<14) | 3222.
	packed := int32((0 << 28) | (3222 << 14) | 3222)

	// Script:
	//   push_constant_int <packed_coord>
	//   p_telejump
	//   return
	sf := &script.ScriptFile{
		Name: "[telejump,test]",
		Opcodes: []script.Opcode{
			script.OpPushConstantInt,
			script.OpPTeleJump,
			script.OpReturn,
		},
		IntOperands:      []int32{packed, 0, 0},
		StringOperands:   []string{"", "", ""},
		InstructionCount: 3,
	}

	s.runScript(sf, p, nil, script.TriggerProc, true, nil, nil)

	if p.x != 3222 {
		t.Errorf("p.x: got %d, want 3222", p.x)
	}
	if p.z != 3222 {
		t.Errorf("p.z: got %d, want 3222", p.z)
	}
	if p.level != 0 {
		t.Errorf("p.level: got %d, want 0", p.level)
	}
	if p.tele == false {
		t.Error("p.tele: got false, want true")
	}
	if p.jump == false {
		t.Error("p.jump: got false, want true")
	}
}

func TestStatAdvanceViaScript(t *testing.T) {
	s := newTestServer(t)
	s.scriptProvider = script.NewProvider()
	p, _ := newTestPlayer(t)
	p.client.server = s
	p.client.encryptor = io2.New([4]uint32{1, 2, 3, 4})
	p.stats[3] = 100

	// Script:
	//   push_constant_int 3    (stat id)
	//   push_constant_int 50   (xp to add)
	//   stat_advance
	//   return
	sf := &script.ScriptFile{
		Name: "[stat_advance,test]",
		Opcodes: []script.Opcode{
			script.OpPushConstantInt,
			script.OpPushConstantInt,
			script.OpStatAdvance,
			script.OpReturn,
		},
		IntOperands:      []int32{3, 50, 0, 0},
		StringOperands:   []string{"", "", "", ""},
		InstructionCount: 4,
	}

	s.runScript(sf, p, nil, script.TriggerProc, true, nil, nil)

	if int(p.stats[3]) != 150 {
		t.Errorf("p.stats[3]: got %d, want 150", int(p.stats[3]))
	}
}

func TestOcNameViaScript(t *testing.T) {
	s := newTestServer(t)
	s.scriptProvider = script.NewProvider()

	// Seed a fake ObjType at id 995 named "Coins". Override whatever
	// the real cache loaded.
	s.objTypes = &objtype.ObjTypeConfigs{
		ConfigNames: map[string]int{"coins": 995},
		Configs:     make([]*objtype.ObjType, 996),
	}
	s.objTypes.Configs[995] = &objtype.ObjType{
		ID: 995, DebugName: "coins",
		Name: "Coins",
	}
	s.configsView = serverConfigsView{s: s}

	p, _ := newTestPlayer(t)
	p.client.server = s
	p.client.encryptor = io2.New([4]uint32{1, 2, 3, 4})

	// Script: push_constant_int 995, oc_name, return
	// After OC_NAME pops the id and pushes the name string, we need
	// to verify the string stack got "Coins".
	sf := &script.ScriptFile{
		Name: "[ocname,test]",
		Opcodes: []script.Opcode{
			script.OpPushConstantInt,
			script.OpOcName,
			script.OpReturn,
		},
		IntOperands:      []int32{995, 0, 0},
		StringOperands:   []string{"", "", ""},
		InstructionCount: 3,
	}

	// runScript owns the state; we can't pop from it. Instead, inline
	// Init+Execute so we can inspect the string stack afterwards.
	state := script.Init(sf, p, false, nil, nil)
	state.Provider = s.scriptProvider
	state.World = s.worldVars
	state.Configs = s.configsView
	if err := script.Execute(state); err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if got := state.PopString(); got != "Coins" {
		t.Errorf("OC_NAME(995): got %q, want %q", got, "Coins")
	}
}

// TestInvAddGrantsItemsViaScript is the S5e end-to-end pipeline test:
// handler -> InvLookup -> *Player downcast -> inventory.Add. It runs a
// 4-instruction inv_add(main_inv, 995, 42) script against a freshly
// allocated main inventory and asserts GetItemCount(995) == 42.
func TestInvAddGrantsItemsViaScript(t *testing.T) {
	s := newTestServer(t)
	s.scriptProvider = script.NewProvider()

	// Seed a synthetic InvType at id 0 ("inv") with StackAll=true so a
	// count of 42 collapses into a single slot regardless of ObjType
	// stackability (INV_ADD consults inv.StackType only). Size matches
	// the real main_inv capacity.
	mainID := 0
	s.invTypes = &objtype.InvTypeConfigs{
		ConfigNames: map[string]int{"inv": mainID},
		Configs:     make([]*objtype.InvType, 1),
		Inv:         mainID,
		Worn:        -1,
	}
	s.invTypes.Configs[mainID] = &objtype.InvType{
		ID: mainID, DebugName: "inv",
		Scope:    objtype.InvTypeScopeTemp,
		Size:     28,
		StackAll: true,
	}
	// Seed a fake ObjType at id 995 ("coins") so checkObjType (NAI-131 T1
	// gate) resolves it. StackAll on the InvType makes the single-stack
	// path exercise without requiring a stackable ObjType.
	s.objTypes = &objtype.ObjTypeConfigs{
		ConfigNames: map[string]int{"coins": 995},
		Configs:     make([]*objtype.ObjType, 996),
	}
	s.objTypes.Configs[995] = &objtype.ObjType{
		ID: 995, DebugName: "coins",
		Name: "Coins",
	}
	s.configsView = serverConfigsView{s: s}
	s.invLookup = invLookupView{s: s}
	s.npcLookup = serverNpcLookup{s: s}

	p, _ := newTestPlayer(t)
	p.client.server = s
	p.client.encryptor = io2.New([4]uint32{1, 2, 3, 4})

	invType := s.invTypes.Configs[mainID]
	if invType == nil {
		t.Fatalf("InvType %d not loaded", mainID)
	}
	if p.invs == nil {
		p.invs = make(map[int]*inventory.Inventory)
	}
	p.invs[mainID] = inventory.FromType(invType)

	// Script: push mainID, push 995 (coins), push 42, inv_add, return.
	sf := &script.ScriptFile{
		Name: "[invadd,test]",
		Opcodes: []script.Opcode{
			script.OpPushConstantInt,
			script.OpPushConstantInt,
			script.OpPushConstantInt,
			script.OpInvAdd,
			script.OpReturn,
		},
		IntOperands:      []int32{int32(mainID), 995, 42, 0, 0},
		StringOperands:   []string{"", "", "", "", ""},
		InstructionCount: 5,
	}

	s.runScript(sf, p, nil, script.TriggerProc, true, nil, nil)

	inv := p.invs[mainID]
	if inv == nil {
		t.Fatal("main inv not present after runScript")
	}
	if got := inv.GetItemCount(995); got != 42 {
		t.Errorf("inv.GetItemCount(995): got %d, want 42", got)
	}
}

func TestIfOpenMainSetsModalState(t *testing.T) {
	s := newTestServer(t)
	s.scriptProvider = script.NewProvider()
	s.configsView = serverConfigsView{s: s}
	s.invLookup = invLookupView{s: s}
	s.npcLookup = serverNpcLookup{s: s}
	p, _ := newTestPlayer(t)
	p.client.server = s
	p.client.encryptor = io2.New([4]uint32{1, 2, 3, 4})

	sf := &script.ScriptFile{
		Name: "[ifopen,test]",
		Opcodes: []script.Opcode{
			script.OpPushConstantInt,
			script.OpIfOpenMain,
			script.OpReturn,
		},
		IntOperands:      []int32{1234, 0, 0},
		StringOperands:   []string{"", "", ""},
		InstructionCount: 3,
	}
	s.runScript(sf, p, nil, script.TriggerProc, true, nil, nil)

	if p.modalMain != 1234 {
		t.Errorf("modalMain: got %d, want 1234", p.modalMain)
	}
	if p.modalState&modalStateMain == 0 {
		t.Error("modalState: main bit not set")
	}
	if !p.refreshModal {
		t.Error("refreshModal: want true")
	}
}

func TestIfSetTextEmitsWire(t *testing.T) {
	s := newTestServer(t)
	s.scriptProvider = script.NewProvider()
	s.configsView = serverConfigsView{s: s}
	s.invLookup = invLookupView{s: s}
	s.npcLookup = serverNpcLookup{s: s}
	p, cc := newTestPlayer(t)
	p.client.server = s
	p.client.encryptor = io2.New([4]uint32{1, 2, 3, 4})

	// Script: push "hi" (string), push 7 (com), if_settext, return
	// TS pop order: text = popString(), com = popInt() — so push
	// string first then int, making each the top of its respective stack.
	sf := &script.ScriptFile{
		Name: "[ifsettext,test]",
		Opcodes: []script.Opcode{
			script.OpPushConstantString,
			script.OpPushConstantInt,
			script.OpIfSetText,
			script.OpReturn,
		},
		IntOperands:      []int32{0, 7, 0, 0},
		StringOperands:   []string{"hi", "", "", ""},
		InstructionCount: 4,
	}

	received := drainConn(t, cc)
	s.runScript(sf, p, nil, script.TriggerProc, true, nil, nil)
	p.client.flushWrite()
	got := <-received

	// OpIfSetText has PayloadSize -2 (2-byte length prefix).
	// Wire = opcode(1) + len2(2) + P2(com=7)(2) + PJStrLF("hi")(3) = 8 bytes.
	if len(got) != 8 {
		t.Fatalf("wire: got %d bytes, want 8", len(got))
	}
	// got[1..2] = 2-byte payload length (= 5)
	// got[3..4] = P2(7)
	// got[5..6] = "hi"
	// got[7]    = 0x0a
	if got[3] != 0 || got[4] != 7 {
		t.Errorf("com: got %d, want 7", (int(got[3])<<8)|int(got[4]))
	}
	if string(got[5:7]) != "hi" || got[7] != 0x0a {
		t.Errorf("text: got %q", got[5:])
	}
}

// TestIfSetAnimWireMinusOne pins the rev-274 IF_SETANIM(-1) passthrough at
// the wire layer: seq=-1 is encoded as 0xFFFF (P2 of uint16(-1)) rather
// than suppressed. TS PlayerOps.ts @dee467c8 dropped the seq==-1 early
// return so -1 now transmits (clearing the component's anim).
func TestIfSetAnimWireMinusOne(t *testing.T) {
	s := newTestServer(t)
	p, cc := newTestPlayer(t)
	p.client.server = s
	p.client.encryptor = io2.New([4]uint32{1, 2, 3, 4})

	received := drainConn(t, cc)
	p.IfSetAnim(7, -1)
	p.client.flushWrite()
	got := <-received

	// OpIfSetAnim has PayloadSize 4 (fixed): opcode(1) + P2(com)(2) + P2(seq)(2).
	if len(got) != 5 {
		t.Fatalf("wire: got %d bytes, want 5", len(got))
	}
	if got[1] != 0 || got[2] != 7 {
		t.Errorf("com: got %d, want 7", (int(got[1])<<8)|int(got[2]))
	}
	// seq=-1 → uint16(0xFFFF) → bytes 0xFF 0xFF.
	if got[3] != 0xFF || got[4] != 0xFF {
		t.Errorf("seq bytes: got %#x %#x, want 0xff 0xff (encoding of -1)", got[3], got[4])
	}
}

func TestPauseButtonResumesAfterClick(t *testing.T) {
	s := newTestServer(t)
	s.scriptProvider = script.NewProvider()
	s.configsView = serverConfigsView{s: s}
	s.invLookup = invLookupView{s: s}
	s.npcLookup = serverNpcLookup{s: s}
	p, cc := newTestPlayer(t)
	p.client.server = s
	p.client.encryptor = io2.New([4]uint32{1, 2, 3, 4})
	p.resumeButtons = []int{7}

	// Script: push "before", mes, p_pausebutton, push "after", mes, return
	sf := &script.ScriptFile{
		Name: "[pausebutton,test]",
		Opcodes: []script.Opcode{
			script.OpPushConstantString,
			script.OpMes,
			script.OpPPauseButton,
			script.OpPushConstantString,
			script.OpMes,
			script.OpReturn,
		},
		IntOperands:      []int32{0, 0, 0, 0, 0, 0},
		StringOperands:   []string{"before", "", "", "after", "", ""},
		InstructionCount: 6,
	}

	received := drainConn(t, cc)
	s.runScript(sf, p, nil, script.TriggerProc, true, nil, nil)
	p.client.flushWrite()
	first := <-received

	if p.activeScript == nil {
		t.Fatal("expected activeScript to be set after p_pausebutton")
	}
	if p.activeScript.Execution != script.PauseButton {
		t.Errorf("Execution: got %v, want PauseButton", p.activeScript.Execution)
	}

	// Simulate RESUME_PAUSEBUTTON with com=7.
	received2 := drainConn(t, cc)
	buf := packet.NewPacket([]byte{0, 7})
	if _, err := s.handleResumePauseButton(p, buf); err != nil {
		t.Fatalf("resume: %v", err)
	}
	p.client.flushWrite()
	second := <-received2

	// first payload bytes 2..7 = "before" then 0x0a (newline)
	if string(first[2:8]) != "before" {
		t.Errorf("first payload: got %q", first[2:])
	}
	if string(second[2:7]) != "after" {
		t.Errorf("second payload: got %q", second[2:])
	}
	if p.activeScript != nil {
		t.Errorf("activeScript after resume-and-finish: got %v, want nil", p.activeScript)
	}
}

// TestResumePauseButtonResumesEvenWithEmptyResumeButtons pins TS fidelity
// per ResumePauseButtonHandler.ts:7-14 — RESUME_PAUSEBUTTON resumes any
// PauseButton-suspended script regardless of payload value AND regardless
// of the resumeButtons array contents. This unblocks chatnpc dialogs,
// which never call if_setresumebuttons (chat.rs2:303-311).
func TestResumePauseButtonResumesEvenWithEmptyResumeButtons(t *testing.T) {
	s := newTestServer(t)
	s.scriptProvider = script.NewProvider()
	s.configsView = serverConfigsView{s: s}
	s.invLookup = invLookupView{s: s}
	s.npcLookup = serverNpcLookup{s: s}
	p, cc := newTestPlayer(t)
	p.client.server = s
	p.client.encryptor = io2.New([4]uint32{1, 2, 3, 4})
	// resumeButtons LEFT AT ZERO VALUE (all zeros); payload com value
	// (9999) is ALSO not in resumeButtons. Both must be ignored under
	// TS fidelity.

	sf := &script.ScriptFile{
		Name: "[pausebutton,empty_resumebuttons]",
		Opcodes: []script.Opcode{
			script.OpPushConstantString,
			script.OpMes,
			script.OpPPauseButton,
			script.OpPushConstantString,
			script.OpMes,
			script.OpReturn,
		},
		IntOperands:      []int32{0, 0, 0, 0, 0, 0},
		StringOperands:   []string{"before", "", "", "after", "", ""},
		InstructionCount: 6,
	}

	received := drainConn(t, cc)
	s.runScript(sf, p, nil, script.TriggerProc, true, nil, nil)
	p.client.flushWrite()
	<-received

	if p.activeScript == nil || p.activeScript.Execution != script.PauseButton {
		t.Fatalf("setup: expected PauseButton state, got activeScript=%v", p.activeScript)
	}

	// Send RESUME_PAUSEBUTTON with com=9999 (NOT in p.resumeButtons,
	// which is the zero-value [5]int{0,0,0,0,0}). TS-fidelity handler
	// ignores the payload and resumes anyway.
	received2 := drainConn(t, cc)
	buf := packet.NewPacket([]byte{0x27, 0x0F}) // 9999 = 0x270F
	if _, err := s.handleResumePauseButton(p, buf); err != nil {
		t.Fatalf("resume: %v", err)
	}
	p.client.flushWrite()
	second := <-received2

	if string(second[2:7]) != "after" {
		t.Errorf("post-resume payload: got %q, want \"after\"", second[2:])
	}
	if p.activeScript != nil {
		t.Errorf("activeScript after resume-and-finish: got %v, want nil", p.activeScript)
	}
}

// TestStrongQueueWaitsForCanAccessWhileDelayed pins the TS-correct contract
// (M4+M5): a STRONG-tagged queue entry does NOT fire while the player is
// delayed/busy — TS Player.processQueue (Player.ts:883-884) gates EVERY entry
// on canAccess() with no per-type exception. STRONG's only privilege is the
// modal-close pre-pass (processQueues L854-865); the entry still waits for the
// busy state to clear, then fires.
//
// (This previously asserted STRONG fires while delayed — a goscape-only STRONG
// exception with no TS basis; corrected per fix-tracker M5.)
func TestStrongQueueWaitsForCanAccessWhileDelayed(t *testing.T) {
	s := newTestServer(t)
	s.scriptProvider = script.NewProvider()
	s.scriptProvider.RegisterAt(0xBEEF, buildGreetScript(0xBEEF, "s"))
	s.configsView = serverConfigsView{s: s}
	s.invLookup = invLookupView{s: s}
	s.npcLookup = serverNpcLookup{s: s}

	p, cc := newTestPlayer(t)
	p.client.server = s
	p.client.encryptor = io2.New([4]uint32{1, 2, 3, 4})
	p.slot = 1
	s.players.set(1, p)

	// Force the player into a busy (delayed) state.
	p.delayed = true
	p.delayedUntil = s.currentTick + 99

	received := drainConn(t, cc)

	// Enqueue a STRONG script with delay=0 — must NOT fire while delayed.
	p.EnqueueScriptArgs(0xBEEF, 0, nil, nil, script.QueueStrong)
	s.processActiveScripts()
	p.client.flushWrite()

	select {
	case got := <-received:
		t.Fatalf("STRONG fired while delayed: got %d bytes, want none (canAccess gate)", len(got))
	default:
	}
	if len(p.queue) != 1 {
		t.Fatalf("STRONG entry consumed while delayed: queue len %d, want 1 (still pending)", len(p.queue))
	}

	// Clear the delay; the still-pending STRONG entry now fires.
	p.delayed = false
	s.processActiveScripts()
	p.client.flushWrite()
	got := <-received
	if len(got) != 4 {
		t.Fatalf("STRONG fire after delay cleared: got %d bytes, want 4", len(got))
	}
}

// TestSetTimerFiresAfterInterval verifies a timer set with interval 5
// does not fire in ticks 0..4 and fires on tick 5.
func TestSetTimerFiresAfterInterval(t *testing.T) {
	s := newTestServer(t)
	s.scriptProvider = script.NewProvider()
	s.scriptProvider.RegisterAt(0xA1, buildGreetScript(0xA1, "t"))
	s.configsView = serverConfigsView{s: s}
	s.invLookup = invLookupView{s: s}
	s.npcLookup = serverNpcLookup{s: s}

	p, cc := newTestPlayer(t)
	p.client.server = s
	p.client.encryptor = io2.New([4]uint32{1, 2, 3, 4})
	p.slot = 1
	s.players.set(1, p)

	// Register a timer at interval=5, starting at current tick 0.
	p.SetTimer(0xA1, 5, nil, nil, script.TimerNormal)

	received := drainConn(t, cc)

	// Tick 0..4: no fire.
	for range 5 {
		s.processPlayerTimers()
		s.currentTick++
	}
	// Now currentTick = 5, timer fires.
	s.processPlayerTimers()
	p.client.flushWrite()
	got := <-received
	if len(got) != 4 {
		t.Fatalf("fire at interval: got %d bytes, want 4", len(got))
	}
	if string(got[2:3]) != "t" {
		t.Errorf("payload: got %q, want 't'", got[2:])
	}
}

// TestProcessPlayerTimers_NormalFiresBeforeSoftWithinTick pins the
// player-script-3 closure: NORMAL timers fire across the whole player
// loop BEFORE any SOFT timer fires, matching TS World.ts:718-723's
// processNormalTimers-then-processSoftTimers split. Pre-fix the
// implementation iterated each player's timers in one id-sorted pass
// with NORMAL and SOFT interleaved by id, so a SOFT timer at id=10
// would fire before a NORMAL timer at id=20 on the same player.
//
// RED→GREEN proof: the SOFT timer is registered at the LOWER id (10)
// and the NORMAL timer at the HIGHER id (20). Under the pre-fix
// single-pass id-sorted ordering the fireLog would be [10, 20]; the
// NORMAL-then-SOFT split inverts that to [20, 10].
func TestProcessPlayerTimers_NormalFiresBeforeSoftWithinTick(t *testing.T) {
	s := newTestServer(t)
	s.scriptProvider = script.NewProvider()
	s.scriptProvider.RegisterAt(10, buildGreetScript(10, "s"))
	s.scriptProvider.RegisterAt(20, buildGreetScript(20, "n"))
	s.configsView = serverConfigsView{s: s}
	s.invLookup = invLookupView{s: s}
	s.npcLookup = serverNpcLookup{s: s}

	p, _ := newTestPlayer(t)
	p.client.server = s
	p.client.encryptor = io2.New([4]uint32{1, 2, 3, 4})
	p.slot = 1
	s.players.set(1, p)

	p.SetTimer(10, 1, nil, nil, script.TimerSoft)
	p.SetTimer(20, 1, nil, nil, script.TimerNormal)

	var fireLog []uint32
	s.runScriptFn = func(sf *script.ScriptFile, self script.ActivePlayer, target any, trigger script.ServerTriggerType, protect bool, intArgs []int, stringArgs []string) {
		fireLog = append(fireLog, sf.LookupKey)
	}

	s.currentTick = 1
	s.processPlayerTimers()

	if len(fireLog) != 2 {
		t.Fatalf("fire count: got %d, want 2 (fireLog=%v)", len(fireLog), fireLog)
	}
	if fireLog[0] != 20 || fireLog[1] != 10 {
		t.Errorf("fire order: got [%d, %d], want [20, 10] — NORMAL must fire before SOFT regardless of id-sort",
			fireLog[0], fireLog[1])
	}
}

// TestProcessPlayers_EachPlayerFinishesTheirTurnBeforeTheNext pins the shape
// of TS World.processPlayers (World.ts:687-736 @1d25566c): ONE loop over the
// players, each doing their whole turn —
//
//	for (const player of this.playerLoop.all()) {
//	    ...
//	    if (!player.loggingOut) {
//	        player.processTimers(PlayerTimerType.NORMAL);
//	        player.processTimers(PlayerTimerType.SOFT);
//	    }
//	    ...
//	}
//
// so a SOFT timer on the first player fires BEFORE a NORMAL timer on the
// second. This test used to assert the opposite ("NORMAL across all players
// before SOFT on any"), citing two whole-list passes in World.ts that do not
// exist; goscape's phase-major tick was built on that reading.
func TestProcessPlayers_EachPlayerFinishesTheirTurnBeforeTheNext(t *testing.T) {
	s := newTestServer(t)
	s.scriptProvider = script.NewProvider()
	s.scriptProvider.RegisterAt(30, buildGreetScript(30, "as"))
	s.scriptProvider.RegisterAt(40, buildGreetScript(40, "bn"))
	s.configsView = serverConfigsView{s: s}
	s.invLookup = invLookupView{s: s}
	s.npcLookup = serverNpcLookup{s: s}

	pa, _ := newTestPlayer(t)
	pa.client.server = s
	pa.client.encryptor = io2.New([4]uint32{1, 2, 3, 4})
	pb, _ := newTestPlayer(t)
	pb.client.server = s
	pb.client.encryptor = io2.New([4]uint32{5, 6, 7, 8})
	pa.slot = 1
	s.players.set(1, pa)
	pb.slot = 2
	s.players.set(2, pb)

	pa.SetTimer(30, 1, nil, nil, script.TimerSoft)
	pb.SetTimer(40, 1, nil, nil, script.TimerNormal)

	type fireEntry struct {
		id   uint32
		self script.ActivePlayer
	}
	var fireLog []fireEntry
	s.runScriptFn = func(sf *script.ScriptFile, self script.ActivePlayer, target any, trigger script.ServerTriggerType, protect bool, intArgs []int, stringArgs []string) {
		fireLog = append(fireLog, fireEntry{id: sf.LookupKey, self: self})
	}

	s.currentTick = 1
	s.processPlayers()

	if len(fireLog) != 2 {
		t.Fatalf("fire count: got %d, want 2 (fireLog=%v)", len(fireLog), fireLog)
	}
	// pa precedes pb in the player loop, so pa's SOFT (id=30) fires before
	// pb's NORMAL (id=40).
	if fireLog[0].id != 30 || fireLog[1].id != 40 {
		t.Errorf("cross-player fire order: got [%d, %d], want [30, 40] — pa's whole turn precedes pb's",
			fireLog[0].id, fireLog[1].id)
	}
}

// TestSoftTimerFiresWhileDelayed verifies SOFT-typed timers fire
// regardless of p.delayed.
func TestSoftTimerFiresWhileDelayed(t *testing.T) {
	s := newTestServer(t)
	s.scriptProvider = script.NewProvider()
	s.scriptProvider.RegisterAt(0xB2, buildGreetScript(0xB2, "s"))
	s.configsView = serverConfigsView{s: s}
	s.invLookup = invLookupView{s: s}
	s.npcLookup = serverNpcLookup{s: s}

	p, cc := newTestPlayer(t)
	p.client.server = s
	p.client.encryptor = io2.New([4]uint32{1, 2, 3, 4})
	p.slot = 1
	s.players.set(1, p)
	p.delayed = true
	p.delayedUntil = s.currentTick + 99

	p.SetTimer(0xB2, 1, nil, nil, script.TimerSoft)

	received := drainConn(t, cc)
	s.currentTick = 1
	s.processPlayerTimers()
	p.client.flushWrite()
	got := <-received
	if len(got) != 4 {
		t.Errorf("Soft timer while delayed: got %d bytes, want 4 (fire)", len(got))
	}
}

// TestNormalTimerBlockedByModalThenFires pins M6: a NORMAL timer that is due
// does NOT fire while the player has a modal open (canAccess() false), then
// fires once the modal closes. Mirrors TS Player.processTimers (Player.ts:933):
// NORMAL timers require canAccess(), which is false when busy (modal open).
// Previously goscape gated NORMAL timers on p.delayed only, so they fired
// through an open modal.
func TestNormalTimerBlockedByModalThenFires(t *testing.T) {
	s := newTestServer(t)
	s.scriptProvider = script.NewProvider()
	s.scriptProvider.RegisterAt(0xD4, buildGreetScript(0xD4, "n"))
	s.configsView = serverConfigsView{s: s}
	s.invLookup = invLookupView{s: s}
	s.npcLookup = serverNpcLookup{s: s}

	p, cc := newTestPlayer(t)
	p.client.server = s
	p.client.encryptor = io2.New([4]uint32{1, 2, 3, 4})
	p.slot = 1
	s.players.set(1, p)

	p.SetTimer(0xD4, 1, nil, nil, script.TimerNormal)
	p.modalState = modalStateMain // not delayed, but a modal is open → !canAccess

	received := drainConn(t, cc)
	s.currentTick = 1
	s.processPlayerTimers()
	p.client.flushWrite()

	select {
	case got := <-received:
		t.Fatalf("NORMAL timer fired through open modal: got %d bytes, want none", len(got))
	default:
	}

	// Close the modal; the still-due timer (clock not reset while gated) fires.
	p.modalState = modalStateNone
	s.processPlayerTimers()
	p.client.flushWrite()
	got := <-received
	if len(got) != 4 {
		t.Fatalf("NORMAL timer after modal close: got %d bytes, want 4 (fire)", len(got))
	}
}

// TestClearTimerStopsFiring verifies clearing a timer removes it from
// the registration map so it does not fire.
func TestClearTimerStopsFiring(t *testing.T) {
	s := newTestServer(t)
	s.scriptProvider = script.NewProvider()
	s.scriptProvider.RegisterAt(0xC3, buildGreetScript(0xC3, "x"))
	s.configsView = serverConfigsView{s: s}
	s.invLookup = invLookupView{s: s}
	s.npcLookup = serverNpcLookup{s: s}

	p, cc := newTestPlayer(t)
	p.client.server = s
	p.client.encryptor = io2.New([4]uint32{1, 2, 3, 4})
	p.slot = 1
	s.players.set(1, p)

	p.SetTimer(0xC3, 1, nil, nil, script.TimerNormal)
	p.ClearTimer(0xC3)

	received := drainConn(t, cc)
	for range 10 {
		s.currentTick++
		s.processPlayerTimers()
	}
	p.client.flushWrite()

	select {
	case got := <-received:
		if len(got) > 0 {
			t.Errorf("cleared timer fired: got %d bytes, want 0", len(got))
		}
	case <-time.After(50 * time.Millisecond):
		// expected
	}
}

// TestNpcNameViaScript drives the full NPC_NAME -> MES pipeline against a
// real *Npc. Builds an NpcType at id 7 named "Hans", binds it as the
// active NPC on a ScriptState, runs NPC_NAME + MES + RETURN, and asserts
// "Hans\n" reaches the client wire.
func TestNpcNameViaScript(t *testing.T) {
	s := newTestServer(t)
	s.scriptProvider = script.NewProvider()
	s.configsView = serverConfigsView{s: s}
	s.invLookup = invLookupView{s: s}
	s.npcLookup = serverNpcLookup{s: s}

	// Seed an NpcType at id 7 named "Hans".
	s.npcTypes = &objtype.NPCTypeConfigs{
		Configs: make([]*objtype.NpcType, 8),
	}
	s.npcTypes.Configs[7] = &objtype.NpcType{
		ID: 7, DebugName: "hans",
		Name: "Hans",
	}

	p, cc := newTestPlayer(t)
	p.client.server = s
	p.client.encryptor = io2.New([4]uint32{1, 2, 3, 4})

	// Build an Npc instance of type 7.
	npc := NewNpc(0 /* nid */, 7 /* typeId */, 3222, 3222, 0, s.npcTypes.Configs[7])

	// Script: npc_name -> mes -> return.
	sf := &script.ScriptFile{
		Name: "[npcname,test]",
		Opcodes: []script.Opcode{
			script.OpNpcName,
			script.OpMes,
			script.OpReturn,
		},
		IntOperands:      []int32{0, 0, 0},
		StringOperands:   []string{"", "", ""},
		InstructionCount: 3,
	}

	received := drainConn(t, cc)

	// Inline runScript steps so we can set ActiveNpc.
	state := script.Init(sf, p, false, nil, nil)
	state.Provider = s.scriptProvider
	state.World = s.worldVars
	state.Configs = s.configsView
	state.Inv = s.invLookup
	state.Npcs = s.npcLookup
	state.LineValidator = s.scriptLineValidator()
	state.ActiveNpc = npc
	if err := script.Execute(state); err != nil {
		t.Fatalf("Execute: %v", err)
	}
	p.client.flushWrite()
	got := <-received

	// Wire = opcode(1) + len(1) + PJStrLF("Hans") = 7 bytes.
	if len(got) != 7 {
		t.Fatalf("wire: got %d bytes, want 7", len(got))
	}
	if string(got[2:6]) != "Hans" || got[6] != 0x0a {
		t.Errorf("payload: got %q, want 'Hans\\n'", got[2:])
	}
}

// TestNormalQueueWaitsForIdle verifies NORMAL-tagged queue entries do
// NOT fire while the player is delayed — they wait for idle.
func TestNormalQueueWaitsForIdle(t *testing.T) {
	s := newTestServer(t)
	s.scriptProvider = script.NewProvider()
	s.scriptProvider.RegisterAt(0xBEE2, buildGreetScript(0xBEE2, "n"))
	s.configsView = serverConfigsView{s: s}
	s.invLookup = invLookupView{s: s}
	s.npcLookup = serverNpcLookup{s: s}

	p, cc := newTestPlayer(t)
	p.client.server = s
	p.client.encryptor = io2.New([4]uint32{1, 2, 3, 4})
	p.slot = 1
	s.players.set(1, p)

	p.delayed = true
	p.delayedUntil = s.currentTick + 99

	received := drainConn(t, cc)
	p.EnqueueScriptArgs(0xBEE2, 0, nil, nil, script.QueueNormal)
	s.processActiveScripts()
	p.client.flushWrite()

	// Expect nothing fired — read with timeout.
	select {
	case got := <-received:
		if len(got) > 0 {
			t.Errorf("NORMAL: got %d bytes fired while delayed; want 0", len(got))
		}
	case <-time.After(50 * time.Millisecond):
		// expected: nothing fired
	}
}

func TestOpNpc1FiresScriptAndEmitsSay(t *testing.T) {
	s := newTestServer(t)
	s.scriptProvider = script.NewProvider()

	// Register [opnpc1, type=7] = push "cluck cluck" + NPC_SAY + RETURN.
	key := script.LookupKeyForType(script.TriggerOpNpc1, 7)
	s.scriptProvider.Register(&script.ScriptFile{
		Name:             "[opnpc1,chicken]",
		LookupKey:        key,
		Opcodes:          []script.Opcode{script.OpPushConstantString, script.OpNpcSay, script.OpReturn},
		IntOperands:      []int32{0, 0, 0},
		StringOperands:   []string{"cluck cluck", "", ""},
		InstructionCount: 3,
	})

	p, _ := newTestPlayer(t)
	p.client.server = s

	// Place an NPC of type 7 adjacent to the player so reach is immediate.
	npcType := &objtype.NpcType{
		ID: 7, DebugName: "chicken",
		Op: []string{"Talk-to", "", "", "", ""},
	}
	npc := NewNpc(0, 7, p.x+1, p.z, p.level, npcType)
	// s.npcs is a fixed-size array; slot 0 is always valid.
	s.npcs[0] = npc

	// Wire rsbuf so HasNpc(p.slot, nid=0) returns true.
	p.slot = 1
	s.players.set(1, p)
	rsbufSeesNpc(t, s, 1, 0)

	// Build the OPNPC1 payload (p2(slot=0)) and fire it through the handler.
	payload := []byte{0x00, 0x00}
	if _, err := handleOpNpc1(p, payload); err != nil {
		t.Fatalf("handleOpNpc1: %v", err)
	}
	if p.target != npc {
		t.Fatalf("post-click: target=%v, want npc", p.target)
	}

	// Drive one processInteraction tick — player is already adjacent, so
	// reach succeeds immediately and tryFireOpTrigger runs.
	p.processInteraction()

	if string(npc.sayText) != "cluck cluck" {
		t.Errorf("sayText: got %q, want 'cluck cluck'", npc.sayText)
	}
	if npc.masks&rsbuf.NpcMaskSay == 0 {
		t.Error("NpcMaskSay bit: not set on npc.masks")
	}
	if p.target != nil {
		t.Error("target: expected cleared after script Finished")
	}
	// NAI-44 T6 cascade: interactionFired is cleared by the post-fire auto-clear
	// (TS L1261-1263: interacted && !apRangeCalled → ClearInteraction). Dispatch
	// is proven by sayText + NpcMaskSay above; the interactionFired flag check
	// is dropped as it's a transient in-tick signal cleared by auto-clear.
}

func TestOpNpc1FiresScriptAndEmitsAnimPlusSay(t *testing.T) {
	s := newTestServer(t)
	s.scriptProvider = script.NewProvider()
	s.seqTypes = buildSeqTypes(50) // NPC_ANIM opcode calls n.Animate(42, 3); needs seqTypes.Count() > 42

	// [opnpc1, type=7]: push seq=42 + push delay=3 + NPC_ANIM +
	//                   push "cluck" + NPC_SAY + RETURN.
	key := script.LookupKeyForType(script.TriggerOpNpc1, 7)
	s.scriptProvider.Register(&script.ScriptFile{
		Name:      "[opnpc1,chicken]",
		LookupKey: key,
		Opcodes: []script.Opcode{
			script.OpPushConstantInt,    // seq
			script.OpPushConstantInt,    // delay
			script.OpNpcAnim,            // consume (seq, delay)
			script.OpPushConstantString, // "cluck"
			script.OpNpcSay,             // consume string
			script.OpReturn,
		},
		IntOperands:      []int32{42, 3, 0, 0, 0, 0},
		StringOperands:   []string{"", "", "", "cluck", "", ""},
		InstructionCount: 6,
	})

	p, _ := newTestPlayer(t)
	p.client.server = s

	npcType := &objtype.NpcType{
		ID: 7, DebugName: "chicken",
		Op: []string{"Talk-to", "", "", "", ""},
	}
	npc := NewNpc(0, 7, p.x+1, p.z, p.level, npcType)
	npc.server = s // wire server so Animate gate can reach s.seqTypes
	s.npcs[0] = npc

	// Wire rsbuf so HasNpc(p.slot, nid=0) returns true.
	p.slot = 1
	s.players.set(1, p)
	rsbufSeesNpc(t, s, 1, 0)

	// Fire OPNPC1 click.
	payload := []byte{0x00, 0x00}
	if _, err := handleOpNpc1(p, payload); err != nil {
		t.Fatalf("handleOpNpc1: %v", err)
	}

	// Drive one tick — player is already adjacent, reach succeeds,
	// tryFireOpTrigger dispatches the compound script.
	p.processInteraction()

	if npc.animID != 42 {
		t.Errorf("animID: got %d, want 42", npc.animID)
	}
	if npc.animDelay != 3 {
		t.Errorf("animDelay: got %d, want 3", npc.animDelay)
	}
	if string(npc.sayText) != "cluck" {
		t.Errorf("sayText: got %q, want 'cluck'", npc.sayText)
	}
	if npc.masks&rsbuf.NpcMaskAnim == 0 {
		t.Error("NpcMaskAnim bit: not set — compound mask writes may be broken")
	}
	if npc.masks&rsbuf.NpcMaskSay == 0 {
		t.Error("NpcMaskSay bit: not set — compound mask writes may be broken")
	}
	if p.target != nil {
		t.Error("target: expected cleared after script Finished")
	}
	// NAI-44 T6 cascade: interactionFired is cleared by the post-fire auto-clear
	// (TS L1261-1263: interacted && !apRangeCalled → ClearInteraction). Dispatch
	// is proven by animID/animDelay/sayText + NpcMaskAnim/NpcMaskSay above.
}

// --- NAI-37 Task 10: player-path WorldSuspended producer test --------------

// TestResumeOrFinish_WorldSuspended_EnqueuesAndClearsActiveScript pins
// the player-path producer: a player-bound script whose Execute
// returned Execution=WorldSuspended (with the wakeup-tick on the int
// stack) is dispatched by resumeOrFinish to (a) pop the wakeup-tick,
// (b) enqueue to s.worldScriptQueue with that delay, and (c) CLEAR
// the player's active script pointer. Mirrors TS Player.ts:2135-2136
// which does NOT assign script.activePlayer.activeScript in the
// WORLD_SUSPENDED arm.
//
// NAI-155 Stage 3B retires NAI-44-D-WORLDSUSPENDED-HOLD: the NAI-44
// deliberate pointer-retention was incorrect — it made
// protectedScriptActive() return true for the entire world-queue wait
// window, blocking CanAccess and every interaction during a world_delay
// (e.g. firelighting). TS canAccess checks this.protect (boolean), not
// this.activeScript; the two are structurally independent in TS. The
// resume gate at tick.go:281 is doubly guarded (non-nil AND
// Execution==Suspended), so a nil activeScript produces no false-resume.
//
// The test constructs the post-Execute ScriptState directly (skipping
// script.Execute) so it isolates the resumeOrFinish branch under test:
// we want to verify the WorldSuspended dispatch arm, not the bytecode
// path that produces it (which is covered by pkg/script tests).
//
// Note: resumeOrFinish itself calls script.Execute first. To bypass it
// for this isolated test, we use a single-instruction RETURN script —
// Execute runs it as a no-op (Execution stays WorldSuspended only if
// we set it AFTER Execute returns). Instead we build a script whose
// bytecode sets WorldSuspended via the WORLD_DELAY opcode, then drive
// resumeOrFinish through it end-to-end. This matches how the real
// dispatch path works in production.
func TestResumeOrFinish_WorldSuspended_EnqueuesAndClearsActiveScript(t *testing.T) {
	s := newTestServer(t)
	s.scriptProvider = script.NewProvider()
	p, _ := newTestPlayer(t)
	p.client.server = s
	p.client.encryptor = io2.New([4]uint32{1, 2, 3, 4})

	// Script: push 5, world_delay, return.
	// WORLD_DELAY pops the int and sets Execution=WorldSuspended,
	// leaving the popped value... actually per pkg/script/handlers_server.go
	// WORLD_DELAY does NOT pop (the wakeup-tick stays on the stack for
	// the producer to consume). So the producer (resumeOrFinish) is
	// what pops it.
	sf := &script.ScriptFile{
		Name: "[worlddelay,test]",
		Opcodes: []script.Opcode{
			script.OpPushConstantInt,
			script.OpWorldDelay,
			script.OpReturn,
		},
		IntOperands:      []int32{5, 0, 0},
		StringOperands:   []string{"", "", ""},
		InstructionCount: 3,
	}

	// Init + drive through resumeOrFinish (which itself runs Execute).
	state := script.Init(sf, p, true, nil, nil)
	state.Provider = s.scriptProvider
	state.World = s.worldVars
	state.Configs = s.configsView
	state.Inv = s.invLookup
	state.Npcs = s.npcLookup
	state.LineValidator = s.scriptLineValidator()

	// Pre-set activeScript so we can verify it gets cleared. (In
	// production this would be set by StoreActiveScript on a prior
	// suspension; here we wire it directly so the assertion is
	// meaningful.)
	p.activeScript = state

	s.resumeOrFinish(state, p, true)

	if got, want := len(s.worldScriptQueue), 1; got != want {
		t.Fatalf("worldScriptQueue length: got %d, want %d", got, want)
	}
	if got, want := s.worldScriptQueue[0].executionTick, s.currentTick+6; got != want {
		t.Errorf("enqueued for tick %d, want %d (popped 5 from the script stack: 5+1 ticks on)", got, want)
	}
	if got := s.worldScriptQueue[0].script; got != state {
		t.Errorf("enqueued script identity: got %p, want %p", got, state)
	}
	// NAI-155 Stage 3B: post-fix the WorldSuspended arm calls
	// ClearActiveScript() before enqueue. TS Player.ts:2135-2136 does NOT
	// assign script.activePlayer.activeScript in the WORLD_SUSPENDED arm.
	// p.activeScript must be nil after the dispatch.
	if got := p.activeScript; got != nil {
		t.Errorf("player.activeScript: got %p, want nil (WorldSuspended must clear — NAI-155 Fix B)", got)
	}
}

// TestProcessPlayerQueueDeliversAllArgs validates the NAI-26 Bundle 1
// plumbing under realistic queue-fire conditions: a queue request
// carrying IntArgs=[100, 200] is fired through processPlayerQueue and
// the target script runs (proven by the queue draining + the script's
// wire-output landing). The integration test confirms that the
// parallel-slice plumbing reaches runScript.
//
// Spec § Bundle 2 § "Integration test".
func TestProcessPlayerQueueDeliversAllArgs(t *testing.T) {
	s := newTestServer(t)
	s.scriptProvider = script.NewProvider()
	// Register a 2-int-arg script that emits a fixed "ok\n" mes —
	// confirms execution; the args themselves are validated by the
	// pkg/script-level TestQueueOpcode + TestStrongQueue* tests.
	s.scriptProvider.RegisterAt(0xD1D1, buildGreetScript(0xD1D1, "k"))

	p, cc := newTestPlayer(t)
	p.client.server = s
	p.client.encryptor = io2.New([4]uint32{1, 2, 3, 4})
	p.slot = 1
	s.players.set(1, p)

	received := drainConn(t, cc)
	// Enqueue with 2 int args via the new parallel-slice signature.
	if err := p.EnqueueScriptArgs(0xD1D1, 0, []int{100, 200}, nil, script.QueueNormal); err != nil {
		t.Fatalf("EnqueueScriptArgs: %v", err)
	}
	// Verify the queue entry carries both args (Bundle 1 plumbing pin).
	if len(p.queue) != 1 {
		t.Fatalf("queue len after enqueue: got %d, want 1", len(p.queue))
	}
	if !slices.Equal(p.queue[0].IntArgs, []int{100, 200}) {
		t.Errorf("queue[0].IntArgs: got %v, want [100 200]", p.queue[0].IntArgs)
	}
	if p.queue[0].StringArgs != nil {
		t.Errorf("queue[0].StringArgs: got %v, want nil", p.queue[0].StringArgs)
	}

	s.processActiveScripts()
	p.client.flushWrite()
	got := <-received

	// Drain confirms the script fired through the parallel-slice path.
	if len(got) != 4 {
		t.Fatalf("queue fire: got %d bytes, want 4", len(got))
	}
	if len(p.queue) != 0 {
		t.Errorf("queue after fire: len=%d, want 0", len(p.queue))
	}
}

// --- NAI-39 Task 3: buildPlayerScriptState target-dispatch tests ----------
//
// Direct mirror of buildNpcScriptState target-dispatch coverage at
// npc_script_test.go:472-560. Verifies the rails work even though no
// production producer fires through them yet — closes the dual-pin
// (presence-of-rails) per ts_asymmetry_dual_pin.md.

// TestBuildPlayerScriptState_NilTarget — nil target leaves Self2 nil and
// PtrActivePlayer2 unset; only the primary PtrActivePlayer is set.
func TestBuildPlayerScriptState_NilTarget(t *testing.T) {
	s := newTestServer(t)
	p, _ := newTestPlayer(t)
	sf := &script.ScriptFile{Name: "noop"}

	state := s.buildPlayerScriptState(sf, p, nil, script.TriggerProc, false, nil, nil)

	if state.Self2 != nil {
		t.Error("Self2: non-nil, want nil")
	}
	if state.Pointers&script.PtrActivePlayer2 != 0 {
		t.Error("Pointers: PtrActivePlayer2 flag set, want unset")
	}
	if state.Pointers&script.PtrActivePlayer == 0 {
		t.Error("Pointers: PtrActivePlayer flag unset, want set (primary)")
	}
}

// TestBuildPlayerScriptState_PlayerTarget — *Player target lands in
// state.Self2 with PtrActivePlayer2 set; Self (primary) is unchanged.
// Mirrors TS ScriptRunner.init: self=Player, target=Player → _activePlayer2.
func TestBuildPlayerScriptState_PlayerTarget(t *testing.T) {
	s := newTestServer(t)
	p, _ := newTestPlayer(t)
	p2, _ := newTestPlayer(t)
	sf := &script.ScriptFile{Name: "noop"}

	state := s.buildPlayerScriptState(sf, p, p2, script.TriggerProc, false, nil, nil)

	if state.Self == nil {
		t.Error("Self: nil, want primary set")
	}
	if state.Self2 == nil {
		t.Error("Self2: nil, want set (ActivePlayer target)")
	}
	if state.Pointers&script.PtrActivePlayer2 == 0 {
		t.Error("Pointers: PtrActivePlayer2 flag unset, want set")
	}
	if state.Self2 != p2 {
		t.Errorf("Self2: got %v, want %v (target Player)", state.Self2, p2)
	}
}

// TestBuildPlayerScriptState_NpcTarget — *Npc target lands in
// state.ActiveNpc with PtrActiveNpc set.
func TestBuildPlayerScriptState_NpcTarget(t *testing.T) {
	s := newTestServer(t)
	p, _ := newTestPlayer(t)
	npc := newNpcForScriptTest(t)
	sf := &script.ScriptFile{Name: "noop"}

	state := s.buildPlayerScriptState(sf, p, npc, script.TriggerProc, false, nil, nil)

	if state.ActiveNpc == nil {
		t.Error("ActiveNpc: nil, want set")
	}
	if state.Pointers&script.PtrActiveNpc == 0 {
		t.Error("Pointers: PtrActiveNpc flag unset, want set")
	}
}

// TestBuildPlayerScriptState_LocTarget — *Loc target lands in
// state.ActiveLoc with PtrActiveLoc set.
func TestBuildPlayerScriptState_LocTarget(t *testing.T) {
	s := newTestServer(t)
	p, _ := newTestPlayer(t)
	loc := entitypkg.NewLoc(0, 100, 100, 1, 1, entitypkg.LifecycleRespawn, 42, 10, 0)
	sf := &script.ScriptFile{Name: "noop"}

	state := s.buildPlayerScriptState(sf, p, loc, script.TriggerProc, false, nil, nil)

	if state.ActiveLoc == nil {
		t.Error("ActiveLoc: nil, want set")
	}
	if state.Pointers&script.PtrActiveLoc == 0 {
		t.Error("Pointers: PtrActiveLoc flag unset, want set")
	}
}

// TestBuildPlayerScriptState_ObjTarget — *Obj target lands in
// state.ActiveObj with PtrActiveObj set.
func TestBuildPlayerScriptState_ObjTarget(t *testing.T) {
	s := newTestServer(t)
	p, _ := newTestPlayer(t)
	obj := entitypkg.NewObj(0, 100, 100, entitypkg.LifecycleRespawn, 42, 1)
	sf := &script.ScriptFile{Name: "noop"}

	state := s.buildPlayerScriptState(sf, p, obj, script.TriggerProc, false, nil, nil)

	if state.ActiveObj == nil {
		t.Error("ActiveObj: nil, want set")
	}
	if state.Pointers&script.PtrActiveObj == 0 {
		t.Error("Pointers: PtrActiveObj flag unset, want set")
	}
}

// TestOpPlayer1_E2E_HintPlOnClicker — full path: simulate an OPPLAYER1
// client packet → handleOpPlayer1 sets interaction → tryFireOpTrigger
// fires fireOpTriggerPlayer → runScript routes through
// buildPlayerScriptState's case-ActivePlayer arm → script runs with
// Self=clicker, Self2=target → HINT_PL emits to clicker's outbound
// (TS Player.ts:1129 + ScriptRunner.ts:84-87 binding; NAI-70).
//
// 244 contract: HINT_PL pops a uid from the int stack and resolves it
// via World.getPlayerByUid (PlayerOps.ts:967-974). The script fixture
// pushes target.uid as a constant so the lookup resolves to target.
//
// Closes NAI-39-D-ACTIVEPLAYER2-NO-OPPLAYER-PRODUCER by adding
// handler-entry coverage on top of the direct fire-helper pin in
// TestFireOpTriggerPlayer_ScriptFiresAndHintsTarget.
//
// Approach: Option A — drive handleOpPlayer1 with an OPPLAYER1 payload,
// then mark clicker.interacted = true (the gate processInteraction
// would set on adjacency) and call tryFireOpTrigger directly. This keeps
// the test free of the movement/path-finding machinery while still
// exercising the full handler→trigger→script→wire pipeline.
func TestOpPlayer1_E2E_HintPlOnClicker(t *testing.T) {
	s, clicker, target, clickerConn := makeOpPlayerFixture(t)
	rsbufSeesPlayer(t, s, clicker.slot, target.slot)

	// 2e3bcf43: HINT_PL reads the secondary active player's slot (the
	// OPPLAYER trigger binds the clicked target into activePlayer2) —
	// no uid lookup. Keep the target active for fixture realism.
	target.uid = 42
	target.active = true

	// Compute expected first wire byte using a parallel encryptor seeded
	// identically to clicker.client.encryptor (set by makeOpPlayerFixture).
	wantEnc, _ := isaacPair([4]uint32{1, 2, 3, 4})

	s.scriptProvider = script.NewProvider()
	s.scriptProvider.Register(buildOpPlayerHintPlScript(script.TriggerOpPlayer1))

	// Drive the OPPLAYER1 wire packet through the handler.
	if _, err := handleOpPlayer1(clicker, p2Payload(target.slot)); err != nil {
		t.Fatalf("handleOpPlayer1: %v", err)
	}
	if clicker.target != target {
		t.Fatalf("post-handler: clicker.target = %v, want %p (target)", clicker.target, target)
	}
	if clicker.targetOp != 1 {
		t.Fatalf("post-handler: clicker.targetOp = %d, want 1", clicker.targetOp)
	}

	// Simulate processInteraction's adjacency gate (the bit
	// tryFireOpTrigger reads).
	clicker.interacted = true

	received := drainConn(t, clickerConn)
	tryFireOpTrigger(clicker)
	clicker.client.flushWrite()
	got := <-received

	want := []byte{
		byte((int(gameserver.OpHintArrow.Opcode) + int(wantEnc.GetNext())) & 0xff),
		0x0A,                                      // p1: type = 10 (player hint)
		byte(target.slot >> 8), byte(target.slot), // p2: slot (target's)
		0x00, 0x00, // p2: 0
		0x00, // p1: 0
	}
	if !bytes.Equal(got, want) {
		t.Errorf("HINT_ARROW wire bytes: got %#x, want %#x", got, want)
	}
}

// TestResumeOrFinishWorldSuspendedClearsActiveScript pins NAI-155 Fix B:
// when a player-anchored script transitions to WorldSuspended,
// resumeOrFinish calls ClearActiveScript() before enqueue. TS
// Player.ts:2135-2136 does NOT assign script.activePlayer.activeScript
// in the WORLD_SUSPENDED arm, so p.activeScript must be nil after dispatch.
// Retires NAI-44-D-WORLDSUSPENDED-HOLD.
func TestResumeOrFinishWorldSuspendedClearsActiveScript(t *testing.T) {
	s := newTestServer(t)
	s.scriptProvider = script.NewProvider()
	p, _ := newTestPlayer(t)
	p.client.server = s
	p.client.encryptor = io2.New([4]uint32{1, 2, 3, 4})

	sf := &script.ScriptFile{
		Name: "[worlddelay,nai44t1]",
		Opcodes: []script.Opcode{
			script.OpPushConstantInt,
			script.OpWorldDelay,
			script.OpReturn,
		},
		IntOperands:      []int32{5, 0, 0},
		StringOperands:   []string{"", "", ""},
		InstructionCount: 3,
	}

	state := script.Init(sf, p, true, nil, nil)
	state.Provider = s.scriptProvider
	state.World = s.worldVars
	state.Configs = s.configsView
	state.Inv = s.invLookup
	state.Npcs = s.npcLookup
	state.LineValidator = s.scriptLineValidator()

	// Pre-condition: store the state so the assertion is meaningful.
	p.activeScript = state

	s.resumeOrFinish(state, p, true)

	if p.activeScript != nil {
		t.Errorf("activeScript: got %p, want nil (WorldSuspended must clear — NAI-155 Fix B)", p.activeScript)
	}
	if len(s.worldScriptQueue) != 1 {
		t.Errorf("worldScriptQueue length: got %d, want 1 (state should have been enqueued)", len(s.worldScriptQueue))
	}
}

// TestSuspendedThenWorldSuspendedNoDoubleFire — defensive pin for
// processActiveScripts' independent gating discipline.
//
// Post-NAI-155 Fix B, the production path through resumeOrFinish no longer
// leaves p.activeScript non-nil at WorldSuspended: ClearActiveScript() is
// called before enqueue. The WorldSuspended-in-activeScript state tested
// here is therefore not reachable from resumeOrFinish in normal operation.
//
// This test is retained as a defensive pin: if any future bytecode path or
// manual scaffolding places a WorldSuspended state in p.activeScript, the
// processActiveScripts gate (tick.go:281 non-nil AND Execution==Suspended)
// must still prevent a double-fire. A re-fire would reset Execution to
// Running and change it; we pin that Execution stays WorldSuspended and
// p.activeScript remains pointing at the same state.
//
// NAI-44 T2 R5 original rationale: pre-NAI-44 the defensive clear guarded
// against this; post-NAI-155 the production path never produces it, but
// the processActiveScripts gate is still the correct last-line defence.
func TestSuspendedThenWorldSuspendedNoDoubleFire(t *testing.T) {
	s := newTestServer(t)
	s.scriptProvider = script.NewProvider()
	p, _ := newTestPlayer(t)
	p.client.server = s
	p.client.encryptor = io2.New([4]uint32{1, 2, 3, 4})

	// Build a synthetic WorldSuspended state wired to the player.
	state := &script.ScriptState{
		Script:      &script.ScriptFile{Name: "[worlddelay,nai44t2r5]", Opcodes: []script.Opcode{}},
		Execution:   script.WorldSuspended,
		IntStack:    make([]int, script.StackCapacity),
		StringStack: make([]string, script.StackCapacity),
		Self:        p,
	}

	// Simulate: NAI-44 T1's no-clear leaves the player slot pointing at the
	// WorldSuspended state (production path: Suspended→WorldSuspended transition
	// enqueues into world queue but does NOT null activeScript).
	p.activeScript = state

	// Register player so processActiveScripts iterates over it.
	s.playersMu.Lock()
	p.slot = 1
	s.players.set(1, p)
	s.playersMu.Unlock()

	// processActiveScripts must NOT re-fire: gate is Execution == Suspended only.
	s.processActiveScripts()

	if state.Execution != script.WorldSuspended {
		t.Errorf("after processActiveScripts: state.Execution got %v, want WorldSuspended (must not re-fire)", state.Execution)
	}
	if p.activeScript != state {
		t.Errorf("after processActiveScripts: p.activeScript got %p, want %p (slot must remain)", p.activeScript, state)
	}
}

// TestResumeOrFinish_PreservesUnrelatedSuspendedScript pins the
// NAI-54 Suspended-clobber bug fix end-to-end via resumeOrFinish.
// A fresh script Y that Finished must NOT null an unrelated suspended
// activeScript X already stored on the player. Mirrors TS
// Player.ts:2143 `if (script === this.activeScript)` guard.
func TestResumeOrFinish_PreservesUnrelatedSuspendedScript(t *testing.T) {
	s := newTestServer(t)
	s.scriptProvider = script.NewProvider()
	p, _ := newTestPlayer(t)
	p.client.server = s
	p.client.encryptor = io2.New([4]uint32{1, 2, 3, 4})

	// Pre-seed: an unrelated PauseButton-suspended X stored on the player.
	stored := &script.ScriptState{
		Script:    &script.ScriptFile{Name: "stored-paused"},
		Execution: script.PauseButton,
	}
	p.activeScript = stored

	// Y: a fresh script that returns immediately (Finished after Execute).
	sf := &script.ScriptFile{
		Name: "[fresh,test]",
		Opcodes: []script.Opcode{
			script.OpReturn,
		},
		IntOperands:      []int32{0},
		StringOperands:   []string{""},
		InstructionCount: 1,
	}
	state := script.Init(sf, p, false, nil, nil)
	state.Provider = s.scriptProvider
	state.World = s.worldVars
	state.Configs = s.configsView
	state.Inv = s.invLookup
	state.Npcs = s.npcLookup
	state.LineValidator = s.scriptLineValidator()

	s.resumeOrFinish(state, p, false)

	if p.activeScript != stored {
		t.Errorf("activeScript: got %p, want preserved %p (NAI-54 guard: fresh-Y finishing must not null unrelated stored X)",
			p.activeScript, stored)
	}
}

// TestResumeOrFinish_ExecuteError_PreservesUnrelatedSuspendedScript pins
// the NAI-55 error-path match-guard: a fresh script Y that errors during
// script.Execute must NOT null an unrelated stored activeScript X on the
// player. Mirrors TS ScriptRunner.execute setting Execution=ABORTED on
// throw (ScriptRunner.ts:228), then Player.executeScript re-entering the
// (script === this.activeScript) guard (Player.ts:2143).
func TestResumeOrFinish_ExecuteError_PreservesUnrelatedSuspendedScript(t *testing.T) {
	s := newTestServer(t)
	s.scriptProvider = script.NewProvider()
	p, _ := newTestPlayer(t)
	p.client.server = s
	p.client.encryptor = io2.New([4]uint32{1, 2, 3, 4})

	stored := &script.ScriptState{
		Script:    &script.ScriptFile{Name: "stored-paused"},
		Execution: script.PauseButton,
	}
	p.activeScript = stored

	// Y: bad-opcode script. Execute hits the "no handler" arm at
	// runner.go:69-72, which sets Execution=Aborted and returns the error.
	sf := &script.ScriptFile{
		Name:    "[err,test]",
		Opcodes: []script.Opcode{script.Opcode(0xFFFF)},
	}
	state := script.Init(sf, p, false, nil, nil)
	state.Provider = s.scriptProvider
	state.World = s.worldVars
	state.Configs = s.configsView
	state.Inv = s.invLookup
	state.Npcs = s.npcLookup
	state.LineValidator = s.scriptLineValidator()

	s.resumeOrFinish(state, p, false)

	if p.activeScript != stored {
		t.Errorf("activeScript: got %p, want preserved %p (NAI-55 error-path guard: fresh-Y erroring must not null unrelated stored X)",
			p.activeScript, stored)
	}
}

// TestResumeOrFinish_ExecuteError_ClearsMatchingActiveScript pins
// the NAI-55 error-path match arm: when the fresh state IS the player's
// activeScript and Execute errors, activeScript is nulled AND
// CloseModal(false) fires when no MAIN modal is open. Mirrors TS
// Player.ts:2143-2148 reached after ScriptRunner.execute returned ABORTED.
func TestResumeOrFinish_ExecuteError_ClearsMatchingActiveScript(t *testing.T) {
	s := newTestServer(t)
	s.scriptProvider = script.NewProvider()
	p, _ := newTestPlayer(t)
	p.client.server = s
	p.client.encryptor = io2.New([4]uint32{1, 2, 3, 4})

	sf := &script.ScriptFile{
		Name:    "[err,match]",
		Opcodes: []script.Opcode{script.Opcode(0xFFFF)},
	}
	state := script.Init(sf, p, false, nil, nil)
	state.Provider = s.scriptProvider
	state.World = s.worldVars
	state.Configs = s.configsView
	state.Inv = s.invLookup
	state.Npcs = s.npcLookup
	state.LineValidator = s.scriptLineValidator()

	p.activeScript = state // match-arm: state IS the player's activeScript
	p.modalState = modalStateChat
	p.modalChat = 100
	p.refreshModalClose = false

	s.resumeOrFinish(state, p, false)

	if p.activeScript != nil {
		t.Errorf("activeScript: got non-nil, want nil (match-arm must clear on error)")
	}
	if p.modalState != modalStateNone {
		t.Errorf("modalState: got %#x, want %#x (CloseModal(false) must fire on no-MAIN error)",
			p.modalState, modalStateNone)
	}
	if !p.refreshModalClose {
		t.Errorf("refreshModalClose: got false, want true (CloseModal must fire)")
	}
	if p.modalChat != -1 {
		t.Errorf("modalChat: got %d, want -1 (CloseModal must reset slot)", p.modalChat)
	}
}

// TestTimersSuppressedWhileLoggingOut pins L6: a logging-out player fires no
// timers, not even SOFT ones (which otherwise fire while busy). TS
// World.processPlayers wraps both processTimers calls in `if (!loggingOut)`
// (World.ts:717-722).
func TestTimersSuppressedWhileLoggingOut(t *testing.T) {
	s := newTestServer(t)
	s.scriptProvider = script.NewProvider()
	s.scriptProvider.RegisterAt(0xE5, buildGreetScript(0xE5, "x"))
	s.configsView = serverConfigsView{s: s}
	s.invLookup = invLookupView{s: s}
	s.npcLookup = serverNpcLookup{s: s}

	p, cc := newTestPlayer(t)
	p.client.server = s
	p.client.encryptor = io2.New([4]uint32{1, 2, 3, 4})
	p.slot = 1
	s.players.set(1, p)

	p.SetTimer(0xE5, 1, nil, nil, script.TimerSoft) // soft: fires even while busy
	p.loggingOut = true

	received := drainConn(t, cc)
	s.currentTick = 1
	s.processPlayerTimers()
	p.client.flushWrite()

	select {
	case got := <-received:
		t.Fatalf("timer fired while loggingOut: got %d bytes, want none", len(got))
	default:
	}
}

// TestPreventLogoutMessageEmitted pins L7: a player who requests logout inside
// the preventLogoutUntil window has its P_PREVENTLOGOUT message surfaced and
// consumed, and is NOT logged out. Mirrors TS World.processLogouts
// (World.ts:765-767).
func TestPreventLogoutMessageEmitted(t *testing.T) {
	s := newTestServer(t)
	p, cc := newTestPlayer(t)
	p.client.server = s
	p.client.encryptor = io2.New([4]uint32{1, 2, 3, 4})
	p.slot = 1
	s.players.set(1, p)

	s.currentTick = 100
	p.lastResponse = s.currentTick // avoid timeout force-logout
	p.lastConnected = s.currentTick
	p.requestLogout = true
	p.preventLogoutUntil = s.currentTick + 50 // still inside the prevent window
	const msg = "You cannot log out right now."
	p.preventLogoutMessage = msg

	received := drainConn(t, cc)
	s.processLogouts()
	p.client.flushWrite()
	got := <-received

	if !bytes.Contains(got, []byte(msg)) {
		t.Errorf("preventLogoutMessage not emitted on the wire: got % x", got)
	}
	if p.preventLogoutMessage != "" {
		t.Errorf("preventLogoutMessage not consumed: got %q", p.preventLogoutMessage)
	}
	if p.loggingOut {
		t.Error("player must NOT be logging out inside the preventLogoutUntil window")
	}
	if p.requestLogout {
		t.Error("requestLogout must be cleared after processLogouts")
	}
}

// TestDotPDelay_ParksScriptOnTheDelayedPlayer pins TS Player.executeScript
// (Player.ts:2216-2218 @1d25566c) for a `.`-prefixed suspend:
//
//	script.activePlayer.activeScript = script;
//	script.activePlayer.protect = protect;
//
// script.activePlayer is the operand-resolved player of the suspending
// instruction. After the attacker's script runs `.p_delay(n)` on a victim
// (pvp_dragon_spear.rs2, gnomeball_pass.rs2), the VICTIM is delayed, holds the
// continuation and is protected; the attacker holds nothing, is not protected,
// and the continuation runs when the victim's delay ends.
func TestDotPDelay_ParksScriptOnTheDelayedPlayer(t *testing.T) {
	s := newTestServer(t)
	s.scriptProvider = script.NewProvider()
	attacker := newTestPlayerAt(t, s, 1, 3200, 3200, 0)
	victim := newTestPlayerAt(t, s, 2, 3201, 3200, 0)
	s.players.set(1, attacker)
	s.players.set(2, victim)
	attacker.active, victim.active = true, true

	// `.p_delay(1);` then mes — the int operand 1 on P_DELAY is the dot.
	sf := &script.ScriptFile{
		Name: "[opplayer,dot_delay]",
		Opcodes: []script.Opcode{
			script.OpPushConstantInt, script.OpPDelay,
			script.OpPushConstantString, script.OpMes, script.OpReturn,
		},
		IntOperands:      []int32{1, 1, 0, 0, 0},
		StringOperands:   []string{"", "", "after", "", ""},
		InstructionCount: 5,
	}
	state := s.buildPlayerScriptState(sf, attacker, victim, script.TriggerOpPlayer1, true, nil, nil)
	state.Pointers |= script.PtrProtectedActivePlayer2 // as `.p_finduid` would grant
	s.resumeOrFinish(state, attacker, true)

	if state.Execution != script.Suspended {
		t.Fatalf("Execution: got %v, want Suspended", state.Execution)
	}
	if !victim.delayed {
		t.Error("victim.delayed: want true (.p_delay delays the secondary)")
	}
	if victim.activeScript != state {
		t.Error("victim.activeScript: the continuation must be parked on the delayed player")
	}
	if !victim.protect {
		t.Error("victim.protect: want true (script.activePlayer.protect = protect)")
	}
	if attacker.activeScript != nil {
		t.Error("attacker.activeScript: want nil — the attacker did not suspend")
	}
	if attacker.protect {
		t.Error("attacker.protect: want false after the run")
	}
	if attacker.delayed {
		t.Error("attacker.delayed: want false")
	}

	// The victim resumes it once their delay has run out.
	s.currentTick += 3
	s.processActiveScripts()
	if victim.activeScript != nil {
		t.Error("victim.activeScript: want nil after the continuation finished")
	}
}

// TestExecuteScript_DebugProfileCPUWarning pins the debugProfile arm of TS
// ScriptRunner.execute (ScriptRunner.ts:159-169 @1d25566c): a script that
// ran longer than the threshold is reported to its player —
// `Warning [cpu time]: Script: <name>, time: <N>us, opcount: <n>` through
// wrappedMessageGame — and only when the option is on. The option
// (world.node_debug_profile) existed in goscape with no reader.
func TestExecuteScript_DebugProfileCPUWarning(t *testing.T) {
	// Any run time is "too long" for the test.
	old := scriptCPUWarnThreshold
	scriptCPUWarnThreshold = -1
	t.Cleanup(func() { scriptCPUWarnThreshold = old })

	run := func(t *testing.T, profile bool) []string {
		s := newTestServer(t)
		s.cfg.NodeDebugProfile = profile
		p, _ := newTestPlayer(t)
		p.client.server = s
		read := captureMessages(t, p)
		sf := &script.ScriptFile{
			Name:        "[proc,slow]",
			Opcodes:     []script.Opcode{script.OpReturn},
			IntOperands: []int32{0}, StringOperands: []string{""}, InstructionCount: 1,
		}
		s.runScript(sf, p, nil, script.TriggerProc, true, nil, nil)
		return read()
	}

	got := run(t, true)
	if len(got) != 1 || !strings.HasPrefix(got[0], "Warning [cpu time]: Script: [proc,slow], time: ") || !strings.HasSuffix(got[0], "us, opcount: 1") {
		t.Errorf("debug-profile world: got %q, want one cpu-time warning for [proc,slow] with opcount 1", got)
	}
	if got := run(t, false); len(got) != 0 {
		t.Errorf("profile off: got %q, want nothing", got)
	}
}

// Weak queue entries go before a suspended script is resumed, not when it
// finishes and the chat box closes: what the resumed script queues itself has
// to survive that (Player.ts:2209-2214 @fba2f4a3). With a main modal open
// nothing is cleared, nor when the script is not the one the player holds.
func TestResumeOrFinish_ClearsWeakQueueBeforeResuming(t *testing.T) {
	for _, tc := range []struct {
		name    string
		modal   int
		held    bool
		cleared bool
	}{
		{"resumed", 0, true, true},
		{"resumed, chat modal open", modalStateChat, true, true},
		{"resumed, main modal open", modalStateMain, true, false},
		{"a script the player does not hold", 0, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newTestServer(t)
			s.scriptProvider = script.NewProvider()
			p, _ := newTestPlayer(t)
			p.client.server = s
			state := newReturnImmediatelyScript(t)
			state.Self = p
			if tc.held {
				p.activeScript = state
			}
			p.modalState = tc.modal
			stub := &script.ScriptFile{Name: "stub"}
			p.queue = []playerQueueRequest{{Script: stub, Type: script.QueueStrong}, {Script: stub, Type: script.QueueWeak}}

			s.resumeOrFinish(state, p, false)

			weak := slices.ContainsFunc(p.queue, func(r playerQueueRequest) bool { return r.Type == script.QueueWeak })
			if weak == tc.cleared {
				t.Errorf("weak entry still queued = %v, want %v", weak, !tc.cleared)
			}
			if len(p.queue) == 0 || p.queue[0].Type != script.QueueStrong {
				t.Error("the strong entry has gone")
			}
		})
	}
}
