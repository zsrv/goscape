package main

import (
	"math/rand/v2"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/zsrv/goscape/tools/compilerdiff/vectors"
)

// TestTSScriptIndex: the tool's port of how Engine-TS numbers a source's
// scripts before it runs the jar. Every expected runescript.sym and error is
// from a RUN of the reference's own code over the same source (ts/index.ts,
// under bun, in the Engine-TS checkout at 3c16994c; the files it uses are the
// same at 3c16994c).
func TestTSScriptIndex(t *testing.T) {
	cases := []struct{ src, sym, err string }{
		{"[proc,a]\nreturn;\n[proc,b]\n[proc,a]\n", "0\t[proc,a]\n1\t[proc,b]\n", ""},
		// a line is trimmed and its comments are cut before it is looked at
		{"  [proc,a] // c\n\t[label,b](int $x)\nmes(\"[x]\");\n", "0\t[proc,a]\n1\t[label,b]\n", ""},
		// no `]`: the name is empty, and an empty name gets no symbol
		{"[proc,a\n[label,b]\n", "1\t[label,b]\n", ""},
		// the name is cut at an `=` when the index is read back, not at a tab
		{"[proc,a=b]\n[proc,c\td]\n", "0\t[proc,a\n1\t[proc,c\td]\n", ""},
		{"/* [proc,a]\n[proc,b] */ [proc,c]\n[proc,d]\n", "0\t[proc,c]\n1\t[proc,d]\n", ""},
		{"[proc,a] /* x\ny */ [proc,b]\n*/ [proc,c] /*\n", "0\t[proc,a]\n1\t[proc,b]\n", ""},
		// `/*` inside a string opens a comment for the index
		{"[proc,a]\nmes(\"/*\");\n", "", "t.rs2 has an unclosed multi-line comment! Line: 2"},
		// a carriage return is dropped, alone or not
		{"[proc,a]\r\n[proc,b]\r[proc,c]\n", "0\t[proc,a]\n1\t[proc,b]\n", ""},
		// a header that does not begin its line is not seen
		{"mes(\"a\");[proc,z]\n[proc,y] /* a */ /* b\n", "0\t[proc,y]\n", ""},
		{"// [proc,a]\n[proc,b]//x\n[proc,c] */ x /* y\n[proc,d]\n", "0\t[proc,b]\n1\t[proc,c]\n2\t[proc,d]\n", ""},
		{"[]\n[\n[x]y]\n\u00a0[proc,nb]\n", "0\t[]\n2\t[x]\n3\t[proc,nb]\n", ""},
	}
	for _, tc := range cases {
		_, sym, err := tsScriptIndex([]vectors.File{{Name: "t.rs2", Src: tc.src}})
		got := ""
		if err != nil {
			got = strings.TrimPrefix(err.Error(), errPackFail.Error()+": ")
		}
		if sym != tc.sym || got != tc.err {
			t.Errorf("%q:\n  got  %q, %q\n  want %q, %q", tc.src, sym, got, tc.sym, tc.err)
		}
	}
}

// TestConstantSymbols: constant.sym as Engine-TS writes it from a *.constant
// file (tools/pack/CompilerSymbols.ts:22-48, READ).
func TestConstantSymbols(t *testing.T) {
	got := constantSymbols([]string{"kept\t1"}, "// c\n^a = 5\n^s = \"hi\"\n^o = bronze_axe\n^e = a = b\n^kept = 2\n")
	want := "kept\t1\na\t5\ns\thi\no\tbronze_axe\ne\ta\n"
	if got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

// TestGrammarDump: the grammar dump parses, every rule can end, and a walk
// with no budget left still ends.
func TestGrammarDump(t *testing.T) {
	text, err := toolFiles.ReadFile("atn/parser.atn")
	if err != nil {
		t.Fatal(err)
	}
	a, err := parseATN(string(text))
	if err != nil {
		t.Fatal(err)
	}
	if len(a.rules) != 41 {
		t.Errorf("%d rules, want the parser's 41", len(a.rules))
	}
	for _, rule := range a.rules {
		if a.cost[a.start[rule]] >= 1<<20 {
			t.Errorf("rule %s cannot end", rule)
		}
	}
	if n := len(a.alternatives()); n != 118 {
		t.Errorf("%d decision alternatives below scriptFile, want 118", n)
	}
}

// TestScanTokens: the mutator's scanner loses nothing.
func TestScanTokens(t *testing.T) {
	src := "[proc,a](int $x)\n// c\ndef_int $y = calc(1 + .%v) /* z */;\nmes(\"a<b>\\\"\");\nif ($x <= 'c') return;\n"
	var b strings.Builder
	for _, tok := range scanTokens(src) {
		b.WriteString(tok.text)
	}
	if b.String() != src {
		t.Errorf("tokens join to %q", b.String())
	}
}

// TestGenerate: with the reference tree (GOSCAPE_REF245_DIR), a batch is the
// same for the same seed, and its grammar walks take every decision
// alternative of the parser grammar.
func TestGenerate(t *testing.T) {
	if os.Getenv(refEnv) == "" {
		t.Skip(refEnv + " not set")
	}
	ref, err := openRefTree()
	if err != nil {
		t.Fatal(err)
	}
	d, err := loadGenData(ref, filepath.Join("..", "..", defaultFixture, "scripts", "literals.constant"))
	if err != nil {
		t.Fatal(err)
	}
	text, _ := toolFiles.ReadFile("atn/parser.atn")
	a, err := parseATN(string(text))
	if err != nil {
		t.Fatal(err)
	}
	first, taken := generate(d, a, "g", 7, 2000)
	again, _ := generate(d, a, "g", 7, 2000)
	for i := range first {
		if first[i].Src != again[i].Src {
			t.Fatalf("source %d differs between two runs of the same seed", i)
		}
	}
	for _, alt := range a.alternatives() {
		if taken[alt] == 0 {
			t.Errorf("decision alternative %s (state/edge of atn/parser.atn) was never taken", alt)
		}
	}
	// a mutation keeps the source valid UTF-8
	r := rand.New(rand.NewPCG(1, 2))
	for _, s := range first[:100] {
		if out, kind := mutate(r, d, s.Src); !utf8.ValidString(out) {
			t.Errorf("mutation %s of %s is not valid UTF-8", kind, s.Label)
		}
	}
}
