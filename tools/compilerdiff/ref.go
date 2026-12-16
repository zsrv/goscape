package main

import (
	"bufio"
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/zsrv/goscape/pkg/pack/compiler/vectors"
)

//go:embed ref/driver.ts
var driverSource []byte

// refTimeout is how long one source may take the reference compiler before
// its process is given up on (verdict hang).
const refTimeout = 3 * time.Minute

// linkTree makes dst a copy of the files in src as symbolic links, leaving
// out the names skip returns true for.
func linkTree(src, dst string, skip func(name string) bool) error {
	entries, err := os.ReadDir(src)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dst, 0o755); err != nil {
		return err
	}
	for _, e := range entries {
		if skip != nil && skip(e.Name()) {
			continue
		}
		if err := os.Symlink(filepath.Join(src, e.Name()), filepath.Join(dst, e.Name())); err != nil {
			return err
		}
	}
	return nil
}

// contentTree builds, at dir, the content tree every compile of a vector
// sees: pack/ (links to the reference content's name tables, script.pack
// left out — it is written per source), scripts/engine.rs2 (a link) and the
// constants (the fixture's literals.constant and every .constant file of the
// reference content, as links below scripts/content/).
func (e *env) contentTree(dir string) error {
	if err := os.RemoveAll(dir); err != nil {
		return err
	}
	content := filepath.Join(e.ref, "..", "content")
	if err := linkTree(filepath.Join(content, "pack"), filepath.Join(dir, "pack"), func(name string) bool {
		return !strings.HasSuffix(name, ".pack") || name == "script.pack"
	}); err != nil {
		return err
	}
	scripts := filepath.Join(dir, "scripts")
	if err := os.MkdirAll(filepath.Join(scripts, "content"), 0o755); err != nil {
		return err
	}
	if err := os.Symlink(filepath.Join(content, "scripts", "engine.rs2"), filepath.Join(scripts, "engine.rs2")); err != nil {
		return err
	}
	constants, err := os.ReadFile(filepath.Join(e.root, fixtureDir, "scripts", "literals.constant"))
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(scripts, "literals.constant"), constants, 0o644); err != nil {
		return err
	}
	for i, f := range e.contentConstants() {
		if err := os.Symlink(f, filepath.Join(scripts, "content", fmt.Sprintf("%04d-%s", i, filepath.Base(f)))); err != nil {
			return err
		}
	}
	return nil
}

// refWorker builds the private tree worker i runs the reference in and
// returns its engine directory: links into the reference checkout for the
// code, the packed client and server caches (script.dat / script.idx left
// out: the compiler writes them), the content tree beside it, and the
// driver.
func (e *env) refWorker(i int) (string, error) {
	w := filepath.Join(e.work, "ref", fmt.Sprintf("w%d", i))
	if err := os.RemoveAll(w); err != nil {
		return "", err
	}
	engine := filepath.Join(w, "engine")
	if err := os.MkdirAll(filepath.Join(engine, "data", "pack"), 0o755); err != nil {
		return "", err
	}
	for _, f := range []string{"node_modules", "package.json", "src", "tools", "tsconfig.json"} {
		if err := os.Symlink(filepath.Join(e.ref, f), filepath.Join(engine, f)); err != nil {
			return "", err
		}
	}
	if err := os.Symlink(filepath.Join(e.ref, "data", "pack", "client"), filepath.Join(engine, "data", "pack", "client")); err != nil {
		return "", err
	}
	if err := linkTree(filepath.Join(e.ref, "data", "pack", "server"), filepath.Join(engine, "data", "pack", "server"), func(name string) bool {
		return name == "script.dat" || name == "script.idx"
	}); err != nil {
		return "", err
	}
	if err := e.contentTree(filepath.Join(w, "content")); err != nil {
		return "", err
	}
	if err := os.WriteFile(filepath.Join(engine, "driver.ts"), driverSource, 0o644); err != nil {
		return "", err
	}
	return engine, nil
}

type refRequest struct {
	Label string    `json:"label"`
	Src   string    `json:"src"`
	Pack  []string  `json:"pack"`
	Files []refFile `json:"files,omitzero"`
}

// refFile is a file of a vector's tree other than its source: the path
// below the scripts directory and the text, base64.
type refFile struct {
	Name string `json:"name"`
	Text string `json:"text"`
}

