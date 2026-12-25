package world

import (
	"testing"

	"github.com/zsrv/goscape/pkg/gamemap"
	"github.com/zsrv/goscape/pkg/objtype"
	"github.com/zsrv/goscape/pkg/rsbuf"
)

func setupNpcInfoPlayer(t *testing.T, s *Server, slot, x, z, level int) *Player {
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

func setupNpc(t *testing.T, s *Server, x, z, level int) *Npc {
	t.Helper()
	typ := &objtype.NpcType{
		ID: 0, DebugName: "test_npc",
		WanderRange: 0, // stationary so coords don't drift
		RespawnRate: 50,
	}
	n := NewNpc(0, 0, x, z, level, typ)
	if err := s.addNpc(n, -1, true); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestPlayerSeesNearbyNpc(t *testing.T) {
	s := newTestServer(t)
	s.gamemap = gamemap.New(discardLogger())
	if err := s.gamemap.Init(t.TempDir()); err != nil {
		t.Fatal(err)
	}

	p := setupNpcInfoPlayer(t, s, 1, 3094, 3106, 0)
	npc := setupNpc(t, s, 3095, 3106, 0)

	s.processInfo()
	p.updateNpcs()

	if !s.rsbuf.HasNpc(int32(p.slot), int32(npc.nid)) {
		t.Errorf("player should track npc after updateNpcs; HasNpc(%d, %d) returned false", p.slot, npc.nid)
	}
}

// TestNpcSayProducesSayBlockOnTheWire: an npc that says something gets a SAY
// block in an observer's NPC_INFO - header NpcMaskSay (0x8), then the text,
// newline-terminated. (This test used to look at the block the old eager
// rsbuf.Renderer built, which nothing sent.)
func TestNpcSayProducesSayBlockOnTheWire(t *testing.T) {
	s := newTestServer(t)
	s.gamemap = gamemap.New(discardLogger())
	if err := s.gamemap.Init(t.TempDir()); err != nil {
		t.Fatal(err)
	}

	// rev-274 processInfo gate (World.ts:979-981): processInfo short-circuits
	// on an empty world, and someone has to be sent the block.
	observer := setupInfoPlayer(t, s, 1, 3094, 3106, 0)

	npc := setupNpc(t, s, 3095, 3106, 0)
	trackNpcs(t, s, observer)

	npc.Say([]byte("hello"))
	s.processInfo()

	payload := infoPayload(t, observer, "NPC_INFO", observer.updateNpcs)
	wantInfoBlock(t, payload, []byte{rsbuf.NpcMaskSay, 'h', 'e', 'l', 'l', 'o', '\n'})
}

// TestNpcChangeTypeBlockCarriesCurrentType: the CHANGE_TYPE block an observer
// is sent names the npc's CURRENT type - the morph on the change, the base
// type on the KEEPALL revert. TS passes npc.type to rsbuf.computeNpc
// (World.ts:1055-1060 @1d25566c) and the renderer caches
// NpcInfoChangeType(npc.ntype) (rsbuf/renderer.ts:183-184). goscape once kept
// a separate id that only npc_changetype wrote, so the revert re-sent the
// morph id and the npc never visibly changed back.
func TestNpcChangeTypeBlockCarriesCurrentType(t *testing.T) {
	s := newTestServer(t)
	s.gamemap = gamemap.New(discardLogger())
	if err := s.gamemap.Init(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	observer := setupInfoPlayer(t, s, 1, 3094, 3106, 0)
	npc := setupNpc(t, s, 3095, 3106, 0) // type 0
	trackNpcs(t, s, observer)

	npc.ChangeTypeKeepAll(2, 5)
	s.processInfo()
	wantInfoBlock(t, infoPayload(t, observer, "NPC_INFO", observer.updateNpcs),
		[]byte{rsbuf.NpcMaskChangeType, 0x00, 0x02})
	s.processCleanup()

	npc.revertType()
	s.processInfo()
	wantInfoBlock(t, infoPayload(t, observer, "NPC_INFO", observer.updateNpcs),
		[]byte{rsbuf.NpcMaskChangeType, 0x00, 0x00})
}

// TestNpcFirstSightFaceCoordOnTheWire: an npc coming into view is sent with
// a FACE_COORD block (rsbuf forces it for a newly visible npc), and for a
// resting npc it carries the effective face coord - the orientation, south
// after spawn - not the unset faceSquare (-1, which the client reads as a
// far north-east target).
func TestNpcFirstSightFaceCoordOnTheWire(t *testing.T) {
	s := newTestServer(t)
	s.gamemap = gamemap.New(discardLogger())
	if err := s.gamemap.Init(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	observer := setupInfoPlayer(t, s, 1, 3094, 3106, 0)
	npc := setupNpc(t, s, 3095, 3106, 0)
	if npc.faceSquareX != -1 || npc.faceSquareZ != -1 {
		t.Fatalf("precondition: a fresh npc has no faceSquare, got (%d,%d)", npc.faceSquareX, npc.faceSquareZ)
	}
	x, z := npc.effectiveFaceCoord()
	if x == -1 || z == -1 {
		t.Fatalf("precondition: a fresh npc has an orientation, got (%d,%d)", x, z)
	}

	s.processInfo()
	payload := infoPayload(t, observer, "NPC_INFO", observer.updateNpcs)

	// FACE_COORD is the last block of an npc's update (rsbuf/info.ts
	// writeBlocks): two big-endian shorts.
	wantInfoBlock(t, payload, []byte{byte(x >> 8), byte(x), byte(z >> 8), byte(z)})
}
