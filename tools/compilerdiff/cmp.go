package main

import (
	"errors"
	"flag"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/zsrv/goscape/pkg/pack/compiler/difftest"
)

// cmdCmp compares <vectors>.ref with <vectors>.go.
func cmdCmp(e *env, args []string) error {
	fs := flag.NewFlagSet("cmp", flag.ExitOnError)
	verbose := fs.Bool("v", false, "print each differing source with both results")
	class := fs.String("class", "", "with -v, only this class")
	limit := fs.Int("limit", 20, "with -v or -d, at most this many sources per class")
	diff := fs.Bool("d", false, "print, for each differing source, the lines only one side has")
	fs.Parse(args)
	if fs.NArg() != 1 {
		return errors.New("usage: cmp [-v] [-d] [-class C] <vectors>")
	}
	if *diff {
		*verbose, diffOnly = true, true
	}
	n, err := compare(fs.Arg(0), *verbose, *class, *limit)
	if err != nil {
		return err
	}
	if n > 0 {
		os.Exit(1)
	}
	return nil
}

// diffOnly makes compare's verbose output the lines only one side has.
var diffOnly bool

// onlyIn prints the lines of a that are not in b.
func onlyIn(prefix string, a, b []string) {
	n := 0
	for _, l := range a {
		if !slices.Contains(b, l) && !strings.HasPrefix(l, "RAW ") {
			if n++; n > 6 {
				fmt.Printf("  %s ...\n", prefix)
				return
			}
			if len(l) > 230 {
				l = l[:230] + "..."
			}
			fmt.Printf("  %s %s\n", prefix, l)
		}
	}
}

// compare prints the classes of difference between a vectors file's two
// result files and returns how many sources differ.
func compare(file string, verbose bool, class string, limit int) (int, error) {
	vectors, err := readVectors(file)
	if err != nil {
		return 0, err
	}
	ref, _, err := results(file + ".ref")
	if err != nil {
		return 0, err
	}
	got, _, err := results(file + ".go")
	if err != nil {
		return 0, err
	}
	classes := map[string][]string{}
	verdicts := map[string]int{}
	differing := 0
	for _, v := range vectors {
		r, ok := ref[v.Label]
		g, ok2 := got[v.Label]
		if !ok || !ok2 {
			return 0, fmt.Errorf("no result for %s", v.Label)
		}
		verdicts[r.Verdict]++
		c := difftest.Compare(r, g)
		if c == "" {
			continue
		}
		differing++
		if c == difftest.ClassVerdict {
			c = fmt.Sprintf("%s ref=%s go=%s", c, r.Verdict, g.Verdict)
		}
		classes[c] = append(classes[c], v.Label)
		if verbose && (class == "" || strings.HasPrefix(c, class)) && len(classes[c]) <= limit {
			if diffOnly {
				fmt.Printf("### %s: %s\n", c, v.Label)
				onlyIn("ref:", r.Lines(), g.Lines())
				onlyIn("go: ", g.Lines(), r.Lines())
			} else {
				fmt.Printf("### %s: %s", c, difftest.Describe(v.Label, v.Src, r, g))
			}
		}
	}
	var tally []string
	for _, k := range slices.Sorted(maps.Keys(verdicts)) {
		tally = append(tally, fmt.Sprintf("%s %d", k, verdicts[k]))
	}
	fmt.Printf("%s: %d sources (reference: %s); %d differ\n", filepath.Base(file), len(vectors), strings.Join(tally, ", "), differing)
	for _, c := range slices.Sorted(maps.Keys(classes)) {
		labels := classes[c]
		shown := labels
		if len(shown) > 12 {
			shown = shown[:12]
		}
		more := ""
		if len(labels) > len(shown) {
			more = " ..."
		}
		fmt.Printf("  %-28s %5d  %s%s\n", c, len(labels), strings.Join(shown, " "), more)
	}
	return differing, nil
}

var fixtureToken = regexp.MustCompile(`[A-Za-z0-9_:+.]+`)

