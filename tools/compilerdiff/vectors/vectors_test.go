package vectors

import (
	"reflect"
	"testing"
)

func TestFixtureRoundTrip(t *testing.T) {
	recs := []Record{
		{Label: "a-1", Src: "[proc,a]\nreturn;\n", Verdict: Accept, Want: []string{"SCRIPT 0 [proc,a] …"}},
		{Label: "a-2", Src: "[proc,a]\nreturn", Verdict: Reject, TreeOnly: true, Want: []string{"2:7: SYNTAX_ERROR: x"}},
		{Label: "a-3", Src: "[proc,a]\r\n### b\n=== reject\n", Verdict: Throw, Want: []string{"java.lang.IllegalStateException: x"}},
		{Label: "a-4", Src: "\n", Verdict: Accept},
	}
	text := ""
	for _, r := range recs {
		text += r.Format()
	}
	got, err := ReadFixture(text)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, recs) {
		t.Errorf("read back\n%#v\nwant\n%#v", got, recs)
	}
}

func TestCompare(t *testing.T) {
	d := func(line, col int, kind, text string) Diag {
		return Diag{File: "t.rs2", Line: line, Col: col, Kind: kind, Text: text}
	}
	cases := []struct {
		name     string
		ref, got Result
		want     string
	}{
		{"same", Result{Verdict: Reject, Diags: []Diag{d(1, 2, "ERROR", "x")}}, Result{Verdict: Reject, Diags: []Diag{d(1, 2, "ERROR", "x")}}, ""},
		{"verdict", Result{Verdict: Accept}, Result{Verdict: Reject}, "VERDICT ref=accept go=reject"},
		{"syntax wording is not compared", Result{Verdict: Reject, Diags: []Diag{d(1, 2, "SYNTAX_ERROR", "x")}}, Result{Verdict: Reject, Diags: []Diag{d(1, 2, "SYNTAX_ERROR", "y")}}, ""},
		{"later syntax errors are not compared", Result{Verdict: Reject, Diags: []Diag{d(1, 2, "SYNTAX_ERROR", "x"), d(3, 1, "SYNTAX_ERROR", "z")}}, Result{Verdict: Reject, Diags: []Diag{d(1, 2, "SYNTAX_ERROR", "y")}}, ""},
		{"syntax position", Result{Verdict: Reject, Diags: []Diag{d(1, 2, "SYNTAX_ERROR", "x")}}, Result{Verdict: Reject, Diags: []Diag{d(1, 3, "SYNTAX_ERROR", "x")}}, "SYNTAX-POS"},
		{"text", Result{Verdict: Reject, Diags: []Diag{d(1, 2, "ERROR", "x")}}, Result{Verdict: Reject, Diags: []Diag{d(1, 2, "ERROR", "y")}}, "DIAG-TEXT"},
		{"count", Result{Verdict: Reject, Diags: []Diag{d(1, 2, "ERROR", "x")}}, Result{Verdict: Reject, Diags: []Diag{d(1, 2, "ERROR", "x"), d(2, 1, "HINT", "h")}}, "DIAG-COUNT"},
		{"throw", Result{Verdict: Throw, Thrown: "a"}, Result{Verdict: Throw, Thrown: "b"}, "THROW-TEXT"},
		{"code", Result{Verdict: Accept, Scripts: []string{"a"}}, Result{Verdict: Accept, Scripts: []string{"b"}}, "CODE"},
		{"bytes", Result{Verdict: Accept, Dat: "1"}, Result{Verdict: Accept, Dat: "2"}, "BYTES"},
		{"a Go panic", Result{Verdict: Throw, Thrown: "x"}, Result{Verdict: Throw, Thrown: "runtime error: index out of range"}, "GO-PANIC"},
	}
	for _, tc := range cases {
		if got := Compare(tc.ref, tc.got, Options{Bytes: true, Excerpts: true}); got != tc.want {
			t.Errorf("%s: %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestParseDiags(t *testing.T) {
	printed := "/w/src/t.rs2:2:5: ERROR: 'x' could not be resolved to a symbol.\n    > mes(x);\n    >     ^\n/w/src/sub/u.rs2:1:1: HINT: here\n"
	got := ParseDiags(printed, "/w/src")
	want := []Diag{
		{File: "t.rs2", Line: 2, Col: 5, Kind: "ERROR", Text: "'x' could not be resolved to a symbol.", Excerpt: []string{"mes(x);", "    ^"}},
		{File: "sub/u.rs2", Line: 1, Col: 1, Kind: "HINT", Text: "here"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %#v", got)
	}
}
