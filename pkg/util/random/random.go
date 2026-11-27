// Package random is the one place the game engine draws random numbers from.
//
// Engine-TS draws every game-visible random number from Math.random() (and,
// for the RANDOM / RANDOMINC / STAT_RANDOM script commands, from
// JavaRandom.nextDouble()). goscape draws from math/rand/v2. The two are
// interchangeable in distribution, but the sequences differ, so two servers
// fed the same input never produce the same output.
//
// SetSource is the seam that removes that difference for a comparison run:
// it replaces the generator with a caller-supplied stream of doubles in
// [0, 1), and every function here then derives its result from ONE draw of
// that stream with the arithmetic Engine-TS applies to ONE Math.random()
// call. Feed both servers the same stream (see Mulberry32) and a run of
// goscape consumes the stream exactly as Engine-TS does — provided the two
// execute the same game logic in the same order, which is the thing a
// comparison run is checking.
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

// SetSource installs next as the stream every function in this package draws
// from; nil restores math/rand/v2. next is called from the tick goroutine and
// from connection goroutines, so SetSource serialises the calls. The draw
// counter restarts at zero.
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

// TruncN is toInt32(Math.random() * bound) for a bound of either sign — the
// value Engine-TS's RANDOM and RANDOMINC script commands push
// (NumberOps.ts at the rev-254 and later pins; at this pin RANDOM / RANDOMINC are
// JavaRandom.nextInt(bound), NumberOps.ts:34,39 @9aadcec4, which is IntN, and
// nothing calls TruncN). A positive bound gives [0, bound), a
// negative one (bound, 0], and zero gives 0.
//
// Engine-TS draws even when bound is zero, so an installed source is
// consumed in that case too; math/rand/v2 is not, which nothing can observe.
func TruncN(bound int) int {
	if next := source.Load(); next != nil {
		return int((*next)() * float64(bound))
	}
	switch {
	case bound > 0:
		return rand.IntN(bound)
	case bound < 0:
		return -rand.IntN(-bound)
	default:
		return 0
	}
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
