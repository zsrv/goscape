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

// TestSecondHitReplacesTheFirstOnTheWire_Player: a player has one hitmark at
// this revision (Player.applyDamage, Player.ts:1903-1916 @ba0a2ae0), so of two
// hits in one tick PLAYER_INFO has the second, with the health both left.
func TestSecondHitReplacesTheFirstOnTheWire_Player(t *testing.T) {
	s := newTestServer(t)
	s.gamemap = gamemap.New(discardLogger())
	if err := s.gamemap.Init(t.TempDir()); err != nil {
		t.Fatal(err)
	}

	p := setupInfoPlayer(t, s, 1, 3094, 3106, 0)
	p.baseLevels[objtype.PlayerStatHitpoints] = 50
	p.levels[objtype.PlayerStatHitpoints] = 50
	p.Damage(3, 0)
	p.Damage(5, 1)

	s.processInfo()
	wantInfoBlock(t, infoPayload(t, p, "PLAYER_INFO", p.updatePlayers), []byte{rsbuf.MaskDamage, 5, 1, 42, 50})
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

// TestSecondHitReplacesTheFirstOnTheWire_Npc is the same for an npc, in the
// NPC_INFO of a player beside it.
func TestSecondHitReplacesTheFirstOnTheWire_Npc(t *testing.T) {
	s := newTestServer(t)
	s.gamemap = gamemap.New(discardLogger())
	if err := s.gamemap.Init(t.TempDir()); err != nil {
		t.Fatal(err)
	}

	observer := setupInfoPlayer(t, s, 1, 3095, 3106, 0)
	n := setupNpc(t, s, 3094, 3106, 0)
	n.baseLevels[objtype.NpcStatHitpoints] = 50
	n.levels[objtype.NpcStatHitpoints] = 50
	trackNpcs(t, s, observer)
	n.Damage(3, 0)
	n.Damage(5, 1)

	s.processInfo()
	wantInfoBlock(t, infoPayload(t, observer, "NPC_INFO", observer.updateNpcs), []byte{rsbuf.NpcMaskDamage, 5, 1, 42, 50})
}
