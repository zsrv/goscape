package main

import (
	"bytes"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// None of these tests needs a server or the reference tree: they pin the
// driver's own decoding and comparison on bytes captured from a run.

func testHarness(t *testing.T) *harness {
	t.Helper()
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "pack"), 0o755); err != nil {
		t.Fatal(err)
	}
	npcs := "945=newbie_basics_instructor\n943=newbie_survival_instructor\n952=0_48_48_newbiefishing\n"
	if err := os.WriteFile(filepath.Join(dir, "pack", "npc.pack"), []byte(npcs), 0o644); err != nil {
		t.Fatal(err)
	}
	return &harness{names: &names{dir: dir}, out: io.Discard}
}

// The NPC_INFO a new account receives on its login tick (Engine-TS and
// goscape at this pin, scenario login-new, seed 12345): four npcs enter view.
func TestTrackNpcInfoReadsAdds(t *testing.T) {
	h := testHarness(t)
	s := &session{h: h, name: "A", px: 3094, pz: 3106}
	payload, err := hex.DecodeString("0089fbb1007142770796286ee132c511d7aa9fff8080182d184580183b182780183f1827801843182b")
	if err != nil {
		t.Fatal(err)
	}
	got := s.trackNpcInfo(payload)
	if len(s.npcs) != 4 {
		t.Fatalf("%d npcs tracked, want 4 (%s)", len(s.npcs), got)
	}
	first := s.npcs[0]
	if first.nid != 4415 || first.typ != 945 || first.x != 3094 || first.z != 3107 {
		t.Errorf("first npc = %+v, want nid 4415 one tile north of the viewer", first)
	}
	if !strings.Contains(got, "+4415:newbie_basics_instructor@0,1") {
		t.Errorf("description %q does not name the first add", got)
	}

	// next tick: nobody moves (count 4, four zero bits)
	if got := s.trackNpcInfo([]byte{0x04, 0x00}); got != "" || len(s.npcs) != 4 {
		t.Errorf("idle NPC_INFO changed the list: %q, %d npcs", got, len(s.npcs))
	}
	// a shorter count drops the tail, as the client does
	if got := s.trackNpcInfo([]byte{0x00}); len(s.npcs) != 0 || !strings.Contains(got, "-4415") {
		t.Errorf("count 0 left %d npcs (%q)", len(s.npcs), got)
	}
}

func TestTrackPlayerInfoFollowsTeleportAndSteps(t *testing.T) {
	h := testHarness(t)
	s := &session{h: h, name: "A"}
	s.trackRebuild([]byte{0x01, 0x82, 0x01, 0x84}) // zone 386,388
	// 1 update, type 3 (teleport), level 0, local x 54, local z 50, jump 0, masks 0
	br := []byte{0b1_11_00_011, 0b0110_0110, 0b010_0_0_000}
	if got := s.trackPlayerInfo(br); !strings.Contains(got, "self at") {
		t.Fatalf("no teleport read from %x (%q)", br, got)
	}
	if wantX, wantZ := (386-6)*8+54, (388-6)*8+50; s.px != wantX || s.pz != wantZ {
		t.Fatalf("position %d,%d, want %d,%d", s.px, s.pz, wantX, wantZ)
	}
	// 1 update, type 1 (walk), direction 4 (east), no masks
	s.trackPlayerInfo([]byte{0b1_01_100_0_0})
	if wantX := (386-6)*8 + 55; s.px != wantX {
		t.Fatalf("after a step east x = %d, want %d", s.px, wantX)
	}
}

func TestInventoryTracking(t *testing.T) {
	s := &session{h: testHarness(t), name: "A"}
	// component 0x0c8e, 2 slots: obj 1351 x1, obj 995 x 500 (count escape)
	s.trackInvFull([]byte{0x0c, 0x8e, 2, 0x05, 0x48, 1, 0x03, 0xe4, 255, 0, 0, 0x01, 0xf4})
	inv := s.invs[0x0c8e]
	if len(inv) != 2 || inv[0] != (invSlot{1351, 1}) || inv[1] != (invSlot{995, 500}) {
		t.Fatalf("inventory = %+v", inv)
	}
	// slot 0 emptied, slot 3 filled
	s.trackInvPartial([]byte{0x0c, 0x8e, 0, 0, 0, 0, 3, 0x05, 0xe8, 2})
	inv = s.invs[0x0c8e]
	if inv[0].obj != -1 || len(inv) != 4 || inv[3] != (invSlot{1511, 2}) {
		t.Fatalf("after partial update: %+v", inv)
	}
}

