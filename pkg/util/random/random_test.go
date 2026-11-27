package random

import (
	"math"
	"testing"
)

// The expected numbers were produced by RUNNING the JavaScript mulberry32
// quoted on Mulberry32 under bun (seeds 0, 12345 and 0xffffffff, six draws
// each): the draw times 2^32, Math.floor(d*8) and Math.round(d*10-5).
var mulberryVectors = []struct {
	seed   uint32
	raw    [6]uint32
	floor8 [6]int
	round  [6]int
}{
	{0,
		[6]uint32{1144304738, 1416247, 958946056, 627933444, 2007157716, 2340967985},
		[6]int{2, 0, 1, 1, 3, 4}, [6]int{-2, -5, -3, -4, 0, 0}},
	{12345,
		[6]uint32{4207900869, 1317490944, 2079646450, 3513001552, 2187978186, 1492380277},
		[6]int{7, 2, 3, 6, 4, 2}, [6]int{5, -2, 0, 3, 0, -2}},
	{0xffffffff,
		[6]uint32{3850105811, 813802916, 3073704848, 4054706436, 3630262831, 2315588663},
		[6]int{7, 1, 5, 7, 6, 4}, [6]int{4, -3, 2, 4, 3, 0}},
}

func TestMulberry32MatchesJavaScript(t *testing.T) {
	for _, v := range mulberryVectors {
		next := Mulberry32(v.seed)
		for i, want := range v.raw {
			if got := next() * 4294967296; got != float64(want) {
				t.Errorf("seed %d draw %d = %v, want %d", v.seed, i, got, want)
			}
		}
	}
}

// With a source installed Float64 and IntN consume exactly one draw each and
// apply the arithmetic Engine-TS applies to one Math.random() call. The first
// number of the stream is gone before that: SetSource took it for the
// JavaRandom seed.
func TestSourceDerivations(t *testing.T) {
	t.Cleanup(func() { SetSource(nil) })
	for _, v := range mulberryVectors {
		SetSource(Mulberry32(v.seed))
		if got := Draws(); got != 1 {
			t.Errorf("seed %d: %d draws after SetSource, want 1 (the JavaRandom seed)", v.seed, got)
		}
		for i, want := range v.floor8[1:] {
			if got := IntN(8); got != want {
				t.Errorf("seed %d IntN(8) #%d = %d, want %d", v.seed, i+1, got, want)
			}
		}
		if got := Draws(); got != 6 {
			t.Errorf("seed %d: %d draws after SetSource and five IntN calls, want 6", v.seed, got)
		}

		SetSource(Mulberry32(v.seed))
		for i, want := range v.round[1:] {
			// Npc.randomWalk: Math.round(Math.random() * (range * 2) - range), range 5.
			if got := int(math.Floor(Float64()*10 - 5 + 0.5)); got != want {
				t.Errorf("seed %d round #%d = %d, want %d", v.seed, i+1, got, want)
			}
		}
	}
}

// javaBounds and javaVectors are the output of RUNNING the pinned
// util/JavaRandom.ts (@9aadcec4) under bun: setSeed(seed), then nextInt(bound)
// for each bound in turn. The last seed is Math.floor(d * 2 ** 48) for
// d = 305419896 / 2 ** 32.
var javaBounds = []int{1, 2, 3, 5, 8, 100, 256, 1000, 65536, 99999, 1073741824, 2147483647, 0, 7, 6}

var javaVectors = []struct {
	seed uint64
	want []int
}{
	{0, []int{0, 1, 1, 2, 5, 53, 140, 761, 39160, 49637, 357790538, 542832677, 0, 2, 5}},
	{1, []int{0, 0, 1, 3, 1, 4, 85, 606, 63422, 17011, 6568284, 327998473, 0, 5, 0}},
	{42, []int{0, 0, 0, 4, 2, 25, 70, 918, 43617, 20054, 969988591, 969067502, 0, 0, 2}},
	{281474976710655, []int{0, 0, 0, 4, 5, 38, 106, 478, 54143, 13945, 865475904, 665220512, 0, 0, 4}},
	{20015998304256, []int{0, 1, 2, 0, 0, 77, 211, 517, 690, 38008, 720454780, 148174009, 0, 1, 3}},
}

func TestJavaNextIntMatchesJavaRandom(t *testing.T) {
	t.Cleanup(func() { SetSource(nil) })
	for _, v := range javaVectors {
		SetSource(Mulberry32(1)) // any source: the sequence is re-seeded below
		javaMu.Lock()
		javaSetSeed(v.seed)
		javaMu.Unlock()
		for i, bound := range javaBounds {
			if got := JavaNextInt(bound); got != v.want[i] {
				t.Errorf("seed %d nextInt(%d) (#%d) = %d, want %d", v.seed, bound, i, got, v.want[i])
			}
		}
	}
}

// SetSource seeds the JavaRandom sequence from the stream's first number, as
// `JavaRandom.setSeed(Math.floor(Math.random() * 2 ** 48))` does, and
// JavaNextInt takes nothing more from the stream.
func TestSetSourceSeedsJavaRandomFromTheFirstDraw(t *testing.T) {
	t.Cleanup(func() { SetSource(nil) })
	first := true
	SetSource(func() float64 {
		if first {
			first = false
			return 305419896.0 / 4294967296
		}
		t.Error("JavaNextInt drew from the stream")
		return 0
	})
	want := javaVectors[len(javaVectors)-1].want
	for i, bound := range javaBounds {
		if got := JavaNextInt(bound); got != want[i] {
			t.Errorf("nextInt(%d) (#%d) = %d, want %d", bound, i, got, want[i])
		}
	}
	if got := Draws(); got != 1 {
		t.Errorf("%d draws, want 1", got)
	}
}

// JavaRandom.nextInt throws RangeError for a bound below 0 or above
// 0x7fffffff (RUN: -1, -5, 2147483648, 2 ** 40 all throw "number must be >
// 0"). The script handlers refuse those before they get here.
func TestJavaNextIntPanicsOutOfRange(t *testing.T) {
	for _, bound := range []int{-1, 0x80000000} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("JavaNextInt(%d) did not panic", bound)
				}
			}()
			JavaNextInt(bound)
		}()
	}
}

func TestDefaultSourceStaysInRange(t *testing.T) {
	SetSource(nil)
	for range 1000 {
		if f := Float64(); f < 0 || f >= 1 {
			t.Fatalf("Float64() = %v", f)
		}
		if n := IntN(5); n < 0 || n >= 5 {
			t.Fatalf("IntN(5) = %d", n)
		}
		if n := JavaNextInt(5); n < 0 || n >= 5 {
			t.Fatalf("JavaNextInt(5) = %d", n)
		}
		if n := JavaNextInt(0); n != 0 {
			t.Fatalf("JavaNextInt(0) = %d", n)
		}
	}
	if Draws() != 0 {
		t.Fatalf("Draws() = %d with no source installed", Draws())
	}
}
