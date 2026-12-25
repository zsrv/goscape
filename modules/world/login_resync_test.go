package world

import (
	"bytes"
	"net"
	"slices"
	"testing"

	"github.com/zsrv/goscape/pkg/gamemap"
	io2 "github.com/zsrv/goscape/pkg/io/isaac"
	gameserver "github.com/zsrv/goscape/pkg/io/protocol/game/server"
	"github.com/zsrv/goscape/pkg/objtype"
	"github.com/zsrv/goscape/pkg/script"
)

// TestSendUpdatePid_EmitsExactByteSequence pins the 244 wire bytes of
// sendUpdatePid: p2(slot) + pbool(members). NAI-182 B1; size updated in
// rev-244 B2 Task 3. TS UpdatePidEncoder.ts (244): p2(uid) pbool(members).
func TestSendUpdatePid_EmitsExactByteSequence(t *testing.T) {
	p, cc := newTestPlayer(t)
	enc, _ := isaacPair([4]uint32{1, 2, 3, 4})
	p.client.encryptor = io2.New([4]uint32{1, 2, 3, 4})

	// members=false → pbool encodes as 0x00; slot=0x1234.
	want := []byte{
		byte((int(gameserver.OpUpdatePid.Opcode) + int(enc.GetNext())) & 0xff),
		0x12, 0x34, // p2(slot)
		0x00, // pbool(members=false)
	}

	received := drainConn(t, cc)
	p.slot = 0x1234
	sendUpdatePid(p, p.slot, false)
	p.client.flushWrite()

	got := <-received
	if !bytes.Equal(got, want) {
		t.Errorf("wire: got %v, want %v", got, want)
	}
}

// TestSendUpdatePid_MembersTrue pins pbool(members=true) encodes as 0x01.
// TS UpdatePidEncoder.ts (244): pbool(message.members).
func TestSendUpdatePid_MembersTrue(t *testing.T) {
	p, cc := newTestPlayer(t)
	enc, _ := isaacPair([4]uint32{1, 2, 3, 4})
	p.client.encryptor = io2.New([4]uint32{1, 2, 3, 4})

	want := []byte{
		byte((int(gameserver.OpUpdatePid.Opcode) + int(enc.GetNext())) & 0xff),
		0x00, 0x01, // p2(slot=1)
		0x01, // pbool(members=true)
	}

	received := drainConn(t, cc)
	p.slot = 1
	sendUpdatePid(p, p.slot, true)
	p.client.flushWrite()

	got := <-received
	if !bytes.Equal(got, want) {
		t.Errorf("wire: got %v, want %v", got, want)
	}
}

// TestSendResetClientVarCache_EmitsOpcodeOnly pins the wire bytes of sendResetClientVarCache. NAI-182 B1.
func TestSendResetClientVarCache_EmitsOpcodeOnly(t *testing.T) {
	p, cc := newTestPlayer(t)
	enc, _ := isaacPair([4]uint32{1, 2, 3, 4})
	p.client.encryptor = io2.New([4]uint32{1, 2, 3, 4})

	want := []byte{
		byte((int(gameserver.OpResetClientVarCache.Opcode) + int(enc.GetNext())) & 0xff),
	}

	received := drainConn(t, cc)
	sendResetClientVarCache(p)
	p.client.flushWrite()

	got := <-received
	if !bytes.Equal(got, want) {
		t.Errorf("wire: got %v, want %v", got, want)
	}
}

// TestSendResetAnims_EmitsOpcodeOnly pins the wire bytes of sendResetAnims. NAI-182 B1.
func TestSendResetAnims_EmitsOpcodeOnly(t *testing.T) {
	p, cc := newTestPlayer(t)
	enc, _ := isaacPair([4]uint32{1, 2, 3, 4})
	p.client.encryptor = io2.New([4]uint32{1, 2, 3, 4})

	want := []byte{
		byte((int(gameserver.OpResetAnims.Opcode) + int(enc.GetNext())) & 0xff),
	}

	received := drainConn(t, cc)
	sendResetAnims(p)
	p.client.flushWrite()

	got := <-received
	if !bytes.Equal(got, want) {
		t.Errorf("wire: got %v, want %v", got, want)
	}
}