// cmdFixture rewrites the committed fixture from vectors files and their
// reference results: vectors.txt (the sources, in the files' order, with
// what the reference made of each), pack/*.pack and scripts/engine.rs2 cut
// to the names the sources and the constants use. A vector is marked `tree`
// when goscape's result on that cut tree (<vectors>.cut, from `go -cut`,
// which is run here after the cut is written) is not the reference's while
// its result on the whole tree is: its result needs what only the packed
// configs know.
func cmdFixture(e *env, args []string) error {
	fs := flag.NewFlagSet("fixture", flag.ExitOnError)
	out := fs.String("o", e.fixture, "the fixture directory to write")
	fs.Parse(args)
	if fs.NArg() == 0 {
		return errors.New("usage: fixture [-o dir] <vectors>...")
	}
	var all []difftest.Vector
	refs := map[string]difftest.Result{}
	seen := map[string]bool{}
	for _, file := range fs.Args() {
		flavour, err := flavourOf(file)
		if err != nil {
			return err
		}
		if flavour != flavourFixture {
			return fmt.Errorf("%s is of flavour %q: a fixture's sources are compiled with the fixture's constants (see `add`)", file, flavour)
		}
		vectors, err := readVectors(file)
		if err != nil {
			return err
		}
		ref, _, err := results(file + ".ref")
		if err != nil {
			return err
		}
		for _, v := range vectors {
			r, ok := ref[v.Label]
			if !ok {
				return fmt.Errorf("%s: no reference result for %s", file, v.Label)
			}
			if r.Verdict != difftest.Accept && r.Verdict != difftest.Reject && r.Verdict != difftest.Throw {
				return fmt.Errorf("%s: the reference's verdict on %s is %q", file, v.Label, r.Verdict)
			}
			if seen[v.Label] {
				return fmt.Errorf("label %s twice", v.Label)
			}
			seen[v.Label] = true
			refs[v.Label] = r
			all = append(all, difftest.Vector{Label: v.Label, Src: v.Src, Verdict: r.Verdict, Want: difftest.Fixture(r)})
		}
	}

	// the cut: the lines of pack/*.pack and engine.rs2 whose name occurs in a source or a constant
	constants, err := os.ReadFile(filepath.Join(e.fixture, "scripts", "literals.constant"))
	if err != nil {
		return err
	}
	tokens := map[string]bool{}
	for _, v := range all {
		for _, t := range fixtureToken.FindAllString(v.Src, -1) {
			tokens[t] = true
		}
	}
	for _, t := range fixtureToken.FindAllString(string(constants), -1) {
		tokens[t] = true
	}
	if err := os.MkdirAll(filepath.Join(*out, "pack"), 0o755); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Join(*out, "scripts"), 0o755); err != nil {
		return err
	}
	old, _ := filepath.Glob(filepath.Join(*out, "pack", "*.pack"))
	for _, f := range old {
		if err := os.Remove(f); err != nil {
			return err
		}
	}
	packs, err := filepath.Glob(filepath.Join(e.content, "pack", "*.pack"))
	if err != nil {
		return err
	}
	slices.Sort(packs)
	nPacks := 0
	for _, p := range packs {
		if filepath.Base(p) == "script.pack" {
			continue
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		var keep strings.Builder
		for line := range strings.Lines(string(b)) {
			if _, name, ok := strings.Cut(strings.TrimSuffix(line, "\n"), "="); ok && tokens[name] {
				keep.WriteString(line)
			}
		}
		if keep.Len() > 0 {
			nPacks++
			if err := os.WriteFile(filepath.Join(*out, "pack", filepath.Base(p)), []byte(keep.String()), 0o644); err != nil {
				return err
			}
		}
	}
	engine, err := os.ReadFile(filepath.Join(e.content, "scripts", "engine.rs2"))
	if err != nil {
		return err
	}
	command := regexp.MustCompile(`^\[command,\.?([a-z0-9_]+)\*?\]`)
	var cut strings.Builder
	cut.WriteString("// the commands the literal fixture's sources name, as the 225 content declares them\n")
	nCommands := 0
	for line := range strings.Lines(string(engine)) {
		if m := command.FindStringSubmatch(line); m != nil && tokens[m[1]] {
			cut.WriteString(line)
			nCommands++
		}
	}
	if err := os.WriteFile(filepath.Join(*out, "scripts", "engine.rs2"), []byte(cut.String()), 0o644); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(*out, "scripts", "literals.constant"), constants, 0o644); err != nil {
		return err
	}

	// the vectors that need the whole tree
	write := func() error {
		var b strings.Builder
		for _, v := range all {
			b.WriteString(v.String())
		}
		return os.WriteFile(filepath.Join(*out, "vectors.txt"), []byte(b.String()), 0o644)
	}
	if err := write(); err != nil {
		return err
	}
	cutEnv := *e
	cutEnv.fixture = *out
	cutFile := filepath.Join(e.work, "fixture.cut")
	if err := cutEnv.runGo(filepath.Join(*out, "vectors.txt"), cutFile, true); err != nil {
		return err
	}
	onCut, _, err := results(cutFile)
	if err != nil {
		return err
	}
	nTree := 0
	for i := range all {
		if !difftest.Check(all[i], onCut[all[i].Label]) {
			all[i].TreeOnly = true
			nTree++
		}
	}
	if err := write(); err != nil {
		return err
	}
	fmt.Printf("%s: %d vectors; %d tree-only; %d pack files; %d commands\n", *out, len(all), nTree, nPacks, nCommands)
	return nil
}