type refResponse struct {
	Label   string   `json:"label"`
	Verdict string   `json:"verdict"`
	Out     []string `json:"out"`
}

// runDriver runs the reference over chunk in one process started in engine
// and fills in the verdict and output of each vector it got an answer for.
// It returns how many were answered and, when that is not all of them, why
// the process stopped ("hang", or "crash: …").
func runDriver(engine string, chunk []vectors.Vector) (done int, stopped string, err error) {
	var reqs strings.Builder
	enc := json.NewEncoder(&reqs)
	for _, v := range chunk {
		source, files, err := vectors.Files(v.Src)
		if err != nil {
			return 0, "", fmt.Errorf("%s: %w", v.Label, err)
		}
		req := refRequest{Label: v.Label, Src: base64.StdEncoding.EncodeToString([]byte(source)), Pack: vectors.ScriptPack(v.Src)}
		for _, f := range files {
			req.Files = append(req.Files, refFile{Name: f.Name, Text: base64.StdEncoding.EncodeToString([]byte(f.Text))})
		}
		if err := enc.Encode(req); err != nil {
			return 0, "", err
		}
	}
	reqFile := filepath.Join(engine, "requests.jsonl")
	if err := os.WriteFile(reqFile, []byte(reqs.String()), 0o644); err != nil {
		return 0, "", err
	}
	cmd := exec.Command(refRuntime[0], append(refRuntime[1:], "driver.ts", reqFile)...)
	cmd.Dir = engine
	cmd.Env = append(os.Environ(), "BUILD_SRC_DIR=../content")
	var stderr strings.Builder
	cmd.Stderr = &stderr
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return 0, "", err
	}
	if err := cmd.Start(); err != nil {
		return 0, "", err
	}
	lines := make(chan string)
	go func() {
		defer close(lines)
		sc := bufio.NewScanner(stdout)
		sc.Buffer(make([]byte, 1<<20), 1<<28)
		for sc.Scan() {
			lines <- sc.Text()
		}
	}()
	timer := time.NewTimer(refTimeout)
	defer timer.Stop()
	for done < len(chunk) {
		select {
		case line, ok := <-lines:
			if !ok {
				werr := cmd.Wait()
				tail := strings.TrimSpace(stderr.String())
				if len(tail) > 300 {
					tail = tail[len(tail)-300:]
				}
				return done, fmt.Sprintf("crash: %v: %s", werr, strings.ReplaceAll(tail, "\n", " | ")), nil
			}
			var res refResponse
			if json.Unmarshal([]byte(line), &res) != nil || res.Label != chunk[done].Label {
				continue // not an answer: something the runtime itself printed
			}
			chunk[done].Verdict, chunk[done].Out = res.Verdict, res.Out
			done++
			timer.Reset(refTimeout)
		case <-timer.C:
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
			return done, "hang", nil
		}
	}
	_ = cmd.Wait()
	return done, "", nil
}

// runRef runs the reference compiler over vs, `batch` sources to a process
// (1: a process of its own for every source), and returns them with the
// reference's verdict and output filled in. A source the reference does not
// come back from gets the verdict hang or crash and the rest of its batch a
// new process.
func (e *env) runRef(vs []vectors.Vector, batch int) ([]vectors.Vector, error) {
	out := make([]vectors.Vector, len(vs))
	copy(out, vs)
	workers := min(e.workers, max(1, (len(out)+batch-1)/batch))
	var next atomic.Int64
	var done atomic.Int64
	errs := make([]error, workers)
	var wg sync.WaitGroup
	for w := range workers {
		wg.Go(func() {
			engine, err := e.refWorker(w)
			if err != nil {
				errs[w] = err
				return
			}
			for {
				start := int(next.Add(int64(batch))) - batch
				if start >= len(out) {
					return
				}
				chunk := out[start:min(start+batch, len(out))]
				for len(chunk) > 0 {
					n, stopped, err := runDriver(engine, chunk)
					if err != nil {
						errs[w] = err
						return
					}
					if n < len(chunk) {
						verdict, _, _ := strings.Cut(stopped, ":")
						chunk[n].Verdict, chunk[n].Out = verdict, []string{stopped}
						n++
					}
					chunk = chunk[n:]
					if d := done.Add(int64(n)); e.progress && d/1000 != (d-int64(n))/1000 {
						fmt.Fprintf(os.Stderr, "  reference: %d of %d\n", d, len(out))
					}
				}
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
