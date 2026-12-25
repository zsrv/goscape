package world

import (
	"bufio"
	"bytes"
	"testing"

	"github.com/zsrv/goscape/pkg/gamemap"
	io2 "github.com/zsrv/goscape/pkg/io/isaac"
	"github.com/zsrv/goscape/pkg/objtype"
	"github.com/zsrv/goscape/pkg/rsbuf"
)

// setupInfoPlayer constructs a Player with the full 3a/3b scaffolding bypassing
// the normal login/processLogins pipeline.
func setupInfoPlayer(t *testing.T, s *Server, slot, x, z, level int) *Player {
	t.Helper()
	p, _ := newTestPlayer(t)
	p.client.server = s
	enc, dec := isaacPair([4]uint32{uint32(slot), 2, 3, 4})
	p.client.encryptor = enc
	p.client.decryptor = dec
	p.x, p.z, p.level = x, z, level
	p.originX, p.originZ = x, z
	p.lastTickX, p.lastTickZ, p.lastLevel = x, z, level
	p.slot = slot
	s.players.set(slot, p)
	p.active = true
	if s.rsbuf != nil {
		s.rsbuf.AddPlayer(int32(slot))
	}
	return p
}

func TestTwoPlayersSeeEachOther(t *testing.T) {
	s := newTestServer(t)
	s.gamemap = gamemap.New(discardLogger())
	if err := s.gamemap.Init(t.TempDir()); err != nil {
		t.Fatal(err)
	}

	a := setupInfoPlayer(t, s, 1, 3094, 3106, 0)
	_ = setupInfoPlayer(t, s, 2, 3095, 3106, 0)

	s.processInfo()
	a.updatePlayers()

	if !s.rsbuf.HasPlayer(int32(a.slot), 2) {
		t.Errorf("a should track b after updatePlayers; HasPlayer(%d, 2) returned false", a.slot)
	}
}

// infoPayload runs one of p's info updates (updatePlayers / updateNpcs) and
// returns the payload of the packet it wrote: what the client is sent.
func infoPayload(t *testing.T, p *Player, name string, update func()) []byte {
	t.Helper()
	seed := [4]uint32{7, 7, 7, 7}
	var out bytes.Buffer
	p.client.encryptor = io2.New(seed)
	p.client.bufw = bufio.NewWriter(&out)
	update()
	_ = p.client.bufw.Flush()
	pkts := decodeGameStream(t, out.Bytes(), seed)
	if len(pkts) != 1 || pkts[0].name != name {
		t.Fatalf("update wrote %v, want one %s", packetNames(pkts), name)
	}
	return pkts[0].payload
}

// wantInfoBlock checks that an info packet ends with the given mask block.
// The update blocks follow the packet's bit section in the order their
// entities were written, so with one entity carrying masks its block is the
// tail of the packet.
func wantInfoBlock(t *testing.T, payload, block []byte) {
	t.Helper()
	if !bytes.HasSuffix(payload, block) {
		t.Errorf("packet % x does not end with the block % x", payload, block)
	}
}

// TestSayProducesSayBlockOnTheWire: a player who says something gets a SAY
// block in their own PLAYER_INFO - header MaskSay (0x8), then the text,
// newline-terminated. (This test used to look at the block the old eager
// rsbuf.Renderer built, which nothing sent.)
func TestSayProducesSayBlockOnTheWire(t *testing.T) {
	s := newTestServer(t)
	s.gamemap = gamemap.New(discardLogger())
	if err := s.gamemap.Init(t.TempDir()); err != nil {
		t.Fatal(err)
	}

	a := setupInfoPlayer(t, s, 1, 3094, 3106, 0)

	a.Say([]byte("hello"))
	s.processInfo()

	payload := infoPayload(t, a, "PLAYER_INFO", a.updatePlayers)
	wantInfoBlock(t, payload, []byte{rsbuf.MaskSay, 'h', 'e', 'l', 'l', 'o', '\n'})
}

