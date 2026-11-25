package pack

import (
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestLoadConstants_HappyPath(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "scripts", "a.constant"),
		"^FOO=100\nBAR=hello\n")
	writeFile(t, filepath.Join(dir, "scripts", "sub", "b.constant"),
		"BAZ=world\n")
	ClearFsCache()
	c, err := LoadConstants(dir)
	if err != nil {
		t.Fatal(err)
	}
	if c["FOO"] != "100" {
		t.Errorf("FOO=%q, want 100", c["FOO"])
	}
	if c["BAR"] != "hello" {
		t.Errorf("BAR=%q, want hello", c["BAR"])
	}
	if c["BAZ"] != "world" {
		t.Errorf("BAZ=%q, want world", c["BAZ"])
	}
}

// TestLoadConstants_LineRules pins loadConstants (PackShared.ts:264-288
// @3c16994c) line by line. Empty lines and lines starting with `//` are
// skipped; parts are trimmed; a trailing comment is part of the value.
func TestLoadConstants_LineRules(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "scripts", "a.constant"),
		"\n// a comment\nFOO=1\r\n\n ^BAR = 2 // two\n^^BAZ=3\ncaf\xc3\xa9=4\n")
	ClearFsCache()
	c, err := LoadConstants(dir)
	if err != nil {
		t.Fatal(err)
	}
	want := Constants{"FOO": "1", "BAR": "2 // two", "^BAZ": "3", "cafC)": "4"}
	if !maps.Equal(c, want) {
		t.Fatalf("c=%q, want %q", c, want)
	}
}

// TestLoadConstants_BadDeclarations pins the `parts.length !== 2` throw
// (PackShared.ts:272-274 @3c16994c). Go used to skip whitespace-only and indented
// comment lines and to accept a value containing `=`; TS rejects all three.
func TestLoadConstants_BadDeclarations(t *testing.T) {
	for _, body := range []string{
		"FOO=1\n   \n",       // whitespace-only line: not empty, no '='
		"FOO=1\n  // note\n", // indented comment: does not start with //
		"FOO=a=b\n",          // three parts
		"FOO\n",              // one part
	} {
		dir := t.TempDir()
		writeFile(t, filepath.Join(dir, "scripts", "a.constant"), body)
		ClearFsCache()
		_, err := LoadConstants(dir)
		if err == nil || !strings.Contains(err.Error(), "bad constant declaration on line: ") {
			t.Errorf("%q: err = %v, want a bad-constant-declaration error", body, err)
		}
	}
}

func TestLoadConstants_DuplicateNameErrors(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "scripts", "a.constant"),
		"FOO=1\nFOO=2\n")
	ClearFsCache()
	_, err := LoadConstants(dir)
	if err == nil {
		t.Fatal("want duplicate-constant error, got nil")
	}
	if !strings.Contains(err.Error(), "duplicate") || !strings.Contains(err.Error(), "FOO") {
		t.Fatalf("err=%v", err)
	}
}

func TestLoadConstants_MissingScriptsDirReturnsEmpty(t *testing.T) {
	dir := t.TempDir()
	ClearFsCache()
	c, err := LoadConstants(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(c) != 0 {
		t.Fatalf("want empty, got %v", c)
	}
}

func TestSubstituteConstants_Table(t *testing.T) {
	c := Constants{"FOO": "100", "BAR": "hello"}
	cases := []struct {
		in   string
		want string
	}{
		{"^FOO", "100"},
		{"^FOO\n", "100\n"},
		{"^FOO\r", "100\r"},
		{"^FOO,extra", "100,extra"},
		{"^FOO extra", "100 extra"},
		{"prefix ^FOO", "prefix 100"},
		{"^FOO,^BAR", "100,hello"},
		{"^MISSING", "^MISSING"},                 // absent — literal preserved
		{"no_sub_here", "no_sub_here"},           // no caret at all
		{"^FOOBAR_no_match", "^FOOBAR_no_match"}, // FOOBAR_no_match not in map
		{"", ""},
	}
	for _, tc := range cases {
		t.Run(tc.in, func(t *testing.T) {
			got := substituteConstants(tc.in, c)
			if got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}
