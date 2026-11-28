// compilerdiff runs the script compiler this pin's Engine-TS bundles
// (@lostcityrs/runescript) and goscape's over the same one-file sources and
// compares what each makes of them. See README.md.
package main

import (
	_ "embed"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
)

//go:embed refrun.ts
var refrunTS []byte

const (
	envRef  = "GOSCAPE_REF225_DIR"
	envWork = "GOSCAPE_COMPILERDIFF_DIR"
)

// env is what every command needs: the reference checkout and a private
// work directory.
type env struct {
	ref     string // the reference `engine` directory
	content string // the reference content directory
	work    string
	fixture string // the committed fixture directory
	jobs    int
}

func usage() {
	fmt.Fprintf(os.Stderr, `usage: compilerdiff [flags] <command> [args]

  ref [-isolate] <vectors>      run the reference compiler over a vectors file -> <vectors>.ref
  go [-cut] <vectors>           run goscape's compiler over it -> <vectors>.go (-cut: on the fixture's cut tree -> .cut)
  cmp [-v] [-class C] <vectors> compare <vectors>.ref with <vectors>.go
  gen -seed S -n N -o <vectors> write N generated sources
  batch -seed S -n N [-o file]  gen, ref, go, cmp
  fixture [-o dir] <vectors>... rewrite the committed fixture from the vectors files' .ref (and .cut)
  extract -o <file> <vectors> <label>...   append sources of a vectors file to another, for the fixture
  one <source.rs2>...           both compilers over single sources, printed
  content                       the whole reference content: goscape's scripts against the reference pack's

flags:
`)
	flag.PrintDefaults()
	fmt.Fprintf(os.Stderr, "\n%s names the reference `engine` directory; %s (or -work) a private work directory.\n", envRef, envWork)
}

func main() {
	e := &env{}
	flag.StringVar(&e.work, "work", os.Getenv(envWork), "work directory (default $"+envWork+")")
	flag.StringVar(&e.fixture, "fixture", filepath.FromSlash("pkg/pack/compiler/testdata/literals225"), "the committed fixture directory")
	flag.IntVar(&e.jobs, "j", min(runtime.GOMAXPROCS(0), 16), "workers per compiler")
	flag.Usage = usage
	flag.Parse()
	if flag.NArg() == 0 {
		usage()
		os.Exit(2)
	}
	cmd, args := flag.Arg(0), flag.Args()[1:]
	if cmd == "go-worker" { // the `go` command's child: see runGoWorker
		if err := runGoWorker(args); err != nil {
			fmt.Fprintln(os.Stderr, "go-worker:", err)
			os.Exit(1)
		}
		return
	}
	e.ref = os.Getenv(envRef)
	if e.ref == "" {
		fatal("%s is not set (the reference `engine` directory)", envRef)
	}
	if e.work == "" {
		fatal("no work directory: set %s or pass -work", envWork)
	}
	for _, p := range []*string{&e.ref, &e.work, &e.fixture} {
		abs, err := filepath.Abs(*p)
		if err != nil {
			fatal("%v", err)
		}
		*p = abs
	}
	e.content = filepath.Join(e.ref, "..", "content")
	if err := os.MkdirAll(e.work, 0o755); err != nil {
		fatal("%v", err)
	}

	var err error
	switch cmd {
	case "ref":
		err = cmdRef(e, args)
	case "go":
		err = cmdGo(e, args)
	case "cmp":
		err = cmdCmp(e, args)
	case "gen":
		err = cmdGen(e, args)
	case "batch":
		err = cmdBatch(e, args)
	case "fixture":
		err = cmdFixture(e, args)
	case "extract":
		err = cmdExtract(e, args)
	case "one":
		err = cmdOne(e, args)
	case "content":
		err = cmdContent(e, args)
	default:
		usage()
		os.Exit(2)
	}
	if err != nil {
		fatal("%s: %v", cmd, err)
	}
}

func fatal(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "compilerdiff: "+format+"\n", args...)
	os.Exit(1)
}
