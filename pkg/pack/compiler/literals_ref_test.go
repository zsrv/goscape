package compiler

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/zsrv/goscape/pkg/pack/compiler/difftest"
	"github.com/zsrv/goscape/pkg/pack/compiler/runescript"
)

// The compiler fixture, testdata/literals225.
//
// vectors.txt holds 8042 one-file sources and what the compiler this pin
// bundles made of each: @lostcityrs/runescript 0.9.4, RUN through Engine-TS
// e1dea19f's own tools/pack/Compiler.ts (runServerCompiler), under bun, on a
// content tree made of the reference's pack/*.pack name tables, its
// engine.rs2, scripts/literals.constant and the one source as t.rs2, with
// pack/script.pack numbering the source's scripts in order (as the pack's
// regenScriptPack would). A record is
//
//	### <label>
//	<the source>
//	=== accept | reject | throw
//	<what followed>
//
// where what followed is, for accept, the scripts the reference wrote, read
// back with Engine-TS's ScriptFile.decode (id, name, lookup key, parameter
// types, local and argument counts, line table, `opcode:operand` per
// instruction, switch tables); for reject, its diagnostics as
// `line:column: KIND: text`; for throw, the message of the Error that left
// CompileServerScript.
//
// The sources, by the first letter of the label:
//
//	p, k  the sources of the first pass on this branch and of rev-244's
//	x, y  integer literals in each radix and size under every hint, calc,
//	      long, conditions, switch keys, assignments, returns, call
//	      arguments, joined strings, chars, constants, names that are not
//	      symbols of the wanted kind, interface and component names
//	m     one name for each set of symbol types sharing a name in the 225
//	      content, in every hint position
//	z     this pin's commands and types: 21 literals as each kind of command
//	      argument, 44 names under 32 type hints, game variables, switch
//	      keys, long
//	c     names in another letter case
//	t     75 type names in each place a type is written
//	u, d  where a type's character code is written (arrays, enum types,
//	      queue / timer argument strings, a debugproc's parameters)
//	s     the bytes of a string
//	l     tokens more than one lexer rule matches, and names made of them
//	n     probes: a switch over a name that is no type (and where its
//	      diagnostic stands among the others), an enum whose input type
//	      names no type, string escapes and columns after characters of
//	      more than one byte, char literals, what a `(` after a script's
//	      header opens, an integer too long for a double, a star command
//	      without its second argument list, a discarded value
//	q, o  a `nothing`-typed expression (a jump, `@l`) and a `unit`-typed one
//	      (`mes("a")`) in every position a value is expected — declarations,
//	      assignments, arguments, calc, strings, returns, conditions, switch,
//	      array indexes, the enum / param / queue / timer / db commands,
//	      dump — in a label, a proc and a queue script; `unit` expected
//	      and a value given
//	r     sources found with tools/compilerdiff's generator, cut down: what
//	      the pointer checker says of a pointer a trigger does not give, of
//	      one a command or a called proc corrupts, of scripts that call each
//	      other; the trigger names the later compilers added and dropped;
//	      what an array's index is read as; a condition as the operand of
//	      a comparison; code after a loop that ends a switch case; the
//	      line table of a queue, timer or db call written over several lines;
//	      (r-syn-…) where the first syntax error is: a header's name, an
//	      assignment's variables, `def_…` / `switch_…` / literal tokens as
//	      names, `name*(…)` with and without its second list, an error of
//	      the lexer beside one of the parser, a char literal the tree
//	      builder throws on beside a syntax error, a block comment that is
//	      never closed, an error inside a statement the parser has not
//	      yet told from another (r-syn-far-…)
//	r-open   the first syntax error where the parser has two readings of a
//	      statement or an expression in hand, with a lexer error behind it
//	r-first  the sources of the parser's TestFirstNonViable
//	r-dotcmd  dot forms of commands, declared in engine.rs2 and not
//	r-sctype  script types and scripts with other parameters and returns
//	r-hash   `#name`: this compiler has no macros, `#` is its lexer's error
//
// goscape is held to the verdict, to every diagnostic's position and text —
// of syntax errors only to the position of the first one, the wording and
// the recovery being the parser generator's — to the message of a throw, and
// to the decoded scripts (difftest.Check).
//
// The fixture is written by tools/compilerdiff (`fixture`), which runs the
// reference over the sources again; see its README.
//
// pack/ and scripts/engine.rs2 are cuts of the reference content's: the lines
// whose name occurs in a source. TestLiteralVectors_ReferenceTree runs the same
// vectors against the whole reference tree when GOSCAPE_REF225_DIR is set; the
// vectors that need what only the packed configs know (a variable's or a
// param's type, a table's columns, which inventories are protected) carry
// `tree` after the verdict and are left to it.
const literalsFixture = "testdata/literals225"

// literalsShard names the environment variable that gives a copy of the test
// binary its share of the vectors, "i/n" (see TestLiteralVectors_ReferenceTree).
const literalsShard = "GOSCAPE_LITERALS_SHARD"

// literalsOnly names the environment variable that restricts both tests to
// the vectors whose label matches a regular expression, for looking at one.
const literalsOnly = "GOSCAPE_LITERALS_ONLY"

func readLiteralVectors(t *testing.T) []difftest.Vector {
	t.Helper()
	vectors, err := difftest.ReadVectors(filepath.Join(literalsFixture, "vectors.txt"))
	if err != nil {
		t.Fatal(err)
	}
	return vectors
}