// gamePacket is one server packet read back off the wire.
type gamePacket struct {
	name    string
	payload []byte
}

// decodeGameStream splits an ISAAC-encrypted server stream into packets,
// using the protocol table for each opcode's length.
func decodeGameStream(t *testing.T, wire []byte, seed [4]uint32) []gamePacket {
	t.Helper()
	byOpcode := map[byte]gameserver.OpEntry{}
	for _, e := range gameserver.AllOps() {
		byOpcode[e.Op.Opcode] = e
	}
	dec := io2.New(seed)
	var out []gamePacket
	for pos := 0; pos < len(wire); {
		opcode := byte((int(wire[pos]) - int(dec.GetNext())) & 0xff)
		pos++
		e, ok := byOpcode[opcode]
		if !ok {
			t.Fatalf("packet %d: unknown opcode %d (after %v)", len(out), opcode, packetNames(out))
		}
		size := e.Op.PayloadSize
		switch size {
		case -1:
			size = int(wire[pos])
			pos++
		case -2:
			size = int(wire[pos])<<8 | int(wire[pos+1])
			pos += 2
		}
		if pos+size > len(wire) {
			t.Fatalf("packet %d (%s): %d payload bytes run past the end of the stream", len(out), e.Name, size)
		}
		out = append(out, gamePacket{e.Name, wire[pos : pos+size]})
		pos += size
	}
	return out
}

func packetNames(pkts []gamePacket) []string {
	names := make([]string, len(pkts))
	for i, pk := range pkts {
		names[i] = pk.name
	}
	return names
}

// freshLoginStream queues p, runs processLogins and returns the game packets
// that follow the login reply.
func freshLoginStream(t *testing.T, s *Server, p *Player, cc net.Conn) []gamePacket {
	t.Helper()
	seed := [4]uint32{1, 2, 3, 4}
	p.client.server = s
	p.client.encryptor = io2.New(seed)

	s.playersMu.Lock()
	s.newPlayers = append(s.newPlayers, p)
	s.playersMu.Unlock()

	received := drainConn(t, cc)
	s.processLogins()
	p.client.flushWrite()
	return decodeGameStream(t, stripLoginReply(t, <-received), seed)
}

// TestProcessLogins_FreshLogin_EmitsOpcodeOrder pins the whole fresh-login
// burst against TS Player.onLogin (Player.ts:488-534 @1d25566c), with no
// friends server (newTestServer leaves s.friendsClient nil):
//
//	this.buildArea.rebuildNormal();
//	this.write(new ChatFilterSettings(...));
//	this.write(new FriendlistLoaded(2));
//	this.write(new UpdateIgnoreList([]));
//	this.write(new IfClose());
//	this.write(new UpdatePid(this.slot, this.members));
//	this.write(new ResetClientVarCache());
//	...varps...
//	this.write(new ResetAnims());
//
// Before this test was rewritten it pinned goscape's old order: no
// REBUILD_NORMAL here (it was left to processInfo, after everything else the
// tick wrote) and no IF_CLOSE (DEVIATION-NAI-182-D4).
func TestProcessLogins_FreshLogin_EmitsOpcodeOrder(t *testing.T) {
	p, cc := newTestPlayer(t)
	s := newTestServer(t)
	got := freshLoginStream(t, s, p, cc)

	want := []gamePacket{
		// p2 zoneX, p2 zoneZ.
		{"REBUILD_NORMAL", []byte{byte(p.x >> 3 >> 8), byte(p.x >> 3), byte(p.z >> 3 >> 8), byte(p.z >> 3)}},
		{"CHAT_FILTER_SETTINGS", []byte{0, 0, 0}},
		{"FRIENDLIST_LOADED", []byte{2}},
		{"UPDATE_IGNORELIST", []byte{}},
		{"IF_CLOSE", []byte{}},
		// p2 slot, pbool members.
		{"UPDATE_PID", []byte{0, byte(p.slot), 0}},
		{"RESET_CLIENT_VARCACHE", []byte{}},
		{"RESET_ANIMS", []byte{}},
	}
	if !slices.Equal(packetNames(got), packetNames(want)) {
		t.Fatalf("packets:\n got  %v\n want %v", packetNames(got), packetNames(want))
	}
	for i := range want {
		if !bytes.Equal(got[i].payload, want[i].payload) {
			t.Errorf("%s payload: got % x, want % x", want[i].name, got[i].payload, want[i].payload)
		}
	}

	// The origin is the rebuilt area's, and the per-tick rebuildNormal in
	// processInfo has nothing left to do.
	if p.originX != p.x || p.originZ != p.z {
		t.Errorf("origin: got (%d,%d), want the player's position (%d,%d)", p.originX, p.originZ, p.x, p.z)
	}
	if p.buildArea.shouldRebuild() {
		t.Error("shouldRebuild after onLogin: got true; processInfo would send a second REBUILD_NORMAL")
	}
}

