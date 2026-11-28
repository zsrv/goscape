package compiler

import (
	"slices"
	"sync"
	"testing"
)

// TestCompile_Concurrent: runescript.Compile keeps no state between or
// across calls — compiles running at the same time, over one shared symbol
// set, each give what they give alone. Run under -race this is the check
// that no compile writes to anything another reads (Setup used to change
// the options of the shared `long` primitive).
func TestCompile_Concurrent(t *testing.T) {
	all := readLiteralVectors(t)
	vectors := slices.DeleteFunc(slices.Clone(all), func(v literalVector) bool { return v.treeOnly })
	// every 40th vector: accepts, rejects in each phase, throws
	var picked []literalVector
	for i := 0; i < len(vectors); i += 40 {
		picked = append(picked, vectors[i])
	}

	symbols, err := bridgedSymbolsCore(literalsTree(t), emptyConfigLoaders())
	if err != nil {
		t.Fatal(err)
	}
	type result struct {
		verdict string
		got     []string
	}
	run := func(tree string) []result {
		out := make([]result, len(picked))
		for i, v := range picked {
			verdict, got, err := compileLiteralVector(tree, symbols, v.src)
			if err != nil {
				t.Errorf("%s: %v", v.label, err)
			}
			out[i] = result{verdict, got}
		}
		return out
	}

	alone := run(literalsTree(t))
	const workers = 4
	trees := make([]string, workers)
	for i := range trees {
		trees[i] = literalsTree(t)
	}
	together := make([][]result, workers)
	var wg sync.WaitGroup
	for i := range workers {
		wg.Go(func() { together[i] = run(trees[i]) })
	}
	wg.Wait()
	for w, results := range together {
		for i, r := range results {
			if r.verdict != alone[i].verdict || !slices.Equal(r.got, alone[i].got) {
				t.Errorf("worker %d, %s: %s %q, alone %s %q", w, picked[i].label, r.verdict, r.got, alone[i].verdict, alone[i].got)
			}
			if msg := checkLiteralVector(picked[i], r.verdict, r.got); msg != "" {
				t.Errorf("worker %d: %s", w, msg)
			}
		}
	}
}
