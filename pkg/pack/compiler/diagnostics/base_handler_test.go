// pkg/pack/compiler/diagnostics/base_handler_test.go
package diagnostics

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/zsrv/goscape/pkg/pack/compiler/lexer"
)

// writeFile is a test helper used across base_handler_test.go to seed
// fixture files into t.TempDir() before invoking the handler.
func writeFile(t *testing.T, path, content string) error {
	t.Helper()
	return os.WriteFile(path, []byte(content), 0o644)
}

// TestBaseDiagnosticsHandler_FormatsLocationTypeMessage pins the TS L98
// "<path>:<line>:<column>: <type>: <message>" header line. Mirrors TS
// BaseDiagnosticsHandler.handleShared L100.
func TestBaseDiagnosticsHandler_FormatsLocationTypeMessage(t *testing.T) {
	tmp := filepath.Join(t.TempDir(), "f.rs2")
	// File contents don't matter for this test; we only assert the header.
	if err := writeFile(t, tmp, "irrelevant\n"); err != nil {
		t.Fatalf("write tmp: %v", err)
	}

	var buf bytes.Buffer
	h := &BaseDiagnosticsHandler{Out: &buf}
	d := &Diagnostics{}
	d.Report(Diagnostic{
		Type:           DiagnosticError,
		SourceLocation: lexer.NodeSourceLocation{Name: tmp, Line: 1, Column: 1},
		Message:        "boom",
	})

	h.HandleParse(d)

	got := buf.String()
	want := tmp + ":1:1: ERROR: boom"
	if !strings.Contains(got, want) {
		t.Errorf("output missing header %q; got:\n%s", want, got)
	}
}

// TestBaseDiagnosticsHandler_RendersSourceLineAndCaret pins the source-line
// readout (with tabs expanded to 4 spaces) and the caret-pointer offset.
// Mirrors TS handleShared L102-116. The test file uses a literal tab on
// line 2 col 2 (1-based: '\t' is col 1, 'h' is col 2) — so caret offset =
// tabCount*3 + (col-1) = 3 + 1 = 4 spaces.
func TestBaseDiagnosticsHandler_RendersSourceLineAndCaret(t *testing.T) {
	tmp := filepath.Join(t.TempDir(), "f.rs2")
	if err := writeFile(t, tmp, "line1\n\thello\nline3\n"); err != nil {
		t.Fatalf("write tmp: %v", err)
	}

	var buf bytes.Buffer
	h := &BaseDiagnosticsHandler{Out: &buf}
	d := &Diagnostics{}
	d.Report(Diagnostic{
		Type:           DiagnosticError,
		SourceLocation: lexer.NodeSourceLocation{Name: tmp, Line: 2, Column: 2},
		Message:        "bad",
	})

	h.HandleParse(d)

	got := buf.String()
	wantSrc := "    >     hello" // 4-space prefix + tab-expanded "    hello"
	wantCaret := "    > " + strings.Repeat(" ", 4) + "^"
	if !strings.Contains(got, wantSrc) {
		t.Errorf("output missing source line %q; got:\n%s", wantSrc, got)
	}
	if !strings.Contains(got, wantCaret) {
		t.Errorf("output missing caret line %q; got:\n%s", wantCaret, got)
	}
}

// TestBaseDiagnosticsHandler_LineOutOfBoundsSkipsSource asserts no `>` line
// is emitted when the diagnostic line exceeds the file length. The header
// still prints.
func TestBaseDiagnosticsHandler_LineOutOfBoundsSkipsSource(t *testing.T) {
	tmp := filepath.Join(t.TempDir(), "f.rs2")
	if err := writeFile(t, tmp, "a\nb\nc\n"); err != nil {
		t.Fatalf("write tmp: %v", err)
	}

	var buf bytes.Buffer
	h := &BaseDiagnosticsHandler{Out: &buf}
	d := &Diagnostics{}
	d.Report(Diagnostic{
		Type:           DiagnosticError,
		SourceLocation: lexer.NodeSourceLocation{Name: tmp, Line: 99, Column: 1},
		Message:        "oob",
	})

	h.HandleParse(d)

	got := buf.String()
	if !strings.Contains(got, "ERROR: oob") {
		t.Errorf("header missing; got:\n%s", got)
	}
	if strings.Contains(got, "    >") {
		t.Errorf("source/caret line should be skipped; got:\n%s", got)
	}
}