// TestProcessLogins_FreshLogin_TeleWithoutJump pins World.ts:924-925:
// `player.tele = true; player.moveClickRequest = false;` — and nothing sets
// jump on a login, so the local player's first teleport block carries
// jump = 0. goscape set jump as well.
func TestProcessLogins_FreshLogin_TeleWithoutJump(t *testing.T) {
	p, cc := newTestPlayer(t)
	p.moveClickRequest = true
	freshLoginStream(t, newTestServer(t), p, cc)

	if !p.tele {
		t.Error("tele: got false, want true")
	}
	if p.jump {
		t.Error("jump: got true, want false")
	}
	if p.moveClickRequest {
		t.Error("moveClickRequest: got true, want false")
	}
}

// A login does not set the APPEARANCE mask: World.ts:940-941 @1d25566c sets
// tele and moveClickRequest and nothing else; the mask belongs to
// buildAppearance (Player.ts:1915-1918), which the [login] script reaches
// through BUILDAPPEARANCE. This world has no scripts, so after the login the
// mask is clear — goscape set it for every login, and sent the player an
// appearance block the reference does not (RUN on both servers, on a pack
// with one damaged script: first PLAYER_INFO `e3664000`).
//
// The appearance itself is still generated on the player's first info pass,
// mask or no mask (World.ts:1004: `player.appearanceBuf ??
// player.generateAppearance()`), and stamped with that tick.
func TestProcessLogins_FreshLogin_NoAppearanceMaskButAnAppearance(t *testing.T) {
	p, cc := newTestPlayer(t)
	s := newTestServer(t)
	freshLoginStream(t, s, p, cc)

	if p.masks&MaskAppearance != 0 {
		t.Errorf("masks after a login with no [login] script: %#x, want APPEARANCE clear", p.masks)
	}
	if p.appearanceBuf != nil {
		t.Fatal("the appearance was generated before the info pass")
	}

	s.objTypes, s.invTypes = &objtype.ObjTypeConfigs{}, &objtype.InvTypeConfigs{}
	s.currentTick = 77
	s.processInfo()
	if len(p.appearanceBuf) == 0 || p.lastAppearance != 77 {
		t.Errorf("after the info pass: %d appearance bytes stamped %d, want an appearance stamped 77", len(p.appearanceBuf), p.lastAppearance)
	}
	if p.masks&MaskAppearance != 0 {
		t.Errorf("generating the appearance set the mask: %#x", p.masks)
	}

	// and it is not generated again while the mask stays clear
	first := &p.appearanceBuf[0]
	s.currentTick = 78
	s.processInfo()
	if &p.appearanceBuf[0] != first || p.lastAppearance != 77 {
		t.Errorf("the appearance was regenerated without the mask (stamp %d)", p.lastAppearance)
	}
}

