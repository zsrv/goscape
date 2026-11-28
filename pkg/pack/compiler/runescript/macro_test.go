package runescript

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/zsrv/goscape/pkg/pack/compiler/diagnostics"
)

// TestExpandMacros: which `#name` the macro pass reports, and where. The
// positions and the silences are from a RUN of the bundled runescript 0.9.7
// (tools/compilerdiff probes r-mac-*, with a `[proc,t](int $i)` line before
// each body).
func TestExpandMacros(t *testing.T) {
	for _, tt := range []struct {
		body string
		want []string
	}{
		{"#foo;\n", []string{"2:1: Macro 'foo' is not defined."}},
		{"// #foo\nfoo(1);\n", nil},
		{"mes(\"#foo\");\n", nil},
		{"mes(\"<#foo>\");\n", nil},
		// a `<` in a string opens an expression only a `>` closes: the rest of the file is inside it
		{"mes(\"a<b\");\n#foo;\n", nil},
		{"mes(\"a<b\");\n#foo;\nmes(\">\");\n#bar;\n", []string{"5:1: Macro 'bar' is not defined."}},
		{"#foo(1, 2);\n", []string{"2:1: Macro 'foo' is not defined."}},
		{"#a.b:c+d;\n", []string{"2:1: Macro 'a.b:c+d' is not defined."}},
		// columns count UTF-16 units: one for é, two for an emoji
		{"mes(\"é\"); #foo;\n", []string{"2:11: Macro 'foo' is not defined."}},
		{"mes(\"😀\"); #foo;\n", []string{"2:12: Macro 'foo' is not defined."}},
		// a carriage return is no line end and no column
		{"foo(1);\r#foo;\n", []string{"2:8: Macro 'foo' is not defined."}},
		{"foo(1);\r\n#foo;\r\n\n", []string{"3:1: Macro 'foo' is not defined."}},
		// a string runs over line ends
		{"mes(\"a\n#foo\");\n#bar;\n", []string{"4:1: Macro 'bar' is not defined."}},
		{"//\r#foo;\n#bar;\n", []string{"3:1: Macro 'bar' is not defined."}},
		{"##foo;\n", []string{"2:2: Macro 'foo' is not defined."}},
	} {
		d := &diagnostics.Diagnostics{}
		src := "[proc,t](int $i)\n" + tt.body
		out := expandMacros(src, "t.rs2", d)
		var got []string
		for _, diag := range d.List() {
			if diag.Type != diagnostics.DiagnosticError {
				t.Errorf("%q: a %s diagnostic, want ERROR", tt.body, diag.Type)
			}
			got = append(got, fmt.Sprintf("%d:%d: %s", diag.SourceLocation.Line, diag.SourceLocation.Column, fmt.Sprintf(diag.Message, diag.MessageArgs...)))
		}
		if !slices.Equal(got, tt.want) {
			t.Errorf("%q: reported %q, want %q", tt.body, got, tt.want)
		}
		// the text is the source, less the \r of each \r\n the pass sees
		// outside comments, strings and chars
		if strings.ReplaceAll(out, "\r", "") != strings.ReplaceAll(src, "\r", "") {
			t.Errorf("%q: the text changed: %q", tt.body, out)
		}
	}
	if out := expandMacros("a\r\nb // #\r\n\"c\r\n\"\r\n", "t.rs2", &diagnostics.Diagnostics{}); out != "a\nb // #\r\n\"c\r\n\"\n" {
		t.Errorf("carriage returns: %q", out)
	}
	if out := expandMacros("a\r\nb\r\n", "t.rs2", &diagnostics.Diagnostics{}); out != "a\r\nb\r\n" {
		t.Errorf("a source without # was changed: %q", out)
	}
}

// TestParsePhase_MacroFileRefused: a .macro file in the tree ends the
// compile with an error naming it (DEVIATION: goscape neither reads nor
// expands macros).
func TestParsePhase_MacroFileRefused(t *testing.T) {
	dir := t.TempDir()
	for name, body := range map[string]string{"a.rs2": "[proc,a]\n", "m.macro": "#define m,\nmes(\"a\");\n#enddef\n"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	c := &ServerScriptCompiler{SourcePaths: []string{dir}}
	_, d, err := c.parsePhase("rs2")
	if err != nil {
		t.Fatal(err)
	}
	list := d.List()
	if len(list) != 1 || !d.HasErrors() || filepath.Base(list[0].SourceLocation.Name) != "m.macro" {
		t.Errorf("diagnostics %v, want one error at m.macro", list)
	}
}