// A ciphertext whose top bit is set gets Java's sign byte; one whose top bit
// is clear is left alone.
func TestJavaSignedRSA(t *testing.T) {
	build := func(first byte) []byte {
		b := []byte{16, 0, 0xff, 0x01, 0x12, 0}
		b = append(b, make([]byte, 36)...)
		b = append(b, 4, first, 2, 3, 4)
		b[1] = byte(len(b) - 2)
		return b
	}
	plain := build(0x7f)
	if got := javaSignedRSA(append([]byte(nil), plain...), 0); !bytes.Equal(got, plain) {
		t.Errorf("a positive ciphertext was rewritten")
	}
	neg := build(0x80)
	got := javaSignedRSA(append([]byte(nil), neg...), 0)
	if len(got) != len(neg)+1 || got[1] != neg[1]+1 || got[42] != 5 || got[43] != 0 || got[44] != 0x80 {
		t.Errorf("a top-bit-set ciphertext was not given a sign byte: % x", got[40:])
	}
}

func writeTranscript(t *testing.T, lines ...string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "t.txt")
	if err := os.WriteFile(p, []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestCompareSeparatesStreamFromTickPlacement(t *testing.T) {
	a := writeTranscript(t, "== tick 0 draws +1", "A< X 01", "A> NO_TIMEOUT ", "== tick 1 draws +1", "A< Y 02")
	same := writeTranscript(t, "== tick 0 draws +1", "A< X 01", "== tick 1 draws +1", "A< Y 02")
	late := writeTranscript(t, "== tick 0 draws +1", "== tick 1 draws +1", "A< X 01", "A< Y 02")
	other := writeTranscript(t, "== tick 0 draws +1", "A< X 01", "== tick 1 draws +1", "A< Y 03")
	// a friend-server packet may sit on either side of a tick header
	floatA := writeTranscript(t, "== tick 0 draws +1", "A< X 01", "A< UPDATE_IGNORELIST 02", "== tick 1 draws +1", "A< Y 02")
	floatB := writeTranscript(t, "== tick 0 draws +1", "A< X 01", "== tick 1 draws +1", "A< UPDATE_IGNORELIST 02", "A< Y 02")

	// compareTranscripts reports on stdout; keep the test output quiet
	stdout := os.Stdout
	null, err := os.OpenFile(os.DevNull, os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout = null
	defer func() { os.Stdout = stdout; null.Close() }()

	for _, tc := range []struct {
		name string
		b    string
		want int
	}{{"identical", same, 0}, {"one tick late", late, 1}, {"different bytes", other, 2}} {
		if got := compareTranscripts(a, tc.b, 0); got != tc.want {
			t.Errorf("%s: compare = %d, want %d", tc.name, got, tc.want)
		}
	}
	if got := compareTranscripts(floatA, floatB, 0); got != 0 {
		t.Errorf("floating friend packet across a tick header: compare = %d, want 0", got)
	}
}

// The REBUILD_GETMAPS of a client with an empty cache: a land entry (type 0)
// and a loc entry (type 1) per mapsquare of the REBUILD_NORMAL, in its order,
// skipping a file whose crc is zero (client.java, packet 237).
func TestMapRequestFor(t *testing.T) {
	rebuild := []byte{
		0x01, 0x92, 0x01, 0x92, // zone x, zone z
		49, 49, 0, 0, 0, 1, 0, 0, 0, 2, // land and loc
		49, 50, 0, 0, 0, 0, 0, 0, 0, 3, // no land
		50, 49, 0, 0, 0, 4, 0, 0, 0, 0, // no loc
	}
	want := []byte{0, 49, 49, 1, 49, 49, 1, 49, 50, 0, 50, 49}
	if got := mapRequestFor(rebuild); !bytes.Equal(got, want) {
		t.Fatalf("mapRequestFor = %v, want %v", got, want)
	}
}