// The first PLAYER_INFO of a login on a world with no scripts, byte for byte.
// The expected value is Engine-TS's, RUN at 1d25566c: both servers started on
// a script pack with one damaged script (which leaves the reference with no
// scripts at all), scenario `login-new` — the new player, at 3094,3106, is
// sent `e3664000`: its own teleport block, no update block, nobody else.
// goscape sent 61 bytes there, the same bits followed by an appearance block.
func TestProcessLogins_FreshLogin_FirstPlayerInfoOnAScriptlessWorld(t *testing.T) {
	p, cc := newTestPlayer(t)
	s := newTestServer(t)
	s.gamemap = gamemap.New(discardLogger())
	if err := s.gamemap.Init(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	s.cfg.NodeMembers = true // a members world, as the run's: the player stays where the save has it
	p.x, p.z, p.level = 3094, 3106, 0
	freshLoginStream(t, s, p, cc)

	s.objTypes, s.invTypes = &objtype.ObjTypeConfigs{}, &objtype.InvTypeConfigs{}
	s.processInfo()
	got := infoPayload(t, p, "PLAYER_INFO", p.updatePlayers)
	if want := []byte{0xe3, 0x66, 0x40, 0x00}; !bytes.Equal(got, want) {
		t.Errorf("first PLAYER_INFO % x, want % x (Engine-TS)", got, want)
	}
}

// TestProcessLogins_FreshLogin_FriendsEnabled_EmitsConnectingNoIgnoreBootstrap
// pins the friends-server-enabled branch (Player.ts:507-512): FRIENDLIST_LOADED
// status 1 ("connecting to friendserver") and NO UPDATE_IGNORELIST bootstrap —
// the real list arrives later via the UPDATE_IGNORELIST relay.
func TestProcessLogins_FreshLogin_FriendsEnabled_EmitsConnectingNoIgnoreBootstrap(t *testing.T) {
	p, cc := newTestPlayer(t)
	s := newTestServer(t)
	s.friendsClient = newFakeFriendsClient()
	// p.username stays "" so the PlayerLogin RPC + SubscribeUpdates
	// goroutines (gated on username != "") stay quiet; the FRIENDLIST_LOADED
	// branch is gated on s.friendsClient alone (TS Environment.friend.enabled
	// is a static config flag, not a per-player condition).
	got := freshLoginStream(t, s, p, cc)

	want := []string{"REBUILD_NORMAL", "CHAT_FILTER_SETTINGS", "FRIENDLIST_LOADED", "IF_CLOSE", "UPDATE_PID", "RESET_CLIENT_VARCACHE", "RESET_ANIMS"}
	if !slices.Equal(packetNames(got), want) {
		t.Fatalf("packets:\n got  %v\n want %v", packetNames(got), want)
	}
	if !bytes.Equal(got[2].payload, []byte{1}) {
		t.Errorf("FRIENDLIST_LOADED status: got % x, want 01", got[2].payload)
	}
}

// TestProcessLogins_FreshLogin_WithShutdownPending_EmitsRebootTimer pins
// World.ts:929-933:
//
//	player.onLogin();
//	if (this.shutdownTick != -1) {
//	    player.write(new UpdateRebootTimer(this.shutdownTick - this.currentTick));
//	}
//
// The timer follows the whole of onLogin, i.e. it comes after whatever the
// [login] script wrote. goscape sent it before running the script.
func TestProcessLogins_FreshLogin_WithShutdownPending_EmitsRebootTimer(t *testing.T) {
	p, cc := newTestPlayer(t)
	s := newTestServer(t)
	// More than 50 ticks out: inside the last 50 the login is turned away
	// with reply 14 instead (TS World.ts:870-877; see
	// TestProcessLogins_ShutdownSoon_RejectsWith14).
	s.shutdownTick = s.currentTick + 100
	// Stand-in for a [login] script that writes a packet.
	s.runScriptFn = func(_ *script.ScriptFile, _ script.ActivePlayer, _ any, trigger script.ServerTriggerType, _ bool, _ []int, _ []string) {
		if trigger == script.TriggerLogin {
			p.MessageGame("Welcome")
		}
	}
	got := freshLoginStream(t, s, p, cc)

	want := []string{"REBUILD_NORMAL", "CHAT_FILTER_SETTINGS", "FRIENDLIST_LOADED", "UPDATE_IGNORELIST", "IF_CLOSE", "UPDATE_PID", "RESET_CLIENT_VARCACHE", "RESET_ANIMS", "MESSAGE_GAME", "UPDATE_REBOOT_TIMER"}
	if !slices.Equal(packetNames(got), want) {
		t.Fatalf("packets:\n got  %v\n want %v", packetNames(got), want)
	}
	if timer := got[len(got)-1].payload; !bytes.Equal(timer, []byte{0x00, 0x64}) {
		t.Errorf("UPDATE_REBOOT_TIMER payload: got % x, want 00 64 (100 ticks)", timer)
	}
}

// TestProcessLogins_ActiveOnlyAfterOnLogin pins the last statement of TS
// Player.onLogin, `this.isActive = true`: while the [login] script runs the
// player is in the world (slot, uid, zone) but not active, so not valid —
// the zone's "safe" player list leaves it out — and World.getPlayerByUid
// and getPlayerByUsername, which do not look at the flag, find it all the
// same. Once processLogins is done with the player it is active.
func TestProcessLogins_ActiveOnlyAfterOnLogin(t *testing.T) {
	p, cc := newTestPlayer(t)
	s := newTestServer(t)
	p.username = "tester"
	p.x, p.z = 3222, 3222
	p.active = false // as newPlayer leaves it; newTestPlayer sets it

	ran := false
	s.runScriptFn = func(_ *script.ScriptFile, _ script.ActivePlayer, _ any, trigger script.ServerTriggerType, _ bool, _ []int, _ []string) {
		if trigger != script.TriggerLogin {
			return
		}
		ran = true
		if !s.registered(p) {
			t.Error("in the [login] script: the player has no slot yet")
		}
		if p.active || p.IsValid() {
			t.Errorf("in the [login] script: active %v, IsValid %v; want neither", p.active, p.IsValid())
		}
		inSafe := false
		for other := range s.zoneMap.Get(p.level, p.x, p.z).PlayersSafe(false) {
			inSafe = inSafe || other == p
		}
		if p.zoneListElement == nil || inSafe {
			t.Errorf("in the [login] script: in the zone %v, in its safe list %v; want true, false", p.zoneListElement != nil, inSafe)
		}
		if got := s.LookupPlayerByUID(p.uid); got != p {
			t.Errorf("in the [login] script: LookupPlayerByUID found %v, want the player", got)
		}
		if got := s.LookupPlayerByUsername("tester"); got != p {
			t.Errorf("in the [login] script: LookupPlayerByUsername found %v, want the player", got)
		}
	}
	freshLoginStream(t, s, p, cc)

	if !ran {
		t.Fatal("the [login] script did not run")
	}
	if !p.active || !p.IsValid() {
		t.Errorf("after the login: active %v, IsValid %v; want both", p.active, p.IsValid())
	}
}

// TestProcessLogins_FreshLogin_NoShutdown_NoRebootTimer asserts that no
// UPDATE_REBOOT_TIMER appears in the stream when shutdownTick == -1.
func TestProcessLogins_FreshLogin_NoShutdown_NoRebootTimer(t *testing.T) {
	p, cc := newTestPlayer(t)
	s := newTestServer(t)
	// shutdownTick defaults to -1 in newTestServer; leave it unchanged.
	got := freshLoginStream(t, s, p, cc)

	if slices.Contains(packetNames(got), "UPDATE_REBOOT_TIMER") {
		t.Errorf("UPDATE_REBOOT_TIMER sent with no shutdown pending: %v", packetNames(got))
	}
}

// TestProcessLogins_FreshLogin_ClientReportsReconnecting: a client that
// logs in with the reconnect opcode but has no player of its own left in the
// world (its session timed out, or the world restarted) goes through the
// normal login — TS's `if (player.reconnecting)` block (World.ts:825-853)
// only takes over an existing session, and with none control falls through
// to `player.onLogin()` (L929). It gets the fresh-login burst, exactly as
// above. goscape ran onReconnect for it: no CHAT_FILTER_SETTINGS, no
// FRIENDLIST_LOADED, no UPDATE_PID, and stats and tabs the client had not
// asked for.
func TestProcessLogins_FreshLogin_ClientReportsReconnecting(t *testing.T) {
	p, cc := newTestPlayer(t)
	p.reconnecting = true
	s := newTestServer(t)
	got := freshLoginStream(t, s, p, cc)

	want := []string{"REBUILD_NORMAL", "CHAT_FILTER_SETTINGS", "FRIENDLIST_LOADED", "UPDATE_IGNORELIST", "IF_CLOSE", "UPDATE_PID", "RESET_CLIENT_VARCACHE", "RESET_ANIMS"}
	if !slices.Equal(packetNames(got), want) {
		t.Fatalf("packets:\n got  %v\n want %v", packetNames(got), want)
	}
	if p.buildArea.shouldRebuild() {
		t.Error("shouldRebuild after onLogin: got true; processInfo would send a second REBUILD_NORMAL")
	}
}

// TestProcessLogins_FreshLogin_ChatFilterSettings pins that
// CHAT_FILTER_SETTINGS carries the player's publicChat/privateChat/tradeDuel
// triple, and 00 00 00 by default.
func TestProcessLogins_FreshLogin_ChatFilterSettings(t *testing.T) {
	t.Run("defaults", func(t *testing.T) {
		p, cc := newTestPlayer(t)
		got := freshLoginStream(t, newTestServer(t), p, cc)
		if got[1].name != "CHAT_FILTER_SETTINGS" || !bytes.Equal(got[1].payload, []byte{0, 0, 0}) {
			t.Errorf("second packet: got %s % x, want CHAT_FILTER_SETTINGS 00 00 00", got[1].name, got[1].payload)
		}
	})
	t.Run("set on the player", func(t *testing.T) {
		p, cc := newTestPlayer(t)
		// publicChat/privateChat/tradeDuel are not touched by the empty-save
		// bootstrap; setting them here is safe.
		p.publicChat = 1
		p.privateChat = 2
		p.tradeDuel = 0
		got := freshLoginStream(t, newTestServer(t), p, cc)
		if got[1].name != "CHAT_FILTER_SETTINGS" || !bytes.Equal(got[1].payload, []byte{1, 2, 0}) {
			t.Errorf("second packet: got %s % x, want CHAT_FILTER_SETTINGS 01 02 00", got[1].name, got[1].payload)
		}
	})
}

// TestProcessLogins_FreshLogin_ChatFilterEmitReflectsSAV pins that the
// fresh-login CHAT_FILTER_SETTINGS emit reflects publicChat/privateChat/
// tradeDuel restored from the SAV payload via LoadSave (v4+), not the
// post-construct zero values — and that REBUILD_NORMAL is for the save's
// position: the save is decoded before anything is sent.
func TestProcessLogins_FreshLogin_ChatFilterEmitReflectsSAV(t *testing.T) {
	seed, invTypes := newTestPlayerForLoadSave(t)
	seed.publicChat = 2
	seed.privateChat = 1
	seed.tradeDuel = 3
	seed.x, seed.z = 2957, 3215
	sav := seed.Save(invTypes, nil)

	p, cc := newTestPlayer(t)
	s := newTestServer(t)
	s.invTypes = invTypes
	p.client.savePayload = sav
	got := freshLoginStream(t, s, p, cc)

	// p2 zoneX (2957 >> 3 = 369), p2 zoneZ (3215 >> 3 = 401).
	if want := []byte{0x01, 0x71, 0x01, 0x91}; got[0].name != "REBUILD_NORMAL" || !bytes.Equal(got[0].payload, want) {
		t.Errorf("first packet: got %s % x, want REBUILD_NORMAL % x", got[0].name, got[0].payload, want)
	}
	if got[1].name != "CHAT_FILTER_SETTINGS" || !bytes.Equal(got[1].payload, []byte{2, 1, 3}) {
		t.Errorf("second packet: got %s % x, want CHAT_FILTER_SETTINGS 02 01 03", got[1].name, got[1].payload)
	}
}

// stripLoginReply checks that a fresh-login stream opens with the
// unencrypted login-accepted reply processLogins writes — TS
// World.processLogins `player.client.send(Uint8Array.from([2,
// Math.min(player.staffModLevel, 2), 1]))` (World.ts:902-908 @1d25566c) —
// and returns the game packets that follow it.
func stripLoginReply(t *testing.T, wire []byte) []byte {
	t.Helper()
	if len(wire) < 3 || wire[0] != 2 || wire[1] != 0 || wire[2] != 1 {
		t.Fatalf("login stream must open with the reply [2 0 1]; got % x", wire[:min(len(wire), 3)])
	}
	return wire[3:]
}
