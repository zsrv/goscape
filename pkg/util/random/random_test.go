package random

import (
	"math"
	"testing"
)

// The expected numbers were produced by RUNNING the JavaScript mulberry32
// quoted on Mulberry32 under node 24 (seeds 0, 12345 and 0xffffffff, six
// draws each): the draw times 2^32, Math.floor(d*8), Math.round(d*10-5) and
// (d*-7)|0.
var mulberryVectors = []struct {
	seed   uint32
	raw    [6]uint32
	floor8 [6]int
	round  [6]int
	trunc  [6]int
}{
	{0,
		[6]uint32{1144304738, 1416247, 958946056, 627933444, 2007157716, 2340967985},
		[6]int{2, 0, 1, 1, 3, 4}, [6]int{-2, -5, -3, -4, 0, 0}, [6]int{-1, 0, -1, -1, -3, -3}},
	{12345,
		[6]uint32{4207900869, 1317490944, 2079646450, 3513001552, 2187978186, 1492380277},
		[6]int{7, 2, 3, 6, 4, 2}, [6]int{5, -2, 0, 3, 0, -2}, [6]int{-6, -2, -3, -5, -3, -2}},
	{0xffffffff,
		[6]uint32{3850105811, 813802916, 3073704848, 4054706436, 3630262831, 2315588663},
		[6]int{7, 1, 5, 7, 6, 4}, [6]int{4, -3, 2, 4, 3, 0}, [6]int{-6, -1, -5, -6, -5, -3}},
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

// With a source installed every function consumes exactly one draw and
// applies the arithmetic Engine-TS applies to one Math.random() call.
func TestSourceDerivations(t *testing.T) {
	t.Cleanup(func() { SetSource(nil) })
	for _, v := range mulberryVectors {
		SetSource(Mulberry32(v.seed))
		for i, want := range v.floor8 {
			if got := IntN(8); got != want {
				t.Errorf("seed %d IntN(8) #%d = %d, want %d", v.seed, i, got, want)
			}
		}
		if got := Draws(); got != 6 {
			t.Errorf("seed %d: %d draws after six IntN calls, want 6", v.seed, got)
		}

		SetSource(Mulberry32(v.seed))
		for i, want := range v.round {
			// Npc.wander: Math.round(Math.random() * (range * 2) - range), range 5.
			if got := int(math.Floor(Float64()*10 - 5 + 0.5)); got != want {
				t.Errorf("seed %d round #%d = %d, want %d", v.seed, i, got, want)
			}
		}

		SetSource(Mulberry32(v.seed))
		for i, want := range v.trunc {
			if got := TruncN(-7); got != want {
				t.Errorf("seed %d TruncN(-7) #%d = %d, want %d", v.seed, i, got, want)
			}
		}
	}
}

// RANDOM with a zero bound still calls nextDouble() in Engine-TS
// (NumberOps.ts:34), so an installed source must lose one number to it.
func TestTruncNZeroConsumesADraw(t *testing.T) {
	t.Cleanup(func() { SetSource(nil) })
	SetSource(Mulberry32(12345))
	if got := TruncN(0); got != 0 {
		t.Fatalf("TruncN(0) = %d, want 0", got)
	}
	if got := Draws(); got != 1 {
		t.Fatalf("TruncN(0) took %d draws, want 1", got)
	}
	if got := IntN(8); got != 2 { // the SECOND draw of seed 12345
		t.Fatalf("draw after TruncN(0) gave IntN(8) = %d, want 2", got)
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
		if n := TruncN(-5); n > 0 || n <= -5 {
			t.Fatalf("TruncN(-5) = %d", n)
		}
		if n := TruncN(0); n != 0 {
			t.Fatalf("TruncN(0) = %d", n)
		}
	}
	if Draws() != 0 {
		t.Fatalf("Draws() = %d with no source installed", Draws())
	}
}
