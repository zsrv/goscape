package world

import (
	"strings"
	"testing"

	io2 "github.com/zsrv/goscape/pkg/io/isaac"
)

// TestMessageGame_LengthByte pins DEVIATION MSG-D1: a text that does not fit
// MESSAGE_GAME's one-byte length is cut to the 254 characters that do, and
// the packet behind it is still read as a packet. Engine-TS sends the length
// modulo 256 and the whole text.
func TestMessageGame_LengthByte(t *testing.T) {
	for _, n := range []int{0, 253, 254, 255, 256, 300, 600} {
		s := newTestServer(t)
		p, cc := newTestPlayer(t)
		p.client.server = s
		seed := [4]uint32{1, 2, 3, 4}
		p.client.encryptor = io2.New(seed)
		received := drainConn(t, cc)
		text := strings.Repeat("x", n)
		p.MessageGame(text)
		p.MessageGame("next")
		p.client.flushWrite()

		pkts := decodeGameStream(t, <-received, seed)
		if len(pkts) != 2 {
			t.Fatalf("%d characters: %d packets, want 2", n, len(pkts))
		}
		if got, want := string(pkts[0].payload), text[:min(n, 254)]+"\n"; got != want {
			t.Errorf("%d characters: payload of %d bytes, want %d", n, len(got), len(want))
		}
		if got := string(pkts[1].payload); got != "next\n" {
			t.Errorf("%d characters: the next packet is %q", n, got)
		}
	}
}
