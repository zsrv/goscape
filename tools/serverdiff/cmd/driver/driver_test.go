package main

import (
	"bytes"
	"encoding/hex"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	isaac "github.com/zsrv/goscape/pkg/io/isaac"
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

// realSession is a real-client session whose packets go nowhere and whose
// transcript is kept: the client prots are the ones the tests below send,
// with the lengths of the reference's table at this pin.
func realSession(t *testing.T) (*session, *bytes.Buffer) {
	t.Helper()
	h := testHarness(t)
	var out bytes.Buffer
	h.out = &out
	h.prot = &protTables{clientByName: map[string]prot{}}
	for i, p := range []prot{
		{Name: "ANTICHEAT_OPLOGIC1", Length: 4}, {Name: "ANTICHEAT_OPLOGIC2", Length: 4}, {Name: "ANTICHEAT_OPLOGIC3", Length: 3},
		{Name: "ANTICHEAT_OPLOGIC4", Length: 2}, {Name: "ANTICHEAT_OPLOGIC5", Length: 0}, {Name: "ANTICHEAT_OPLOGIC6", Length: 4},
		{Name: "ANTICHEAT_OPLOGIC7", Length: 4}, {Name: "ANTICHEAT_OPLOGIC8", Length: 2}, {Name: "ANTICHEAT_OPLOGIC9", Length: 1},
		{Name: "ANTICHEAT_CYCLELOGIC1", Length: 1}, {Name: "ANTICHEAT_CYCLELOGIC2", Length: -1}, {Name: "ANTICHEAT_CYCLELOGIC3", Length: 3},
		{Name: "ANTICHEAT_CYCLELOGIC4", Length: 4}, {Name: "ANTICHEAT_CYCLELOGIC5", Length: 0}, {Name: "ANTICHEAT_CYCLELOGIC6", Length: -1},
		{Name: "EVENT_TRACKING", Length: -2}, {Name: "NO_TIMEOUT", Length: 0}, {Name: "IDLE_TIMER", Length: 0},
		{Name: "OPNPC3", Length: 2}, {Name: "OPPLAYER2", Length: 2},
	} {
		p.ID = i
		h.prot.clientByName[p.Name] = p
	}
	client, server := net.Pipe()
	go func() { _, _ = io.Copy(io.Discard, server) }()
	t.Cleanup(func() { client.Close(); server.Close() })
	s := &session{h: h, name: "A", conn: client, enc: isaac.New([4]uint32{1, 2, 3, 4})}
	s.rc.on = true
	return s, &out
}

func sent(out *bytes.Buffer, name string) (payloads []string) {
	for line := range strings.Lines(out.String()) {
		if rest, ok := strings.CutPrefix(strings.TrimRight(line, "\n"), "A> "+name+" "); ok {
			payloads = append(payloads, rest)
		}
	}
	return payloads
}

// Client.java useMenuOption: `if ((a & 0x3) == 0) oplogic2++; if (oplogic2 >=
// 124) { pIsaac(218); p4(0); }` before OPNPC3, and `oplogic8++; if (oplogic8
// >= 90) { pIsaac(100); p2(31114); }` before OPPLAYER2. Nothing resets the
// counters, so from the click that reaches the threshold every click of the
// kind carries the packet.
func TestOplogicCountsAndThenAlwaysSends(t *testing.T) {
	s, out := realSession(t)
	for range 200 {
		s.opNpc(3, 5) // an index that is not a multiple of four never counts
	}
	for range 123 {
		s.opNpc(3, 8)
	}
	if got := sent(out, "ANTICHEAT_OPLOGIC2"); len(got) != 0 {
		t.Fatalf("ANTICHEAT_OPLOGIC2 sent %d times before the 124th counted click", len(got))
	}
	s.opNpc(3, 8)
	s.opNpc(3, 5) // now even a click that does not count carries it
	if got := sent(out, "ANTICHEAT_OPLOGIC2"); len(got) != 2 || got[0] != "00000000" {
		t.Fatalf("ANTICHEAT_OPLOGIC2 after the threshold: %q, want two p4(0)", got)
	}
	for range 89 {
		s.opPlayer(2, 1)
	}
	if got := sent(out, "ANTICHEAT_OPLOGIC8"); len(got) != 0 {
		t.Fatalf("ANTICHEAT_OPLOGIC8 sent before the 90th OPPLAYER2")
	}
	s.opPlayer(2, 1)
	if got := sent(out, "ANTICHEAT_OPLOGIC8"); len(got) != 1 || got[0] != "798a" {
		t.Fatalf("ANTICHEAT_OPLOGIC8 = %q, want one p2(31114)", got)
	}
	// the packet comes before the click it belongs to
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if n := len(lines); !strings.HasPrefix(lines[n-2], "A> ANTICHEAT_OPLOGIC8") || !strings.HasPrefix(lines[n-1], "A> OPPLAYER2") {
		t.Fatalf("order: %q then %q", lines[n-2], lines[n-1])
	}

	aged, out := realSession(t)
	aged.rc.age()
	aged.opNpc(3, 5)
	aged.opPlayer(2, 1)
	if len(sent(out, "ANTICHEAT_OPLOGIC2")) != 1 || len(sent(out, "ANTICHEAT_OPLOGIC8")) != 1 {
		t.Fatalf("an aged client did not attach the packets to its first clicks:\n%s", out.String())
	}

	bare, out := realSession(t)
	bare.rc.on = false
	bare.rc.age()
	bare.opPlayer(2, 1)
	if len(sent(out, "ANTICHEAT_OPLOGIC8")) != 0 {
		t.Fatal("a session that is not a real client sent an anticheat packet")
	}
}

// InputTracking.java: events go to a buffer; one that would take it to 500
// bytes sets it aside (ensureCapacity) for flush() to send on the next cycle;
// stop() — FINISH_TRACKING — sends what is left, or nothing when the buffer is
// empty; nothing is recorded or sent before ENABLE_TRACKING.
func TestInputTrackingReports(t *testing.T) {
	s, out := realSession(t)
	s.rc.mouse = true
	for range 40 {
		s.clientTick()
	}
	if got := sent(out, "EVENT_TRACKING"); len(got) != 0 {
		t.Fatalf("%d reports before ENABLE_TRACKING", len(got))
	}
	s.describe("ENABLE_TRACKING", nil)
	for range 40 { // 1200 cycles, a 3-byte mouse event every third: 1200 bytes
		s.clientTick()
	}
	got := sent(out, "EVENT_TRACKING")
	if len(got) != 2 {
		t.Fatalf("%d reports in 1200 cycles of mouse movement, want 2", len(got))
	}
	for _, r := range got {
		if n := len(r) / 2; n != 498 { // 166 events of 3 bytes: one more would make 501
			t.Errorf("a report of %d bytes, want 498", n)
		}
	}
	s.describe("FINISH_TRACKING", nil)
	s.clientTick()
	got = sent(out, "EVENT_TRACKING")
	if len(got) != 3 || len(got[2])/2 != 1200-2*498 {
		t.Fatalf("after FINISH_TRACKING: %d reports, the last of %d bytes; want 3 and %d", len(got), len(got[len(got)-1])/2, 1200-2*498)
	}
	for range 40 {
		s.clientTick()
	}
	if got := sent(out, "EVENT_TRACKING"); len(got) != 3 {
		t.Fatalf("%d reports, want none after FINISH_TRACKING", len(got)-3)
	}

	idle, out := realSession(t)
	idle.describe("ENABLE_TRACKING", nil)
	for range 40 {
		idle.clientTick()
	}
	idle.describe("FINISH_TRACKING", nil)
	idle.clientTick()
	if got := sent(out, "EVENT_TRACKING"); len(got) != 0 {
		t.Fatalf("a client with no input sent %d reports, want none (stop() returns null for an empty buffer)", len(got))
	}
}

// The periodic packets of 6000 client cycles (Client.java): CYCLELOGIC5 every
// 86 cycles, 3 every 128, 1 every 151, 4 every 111, 6 every 1407 and — drawn
// frames — 2 every 1803; IDLE_TIMER from the 4501st cycle without input, then
// every 500.
func TestPeriodicPacketCadence(t *testing.T) {
	s, out := realSession(t)
	for range 200 {
		s.clientTick()
	}
	for name, want := range map[string]int{
		"ANTICHEAT_CYCLELOGIC5": 6000 / 86, "ANTICHEAT_CYCLELOGIC3": 6000 / 128, "ANTICHEAT_CYCLELOGIC1": 6000 / 151,
		"ANTICHEAT_CYCLELOGIC4": 6000 / 111, "ANTICHEAT_CYCLELOGIC6": 6000 / 1407, "ANTICHEAT_CYCLELOGIC2": 6000 / 1803,
		"IDLE_TIMER": 1 + (6000-4501)/500,
	} {
		if got := len(sent(out, name)); got != want {
			t.Errorf("%s sent %d times in 6000 cycles, want %d", name, got, want)
		}
	}
	// CYCLELOGIC6: 162, 22, [84], p2(31824), p2(13490), [123], [134], 100, 94, p2(35521)
	for _, r := range sent(out, "ANTICHEAT_CYCLELOGIC6") {
		if !strings.HasPrefix(r, "a216") || !strings.HasSuffix(r, "645e8ac1") || len(r)/2 < 10 || len(r)/2 > 13 {
			t.Errorf("ANTICHEAT_CYCLELOGIC6 block %s", r)
		}
	}
	// CYCLELOGIC2: p2(29711), 70, <random>, 242, 186, 39, 61, [13], [p2(57856)], p2(<random>)
	for _, r := range sent(out, "ANTICHEAT_CYCLELOGIC2") {
		if !strings.HasPrefix(r, "740f46") || r[8:16] != "f2ba273d" || len(r)/2 < 10 || len(r)/2 > 13 {
			t.Errorf("ANTICHEAT_CYCLELOGIC2 block %s", r)
		}
	}
}

// handleMinimapInput's trailer for a click five tiles east and three north of
// a player at fine scene position (6464, 6720), on a route that ends on the
// tile and on one that ends beside it.
func TestMinimapTrailer(t *testing.T) {
	got := hex.EncodeToString(minimapTrailer(5, 3, 6464, 6720, false, 0))
	if want := "14f4" + "0000" + "39" + "00" + "00" + "59" + "1940" + "1a40" + "00" + "3f"; got != want {
		t.Errorf("trailer %s, want %s", got, want)
	}
	if got := minimapTrailer(-2, -1, 64, 64, true, 0); len(got) != 14 || got[0] != 0xf8 || got[1] != 4 || got[12] != 1 {
		t.Errorf("trailer % x", got)
	}
	// With the camera turned, the pixel the driver names is one the client's
	// own arithmetic (handleMinimapInput) takes back to the same tile.
	for _, yaw := range []int{0, 512, 1024, 1536} {
		sin, cos := [4]int{0, 65536, 0, -65536}[yaw/512], [4]int{65536, 0, -65536, 0}[yaw/512]
		for _, d := range [][2]int{{5, 3}, {-7, 0}, {0, -9}, {-4, -6}, {17, 17}, {-17, 17}} {
			tr := minimapTrailer(d[0], d[1], 6464, 6720, false, yaw)
			x, y := int(int8(tr[0])), int(int8(tr[1]))
			if int(tr[2])<<8|int(tr[3]) != yaw {
				t.Fatalf("yaw %d: trailer says %d", yaw, int(tr[2])<<8|int(tr[3]))
			}
			relX := (x*cos + y*sin) >> 11
			relY := (y*cos - x*sin) >> 11
			if tileX, tileZ := (6464+relX)>>7, (6720-relY)>>7; tileX != 6464>>7+d[0] || tileZ != 6720>>7+d[1] {
				t.Errorf("yaw %d, tile %+d,%+d: pixel %d,%d is tile %+d,%+d to the client", yaw, d[0], d[1], x, y, tileX-6464>>7, tileZ-6720>>7)
			}
		}
	}
}
