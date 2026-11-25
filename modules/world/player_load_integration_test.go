package world

import (
	"errors"
	"io"
	"net"
	"slices"
	"testing"
	"time"

	"github.com/zsrv/goscape/pkg/gamemap"
	io2 "github.com/zsrv/goscape/pkg/io/isaac"
	loginresp "github.com/zsrv/goscape/pkg/io/protocol/login/resp"
	"github.com/zsrv/goscape/pkg/objtype"
)

// validSAVBytes returns a valid SAV byte slice produced by Player.Save
// for a freshly-seeded player (typeIds 0 & 1, sizes 28 & 14). The bytes
// are NOT pinned here — byte-identity vs the TS-generated fixtures lives
// in player_save_test.go. T5's goal is "valid SAV decodes successfully
// into LoadSave"; round-tripping through Save satisfies that contract.
func validSAVBytes(t *testing.T) []byte {
	t.Helper()
	p, invTypes := newTestPlayerForLoadSave(t)
	return p.Save(invTypes, nil)
}

// runProcessLogins wires p through a Server with the given savePayload
// and runs one processLogins cycle. Uses newTestPlayer (not the plan's
// manual newTestClient + newPlayer) so the encryptor and conn-drain
// pattern matches the existing TestProcessLogins_* tests in
// tick_logins_test.go.
func runProcessLogins(t *testing.T, savePayload []byte, invTypes *objtype.InvTypeConfigs) (*Server, *Player) {
	t.Helper()
	s := newTestServer(t)
	s.invTypes = invTypes

	p, conn := newTestPlayer(t)
	p.client.server = s
	p.client.encryptor = io2.New([4]uint32{1, 2, 3, 4})
	p.client.savePayload = savePayload
	p.username = "test"
	go io.Copy(io.Discard, conn)

	s.playersMu.Lock()
	s.newPlayers = append(s.newPlayers, p)
	s.playersMu.Unlock()
	s.processLogins()
	return s, p
}

func TestProcessLogins_NilSavePayload_BootstrapsFresh(t *testing.T) {
	_, invTypes := newTestPlayerForLoadSave(t)
	s, p := runProcessLogins(t, nil, invTypes)

	if p.slot < 1 || p.slot > 2047 {
		t.Errorf("player not added: slot=%d", p.slot)
	}
	if s.players[p.slot] != p {
		t.Error("players[slot] not set")
	}
	if p.invs == nil {
		t.Error("invs map should be initialised by bootstrap")
	}
	// Worn inventory always seeded post-bootstrap when InvTypes.Worn is set.
	if invTypes.Worn >= 0 {
		if _, ok := p.invs[invTypes.Worn]; !ok {
			t.Error("worn inventory should be initialised on fresh login")
		}
	}
}

func TestProcessLogins_ValidSavePayload_LoadsSuccessfully(t *testing.T) {
	_, invTypes := newTestPlayerForLoadSave(t)
	sav := validSAVBytes(t)

	s, p := runProcessLogins(t, sav, invTypes)

	if p.slot < 1 || p.slot > 2047 {
		t.Errorf("player not added: slot=%d", p.slot)
	}
	if s.players[p.slot] != p {
		t.Error("players[slot] not set")
	}
	if p.invs == nil {
		t.Error("invs map should be initialised")
	}
	// Don't pin coords / varps here — that's the byte-pin tests' job in
	// player_save_test.go. This test pins only the "decode succeeded and
	// player joined" outcome.
}

// loginWithSave queues a login for username carrying sav and returns its
// client and the client end of the connection; the caller runs
// processLogins.
func loginWithSave(t *testing.T, s *Server, username string, sav []byte, members bool) (*client, net.Conn) {
	t.Helper()
	c, clientConn := queuedLogin(t, s, username, false)
	c.savePayload = sav
	c.player.members = members
	return c, clientConn
}

// expectForceLogout checks that the login server was told to drop the
// session it had accepted for username.
func expectForceLogout(t *testing.T, fake *fakeLoginClient, username string) {
	t.Helper()
	select {
	case req := <-fake.forceLogoutReqs:
		if req.GetUsername() != username {
			t.Errorf("PlayerForceLogout username: got %q, want %q", req.GetUsername(), username)
		}
	case <-time.After(2 * time.Second):
		t.Error("no PlayerForceLogout: the login server still has the account flagged logged in")
	}
}