// TestDamage2ThreadsToWire_Player pins the T13 integration property for the
// player path: two Damage() calls in the same tick produce BOTH a DAMAGE block
// and a DAMAGE2 block in the player's PLAYER_INFO, with DAMAGE strictly BEFORE
// DAMAGE2 (player canonical order: DAMAGE2 last, TS rsbuf/info.ts writeBlocks).
//
// Flow: entity Damage()×2 → processInfo() → rsbuf.ComputePlayer →
// PlayerInfo.Encode → the PLAYER_INFO packet. (This test used to read the
// block out of the old eager rsbuf.Renderer, a second compute path that
// nothing on the wire read.)
//
// Wire layout for masks = MaskDamage(0x10)|MaskDamage2(0x400) = 0x410:
//
//	header:  IP2(0x410|0x80=0x490) little-endian = [0x90, 0x04]
//	DAMAGE:  p1(3) p1(0) p1(curHP) p1(baseHP)   — written at canonical position 4 (before DAMAGE2)
//	DAMAGE2: p1(5) p1(1) p1(curHP) p1(baseHP)   — written LAST
func TestDamage2ThreadsToWire_Player(t *testing.T) {
	s := newTestServer(t)
	s.gamemap = gamemap.New(discardLogger())
	if err := s.gamemap.Init(t.TempDir()); err != nil {
		t.Fatal(err)
	}

	p := setupInfoPlayer(t, s, 1, 3094, 3106, 0)
	p.baseLevels[objtype.PlayerStatHitpoints] = 50
	p.levels[objtype.PlayerStatHitpoints] = 50

	// Two hits same tick: slot 0 → DAMAGE, slot 1 → DAMAGE2.
	p.Damage(3, 0) // first hit: damageAmt=3, damageType=0
	p.Damage(5, 1) // second hit: damage2Amt=5, damage2Type=1
	// After: curHP = 50-3-5 = 42, baseHP = 50.

	s.processInfo()
	payload := infoPayload(t, p, "PLAYER_INFO", p.updatePlayers)

	// 2-byte header + 4-byte DAMAGE block + 4-byte DAMAGE2 block.
	// curHP=42 (0x2a), baseHP=50 (0x32).
	wantInfoBlock(t, payload, []byte{
		0x90, 0x04, // IP2(MaskDamage|MaskDamage2|MaskBig)
		0x03, 0x00, 0x2a, 0x32, // DAMAGE: amt=3, type=0, cur=42, base=50
		0x05, 0x01, 0x2a, 0x32, // DAMAGE2: amt=5, type=1, cur=42, base=50
	})
}

// trackNpcs runs one whole info tick for the observer, so that the npcs
// around it are in its tracked set and a later tick's block for them is the
// high-definition one (the npc's own masks, nothing forced).
func trackNpcs(t *testing.T, s *Server, observer *Player) {
	t.Helper()
	s.processInfo()
	infoPayload(t, observer, "NPC_INFO", observer.updateNpcs)
	s.processCleanup()
}

// TestDamage2ThreadsToWire_Npc pins the T13 integration property for the NPC
// path: two Damage() calls produce BOTH NpcMaskDamage2 and NpcMaskDamage blocks
// in an observer's NPC_INFO, with DAMAGE2 strictly FIRST (NPC canonical order:
// DAMAGE2 first, TS rsbuf/info.ts writeBlocks).
//
// Flow: entity Damage()×2 → processInfo() → rsbuf.ComputeNpc →
// NpcInfo.Encode → the NPC_INFO packet. (This test used to read the block out
// of the old eager rsbuf.Renderer; its npc was never registered with rsbuf,
// so it was not on the wire at all.)
//
// Wire layout for masks = NpcMaskDamage(0x10)|NpcMaskDamage2(0x01) = 0x11:
//
//	header:  p1(0x11)                            — 1-byte NPC mask header
//	DAMAGE2: p1(5) p1(1) p1(curHP) p1(baseHP)   — written FIRST
//	DAMAGE:  p1(3) p1(0) p1(curHP) p1(baseHP)   — written after DAMAGE2
func TestDamage2ThreadsToWire_Npc(t *testing.T) {
	s := newTestServer(t)
	s.gamemap = gamemap.New(discardLogger())
	if err := s.gamemap.Init(t.TempDir()); err != nil {
		t.Fatal(err)
	}

	// rev-274 processInfo gate (World.ts:979-981): processInfo short-circuits
	// on an empty world, and someone has to be sent the block. Place the
	// observer adjacent to the NPC.
	observer := setupInfoPlayer(t, s, 1, 3095, 3106, 0)

	n := setupNpc(t, s, 3094, 3106, 0)
	// Give the NPC HP so clamping is deterministic: baseHP=50, curHP=50.
	n.baseLevels[objtype.NpcStatHitpoints] = 50
	n.levels[objtype.NpcStatHitpoints] = 50
	trackNpcs(t, s, observer)

	// Two hits same tick: slot 0 → NpcMaskDamage, slot 1 → NpcMaskDamage2.
	n.Damage(3, 0) // first hit: damageAmt=3, damageType=0
	n.Damage(5, 1) // second hit: damage2Amt=5, damage2Type=1
	// After: curHP = 50-3-5 = 42, baseHP = 50.

	s.processInfo()
	payload := infoPayload(t, observer, "NPC_INFO", observer.updateNpcs)

	// 1-byte header + 4-byte DAMAGE2 + 4-byte DAMAGE.
	// curHP=42 (0x2a), baseHP=50 (0x32).
	wantInfoBlock(t, payload, []byte{
		0x11,                   // NpcMaskDamage|NpcMaskDamage2
		0x05, 0x01, 0x2a, 0x32, // DAMAGE2: amt=5, type=1, cur=42, base=50 — FIRST
		0x03, 0x00, 0x2a, 0x32, // DAMAGE:  amt=3, type=0, cur=42, base=50
	})
}
