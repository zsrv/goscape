package main

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"

	"github.com/zsrv/goscape/tools/compilerdiff/vectors"
)

// byLabel indexes results.
func byLabel(results []vectors.Result) map[string]vectors.Result {
	m := make(map[string]vectors.Result, len(results))
	for _, r := range results {
		m[r.Label] = r
	}
	return m
}

// describe prints one side's result in a few lines.
func describe(side string, r vectors.Result) string {
	var b strings.Builder
	fmt.Fprintf(&b, "  %s: %s\n", side, r.Verdict)
	if r.Thrown != "" {
		fmt.Fprintf(&b, "      %s\n", clip(r.Thrown, 400))
	}
	for i, d := range r.Diags {
		if i == 6 {
			fmt.Fprintf(&b, "      … %d more\n", len(r.Diags)-i)
			break
		}
		fmt.Fprintf(&b, "      %s\n", clip(d.String(), 300))
	}
	for i, s := range r.Scripts {
		if i == 4 {
			fmt.Fprintf(&b, "      … %d more\n", len(r.Scripts)-i)
			break
		}
		fmt.Fprintf(&b, "      %s\n", clip(s, 400))
	}
	return b.String()
}

func indent(src string, limit int) string {
	var b strings.Builder
	n := 0
	for line := range strings.Lines(src) {
		if n++; n > limit {
			b.WriteString("    > …\n")
			break
		}
		b.WriteString("    > " + strings.TrimRight(line, "\n") + "\n")
	}
	return b.String()
}

func sourceText(s vectors.Source) string {
	if len(s.Files) == 0 {
		return s.Src
	}
	var b strings.Builder
	for _, f := range s.Files {
		b.WriteString("---- " + f.Name + "\n" + f.Src)
	}
	return b.String()
}

// compareBatch compares the two sides and returns the differing labels by
// class.
func compareBatch(sources []vectors.Source, jar, goscape []vectors.Result, opt vectors.Options) (classes map[string][]string, compared int) {
	ref, got := byLabel(jar), byLabel(goscape)
	classes = map[string][]string{}
	for _, s := range sources {
		r, okR := ref[s.Label]
		g, okG := got[s.Label]
		if !okR || !okG {
			continue
		}
		compared++
		if class := vectors.Compare(r, g, opt); class != "" {
			classes[class] = append(classes[class], s.Label)
		}
	}
	return classes, compared
}

func cmdCmp(args []string) error {
	c := newCommon("cmp")
	in := c.fs.String("in", "", "the sources (default <work>/<name>.src.jsonl)")
	bytes := c.fs.Bool("bytes", true, "also hold script.dat and script.idx to the same bytes")
	excerpts := c.fs.Bool("excerpts", true, "also compare the source line and caret printed under each diagnostic")
	verbose := c.fs.Int("v", 3, "sources shown per class")
	if err := c.parse(args); err != nil {
		return err
	}
	return doCmp(c, *in, vectors.Options{Bytes: *bytes, Excerpts: *excerpts}, *verbose)
}

func doCmp(c *common, in string, opt vectors.Options, verbose int) error {
	if in == "" {
		in = c.file("src.jsonl")
	}
	sources, err := readSources(in)
	if err != nil {
		return err
	}
	jar, err := readJSONL[vectors.Result](c.file("jar.jsonl"))
	if err != nil {
		return err
	}
	goscape, err := readJSONL[vectors.Result](c.file("go.jsonl"))
	if err != nil {
		return err
	}
	classes, compared := compareBatch(sources, jar, goscape, opt)
	ref, got := byLabel(jar), byLabel(goscape)
	src := map[string]vectors.Source{}
	for _, s := range sources {
		src[s.Label] = s
	}
	var list strings.Builder
	total := 0
	for _, class := range slices.Sorted(maps.Keys(classes)) {
		labels := classes[class]
		total += len(labels)
		fmt.Printf("-- %s: %d\n", class, len(labels))
		for i, l := range labels {
			fmt.Fprintf(&list, "%s %s\n", l, class)
			if i < verbose {
				fmt.Printf("### %s\n%s%s%s", l, indent(sourceText(src[l]), 40), describe("jar", ref[l]), describe("go ", got[l]))
			}
		}
	}
	if err := os.WriteFile(c.file("diff.txt"), []byte(list.String()), 0o644); err != nil {
		return err
	}
	tally := map[string]int{}
	for _, r := range jar {
		tally[r.Verdict]++
	}
	fmt.Printf("%s: %d sources compared (jar:", c.name, compared)
	for _, v := range slices.Sorted(maps.Keys(tally)) {
		fmt.Printf(" %s %d", v, tally[v])
	}
	fmt.Printf("); %d differ\n", total)
	if total > 0 {
		return errDiffer
	}
	return nil
}

