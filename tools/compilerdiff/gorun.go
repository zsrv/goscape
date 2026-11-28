package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/zsrv/goscape/pkg/pack/compiler"
	"github.com/zsrv/goscape/pkg/pack/compiler/runescript"
	"github.com/zsrv/goscape/pkg/pack/compiler/vectors"
)

// goscape's compiler runs in copies of this program, one source at a time in
// each, so that a source it hangs on, panics on or eats the memory with
// costs one copy and is named:
const (
	// goTimeout is how long one compile may take.
	goTimeout = time.Minute
	// goMemory caps a copy's address space (bytes).
	goMemory = 6 << 30
)

// symbolsFor loads goscape's compiler symbols for the content tree at dir:
// with the reference's packed configs, or — cut — from the tree alone.
func (e *env) symbolsFor(dir string, cut bool) (map[string]*runescript.CompilerTypeInfo, error) {
	if cut {
		return compiler.LoadSourceSymbols(dir)
	}
	return compiler.LoadCompilerSymbols(dir, filepath.Join(e.ref, "data", "pack"))
}

// goShard is the body of a copy: compile the vectors of the file `in` whose
// index is ≥ from and ≡ shard (mod shards) with the symbols of the content
// tree at tree, answering one JSON line each on stdout.
func (e *env) goShard(in, tree string, cut bool, shard, shards, from int) error {
	if err := syscall.Setrlimit(syscall.RLIMIT_AS, &syscall.Rlimit{Cur: goMemory, Max: goMemory}); err != nil {
		return err
	}
	vs, err := vectors.Read(in)
	if err != nil {
		return err
	}
	symbols, err := e.symbolsFor(tree, cut)
	if err != nil {
		return err
	}
	dir, err := os.MkdirTemp(e.work, "go-shard-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	if err := os.MkdirAll(filepath.Join(dir, "scripts"), 0o755); err != nil {
		return err
	}
	engine, err := os.ReadFile(filepath.Join(tree, "scripts", "engine.rs2"))
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, "scripts", "engine.rs2"), engine, 0o644); err != nil {
		return err
	}
	w := bufio.NewWriter(os.Stdout)
	enc := json.NewEncoder(w)
	for i := from; i < len(vs); i++ {
		if i%shards != shard {
			continue
		}
		watchdog := time.AfterFunc(goTimeout, func() {
			os.RemoveAll(dir)
			os.Exit(3)
		})
		verdict, out, err := vectors.Compile(dir, symbols, vs[i].Src)
		watchdog.Stop()
		if err != nil {
			verdict, out = "error", []string{err.Error()}
		}
		if err := enc.Encode(refResponse{Label: strconv.Itoa(i), Verdict: verdict, Out: out}); err != nil {
			return err
		}
		if err := w.Flush(); err != nil {
			return err
		}
	}
	return nil
}

// runGo runs goscape's compiler over vs and returns them with goscape's
// verdict and output filled in: accept, reject, throw; panic for a Go
// runtime error inside the compiler; hang for a compile over goTimeout; crash
// for a copy that died (out of memory, stack overflow).
func (e *env) runGo(vs []vectors.Vector, cut bool) ([]vectors.Vector, error) {
	out := make([]vectors.Vector, len(vs))
	copy(out, vs)
	for i := range out {
		out[i].Verdict, out[i].Out = "", nil
	}
	in := filepath.Join(e.work, "go-sources.txt")
	if err := os.WriteFile(in, vectors.Format(out), 0o644); err != nil {
		return nil, err
	}
	tree := filepath.Join(e.work, "go-tree")
	if cut {
		tree = filepath.Join(e.root, fixtureDir)
	} else if err := e.contentTree(tree); err != nil {
		return nil, err
	}
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	shards := min(e.workers, max(1, len(out)))
	errs := make([]error, shards)
	var wg sync.WaitGroup
	for s := range shards {
		wg.Go(func() {
			from := 0
			for from < len(out) {
				cmd := exec.Command(exe, "-work", e.work, "go-shard", in, tree, strconv.FormatBool(cut), strconv.Itoa(s), strconv.Itoa(shards), strconv.Itoa(from))
				cmd.Env = append(os.Environ(), refEnv+"="+e.ref)
				var stderr strings.Builder
				cmd.Stderr = &stderr
				stdout, err := cmd.StdoutPipe()
				if err != nil {
					errs[s] = err
					return
				}
				if err := cmd.Start(); err != nil {
					errs[s] = err
					return
				}
				sc := bufio.NewScanner(stdout)
				sc.Buffer(make([]byte, 1<<20), 1<<28)
				last := -1
				for sc.Scan() {
					var res refResponse
					if json.Unmarshal(sc.Bytes(), &res) != nil {
						continue
					}
					i, err := strconv.Atoi(res.Label)
					if err != nil || i >= len(out) {
						continue
					}
					out[i].Verdict, out[i].Out = res.Verdict, res.Out
					last = i
				}
				werr := cmd.Wait()
				if werr == nil {
					return
				}
				// the copy died on the source after the last one it answered
				culprit := s
				if last >= 0 {
					culprit = last + shards
				} else {
					for culprit < from {
						culprit += shards
					}
				}
				if culprit >= len(out) {
					errs[s] = fmt.Errorf("goscape copy %d: %v: %s", s, werr, stderr.String())
					return
				}
				verdict := "crash"
				if exit, ok := werr.(*exec.ExitError); ok && exit.ExitCode() == 3 {
					verdict = "hang"
				}
				tail := strings.TrimSpace(stderr.String())
				if i := strings.Index(tail, "\n\n"); i > 0 {
					tail = tail[:i]
				}
				if len(tail) > 400 {
					tail = tail[:400]
				}
				out[culprit].Verdict, out[culprit].Out = verdict, []string{strings.ReplaceAll(tail, "\n", " | ")}
				from = culprit + 1
			}
		})
	}
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			return nil, err
		}
	}
	return out, nil
}
