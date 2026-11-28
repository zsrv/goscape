package random

import (
	"crypto/sha256"
	"encoding/hex"
	"testing"
)

// The expected values are the output of RUNNING the
// @2004scape/rsmod-pathfinder 5.0.4 wasm (the one Engine-TS loads at every
// pin up to 254; its sha256 begins 477f6e27b95a377e at each of them)
// under bun 1.2.20 and node 24 with globalThis.crypto.getRandomValues replaced
// by a counter — byte i of the key material is i & 0xff — and calling
// findNaivePath(0, 3200, 3200, 3200, 3200, 1, 1, 1, 1, 0, 0) 20 000 times: an
// entity standing on its target. Each result is one tile west, east, north or
// south of 3200,3200, written 0, 1, 2, 3. The wasm asked for 32 bytes three
// times, before draws 0, 8176 and 16349.
func TestThreadRngCardinalMatchesTheWasm(t *testing.T) {
	const (
		first64    = "1030212001110333021330320100022011111313301232123121020022301232"
		around8176 = "31003333230220320210210112210301" // draws 8168..8199
		around16k  = "22132133010023211113210022032301" // draws 16341..16372
		sum        = "16b7d016b41ad65bdf13071c4183479a005c51902875f27ee5135838895b4e10"
	)
	ctr := 0
	var fillAt []int
	draw := 0
	next := ThreadRngCardinal(func(key *[32]byte) {
		fillAt = append(fillAt, draw)
		for i := range key {
			key[i] = byte(ctr)
			ctr++
		}
	})
	got := make([]byte, 20000)
	for draw = range got {
		got[draw] = byte(next())
	}
	digits := func(b []byte) string {
		s := make([]byte, len(b))
		for i, v := range b {
			s[i] = '0' + v
		}
		return string(s)
	}
	if g := digits(got[:64]); g != first64 {
		t.Errorf("first 64 draws\n got %s\nwant %s", g, first64)
	}
	if g := digits(got[8168:8200]); g != around8176 {
		t.Errorf("draws 8168..8199 (across the first rekey)\n got %s\nwant %s", g, around8176)
	}
	if g := digits(got[16341:16373]); g != around16k {
		t.Errorf("draws 16341..16372 (across the second rekey)\n got %s\nwant %s", g, around16k)
	}
	if h := sha256.Sum256(got); hex.EncodeToString(h[:]) != sum {
		t.Errorf("sha256 of 20000 draws = %x, want %s", h, sum)
	}
	if len(fillAt) != 3 || fillAt[0] != 0 || fillAt[1] != 8176 || fillAt[2] != 16349 {
		t.Errorf("key material requested before draws %v, want [0 8176 16349]", fillAt)
	}
}

func TestCardinalSource(t *testing.T) {
	t.Cleanup(func() { SetCardinalSource(nil) })
	seq := []int{3, 0, 2, 1}
	i := 0
	SetCardinalSource(func() int { v := seq[i%len(seq)]; i++; return v })
	before := Draws()
	for n, want := range seq {
		if got := Cardinal(); got != want {
			t.Errorf("draw %d = %d, want %d", n, got, want)
		}
	}
	if Draws() != before {
		t.Errorf("Cardinal took %d numbers from the Float64 stream; it must take none", Draws()-before)
	}
	SetCardinalSource(nil)
	seen := map[int]bool{}
	for range 400 {
		v := Cardinal()
		if v < 0 || v > 3 {
			t.Fatalf("Cardinal() = %d without a source", v)
		}
		seen[v] = true
	}
	if len(seen) != 4 {
		t.Errorf("400 draws without a source produced only %v", seen)
	}
}
