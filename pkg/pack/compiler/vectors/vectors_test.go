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

// A vector's tree may hold more files than its source: `+++ <path>` lines
// divide them.
func TestFiles(t *testing.T) {
	source, files, err := Files("[proc,t]\n#m\n+++ m.macro\n#define m,\n\n#enddef\n\n+++ sub/n.macro\n+++ empty.macro\n+++ last.macro\nx\n")
	if err != nil {
		t.Fatal(err)
	}
	want := []File{{"m.macro", "#define m,\n\n#enddef\n\n"}, {"sub/n.macro", ""}, {"empty.macro", ""}, {"last.macro", "x\n"}}
	if source != "[proc,t]\n#m\n" || !reflect.DeepEqual(files, want) {
		t.Errorf("Files = %q, %q; want %q", source, files, want)
	}
	if source, files, err := Files("[proc,t]\nx +++ y\n"); source != "[proc,t]\nx +++ y\n" || files != nil || err != nil {
		t.Errorf("a source alone: %q, %q, %v", source, files, err)
	}
	if source, files, err := Files("+++ m.macro\nx\n"); source != "" || len(files) != 1 || err != nil {
		t.Errorf("an empty source: %q, %q, %v", source, files, err)
	}
	for _, src := range []string{"x\n+++ ../m.macro\n", "x\n+++ /m.macro\n", "x\n+++ t.rs2\n", "x\n+++ engine.rs2\n", "x\n+++ content/m.macro\n",
		"x\n+++ a/../m.macro\n", "x\n+++ \n", "x\n+++ m.macro\n+++ m.macro\n", "x\n+++ m.macro\r\n"} {
		if _, _, err := Files(src); err == nil || ValidSource(src) {
			t.Errorf("%q is a vector's source", src)
		}
	}
	// the pack step numbers the scripts of the source as written, and of
	// no other file
	if got := ScriptPack("[proc,a]\n#m\n[proc,#n]\n+++ m.macro\n#define m,\n[proc,b]\n#enddef\n"); !reflect.DeepEqual(got, []string{"[proc,a]", "[proc,#n]"}) {
		t.Errorf("ScriptPack = %q", got)
	}
}

// The NOTE that follows a diagnostic inside a macro's expansion is a
// diagnostic line; the NOTE of a syntax error that is not compared goes
// with it.
func TestComparable_MacroNotes(t *testing.T) {
	printed := "/tree/scripts/t.rs2:2:1: ERROR: Type mismatch.\n    > #bad\n    > ^\n/tree/scripts/sub/m.macro:2:14: NOTE: expanded from macro 'bad'\n" +
		"    > def_int $b = \"a\";\n/tree/scripts/m.macro:4:1: ERROR: Encountered #enddef without a matching #define.\n"
	diags := Diagnostics(printed)
	if want := []string{"2:1: ERROR: Type mismatch.", "m.macro:2:14: NOTE: expanded from macro 'bad'", "m.macro:4:1: ERROR: Encountered #enddef without a matching #define."}; !reflect.DeepEqual(diags, want) {
		t.Errorf("Diagnostics = %q, want %q", diags, want)
	}
	got := Comparable(Reject, []string{
		"2:1: ERROR: Type mismatch.",
		"m.macro:2:14: NOTE: expanded from macro 'bad'",
		"2:1: SYNTAX_ERROR: token recognition error at: '#'",
		"m.macro:3:1: NOTE: expanded from macro 'm'",
		"2:1: SYNTAX_ERROR: missing ';' at 'n'",
		"m.macro:3:9: NOTE: expanded from macro 'm'",
		"3:1: SYNTAX_ERROR: missing ';' at 'x'",
		"3:4: WARNING: Value is discarded.",
		"m.macro:5:1: NOTE: expanded from macro 'w'",
	})
	want := []string{"2:1: ERROR: Type mismatch.", "m.macro:2:14: NOTE: expanded from macro 'bad'", "2:1: SYNTAX_ERROR", "m.macro:3:1: NOTE: expanded from macro 'm'",
		"3:4: WARNING: Value is discarded.", "m.macro:5:1: NOTE: expanded from macro 'w'"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Comparable = %q, want %q", got, want)
	}
}
