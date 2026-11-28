package vectors

import (
	"reflect"
	"testing"
)

// A file of vectors reads back as written, whatever the sources end in —
// blank lines included — with or without results.
func TestFormatParse_RoundTrip(t *testing.T) {
	vs := []Vector{
		{Label: "a", Src: "[proc,t]\nmes(\"a\");\n"},
		{Label: "b", Src: "[proc,t]\n\n\n"},
		{Label: "c", Src: "\n"},
		{Label: "d", Src: "[proc,t]\r\n", Verdict: Reject, Out: []string{"1:1: ERROR: x"}},
		{Label: "e", Src: "[proc,t]\n\n", Verdict: Accept, TreeOnly: true, Out: []string{"SCRIPT 0"}},
		{Label: "f", Src: "x\n\n"},
	}
	got, err := Parse(Format(vs))
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, vs) {
		t.Errorf("read back\n%#v\nwritten\n%#v", got, vs)
	}
	// hand-written sources: no `===` lines
	got, err = Parse([]byte("### a\nx\n\n### b\ny\n\n"))
	if err != nil {
		t.Fatal(err)
	}
	want := []Vector{{Label: "a", Src: "x\n\n"}, {Label: "b", Src: "y\n\n"}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("sources alone read as %#v, want %#v", got, want)
	}
}

// Of a file's syntax errors only the first one's position is compared;
// everything else is compared whole.
func TestComparable(t *testing.T) {
	got := Comparable(Reject, []string{
		"3:5: ERROR: Macro 'x' is not defined.",
		"3:5: SYNTAX_ERROR: token recognition error at: '#'",
		"4:1: SYNTAX_ERROR: missing ';' at 'x'",
		"engine.rs2:9:2: SYNTAX_ERROR: whatever",
		"9:9: WARNING: Value is discarded.",
	})
	want := []string{"3:5: ERROR: Macro 'x' is not defined.", "3:5: SYNTAX_ERROR", "9:9: WARNING: Value is discarded."}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Comparable = %q, want %q", got, want)
	}
	throw := []string{"1:1: SYNTAX_ERROR: not a diagnostic, a throw's text"}
	if got := Comparable(Throw, throw); !reflect.DeepEqual(got, throw) {
		t.Errorf("a throw's text was cut: %q", got)
	}
}
