package util

import "testing"

// TestLowerLatin1MatchesJS checks every Latin-1 byte against
// String.fromCharCode(b).toLowerCase(), run under bun: the map lists the
// bytes JavaScript changes and what they become; every other byte must come
// back unchanged.
func TestLowerLatin1MatchesJS(t *testing.T) {
	changed := map[byte]byte{65: 97, 66: 98, 67: 99, 68: 100, 69: 101, 70: 102, 71: 103, 72: 104, 73: 105, 74: 106, 75: 107, 76: 108, 77: 109, 78: 110, 79: 111, 80: 112, 81: 113, 82: 114, 83: 115, 84: 116, 85: 117, 86: 118, 87: 119, 88: 120, 89: 121, 90: 122, 192: 224, 193: 225, 194: 226, 195: 227, 196: 228, 197: 229, 198: 230, 199: 231, 200: 232, 201: 233, 202: 234, 203: 235, 204: 236, 205: 237, 206: 238, 207: 239, 208: 240, 209: 241, 210: 242, 211: 243, 212: 244, 213: 245, 214: 246, 216: 248, 217: 249, 218: 250, 219: 251, 220: 252, 221: 253, 222: 254}
	for b := range 256 {
		want := byte(b)
		if w, ok := changed[byte(b)]; ok {
			want = w
		}
		got := LowerLatin1(string([]byte{byte(b)}))
		if len(got) != 1 || got[0] != want {
			t.Errorf("LowerLatin1(%#02x) = % x, want %#02x", b, got, want)
		}
	}
	// A whole string, bytes above 0x7f included (the JS result of
	// "\xc9t\xa7X".toLowerCase() is e9 74 a7 78).
	if got := LowerLatin1("\xc9t\xa7X"); got != "\xe9t\xa7x" {
		t.Errorf("LowerLatin1 = % x, want e9 74 a7 78", got)
	}
	if s := "already lower \xe9"; LowerLatin1(s) != s {
		t.Error("a string with nothing to change must come back unchanged")
	}
}