// TestBaseDiagnosticsHandler_FileMissingSkipsSource asserts no panic + no
// `>` line when the path does not exist on disk. The header still prints.
func TestBaseDiagnosticsHandler_FileMissingSkipsSource(t *testing.T) {
	var buf bytes.Buffer
	h := &BaseDiagnosticsHandler{Out: &buf}
	d := &Diagnostics{}
	d.Report(Diagnostic{
		Type:           DiagnosticError,
		SourceLocation: lexer.NodeSourceLocation{Name: "/nonexistent/path.rs2", Line: 1, Column: 1},
		Message:        "ghost",
	})

	h.HandleParse(d) // must not panic
	got := buf.String()
	if !strings.Contains(got, "ERROR: ghost") {
		t.Errorf("header missing; got:\n%s", got)
	}
	if strings.Contains(got, "    >") {
		t.Errorf("source/caret line should be skipped; got:\n%s", got)
	}
}

// TestBaseDiagnosticsHandler_MessageArgsFormatted pins that printf-style
// %s verbs in Message are substituted from MessageArgs (mirrors TS L100
// `util.format(message, ...messageArgs)`).
func TestBaseDiagnosticsHandler_MessageArgsFormatted(t *testing.T) {
	var buf bytes.Buffer
	h := &BaseDiagnosticsHandler{Out: &buf}
	d := &Diagnostics{}
	d.Report(Diagnostic{
		Type:           DiagnosticError,
		SourceLocation: lexer.NodeSourceLocation{Name: "x", Line: 1, Column: 1},
		Message:        "bad %s",
		MessageArgs:    []any{"foo"},
	})

	h.HandleParse(d)

	if !strings.Contains(buf.String(), "ERROR: bad foo") {
		t.Errorf("MessageArgs not formatted; got:\n%s", buf.String())
	}
}

// TestBaseDiagnosticsHandler_AllFourPhaseMethodsDispatchSame pins TS
// L58-72: each of the four HandleXxx methods delegates to handleShared
// with identical output.
func TestBaseDiagnosticsHandler_AllFourPhaseMethodsDispatchSame(t *testing.T) {
	mkDiag := func() *Diagnostics {
		d := &Diagnostics{}
		d.Report(Diagnostic{
			Type:           DiagnosticError,
			SourceLocation: lexer.NodeSourceLocation{Name: "x", Line: 1, Column: 1},
			Message:        "shared",
		})
		return d
	}

	captures := []string{}
	for _, call := range []func(h *BaseDiagnosticsHandler, d *Diagnostics){
		func(h *BaseDiagnosticsHandler, d *Diagnostics) { h.HandleParse(d) },
		func(h *BaseDiagnosticsHandler, d *Diagnostics) { h.HandleTypeChecking(d) },
		func(h *BaseDiagnosticsHandler, d *Diagnostics) { h.HandleCodeGeneration(d) },
		func(h *BaseDiagnosticsHandler, d *Diagnostics) { h.HandlePointerChecking(d) },
	} {
		var buf bytes.Buffer
		call(&BaseDiagnosticsHandler{Out: &buf}, mkDiag())
		captures = append(captures, buf.String())
	}

	for i := 1; i < len(captures); i++ {
		if captures[i] != captures[0] {
			t.Errorf("phase method %d output diverges:\nfirst:\n%s\nthis:\n%s", i, captures[0], captures[i])
		}
	}
}

