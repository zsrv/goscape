package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/zsrv/goscape/tools/compilerdiff/vectors"
)

// cmdFixture works on the committed fixture (<fixture>/vectors.txt, pack/,
// scripts/):
//
//	fixture -check          run the jar over every vector's source and report
//	                        the vectors it does not reproduce
//	fixture -add <file>     append the sources of <work>/<name>.src.jsonl whose
//	                        label is in the file (`all`: every one), with what
//	                        the jar made of them (<work>/<name>.jar.jsonl), and
//	                        cut pack/ and scripts/engine.rs2 again
//	fixture -tree <file>    mark the vectors whose label is in the file `tree`
func cmdFixture(args []string) error {
	c := newCommon("fixture")
	check := c.fs.Bool("check", false, "check that the jar reproduces the fixture")
	add := c.fs.String("add", "", "file of labels to add from the batch, or `all`")
	tree := c.fs.String("tree", "", "file of labels to mark `tree`")
	c.fs.Lookup("constants").DefValue = constantsFixture
	if err := c.parse(args); err != nil {
		return err
	}
	path := filepath.Join(c.fixture, "vectors.txt")
	text, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	recs, err := vectors.ReadFixture(string(text))
	if err != nil {
		return err
	}
	switch {
	case *check:
		return fixtureCheck(c, recs)
	case *add != "":
		return fixtureAdd(c, recs, *add)
	case *tree != "":
		labels, err := readLabels(*tree)
		if err != nil {
			return err
		}
		n := 0
		for i := range recs {
			if labels[recs[i].Label] && !recs[i].TreeOnly {
				recs[i].TreeOnly = true
				n++
			}
		}
		fmt.Printf("%d vectors marked `tree`\n", n)
		return writeFixture(path, recs)
	}
	return errors.New("fixture: give -check, -add or -tree")
}

func readLabels(path string) (map[string]bool, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	out := map[string]bool{}
	for f := range strings.FieldsSeq(string(b)) {
		out[f] = true
	}
	return out, nil
}

func writeFixture(path string, recs []vectors.Record) error {
	var b strings.Builder
	for _, r := range recs {
		b.WriteString(r.Format())
	}
	return os.WriteFile(path, []byte(b.String()), 0o644)
}

// fixtureCheck runs the jar over the fixture's sources, with the fixture's
// constants, and compares what it makes of each with the record — the whole
// record, syntax errors and their wording included.
func fixtureCheck(c *common, recs []vectors.Record) error {
	cfg, err := c.runConfig(false)
	if err != nil {
		return err
	}
	cfg.constants = constantsFixture
	sources := make([]vectors.Source, len(recs))
	for i, r := range recs {
		sources[i] = vectors.Source{Label: r.Label, Src: r.Src}
	}
	results, err := runAll(cfg, "jar", sources, os.Stderr)
	if err != nil {
		return err
	}
	if err := writeJSONL(c.file("jar.jsonl"), results); err != nil {
		return err
	}
	bad := 0
	for i, r := range recs {
		verdict, want := vectors.FixtureForm(results[i])
		if verdict == r.Verdict && (slices.Equal(want, r.Want) || verdict == vectors.Accept && vectors.UnreadableScripts[r.Label]) {
			continue
		}
		if bad++; bad <= 10 {
			fmt.Printf("### %s\n%s  fixture: %s\n      %s\n  jar now: %s\n      %s\n", r.Label, indent(r.Src, 30),
				r.Verdict, clip(strings.Join(r.Want, "\n      "), 1200), verdict, clip(strings.Join(want, "\n      "), 1200))
		} else {
			fmt.Printf("### %s\n", r.Label)
		}
	}
	fmt.Printf("fixture: %d vectors run on the jar (-jvm %s); %d not reproduced\n", len(recs), cfg.jvm, bad)
	if bad > 0 {
		return errDiffer
	}
	return nil
}

var nameToken = regexp.MustCompile(`[A-Za-z0-9_:+.]+`)

