package world

import (
	"net"
	"slices"
	"testing"
)

// TS EntityList.ts:6-115 / PlayerList (244 pin).
func TestPlayerListAllocation(t *testing.T) {
	mk := func() *playerList { return newPlayerList(2048) }
	pl := func() *Player { return &Player{} }

	t.Run("round-robin resumes after lastUsedIndex", func(t *testing.T) {
		l := mk()
		l.set(5, pl())
		if got := l.next(); got != 6 { // EntityList.ts:22-28
			t.Fatalf("next() = %d, want 6", got)
		}
	})
	t.Run("wraparound floors at indexPadding 1, never pid 0", func(t *testing.T) {
		l := mk()
		for pid := 1; pid < 2048; pid++ {
			l.set(pid, pl())
		}
		l.remove(3)
		l.set(2047, pl())              // lastUsedIndex = 2047 → forward scan empty
		if got := l.next(); got != 3 { // EntityList.ts:29-33 wrap from indexPadding
			t.Fatalf("next() = %d, want 3", got)
		}
	})
	t.Run("full list returns -1", func(t *testing.T) {
		l := mk()
		for pid := range 2048 {
			l.set(pid, pl())
		}
		if got := l.next(); got != -1 { // TS throws (EntityList.ts:34); Go -1
			t.Fatalf("next() = %d, want -1", got)
		}
	})
	t.Run("priority window scans [start, start+100)", func(t *testing.T) {
		l := mk()
		l.set(300, pl())
		if got := l.nextPriority(300); got != 301 { // EntityList.ts:100-114
			t.Fatalf("nextPriority(300) = %d, want 301", got)
		}
	})
	t.Run("priority start 0 skips pid 0 (init quirk)", func(t *testing.T) {
		l := mk()
		if got := l.nextPriority(0); got != 1 { // EntityList.ts:103-105
			t.Fatalf("nextPriority(0) = %d, want 1", got)
		}
	})
	t.Run("priority window exhausted falls back to round-robin default start", func(t *testing.T) {
		l := mk()
		for pid := 300; pid < 400; pid++ {
			l.set(pid, pl())
		}
		l.set(7, pl())                            // lastUsedIndex = 7
		if got := l.nextPriority(300); got != 8 { // super.next() w/ DEFAULT start (EntityList.ts:113)
			t.Fatalf("nextPriority(300) = %d, want 8", got)
		}
	})
	t.Run("iteration in pid order; count tracks set/remove", func(t *testing.T) {
		l := mk()
		a, b, c := pl(), pl(), pl()
		l.set(900, a)
		l.set(4, b)
		l.set(2000, c)
		var got []*Player
		for p := range l.all() { // EntityList.ts:37-48 — id order, not insertion
			got = append(got, p)
		}
		if !slices.Equal(got, []*Player{b, a, c}) {
			t.Fatalf("iteration order wrong: %v", got)
		}
		l.remove(4)
		if l.count.Load() != 2 || l.get(4) != nil || l.get(900) != a {
			t.Fatalf("count/get after remove: count=%d", l.count.Load())
		}
	})
}

// TS World.getNextPid (World.ts:1758-1773): IP-derived priority start.
func TestGetNextPidStartDerivation(t *testing.T) {
	cases := []struct {
		addr string
		want int
	}{
		{"203.0.113.47:5000", 700},  // IPv4: (47 % 20) * 100
		{"10.0.0.0:1", 1},           // IPv4 start 0 → init quirk → pid 1
		{"[2001:db8:a1::1]:5", 100}, // IPv6: (0xa1 % 20) * 100 = (161%20)*100
		{"", 1},                     // no addr → plain next() (fresh list → 1)
	}
	for _, c := range cases {
		l := newPlayerList(2048) // fresh empty list per case
		if got := getNextPid(l, c.addr); got != c.want {
			t.Errorf("getNextPid(%q) = %d, want %d", c.addr, got, c.want)
		}
	}
}

