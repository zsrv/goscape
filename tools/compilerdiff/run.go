package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/zsrv/goscape/tools/compilerdiff/vectors"
)

// The limits a compile runs under. goscape-cli gets the address-space cap as
// well: a source that makes it loop or grow without bound must end the case,
// not the batch.
const (
	jarTimeout   = 120 * time.Second
	goTimeout    = 60 * time.Second
	goAddressCap = 6_000_000 // ulimit -v, in KiB
)

// The two ways the jar is run.
//
//	driver  one JVM per worker, the jar's main() called once per source
//	        (java/Driver.java) — fast, and not quite a fresh process
//	fresh   `java -jar RuneScriptCompiler.jar` once per source, as Engine-TS
//	        runs it — the reference itself
const (
	jvmDriver = "driver"
	jvmFresh  = "fresh"
)

// runConfig is what `run` was asked for.
type runConfig struct {
	ref       refTree
	work      string
	workers   int
	jvm       string
	cli       string // goscape-cli binary
	constants string
	fixture   string // fixture directory (for scripts/literals.constant)
}

// sumHex is the SHA-256 of b in hex.
func sumHex(b []byte) string { return fmt.Sprintf("%x", sha256.Sum256(b)) }

// readScripts fills in what a compiler wrote to dir. The jar records each
// script's source file by its absolute path, goscape by its path below the
// scripts directory (a deliberate difference: a pack must not depend on where
// the tree was checked out); with strip, the leading directory is cut from
// the jar's names before the bytes are summed, so that the two script.dat /
// script.idx can be held to the same bytes otherwise.
func readScripts(res *vectors.Result, dir, strip string) {
	dat, derr := os.ReadFile(filepath.Join(dir, "script.dat"))
	idx, ierr := os.ReadFile(filepath.Join(dir, "script.idx"))
	if derr != nil || ierr != nil {
		res.Scripts = []string{"NO-OUTPUT"}
		return
	}
	res.Scripts = vectors.DumpScripts(dat, idx)
	if strip != "" {
		dat, idx = stripSourceDir(dat, idx, strip)
	}
	res.Dat, res.Idx = sumHex(dat), sumHex(idx)
}

// stripSourceDir rewrites script.dat / script.idx with prefix cut from every
// script's source name (the second NUL-terminated string of an entry). Files
// it cannot follow are returned as they are.
func stripSourceDir(dat, idx []byte, prefix string) ([]byte, []byte) {
	if len(dat) < 8 || len(idx) < 4 {
		return dat, idx
	}
	entries := int(binary.BigEndian.Uint32(dat))
	if len(idx) < 4+4*entries {
		return dat, idx
	}
	outDat := slices.Clone(dat[:8])
	outIdx := slices.Clone(idx[:4])
	pos := 8
	for id := range entries {
		size := int(binary.BigEndian.Uint32(idx[4+4*id:]))
		if pos+size > len(dat) {
			return dat, idx
		}
		entry := dat[pos : pos+size]
		pos += size
		if name := bytes.IndexByte(entry, 0); size > 0 && name >= 0 && bytes.HasPrefix(entry[name+1:], []byte(prefix)) {
			entry = append(slices.Clone(entry[:name+1]), entry[name+1+len(prefix):]...)
		}
		outDat = append(outDat, entry...)
		outIdx = binary.BigEndian.AppendUint32(outIdx, uint32(len(entry)))
	}
	return append(outDat, dat[pos:]...), append(outIdx, idx[4+4*entries:]...)
}

func clip(s string, n int) string {
	if len(s) > n {
		return s[:n] + "…"
	}
	return s
}

// jarSide runs the reference compiler over sources in one work area.
type jarSide struct {
	cfg     runConfig
	w       worker
	classes string // compiled java/Driver.java

	cmd   *exec.Cmd
	stdin io.WriteCloser
	out   *bufio.Reader
}

func (j *jarSide) close() {
	if j.cmd != nil {
		j.stdin.Close()
		_ = j.cmd.Process.Kill()
		_ = j.cmd.Wait()
		j.cmd = nil
	}
}

func (j *jarSide) start() error {
	cmd := exec.Command("java", "-cp", j.classes, "Driver", j.cfg.ref.jar())
	cmd.Dir = j.w.jarDir()
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	// the JVM's own warnings (not the compiler's output, which the driver
	// captures) are of no interest
	cmd.Stderr = io.Discard
	if err := cmd.Start(); err != nil {
		return err
	}
	j.cmd, j.stdin, j.out = cmd, stdin, bufio.NewReader(stdout)
	return nil
}

