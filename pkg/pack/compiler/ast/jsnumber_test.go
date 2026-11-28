package ast

import (
	"math"
	"testing"
)

// TestJSNumberString: a number's text as JavaScript prints it. The rows with
// an exponent and the two infinities are from a RUN of the bundled
// runescript 0.9.6: the text pushed for `mes(<literal>);` and the number
// named in the range error of a switch key (fixture vectors y-big-11-mes,
// y-big-01-mes, n-inf-mes, n-inf-neg-mes, y-inf-case). Go's own formatting
// of an infinity is "+Inf".
func TestJSNumberString(t *testing.T) {
	for _, tc := range []struct {
		n    float64
		want string
	}{
		{0, "0"}, {-5, "-5"}, {4294967295, "4294967295"}, {1e20, "100000000000000000000"},
		{1e21, "1e+21"}, {1.2345678901234568e39, "1.2345678901234568e+39"}, {-1e21, "-1e+21"},
		{math.Inf(1), "Infinity"}, {math.Inf(-1), "-Infinity"},
	} {
		if got := JSNumberString(tc.n); got != tc.want {
			t.Errorf("JSNumberString(%v) = %q, want %q", tc.n, got, tc.want)
		}
	}
}