// TestProcessLogins_CorruptSave_RejectsWith13 pins TS World.onLoginMessage's
// catch (World.ts:1924-1937 @e1dea19f): a save PlayerLoading.load throws on
// is answered with reply 13, the login server gets player_force_logout, and
// the player never enters the world.
//
// goscape used to log the error and log the account in as an empty
// character, whose next save overwrote the real one.
func TestProcessLogins_CorruptSave_RejectsWith13(t *testing.T) {
	_, invTypes := newTestPlayerForLoadSave(t)
	valid := validSAVBytes(t)

	badMagic := slices.Clone(valid)
	badMagic[0] ^= 0xff
	badCRC := slices.Clone(valid)
	badCRC[len(badCRC)-1] ^= 0xff
	badBody := slices.Clone(valid)
	badBody[10] ^= 0xff // CRC no longer matches
	newerVersion := slices.Clone(valid)
	newerVersion[2], newerVersion[3] = 0xff, 0xff

	for name, sav := range map[string][]byte{
		"invalid save file (magic)":   badMagic,
		"incorrect checksum (crc)":    badCRC,
		"incorrect checksum (body)":   badBody,
		"unsupported save version":    newerVersion,
		"truncated":                   valid[:len(valid)/2],
		"four junk bytes":             {0x00, 0x01, 0x02, 0x03},
		"magic and version, no body":  valid[:4],
		"header and position, no crc": valid[:9],
	} {
		t.Run(name, func(t *testing.T) {
			s := newTestServer(t)
			s.invTypes = invTypes
			fake := newFakeLoginClient()
			s.loginClient = fake

			c, clientConn := loginWithSave(t, s, "bob", sav, false)
			p := c.player
			done := make(chan byte, 1)
			go func() { done <- readLoginReject(t, clientConn) }()
			s.processLogins()

			if got := <-done; got != loginresp.OpInvalidSave.Opcode {
				t.Errorf("reply: got %d, want %d", got, loginresp.OpInvalidSave.Opcode)
			}
			assertRejected(t, s, c, 0)
			if p.slot != -1 || p.active {
				t.Errorf("the player must not be given a slot: slot=%d active=%v", p.slot, p.active)
			}
			if s.playerInWorldByUsername("bob") != nil {
				t.Error("bob entered the world with a save that does not decode")
			}
			expectForceLogout(t, fake, "bob")
		})
	}
}

// TestProcessLogins_CorruptSave_DecidedFirst pins the order: the save is
// decoded in onLoginMessage, before every other reason to turn the login
// away — the mid-logout reply 5 (World.ts:1901), the members-area reply 17
// (L1908) and all of processLogins.
func TestProcessLogins_CorruptSave_DecidedFirst(t *testing.T) {
	_, invTypes := newTestPlayerForLoadSave(t)
	// A member's save in a members area, on a free world, that fails its
	// checksum: its position still reads as a members tile.
	sav := savAt(t, 2957, 3215, 0)
	sav[len(sav)-1] ^= 0xff

	s := f2pTestServer(t)
	s.invTypes = invTypes
	s.loginClient = newFakeLoginClient()
	s.beginLogoutRequest("bob")
	s.shutdownTick = s.currentTick + 25

	_, clientConn := loginWithSave(t, s, "bob", sav, true)
	done := make(chan byte, 1)
	go func() { done <- readLoginReject(t, clientConn) }()
	s.processLogins()

	if got := <-done; got != loginresp.OpInvalidSave.Opcode {
		t.Errorf("reply: got %d, want %d", got, loginresp.OpInvalidSave.Opcode)
	}
}

