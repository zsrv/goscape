package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/zsrv/goscape/tools/compilerdiff/vectors"
)

// refTree is the reference checkout: the Engine-TS `engine` directory at this
// branch's pin (the environment variable refEnv), with the content checkout
// beside it.
type refTree struct {
	engine  string // …/engine
	content string // …/content
}

func openRefTree() (refTree, error) {
	dir := os.Getenv(refEnv)
	if dir == "" {
		return refTree{}, fmt.Errorf("%s is not set: it names the reference `engine` directory (see README.md)", refEnv)
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return refTree{}, err
	}
	r := refTree{engine: abs, content: filepath.Join(filepath.Dir(abs), "content")}
	for _, need := range []string{r.jar(), filepath.Join(r.engine, "data", "symbols", "commands.sym"), filepath.Join(r.content, "scripts", "engine.rs2")} {
		if _, err := os.Stat(need); err != nil {
			return refTree{}, fmt.Errorf("%s=%s: %w", refEnv, dir, err)
		}
	}
	return r, nil
}

func (r refTree) jar() string { return filepath.Join(r.engine, "RuneScriptCompiler.jar") }

// worker is one private work area: the directory the jar compiles in (jar/,
// with neptune.toml, src/, sym/, out/) and the content tree goscape-cli
// compiles (content/, with pack/ and scripts/; its output goes to goout/).
// The reference tree is read in place: everything but the case's own files
// is a link into it.
type worker struct {
	dir string
}

func (w worker) jarDir() string        { return filepath.Join(w.dir, "jar") }
func (w worker) jarSrc() string        { return filepath.Join(w.dir, "jar", "src") }
func (w worker) jarOut() string        { return filepath.Join(w.dir, "jar", "out") }
func (w worker) goScripts() string     { return filepath.Join(w.dir, "content", "scripts") }
func (w worker) goOut() string         { return filepath.Join(w.dir, "goout") }
func (w worker) contentTree() string   { return filepath.Join(w.dir, "content") }
func (w worker) scriptPack() string    { return filepath.Join(w.dir, "content", "pack", "script.pack") }
func (w worker) runescriptSym() string { return filepath.Join(w.dir, "jar", "sym", "runescript.sym") }

// constantSets: which constants the two compilers are given.
//
//	fixture  the fixture's scripts/literals.constant alone (what the committed
//	         fixture was made with)
//	ref      those and every *.constant of the reference content
const (
	constantsFixture = "fixture"
	constantsRef     = "ref"
)

