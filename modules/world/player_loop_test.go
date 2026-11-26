package world

import (
	"encoding/json"
	"io"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"testing"

	io2 "github.com/zsrv/goscape/pkg/io/isaac"
	"github.com/zsrv/goscape/pkg/script"
)

// loopOf is a player loop holding ps, every one with the key of a login
// without a client (127.0.0.1). They share a bucket, so they are processed
// in the order given.
func loopOf(ps ...*Player) playerLoopTable {
	var l playerLoopTable
	for _, p := range ps {
		l.add(playerLoopHeadlessKey, p)
	}
	return l
}

// addToLoop puts ps in the server's player loop the way loopOf does, for
// fixtures that register a player by hand instead of through addPlayer.
func (s *Server) addToLoop(ps ...*Player) {
	for _, p := range ps {
		s.playerLoop.add(playerLoopHeadlessKey, p)
	}
}

// playerLoopExpected is testdata/playerloop/expected.json: what the player
// loop of Engine-TS at this branch's pin does, recorded by running its
// HashTable and Linkable classes and the key derivation of
// World.processLogins under bun. testdata/playerloop/gen.ts is the
// generator and says how to run it.
type playerLoopExpected struct {
	Pin         string `json:"pin"`
	BucketCount int    `json:"bucketCount"`
	Scenarios   []struct {
		Name string `json:"name"`
		// Hidden: in this scenario TS's all() leaves out players that are
		// linked (the key-0 deviation on playerLoopTable.all).
		Hidden bool                 `json:"hidden"`
		Steps  []playerLoopStepJSON `json:"steps"`
	} `json:"scenarios"`
	Addresses []playerLoopLoginJSON `json:"addresses"`
	Headless  playerLoopLoginJSON   `json:"headless"`
}

// playerLoopLoginJSON is what TS made of one login. Outcome is "added"
// (with the BigInt key in decimal and its bucket), "not added" (the address
// took neither arm) or "throws" (BigInt(NaN)).
type playerLoopLoginJSON struct {
	Addr    *string `json:"addr"` // nil: no connected client
	Outcome string  `json:"outcome"`
	Key     string  `json:"key"`
	Bucket  int     `json:"bucket"`
}

type playerLoopStepJSON struct {
	Op   string `json:"op"` // login, logout, pass
	Name string `json:"name"`
	playerLoopLoginJSON
	Logout  []string `json:"logout"`  // pass: the players removed when visited
	Visited []string `json:"visited"` // pass: the players the TS iterator yielded
	Order   []string `json:"order"`   // TS playerLoop.all() after the step
	Linked  []string `json:"linked"`  // the players chained into the buckets after the step
}

func loadPlayerLoopExpected(t *testing.T) playerLoopExpected {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", "playerloop", "expected.json"))
	if err != nil {
		t.Fatal(err)
	}
	var exp playerLoopExpected
	if err := json.Unmarshal(raw, &exp); err != nil {
		t.Fatal(err)
	}
	if exp.BucketCount != playerLoopBuckets {
		t.Fatalf("TS bucket count %d, playerLoopBuckets %d", exp.BucketCount, playerLoopBuckets)
	}
	if exp.Headless.Outcome != "added" || exp.Headless.Key != strconv.FormatInt(playerLoopHeadlessKey, 10) {
		t.Fatalf("TS headless login %+v, playerLoopHeadlessKey %d", exp.Headless, playerLoopHeadlessKey)
	}
	return exp
}

// goLoopKey is the key goscape gives a login TS recorded as l, checked
// against TS's where TS has one. addr is given to playerLoopKey both the way
// a TCP connection reports it (with a port) and bare, the way a forwarded
// WebSocket address arrives.
func goLoopKey(t *testing.T, l playerLoopLoginJSON) int64 {
	t.Helper()
	if l.Addr == nil {
		return playerLoopHeadlessKey
	}
	addr := *l.Addr
	key := playerLoopKey(net.JoinHostPort(addr, "43594"))
	// An address that itself reads as host:port ("1.2.3.4:5678") loses the
	// port to bareHost; every other one must give the same key bare.
	if _, _, err := net.SplitHostPort(addr); err != nil {
		if bare := playerLoopKey(addr); bare != key {
			t.Errorf("playerLoopKey(%q) = %d bare, %d with a port", addr, bare, key)
		}
	}
	var want int64
	switch l.Outcome {
	case "added":
		var err error
		if want, err = strconv.ParseInt(l.Key, 10, 64); err != nil {
			t.Fatal(err)
		}
		if got := int(want & (playerLoopBuckets - 1)); got != l.Bucket {
			t.Errorf("%q: key %d is bucket %d here, %d in TS", addr, want, got, l.Bucket)
		}
	case "not added":
		// DEVIATION on playerLoopKey: TS leaves the player out of the loop.
		want = playerLoopHeadlessKey
	case "throws":
		// DEVIATION on playerLoopKey: TS exits.
		want = 0
	default:
		t.Fatalf("%q: unknown outcome %q", addr, l.Outcome)
	}
	if key != want {
		t.Errorf("playerLoopKey(%q) = %d, want %d (TS: %s)", addr, key, want, l.Outcome)
	}
	return key
}