// TestProcessLogins_SaveDecodedBeforeEnteringWorld: the save is loaded
// before the player is registered (TS loads in onLoginMessage; processLogins
// then does `getZone(player.x, player.z, player.level).enter(player)`,
// World.ts:926), so the zone the player enters is the one the save puts
// them in. goscape used to register first — into the zone of the
// constructor's default position — and decode afterwards.
func TestProcessLogins_SaveDecodedBeforeEnteringWorld(t *testing.T) {
	_, invTypes := newTestPlayerForLoadSave(t)
	s := newTestServer(t)
	s.invTypes = invTypes

	c, clientConn := loginWithSave(t, s, "bob", savAt(t, 2957, 3215, 1), false)
	p := c.player
	spawnX, spawnZ, spawnLevel := p.x, p.z, p.level
	go io.Copy(io.Discard, clientConn)
	s.processLogins()

	if p.slot == -1 {
		t.Fatal("bob did not enter the world")
	}
	if got := s.zoneMap.Get(1, 2957, 3215).PlayersCount(); got != 1 {
		t.Errorf("players in the save's zone: got %d, want 1", got)
	}
	if got := s.zoneMap.Get(spawnLevel, spawnX, spawnZ).PlayersCount(); got != 0 {
		t.Errorf("players in the default-spawn zone: got %d, want 0", got)
	}
}

// TestLoadSave_PopulatesCombatLevel pins that after LoadSave, the
// player's combatLevel is computed from the loaded baseLevels — NOT
// the constructor default of 3. Retires NAI-PLAYERLOADING-D-COMBAT-
// LEVEL-NOT-RECOMPUTED-ON-LOAD. NAI-184 T5.
//
// Uses a SAV produced by Player.Save with all combat stats at level 99
// (CL=126 per the formula). The load-time recompute is the no-rebuild
// variant: MaskAppearance must NOT be flipped (no client yet).
func TestLoadSave_PopulatesCombatLevel(t *testing.T) {
	src, invTypes := newTestPlayerForLoadSave(t)
	// Override all seven combat-stat XPs to level-99 thresholds; LoadSave
	// derives baseLevels from stats[i] via GetLevelByExp.
	for _, stat := range []int{
		objtype.PlayerStatAttack,
		objtype.PlayerStatDefence,
		objtype.PlayerStatStrength,
		objtype.PlayerStatHitpoints,
		objtype.PlayerStatRanged,
		objtype.PlayerStatPrayer,
		objtype.PlayerStatMagic,
	} {
		src.stats[stat] = int32(objtype.GetExpByLevel(99))
	}
	sav := src.Save(invTypes, nil)

	dst := &Player{}
	dst.combatLevel = 3 // constructor default; LoadSave must overwrite it
	dst.masks = 0
	if err := LoadSave(dst, sav, invTypes, nil); err != nil {
		t.Fatalf("LoadSave: %v", err)
	}
	if dst.baseLevels[objtype.PlayerStatStrength] != 99 {
		t.Fatalf("precondition: baseLevels[STR]: got %d, want 99",
			dst.baseLevels[objtype.PlayerStatStrength])
	}
	if dst.combatLevel != 126 {
		t.Errorf("combatLevel: got %d, want 126 (maxed combat stats)", dst.combatLevel)
	}
	if dst.masks&MaskAppearance != 0 {
		t.Errorf("masks: MaskAppearance unexpectedly set by LoadSave (load uses triggerRebuild=false)")
	}
}