// TestBaseDiagnosticsHandler_NoOsExit pins NAI-211-D-NO-PROCESS-EXIT:
// even when diagnostics contain ERRORs, handleShared returns normally
// (no os.Exit). Test-process survival is the assertion.
func TestBaseDiagnosticsHandler_NoOsExit(t *testing.T) {
	var buf bytes.Buffer
	h := &BaseDiagnosticsHandler{Out: &buf}
	d := &Diagnostics{}
	d.Report(Diagnostic{
		Type:           DiagnosticError,
		SourceLocation: lexer.NodeSourceLocation{Name: "x", Line: 1, Column: 1},
		Message:        "fatal-but-not-really",
	})
	if !d.HasErrors() {
		t.Fatal("test setup: expected HasErrors()==true")
	}
	h.HandleParse(d) // would call os.Exit(1) if NAI-211-D-NO-PROCESS-EXIT regressed
	// If we got here, the deviation is honored.
}

// TestBaseDiagnosticsHandler_ExcerptLinesAreJavas: the line printed under a
// diagnostic is taken from the source split the way the jar splits it for
// printing (Files.readAllLines: "\n", "\r" and "\r\n" each end a line, and no
// line follows the file's last line end), not the way the lexer counts lines
// (only "\n"). Every expected excerpt is what the pinned jar PRINTED for the
// same source and position (RUN, the sources r-cr-* of testdata/vectors245.2):
// nil is a diagnostic with no lines under it.
func TestBaseDiagnosticsHandler_ExcerptLinesAreJavas(t *testing.T) {
	cases := []struct {
		src       string
		line, col int
		want      []string
	}{
		// r-cr-03: the lexer has `foo` on line 2, column 11; Java's line 2 ends at the '\r'
		{"[proc,a]\nmes(\"x\");\rfoo(1);\nfoo(2);\n", 2, 11, []string{`    > mes("x");`, `    >           ^`}},
		{"[proc,a]\nmes(\"x\");\rfoo(1);\nfoo(2);\n", 3, 1, []string{`    > foo(1);`, `    > ^`}},
		// r-cr-05: three lone carriage returns before the reported column
		{"[proc,a]\ndef_int $x = \r\r 1;\r mes(tostring($x));\rfoo(3);\n", 2, 40, []string{`    > def_int $x = `, `    >                                        ^`}},
		// r-cr-06: a comment over a '\r' and a "\r\n"
		{"[proc,a]\n/* a\rb\r\nc */ foo(1);\rfoo(2);\n", 3, 6, []string{`    > b`, `    >      ^`}},
		// r-cr-02: "\r\n" is one line end to both
		{"[proc,a]\r\nmes(\"x\");\r\nfoo(1);\r\n", 3, 1, []string{`    > foo(1);`, `    > ^`}},
		// r-cr-10, -13: the last line has no line end
		{"[proc,a]\nmes(\"x\");\nfoo(", 3, 5, []string{`    > foo(`, `    >     ^`}},
		// r-cr-15, -16: a diagnostic at the end of a file that ends in a line end
		{"[proc,a]\nmes(\"x\"\n", 3, 1, nil},
		{"[proc,a]\nif (1 = 1) {\n\n", 4, 1, nil},
		// r-cr-11: a tab is printed as four spaces and moves the caret by three more
		{"[proc,a]\nmes(\"x\");\n\tif (1 = 1) {\tfoo(2); }\n", 3, 15, []string{`    >     if (1 = 1) {    foo(2); }`, `    >                     ^`}},
	}
	for _, tc := range cases {
		tmp := filepath.Join(t.TempDir(), "t.rs2")
		if err := writeFile(t, tmp, tc.src); err != nil {
			t.Fatal(err)
		}
		var buf bytes.Buffer
		d := &Diagnostics{}
		d.Report(Diagnostic{Type: DiagnosticError, SourceLocation: lexer.NodeSourceLocation{Name: tmp, Line: tc.line, Column: tc.col}, Message: "m"})
		(&BaseDiagnosticsHandler{Out: &buf}).HandleParse(d)
		lines := strings.Split(strings.TrimSuffix(buf.String(), "\n"), "\n")[1:]
		if len(lines) == 0 {
			lines = nil
		}
		if !slices.Equal(lines, tc.want) {
			t.Errorf("%q at %d:%d\n  goscape: %q\n  the jar: %q", tc.src, tc.line, tc.col, lines, tc.want)
		}
	}
}
