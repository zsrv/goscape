package main

import (
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strings"

	"github.com/zsrv/goscape/tools/compilerdiff/vectors"
)

// The kinds of generated source, and each kind's share of a batch in
// thousandths. The letter is the second part of a source's label,
// `<name>-<letter>-<number>`.
var genKinds = []struct {
	letter string
	share  int
	what   string
}{
	{"v", 180, "typed, meant to compile, held to the pointer rules"},
	{"u", 110, "typed, not held to the pointer rules"},
	{"t", 110, "typed, a wrong type in one position"},
	{"w", 150, "a random walk through the parser grammar"},
	{"n", 180, "typed, one token mutated"},
	{"m", 70, "grammar walk, one token mutated"},
	{"c", 50, "reference content scripts, with stubs for what they name"},
	{"x", 150, "reference content scripts, one token mutated"},
}

// generate writes n sources. The same seed gives the same sources.
func generate(d *genData, a *atn, name string, seed uint64, n int) ([]vectors.Source, map[string]int) {
	taken := map[string]int{}
	out := make([]vectors.Source, 0, n)
	for i := range n {
		r := rand.New(rand.NewPCG(seed, uint64(i)))
		roll := r.IntN(1000)
		kind := genKinds[0].letter
		for _, k := range genKinds {
			if roll < k.share {
				kind = k.letter
				break
			}
			roll -= k.share
		}
		var src string
		typedSrc := func(poison, unsafePointers bool) string { return newTyped(d, r).source(poison, unsafePointers) }
		walk := func() string {
			for {
				if s := walkSource(a, d, r, taken, 20+r.IntN(160)); len(s) > 30 {
					return s
				}
			}
		}
		times := func(s string) string {
			for range 1 + r.IntN(5)/4 {
				s, _ = mutate(r, d, s)
			}
			return s
		}
		switch kind {
		case "v":
			src = typedSrc(false, false)
		case "u":
			src = typedSrc(false, true)
		case "t":
			src = typedSrc(true, r.IntN(2) == 0)
		case "w":
			src = walk()
		case "n":
			src = times(typedSrc(false, r.IntN(3) == 0))
		case "m":
			src = times(walk())
		case "c":
			scripts, stubs := contentSource(r, d, 1+r.IntN(3))
			src = scripts + stubs
		case "x":
			scripts, stubs := contentSource(r, d, 1+r.IntN(2))
			src = times(scripts) + stubs
		}
		out = append(out, vectors.Source{Label: fmt.Sprintf("%s-%s-%05d", name, kind, i), Src: src})
	}
	return out, taken
}

func cmdGen(args []string) error {
	c := newCommon("gen")
	seed := c.fs.Uint64("seed", 1, "seed of the batch")
	n := c.fs.Int("n", 10000, "number of sources")
	dir := c.fs.String("dir", "", "instead of generating: make a batch of the *.rs2 files of this directory, labelled <name>-<file>; a sub-directory is one source of several files")
	pointers := c.fs.Bool("pointers", false, "instead of generating: the pointer batch — every command's pointer requirement, broken and met every way the symbols allow")
	if err := c.parse(args); err != nil {
		return err
	}
	if *dir != "" {
		return genFromDir(c, *dir)
	}
	if *pointers {
		ref, err := openRefTree()
		if err != nil {
			return err
		}
		fixture, err := filepath.Abs(c.fixture)
		if err != nil {
			return err
		}
		d, err := loadGenData(ref, filepath.Join(fixture, "scripts", "literals.constant"))
		if err != nil {
			return err
		}
		sources := pointerSources(d, c.name)
		fmt.Fprintf(os.Stderr, "%s: %d pointer sources\n", c.name, len(sources))
		return writeJSONL(c.file("src.jsonl"), sources)
	}
	return doGen(c, *seed, *n)
}

// genFromDir makes a batch of hand-written sources.
func genFromDir(c *common, dir string) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	var sources []vectors.Source
	for _, e := range entries {
		p := filepath.Join(dir, e.Name())
		switch {
		case e.IsDir():
			src := vectors.Source{Label: c.name + "-" + e.Name()}
			err := filepath.WalkDir(p, func(f string, fe os.DirEntry, err error) error {
				if err != nil || fe.IsDir() {
					return err
				}
				b, err := os.ReadFile(f)
				if err != nil {
					return err
				}
				rel, _ := filepath.Rel(p, f)
				src.Files = append(src.Files, vectors.File{Name: filepath.ToSlash(rel), Src: string(b)})
				return nil
			})
			if err != nil {
				return err
			}
			sources = append(sources, src)
		case strings.HasSuffix(e.Name(), ".rs2"):
			b, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			sources = append(sources, vectors.Source{Label: c.name + "-" + strings.TrimSuffix(e.Name(), ".rs2"), Src: string(b)})
		}
	}
	fmt.Fprintf(os.Stderr, "%s: %d sources from %s\n", c.name, len(sources), dir)
	return writeJSONL(c.file("src.jsonl"), sources)
}

func doGen(c *common, seed uint64, n int) error {
	ref, err := openRefTree()
	if err != nil {
		return err
	}
	fixture, err := filepath.Abs(c.fixture)
	if err != nil {
		return err
	}
	d, err := loadGenData(ref, filepath.Join(fixture, "scripts", "literals.constant"))
	if err != nil {
		return err
	}
	grammar, err := toolFiles.ReadFile("atn/parser.atn")
	if err != nil {
		return err
	}
	a, err := parseATN(string(grammar))
	if err != nil {
		return err
	}
	sources, taken := generate(d, a, c.name, seed, n)
	if err := writeJSONL(c.file("src.jsonl"), sources); err != nil {
		return err
	}
	all := a.alternatives()
	var missed []string
	for _, alt := range all {
		if taken[alt] == 0 {
			missed = append(missed, alt)
		}
	}
	fmt.Fprintf(os.Stderr, "%s: %d sources, seed %d; the grammar walks took %d of the parser grammar's %d decision alternatives",
		c.name, len(sources), seed, len(all)-len(missed), len(all))
	if len(missed) > 0 {
		fmt.Fprintf(os.Stderr, " (not taken, as state/edge of atn/parser.atn: %s)", strings.Join(missed, " "))
	}
	fmt.Fprintln(os.Stderr)
	return nil
}

// cmdBatch: gen, run both sides, cmp, and confirm what differs with a fresh
// JVM per source.
func cmdBatch(args []string) error {
	c := newCommon("batch")
	seed := c.fs.Uint64("seed", 1, "seed of the batch")
	n := c.fs.Int("n", 10000, "number of sources")
	verbose := c.fs.Int("v", 2, "sources shown per class")
	if err := c.parse(args); err != nil {
		return err
	}
	if err := doGen(c, *seed, *n); err != nil {
		return err
	}
	if err := doRun(c, "both", "", ""); err != nil {
		return err
	}
	err := doCmp(c, "", vectors.Options{Bytes: true, Excerpts: true}, *verbose)
	if err != errDiffer {
		return err
	}
	if c.jvm == jvmDriver {
		if cerr := doConfirm(c, "", ""); cerr != nil && cerr != errDiffer {
			return cerr
		}
	}
	return err
}
