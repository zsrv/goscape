// Command compilerdiff compares goscape's RuneScript compiler with the
// compiler the pinned Engine-TS runs — RuneScriptCompiler.jar — source by
// source. See README.md.
package main

import (
	"bufio"
	"embed"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/zsrv/goscape/tools/compilerdiff/vectors"
)

//go:embed java/Driver.java atn/parser.atn jar/tables.txt
var toolFiles embed.FS

// toolFile copies one of the tool's own files into the work directory and
// returns where it is.
func toolFile(work string, name ...string) (string, error) {
	b, err := toolFiles.ReadFile(strings.Join(name, "/"))
	if err != nil {
		return "", err
	}
	p := filepath.Join(work, name[len(name)-1])
	return p, os.WriteFile(p, b, 0o644)
}

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}
	var err error
	switch cmd, args := os.Args[1], os.Args[2:]; cmd {
	case "gen":
		err = cmdGen(args)
	case "run":
		err = cmdRun(args)
	case "cmp":
		err = cmdCmp(args)
	case "confirm":
		err = cmdConfirm(args)
	case "batch":
		err = cmdBatch(args)
	case "fixture":
		err = cmdFixture(args)
	case "show":
		err = cmdShow(args)
	case "one":
		err = cmdOne(args)
	case "index":
		err = cmdIndex(args)
	default:
		usage()
		os.Exit(2)
	}
	if errors.Is(err, errDiffer) {
		os.Exit(1)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "compilerdiff:", err)
		os.Exit(2)
	}
}

func usage() {
	fmt.Fprint(os.Stderr, `usage: compilerdiff <command> [flags]

  gen      write a batch of generated sources            (<work>/<name>.src.jsonl)
  run      run the jar and/or goscape-cli over a batch   (<work>/<name>.jar.jsonl, .go.jsonl)
  cmp      compare the two sides of a batch              (<work>/<name>.diff.txt)
  confirm  rerun the differing sources, one fresh JVM each
  batch    gen, run, cmp and confirm in one go
  fixture  check that the jar reproduces the committed fixture, or add to it
  show     print one source of a batch and what each side made of it
  one      run both sides over the .rs2 files given and print what each made of them
  index    print the runescript.sym the tool writes for each source of a batch (see ts/index.ts)

Every command takes -work (or $COMPILERDIFF_WORK) and -name. See README.md.
`)
}

// errDiffer is returned by the commands that found a difference.
var errDiffer = errors.New("differences found")

// common are the flags every command takes.
type common struct {
	fs        *flag.FlagSet
	work      string
	name      string
	workers   int
	jvm       string
	cli       string
	constants string
	fixture   string
}

func newCommon(cmd string) *common {
	c := &common{fs: flag.NewFlagSet(cmd, flag.ExitOnError)}
	c.fs.StringVar(&c.work, "work", os.Getenv("COMPILERDIFF_WORK"), "work directory (default $COMPILERDIFF_WORK)")
	c.fs.StringVar(&c.name, "name", "batch", "name of the batch: the files are <work>/<name>.*")
	c.fs.IntVar(&c.workers, "workers", runtime.GOMAXPROCS(0), "compiles run at once")
	c.fs.StringVar(&c.jvm, "jvm", jvmDriver, "how the jar is run: driver (one JVM per worker) or fresh (one per source)")
	c.fs.StringVar(&c.cli, "cli", "", "goscape-cli binary (default: built from ./cmd/goscape-cli into the work directory)")
	c.fs.StringVar(&c.constants, "constants", constantsRef, "the constants both compilers get: ref (the reference content's and the fixture's) or fixture")
	c.fs.StringVar(&c.fixture, "fixture", defaultFixture, "the committed fixture's directory")
	return c
}

func (c *common) parse(args []string) error {
	_ = c.fs.Parse(args)
	if c.work == "" {
		return errors.New("no work directory: give -work or set COMPILERDIFF_WORK")
	}
	abs, err := filepath.Abs(c.work)
	if err != nil {
		return err
	}
	c.work = abs
	return os.MkdirAll(c.work, 0o755)
}

func (c *common) file(suffix string) string { return filepath.Join(c.work, c.name+"."+suffix) }

// runConfig opens the reference tree and, for the goscape side, finds or
// builds goscape-cli.
func (c *common) runConfig(needCLI bool) (runConfig, error) {
	ref, err := openRefTree()
	if err != nil {
		return runConfig{}, err
	}
	cfg := runConfig{ref: ref, work: c.work, workers: c.workers, jvm: c.jvm, cli: c.cli, constants: c.constants}
	if cfg.fixture, err = filepath.Abs(c.fixture); err != nil {
		return cfg, err
	}
	if needCLI && cfg.cli == "" {
		cfg.cli = filepath.Join(c.work, "goscape-cli")
		if out, err := exec.Command("go", "build", "-o", cfg.cli, "./cmd/goscape-cli").CombinedOutput(); err != nil {
			return cfg, fmt.Errorf("go build ./cmd/goscape-cli (run compilerdiff from the module root, or give -cli): %w\n%s", err, out)
		}
	} else if needCLI {
		if cfg.cli, err = filepath.Abs(cfg.cli); err != nil {
			return cfg, err
		}
	}
	return cfg, nil
}