// TestPlayerLoop_OrderMatchesTS replays the login / logout scenarios of
// expected.json against playerLoopTable and compares the iteration order
// after every step with TS's.
//
// Where TS's all() hides linked players behind a key-0 one (scenario
// "key 0"), goscape's order is the full chain; that is the only scenario
// allowed to differ, and it must.
func TestPlayerLoop_OrderMatchesTS(t *testing.T) {
	exp := loadPlayerLoopExpected(t)
	for _, sc := range exp.Scenarios {
		t.Run(sc.Name, func(t *testing.T) {
			var l playerLoopTable
			players := map[string]*Player{}
			names := func(ps []*Player) []string {
				out := []string{}
				for _, p := range ps {
					out = append(out, p.username)
				}
				return out
			}
			differed := false
			for i, st := range sc.Steps {
				switch st.Op {
				case "login":
					if st.Outcome != "added" {
						t.Fatalf("step %d: scenario logins must be ones TS adds, got %q", i, st.Outcome)
					}
					p := &Player{username: st.Name}
					players[st.Name] = p
					l.add(goLoopKey(t, st.playerLoopLoginJSON), p)
				case "logout":
					l.unlink(players[st.Name])
				case "pass":
					// What every pass that removes players does: iterate a
					// snapshot (Server.snapshotPlayers), unlink while
					// visiting.
					var visited []*Player
					for _, p := range l.appendAll(nil) {
						visited = append(visited, p)
						if slices.Contains(st.Logout, p.username) {
							l.unlink(p)
						}
					}
					if got := names(visited); !slices.Equal(got, st.Visited) {
						t.Errorf("step %d (pass): visited %v, TS %v", i, got, st.Visited)
					}
				default:
					t.Fatalf("step %d: unknown op %q", i, st.Op)
				}

				got := names(slices.Collect(l.all()))
				if !slices.Equal(got, st.Linked) {
					t.Errorf("step %d (%s %s): order %v, TS has linked %v", i, st.Op, st.Name, got, st.Linked)
				}
				if !slices.Equal(got, names(l.appendAll(nil))) {
					t.Errorf("step %d: all() and appendAll disagree", i)
				}
				if l.len() != len(st.Linked) {
					t.Errorf("step %d: len %d, want %d", i, l.len(), len(st.Linked))
				}
				if !slices.Equal(st.Order, st.Linked) {
					differed = true
					if !sc.Hidden {
						t.Errorf("step %d: TS order %v differs from its chain %v in a scenario not marked hidden", i, st.Order, st.Linked)
					}
				}
			}
			if differed != (sc.Name == "key 0") {
				t.Errorf("TS hides linked players in this scenario: %v; only the key-0 scenario may (and must)", differed)
			}
		})
	}
}

// TestPlayerLoopKey_MatchesTS compares playerLoopKey with the key TS derives
// for each address in expected.json, and pins what goscape does for the
// addresses TS has no key for (the two deviations on playerLoopKey).
func TestPlayerLoopKey_MatchesTS(t *testing.T) {
	exp := loadPlayerLoopExpected(t)
	outcomes := map[string]int{}
	for _, a := range exp.Addresses {
		goLoopKey(t, a)
		outcomes[a.Outcome]++
	}
	for _, o := range []string{"added", "not added", "throws"} {
		if outcomes[o] == 0 {
			t.Errorf("expected.json has no address with outcome %q", o)
		}
	}
}

// addrConn is a connection that reports the given peer address.
type addrConn struct {
	net.Conn
	remote string
}

type addrConnAddr string

func (a addrConnAddr) Network() string { return "tcp" }
func (a addrConnAddr) String() string  { return string(a) }

func (c addrConn) RemoteAddr() net.Addr { return addrConnAddr(c.remote) }

