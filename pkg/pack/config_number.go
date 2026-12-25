package pack

import (
	"math"
	"regexp"
	"strings"

	"github.com/zsrv/goscape/pkg/util/jsnum"
)

var (
	configHexDigits     = regexp.MustCompile(`^-?[0-9a-fA-F]+$`)
	configDecimalDigits = regexp.MustCompile(`^-?[0-9]+$`)
)

// parseConfigNumber ports the numberKeys block every tools/pack/config
// parser shares verbatim (e.g. InvConfig.ts:25-44, ParamConfig.ts:42-62):
//
//	if (value.startsWith('0x')) {
//	    if (!/^-?[0-9a-fA-F]+$/.test(value.slice(2))) return null;
//	    number = parseInt(value, 16);
//	} else {
//	    if (!/^-?[0-9]+$/.test(value)) return null;
//	    number = parseInt(value);
//	}
//	if (Number.isNaN(number)) return null;
//
// So a value is decimal digits with an optional leading minus, or a
// lower-case `0x` followed by hex digits. Nothing else is a number: no
// `+`, no `0X`, no whitespace, no digit separators, and a leading zero
// does not mean octal ("010" is ten). The hex regex admits a minus after
// the prefix but parseInt then finds no digit, so "0x-5" is rejected by
// the NaN check; "-0x5" fails the decimal regex.
//
// The result is a JavaScript number: callers apply their range checks to
// it, as TS does, and convert with jsnum.ToInt.
func parseConfigNumber(value string) (float64, bool) {
	var number float64
	if rest, ok := strings.CutPrefix(value, "0x"); ok {
		if !configHexDigits.MatchString(rest) {
			return 0, false
		}
		number = jsnum.ParseIntRadix(value, 16)
	} else {
		if !configDecimalDigits.MatchString(value) {
			return 0, false
		}
		number = jsnum.ParseInt(value)
	}
	if math.IsNaN(number) {
		return 0, false
	}
	return number, true
}

// parseLenientInt ports the bare `parseInt(x)` + `isNaN` pair the config
// parsers use for values they do not validate with a regex (inv stock
// counts, obj count/manwear, hunt check values, npc vislevel, seq delay):
// the longest numeric prefix is taken ("5abc" is 5, " 0x10" is 16) and
// only a value with no leading number at all is invalid.
func parseLenientInt(s string) (float64, bool) {
	f := jsnum.ParseInt(s)
	return f, !math.IsNaN(f)
}

// keySuffixIndex ports `parseInt(suffix) - 1` used as a JavaScript array
// index (frame1 → 0, recol10s → 9). ok is false when the result is not an
// index — no number in the suffix, or zero/negative — in which case the TS
// assignment `arr[index] = value` only sets a named property that the
// length-driven pack loop never visits, so the line contributes nothing.
func keySuffixIndex(suffix string) (int, bool) {
	n, ok := keyIndex(suffix)
	if !ok || n < 1 {
		return 0, false
	}
	return n - 1, true
}

// keyIndex ports `parseInt(s)` used as a JavaScript array index
// (multiloc=2,rowboat → 2). ok is false when the result is not an index, as
// for keySuffixIndex.
func keyIndex(s string) (int, bool) {
	f := jsnum.ParseInt(s)
	if math.IsNaN(f) || f < 0 {
		return 0, false
	}
	return jsnum.ToInt(f), true
}

// setSparse ports `arr[index] = value` for the slices that stand in for
// TS sparse arrays: the slice grows to index+1 and holes read as 0.
func setSparse(arr []int, index, value int) []int {
	for len(arr) <= index {
		arr = append(arr, 0)
	}
	arr[index] = value
	return arr
}

// parseConfigCoord ports the coord block shared by lookupParamValue
// (ParamConfig.ts:83-99) and the npc patrol keys (NpcConfig.ts:242-253):
// five lenient parseInt fields, none NaN, all within level 0..3,
// mX/mZ 0..255, lX/lZ 0..63. Missing fields are NaN (parseInt(undefined)).
func parseConfigCoord(parts []string) (level, mX, mZ, lX, lZ int, ok bool) {
	var f [5]float64
	for i := range f {
		if i >= len(parts) {
			return 0, 0, 0, 0, 0, false
		}
		f[i] = jsnum.ParseInt(parts[i])
		if math.IsNaN(f[i]) || f[i] < 0 {
			return 0, 0, 0, 0, 0, false
		}
	}
	if f[0] > 3 || f[1] > 255 || f[2] > 255 || f[3] > 63 || f[4] > 63 {
		return 0, 0, 0, 0, 0, false
	}
	return int(f[0]), int(f[1]), int(f[2]), int(f[3]), int(f[4]), true
}