// fixtureAdd appends vectors and cuts the fixture's pack/ and
// scripts/engine.rs2 again: of the reference content's pack files and
// command declarations, the lines whose name occurs in a source (or in the
// constants), so that the fixture stays small and the test needs no
// reference tree.
func fixtureAdd(c *common, recs []vectors.Record, labelsFile string) error {
	ref, err := openRefTree()
	if err != nil {
		return err
	}
	sources, err := readSources(c.file("src.jsonl"))
	if err != nil {
		return err
	}
	labels := map[string]bool{}
	if labelsFile == "all" {
		for _, s := range sources {
			labels[s.Label] = true
		}
	} else if labels, err = readLabels(labelsFile); err != nil {
		return err
	}
	results, err := readJSONL[vectors.Result](c.file("jar.jsonl"))
	if err != nil {
		return err
	}
	res := byLabel(results)
	have := map[string]bool{}
	for _, r := range recs {
		have[r.Label] = true
	}
	added := 0
	for _, s := range sources {
		if !labels[s.Label] {
			continue
		}
		r, ok := res[s.Label]
		switch {
		case have[s.Label]:
			return fmt.Errorf("the fixture already has a vector %s", s.Label)
		case !ok:
			return fmt.Errorf("%s: no jar result in the batch", s.Label)
		case len(s.Files) > 0:
			return fmt.Errorf("%s: the fixture holds one-file sources only", s.Label)
		case r.Verdict != vectors.Accept && r.Verdict != vectors.Reject && r.Verdict != vectors.Throw:
			return fmt.Errorf("%s: the fixture has no form for the verdict %s", s.Label, r.Verdict)
		}
		verdict, want := vectors.FixtureForm(r)
		recs = append(recs, vectors.Record{Label: s.Label, Src: s.Src, Verdict: verdict, Want: want})
		have[s.Label] = true
		added++
	}
	if err := writeFixture(filepath.Join(c.fixture, "vectors.txt"), recs); err != nil {
		return err
	}

	tokens := map[string]bool{}
	note := func(text string) {
		for _, t := range nameToken.FindAllString(text, -1) {
			tokens[t] = true
			tokens[strings.ToLower(t)] = true
			tokens[strings.TrimPrefix(t, ".")] = true // a command's dot form
		}
	}
	for _, r := range recs {
		// the label too: the fixture's cut has always been made that way
		note(r.Label)
		note(r.Src)
	}
	consts, err := os.ReadFile(filepath.Join(c.fixture, "scripts", "literals.constant"))
	if err != nil {
		return err
	}
	note(string(consts))

	packDir := filepath.Join(c.fixture, "pack")
	if err := emptyDir(packDir); err != nil {
		return err
	}
	packs, err := filepath.Glob(filepath.Join(ref.content, "pack", "*.pack"))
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
			if _, name, ok := strings.Cut(strings.TrimRight(line, "\n"), "="); ok && tokens[name] {
				keep.WriteString(line)
			}
		}
		if keep.Len() > 0 {
			nPacks++
			if err := os.WriteFile(filepath.Join(packDir, filepath.Base(p)), []byte(keep.String()), 0o644); err != nil {
				return err
			}
		}
	}
	// a starred command (`weakqueue*`) and a dot form (`.npc_find`) go with the
	// plain one: the sources name it, and `*` is no part of a token
	command := regexp.MustCompile(`^\[command,\.?([a-z0-9_]+)\*?\]`)
	eng, err := os.ReadFile(filepath.Join(ref.content, "scripts", "engine.rs2"))
	if err != nil {
		return err
	}
	old, err := os.ReadFile(filepath.Join(c.fixture, "scripts", "engine.rs2"))
	if err != nil {
		return err
	}
	head, _, _ := strings.Cut(string(old), "\n")
	var cut strings.Builder
	cut.WriteString(head + "\n")
	nCommands := 0
	for line := range strings.Lines(string(eng)) {
		if m := command.FindStringSubmatch(line); m != nil && tokens[m[1]] {
			cut.WriteString(line)
			nCommands++
		}
	}
	if err := os.WriteFile(filepath.Join(c.fixture, "scripts", "engine.rs2"), []byte(cut.String()), 0o644); err != nil {
		return err
	}
	fmt.Printf("fixture: %d vectors added, %d in all; %d pack files, %d commands\n", added, len(recs), nPacks, nCommands)
	return nil
}