// newWorker builds the work area dir for the given side(s).
func newWorker(dir string, ref refTree, constants, fixtureConstants string) (worker, error) {
	w := worker{dir: dir}
	if err := os.RemoveAll(dir); err != nil {
		return w, err
	}
	for _, d := range []string{w.jarSrc(), filepath.Join(w.jarDir(), "sym"), w.jarOut(), filepath.Join(w.contentTree(), "pack"), w.goScripts(), w.goOut()} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return w, err
		}
	}
	own, err := os.ReadFile(fixtureConstants)
	if err != nil {
		return w, err
	}

	// jar/: the symbols Engine-TS wrote for the jar, less the two that
	// depend on the sources (constant.sym, runescript.sym)
	syms, err := filepath.Glob(filepath.Join(ref.engine, "data", "symbols", "*.sym"))
	if err != nil {
		return w, err
	}
	for _, s := range syms {
		switch base := filepath.Base(s); base {
		case "constant.sym", "runescript.sym":
		default:
			if err := os.Symlink(s, filepath.Join(w.jarDir(), "sym", base)); err != nil {
				return w, err
			}
		}
	}
	constantSym := constantSymbols(nil, string(own))
	if constants == constantsRef {
		refSym, err := os.ReadFile(filepath.Join(ref.engine, "data", "symbols", "constant.sym"))
		if err != nil {
			return w, err
		}
		constantSym = constantSymbols(strings.Split(strings.TrimSuffix(string(refSym), "\n"), "\n"), string(own))
	}
	if err := os.WriteFile(filepath.Join(w.jarDir(), "sym", "constant.sym"), []byte(constantSym), 0o644); err != nil {
		return w, err
	}
	if err := os.Symlink(filepath.Join(ref.content, "scripts", "engine.rs2"), filepath.Join(w.jarSrc(), "engine.rs2")); err != nil {
		return w, err
	}
	toml := fmt.Sprintf("sources = [%q]\nsymbols = [%q]\ncheck_pointers = true\n[writer.binary]\noutput = %q\n",
		w.jarSrc()+"/", filepath.Join(w.jarDir(), "sym")+"/", w.jarOut())
	if err := os.WriteFile(filepath.Join(w.jarDir(), "neptune.toml"), []byte(toml), 0o644); err != nil {
		return w, err
	}

	// content/: the reference content's pack files (script.pack is the
	// case's own) and engine.rs2, and the constants
	packs, err := filepath.Glob(filepath.Join(ref.content, "pack", "*.pack"))
	if err != nil {
		return w, err
	}
	for _, p := range packs {
		if base := filepath.Base(p); base != "script.pack" {
			if err := os.Symlink(p, filepath.Join(w.contentTree(), "pack", base)); err != nil {
				return w, err
			}
		}
	}
	if err := os.Symlink(filepath.Join(ref.content, "scripts", "engine.rs2"), filepath.Join(w.goScripts(), "engine.rs2")); err != nil {
		return w, err
	}
	if constants == constantsRef {
		var files []string
		err := filepath.WalkDir(filepath.Join(ref.content, "scripts"), func(p string, d os.DirEntry, err error) error {
			if err == nil && !d.IsDir() && strings.HasSuffix(p, ".constant") {
				files = append(files, p)
			}
			return err
		})
		if err != nil {
			return w, err
		}
		for i, f := range files {
			if err := os.Symlink(f, filepath.Join(w.goScripts(), fmt.Sprintf("ref%03d.constant", i))); err != nil {
				return w, err
			}
		}
		// the fixture's constants the reference content also defines stay
		// the content's, as in constant.sym above
		var keep []string
		have := map[string]bool{}
		for line := range strings.SplitSeq(constantSym, "\n") {
			name, _, _ := strings.Cut(line, "\t")
			have[name] = true
		}
		refNames := map[string]bool{}
		refSym, _ := os.ReadFile(filepath.Join(ref.engine, "data", "symbols", "constant.sym"))
		for line := range strings.SplitSeq(string(refSym), "\n") {
			name, _, _ := strings.Cut(line, "\t")
			refNames[name] = true
		}
		for line := range strings.SplitSeq(string(own), "\n") {
			name := strings.TrimPrefix(strings.TrimSpace(strings.Split(line, "=")[0]), "^")
			if !refNames[name] {
				keep = append(keep, line)
			}
		}
		own = []byte(strings.Join(keep, "\n"))
	}
	if err := os.WriteFile(filepath.Join(w.goScripts(), "t.constant"), own, 0o644); err != nil {
		return w, err
	}
	return w, nil
}

// constantSymbols writes constant.sym the way Engine-TS writes it from the
// *.constant files (tools/pack/CompilerSymbols.ts:22-48): `name<TAB>value`,
// the name without its `^`, the value without one pair of surrounding
// quotes; the text after a second `=` is lost. base are lines already in
// that form; a name of base keeps its line.
func constantSymbols(base []string, constantFile string) string {
	var names []string
	values := map[string]string{}
	for _, line := range base {
		name, value, ok := strings.Cut(line, "\t")
		if !ok {
			continue
		}
		if _, dup := values[name]; !dup {
			names = append(names, name)
		}
		values[name] = value
	}
	for line := range strings.SplitSeq(constantFile, "\n") {
		if line == "" || strings.HasPrefix(line, "//") {
			continue
		}
		parts := strings.Split(line, "=")
		if len(parts) < 2 {
			continue
		}
		name := strings.TrimPrefix(strings.TrimSpace(parts[0]), "^")
		value := strings.TrimSpace(parts[1])
		if len(value) >= 2 && strings.HasPrefix(value, `"`) && strings.HasSuffix(value, `"`) {
			value = value[1 : len(value)-1]
		}
		if _, dup := values[name]; dup {
			continue
		}
		names = append(names, name)
		values[name] = value
	}
	var b strings.Builder
	for _, n := range names {
		b.WriteString(n + "\t" + values[n] + "\n")
	}
	return b.String()
}

// jsTrimSet is the white space String.prototype.trim removes.
const jsTrimSet = "\t\n\v\f\r \u00a0\u1680\u2000\u2001\u2002\u2003\u2004\u2005\u2006\u2007\u2008\u2009\u200a\u2028\u2029\u202f\u205f\u3000\ufeff"

