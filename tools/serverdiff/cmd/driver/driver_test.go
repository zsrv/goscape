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
	npcs := "945=newbie_basics_instructor\n943=newbie_survival_instructor\n153=butterfly\n"
	if err := os.WriteFile(filepath.Join(dir, "pack", "npc.pack"), []byte(npcs), 0o644); err != nil {
		t.Fatal(err)
	}
	return &harness{names: &names{dir: dir}, out: io.Discard}
}

// The NPC_INFO a new account receives on its login tick (Engine-TS and
// goscape, scenario login-new): five npcs enter view.
func TestTrackNpcInfoReadsAdds(t *testing.T) {
	h := testHarness(t)
	s := &session{h: h, name: "A", px: 3094, pz: 3106}
	payload, err := hex.DecodeString("004281d8802a146ee0f250a4770992852baf4d542984cbe4fffe80182d184580183b182780183f182780183f182d801849182b")
	if err != nil {
		t.Fatal(err)
	}
	got := s.trackNpcInfo(payload)
	if len(s.npcs) != 5 {
		t.Fatalf("%d npcs tracked, want 5 (%s)", len(s.npcs), got)
	}
	first := s.npcs[0]
	if first.nid != 4256 || first.typ != 945 || first.x != 3094 || first.z != 3107 {
		t.Errorf("first npc = %+v, want nid 4256 one tile north of the viewer", first)
	}
	if !strings.Contains(got, "+4256:newbie_basics_instructor@0,1") {
		t.Errorf("description %q does not name the first add", got)
	}

	// next tick: nobody moves (count 5, five zero bits)
	if got := s.trackNpcInfo([]byte{0x05, 0x00}); got != "" || len(s.npcs) != 5 {
		t.Errorf("idle NPC_INFO changed the list: %q, %d npcs", got, len(s.npcs))
	}
	// a shorter count drops the tail, as the client does
	if got := s.trackNpcInfo([]byte{0x00}); len(s.npcs) != 0 || !strings.Contains(got, "-4256") {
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
	s.trackInvFull([]byte{0x0c, 0x8e, 0, 2, 0x05, 0x48, 1, 0x03, 0xe4, 255, 0, 0, 0x01, 0xf4})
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

	// a slot past 127 takes two bytes
	s.trackInvPartial([]byte{0x0c, 0x8e, 0x81, 0x5f, 0x05, 0x48, 1, 1, 0, 0, 0})
	inv = s.invs[0x0c8e]
	if len(inv) != 352 || inv[351] != (invSlot{1351, 1}) || inv[1].obj != -1 {
		t.Fatalf("after a partial update of slot 351: %d slots, %+v", len(inv), inv[len(inv)-1])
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
	floatA := writeTranscript(t, "== tick 0 draws +1", "A< X 01", "A< FRIENDLIST_LOADED 02", "== tick 1 draws +1", "A< Y 02")
	floatB := writeTranscript(t, "== tick 0 draws +1", "A< X 01", "== tick 1 draws +1", "A< FRIENDLIST_LOADED 02", "A< Y 02")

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

// The two random-length anticheat packets: the fixed parts are the client's
// constants, the lengths cover the client's whole range.
func TestAnticheatRandomLengthPayloads(t *testing.T) {
	rc := &realClient{}
	seen1, seen2 := map[int]bool{}, map[int]bool{}
	for range 400 {
		b := rc.cycleLogic1()
		seen1[len(b)] = true
		if len(b) < 10 || len(b) > 15 || b[len(b)-2] != 0x59 || b[len(b)-1] != 0xce { // p2(22990)
			t.Fatalf("CYCLELOGIC1 payload %x", b)
		}
		b = rc.cycleLogic2()
		seen2[len(b)] = true
		if len(b) < 14 || len(b) > 18 || b[len(b)-3] != 0xb6 || b[len(b)-2] != 0x24 { // p2(46628), then a random byte
			t.Fatalf("CYCLELOGIC2 payload %x", b)
		}
	}
	if len(seen1) != 6 || len(seen2) != 3 {
		t.Errorf("lengths seen: CYCLELOGIC1 %v (want 10..15), CYCLELOGIC2 %v (want 14, 16, 18)", seen1, seen2)
	}
}

// A route is the first turning point in full and the rest as byte offsets
// from it; the player's own tile when no step is needed.
func TestRoutePacket(t *testing.T) {
	got := routePacket(true, [][2]int{{3222, 3222}, {3225, 3220}, {3219, 3230}})
	want := []byte{1, 0x0c, 0x96, 0x0c, 0x96, 3, 0xfe, 0xfd, 8}
	if string(got) != string(want) {
		t.Errorf("routePacket = %x, want %x", got, want)
	}
}