// cmdConfirm reruns the sources of <name>.diff.txt (or of -labels) on the
// jar with one fresh JVM each and reports where that is not what the driver
// said.
func cmdConfirm(args []string) error {
	c := newCommon("confirm")
	in := c.fs.String("in", "", "the sources (default <work>/<name>.src.jsonl)")
	labels := c.fs.String("labels", "", "the labels to rerun (default <work>/<name>.diff.txt)")
	if err := c.parse(args); err != nil {
		return err
	}
	return doConfirm(c, *in, *labels)
}

func doConfirm(c *common, in, labels string) error {
	if in == "" {
		in = c.file("src.jsonl")
	}
	if labels == "" {
		labels = c.file("diff.txt")
	}
	sources, err := readSources(in)
	if err != nil {
		return err
	}
	if sources, err = only(sources, labels); err != nil {
		return err
	}
	driver, err := readJSONL[vectors.Result](c.file("jar.jsonl"))
	if err != nil {
		return err
	}
	cfg, err := c.runConfig(false)
	if err != nil {
		return err
	}
	cfg.jvm = jvmFresh
	fresh, err := runAll(cfg, "jar", sources, nil)
	if err != nil {
		return err
	}
	if err := writeJSONL(c.file("fresh.jsonl"), fresh); err != nil {
		return err
	}
	was := byLabel(driver)
	bad := 0
	for _, f := range fresh {
		d := was[f.Label]
		d.Raw, f.Raw = "", ""
		if !reflect.DeepEqual(d, f) {
			bad++
			fmt.Printf("### %s: the driver's result is not a fresh JVM's\n%s%s", f.Label, describe("driver", d), describe("fresh ", f))
		}
	}
	fmt.Printf("%s: %d sources rerun with a fresh JVM each; %d differ from the driver's result\n", c.name, len(fresh), bad)
	if bad > 0 {
		return errDiffer
	}
	return nil
}

func cmdShow(args []string) error {
	c := newCommon("show")
	in := c.fs.String("in", "", "the sources (default <work>/<name>.src.jsonl)")
	raw := c.fs.Bool("raw", false, "also print what each compiler printed")
	if err := c.parse(args); err != nil {
		return err
	}
	if *in == "" {
		*in = c.file("src.jsonl")
	}
	sources, err := readSources(*in)
	if err != nil {
		return err
	}
	jar, _ := readJSONL[vectors.Result](c.file("jar.jsonl"))
	goscape, _ := readJSONL[vectors.Result](c.file("go.jsonl"))
	ref, got := byLabel(jar), byLabel(goscape)
	for _, s := range sources {
		if !slices.Contains(c.fs.Args(), s.Label) {
			continue
		}
		fmt.Printf("### %s\n%s%s%s", s.Label, indent(sourceText(s), 200), describe("jar", ref[s.Label]), describe("go ", got[s.Label]))
		if *raw {
			fmt.Printf("---- jar printed\n%s\n---- goscape printed\n%s\n", ref[s.Label].Raw, got[s.Label].Raw)
		}
	}
	return nil
}

// cmdOne runs both compilers over one source — the files named on the command
// line, t.rs2 first — and prints what each made of it.
func cmdOne(args []string) error {
	c := newCommon("one")
	raw := c.fs.Bool("raw", false, "also print what each compiler printed")
	if err := c.parse(args); err != nil {
		return err
	}
	src := vectors.Source{Label: "one"}
	for i, path := range c.fs.Args() {
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		name := filepath.Base(path)
		if i == 0 && len(c.fs.Args()) == 1 {
			name = "t.rs2"
		}
		src.Files = append(src.Files, vectors.File{Name: name, Src: string(b)})
	}
	if len(src.Files) == 0 {
		return errors.New("one: name the .rs2 file(s)")
	}
	cfg, err := c.runConfig(true)
	if err != nil {
		return err
	}
	cfg.workers = 1
	jar, err := runAll(cfg, "jar", []vectors.Source{src}, nil)
	if err != nil {
		return err
	}
	goscape, err := runAll(cfg, "go", []vectors.Source{src}, nil)
	if err != nil {
		return err
	}
	fmt.Print(describe("jar", jar[0]), describe("go ", goscape[0]))
	if *raw {
		fmt.Printf("---- jar printed\n%s\n---- goscape printed\n%s\n", jar[0].Raw, goscape[0].Raw)
	}
	class := vectors.Compare(jar[0], goscape[0], vectors.Options{Bytes: true, Excerpts: true})
	if class != "" {
		fmt.Println("differ:", class)
		return errDiffer
	}
	fmt.Println("the same")
	return nil
}
