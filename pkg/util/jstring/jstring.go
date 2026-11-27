package util

import (
	"strings"
)

var base37Lookup = []uint8{
	'_', 'a', 'b', 'c', 'd', 'e', 'f', 'g', 'h', 'i',
	'j', 'k', 'l', 'm', 'n', 'o', 'p', 'q', 'r', 's',
	't', 'u', 'v', 'w', 'x', 'y', 'z',
	'0', '1', '2', '3', '4', '5', '6', '7', '8', '9',
}

func ToBase37(s string) uint64 {
	s = strings.TrimSpace(s)
	var l uint64 = 0

	for i := 0; i < len(s) && i < 12; i++ {
		c := uint64(s[i])
		l *= 37

		if c >= 0x41 && c <= 0x5A { // A-Z
			l += (c + 1) - 0x41
		} else if c >= 0x61 && c <= 0x7A { // a-z
			l += (c + 1) - 0x61
		} else if c >= 0x30 && c <= 0x39 { // 0-9
			l += (c + 27) - 0x30
		}
	}

	// No divide-out loop: TS toBase37 at this pin ends here
	// (util/JString.ts:1-22 @9aadcec4). A name whose last encoded character
	// is one the table maps to 0 — a trailing '_', or any other trailing
	// punctuation; trailing spaces were trimmed above — therefore encodes to
	// a multiple of 37, which fromBase37 reads back as "invalid_name"
	// (JString.ts:42-44). goscape carried the 225-era loop that strips such
	// trailing zero digits, so "alice_" encoded as "alice" here and as an
	// invalid name in TS.
	return l
}

func FromBase37(v uint64) string {
	// >= 37 to the 12th power
	if v >= 6582952005840035281 {
		return "invalid_name"
	}

	// Mirrors TS JString.ts:42-44 — values divisible by 37 are invalid
	// (NAI-72: surfaced by social handler invalid_name gate).
	if v%37 == 0 {
		return "invalid_name"
	}

	l := 0
	chars := make([]uint8, 12)
	for v != 0 {
		l1 := v
		v /= 37
		chars[11-l] = base37Lookup[l1-v*37]
		l += 1
	}

	return string(chars[12-l:])
}

func ToTitleCase(s string) string {
	return strings.Title(s)
}

func ToSafeName(s string) string {
	return FromBase37(ToBase37(s))
}

func ToDisplayName(s string) string {
	return ToTitleCase(strings.ReplaceAll(ToSafeName(s), "_", " "))
}

// LowerLatin1 is JavaScript's String.prototype.toLowerCase for a string whose
// bytes are Latin-1 characters, which is what every string read off the wire
// is in Engine-TS (Packet.gjstr builds it with String.fromCharCode per byte).
// A-Z and the accented capitals 0xC0-0xDE, except the multiplication sign
// 0xD7, move down by 0x20; every other byte is unchanged.
//
// strings.ToLower is not a substitute: it treats the string as UTF-8, so a
// lone byte of 0x80 or above becomes U+FFFD.
func LowerLatin1(s string) string {
	for i := range len(s) {
		if lowerLatin1Byte(s[i]) == s[i] {
			continue
		}
		b := []byte(s)
		for j := i; j < len(b); j++ {
			b[j] = lowerLatin1Byte(b[j])
		}
		return string(b)
	}
	return s
}

func lowerLatin1Byte(c byte) byte {
	if ('A' <= c && c <= 'Z') || (0xc0 <= c && c <= 0xde && c != 0xd7) {
		return c + 0x20
	}
	return c
}