// compileDriver asks the driver for one compile: the status and what was
// printed.
func (j *jarSide) compileDriver() (status string, printed []byte, err error) {
	if j.cmd == nil {
		if err := j.start(); err != nil {
			return "", nil, err
		}
	}
	type reply struct {
		status  string
		printed []byte
		err     error
	}
	ch := make(chan reply, 1)
	go func() {
		if _, err := io.WriteString(j.stdin, "\n"); err != nil {
			ch <- reply{err: err}
			return
		}
		head, err := j.out.ReadString('\n')
		if err != nil {
			ch <- reply{err: fmt.Errorf("driver ended: %w", err)}
			return
		}
		st, size, _ := strings.Cut(strings.TrimSpace(head), " ")
		n, err := strconv.Atoi(size)
		if err != nil {
			ch <- reply{err: fmt.Errorf("driver said %q", head)}
			return
		}
		body := make([]byte, n)
		if _, err := io.ReadFull(j.out, body); err != nil {
			ch <- reply{err: err}
			return
		}
		ch <- reply{status: st, printed: body}
	}()
	select {
	case r := <-ch:
		if r.err != nil {
			j.close()
		}
		return r.status, r.printed, r.err
	case <-time.After(jarTimeout):
		j.close()
		return vectors.Hang, nil, nil
	}
}

// compileFresh runs `java -jar` once.
func (j *jarSide) compileFresh() (status string, printed []byte) {
	ctx, cancel := context.WithTimeout(context.Background(), jarTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "java", "-jar", j.cfg.ref.jar())
	cmd.Dir = j.w.jarDir()
	out, err := cmd.CombinedOutput()
	// the JVM's warnings about the jar's use of sun.misc.Unsafe
	var kept [][]byte
	for line := range bytes.SplitSeq(out, []byte("\n")) {
		if !bytes.HasPrefix(line, []byte("WARNING: ")) {
			kept = append(kept, line)
		}
	}
	out = bytes.Join(kept, []byte("\n"))
	switch {
	case ctx.Err() != nil:
		return vectors.Hang, out
	case err == nil:
		return "0", out
	case bytes.Contains(out, []byte("Exception in thread ")):
		return "throw", out
	}
	if exit, ok := errors.AsType[*exec.ExitError](err); ok {
		return strconv.Itoa(exit.ExitCode()), out
	}
	return "crash", out
}

func (j *jarSide) run(src vectors.Source) (vectors.Result, error) {
	res := vectors.Result{Label: src.Label}
	files := src.SourceFiles()
	if err := place(j.w.jarSrc(), func(name string) bool { return name == "engine.rs2" }, files); err != nil {
		return res, err
	}
	_, sym, err := tsScriptIndex(files)
	if errors.Is(err, errPackFail) {
		res.Verdict = vectors.PackFail
		res.Thrown = strings.TrimPrefix(err.Error(), errPackFail.Error()+": ")
		return res, nil
	}
	if err := os.WriteFile(j.w.runescriptSym(), []byte(sym), 0o644); err != nil {
		return res, err
	}
	if err := emptyDir(j.w.jarOut()); err != nil {
		return res, err
	}

	var status string
	var printed []byte
	if j.cfg.jvm == jvmFresh {
		status, printed = j.compileFresh()
	} else if status, printed, err = j.compileDriver(); err != nil {
		return res, err
	}
	text := string(printed)
	res.Diags = vectors.ParseDiags(text, j.w.jarSrc())
	res.Raw = clip(strings.ReplaceAll(text, j.w.jarSrc()+"/", ""), 1500)
	switch status {
	case "0":
		res.Verdict = vectors.Accept
		readScripts(&res, j.w.jarOut(), j.w.jarSrc()+"/")
	case "1":
		res.Verdict = vectors.Reject
	case "throw":
		res.Verdict = vectors.Throw
		_, after, _ := strings.Cut(text, `Exception in thread "main" `)
		thrown, _, _ := strings.Cut(after, "\n\tat ")
		res.Thrown = vectors.NormalizeHash(strings.TrimRight(thrown, "\n"))
	case vectors.Hang:
		res.Verdict = vectors.Hang
	default:
		res.Verdict = "crash(" + status + ")"
	}
	return res, nil
}

// goSide runs goscape-cli compile over sources in one work area.
type goSide struct {
	cfg runConfig
	w   worker
}

// logLine is one line of goscape-cli's JSON log.
type logLine struct {
	Level string `json:"level"`
	Msg   string `json:"msg"`
	Err   string `json:"err"`
}