// TestPlayerList_Pid2047IsNeverAllocated pins the size of the production
// player list to TS `new PlayerList(Environment.NODE_MAX_PLAYERS)` with the
// default 2047 (Environment.ts:58, World.ts:116,170 @9aadcec4): the pids are
// 1..2046, and 2047 — the PLAYER_INFO terminator — is never handed out, by
// the round-robin scan or by the address-derived window.
func TestPlayerList_Pid2047IsNeverAllocated(t *testing.T) {
	for _, setting := range []int{0, 2047, 2048, 5000} {
		if got := playerListSize(setting); got != 2047 {
			t.Errorf("playerListSize(%d) = %d, want 2047", setting, got)
		}
	}
	if got := playerListSize(500); got != 500 {
		t.Errorf("playerListSize(500) = %d, want 500 (node_max_players below the limit is honoured)", got)
	}

	l := newPlayerList(playerListSize(2047))
	seen := map[int]bool{}
	for {
		pid := l.next()
		if pid == -1 {
			break
		}
		if pid < 1 || pid > 2046 {
			t.Fatalf("next() handed out pid %d; pids are 1..2046", pid)
		}
		seen[pid] = true
		l.set(pid, &Player{})
	}
	if len(seen) != 2046 {
		t.Errorf("allocated %d pids, want 2046", len(seen))
	}

	// The address-derived window that reaches furthest: octet 19 gives
	// start 1900, so the window is 1900..1999; a full window falls back to
	// the scan. Neither may return 2047 on an otherwise full list.
	l = newPlayerList(playerListSize(2047))
	for pid := 1; pid <= 2046; pid++ {
		l.set(pid, &Player{})
	}
	if got := getNextPid(l, "10.0.0.19:1234"); got != -1 {
		t.Errorf("getNextPid on a full list = %d, want -1 (world full)", got)
	}
}

// TestGetNextPid_JSParseIntRules pins the address-derived pid window
// against TS World.getNextPid (World.ts:1758-1774 @9aadcec4), which works on
// the raw address string with JS parseInt: octets[3] (not the last part), a
// numeric PREFIX, leading whitespace, a 0x form, a sign; `%` with the sign
// of the dividend; and a NaN or out-of-range start that finds no window and
// leaves the plain round-robin to answer.
//
// Every expected pid was produced by running that method, lifted verbatim
// together with EntityList.ts, under bun: `empty` on a fresh list (the
// round-robin answer is 1), `busy` on a list holding pids 1-5 and 700-702
// with 702 set last (the round-robin answer is 703).
//
// "10.0.0.-5" and "2001:db8:-5:4::1" are the cases that mattered: goscape
// indexed the list at -500 and panicked on the tick goroutine.
func TestGetNextPid_JSParseIntRules(t *testing.T) {
	for _, tc := range []struct {
		addr        string
		empty, busy int
	}{
		{"10.0.0.7", 700, 703},
		{"10.0.0.19", 1900, 1900},
		{"10.0.0.20", 1, 6},
		{"10.0.0.255", 1500, 1500},
		{"10.0.0.0", 1, 6},
		{"10.0.0.7abc", 700, 703},
		{"10.0.0. 7", 700, 703},
		{"10.0.0.0x10", 1600, 1600},
		{"10.0.0.abc", 1, 703},
		{"10.0.0.-5", 1, 703},
		{"10.0.0.-0", 1, 6},
		{"10.0.0.", 1, 703},
		{"1.2.3", 1, 703},
		{"1.2.3.4.5", 400, 400},
		{"::ffff:1.2.3.4", 400, 400},
		{"10.0.0.99999999999999999999", 1, 6},
		{"10.0.0.7:5000", 700, 703},
		{"::1", 100, 100},
		{"fe80::1", 100, 100},
		{"2001:db8:13:4::1", 1900, 1900},
		{"2001:db8:1fz:4::1", 1100, 1100},
		{"2001:db8:zz:4::1", 1, 703},
		{"2001:db8:-5:4::1", 1, 703},
		{"a:b", 1, 703},
		{"a::", 1, 703},
		{"unknown", 1, 703},
		{"", 1, 703},
	} {
		if got := getNextPid(newPlayerList(2047), tc.addr); got != tc.empty {
			t.Errorf("getNextPid(%q) on an empty list = %d, want %d", tc.addr, got, tc.empty)
		}
		l := newPlayerList(2047)
		for _, pid := range []int{1, 2, 3, 4, 5, 700, 701, 702} {
			l.set(pid, &Player{})
		}
		if got := getNextPid(l, tc.addr); got != tc.busy {
			t.Errorf("getNextPid(%q) on the busy list = %d, want %d", tc.addr, got, tc.busy)
		}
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

// TestAddPlayer_DisconnectedClientGetsTheRoundRobinPid pins the gate around
// the address-derived window: TS passes the client to getNextPid only when
// `isClientConnected(player)` (World.ts:924 @9aadcec4) and otherwise takes
// the plain round-robin pid. A login whose socket has already closed when
// processLogins reaches it is such a player.
func TestAddPlayer_DisconnectedClientGetsTheRoundRobinPid(t *testing.T) {
	const addr = "10.0.0.6:43594" // window 600

	pidFor := func(disconnect bool) int {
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
		return p.pid
	}

	if got := pidFor(false); got != 600 {
		t.Errorf("connected client from %s: pid %d, want 600", addr, got)
	}
	if got := pidFor(true); got != 1 {
		t.Errorf("disconnected client: pid %d, want 1 (plain round-robin on an empty world)", got)
	}
}
