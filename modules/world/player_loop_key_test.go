package world

import (
	"math/big"
	"net"
	"testing"
)

// TestPlayerLoopKey_JSParseIntRules pins the player-loop key against the TS
// derivation in World.processLogins (World.ts:910-927 @1d25566c), which
// feeds each part of the address through JS parseInt: a numeric PREFIX is
// taken ("7abc" is 7), leading whitespace and a 0x form are accepted, and a
// part with no number is NaN (0 after the bit operations). Expected keys
// were produced by running that code under bun; an IPv6 key is a BigInt of
// up to 128 bits, of which goscape keeps the low 64 — the bucket is the low
// three bits either way.
func TestPlayerLoopKey_JSParseIntRules(t *testing.T) {
	for _, tc := range []struct{ addr, want string }{
		{"10.0.0.7", "167772167"},
		{"192.168.1.200", "3232235976"},
		{"255.255.255.255", "4294967295"},
		{"10.0.0.7abc", "167772167"},
		{"0x10.0.0.1", "268435457"},
		{" 7.0.0.1", "117440513"},
		{"10.0.0", "167772160"},
		{"a.b.c.d", "0"},
		{"1.2.3.4.5", "16909060"},
		{"::1", "1"},
		{"fe80::3", "338288524927261089654018896841347694595"},
		{"fe80::3%eth0", "338288524927261089654018896841347694595"},
		{"2001:db8::1fz:1", "42540766411282592856903984951655858177"},
		{"::ffff:0:1", "281470681743361"},
	} {
		want, _ := new(big.Int).SetString(tc.want, 10)
		low := new(big.Int).And(want, new(big.Int).SetUint64(^uint64(0))).Uint64()
		if got := playerLoopKey(tc.addr); got != low {
			t.Errorf("playerLoopKey(%q) = %d, want %d (low 64 bits of %s)", tc.addr, got, low, tc.want)
		}
	}

	// DEVIATION: a group with no hex prefix makes TS throw (BigInt(NaN))
	// inside World.cycle, which removes every player and exits. goscape
	// counts the group as 0.
	if got := playerLoopKey("2001:db8:zz::1"); got != playerLoopKey("2001:db8:0::1") {
		t.Errorf("a non-hex group must count as 0; got key %d", got)
	}
}

// addrConn is a net.Conn that reports a chosen remote address.
type addrConn struct {
	net.Conn
	remote string
}

func (c addrConn) RemoteAddr() net.Addr { return addrString(c.remote) }

type addrString string

func (a addrString) Network() string { return "tcp" }
func (a addrString) String() string  { return string(a) }

// TestAddPlayer_DisconnectedClientGetsTheHeadlessKey pins the gate around
// the address-derived key: TS uses the address only `if
// (isClientConnected(player))` (World.ts:893 @1d25566c) and otherwise adds
// the player under 127.0.0.1's key (bucket 1). A login whose socket has
// already closed when processLogins reaches it is such a player.
func TestAddPlayer_DisconnectedClientGetsTheHeadlessKey(t *testing.T) {
	const addr = "10.0.0.6:43594" // bucket 6
	headlessBucket := int(playerLoopHeadlessKey & (playerLoopBuckets - 1))

	bucketFor := func(disconnect bool) int {
		s := newTestServer(t)
		p, _ := newTestPlayer(t)
		p.client.server = s
		p.client.conn = addrConn{Conn: p.client.conn, remote: addr}
		if disconnect {
			p.client.closeConn() // the socket is gone before the tick registers the player
		}
		if err := s.addPlayer(p); err != nil {
			t.Fatalf("addPlayer: %v", err)
		}
		return p.loopBucket - 1
	}

	if got := bucketFor(false); got != 6 {
		t.Errorf("connected client from %s: bucket %d, want 6", addr, got)
	}
	if got := bucketFor(true); got != headlessBucket {
		t.Errorf("disconnected client: bucket %d, want the headless bucket %d", got, headlessBucket)
	}
}
