package world

import (
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"testing"
)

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
		// linked (the key-0 deviation on playerLoopKey).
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
	if exp.Pin != "2e3bcf43" {
		t.Fatalf("expected.json was generated at %s, this branch is pinned to 2e3bcf43", exp.Pin)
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
	// An address that itself reads as host:port ("1.2.3.4:5678", "1:2")
	// loses the port to splitHostPort; every other one must give the same
	// key bare.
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

// TestPlayerLoopKey_MatchesTS compares playerLoopKey with the key TS derives
// for each address in expected.json (World.ts:902-913 @2e3bcf43) — JS
// parseInt's rules for every part: a numeric PREFIX is taken, leading
// whitespace and a 0x form are accepted, a part with no number is NaN — and
// pins what goscape does for the addresses TS has no key for (the two
// "addresses TS does not survive" deviations on playerLoopKey).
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

// TestPlayerLoop_OrderMatchesTS replays the login / logout scenarios of
// expected.json against playerList and compares the iteration order after
// every step with TS's.
//
// Where TS's all() hides linked players behind a key-0 one (scenario
// "key 0"), goscape's order is the full chain; that is the only scenario
// allowed to differ, and it must.
func TestPlayerLoop_OrderMatchesTS(t *testing.T) {
	exp := loadPlayerLoopExpected(t)
	for _, sc := range exp.Scenarios {
		t.Run(sc.Name, func(t *testing.T) {
			l := newPlayerList(2048)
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
					l.add(l.nextSlot(), goLoopKey(t, st.playerLoopLoginJSON), p)
				case "logout":
					l.remove(players[st.Name])
				case "pass":
					// What every pass that removes players does: iterate a
					// snapshot (Server.snapshotPlayers), remove while
					// visiting.
					var visited []*Player
					for _, p := range slices.Collect(l.all()) {
						visited = append(visited, p)
						if slices.Contains(st.Logout, p.username) {
							l.remove(p)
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
				if int(l.count.Load()) != len(st.Linked) {
					t.Errorf("step %d: count %d, want %d", i, l.count.Load(), len(st.Linked))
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

// addrConn is a net.Conn that reports a chosen remote address.
type addrConn struct {
	net.Conn
	remote string
}

func (c addrConn) RemoteAddr() net.Addr { return addrString(c.remote) }

type addrString string

func (a addrString) Network() string { return "tcp" }
func (a addrString) String() string  { return string(a) }

// TestAddPlayer_LoopKeyFromClient pins which key a login gets (TS
// World.ts:885-917 @2e3bcf43): the client's address `if
// (isClientConnected(player))`, 127.0.0.1 when it is not — whatever the
// closed socket's address was. A login whose socket has already closed when
// processLogins reaches it is such a player; goscape used the address
// whenever a conn object existed.
func TestAddPlayer_LoopKeyFromClient(t *testing.T) {
	headlessBucket := int(playerLoopHeadlessKey & (playerLoopBuckets - 1))
	for _, tc := range []struct {
		name         string
		addr         string
		disconnected bool
		wantBucket   int
	}{
		{"IPv4, last octet 6", "10.0.0.6:43594", false, 6},
		{"IPv4, last octet 18", "192.168.1.18:50000", false, 2},
		{"IPv6, third group a4", "[2001:db8:a4::1]:50000", false, 4},
		{"forwarded WebSocket address, no port", "10.0.0.5", false, 5},
		{"socket closed before the login was processed", "10.0.0.6:43594", true, headlessBucket},
		{"no address (DEVIATION: TS does not add the player)", "pipe", false, headlessBucket},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newTestServer(t)
			p, _ := newTestPlayer(t)
			p.client.server = s
			p.client.conn = addrConn{Conn: p.client.conn, remote: tc.addr}
			if tc.disconnected {
				p.client.closeConn() // the socket is gone before the tick registers the player
			}
			if err := s.addPlayer(p); err != nil {
				t.Fatalf("addPlayer: %v", err)
			}
			if got := p.loopBucket - 1; got != tc.wantBucket {
				t.Errorf("bucket %d, want %d", got, tc.wantBucket)
			}
			if got := slices.Collect(s.players.all()); len(got) != 1 || got[0] != p {
				t.Errorf("player loop holds %d players, want the one added", len(got))
			}
		})
	}
}