// newLoginFrom is a player ready for Server.addPlayer whose client reports
// remoteAddr as its peer.
func newLoginFrom(t *testing.T, s *Server, name, remoteAddr string) *Player {
	t.Helper()
	p, cc := newTestPlayer(t)
	go io.Copy(io.Discard, cc)
	p.client.server = s
	p.client.encryptor = io2.New([4]uint32{1, 2, 3, 4})
	p.client.conn = addrConn{Conn: p.client.conn, remote: remoteAddr}
	p.username, p.session = name, name
	p.active = false
	return p
}

// TestAddPlayer_LoopKeyFromClient pins which key a login gets (TS
// World.ts:902-932 @e1dea19f): the client's address when it is connected,
// 127.0.0.1 when it is not — whatever the closed socket's address was.
func TestAddPlayer_LoopKeyFromClient(t *testing.T) {
	for _, tc := range []struct {
		name         string
		addr         string
		disconnected bool
		wantBucket   int
	}{
		{"IPv4, last octet 7", "10.0.0.7:50000", false, 7},
		{"IPv4, last octet 18", "192.168.1.18:50000", false, 2},
		{"IPv6, third group a4", "[2001:db8:a4::1]:50000", false, 4},
		{"forwarded WebSocket address, no port", "10.0.0.5", false, 5},
		{"socket closed before the login was processed", "10.0.0.7:50000", true, 1},
		{"no address (DEVIATION: TS does not add the player)", "pipe", false, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newTestServer(t)
			p := newLoginFrom(t, s, "ann", tc.addr)
			if tc.disconnected {
				p.client.disconnected.Store(true)
			}
			if err := s.addPlayer(p); err != nil {
				t.Fatal(err)
			}
			if got := p.loopBucket - 1; got != tc.wantBucket {
				t.Errorf("bucket %d, want %d", got, tc.wantBucket)
			}
			if got := slices.Collect(s.playerLoop.all()); len(got) != 1 || got[0] != p {
				t.Errorf("player loop holds %d players, want the one added", len(got))
			}
		})
	}

	t.Run("no client at all", func(t *testing.T) {
		s := newTestServer(t)
		if got := s.loginLoopKey(&Player{}); got != playerLoopHeadlessKey {
			t.Errorf("key %d, want %d", got, playerLoopHeadlessKey)
		}
	})
}