// TestLoadSave_CombatLevelFlowsToHuntTooStrongGate is the consumer-side
// pin for NAI-184 T5: it verifies that the combatLevel populated by
// LoadSave is what npc_hunt.go's CheckNotTooStrong gate (TS Npc.ts:939-941
// → npc_hunt.go:172-179) actually reads. Pre-NAI-184, a freshly-loaded
// player's combatLevel would have been the constructor default (3) and a
// strong loaded player would have leaked into hunted; post-T5, LoadSave's
// recompute makes the gate fire on maxed-stat save data.
func TestLoadSave_CombatLevelFlowsToHuntTooStrongGate(t *testing.T) {
	// SAV with maxed combat stats (CL=126) at non-wilderness coords.
	// z=3500 sits south of the wilderness rect (which starts at z=3520),
	// so IsInWilderness()=false and the OutsideWilderness filter applies.
	src, invTypes := newTestPlayerForLoadSave(t)
	src.x = 3203
	src.z = 3500
	src.level = 0
	for _, stat := range []int{
		objtype.PlayerStatAttack,
		objtype.PlayerStatDefence,
		objtype.PlayerStatStrength,
		objtype.PlayerStatHitpoints,
		objtype.PlayerStatRanged,
		objtype.PlayerStatPrayer,
		objtype.PlayerStatMagic,
	} {
		src.stats[stat] = int32(objtype.GetExpByLevel(99))
	}
	sav := src.Save(invTypes, nil)

	dst, _ := newTestPlayerForLoadSave(t)
	dst.combatLevel = 3 // constructor default; LoadSave must overwrite it
	if err := LoadSave(dst, sav, invTypes, nil); err != nil {
		t.Fatalf("LoadSave: %v", err)
	}
	if dst.combatLevel != 126 {
		t.Fatalf("precondition: combatLevel after LoadSave: got %d, want 126", dst.combatLevel)
	}

	// Register the loaded player into a Server's zone map so huntPlayers
	// can find it via Zone subscription (post-NAI-28).
	s := newTestServer(t)
	dst.slot = 1
	dst.active = true
	s.players[dst.slot] = dst
	zn := s.zoneMap.Get(dst.level, dst.x, dst.z)
	dst.zoneListElement = zn.EnterPlayer(dst, nil)

	npcType := &objtype.NpcType{ID: 1, Size: 1, Category: -1, VisLevel: 30}
	s.npcTypes = &objtype.NPCTypeConfigs{Configs: []*objtype.NpcType{nil, npcType}}
	n := NewNpc(1, 1, dst.x, dst.z, dst.level, npcType)
	n.server = s
	n.huntRange = 5

	hunt := &objtype.HuntType{
		CheckNotTooStrong:  objtype.HuntCheckNotTooStrongOutsideWilderness,
		CheckVis:           objtype.HuntVisOff,
		CheckInv:           -1,
		CheckNotCombat:     -1,
		CheckNotCombatSelf: -1,
	}
	hunted := n.huntPlayers(s, hunt)

	if len(hunted) != 0 {
		t.Errorf("hunted: got %d, want 0 (CL=126 from LoadSave > 2*VisLevel=60 must filter)", len(hunted))
	}
}

// TestValidSAVBytesRoundTrips ensures validSAVBytes itself round-trips
// cleanly so the valid-savePayload test above isn't testing a no-op.
func TestValidSAVBytesRoundTrips(t *testing.T) {
	_, invTypes := newTestPlayerForLoadSave(t)
	sav := validSAVBytes(t)
	if len(sav) == 0 {
		t.Fatal("validSAVBytes returned empty")
	}
	if !VerifySave(sav) {
		t.Fatalf("VerifySave(validSAVBytes()) = false; want true")
	}
	// LoadSave into a fresh player must succeed.
	p, _ := newTestPlayerForLoadSave(t)
	if err := LoadSave(p, sav, invTypes, nil); err != nil {
		if errors.Is(err, errCloseConn) {
			t.Fatal("LoadSave returned errCloseConn unexpectedly")
		}
		t.Fatalf("LoadSave: %v", err)
	}
}

// savAt returns a valid SAV whose position is (x, z, level).
func savAt(t *testing.T, x, z, level int) []byte {
	t.Helper()
	p, invTypes := newTestPlayerForLoadSave(t)
	p.x, p.z, p.level = x, z, level
	return p.Save(invTypes, nil)
}

// f2pTestServer returns a non-members world whose free-to-play area is the
// single zone containing (3221, 3219) — Lumbridge.
func f2pTestServer(t *testing.T) *Server {
	t.Helper()
	s := newTestServer(t)
	s.cfg.NodeMembers = false
	s.gamemap = gamemap.New(discardLogger())
	s.gamemap.SetMembers(false)
	s.gamemap.SetFreeMapForTest(f2pLoginFallbackX, f2pLoginFallbackZ)
	return s
}

