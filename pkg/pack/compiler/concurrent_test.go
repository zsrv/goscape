package compiler

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"

	"github.com/zsrv/goscape/pkg/pack/compiler/difftest"
)

// TestCompile_TwoAtOnce: runescript.Compile shares nothing that it writes —
// two compiles can run at the same time. Each of four goroutines compiles
// its share of the fixture's vectors in a tree of its own, twice over, and
// every result is the one the reference recorded; under -race
// (CGO_ENABLED=1 go test -race ./pkg/pack/...) a write to shared state
// fails the test.
//
// It used not to hold: Setup switched off declarations of `long` by changing
// an option on the one PrimitiveLong every compile shares
// (TypeManager.ChangeOptions), which the race detector reports as soon as two
// compiles overlap.
func TestCompile_TwoAtOnce(t *testing.T) {
	all := readLiteralVectors(t)
	vectors := slices.DeleteFunc(slices.Clone(all), func(v difftest.Vector) bool { return v.TreeOnly })
	// every 40th vector, and the groups that reach the most of the compiler
	var picked []difftest.Vector
	for i, v := range vectors {
		if i%40 == 0 || v.Label[0] == 'r' {
			picked = append(picked, v)
		}
	}

	const workers = 4
	var wg sync.WaitGroup
	failed := make([][]string, workers)
	for w := range workers {
		tree := t.TempDir()
		for _, sub := range []string{"pack", "scripts"} {
			entries, err := os.ReadDir(filepath.Join(literalsFixture, sub))
			if err != nil {
				t.Fatal(err)
			}
			for _, e := range entries {
				b, err := os.ReadFile(filepath.Join(literalsFixture, sub, e.Name()))
				if err != nil {
					t.Fatal(err)
				}
				writeFile(t, filepath.Join(tree, sub, e.Name()), string(bytes.Clone(b)))
			}
		}
		wg.Go(func() {
			// the symbols are loaded per goroutine too: loading is part of
			// what a compile does
			symbols, err := LoadSourceSymbols(tree)
			if err != nil {
				failed[w] = append(failed[w], err.Error())
				return
			}
			for round := range 2 {
				for i, v := range picked {
					if (i+round)%workers != w {
						continue
					}
					got, err := difftest.Compile(tree, symbols, v.Src)
					if err != nil {
						failed[w] = append(failed[w], v.Label+": "+err.Error())
					} else if !difftest.Check(v, got) {
						failed[w] = append(failed[w], v.Label)
					}
				}
			}
		})
	}
	wg.Wait()
	for w, f := range failed {
		if len(f) > 0 {
			t.Errorf("worker %d: %d results differ from the reference: %v", w, len(f), f[:min(len(f), 10)])
		}
	}
}

// TestRunServerCompiler_TwoAtOnce_ReferenceContent: two compiles of the whole
// reference content at once, symbols loaded from the packed configs by each,
// give the same script.dat and script.idx as each other. Needs
// GOSCAPE_REF225_DIR (the reference `engine` directory); run it under -race.
func TestRunServerCompiler_TwoAtOnce_ReferenceContent(t *testing.T) {
	ref := os.Getenv("GOSCAPE_REF225_DIR")
	if ref == "" {
		t.Skip("GOSCAPE_REF225_DIR not set")
	}
	content := filepath.Join(ref, "..", "content")
	outs := []string{t.TempDir(), t.TempDir()}
	errs := make([]error, len(outs))
	var wg sync.WaitGroup
	for i, out := range outs {
		wg.Go(func() { errs[i] = RunServerCompiler(content, out, filepath.Join(ref, "data", "pack")) })
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("compile %d: %v", i, err)
		}
	}
	for _, name := range []string{"script.dat", "script.idx"} {
		a, err := os.ReadFile(filepath.Join(outs[0], "server", name))
		if err != nil {
			t.Fatal(err)
		}
		b, err := os.ReadFile(filepath.Join(outs[1], "server", name))
		if err != nil {
			t.Fatal(err)
		}
		if len(a) == 0 || !bytes.Equal(a, b) {
			t.Errorf("%s: %d bytes from one compile, %d from the other, or not the same bytes", name, len(a), len(b))
		}
	}
}
