package world

import (
	"iter"
	"math"
	"net"
	"slices"
	"strings"
	"sync/atomic"

	"github.com/zsrv/goscape/pkg/util/jsnum"
)

// playerList ports the rev-254 World player containers (TS World.ts:145-148
// @2e3bcf43, introduced upstream in a8186b95 "refactor: Replaced PlayerList
// with HashTable<Player>"):
//
//		// the server processes players in the underlying bucket-order (key fragment + insertion order)
//		readonly playerLoop: HashTable<Player> = new HashTable(8);
//		// the client and server communicate via player "slots," separate from processing
//		readonly players: Player[] = new Array(2048);
//
//	  - entities is the protocol slot array (TS `players`). "Slot" is the
//	    wire identity — player info, UPDATE_PID, hint arrows, OP_PLAYER
//	    input — and says nothing about processing order.
//	  - buckets is the processing loop (TS `playerLoop`), keyed by client
//	    IP. Per-tick passes iterate bucket 0..7 in ascending order, each
//	    bucket in insertion (login) order, so processing order is
//	    IP-influenced and independent of slot numbers (TS HashTable.ts).
//
// Go representation: TS chains players through the intrusive Linkable
// next/prev fields with one sentinel per bucket; the Go port keeps a
// slice per bucket (append = TS tail-insert, slices.Delete = unlink).
// Membership is tracked via Player.loopBucket instead of Linkable.prev.
// Observable contract — bucket selection, in-bucket order, removal and
// re-add semantics — is identical.
type playerList struct {
	entities []*Player                    // slot → player; TS World.players
	buckets  [playerLoopBuckets][]*Player // TS World.playerLoop (HashTable(8))
	// count caches the occupied-slot total. TS getTotalPlayers
	// (World.ts:1691-1702) recounts slots 1..2046 on every call, with a
	// "todo: could cache this, or increment/decrement on add/remove"
	// note; the cached value is identical. Atomic because connection
	// goroutines read it (handleLogin's NodeMaxConnected gate) while
	// the tick goroutine mutates, and tick-side readers can sit inside
	// playersMu critical sections (an RLock there would self-deadlock).
	count atomic.Int32
}

// playerLoopBuckets mirrors `new HashTable(8)` (TS World.ts:146). The
// bucket index is key & (playerLoopBuckets - 1) (TS HashTable.ts:35).
const playerLoopBuckets = 8

// playerLoopHeadlessKey is the loop key of a login whose client is not
// connected: `this.playerLoop.add(2130706433n, player)`, 127.0.0.1 (TS
// World.ts:914-917 @2e3bcf43).
const playerLoopHeadlessKey int64 = 2130706433

func newPlayerList(size int) *playerList {
	return &playerList{entities: make([]*Player, size)}
}

func (l *playerList) get(slot int) *Player {
	if slot < 0 || slot >= len(l.entities) {
		return nil
	}
	return l.entities[slot]
}

// nextSlot ports TS World.getNextPlayerSlot (World.ts:1634-1642): linear
// scan for the lowest free slot in [1, 2046]. Slot 0 is never allocated
// and neither is the final slot — TS scans `1 <= i < 2047` against the
// 2048-entry array. Returns -1 when the world is full (TS returns -1;
// the caller rejects the login with the world-full reply). Unlike the
// rev-244 PlayerList there is no round-robin resume and no IP-derived
// priority window: a freed low slot is reused by the very next login.
func (l *playerList) nextSlot() int {
	for slot := 1; slot < len(l.entities)-1; slot++ {
		if l.entities[slot] == nil {
			return slot
		}
	}
	return -1
}

// add inserts p at slot and appends it to the playerLoop bucket derived
// from key. Mirrors the TS login sequence (World.ts:902-921):
// playerLoop.add(key, player), players[slot] = player, player.slot =
// slot (the World.ts:921 assignment is folded in here so the
// remove-by-player slot lookup is always coherent). TS HashTable.add
// unlinks an already-linked value before appending it at the bucket
// tail (HashTable.ts:30-43); add replicates both behaviors.
func (l *playerList) add(slot int, key int64, p *Player) {
	if l.entities[slot] == nil {
		l.count.Add(1)
	}
	l.entities[slot] = p
	p.slot = slot
	l.loopUnlink(p)
	b := int(key & (playerLoopBuckets - 1))
	l.buckets[b] = append(l.buckets[b], p)
	p.loopBucket = b + 1
}

// set is add with the headless 127.0.0.1 loop key (TS World.ts:914-917).
// Production logins go through Server.addPlayer → add with the
// client-derived key; set is the shorthand used by tests and matches
// the no-client login path exactly.
func (l *playerList) set(slot int, p *Player) {
	l.add(slot, playerLoopHeadlessKey, p)
}

// remove clears p's slot and unlinks it from its playerLoop bucket.
// TS World.removePlayer (World.ts:1586-1589): `delete this.players[slot]`
// followed by `player.unlink()`.
func (l *playerList) remove(p *Player) {
	if p == nil {
		return
	}
	if p.slot >= 0 && p.slot < len(l.entities) && l.entities[p.slot] == p {
		l.entities[p.slot] = nil
		l.count.Add(-1)
	}
	l.loopUnlink(p)
}

// loopUnlink removes p from its playerLoop bucket, if linked. Ports TS
// Linkable.unlink (Linkable.ts:6-15); no-op when not linked, like the
// TS prev == null guard.
func (l *playerList) loopUnlink(p *Player) {
	if p.loopBucket == 0 {
		return
	}
	b := p.loopBucket - 1
	if i := slices.Index(l.buckets[b], p); i >= 0 {
		l.buckets[b] = slices.Delete(l.buckets[b], i, i+1)
	}
	p.loopBucket = 0
}

