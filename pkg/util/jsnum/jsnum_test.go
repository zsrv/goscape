package jsnum

import (
	"encoding/json"
	"math"
	"os"
	"strconv"
	"testing"
)

// vector is one row of testdata/vectors.json, produced by testdata/gen.js
// under Node 24 — the runtime the rev-274 pack tools run on.
type vector struct {
	In           string    `json:"in"`
	ParseInt     string    `json:"parseInt"`
	ParseInt16   string    `json:"parseInt16"`
	Number       string    `json:"number"`
	WrapParseInt [3]uint32 `json:"wrapParseInt"`
	WrapNumber   [3]uint32 `json:"wrapNumber"`
}

// format renders a float64 the way gen.js renders a JavaScript number, so
// NaN, the infinities and negative zero compare exactly.
func format(f float64) string {
	switch {
	case math.IsNaN(f):
		return "NaN"
	case math.IsInf(f, 1):
		return "Infinity"
	case math.IsInf(f, -1):
		return "-Infinity"
	case f == 0 && math.Signbit(f):
		return "-0"
	}
	return strconv.FormatFloat(f, 'g', -1, 64)
}

// same compares a Go result with a JavaScript number string numerically
// (the two languages format large and small magnitudes differently).
func same(got float64, want string) bool {
	switch want {
	case "NaN", "Infinity", "-Infinity", "-0":
		return format(got) == want
	}
	w, err := strconv.ParseFloat(want, 64)
	return err == nil && got == w && !(got == 0 && math.Signbit(got))
}

func TestVectors(t *testing.T) {
	data, err := os.ReadFile("testdata/vectors.json")
	if err != nil {
		t.Fatal(err)
	}
	var vectors []vector
	if err := json.Unmarshal(data, &vectors); err != nil {
		t.Fatal(err)
	}
	if len(vectors) < 100 {
		t.Fatalf("only %d vectors loaded", len(vectors))
	}
	wrap := func(f float64) [3]uint32 {
		n := ToInt(f)
		return [3]uint32{uint32(uint8(n)), uint32(uint16(n)), uint32(n)}
	}
	for _, v := range vectors {
		if got := ParseInt(v.In); !same(got, v.ParseInt) {
			t.Errorf("ParseInt(%q) = %s, want %s", v.In, format(got), v.ParseInt)
		}
		if got := ParseIntRadix(v.In, 16); !same(got, v.ParseInt16) {
			t.Errorf("ParseIntRadix(%q, 16) = %s, want %s", v.In, format(got), v.ParseInt16)
		}
		if got := Number(v.In); !same(got, v.Number) {
			t.Errorf("Number(%q) = %s, want %s", v.In, format(got), v.Number)
		}
		if got := wrap(ParseInt(v.In)); got != v.WrapParseInt {
			t.Errorf("ToInt(ParseInt(%q)) as u8/u16/u32 = %v, want %v", v.In, got, v.WrapParseInt)
		}
		if got := wrap(Number(v.In)); got != v.WrapNumber {
			t.Errorf("ToInt(Number(%q)) as u8/u16/u32 = %v, want %v", v.In, got, v.WrapNumber)
		}
	}
}

func TestParseIntRadixRange(t *testing.T) {
	for _, radix := range []int{-1, 0, 1, 37} {
		if got := ParseIntRadix("10", radix); !math.IsNaN(got) {
			t.Errorf("ParseIntRadix(\"10\", %d) = %v, want NaN", radix, got)
		}
	}
	if got := ParseIntRadix("0x10", 10); got != 0 {
		t.Errorf("ParseIntRadix(\"0x10\", 10) = %v, want 0 (only radix 16 strips the prefix)", got)
	}
	if got := ParseIntRadix("zz", 36); got != 1295 {
		t.Errorf("ParseIntRadix(\"zz\", 36) = %v, want 1295", got)
	}
}
