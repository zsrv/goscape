package compiler

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/zsrv/goscape/pkg/pack/compiler/runescript"
	"github.com/zsrv/goscape/pkg/pack/compiler/vectors"
)

// The compiler fixture, testdata/literals274.
//
// vectors.txt holds one-file sources and what the compiler this pin bundles
// made of each: @lostcityrs/runescript 0.9.8, RUN through Engine-TS
// fba2f4a3's own tools/pack/script/Compiler.ts, under node 26 with its tsx
// loader, on a content tree made of the reference's pack/*.pack
// name tables, its engine.rs2, its .constant files, scripts/literals.constant
// and the one source as t.rs2, with pack/script.pack numbering the source's
// scripts in order (as the pack step would). The fixture is
// written by tools/compilerdiff (`compilerdiff fixture`), which runs the
// reference; the record format is package vectors'.
//
// The sources, by the start of the label:
//
//	p-, k-  the sources of the rev-225 and rev-244 comparisons
//	x-, y-  integer literals in each radix and size under every hint, calc,
//	        long, conditions, switch keys, assignments, returns, call
//	        arguments, joined strings, chars, constants, names that are not
//	        symbols of the wanted kind, interface and component names
//	m-      one name for each set of symbol types sharing a name in the 274
//	        content, in every hint position
//	z-      commands and types: 21 literals as each kind of command argument,
//	        44 names under 32 type hints, game variables, switch keys, long
//	c-      names in another letter case
//	t-      75 type names in each place a type is written
//	u-, d-  where a type's character code is written (arrays, enum types,
//	        queue / timer argument strings, a debugproc's parameters)
//	s-      the bytes of a string
//	l-      tokens more than one lexer rule matches, and names made of them
//	n-      probes of what the run of the above turned up: a switch over a
//	        name that is no type, an enum without an input type, escapes and
//	        columns in strings and chars, a `(` after a script's header, an
//	        integer too long for a double
//	r-      the probes of tools/compilerdiff/probes.go and macroprobes.go
//	g<seed>-, w<seed>-, m<seed>-, c<seed>-, d<seed>-, h<seed>-
//	        sources of compilerdiff's random batches (grammar, wrong type,
//	        token mutation, reference content, mutated content, character
//	        mutation) on which goscape once differed from the reference
//	x<seed>-  sources of its macro batches: one in forty of x2, and x2-05076
//
// The r-md- and x<seed>- sources have macro files beside them (a `+++ <path>`
// line begins one, vectors.Files).
//
// goscape is held to the verdict, to every diagnostic's position and text —
// the errors of a rejected source and the warnings of an accepted one; for a
// syntax error only to the position of a file's first one, the wording and
// the recovery being the parser generator's — to the message of a throw, and
// to the decoded scripts (vectors.Comparable).
//
// pack/, scripts/engine.rs2 and scripts/content.constant are cuts of the
// reference content's: the lines whose name occurs in a source.
// TestLiteralVectors_ReferenceTree runs the same vectors against the whole
// reference tree when GOSCAPE_REF274_DIR is set; the vectors that need what
// only the packed configs know (a variable's or a param's type, a table's
// columns, which inventories are protected) carry `tree` after the verdict
// and are left to it.
const literalsFixture = "testdata/literals274"

// literalsCount is the number of vectors in the fixture.
const literalsCount = 9944

// literalsOnly names the environment variable that restricts both tests to
// the vectors whose label matches a regular expression, for looking at one.
const literalsOnly = "GOSCAPE_LITERALS_ONLY"

func readLiteralVectors(t *testing.T) []vectors.Vector {
	t.Helper()
	vs, err := vectors.Read(filepath.Join(literalsFixture, "vectors.txt"))
	if err != nil {
		t.Fatal(err)
	}
	return vs
}

// runLiteralVectors compiles every vector and reports the ones whose result
// is not the reference's. engine is the tree's scripts/engine.rs2; the
// vectors are dealt out to workers, each compiling in a directory of its own
// (scripts/engine.rs2, scripts/t.rs2, out/) with the one symbol set.
func runLiteralVectors(t *testing.T, engine string, symbols map[string]*runescript.CompilerTypeInfo, vs []vectors.Vector) {
	t.Helper()
	only := regexp.MustCompile(os.Getenv(literalsOnly))
	vs = slices.DeleteFunc(slices.Clone(vs), func(v vectors.Vector) bool { return !only.MatchString(v.Label) })
	body, err := os.ReadFile(engine)
	if err != nil {
		t.Fatal(err)
	}
	workers := min(runtime.GOMAXPROCS(0), 16)
	msgs := make([]string, len(vs))
	var wg sync.WaitGroup
	for w := range workers {
		tree := t.TempDir()
		writeFile(t, filepath.Join(tree, "scripts", "engine.rs2"), string(body))
		wg.Go(func() {
			for i := w; i < len(vs); i += workers {
				v := vs[i]
				verdict, got, err := vectors.Compile(tree, symbols, v.Src)
				if err != nil {
					msgs[i] = fmt.Sprintf("%s: %v", v.Label, err)
				} else {
					msgs[i] = vectors.Differs(v, verdict, got)
				}
			}
		})
	}
	wg.Wait()
	var failed []string
	for i, msg := range msgs {
		if msg == "" {
			continue
		}
		if failed = append(failed, vs[i].Label); len(failed) <= 10 {
			t.Error(msg)
		}
	}
	if len(failed) > 0 {
		t.Errorf("%d of %d vectors differ from the reference compiler: %s", len(failed), len(vs), strings.Join(failed, " "))
	}
}

