package world

import (
	"io"
	"slices"
	"testing"

	io2 "github.com/zsrv/goscape/pkg/io/isaac"
	"github.com/zsrv/goscape/pkg/rsbuf"
	"github.com/zsrv/goscape/pkg/script"
)

// TestOnReconnect_EmitsResyncSequence pins the packets onReconnect writes, in
// TS's order (Player.onReconnect, Player.ts:522-562 @3c16994c).
func TestOnReconnect_EmitsResyncSequence(t *testing.T) {
	p, cc := newTestPlayer(t)
	s := newTestServer(t)
	seed := [4]uint32{1, 2, 3, 4}
	p.client.server = s
	p.client.encryptor = io2.New(seed)
	p.reconnecting = true // reconnectPlayer's `rebuildNormal(true)`

	received := drainConn(t, cc)
	onReconnect(s, p)
	p.client.flushWrite()
	got := decodeGameStream(t, <-received, seed)

	// (a) RESET_CLIENT_VARCACHE.
	// (b) No varps in newTestServer, so the varp loop emits nothing.
	// (c) REBUILD_NORMAL — `this.buildArea.rebuildNormal(true)` writes it
	//     here (Player.ts:544). This test used to pin its absence: goscape
	//     left the rebuild to processInfo.
	// (d) No shutdown pending, so no UPDATE_REBOOT_TIMER.
	// (e) closeModal — no modal open, no packet.
	// (f) 14 IF_SETTAB; newTestPlayer's tabs are all -1.
	// (g) No invListeners.
	// (h) 21 UPDATE_STAT. (i) UPDATE_RUN_ENERGY. (j) RESET_ANIMS.
	want := []string{"RESET_CLIENT_VARCACHE", "REBUILD_NORMAL"}
	want = append(want, slices.Repeat([]string{"IF_SETTAB"}, 14)...)
	want = append(want, slices.Repeat([]string{"UPDATE_STAT"}, 21)...)
	want = append(want, "UPDATE_RUNENERGY", "RESET_ANIMS")
	if !slices.Equal(packetNames(got), want) {
		t.Fatalf("packets:\n got  %v\n want %v", packetNames(got), want)
	}
	if p.reconnecting {
		t.Error("p.reconnecting: still set; processInfo would send a second REBUILD_NORMAL")
	}
}

// TestOnReconnect_SendsEveryTab pins the tab loop of TS Player.onReconnect:
// one IF_SETTAB a tab, in order, with what the tab holds — component 0 and
// "no interface" (-1, 0xFFFF on the wire) like any other.
func TestOnReconnect_SendsEveryTab(t *testing.T) {
	p, cc := newTestPlayer(t)
	s := newTestServer(t)
	seed := [4]uint32{1, 2, 3, 4}
	p.client.server = s
	p.client.encryptor = io2.New(seed)
	p.tabs[3] = 0
	p.tabs[5] = 3917

	received := drainConn(t, cc)
	onReconnect(s, p)
	p.client.flushWrite()

	tabPayloads := func(wire []byte) [][]byte {
		var out [][]byte
		for _, pkt := range decodeGameStream(t, wire, seed) {
			if pkt.name == "IF_SETTAB" {
				out = append(out, pkt.payload)
			}
		}
		return out
	}
	got := tabPayloads(<-received)

	// What the 14 packets are: IF_SETTAB of each tab's own content, as a
	// second player writes them one by one.
	q, qc := newTestPlayer(t)
	q.client.server = s
	q.client.encryptor = io2.New(seed)
	wantWire := drainConn(t, qc)
	for tab, com := range p.tabs {
		q.IfSetTab(com, tab)
	}
	q.client.flushWrite()
	want := tabPayloads(<-wantWire)

	if len(want) != len(p.tabs) {
		t.Fatalf("fixture: %d IF_SETTAB packets, want %d", len(want), len(p.tabs))
	}
	if len(got) != len(want) {
		t.Fatalf("IF_SETTAB packets: got %d, want %d", len(got), len(want))
	}
	for tab := range want {
		if !slices.Equal(got[tab], want[tab]) {
			t.Errorf("tab %d (holds %d): got % x, want % x", tab, p.tabs[tab], got[tab], want[tab])
		}
	}
	if slices.Equal(want[3], want[4]) {
		t.Errorf("fixture: component 0 and no interface encode alike (% x)", want[3])
	}
}

// TestOnReconnect_FlipsAllInvListenerFirstSeenToTrue verifies that
// onReconnect resets FirstSeen=true on every invListener entry so the next
// updateInvs tick re-emits each as UpdateInvFull. NAI-182 B4.
func TestOnReconnect_FlipsAllInvListenerFirstSeenToTrue(t *testing.T) {
	p, cc := newTestPlayer(t)
	s := newTestServer(t)
	p.client.server = s
	p.client.encryptor = io2.New([4]uint32{1, 2, 3, 4})
	go io.Copy(io.Discard, cc)

	p.invListeners = map[int]InventoryListener{
		100: {Com: 100, Type: 0, Source: p.uid, FirstSeen: false},
		101: {Com: 101, Type: 1, Source: p.uid, FirstSeen: false},
		102: {Com: 102, Type: -1, Source: -1, FirstSeen: false},
	}

	onReconnect(s, p)

	for com, l := range p.invListeners {
		if !l.FirstSeen {
			t.Errorf("invListeners[%d].FirstSeen: got false, want true", com)
		}
	}
}

