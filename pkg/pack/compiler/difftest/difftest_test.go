package difftest

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestReadVectors_RoundTrip(t *testing.T) {
	text := "# flavour: content\n# seed: 1\n" +
		"### a\n[proc,t]\nreturn;\n=== accept\nSCRIPT 0 [proc,t] key=-1\n" +
		"### b\n[proc,t]\n\nmes(;\n=== reject tree\n3:5: SYNTAX_ERROR: x\n" +
		"### c\n[proc,t]\n=== \n"
	file := filepath.Join(t.TempDir(), "v.txt")
	if err := os.WriteFile(file, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := ReadVectors(file)
	if err != nil {
		t.Fatal(err)
	}
	want := []Vector{
		{Label: "a", Src: "[proc,t]\nreturn;\n", Verdict: Accept, Want: []string{"SCRIPT 0 [proc,t] key=-1"}},
		{Label: "b", Src: "[proc,t]\n\nmes(;\n", Verdict: Reject, TreeOnly: true, Want: []string{"3:5: SYNTAX_ERROR: x"}},
		{Label: "c", Src: "[proc,t]\n"},
	}
	if len(got) != len(want) {
		t.Fatalf("%d vectors, want %d", len(got), len(want))
	}
	var again string
	for i := range want {
		if got[i].Label != want[i].Label || got[i].Src != want[i].Src || got[i].Verdict != want[i].Verdict ||
			got[i].TreeOnly != want[i].TreeOnly || !slices.Equal(got[i].Want, want[i].Want) {
			t.Errorf("vector %d = %+v, want %+v", i, got[i], want[i])
		}
		again += got[i].String()
	}
	if again != Records(text) {
		t.Errorf("written back:\n%s\nwant:\n%s", again, Records(text))
	}
}

func TestScriptPack(t *testing.T) {
	src := "[proc,a](int $x)\n  [proc,indented]\n[label,b]\n[proc,a]\n;[proc,late]\n"
	if got, want := ScriptPack(src), []string{"[proc,a]", "[label,b]"}; !slices.Equal(got, want) {
		t.Errorf("ScriptPack = %v, want %v", got, want)
	}
}

func TestCompare(t *testing.T) {
	diag := func(lines ...string) Result { return Result{Verdict: Reject, Printed: lines} }
	place := []string{"    > x", "    > ^"}
	cases := []struct {
		name      string
		ref, got  Result
		wantClass string
	}{
		{"same", diag("t.rs2:1:2: ERROR: a"), diag("t.rs2:1:2: ERROR: a"), ""},
		{"verdict", Result{Verdict: Accept}, diag("t.rs2:1:2: ERROR: a"), ClassVerdict},
		{"text", diag("t.rs2:1:2: ERROR: a"), diag("t.rs2:1:2: ERROR: b"), ClassDiag},
		{"column", diag("t.rs2:1:2: ERROR: a"), diag("t.rs2:1:3: ERROR: a"), ClassDiag},
		{"place", diag(append([]string{"t.rs2:1:2: ERROR: a"}, place...)...), diag("t.rs2:1:2: ERROR: a", "    > x", "    >  ^"), ClassDiag},
		{"syntax wording", diag("t.rs2:1:2: SYNTAX_ERROR: a", "    > x", "    > ^"), diag("t.rs2:1:2: SYNTAX_ERROR: other words"), ""},
		{"syntax later ones", diag("t.rs2:1:2: SYNTAX_ERROR: a", "t.rs2:4:1: SYNTAX_ERROR: b"), diag("t.rs2:1:2: SYNTAX_ERROR: a"), ""},
		{"syntax position", diag("t.rs2:1:2: SYNTAX_ERROR: a"), diag("t.rs2:1:3: SYNTAX_ERROR: a"), ClassSyntaxPos},
		{"syntax missing", diag("t.rs2:1:2: SYNTAX_ERROR: a"), diag("t.rs2:1:2: ERROR: a"), ClassSyntaxPos},
		{"beside a syntax error", diag("t.rs2:1:2: SYNTAX_ERROR: a", "t.rs2:3:1: ERROR: lit"), diag("t.rs2:1:2: SYNTAX_ERROR: a"), ClassDiag},
		{"throw text", Result{Verdict: Throw, Thrown: "a"}, Result{Verdict: Throw, Thrown: "b"}, ClassThrow},
		{"warning", Result{Verdict: Accept, Printed: []string{"t.rs2:1:2: WARNING: a"}}, Result{Verdict: Accept}, ClassWarn},
		{"code", Result{Verdict: Accept, Scripts: []string{"SCRIPT 0 a"}}, Result{Verdict: Accept, Scripts: []string{"SCRIPT 0 b"}}, ClassCode},
		{"bytes", Result{Verdict: Accept, Scripts: []string{"SCRIPT 0 a"}, Raw: []string{"RAW 0 1 t.rs2"}}, Result{Verdict: Accept, Scripts: []string{"SCRIPT 0 a"}, Raw: []string{"RAW 0 2 t.rs2"}}, ClassRaw},
		{"panic", diag("t.rs2:1:2: ERROR: a"), Result{Verdict: Panic, Thrown: "nil"}, ClassPanic},
		{"hang", diag("t.rs2:1:2: ERROR: a"), Result{Verdict: Hang}, ClassHang},
	}
	for _, c := range cases {
		if got := Compare(c.ref, c.got); got != c.wantClass {
			t.Errorf("%s: Compare = %q, want %q", c.name, got, c.wantClass)
		}
	}
}

func TestCheck(t *testing.T) {
	v := Vector{Verdict: Reject, Want: []string{"1:2: SYNTAX_ERROR: a", "2:1: SYNTAX_ERROR: b", "3:1: ERROR: lit"}}
	if !Check(v, Result{Verdict: Reject, Printed: []string{"t.rs2:1:2: SYNTAX_ERROR: other", "    > x", "t.rs2:3:1: ERROR: lit"}}) {
		t.Error("the first syntax error's position and the other diagnostics are the same: want a match")
	}
	if Check(v, Result{Verdict: Reject, Printed: []string{"t.rs2:1:2: SYNTAX_ERROR: a"}}) {
		t.Error("a diagnostic that is no syntax error is missing: want no match")
	}
	if Check(v, Result{Verdict: Reject, Printed: []string{"t.rs2:1:3: SYNTAX_ERROR: a", "t.rs2:3:1: ERROR: lit"}}) {
		t.Error("the first syntax error is elsewhere: want no match")
	}
	throw := Vector{Verdict: Throw, Want: []string{"Not supported."}}
	if !Check(throw, Result{Verdict: Throw, Thrown: "Not supported."}) || Check(throw, Result{Verdict: Throw, Thrown: "x"}) {
		t.Error("a throw matches by its message")
	}
}