// all iterates the playerLoop: buckets in ascending index order, each
// bucket in insertion (login) order. This is the per-tick processing
// order at the 254 pin (TS HashTable.all, HashTable.ts:49-60) — NOT
// slot order. Callers that remove players mid-pass must snapshot first
// (snapshotPlayers), the same invariant as before; the TS iterator
// instead pre-reads node.next before yielding.
func (l *playerList) all() iter.Seq[*Player] {
	return func(yield func(*Player) bool) {
		for b := range l.buckets {
			for _, p := range l.buckets[b] {
				if !yield(p) {
					return
				}
			}
		}
	}
}

// splitHostPort wraps net.SplitHostPort and tolerates a missing port by
// returning the input as the host unchanged.
func splitHostPort(addr string) (host, port string) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return addr, ""
	}
	return host, port
}

// playerLoopKey is the key TS World.processLogins derives from a connected
// client's address (World.ts:902-913 @2e3bcf43):
//
//	const remote = player.client.remoteAddress;
//	if (remote.indexOf('.') !== -1) {
//	    // IPv4 - last octet determines the bucket
//	    const octets = remote.split('.');
//	    const bucket = (parseInt(octets[0]) << 24) | (parseInt(octets[1]) << 16) | (parseInt(octets[2]) << 8) | parseInt(octets[3]);
//	    this.playerLoop.add(BigInt(bucket), player);
//	} else if (remote.indexOf(':') !== -1) {
//	    // IPv6 - site prefix determines the bucket
//	    const hextets = remote.split(':');
//	    const bucket = parseInt(hextets[2], 16) % 256;
//	    this.playerLoop.add(BigInt(bucket), player);
//	}
//
// It works on the text of the address, so this does too. The value is the
// TS BigInt: a signed 32-bit number for IPv4 (192.168.1.2 is negative —
// this pin has no `>>> 0`), and JS parseInt's rules for each part — the
// longest numeric prefix counts ("7abc" is 7), leading whitespace and a 0x
// form are accepted, a part with no number is NaN, and NaN is 0 under `<<`
// and `|`. That makes "::ffff:10.1.2.5" the key of 0.1.2.5 and gives
// "fe80::3%eth0" the key 3. Only the third ':'-separated part of an IPv6
// address is read, mod 256. The bucket is the key's low three bits.
//
// remoteAddr is what net.Conn.RemoteAddr reports: "host:port" for a TCP
// client, the bare forwarded address for a WebSocket client behind a proxy
// (ondemand's wsClientAddr). TS's remoteAddress never has a port, so one is
// removed first (splitHostPort, as for the login rate limits).
//
// A player whose client is not connected does not come here: the caller
// (Server.addPlayer) gives it playerLoopHeadlessKey.
//
// DEVIATION (addresses TS does not survive): for two kinds of address TS
// has no key, and goscape picks one rather than reproduce the outcome.
// Neither is out of reach: the address of a WebSocket client is whatever
// the proxy's cf-connecting-ip / x-forwarded-for header holds.
//
//   - No '.' and no ':' in it ("unknown", TS's own default for a socket
//     without an address — ClientSocket.ts:10; here also net.Pipe's "pipe"
//     in tests). TS takes neither arm: the player gets a slot and is never
//     added to the loop, so no pass ever visits them. goscape uses
//     playerLoopHeadlessKey.
//   - An IPv6 address whose third ':'-separated part is empty or not hex —
//     any address that compresses there, "2001:db8::1" included. parseInt
//     gives NaN, `BigInt(NaN)` throws a RangeError inside World.cycle, and
//     the cycle's catch removes every player and exits the process
//     (World.ts:506-522). goscape uses key 0.
//
// DEVIATION (key-0 sentinel skip NOT replicated): TS HashTable seeds
// every bucket with a key-0 sentinel Linkable and HashTable.findnext takes
// any node whose key is 0n for it (HashTable.ts:45-47), so a player whose
// derived key is 0 — an IPv6 address whose third group is a multiple of
// 256 ("2001:db8:0:1::5", "2001:db8:100::1"), 0.0.0.0, a v4-mapped address
// ending in .0.0.0 — is never yielded AND hides every later login in
// bucket 0 from per-tick processing: they hold a slot, no pass visits them
// (no input, no output, no logout), and they stay until the process ends.
// goscape's slice buckets iterate key-0 players normally. Pinned by
// TestPlayerLoopKeyZeroStillProcessed and the "key 0" scenario of
// TestPlayerLoop_OrderMatchesTS.
func playerLoopKey(remoteAddr string) int64 {
	remote, _ := splitHostPort(remoteAddr)
	switch {
	case strings.Contains(remote, "."):
		octets := strings.Split(remote, ".")
		octet := func(i int) int32 {
			if i >= len(octets) {
				return 0 // parseInt(undefined) is NaN
			}
			// ToInt32, the conversion `<<` and `|` apply to an operand.
			return int32(uint32(jsnum.ToInt(jsnum.ParseInt(octets[i]))))
		}
		return int64(octet(0)<<24 | octet(1)<<16 | octet(2)<<8 | octet(3))
	case strings.Contains(remote, ":"):
		hextets := strings.Split(remote, ":")
		if len(hextets) <= 2 {
			return 0 // DEVIATION: BigInt(NaN) throws
		}
		bucket := math.Mod(jsnum.ParseIntRadix(hextets[2], 16), 256)
		if math.IsNaN(bucket) {
			return 0 // DEVIATION: BigInt(NaN) throws
		}
		return int64(bucket)
	default:
		return playerLoopHeadlessKey // DEVIATION: TS does not add the player
	}
}