func (g *goSide) run(src vectors.Source) (vectors.Result, error) {
	res := vectors.Result{Label: src.Label}
	keep := func(name string) bool { return name == "engine.rs2" || strings.HasSuffix(name, ".constant") }
	if err := place(g.w.goScripts(), keep, src.SourceFiles()); err != nil {
		return res, err
	}
	if err := os.Remove(g.w.scriptPack()); err != nil && !os.IsNotExist(err) {
		return res, err
	}
	if err := emptyDir(g.w.goOut()); err != nil {
		return res, err
	}

	ctx, cancel := context.WithTimeout(context.Background(), goTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "sh", "-c", fmt.Sprintf(`ulimit -v %d; exec "$@"`, goAddressCap), "sh",
		g.cfg.cli, "compile", "--log.format", "json", "--log.level", "error",
		"--src-dir", g.w.contentTree(), "--out-dir", g.w.goOut(),
		"--datapack-dir", filepath.Join(g.cfg.ref.engine, "data", "pack"))
	cmd.WaitDelay = time.Second
	out, err := cmd.CombinedOutput()
	text := string(out)
	res.Diags = vectors.ParseDiags(text, g.w.goScripts())
	res.Raw = clip(strings.ReplaceAll(text, g.w.goScripts()+"/", ""), 1500)

	var last logLine
	for line := range strings.SplitSeq(text, "\n") {
		var l logLine
		if strings.HasPrefix(line, "{") && json.Unmarshal([]byte(line), &l) == nil && l.Level == "ERROR" {
			last = l
		}
	}
	exit, isExit := errors.AsType[*exec.ExitError](err)
	switch {
	case ctx.Err() != nil:
		res.Verdict = vectors.Hang
	case err == nil:
		res.Verdict = vectors.Accept
		readScripts(&res, filepath.Join(g.w.goOut(), "server"), "")
	case !isExit:
		return res, err
	case strings.Contains(text, "\ngoroutine ") || strings.HasPrefix(text, "panic:") || strings.Contains(text, "fatal error:"):
		res.Verdict = fmt.Sprintf("crash(%d)", exit.ExitCode())
		res.Thrown = "goroutine " + clip(text, 300)
	case exit.ExitCode() == 1 && last.Msg == "compile failed":
		if vectors.HasError(res.Diags) {
			res.Verdict = vectors.Reject
		} else {
			res.Verdict = vectors.Throw
			res.Thrown = vectors.NormalizeHash(goThrown(last.Err))
		}
	case exit.ExitCode() == 1 && last.Msg == "script index update failed":
		res.Verdict = vectors.PackFail
		res.Thrown = strings.ReplaceAll(last.Err, g.w.goScripts()+"/", "")
	default:
		res.Verdict = fmt.Sprintf("crash(%d)", exit.ExitCode())
		res.Thrown = last.Msg + ": " + last.Err
	}
	return res, nil
}

// writeContext matches what goscape puts before the text of an exception the
// jar's writer throws: the script being written and its file.
var writeContext = regexp.MustCompile(`^write: \[[^\n]*?\] \([^()\n]*\.rs2\): `)

// goThrown takes the exception's text out of a goscape compile error: a
// panic of the compile pipeline is reported as `compiler: <text>`, a failure
// of the writer as `write: <script> (<file>): <text>`.
func goThrown(err string) string {
	err = strings.TrimPrefix(err, "compiler: ")
	err = writeContext.ReplaceAllString(err, "")
	// rev-245.2 words the switch key failure as a sentence that ends in the
	// jar's exception: "switch case key `true` cannot be written: … fails
	// here with java.lang.IllegalStateException: true"
	if _, carried, ok := strings.Cut(err, " fails here with "); ok && strings.HasPrefix(err, "switch case key ") {
		return carried
	}
	return err
}

// buildDriver compiles java/Driver.java into the work directory.
func buildDriver(work string) (string, error) {
	src, err := toolFile(work, "java", "Driver.java")
	if err != nil {
		return "", err
	}
	classes := filepath.Join(work, "driver-classes")
	if err := os.MkdirAll(classes, 0o755); err != nil {
		return "", err
	}
	if out, err := exec.Command("javac", "-d", classes, src).CombinedOutput(); err != nil {
		return "", fmt.Errorf("javac %s: %w\n%s", src, err, out)
	}
	return classes, nil
}

// runAll runs the wanted side over the sources on cfg.workers work areas
// and returns the results in the sources' order.
func runAll(cfg runConfig, side string, sources []vectors.Source, progress io.Writer) ([]vectors.Result, error) {
	classes := ""
	if side == "jar" && cfg.jvm == jvmDriver {
		var err error
		if classes, err = buildDriver(cfg.work); err != nil {
			return nil, err
		}
	}
	results := make([]vectors.Result, len(sources))
	next := make(chan int)
	var (
		wg       sync.WaitGroup
		mu       sync.Mutex
		firstErr error
		done     int
	)
	for i := range min(cfg.workers, max(len(sources), 1)) {
		wg.Go(func() {
			w, err := newWorker(filepath.Join(cfg.work, fmt.Sprintf("w%d-%s", i, side)), cfg.ref, cfg.constants, filepath.Join(cfg.fixture, "scripts", "literals.constant"))
			var js *jarSide
			var gs *goSide
			if side == "jar" {
				js = &jarSide{cfg: cfg, w: w, classes: classes}
				defer js.close()
			} else {
				gs = &goSide{cfg: cfg, w: w}
			}
			for k := range next {
				if err == nil {
					if js != nil {
						results[k], err = js.run(sources[k])
					} else {
						results[k], err = gs.run(sources[k])
					}
				}
				mu.Lock()
				if err != nil && firstErr == nil {
					firstErr = fmt.Errorf("%s: %w", sources[k].Label, err)
				}
				done++
				if progress != nil && done%1000 == 0 {
					fmt.Fprintf(progress, "  %s: %d of %d\n", side, done, len(sources))
				}
				mu.Unlock()
			}
			_ = os.RemoveAll(w.dir)
		})
	}
	for k := range sources {
		next <- k
	}
	close(next)
	wg.Wait()
	return results, firstErr
}