// TestOnReconnect_ResetsMoveSpeedToInstant pins that onReconnect forces
// p.moveSpeed back to MoveSpeedInstant regardless of the pre-reconnect
// value. Mirrors TS Player.onReconnect (Player.ts:556 —
// `this.moveSpeed = MoveSpeed.INSTANT`).
func TestOnReconnect_ResetsMoveSpeedToInstant(t *testing.T) {
	for _, pre := range []MoveSpeed{MoveSpeedStationary, MoveSpeedWalk, MoveSpeedRun} {
		p, cc := newTestPlayer(t)
		s := newTestServer(t)
		p.client.server = s
		p.client.encryptor = io2.New([4]uint32{1, 2, 3, 4})
		go io.Copy(io.Discard, cc)

		p.moveSpeed = pre

		onReconnect(s, p)

		if p.moveSpeed != MoveSpeedInstant {
			t.Errorf("pre=%v: p.moveSpeed: got %v, want MoveSpeedInstant", pre, p.moveSpeed)
		}
	}
}

// TestOnReconnect_DoesNotOrEntityMaskIntoMasks pins TS 244 behaviour:
// onReconnect must NOT set the entitymask bit in p.masks. At 225,
// Player.onReconnect (Player.ts:554) did `this.masks |= this.entitymask`
// for face_entity resync; that line was deleted at 244, and onReconnect
// leaves masks untouched. [rev-244 B3]
func TestOnReconnect_DoesNotOrEntityMaskIntoMasks(t *testing.T) {
	p, cc := newTestPlayer(t)
	s := newTestServer(t)
	p.client.server = s
	p.client.encryptor = io2.New([4]uint32{1, 2, 3, 4})
	go io.Copy(io.Discard, cc)

	// Use a distinctive entitymask bit that onReconnect must not touch.
	p.entitymask = 0x80
	p.masks = 0x01 // pre-existing bit; must not gain the entitymask bit

	onReconnect(s, p)

	if p.masks&0x80 != 0 {
		t.Errorf("p.masks: entitymask bit 0x80 must NOT be set by onReconnect at 244; got 0x%x", p.masks)
	}
}

// TestOnReconnect_DoesNotOrAppearanceMaskIntoMasks pins TS 244 behaviour:
// onReconnect must NOT set MaskAppearance in p.masks. At 225,
// Player.onReconnect (Player.ts:555) did `this.masks |=
// PlayerInfoProt.APPEARANCE`; that line was deleted at 244. Nothing on
// the reconnect path sets the mask: the client is sent the player's cached
// appearance again because its view was cleared (buildArea.clear).
// [rev-244 B3]
func TestOnReconnect_DoesNotOrAppearanceMaskIntoMasks(t *testing.T) {
	p, cc := newTestPlayer(t)
	s := newTestServer(t)
	p.client.server = s
	p.client.encryptor = io2.New([4]uint32{1, 2, 3, 4})
	go io.Copy(io.Discard, cc)

	// Start with masks=0 and entitymask=0 so onReconnect has no bits to
	// set; any appearance bit would come solely from the (k) block.
	p.entitymask = 0
	p.masks = 0

	onReconnect(s, p)

	if p.masks&rsbuf.MaskAppearance != 0 {
		t.Errorf("p.masks: MaskAppearance bit (0x%x) must NOT be set by onReconnect at 244; got 0x%x", rsbuf.MaskAppearance, p.masks)
	}
}

// TestOnReconnect_ClearsWeakQueue pins TS-faithful closeModal() at
// Player.ts:543 — onReconnect calls closeModal() with the default
// `clearWeakQueue=true` (Player.ts:741), so any QueueWeak entries
// outstanding from before the disconnect are dropped on resync.
// Strong queue entries are preserved. player-net-2.
func TestOnReconnect_ClearsWeakQueue(t *testing.T) {
	p, cc := newTestPlayer(t)
	s := newTestServer(t)
	p.client.server = s
	p.client.encryptor = io2.New([4]uint32{1, 2, 3, 4})
	go io.Copy(io.Discard, cc)

	sf := &script.ScriptFile{Name: "stub"}
	p.queue = []playerQueueRequest{
		{Script: sf, Type: script.QueueStrong},
		{Script: sf, Type: script.QueueWeak},
	}

	onReconnect(s, p)

	if got, want := len(p.queue), 1; got != want {
		t.Fatalf("p.queue len after onReconnect: got %d, want %d (weak should be dropped)", got, want)
	}
	if p.queue[0].Type != script.QueueStrong {
		t.Errorf("p.queue[0].Type: got %v, want QueueStrong", p.queue[0].Type)
	}
}
