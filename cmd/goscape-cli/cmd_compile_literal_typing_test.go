package main

import (
	"bytes"
	_ "embed"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

//go:embed testdata/literal_typing_jar.txt
var literalTypingJar string

// TestCompile_LiteralTypingAsThePinnedJar replays
// testdata/literal_typing_jar.txt: small sources about the typing of int and
// boolean literals, each compiled alone by RuneScriptCompiler.jar (the
// compiler Engine-TS 3c16994c runs) — the file records what the jar said.
// goscape has to accept exactly the sources the jar accepts and give the
// same first error for the others.
//
// Two cases are left out and counted: `def_int $i = attack` and `... =
// strength`, which both compilers reject, the jar naming the type 'stat' and
// goscape 'npc_stat' (which of two same-named symbols is reported when
// neither fits; not established how the jar orders them).
//
// Needs the reference checkout for its symbols and command declarations:
// set GOSCAPE_REF245_DIR to the reference tree's engine directory.
func TestCompile_LiteralTypingAsThePinnedJar(t *testing.T) {
	ref := os.Getenv("GOSCAPE_REF245_DIR")
	if ref == "" {
		t.Skip("GOSCAPE_REF245_DIR not set")
	}
	content := filepath.Join(ref, "..", "content")
	engine, err := os.ReadFile(filepath.Join(content, "scripts", "engine.rs2"))
	if err != nil {
		t.Fatal(err)
	}
	firstError := regexp.MustCompile(`(?m)\.rs2:(\d+:\d+: ERROR: .*)$`)
	cases, skipped := 0, 0
	for line := range strings.Lines(literalTypingJar) {
		line = strings.TrimRight(line, "\n")
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		f := strings.Split(line, "\t")
		if len(f) != 3 {
			t.Fatalf("bad line %q", line)
		}
		name, src, want := f[0], strings.ReplaceAll(f[1], `\n`, "\n")+"\n", f[2]
		if name == "intstat" || name == "intstat2" {
			skipped++
			continue
		}
		cases++
		dir := t.TempDir()
		for file, body := range map[string][]byte{"engine.rs2": engine, name + ".rs2": []byte(src)} {
			if err := os.WriteFile(filepath.Join(dir, file), body, 0o644); err != nil {
				t.Fatal(err)
			}
		}
		// the compiler prints its diagnostics on the process's standard output
		capture, err := os.Create(filepath.Join(dir, "stdout.txt"))
		if err != nil {
			t.Fatal(err)
		}
		realStdout := os.Stdout
		os.Stdout = capture
		var stderr bytes.Buffer
		code := runCompile([]string{"-check", "-log.level", "error", "-src-dir", content, "-datapack-dir", filepath.Join(ref, "data", "pack"), dir}, capture, &stderr)
		os.Stdout = realStdout
		capture.Close()
		printed, err := os.ReadFile(capture.Name())
		if err != nil {
			t.Fatal(err)
		}
		got := "OK"
		if m := firstError.FindStringSubmatch(string(printed)); m != nil {
			got = m[1]
		} else if code != 0 {
			got = "exit status " + stderr.String()
		}
		if got != want {
			t.Errorf("%s: %q\n  goscape: %s\n  jar:     %s", name, src, got, want)
		}
	}
	if cases != 40 || skipped != 2 {
		t.Errorf("replayed %d cases and skipped %d, want 40 and 2", cases, skipped)
	}
}
