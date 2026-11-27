package ast

import (
	"math"
	"testing"
)

// TestJSNumberString: the texts are what the bundled runescript 0.9.4 printed
// for a switch key of that value ("... Received <text>"), RUN under bun —
// except the two infinities, which are JavaScript's by definition and were
// not run.
func TestJSNumberString(t *testing.T) {
	for _, tc := range []struct {
		n    float64
		want string
	}{
		{4294967297, "4294967297"},
		{2147483648, "2147483648"},
		{99999999999, "99999999999"},
		{999999999999999999999, "1e+21"},
		{1e21, "1e+21"},
		{-1e21, "-1e+21"},
		{123456789012345678901234567890, "1.2345678901234568e+29"},
		{1234567890123456789012345678901234567890, "1.2345678901234568e+39"},
		{0x1000000000000000000000, "1.9342813113834067e+25"},
		{math.Inf(1), "Infinity"},
		{math.Inf(-1), "-Infinity"},
	} {
		if got := JSNumberString(tc.n); got != tc.want {
			t.Errorf("JSNumberString(%g) = %q, want %q", tc.n, got, tc.want)
		}
	}
}
