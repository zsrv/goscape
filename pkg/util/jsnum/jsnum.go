// Package jsnum ports the JavaScript string-to-number conversions the
// Engine-TS pack tools lean on — the global parseInt and Number — together
// with the integer wrap a Packet write applies to the result.
//
// The pack tools parse most numeric text with a bare parseInt(x) or
// Number(x) and no validation, so what they accept is whatever JavaScript
// accepts: parseInt reads the longest numeric prefix ("12abc" is 12, "1.9"
// is 1, " 0x1F" is 31) and Number takes the whole trimmed string or yields
// NaN ("" is 0, "1e3" is 1000, "12abc" is NaN). strconv is stricter on some
// inputs and looser on others (strconv.ParseInt base 0 reads "010" as octal
// and accepts "1_000"; ParseFloat accepts "inf" and hex floats), so a
// faithful port of those call sites needs the JavaScript semantics.
//
// Results are float64, like a JavaScript number: NaN is how the TS callers
// detect a failed parse (math.IsNaN here).
package jsnum

import (
	"math"
	"math/big"
	"regexp"
	"strconv"
	"strings"
)

// whitespace is the StrWhiteSpaceChar set (ECMA-262 WhiteSpace +
// LineTerminator) that parseInt and Number trim.
const whitespace = "\t\n\v\f\r \u00a0\u1680\u2000\u2001\u2002\u2003\u2004\u2005\u2006\u2007\u2008\u2009\u200a\u2028\u2029\u202f\u205f\u3000\ufeff"

// ParseInt ports parseInt(s) with no radix argument: leading whitespace is
// skipped, an optional sign is read, a 0x/0X prefix selects base 16
// (otherwise base 10 — there is no legacy octal), and the longest run of
// digits is converted. NaN when there is no digit. Anything after the
// digits is ignored.
func ParseInt(s string) float64 {
	return parseInt(s, 0)
}

// ParseIntRadix ports parseInt(s, radix) for radix 2..36. As in
// JavaScript only radix 16 strips a 0x/0X prefix.
func ParseIntRadix(s string, radix int) float64 {
	if radix < 2 || radix > 36 {
		return math.NaN()
	}
	return parseInt(s, radix)
}

func parseInt(s string, radix int) float64 {
	s = strings.TrimLeft(s, whitespace)
	negative := false
	if s != "" && (s[0] == '+' || s[0] == '-') {
		negative = s[0] == '-'
		s = s[1:]
	}
	stripPrefix := radix == 0 || radix == 16
	if radix == 0 {
		radix = 10
	}
	if stripPrefix && len(s) >= 2 && s[0] == '0' && (s[1] == 'x' || s[1] == 'X') {
		s = s[2:]
		radix = 16
	}

	end := 0
	for end < len(s) && digitValue(s[end]) < radix {
		end++
	}
	if end == 0 {
		return math.NaN()
	}

	var v float64
	if radix == 10 {
		// Correctly rounded; overflow yields +Inf, as in JavaScript.
		v, _ = strconv.ParseFloat(s[:end], 64)
	} else {
		n, _ := new(big.Int).SetString(s[:end], radix)
		v, _ = new(big.Float).SetInt(n).Float64()
	}
	if negative {
		return -v
	}
	return v
}

func digitValue(c byte) int {
	switch {
	case c >= '0' && c <= '9':
		return int(c - '0')
	case c >= 'a' && c <= 'z':
		return int(c-'a') + 10
	case c >= 'A' && c <= 'Z':
		return int(c-'A') + 10
	}
	return 36
}

var (
	decimalLiteral = regexp.MustCompile(`^[+-]?(?:[0-9]+\.?[0-9]*|\.[0-9]+)(?:[eE][+-]?[0-9]+)?$`)
	radixLiteral   = regexp.MustCompile(`^0(?:[xX][0-9a-fA-F]+|[oO][0-7]+|[bB][01]+)$`)
)

// Number ports Number(s) for a string argument (StringToNumber): the
// string is trimmed on both sides; the empty string is 0; a decimal
// literal with optional fraction and exponent, "Infinity" with an optional
// sign, or an unsigned 0x/0o/0b integer literal is converted; everything
// else — including trailing garbage, numeric separators and a signed hex
// literal — is NaN.
func Number(s string) float64 {
	s = strings.Trim(s, whitespace)
	switch s {
	case "":
		return 0
	case "Infinity", "+Infinity":
		return math.Inf(1)
	case "-Infinity":
		return math.Inf(-1)
	}
	if decimalLiteral.MatchString(s) {
		v, _ := strconv.ParseFloat(s, 64)
		return v
	}
	if radixLiteral.MatchString(s) {
		radix := 16
		switch s[1] {
		case 'o', 'O':
			radix = 8
		case 'b', 'B':
			radix = 2
		}
		n, _ := new(big.Int).SetString(s[2:], radix)
		v, _ := new(big.Float).SetInt(n).Float64()
		return v
	}
	return math.NaN()
}

// two64 is 2^64.
var two64 = new(big.Int).Lsh(big.NewInt(1), 64)

// ToInt converts a JavaScript number to the integer a Packet write
// (DataView.setUint8/16/32, i.e. ToUint8/16/32) would see: NaN and the
// infinities become 0, the fraction is truncated, and the value wraps
// modulo 2^64 — so a later Go conversion to uint8, uint16 or uint32 yields
// exactly the JavaScript result.
func ToInt(f float64) int {
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return 0
	}
	f = math.Trunc(f)
	if f >= -9007199254740992 && f <= 9007199254740992 {
		return int(int64(f))
	}
	n, _ := new(big.Float).SetFloat64(f).Int(nil)
	n.Mod(n, two64)
	return int(int64(n.Uint64()))
}
