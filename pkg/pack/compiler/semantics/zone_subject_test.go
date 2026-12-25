package semantics

import (
	"math"
	"testing"
)

// TestJSParseInt: the subject parsers read numbers as JavaScript's parseInt
// does. Values per the language's definition of parseInt(s, 10); what the
// reference then makes of a zone or mapzone subject is RUN (fixture vectors
// r-zone-*).
func TestJSParseInt(t *testing.T) {
	for in, want := range map[string]float64{"46": 46, "46:": 46, "046": 46, "-1": -1, "+7": 7, " 12": 12, "4.6": 4, "1e3": 1, "99999999999": 99999999999} {
		if got := jsParseInt(in); got != want {
			t.Errorf("jsParseInt(%q) = %v, want %v", in, got, want)
		}
	}
	for _, in := range []string{"", "x", ":", "-", "x1"} {
		if got := jsParseInt(in); !math.IsNaN(got) {
			t.Errorf("jsParseInt(%q) = %v, want NaN", in, got)
		}
	}
	for in, want := range map[float64]int32{0: 0, 46: 46, -1: -1, 4294967296: 0, 4294967297: 1, 2147483648: -2147483648, math.NaN(): 0} {
		if got := jsInt32(in); got != want {
			t.Errorf("jsInt32(%v) = %d, want %d", in, got, want)
		}
	}
}
