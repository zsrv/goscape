package random

import (
	"encoding/binary"
	"math/bits"
	"math/rand/v2"
	"sync"
	"sync/atomic"
)

// cardinal is the installed direction source, or nil for math/rand/v2.
var cardinal atomic.Pointer[func() int]

// Cardinal picks one of four directions, 0..3: the step an entity standing on
// its target takes to get off it (pkg/pathfinder/routefinder, the naive route
// finder).
//
// It is NOT a draw of the stream SetSource installs. At this pin (e1dea19f)
// Engine-TS does not take that choice from Math.random(): the naive route
// finder is the @2004scape/rsmod-pathfinder 5.0.4 WebAssembly module, which
// draws it from Rust's thread_rng (see ThreadRngCardinal), so the shared
// stream of a comparison run must not lose a number here. The pins up to 254
// load the same wasm; at 274 the path finder is TypeScript and the choice is
// a Math.random() call (NaivePathFinder.ts:86).
//
// With no source set — the default, and the only state production runs in —
// it is math/rand/v2, uniform as the reference's is.
func Cardinal() int {
	if next := cardinal.Load(); next != nil {
		return (*next)()
	}
	return rand.IntN(4)
}

// SetCardinalSource installs next as the generator behind Cardinal; nil
// restores math/rand/v2. Calls are serialised. It exists for comparison runs
// against Engine-TS and for tests; nothing in the server calls it.
func SetCardinalSource(next func() int) {
	if next == nil {
		cardinal.Store(nil)
		return
	}
	var mu sync.Mutex
	locked := func() int {
		mu.Lock()
		defer mu.Unlock()
		return next() & 3
	}
	cardinal.Store(&locked)
}

// ThreadRngCardinal returns the generator the rsmod-pathfinder 5.0.4 wasm
// picks its direction with — Rust's rand 0.8.5 `thread_rng().gen_range(0..4)` —
// reading its key material from entropy instead of the operating system:
//
//   - thread_rng is ChaCha with 12 rounds over a 256-bit key, a 64-bit block
//     counter from zero and a zero nonce, read as little-endian 32-bit words
//     (rand_chacha 0.3.1 ChaCha12Core);
//   - the key is 32 bytes of entropy, replaced by 32 more after every 16 384
//     words (rand 0.8.5 ReseedingRng, THREAD_RNG_RESEED_THRESHOLD = 64 KiB,
//     counted in whole 64-word buffers), the block counter starting again;
//   - gen_range(0..4) on a 32-bit integer is UniformInt::sample_single: for
//     each word v, (hi, lo) = v * 4 as a 64-bit product; the word is taken
//     when lo <= (4 << 29) - 1 and the result is hi, otherwise the next word
//     is tried — so a word with bit 29 set is skipped and the result is the
//     top two bits of the first word without it.
//
// Under bun and node the wasm asks globalThis.crypto.getRandomValues for each
// key (its getrandom takes Web Crypto before node's crypto module), which is
// where tools/serverdiff hands Engine-TS the same bytes this is given. The
// result indexes the four directions in the wasm's order — west, east,
// north, south — which is the order of the route finder's table.
//
// How this was established: by RUNNING the wasm with getRandomValues replaced
// — the module's Rust source is not part of the reference checkout; the
// crate versions are the ones named in the wasm's strings, and the algorithms
// are theirs as read in those crates. The vectors of
// TestThreadRngCardinalMatchesTheWasm are that run's output: 20 000 draws,
// across two changes of key.
func ThreadRngCardinal(entropy func(key *[32]byte)) func() int {
	g := &threadRng{entropy: entropy}
	g.reseed()
	return g.cardinal
}

// threadRngReseedWords is the number of 32-bit words drawn from one key.
const threadRngReseedWords = 64 * 1024 / 4

type threadRng struct {
	entropy func(key *[32]byte)
	key     [8]uint32
	counter uint64
	block   [16]uint32
	next    int // index into block; 16 = exhausted
	words   int // words drawn from the current key
}

func (g *threadRng) reseed() {
	var key [32]byte
	g.entropy(&key)
	for i := range g.key {
		g.key[i] = binary.LittleEndian.Uint32(key[4*i:])
	}
	g.counter = 0
	g.next = len(g.block)
	g.words = 0
}

func (g *threadRng) word() uint32 {
	if g.words == threadRngReseedWords {
		g.reseed()
	}
	if g.next == len(g.block) {
		g.generate()
	}
	v := g.block[g.next]
	g.next++
	g.words++
	return v
}

func (g *threadRng) cardinal() int {
	const n = 4
	zone := uint32(n)<<bits.LeadingZeros32(n) - 1
	for {
		hi, lo := bits.Mul32(g.word(), n)
		if lo <= zone {
			return int(hi)
		}
	}
}

// generate fills block with the next ChaCha12 block.
func (g *threadRng) generate() {
	in := [16]uint32{0x61707865, 0x3320646e, 0x79622d32, 0x6b206574}
	copy(in[4:12], g.key[:])
	in[12] = uint32(g.counter)
	in[13] = uint32(g.counter >> 32)
	s := in
	quarter := func(a, b, c, d int) {
		s[a] += s[b]
		s[d] = bits.RotateLeft32(s[d]^s[a], 16)
		s[c] += s[d]
		s[b] = bits.RotateLeft32(s[b]^s[c], 12)
		s[a] += s[b]
		s[d] = bits.RotateLeft32(s[d]^s[a], 8)
		s[c] += s[d]
		s[b] = bits.RotateLeft32(s[b]^s[c], 7)
	}
	for range 6 {
		quarter(0, 4, 8, 12)
		quarter(1, 5, 9, 13)
		quarter(2, 6, 10, 14)
		quarter(3, 7, 11, 15)
		quarter(0, 5, 10, 15)
		quarter(1, 6, 11, 12)
		quarter(2, 7, 8, 13)
		quarter(3, 4, 9, 14)
	}
	for i := range s {
		g.block[i] = s[i] + in[i]
	}
	g.counter++
	g.next = 0
}