// TestPlayerPasses_BucketOrderNotLoginOrder logs two players in so that
// their order in the player loop is the reverse of their login (and slot)
// order — expected.json's "bucket order is the reverse of login order" —
// and checks that the passes visit them in loop order: the player turn
// (TS World.processPlayers, World.ts:706), the snapshot every tick pass
// iterates, the session-log check-in (World.ts:429), the username and
// hash64 lookups (World.ts:1677, 1693). Then one of them logs out and back
// in, which moves them behind the other.
func TestPlayerPasses_BucketOrderNotLoginOrder(t *testing.T) {
	exp := loadPlayerLoopExpected(t)
	var want []string
	for _, sc := range exp.Scenarios {
		if sc.Name == "bucket order is the reverse of login order" {
			st := sc.Steps[len(sc.Steps)-1]
			if *sc.Steps[0].Addr != "10.0.0.7" || *sc.Steps[1].Addr != "10.0.0.2" {
				t.Fatalf("scenario addresses changed: %q, %q", *sc.Steps[0].Addr, *sc.Steps[1].Addr)
			}
			want = st.Order
		}
	}
	if !slices.Equal(want, []string{"second", "first"}) {
		t.Fatalf("TS order for the scenario: %v", want)
	}

	s := newTestServer(t)
	rec := installRecordingBridges(s)
	s.scriptProvider = script.NewProvider()
	s.scriptProvider.RegisterAt(30, buildGreetScript(30, "x"))
	s.configsView = serverConfigsView{s: s}
	s.invLookup = invLookupView{s: s}
	s.npcLookup = serverNpcLookup{s: s}
	var turns []string
	s.runScriptFn = func(_ *script.ScriptFile, self script.ActivePlayer, _ any, _ script.ServerTriggerType, _ bool, _ []int, _ []string) {
		turns = append(turns, self.(*Player).username)
	}

	login := func(name, addr string) *Player {
		p := newLoginFrom(t, s, name, addr)
		if err := s.addPlayer(p); err != nil {
			t.Fatal(err)
		}
		p.SetTimer(30, 1, nil, nil, script.TimerSoft)
		return p
	}
	first := login("first", "10.0.0.7:50001")
	second := login("second", "10.0.0.2:50002")
	if first.slot != 1 || second.slot != 2 {
		t.Fatalf("slots %d, %d: want 1, 2 (login order)", first.slot, second.slot)
	}

	check := func(when string, want []string) {
		t.Helper()
		names := func(ps []*Player) []string {
			var out []string
			for _, p := range ps {
				out = append(out, p.username)
			}
			return out
		}
		if got := names(s.snapshotPlayers()); !slices.Equal(got, want) {
			t.Errorf("%s: snapshotPlayers %v, want %v", when, got, want)
		}

		turns = nil
		s.currentTick += 5
		s.processPlayers()
		if !slices.Equal(turns, want) {
			t.Errorf("%s: player turns %v, want %v", when, turns, want)
		}

		rec.submittedSessionLogs = nil
		tick := s.currentTick
		s.currentTick = PlayerCoordLogRate
		s.processSessionLogs()
		s.currentTick = tick
		var checkIns []string
		for _, batch := range rec.submittedSessionLogs {
			for _, e := range batch {
				if e.Event == "Server check in" {
					checkIns = append(checkIns, e.SessionUUID)
				}
			}
		}
		if !slices.Equal(checkIns, want) {
			t.Errorf("%s: session-log check-ins %v, want %v", when, checkIns, want)
		}
	}
	check("after both logins", want)

	// Two players under one name cannot be in the world, but the lookups
	// return the first match in loop order; give both the same name for a
	// moment to see which that is.
	first.username37, second.username37 = 77, 77
	if got := s.LookupPlayerByHash64(77); got != script.ActivePlayer(second) {
		t.Errorf("LookupPlayerByHash64 returned %v, want the first in loop order (second)", got.(*Player).username)
	}
	if got := s.lookupPlayerByUsername37(77); got != second {
		t.Errorf("lookupPlayerByUsername37 returned %v, want the first in loop order (second)", got.username)
	}
	first.username37, second.username37 = 1, 2

	// second logs out and back in from the same address: same bucket as
	// before, but first is in a later bucket, so nothing changes...
	s.removePlayerInternal(second)
	check("second logged out", []string{"first"})
	second = login("second", "10.0.0.2:50003")
	check("second back", []string{"second", "first"})

	// ...and when first comes back from an address in second's bucket, it
	// is behind second there although it holds the lower slot.
	s.removePlayerInternal(first)
	first = login("first", "10.0.0.10:50004")
	if first.slot != 1 || second.slot != 2 {
		t.Fatalf("slots %d, %d: want 1, 2", first.slot, second.slot)
	}
	check("first back in second's bucket", []string{"second", "first"})

	// Slot lookups are untouched by any of it.
	if s.LookupPlayerBySlot(1) != first || s.LookupPlayerBySlot(2) != second {
		t.Error("slot lookup does not return the player holding the slot")
	}
	if got := s.LookupPlayerByUID(first.uid); got != script.ActivePlayer(first) {
		t.Error("LookupPlayerByUID(first.uid) did not return first")
	}
	if got := s.LookupPlayerByUsername("second"); got != second {
		t.Error("LookupPlayerByUsername(second) did not return second")
	}
}

// TestProcessLogouts_WholeBucketLeavesInOnePass pins that a pass which
// removes the players it visits still visits every one of them: three
// players in one bucket and one in another all log out in the same
// processLogouts (TS World.ts:751-800 removes the player being visited;
// its iterator has already read `next`).
func TestProcessLogouts_WholeBucketLeavesInOnePass(t *testing.T) {
	s := newTestServer(t)
	var ps []*Player
	for i, addr := range []string{"10.0.0.1:1", "10.0.0.9:1", "10.0.0.17:1", "10.0.0.4:1"} {
		p := newLoginFrom(t, s, "p"+strconv.Itoa(i), addr)
		if err := s.addPlayer(p); err != nil {
			t.Fatal(err)
		}
		p.loggingOut = true
		ps = append(ps, p)
	}
	if got := s.playerLoop.len(); got != 4 {
		t.Fatalf("players in the loop: %d, want 4", got)
	}

	s.processLogouts()

	if got := s.playerLoop.len(); got != 0 {
		t.Errorf("players left in the loop after one processLogouts: %d, want 0", got)
	}
	for _, p := range ps {
		if s.registered(p) || p.loopBucket != 0 {
			t.Errorf("%s is still in the world", p.username)
		}
	}
}