// tsLoadFileFull is Engine-TS loadFileFull (tools/pack/Parse.ts:26-97): the
// lines of a file, trimmed, without comments and without the lines that are
// empty then. It fails on a `/*` left open, as the reference does.
func tsLoadFileFull(name, src string) ([]string, error) {
	text := strings.Split(strings.ReplaceAll(src, "\r", ""), "\n")
	var lines []string
	multiCommentStart, multiLineComments := 0, 0
	for i, line := range text {
		line = strings.Trim(line, jsTrimSet)
		if multiLineComments > 0 {
			for start := strings.Index(line, "/*"); start != -1; start = strings.Index(line, "/*") {
				line = strings.TrimLeft(line[start+2:], jsTrimSet)
				multiLineComments++
			}
			for end := strings.Index(line, "*/"); end != -1 && multiLineComments > 0; end = strings.Index(line, "*/") {
				line = strings.TrimLeft(line[end+2:], jsTrimSet)
				multiLineComments--
			}
			if multiLineComments > 0 {
				continue
			}
		}
		if line == "" {
			continue
		}
		if comment := strings.Index(line, "//"); comment != -1 {
			line = strings.TrimRight(line[:comment], jsTrimSet)
			if line == "" {
				continue
			}
		}
		commentStart, commentEnd := strings.Index(line, "/*"), strings.Index(line, "*/")
		if commentStart != -1 {
			if commentEnd != -1 {
				// also when the `*/` is before the `/*`: the reference does not look
				line = line[:commentStart] + line[commentEnd+2:]
			} else {
				line = line[:commentStart]
				multiLineComments++
				if multiCommentStart == 0 {
					multiCommentStart = i + 1
				}
			}
			if line == "" {
				continue
			}
		}
		lines = append(lines, line)
	}
	if multiLineComments > 0 {
		return nil, fmt.Errorf("%s has an unclosed multi-line comment! Line: %d", name, multiCommentStart)
	}
	return lines, nil
}

// errPackFail marks a source whose script index Engine-TS cannot write.
var errPackFail = errors.New("script index")

// tsScriptIndex is what Engine-TS makes of the sources before it runs the
// jar, starting from no script.pack: regenScriptPack numbers every header
// line it finds (crawlConfigNames: a comment-stripped line that starts with
// `[`, up to its first `]`, once each, in order; tools/pack/PackFile.ts:178-189,
// 250-289) and saves script.pack; generateCompilerSymbols reads that file
// back with loadPack and writes runescript.sym (tools/pack/CompilerSymbols.ts:
// 251-261, NameMap.ts:19-34). It returns the two files.
func tsScriptIndex(files []vectors.File) (scriptPack, runescriptSym string, err error) {
	var names []string
	for _, f := range files {
		lines, err := tsLoadFileFull(f.Name, f.Src)
		if err != nil {
			return "", "", fmt.Errorf("%w: %w", errPackFail, err)
		}
		for _, line := range lines {
			if !strings.HasPrefix(line, "[") {
				continue
			}
			name := line[:strings.Index(line, "]")+1]
			if !slices.Contains(names, name) {
				names = append(names, name)
			}
		}
	}
	var pack strings.Builder
	for id, name := range names {
		fmt.Fprintf(&pack, "%d=%s\n", id, name)
	}
	if len(names) == 0 {
		pack.WriteString("\n")
	}
	// loadPack: split('\n').filter(x => x), `[id, name] = x.split('=')`,
	// acc[id] = name; then every index with a truthy name
	byID := map[int]string{}
	maxID := -1
	for line := range strings.SplitSeq(strings.ReplaceAll(pack.String(), "\r", ""), "\n") {
		if line == "" {
			continue
		}
		parts := strings.Split(line, "=")
		id, convErr := strconv.Atoi(parts[0])
		if convErr != nil || len(parts) < 2 {
			continue
		}
		byID[id] = parts[1]
		maxID = max(maxID, id)
	}
	var sym strings.Builder
	for id := 0; id <= maxID; id++ {
		if byID[id] != "" {
			fmt.Fprintf(&sym, "%d\t%s\n", id, byID[id])
		}
	}
	return pack.String(), sym.String(), nil
}

// place writes the case's files below dir (after removing the ones a
// previous case left) and returns them.
func place(dir string, keep func(name string) bool, files []vectors.File) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, e := range entries {
		if !keep(e.Name()) {
			if err := os.RemoveAll(filepath.Join(dir, e.Name())); err != nil {
				return err
			}
		}
	}
	for _, f := range files {
		p := filepath.Join(dir, filepath.FromSlash(f.Name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(p, []byte(f.Src), 0o644); err != nil {
			return err
		}
	}
	return nil
}

// emptyDir removes what is in dir.
func emptyDir(dir string) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return os.MkdirAll(dir, 0o755)
		}
		return err
	}
	for _, e := range entries {
		if err := os.RemoveAll(filepath.Join(dir, e.Name())); err != nil {
			return err
		}
	}
	return nil
}