// literalsTree copies the fixture's pack/ and scripts/ into a fresh
// directory a compile can write its source and output into.
func literalsTree(t *testing.T) string {
	t.Helper()
	tree := t.TempDir()
	if err := os.CopyFS(tree, os.DirFS(literalsFixture)); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(tree, "vectors.txt")); err != nil {
		t.Fatal(err)
	}
	return tree
}

// TestLiteralVectors_ReferenceCompiler: goscape accepts and rejects what the
// compiler this pin bundles does, with its diagnostics and its code, on the
// fixture's cut of the reference symbols.
func TestLiteralVectors_ReferenceCompiler(t *testing.T) {
	all := readLiteralVectors(t)
	if len(all) != literalsCount {
		t.Fatalf("vectors.txt holds %d vectors, want %d", len(all), literalsCount)
	}
	vs := slices.DeleteFunc(slices.Clone(all), func(v vectors.Vector) bool { return v.TreeOnly })

	tree := literalsTree(t)
	symbols, err := LoadSourceSymbols(tree)
	if err != nil {
		t.Fatal(err)
	}
	runLiteralVectors(t, filepath.Join(tree, "scripts", "engine.rs2"), symbols, vs)
}

// TestLiteralVectors_ReferenceTree: the same vectors, all of them, against
// the symbols of the whole reference tree — the tree the reference compiler
// was run on. Needs GOSCAPE_REF274_DIR (the reference `engine` directory).
func TestLiteralVectors_ReferenceTree(t *testing.T) {
	ref := os.Getenv("GOSCAPE_REF274_DIR")
	if ref == "" {
		t.Skip("GOSCAPE_REF274_DIR not set")
	}
	vs := readLiteralVectors(t)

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
	engine := filepath.Join(content, "scripts", "engine.rs2")
	links := map[string]string{engine: filepath.Join(tree, "scripts", "engine.rs2")}
	for _, p := range packs {
		if filepath.Base(p) != "script.pack" {
			links[p] = filepath.Join(tree, "pack", filepath.Base(p))
		}
	}
	// the content's constants, every file of them, as the reference run had them
	n := 0
	err = filepath.WalkDir(filepath.Join(content, "scripts"), func(path string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() && strings.HasSuffix(path, ".constant") {
			links[path] = filepath.Join(tree, "scripts", "content", fmt.Sprintf("%04d-%s", n, filepath.Base(path)))
			n++
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{"pack", "scripts/content"} {
		if err := os.MkdirAll(filepath.Join(tree, dir), 0o755); err != nil {
			t.Fatal(err)
		}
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
	runLiteralVectors(t, engine, symbols, vs)
}

// TestCompile_References: a compile tells which configs the scripts use as
// values. One that something is only compared with is not among them, one in
// code nothing reaches is not either, nor is a name that stands for its type
// (runescript 0.9.8 ScriptWriter, on the optimised scripts).
func TestCompile_References(t *testing.T) {
	tree := literalsTree(t)
	symbols, err := LoadSourceSymbols(tree)
	if err != nil {
		t.Fatal(err)
	}
	const src = `[proc,t](npc $n)
def_npc $type = man;
if ($n = $type) {
    npc_add(coord, king_dragon, 5);
}
if ($n = hans) {
    loc_add(coord, whistledoor, 0, centrepiece_straight, 5);
    loc_add(coord, whistledoor, 1, centrepiece_straight, 5);
}
return;
loc_add(coord, ctratgatea, 0, centrepiece_straight, 5);
`
	writeFile(t, filepath.Join(tree, "scripts", "t.rs2"), src)
	symbols["runescript"] = &runescript.CompilerTypeInfo{Map: map[string]string{"0": "[proc,t]"}}
	references, err := runescript.Compile(runescript.Config{
		SourcePaths: []string{filepath.Join(tree, "scripts")},
		Symbols:     symbols,
		Writer:      runescript.WriterConfig{Jag: &runescript.JagWriterConfig{Output: t.TempDir()}},
	})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, r := range references {
		if r.Type == "npc" || r.Type == "loc" {
			got = append(got, fmt.Sprintf("%s %d", r.Type, r.ID))
		}
	}
	slices.Sort(got)
	if want := []string{"loc 22", "npc 1", "npc 50"}; !slices.Equal(got, want) {
		t.Errorf("references = %q, want %q", got, want)
	}
}