// TestProcessLogins_MemberInMembersAreaOnFreeWorld_RejectsWith17 pins the
// member half of TS World.ts:1908-1920 @e1dea19f:
//
//	if (!Environment.NODE_MEMBERS && !this.gameMap.isFreeToPlay(player.x, player.z)) {
//	    if (player.members) {
//	        client.send(Uint8Array.from([17]));
//	        client.close();
//	        this.loginThread.postMessage({ type: 'player_force_logout', username });
//	        return;
//	    }
//	    player.teleport(3221, 3219, 0);
//	}
func TestProcessLogins_MemberInMembersAreaOnFreeWorld_RejectsWith17(t *testing.T) {
	_, invTypes := newTestPlayerForLoadSave(t)
	membersTile := savAt(t, 2957, 3215, 0) // Falador-ish; not in the test free map
	freeTile := savAt(t, f2pLoginFallbackX, f2pLoginFallbackZ, 0)

	t.Run("member, members tile, free world: 17 and force-logout", func(t *testing.T) {
		s := f2pTestServer(t)
		s.invTypes = invTypes
		fake := newFakeLoginClient()
		s.loginClient = fake

		c, clientConn := loginWithSave(t, s, "bob", membersTile, true)
		done := make(chan byte, 1)
		go func() { done <- readLoginReject(t, clientConn) }()
		s.processLogins()

		if got := <-done; got != loginresp.OpMembersOnlyArea.Opcode {
			t.Errorf("reply: got %d, want %d", got, loginresp.OpMembersOnlyArea.Opcode)
		}
		assertRejected(t, s, c, 0)
		expectForceLogout(t, fake, "bob")
	})

	enters := func(t *testing.T, s *Server, sav []byte, members bool) {
		t.Helper()
		s.invTypes = invTypes
		c, clientConn := loginWithSave(t, s, "bob", sav, members)
		go io.Copy(io.Discard, clientConn)
		s.processLogins()
		if c.player.slot == -1 {
			t.Error("the login was turned away; want it to enter the world")
		}
	}
	t.Run("member, free tile, free world: enters", func(t *testing.T) {
		enters(t, f2pTestServer(t), freeTile, true)
	})
	t.Run("member, new player (empty save), free world: enters", func(t *testing.T) {
		s := f2pTestServer(t)
		p, _ := newTestPlayer(t)
		s.gamemap.SetFreeMapForTest(p.x, p.z) // the constructor's spawn tile
		enters(t, s, nil, true)
	})
	t.Run("member, members tile, members world: enters", func(t *testing.T) {
		s := f2pTestServer(t)
		s.cfg.NodeMembers = true
		s.gamemap.SetMembers(true)
		enters(t, s, membersTile, true)
	})
}

// TestProcessLogins_F2PWorldRelocatesMembersAreaSave pins the non-member half
// of TS World.ts:1908-1920: on a non-members world a save outside the
// free-to-play area is loaded at Lumbridge (`player.teleport(3221, 3219, 0)`).
func TestProcessLogins_F2PWorldRelocatesMembersAreaSave(t *testing.T) {
	_, invTypes := newTestPlayerForLoadSave(t)

	login := func(t *testing.T, s *Server, sav []byte) *Player {
		t.Helper()
		s.invTypes = invTypes
		p, conn := newTestPlayer(t)
		p.client.server = s
		p.client.encryptor = io2.New([4]uint32{1, 2, 3, 4})
		p.client.savePayload = sav
		p.username = "test"
		go io.Copy(io.Discard, conn)
		s.playersMu.Lock()
		s.newPlayers = append(s.newPlayers, p)
		s.playersMu.Unlock()
		s.processLogins()
		return p
	}

	t.Run("members-area save on a free world moves to Lumbridge", func(t *testing.T) {
		p := login(t, f2pTestServer(t), savAt(t, 2957, 3215, 1))
		if p.x != f2pLoginFallbackX || p.z != f2pLoginFallbackZ || p.level != 0 {
			t.Errorf("position: got (%d,%d,%d), want (%d,%d,0)", p.x, p.z, p.level, f2pLoginFallbackX, f2pLoginFallbackZ)
		}
	})
	t.Run("free-area save on a free world is left alone", func(t *testing.T) {
		p := login(t, f2pTestServer(t), savAt(t, f2pLoginFallbackX+1, f2pLoginFallbackZ+1, 0))
		if p.x != f2pLoginFallbackX+1 || p.z != f2pLoginFallbackZ+1 {
			t.Errorf("position: got (%d,%d), want (%d,%d)", p.x, p.z, f2pLoginFallbackX+1, f2pLoginFallbackZ+1)
		}
	})
	t.Run("members world never relocates", func(t *testing.T) {
		s := f2pTestServer(t)
		s.cfg.NodeMembers = true
		s.gamemap.SetMembers(true)
		p := login(t, s, savAt(t, 2957, 3215, 1))
		if p.x != 2957 || p.z != 3215 || p.level != 1 {
			t.Errorf("position: got (%d,%d,%d), want (2957,3215,1)", p.x, p.z, p.level)
		}
	})
}
