// Package random is the one place the game engine draws random numbers from.
//
// Engine-TS @3c16994c draws its game-visible random numbers from two
// generators: Math.random() (npc wander and hunt picks, MAP_FINDSQUARE, the
// afk roll, private-message ids, the login seed, input-tracking offsets,
// ::givecrap), and — for the RANDOM / RANDOMINC / STAT_RANDOM script commands
// — JavaRandom.nextInt(bound), a java.util.Random port (util/JavaRandom.ts)
// that is itself seeded once from Math.random(). goscape draws from
// math/rand/v2. The distributions agree, but the sequences differ, so two
// servers fed the same input never produce the same output.
//
// SetSource is the seam that removes that difference for a comparison run:
// it replaces the generator with a caller-supplied stream of doubles in
// [0, 1). Float64 / IntN then derive their result from ONE draw of that
// stream with the arithmetic Engine-TS applies to ONE Math.random() call,
// and JavaNextInt runs the java.util.Random sequence from a seed taken from
// the stream's first number, as `JavaRandom.setSeed(Math.floor(Math.random()
// * 2 ** 48))` does. Feed both servers the same stream (see Mulberry32) and
// a run of goscape consumes it exactly as Engine-TS does — provided the two
// execute the same game logic in the same order, which is the thing a
// comparison run is checking.
//
// One generator is outside the seam: the naive route finder's "step off the
// target" direction. At this pin Engine-TS takes it from the
// @2004scape/rsmod-pathfinder WebAssembly module, which seeds its own
// generator from the operating system (crypto.randomFillSync), not from
// Math.random(); goscape's port keeps math/rand/v2 there, so that pick
// consumes nothing from an installed stream — and is not reproducible.
//
// With no source set (the default, and the only state production ever runs
// in) the functions use math/rand/v2 exactly as the call sites did before
// this package existed.
package random

import (
	"math/rand/v2"
	"sync"
	"sync/atomic"
)

// source is the installed draw function, or nil for math/rand/v2.
var source atomic.Pointer[func() float64]

// draws counts the numbers taken from an installed source.
var draws atomic.Uint64

// java is the java.util.Random state JavaNextInt runs while a source is
// installed; javaMu guards it.
var (
	javaMu   sync.Mutex
	javaSeed uint64
)

// SetSource installs next as the stream every function in this package draws
// from; nil restores math/rand/v2. next is called from the tick goroutine and
// from connection goroutines, so SetSource serialises the calls. The draw
// counter restarts at zero.
//
// Installing a source takes its FIRST number at once, to seed the
// java.util.Random sequence of JavaNextInt: seed = floor(d * 2^48), the
// expression JavaRandom's constructor uses (util/JavaRandom.ts:66-70
// @3c16994c). A comparison run does the same on the Engine-TS side right
// after replacing Math.random, so both JavaRandoms start from the same seed
// and both streams are one number in.
//
// It exists for comparison runs against Engine-TS and for tests; nothing in
// the server calls it.
func SetSource(next func() float64) {
	draws.Store(0)
	if next == nil {
		source.Store(nil)
		return
	}
	var mu sync.Mutex
	locked := func() float64 {
		mu.Lock()
		defer mu.Unlock()
		draws.Add(1)
		return next()
	}
	javaMu.Lock()
	javaSetSeed(uint64(locked() * (1 << 48)))
	javaMu.Unlock()
	source.Store(&locked)
}

// Draws reports how many numbers have been taken from the source installed by
// SetSource. It is zero when none is installed.
func Draws() uint64 { return draws.Load() }

// Float64 is Math.random(): a double in [0, 1).
func Float64() float64 {
	if next := source.Load(); next != nil {
		return (*next)()
	}
	return rand.Float64()
}

// IntN is Math.floor(Math.random() * n) for n > 0: an int in [0, n). Like
// math/rand/v2.IntN it panics when n <= 0.
func IntN(n int) int {
	if n <= 0 {
		panic("random: IntN called with n <= 0")
	}
	if next := source.Load(); next != nil {
		return int((*next)() * float64(n))
	}
	return rand.IntN(n)
}

// javaSetSeed is JavaRandom.setSeed (util/JavaRandom.ts:77-82): the 48-bit
// seed scrambled with the multiplier, as java.util.Random does.
func javaSetSeed(n uint64) {
	javaSeed = (n ^ 0x5DEECE66D) & (1<<48 - 1)
}

// javaNext is JavaRandom's next(bits) (util/JavaRandom.ts:27-52): one step of
// seed = seed * 0x5DEECE66D + 0xB (mod 2^48), the top `bits` bits returned.
func javaNext(bits uint) uint32 {
	javaSeed = (javaSeed*0x5DEECE66D + 0xB) & (1<<48 - 1)
	return uint32(javaSeed>>16) >> (32 - bits)
}

// JavaNextInt is JavaRandom.nextInt(bound) for 0 <= bound <= 0x7fffffff, the
// number the RANDOM, RANDOMINC and STAT_RANDOM script commands push
// (NumberOps.ts:34,39, PlayerOps.ts:578 @3c16994c). In TS
// (util/JavaRandom.ts:85-103):
//
//	if ((bound & -bound) === bound) {          // a power of two — and 0
//	    const r = next(31) / p2_31;
//	    return ~~(bound * r);
//	}
//	do { bits = next(31); val = bits % bound; } while (bits - val + (bound - 1) < 0);
//	return val;
//
// The loop never repeats: its test is java.util.Random's int overflow check,
// and a JavaScript number does not overflow there. A bound of 0 takes the
// power-of-two arm, steps the generator and returns 0. A bound outside the
// range makes TS throw RangeError; the callers deal with that, and this
// function panics on one.
//
// With a source installed it steps the sequence SetSource seeded. Without
// one it is math/rand/v2 (IntN for a positive bound, 0 for 0), as the call
// sites were before.
func JavaNextInt(bound int) int {
	if bound < 0 || bound > 0x7fffffff {
		panic("random: JavaNextInt bound out of range")
	}
	if source.Load() == nil {
		if bound == 0 {
			return 0
		}
		return rand.IntN(bound)
	}
	javaMu.Lock()
	defer javaMu.Unlock()
	bits := uint64(javaNext(31))
	if bound&-bound == bound {
		return int(uint64(bound) * bits >> 31)
	}
	return int(bits % uint64(bound))
}

// Mulberry32 returns the mulberry32 generator seeded with seed, as a stream
// of doubles in [0, 1): each is a 32-bit integer divided by 2^32, so the same
// seed yields bit-identical doubles from the JavaScript original
//
//	state = (state + 0x6d2b79f5) | 0;
//	let t = Math.imul(state ^ (state >>> 15), 1 | state);
//	t = (t + Math.imul(t ^ (t >>> 7), 61 | t)) ^ t;
//	return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
//
// and every product a call site forms from one (d * n for an int n) is exact
// in both languages. It is the stream the whole-server comparison harness
// gives to Engine-TS (as Math.random) and to goscape (through SetSource).
// The returned function is not safe for concurrent use; SetSource makes it so.
func Mulberry32(seed uint32) func() float64 {
	state := seed
	return func() float64 {
		state += 0x6d2b79f5
		t := (state ^ state>>15) * (1 | state)
		t = (t + (t^t>>7)*(61|t)) ^ t
		return float64(t^t>>14) / 4294967296
	}
}