// runLiteralVectors compiles every vector in tree and reports the ones whose
// result is not the reference's.
func runLiteralVectors(t *testing.T, tree string, symbols map[string]*runescript.CompilerTypeInfo, vectors []difftest.Vector) {
	t.Helper()
	only := regexp.MustCompile(os.Getenv(literalsOnly))
	var failed []string
	for _, v := range vectors {
		if !only.MatchString(v.Label) {
			continue
		}
		got, err := difftest.Compile(tree, symbols, v.Src)
		msg := ""
		if err != nil {
			msg = fmt.Sprintf("%s: %v", v.Label, err)
		} else if !difftest.Check(v, got) {
			msg = difftest.Describe(v.Label, v.Src, difftest.Result{Verdict: v.Verdict, Printed: v.Want}, got)
		}
		if msg == "" {
			continue
		}
		if failed = append(failed, v.Label); len(failed) <= 10 {
			t.Error(msg)
		}
	}
	if len(failed) > 0 {
		t.Errorf("%d of %d vectors differ from the reference compiler: %s", len(failed), len(vectors), strings.Join(failed, " "))
	}
}

// TestLiteralVectors_ReferenceCompiler: goscape accepts and rejects what the
// compiler this pin bundles does, with its diagnostics and its code, on the
// fixture's cut of the reference symbols.
func TestLiteralVectors_ReferenceCompiler(t *testing.T) {
	all := readLiteralVectors(t)
	if len(all) != 8042 {
		t.Fatalf("vectors.txt holds %d vectors, want 8042", len(all))
	}
	vectors := slices.DeleteFunc(slices.Clone(all), func(v difftest.Vector) bool { return v.TreeOnly })

	tree := t.TempDir()
	packs, err := os.ReadDir(filepath.Join(literalsFixture, "pack"))
	if err != nil {
		t.Fatal(err)
	}
	files := []string{"scripts/engine.rs2", "scripts/literals.constant"}
	for _, p := range packs {
		files = append(files, "pack/"+p.Name())
	}
	for _, f := range files {
		b, err := os.ReadFile(filepath.Join(literalsFixture, f))
		if err != nil {
			t.Fatal(err)
		}
		writeFile(t, filepath.Join(tree, f), string(b))
	}
	symbols, err := LoadSourceSymbols(tree)
	if err != nil {
		t.Fatal(err)
	}
	runLiteralVectors(t, tree, symbols, vectors)
}

// TestLiteralVectors_ReferenceTree: the same vectors, all of them, against
// the symbols of the whole reference tree — the tree the reference compiler
// was run on. Needs GOSCAPE_REF225_DIR (the reference `engine` directory).
//
// A compile with the whole symbol set takes a few hundredths of a second
// and each is of the one file t.rs2 in a tree of its own, so the vectors are
// dealt out to copies of this test binary, one share and one tree each
// (literalsShard).
func TestLiteralVectors_ReferenceTree(t *testing.T) {
	ref := os.Getenv("GOSCAPE_REF225_DIR")
	if ref == "" {
		t.Skip("GOSCAPE_REF225_DIR not set")
	}
	vectors := readLiteralVectors(t)

	share := os.Getenv(literalsShard)
	if share == "" {
		exe, err := os.Executable()
		if err != nil {
			t.Fatal(err)
		}
		n := min(runtime.GOMAXPROCS(0), 16)
		outs, errs := make([][]byte, n), make([]error, n)
		var wg sync.WaitGroup
		for i := range n {
			wg.Go(func() {
				cmd := exec.CommandContext(t.Context(), exe, "-test.run=^TestLiteralVectors_ReferenceTree$")
				cmd.Env = append(os.Environ(), fmt.Sprintf("%s=%d/%d", literalsShard, i, n))
				outs[i], errs[i] = cmd.CombinedOutput()
			})
		}
		wg.Wait()
		for i := range n {
			if errs[i] != nil {
				t.Errorf("share %d of %d: %v\n%s", i, n, errs[i], outs[i])
			}
		}
		return
	}
	var share0, shares int
	if _, err := fmt.Sscanf(share, "%d/%d", &share0, &shares); err != nil || shares <= 0 {
		t.Fatalf("%s=%q", literalsShard, share)
	}
	var mine []difftest.Vector
	for k, v := range vectors {
		if k%shares == share0 {
			mine = append(mine, v)
		}
	}

	// the reference content is read in place: a tree of links to it
	content := filepath.Join(ref, "..", "content")
	packs, err := filepath.Glob(filepath.Join(content, "pack", "*.pack"))
	if err != nil || len(packs) == 0 {
		t.Fatalf("no pack files below %s: %v", content, err)
	}
	constants, err := os.ReadFile(filepath.Join(literalsFixture, "scripts", "literals.constant"))
	if err != nil {
		t.Fatal(err)
	}
	tree := t.TempDir()
	writeFile(t, filepath.Join(tree, "scripts", "literals.constant"), string(constants))
	links := map[string]string{filepath.Join(content, "scripts", "engine.rs2"): filepath.Join(tree, "scripts", "engine.rs2")}
	for _, p := range packs {
		if filepath.Base(p) != "script.pack" {
			links[p] = filepath.Join(tree, "pack", filepath.Base(p))
		}
	}
	if err := os.MkdirAll(filepath.Join(tree, "pack"), 0o755); err != nil {
		t.Fatal(err)
	}
	for from, to := range links {
		if err := os.Symlink(from, to); err != nil {
			t.Fatal(err)
		}
	}
	symbols, err := LoadCompilerSymbols(tree, filepath.Join(ref, "data", "pack"))
	if err != nil {
		t.Fatal(err)
	}
	runLiteralVectors(t, tree, symbols, mine)
}