// cmdOne runs both compilers over single source files and prints what each
// made of them.
func cmdOne(e *env, args []string) error {
	fs := flag.NewFlagSet("one", flag.ExitOnError)
	flavour := fs.String("flavour", flavourContent, "the tree: content (every constant of the reference content) or fixture (the fixture's constants)")
	fs.Parse(args)
	if fs.NArg() == 0 {
		return errors.New("usage: one [-flavour f] <source.rs2>...")
	}
	var b strings.Builder
	fmt.Fprintf(&b, "# flavour: %s\n", *flavour)
	var labels []string
	for _, f := range fs.Args() {
		src, err := os.ReadFile(f)
		if err != nil {
			return err
		}
		label := strings.TrimSuffix(filepath.Base(f), ".rs2")
		labels = append(labels, label)
		b.WriteString(difftest.Vector{Label: label, Src: string(src)}.String())
	}
	file := filepath.Join(e.work, "one.txt")
	if err := os.WriteFile(file, []byte(b.String()), 0o644); err != nil {
		return err
	}
	if err := e.runRef(file, file+".ref", false); err != nil {
		return err
	}
	if err := e.runGo(file, file+".go", false); err != nil {
		return err
	}
	vectors, err := readVectors(file)
	if err != nil {
		return err
	}
	ref, _, _ := results(file + ".ref")
	got, _, _ := results(file + ".go")
	for _, v := range vectors {
		c := difftest.Compare(ref[v.Label], got[v.Label])
		if c == "" {
			c = "same"
		}
		fmt.Printf("### %s: %s", c, difftest.Describe(v.Label, v.Src, ref[v.Label], got[v.Label]))
	}
	return nil
}

// cmdExtract appends sources of a vectors file, by label, to another file
// (records without a result), to be given to `ref` and `fixture`.
func cmdExtract(e *env, args []string) error {
	fs := flag.NewFlagSet("extract", flag.ExitOnError)
	out := fs.String("o", "", "the vectors file to append to")
	fs.Parse(args)
	if *out == "" || fs.NArg() < 2 {
		return errors.New("usage: extract -o <file> <vectors> <label>...")
	}
	vectors, err := readVectors(fs.Arg(0))
	if err != nil {
		return err
	}
	f, err := os.OpenFile(*out, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()
	for _, label := range fs.Args()[1:] {
		i := slices.IndexFunc(vectors, func(v difftest.Vector) bool { return v.Label == label })
		if i < 0 {
			return fmt.Errorf("%s has no source %s", fs.Arg(0), label)
		}
		if _, err := f.WriteString(difftest.Vector{Label: label, Src: vectors[i].Src}.String()); err != nil {
			return err
		}
	}
	return nil
}
