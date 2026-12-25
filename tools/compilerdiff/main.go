// compilerdiff holds goscape's script compiler against the compiler the
// pinned Engine-TS bundles, source by source. See README.md.
package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"

	"github.com/zsrv/goscape/pkg/pack/compiler/vectors"
)

// env is what every subcommand works with.
type env struct {
	root     string // the repository
	ref      string // the reference `engine` directory
	work     string // the private work directory
	workers  int
	progress bool
}

func usage() {
	fmt.Fprint(os.Stderr, `usage: compilerdiff [-work dir] [-workers n] <command> [arguments]

  run [-kind k] [-seed s] [-n count] [-batch b] [-name dir] [-examples e]
        generate a batch, run both compilers over it, print the differences
  gen [-kind k] [-seed s] [-n count] -o file
        write a batch of sources
  ref [-batch b] <sources> <results>     run the reference compiler
  go [-cut] <sources> <results>          run goscape's compiler
  cmp [-examples e] <reference results> <goscape results>
  fixture [-write] [-all] [-batch b] [-add results -labels regexp]
        rebuild the committed fixture — the reference compiler over its new
        sources, or with -all over every source — and compare it with (or,
        -write, replace) what is committed
  content [-o dir]
        compile the whole reference content with goscape; print the hashes

The reference is found through `+refEnv+`; the work directory is -work or
COMPILERDIFF_WORK. See README.md.
`)
	os.Exit(2)
}

func main() {
	work := flag.String("work", os.Getenv("COMPILERDIFF_WORK"), "private work directory (default $COMPILERDIFF_WORK)")
	workers := flag.Int("workers", min(runtime.NumCPU(), 24), "processes per compiler")
	quiet := flag.Bool("q", false, "no progress lines")
	flag.Usage = usage
	flag.Parse()
	if flag.NArg() == 0 {
		usage()
	}
	e, err := newEnv(*work, *workers, !*quiet)
	if err == nil {
		err = e.command(flag.Arg(0), flag.Args()[1:])
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "compilerdiff:", err)
		os.Exit(1)
	}
}

func newEnv(work string, workers int, progress bool) (*env, error) {
	ref := os.Getenv(refEnv)
	if ref == "" {
		return nil, fmt.Errorf("%s is not set: the reference `engine` directory", refEnv)
	}
	ref, err := filepath.Abs(ref)
	if err != nil {
		return nil, err
	}
	if work == "" {
		return nil, fmt.Errorf("no work directory: give -work or set COMPILERDIFF_WORK")
	}
	if work, err = filepath.Abs(work); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(work, 0o755); err != nil {
		return nil, err
	}
	// the repository: the directory above the working directory that holds
	// the fixture
	root, err := os.Getwd()
	if err != nil {
		return nil, err
	}
	for {
		if _, err := os.Stat(filepath.Join(root, fixtureDir, "vectors.txt")); err == nil {
			break
		}
		parent := filepath.Dir(root)
		if parent == root {
			return nil, fmt.Errorf("run compilerdiff from inside the repository (no %s above the working directory)", fixtureDir)
		}
		root = parent
	}
	return &env{root: root, ref: ref, work: work, workers: max(1, workers), progress: progress}, nil
}

