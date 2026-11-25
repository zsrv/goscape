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
	// A name whose encoding ends in a zero digit does not round-trip at
	// this pin: toBase37 has no divide-out loop (JString.ts:1-22
	// @9aadcec4), the value is a multiple of 37 and fromBase37 answers
	// "invalid_name". "alice_smith_jr" is 14 chars; only the first 12 are
	// encoded (JString.ts:5), and the 12th is the '_'.
	cases := []struct {
		in   string
		want string
	}{
		{"", "Invalid Name"},
		{"alice", "Alice"},
		{"user_two", "User Two"},
		{"USER_TWO", "User Two"},           // case-insensitive via base37 round-trip
		{"player1", "Player1"},             // digits inside a token
		{"alice_", "Invalid Name"},         // trailing '_': a multiple of 37
		{"alice_smith_", "Invalid Name"},   // multi-word + trailing '_'
		{"alice_smith_jr", "Invalid Name"}, // 14-char input, truncated at the 12th char, a '_'
	}
	for _, c := range cases {
		if got := ToDisplayName(c.in); got != c.want {
			t.Errorf("ToDisplayName(%q): got %q, want %q", c.in, got, c.want)
		}
	}
}

// TestToBase37KeepsTrailingZeroDigits pins TS toBase37 at this pin
// (util/JString.ts:1-22 @9aadcec4), which has no divide-out loop: a
// character the table maps to 0 at the END of the name ('_' or other
// punctuation; spaces are trimmed first) leaves the value a multiple of 37,
// and fromBase37 turns every such value into "invalid_name"
// (JString.ts:42-44). Expected values are 37-multiples of the encoding of
// "alice", as `l *= 37n` produces them.
func TestToBase37KeepsTrailingZeroDigits(t *testing.T) {
	base := ToBase37("alice")
	if base%37 == 0 {
		t.Fatalf("test fixture invariant: ToBase37(%q) = %d unexpectedly divisible by 37", "alice", base)
	}
	cases := []struct {
		in   string
		want uint64
	}{
		{"alice", base},
		{"alice ", base},      // trailing space: trimmed before encoding
		{"alice_", base * 37}, // trailing '_' is a zero digit and stays
		{"alice__", base * 37 * 37},
		{"alice-", base * 37}, // so is any character outside a-z, 0-9
	}
	for _, c := range cases {
		if got := ToBase37(c.in); got != c.want {
			t.Errorf("ToBase37(%q): got %d, want %d", c.in, got, c.want)
		}
	}
	for _, in := range []string{"alice_", "alice__", "alice-"} {
		if got := ToSafeName(in); got != "invalid_name" {
			t.Errorf("ToSafeName(%q): got %q, want \"invalid_name\"", in, got)
		}
	}
	if got := ToSafeName("alice smith"); got != "alice_smith" {
		t.Errorf("ToSafeName(\"alice smith\"): got %q, want \"alice_smith\" (an inner zero digit is fine)", got)
	}
}