// readJSONL reads one JSON value per line.
func readJSONL[T any](path string) ([]T, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var out []T
	dec := json.NewDecoder(bufio.NewReaderSize(f, 1<<20))
	for {
		var v T
		if err := dec.Decode(&v); err == io.EOF {
			return out, nil
		} else if err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		out = append(out, v)
	}
}

func writeJSONL[T any](path string, values []T) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	w := bufio.NewWriterSize(f, 1<<20)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	for _, v := range values {
		if err := enc.Encode(v); err != nil {
			return err
		}
	}
	if err := w.Flush(); err != nil {
		return err
	}
	return f.Close()
}

// readSources reads a batch: a .jsonl of sources, or a fixture's vectors.txt.
func readSources(path string) ([]vectors.Source, error) {
	if !strings.HasSuffix(path, ".txt") {
		return readJSONL[vectors.Source](path)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	recs, err := vectors.ReadFixture(string(b))
	if err != nil {
		return nil, err
	}
	out := make([]vectors.Source, len(recs))
	for i, r := range recs {
		out[i] = vectors.Source{Label: r.Label, Src: r.Src}
	}
	return out, nil
}

// only keeps the sources whose label is listed in the file (one per line;
// what follows the first blank on a line is ignored).
func only(sources []vectors.Source, labelsFile string) ([]vectors.Source, error) {
	if labelsFile == "" {
		return sources, nil
	}
	b, err := os.ReadFile(labelsFile)
	if err != nil {
		return nil, err
	}
	want := map[string]bool{}
	for line := range strings.SplitSeq(string(b), "\n") {
		if label, _, _ := strings.Cut(strings.TrimSpace(line), " "); label != "" {
			want[label] = true
		}
	}
	return slices.DeleteFunc(slices.Clone(sources), func(s vectors.Source) bool { return !want[s.Label] }), nil
}

func cmdRun(args []string) error {
	c := newCommon("run")
	side := c.fs.String("side", "both", "jar, go or both")
	in := c.fs.String("in", "", "the sources: a .jsonl batch or a fixture's vectors.txt (default <work>/<name>.src.jsonl)")
	labels := c.fs.String("labels", "", "run only the sources whose label is in this file")
	if err := c.parse(args); err != nil {
		return err
	}
	return doRun(c, *side, *in, *labels)
}

func doRun(c *common, side, in, labels string) error {
	if in == "" {
		in = c.file("src.jsonl")
	}
	sources, err := readSources(in)
	if err != nil {
		return err
	}
	if sources, err = only(sources, labels); err != nil {
		return err
	}
	cfg, err := c.runConfig(side != "jar")
	if err != nil {
		return err
	}
	for _, s := range []string{"jar", "go"} {
		if side != s && side != "both" {
			continue
		}
		results, err := runAll(cfg, s, sources, os.Stderr)
		if err != nil {
			return err
		}
		if err := writeJSONL(c.file(s+".jsonl"), results); err != nil {
			return err
		}
		tally := map[string]int{}
		for _, r := range results {
			tally[r.Verdict]++
		}
		fmt.Printf("%s: %d sources:", s, len(results))
		for _, v := range slices.Sorted(maps.Keys(tally)) {
			fmt.Printf(" %s %d", v, tally[v])
		}
		fmt.Println()
	}
	return nil
}

// cmdIndex prints, for each source of a batch, the runescript.sym the tool
// gives the jar — its port of what Engine-TS writes (tsScriptIndex) — as one
// JSON object per line, {"label", "sym"} or {"label", "err"}. ts/index.ts
// prints the same from the reference's own code, for comparing the two.
func cmdIndex(args []string) error {
	c := newCommon("index")
	in := c.fs.String("in", "", "the sources (default <work>/<name>.src.jsonl)")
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
	type line struct {
		Label string `json:"label"`
		Sym   string `json:"sym"`
		Err   string `json:"err,omitzero"`
	}
	out := make([]line, len(sources))
	for i, s := range sources {
		out[i].Label = s.Label
		_, sym, err := tsScriptIndex(s.SourceFiles())
		if err != nil {
			out[i].Err = strings.TrimPrefix(err.Error(), errPackFail.Error()+": ")
		}
		out[i].Sym = sym
	}
	return writeJSONL(c.file("index.jsonl"), out)
}