func (e *env) command(name string, args []string) error {
	fs := flag.NewFlagSet(name, flag.ExitOnError)
	switch name {
	case "go-shard": // a copy of this program run by runGo
		if len(args) != 6 {
			return fmt.Errorf("go-shard: internal")
		}
		cut, _ := strconv.ParseBool(args[2])
		shard, _ := strconv.Atoi(args[3])
		shards, _ := strconv.Atoi(args[4])
		from, _ := strconv.Atoi(args[5])
		return e.goShard(args[0], args[1], cut, shard, shards, from)

	case "gen":
		kind := fs.String("kind", "mix", "what to generate: "+strings.Join(kinds(), ", "))
		seed := fs.Uint64("seed", 1, "seed of the batch")
		n := fs.Int("n", 1000, "number of sources")
		out := fs.String("o", "", "file to write")
		_ = fs.Parse(args)
		if *out == "" {
			return fmt.Errorf("gen: -o file")
		}
		vs, err := e.generate(*kind, *seed, *n)
		if err != nil {
			return err
		}
		return os.WriteFile(*out, vectors.Format(vs), 0o644)

	case "run":
		kind := fs.String("kind", "mix", "what to generate: "+strings.Join(kinds(), ", "))
		seed := fs.Uint64("seed", 1, "seed of the batch")
		n := fs.Int("n", 1000, "number of sources")
		batch := fs.Int("batch", 100, "sources per reference process")
		name := fs.String("name", "", "directory below the work directory (default <kind>-<seed>)")
		examples := fs.Int("examples", 1, "sources shown per class")
		in := fs.String("in", "", "a file of sources to run instead of generating")
		_ = fs.Parse(args)
		var vs []vectors.Vector
		var err error
		if *in != "" {
			vs, err = vectors.Read(*in)
		} else {
			vs, err = e.generate(*kind, *seed, *n)
		}
		if err != nil {
			return err
		}
		if *name == "" {
			*name = fmt.Sprintf("%s-%d", *kind, *seed)
		}
		return e.runBatch(filepath.Join(e.work, *name), vs, *batch, *examples)

	case "ref":
		batch := fs.Int("batch", 100, "sources per reference process")
		_ = fs.Parse(args)
		if fs.NArg() != 2 {
			return fmt.Errorf("ref: <sources> <results>")
		}
		vs, err := vectors.Read(fs.Arg(0))
		if err != nil {
			return err
		}
		res, err := e.runRef(vs, *batch)
		if err != nil {
			return err
		}
		return os.WriteFile(fs.Arg(1), vectors.Format(res), 0o644)

	case "go":
		cut := fs.Bool("cut", false, "compile with the committed fixture's cut of the symbols")
		_ = fs.Parse(args)
		if fs.NArg() != 2 {
			return fmt.Errorf("go: <sources> <results>")
		}
		vs, err := vectors.Read(fs.Arg(0))
		if err != nil {
			return err
		}
		res, err := e.runGo(vs, *cut)
		if err != nil {
			return err
		}
		return os.WriteFile(fs.Arg(1), vectors.Format(res), 0o644)

	case "cmp":
		examples := fs.Int("examples", 1, "sources shown per class")
		only := fs.String("only", "", "classes matching this regular expression only")
		_ = fs.Parse(args)
		if fs.NArg() != 2 {
			return fmt.Errorf("cmp: <reference results> <goscape results>")
		}
		ref, err := vectors.Read(fs.Arg(0))
		if err != nil {
			return err
		}
		got, err := vectors.Read(fs.Arg(1))
		if err != nil {
			return err
		}
		diffs, compared, err := compare(ref, got)
		if err != nil {
			return err
		}
		if *only != "" {
			re, err := regexp.Compile(*only)
			if err != nil {
				return err
			}
			diffs = slices.DeleteFunc(diffs, func(d difference) bool { return !re.MatchString(d.class) })
		}
		report(os.Stdout, diffs, compared, *examples, 12)
		return nil

	case "fixture":
		write := fs.Bool("write", false, "replace the committed fixture")
		batch := fs.Int("batch", 100, "sources per reference process (1: a process each)")
		all := fs.Bool("all", false, "run the reference over every source, not only the new ones")
		add := fs.String("add", "", "a file of vectors to take new sources from")
		labels := fs.String("labels", ".", "with -add: the labels to take, a regular expression")
		_ = fs.Parse(args)
		return e.fixture(*write, *all, *batch, *add, *labels)

	case "content":
		out := fs.String("o", filepath.Join(e.work, "content"), "output directory")
		_ = fs.Parse(args)
		return e.content(*out)
	}
	usage()
	return nil
}

// runBatch runs both compilers over vs, keeps the sources and both results
// in dir (sources.txt, ref.txt, go.txt, diff.txt) and prints the differences.
// A difference found with several sources to a reference process is run
// again with a process of its own before it counts.
func (e *env) runBatch(dir string, vs []vectors.Vector, batch, examples int) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, "sources.txt"), vectors.Format(vs), 0o644); err != nil {
		return err
	}
	type result struct {
		vs  []vectors.Vector
		err error
	}
	goDone := make(chan result, 1)
	go func() {
		vs, err := e.runGo(vs, false)
		goDone <- result{vs, err}
	}()
	ref, err := e.runRef(vs, batch)
	if err != nil {
		return err
	}
	g := <-goDone
	if g.err != nil {
		return g.err
	}
	got := g.vs
	diffs, compared, err := compare(ref, got)
	if err != nil {
		return err
	}
	if batch > 1 && len(diffs) > 0 {
		// again, each differing source in a reference process of its own
		index := map[string]int{}
		for i, v := range ref {
			index[v.Label] = i
		}
		var again []vectors.Vector
		for _, d := range diffs {
			again = append(again, vs[index[d.ref.Label]])
		}
		fresh, err := e.runRef(again, 1)
		if err != nil {
			return err
		}
		changed := 0
		for _, v := range fresh {
			i := index[v.Label]
			if v.Verdict != ref[i].Verdict || !slices.Equal(v.Out, ref[i].Out) {
				changed++
				fmt.Printf("NOTE %s: the reference answered differently in a process of its own (%s) than in a shared one (%s)\n", v.Label, v.Verdict, ref[i].Verdict)
			}
			ref[i] = v
		}
		if diffs, compared, err = compare(ref, got); err != nil {
			return err
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "ref.txt"), vectors.Format(ref), 0o644); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, "go.txt"), vectors.Format(got), 0o644); err != nil {
		return err
	}
	var b strings.Builder
	report(&b, diffs, compared, examples, 12)
	verdicts := map[string]int{}
	for _, v := range ref {
		verdicts[v.Verdict]++
	}
	fmt.Fprintf(&b, "\nreference verdicts:")
	for _, k := range slices.Sorted(mapKeys(verdicts)) {
		fmt.Fprintf(&b, " %s %d", k, verdicts[k])
	}
	b.WriteByte('\n')
	fmt.Print(b.String())
	return os.WriteFile(filepath.Join(dir, "diff.txt"), []byte(b.String()), 0o644)
}
