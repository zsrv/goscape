package util

import "testing"

func TestFromBase37InvalidNameUpperBound(t *testing.T) {
	// 6582952005840035281 = 37**12 — sentinel TS line 38.
	if got := FromBase37(6582952005840035281); got != "invalid_name" {
		t.Errorf("upper-bound FromBase37: got %q, want %q", got, "invalid_name")
	}
}

func TestFromBase37InvalidNameMod37(t *testing.T) {
	// Any nonzero multiple of 37 must return "invalid_name" per TS
	// JString.ts:42-44. Pre-NAI-72 goscape returns the decoded string.
	cases := []uint64{37, 74, 1369, 37 * 12345}
	for _, v := range cases {
		if got := FromBase37(v); got != "invalid_name" {
			t.Errorf("FromBase37(%d): got %q, want %q", v, got, "invalid_name")
		}
	}
}

func TestFromBase37ValidNameDecodes(t *testing.T) {
	// Sanity check: a valid encoded name round-trips through ToBase37.
	name := "alice"
	encoded := ToBase37(name)
	if got := FromBase37(encoded); got != name {
		t.Errorf("FromBase37(ToBase37(%q)): got %q, want %q", name, got, name)
	}
}

func TestToDisplayName(t *testing.T) {
	// Expected values are what util/JString.ts @3c16994c returns under a
	// JS runtime. This pin's toBase37 does not divide trailing zero digits
	// out, so a name ending in '_' (a zero digit) is a multiple of 37 and
	// decodes as "invalid_name". "alice_smith_jr" is 14 chars; the 12-char
	// encode truncation drops the "jr" and leaves the trailing '_'.
	cases := []struct {
		in   string
		want string
	}{
		{"", "Invalid Name"},
		{"alice", "Alice"},
		{"user_two", "User Two"},
		{"USER_TWO", "User Two"},           // case-insensitive via base37 round-trip
		{"player1", "Player1"},             // digits inside a token
		{"alice_", "Invalid Name"},         // trailing '_' → multiple of 37
		{"alice_smith_", "Invalid Name"},   // multi-word + trailing '_'
		{"alice_smith_jr", "Invalid Name"}, // 14-char input, truncated at 12 → ends in '_'
		{" bob ", "Bob"},                   // trimmed first
		{"bob-", "Invalid Name"},           // any trailing non-alphanumeric is a zero digit
		{"a.b", "A B"},                     // an interior one reads back as '_'
		{"_bob", "Bob"},                    // a leading zero digit vanishes
	}
	for _, c := range cases {
		if got := ToDisplayName(c.in); got != c.want {
			t.Errorf("ToDisplayName(%q): got %q, want %q", c.in, got, c.want)
		}
	}
}

// TestToBase37KeepsTrailingZeroDigits pins TS toBase37 at this pin
// (util/JString.ts:1-22 @3c16994c), which has no divide-out loop: a
// trailing character outside [A-Za-z0-9] stays in the value as a zero digit.
// The numbers are that function's output under a JS runtime. (This test
// used to assert the divide-out, which is the 225 and 254+ behaviour.)
func TestToBase37KeepsTrailingZeroDigits(t *testing.T) {
	cases := []struct {
		in   string
		want uint64
	}{
		{"alice", 2494434},
		{"alice_", 92294058},    // 2494434 * 37
		{"alice__", 3414880146}, // 2494434 * 37 * 37
		{"alice_smith_", 236801303346760551},
		{"bob-", 121915},
		{" bob ", 3295},
		{"_bob", 3295},
		{"user_two", 2042698704493},
	}
	for _, c := range cases {
		if got := ToBase37(c.in); got != c.want {
			t.Errorf("ToBase37(%q): got %d, want %d", c.in, got, c.want)
		}
	}
	for _, in := range []string{"alice_", "bob-", "alice_smith_"} {
		if got := ToSafeName(in); got != "invalid_name" {
			t.Errorf("ToSafeName(%q): got %q, want invalid_name", in, got)
		}
	}
}
