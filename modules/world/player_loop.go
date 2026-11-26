package world

import (
	"iter"
	"math"
	"slices"
	"strings"

	"github.com/zsrv/goscape/pkg/util/jsnum"
)

// playerLoopTable is TS World.playerLoop (World.ts:145-146 @e1dea19f):
//
//	// the server processes players in the underlying bucket-order (key fragment + insertion order)
//	readonly playerLoop: HashTable<Player> = new HashTable(8);
//
// the container every per-tick pass over the players iterates. It is NOT the
// slot array (TS World.players, Server.players here), which only answers
// "who is in slot n".
//
// A player is put in the bucket `key & 7`, at the tail (HashTable.add,
// HashTable.ts:30-43), with a key derived from the client's address at login
// (playerLoopKey). all() walks bucket 0 to bucket 7 and each bucket from head
// to tail (HashTable.all, HashTable.ts:49-60). So the order players are
// processed in is: by the low three bits of the last IPv4 octet first, by
// login order within those. Two players on one address share a bucket, and a
// player who logs out and back in goes to the back of theirs.
//
// TS chains the players through Linkable's next/prev with one sentinel node
// per bucket; here a bucket is a slice (append is the tail insert, unlink a
// slices.Delete) and Player.loopBucket stands in for "is linked". What can be
// observed — which bucket, the order within it, what add does to a player
// already linked — is the same. Expected orders in player_loop_test.go come
// from running the TS classes (testdata/playerloop/gen.ts).
//
// The zero value is an empty table. Writes happen on the tick goroutine
// under Server.playersMu; the tick goroutine reads without the lock, any
// other goroutine under the read lock.
type playerLoopTable struct {
	buckets [playerLoopBuckets][]*Player
}

// playerLoopBuckets is the size given to `new HashTable(8)` (World.ts:146).
// A key's bucket is `key & (bucketCount - 1)` (HashTable.ts:35).
const playerLoopBuckets = 8

// playerLoopHeadlessKey is the key of a player with no connected client:
// `this.playerLoop.add(2130706433n, player)`, 127.0.0.1 (World.ts:929-932).
const playerLoopHeadlessKey int64 = 2130706433

// add links p at the tail of the bucket key selects. A player that is
// already linked is unlinked first, as HashTable.add does (HashTable.ts:
// 31-33), so adding twice moves it to the back.
func (l *playerLoopTable) add(key int64, p *Player) {
	l.unlink(p)
	b := int(key & (playerLoopBuckets - 1))
	l.buckets[b] = append(l.buckets[b], p)
	p.loopBucket = b + 1
}

// unlink takes p out of its bucket: Linkable.unlink (Linkable.ts:6-15),
// which World.removePlayer calls (World.ts:1600). Nothing happens for a
// player that is not linked, as with the TS `prev != null` test.
func (l *playerLoopTable) unlink(p *Player) {
	if p.loopBucket == 0 {
		return
	}
	b := p.loopBucket - 1
	if i := slices.Index(l.buckets[b], p); i >= 0 {
		l.buckets[b] = slices.Delete(l.buckets[b], i, i+1)
	}
	p.loopBucket = 0
}

// all yields the players in processing order: HashTable.all (HashTable.ts:
// 49-60).
//
// A caller that removes players while it iterates must iterate
// Server.snapshotPlayers instead. The TS generator survives the removal of
// the node it has just yielded by reading `next` before the yield; the
// snapshot gives the same sequence for that case, and it is the only one
// that occurs: every removePlayer call in TS is on the player being visited
// (World.ts:516, 799, 1212), and here removePlayerOnTick is likewise called
// for the player a pass is on, or outside any pass.
//
// DEVIATION (TS key-0 players): HashTable.findnext takes a node whose key
// is 0n for the bucket's sentinel (HashTable.ts:45-47), so in TS a player
// whose key is 0 is never yielded and neither is anyone behind them in
// bucket 0. They hold a slot, no pass ever visits them (no input, no
// output, no logout), and they stay until the process ends. Keys that are
// 0: an IPv6 address whose third group is a multiple of 256
// ("2001:db8:100::1"), 0.0.0.0, and a v4-mapped address ending in .0.0.0.
// goscape yields those players like any other, in their place in bucket 0.
// Pinned by the "key 0" scenario of TestPlayerLoop_OrderMatchesTS.
func (l *playerLoopTable) all() iter.Seq[*Player] {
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

// appendAll appends the players in processing order to dst.
func (l *playerLoopTable) appendAll(dst []*Player) []*Player {
	for b := range l.buckets {
		dst = append(dst, l.buckets[b]...)
	}
	return dst
}

// len is the number of players linked.
func (l *playerLoopTable) len() int {
	n := 0
	for b := range l.buckets {
		n += len(l.buckets[b])
	}
	return n
}

// playerLoopKey is the key TS World.processLogins derives from a connected
// client's address (World.ts:917-928 @e1dea19f):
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
// TS BigInt: a signed 32-bit number for IPv4 (192.168.1.2 is negative), and
// parseInt's rules for each part — the longest numeric prefix counts, a part
// with none is NaN, and NaN is 0 under `<<` and `|`. That makes
// "::ffff:10.1.2.5" the key of 0.1.2.5, and gives "fe80::3%eth0" the key 3.
//
// remoteAddr is what net.Conn.RemoteAddr reports: "host:port" for a TCP
// client, the bare forwarded address for a WebSocket client behind a proxy
// (ondemand's wsClientAddr). TS's remoteAddress never has a port, so one is
// removed first (bareHost, as for the login rate limits).
//
// A player whose client is not connected does not come here: the caller
// gives it playerLoopHeadlessKey.
//
// DEVIATION (addresses TS does not survive): for two kinds of address TS
// has no key, and goscape picks one rather than reproduce the outcome.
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
//     (World.ts:507-523). goscape uses key 0.
//
// See also the key-0 deviation on playerLoopTable.all.
func playerLoopKey(remoteAddr string) int64 {
	remote := bareHost(remoteAddr)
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
