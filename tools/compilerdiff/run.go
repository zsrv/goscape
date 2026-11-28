package main

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/zsrv/goscape/pkg/pack/compiler"
	"github.com/zsrv/goscape/pkg/pack/compiler/difftest"
	"github.com/zsrv/goscape/pkg/pack/compiler/runescript"
)

// sourceTimeout is how long one source may take before its compiler is
// taken to hang. A compile takes a tenth of a second.
const sourceTimeout = 60 * time.Second

// goMemoryLimit caps a goscape worker's address space, so a compile that
// runs away is a crash and not the machine's problem.
const goMemoryLimit = 6 << 30

// results reads a result file (`### label`, `=== verdict`, lines) into
// label -> result.
func results(file string) (map[string]difftest.Result, []string, error) {
	b, err := os.ReadFile(file)
	if err != nil {
		return nil, nil, err
	}
	out := map[string]difftest.Result{}
	var order []string
	for rec := range strings.SplitSeq(string(b), "\n### ") {
		rec = strings.TrimPrefix(rec, "### ")
		if strings.TrimSpace(rec) == "" {
			continue
		}
		lines := strings.Split(strings.TrimRight(rec, "\n"), "\n")
		if len(lines) < 2 || !strings.HasPrefix(lines[1], "=== ") {
			return nil, nil, fmt.Errorf("%s: record %q has no verdict", file, lines[0])
		}
		out[lines[0]] = difftest.ParseResult(strings.TrimPrefix(lines[1], "=== "), lines[2:])
		order = append(order, lines[0])
	}
	return out, order, nil
}

func record(label string, r difftest.Result) string {
	var b strings.Builder
	b.WriteString("### " + label + "\n=== " + r.Verdict + "\n")
	for _, l := range r.Lines() {
		b.WriteString(l + "\n")
	}
	return b.String()
}

