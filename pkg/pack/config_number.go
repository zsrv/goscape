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