// runShares deals the vectors out to n workers and collects what they
// write. A worker is a process started by start(share, first, resultFile)
// that handles the vectors k >= first with k % n == share in order and
// appends a record per vector to resultFile. A worker that stops writing for
// sourceTimeout is killed and the vector it was on recorded as a hang; one
// that dies, as a crash; either way the next worker starts after it.
func runShares(vectors []difftest.Vector, n int, out string, start func(ctx context.Context, share, first int, resultFile string) *exec.Cmd) error {
	n = max(1, min(n, len(vectors)))
	errs := make([]error, n)
	var wg sync.WaitGroup
	for share := range n {
		wg.Go(func() {
			part := fmt.Sprintf("%s.%d", out, share)
			_ = os.Remove(part)
			first := share
			for first < len(vectors) {
				ctx, cancel := context.WithCancel(context.Background())
				cmd := start(ctx, share, first, part)
				var stderr bytes.Buffer
				cmd.Stderr = &stderr
				cmd.Stdout = &stderr
				if err := cmd.Start(); err != nil {
					cancel()
					errs[share] = err
					return
				}
				done := make(chan error, 1)
				go func() { done <- cmd.Wait() }()
				var err error
				hung := false
				size, last := int64(-1), time.Now()
			wait:
				for {
					select {
					case err = <-done:
						break wait
					case <-time.After(200 * time.Millisecond):
						if st, serr := os.Stat(part); serr == nil && st.Size() != size {
							size, last = st.Size(), time.Now()
						} else if time.Since(last) > sourceTimeout {
							hung = true
							cancel()
							err = <-done
							break wait
						}
					}
				}
				cancel()
				if err == nil {
					return
				}
				// which vector was it on?
				got, _, rerr := results(part)
				if rerr != nil && !errors.Is(rerr, os.ErrNotExist) {
					errs[share] = rerr
					return
				}
				k := first
				for k < len(vectors) {
					if _, ok := got[vectors[k].Label]; !ok {
						break
					}
					k += n
				}
				if k >= len(vectors) {
					return
				}
				verdict := difftest.Crash
				if hung {
					verdict = difftest.Hang
				}
				f, ferr := os.OpenFile(part, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
				if ferr != nil {
					errs[share] = ferr
					return
				}
				msg := strings.ReplaceAll(strings.TrimSpace(lastLines(stderr.String(), 12)), "\n", " | ")
				fmt.Fprintf(f, "### %s\n=== %s\nDIED: %v: %s\n", vectors[k].Label, verdict, err, msg)
				f.Close()
				first = k + n
			}
		})
	}
	wg.Wait()
	if err := errors.Join(errs...); err != nil {
		return err
	}
	// one file, in the vectors' order
	all := map[string]difftest.Result{}
	for share := range n {
		part := fmt.Sprintf("%s.%d", out, share)
		got, _, err := results(part)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		for l, r := range got {
			all[l] = r
		}
		_ = os.Remove(part)
	}
	var b strings.Builder
	for _, v := range vectors {
		r, ok := all[v.Label]
		if !ok {
			return fmt.Errorf("no result for %s", v.Label)
		}
		b.WriteString(record(v.Label, r))
	}
	return os.WriteFile(out, []byte(b.String()), 0o644)
}

func lastLines(s string, n int) string {
	lines := strings.Split(strings.TrimRight(s, "\n"), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "\n")
}

func readVectors(file string) ([]difftest.Vector, error) {
	vectors, err := difftest.ReadVectors(file)
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	for _, v := range vectors {
		if seen[v.Label] {
			return nil, fmt.Errorf("%s: label %s twice", file, v.Label)
		}
		seen[v.Label] = true
		if why := difftest.ValidSource(v.Src); why != "" {
			return nil, fmt.Errorf("%s: the source of %s %s", file, v.Label, why)
		}
	}
	return vectors, nil
}

// cmdRef runs the reference compiler over a vectors file.
func cmdRef(e *env, args []string) error {
	fs := flag.NewFlagSet("ref", flag.ExitOnError)
	isolate := fs.Bool("isolate", false, "one bun process per source (the compiler exits the process on a rejected source; without -isolate that exit is caught and a process serves many sources)")
	fs.Parse(args)
	if fs.NArg() != 1 {
		return errors.New("usage: ref [-isolate] <vectors>")
	}
	return e.runRef(fs.Arg(0), fs.Arg(0)+".ref", *isolate)
}

func (e *env) runRef(file, out string, isolate bool) error {
	file, err := filepath.Abs(file)
	if err != nil {
		return err
	}
	vectors, err := readVectors(file)
	if err != nil {
		return err
	}
	flavour, err := flavourOf(file)
	if err != nil {
		return err
	}
	n := max(1, min(e.jobs, len(vectors)))
	engines := make([]string, n)
	for i := range n {
		if engines[i], err = e.refTree(i, flavour); err != nil {
			return err
		}
	}
	bun := func(ctx context.Context, engine, part string, share, shares, first int) *exec.Cmd {
		cmd := exec.CommandContext(ctx, "bun", "run", "refrun.ts", file, part, strconv.Itoa(share), strconv.Itoa(shares), strconv.Itoa(first))
		cmd.Dir = engine
		cmd.Env = append(os.Environ(), "BUILD_SRC_DIR=../content")
		return cmd
	}
	if !isolate {
		return runShares(vectors, n, out, func(ctx context.Context, share, first int, part string) *exec.Cmd {
			return bun(ctx, engines[share], part, share, n, first)
		})
	}
	// one process per source: vector k alone is share k of len(vectors)
	return runShares(vectors, n, out, func(ctx context.Context, share, first int, part string) *exec.Cmd {
		script := fmt.Sprintf(`for k in $(seq %d %d %d); do bun run refrun.ts "$0" "$1" $k %d $k || exit 9; done`, first, n, len(vectors)-1, len(vectors))
		cmd := exec.CommandContext(ctx, "sh", "-c", script, file, part)
		cmd.Dir = engines[share]
		cmd.Env = append(os.Environ(), "BUILD_SRC_DIR=../content")
		return cmd
	})
}

// cmdGo runs goscape's compiler over a vectors file, in copies of this
// program (a compile that hangs or exhausts memory then costs one source).
func cmdGo(e *env, args []string) error {
	fs := flag.NewFlagSet("go", flag.ExitOnError)
	cut := fs.Bool("cut", false, "compile on the committed fixture's cut tree, without the packed configs (-> <vectors>.cut)")
	fs.Parse(args)
	if fs.NArg() != 1 {
		return errors.New("usage: go [-cut] <vectors>")
	}
	out := fs.Arg(0) + ".go"
	if *cut {
		out = fs.Arg(0) + ".cut"
	}
	return e.runGo(fs.Arg(0), out, *cut)
}

func (e *env) runGo(file, out string, cut bool) error {
	file, err := filepath.Abs(file)
	if err != nil {
		return err
	}
	vectors, err := readVectors(file)
	if err != nil {
		return err
	}
	flavour, err := flavourOf(file)
	if err != nil {
		return err
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	n := max(1, min(e.jobs, len(vectors)))
	trees := make([]string, n)
	for i := range n {
		if trees[i], err = e.goTree(i, flavour, cut); err != nil {
			return err
		}
	}
	dataPack := filepath.Join(e.ref, "data", "pack")
	if cut {
		dataPack = ""
	}
	return runShares(vectors, n, out, func(ctx context.Context, share, first int, part string) *exec.Cmd {
		return exec.CommandContext(ctx, exe, "go-worker", file, part, strconv.Itoa(share), strconv.Itoa(n), strconv.Itoa(first), trees[share], dataPack)
	})
}

// runGoWorker is the child of runGo: go-worker <vectors> <result file>
// <share> <shares> <first> <tree> <data pack dir, or "" for none>.
func runGoWorker(args []string) error {
	if len(args) != 7 {
		return errors.New("usage: go-worker <vectors> <result file> <share> <shares> <first> <tree> <datapack>")
	}
	limitMemory(goMemoryLimit)
	share, _ := strconv.Atoi(args[2])
	shares, _ := strconv.Atoi(args[3])
	first, _ := strconv.Atoi(args[4])
	tree := args[5]
	vectors, err := difftest.ReadVectors(args[0])
	if err != nil {
		return err
	}
	load := func() (map[string]*runescript.CompilerTypeInfo, error) {
		if args[6] == "" {
			return compiler.LoadSourceSymbols(tree)
		}
		return compiler.LoadCompilerSymbols(tree, args[6])
	}
	symbols, err := load()
	if err != nil {
		return err
	}
	f, err := os.OpenFile(args[1], os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()
	for k := first; k < len(vectors); k++ {
		if k%shares != share {
			continue
		}
		res, err := difftest.Compile(tree, symbols, vectors[k].Src)
		if err != nil {
			return fmt.Errorf("%s: %w", vectors[k].Label, err)
		}
		if _, err := f.WriteString(record(vectors[k].Label, res)); err != nil {
			return err
		}
	}
	return nil
}
