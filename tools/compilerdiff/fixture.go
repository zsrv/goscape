package main

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"io/fs"
	"iter"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/zsrv/goscape/pkg/pack/compiler"
	"github.com/zsrv/goscape/pkg/pack/compiler/vectors"
)

func mapKeys[K comparable, V any](m map[K]V) iter.Seq[K] { return maps.Keys(m) }

// contentConstants lists the .constant files of the reference content, in
// path order.
func (e *env) contentConstants() []string {
	var files []string
	_ = filepath.WalkDir(filepath.Join(e.ref, "..", "content", "scripts"), func(path string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() && strings.HasSuffix(path, ".constant") {
			files = append(files, path)
		}
		return nil
	})
	slices.Sort(files)
	return files
}

var (
	nameToken   = regexp.MustCompile(`[A-Za-z0-9_:+.]+`)
	commandLine = regexp.MustCompile(`^\[command,\.?([a-z0-9_]+)\*?\]`)
)

// fixtureFiles builds the committed fixture from reference results: the
// vectors, and the cut of the reference tree they are compiled against
// without the reference — of pack/*.pack, of the content's constants and of
// engine.rs2, the lines whose name occurs in a source.
func (e *env) fixtureFiles(ref []vectors.Vector) (map[string][]byte, error) {
	content := filepath.Join(e.ref, "..", "content")
	files := map[string][]byte{}
	tokens := map[string]bool{}
	add := func(text string) {
		for _, tok := range nameToken.FindAllString(text, -1) {
			tokens[tok] = true
		}
	}
	for _, v := range ref {
		switch v.Verdict {
		case vectors.Accept, vectors.Reject, vectors.Throw:
		default:
			return nil, fmt.Errorf("%s: the reference gave %s %q; no vector can be made of that", v.Label, v.Verdict, v.Out)
		}
		add(v.Src)
	}
	literals, err := os.ReadFile(filepath.Join(e.root, fixtureDir, "scripts", "literals.constant"))
	if err != nil {
		return nil, err
	}
	files["scripts/literals.constant"] = literals
	add(string(literals))

	// the content's constants a source names, and the ones those name
	var constants []string
	for _, f := range e.contentConstants() {
		b, err := os.ReadFile(f)
		if err != nil {
			return nil, err
		}
		constants = append(constants, strings.Split(string(b), "\n")...)
	}
	kept := make([]bool, len(constants))
	for changed := true; changed; {
		changed = false
		for i, line := range constants {
			name, _, ok := strings.Cut(line, "=")
			name = strings.TrimPrefix(strings.TrimSpace(name), "^")
			if kept[i] || !ok || !tokens[name] {
				continue
			}
			kept[i], changed = true, true
			add(line)
		}
	}
	var cut bytes.Buffer
	for i, line := range constants {
		if kept[i] {
			cut.WriteString(strings.TrimRight(line, "\r") + "\n")
		}
	}
	if cut.Len() > 0 {
		files["scripts/content.constant"] = append([]byte("// the reference content's constants the fixture's sources name\n"), cut.Bytes()...)
	}

	packs, err := filepath.Glob(filepath.Join(content, "pack", "*.pack"))
	if err != nil {
		return nil, err
	}
	slices.Sort(packs)
	for _, p := range packs {
		if filepath.Base(p) == "script.pack" {
			continue
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return nil, err
		}
		var keep bytes.Buffer
		for line := range strings.Lines(string(b)) {
			if _, name, ok := strings.Cut(strings.TrimSuffix(line, "\n"), "="); ok && tokens[name] {
				keep.WriteString(line)
			}
		}
		if keep.Len() > 0 {
			files["pack/"+filepath.Base(p)] = keep.Bytes()
		}
	}

	engine, err := os.ReadFile(filepath.Join(content, "scripts", "engine.rs2"))
	if err != nil {
		return nil, err
	}
	var eng bytes.Buffer
	fmt.Fprintf(&eng, "// the commands the literal fixture's sources name, as the %s content declares them\n", pinName)
	for line := range strings.Lines(string(engine)) {
		if m := commandLine.FindStringSubmatch(line); m != nil && tokens[m[1]] {
			eng.WriteString(line)
		}
	}
	files["scripts/engine.rs2"] = eng.Bytes()
	files["vectors.txt"] = vectors.Format(ref)
	return files, nil
}

// fixture rebuilds the committed fixture: the reference compiler is run over
// the fixture's sources (all: every one of them; otherwise only over the new
// ones — with add, the sources of the vectors in that file whose label
// matches labels — and the committed results stand), the cut of the
// reference tree is made again, and a vector is marked `tree` when goscape
// gives the reference's result on the whole tree but not on the cut. The
// result is compared with what is committed or, with write, replaces it.
func (e *env) fixture(write, all bool, batch int, add, labels string) error {
	dir := filepath.Join(e.root, fixtureDir)
	committed, err := vectors.Read(filepath.Join(dir, "vectors.txt"))
	if err != nil {
		return err
	}
	sources := slices.Clone(committed)
	if add != "" {
		re, err := regexp.Compile(labels)
		if err != nil {
			return err
		}
		more, err := vectors.Read(add)
		if err != nil {
			return err
		}
		have := map[string]bool{}
		for _, v := range sources {
			have[v.Label] = true
		}
		for _, v := range more {
			if re.MatchString(v.Label) && !have[v.Label] {
				sources = append(sources, v)
				have[v.Label] = true
			}
		}
	}
	// the reference: over every source, or — the committed results taken
	// as they are — over the new ones
	ref := sources
	if all {
		fmt.Fprintf(os.Stderr, "the reference over %d sources (%d to a process)\n", len(sources), batch)
		if ref, err = e.runRef(sources, batch); err != nil {
			return err
		}
	} else if len(sources) > len(committed) {
		fresh, err := e.runRef(sources[len(committed):], batch)
		if err != nil {
			return err
		}
		ref = append(slices.Clone(committed), fresh...)
	}
	for i := range ref {
		ref[i].TreeOnly = false
	}
	files, err := e.fixtureFiles(ref)
	if err != nil {
		return err
	}

	// which vectors need the whole tree: goscape on the cut against goscape
	// on the tree
	stage := filepath.Join(e.work, "fixture-stage")
	if err := os.RemoveAll(stage); err != nil {
		return err
	}
	for name, b := range files {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(stage, name)), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(stage, name), b, 0o644); err != nil {
			return err
		}
	}
	symbols, err := compiler.LoadSourceSymbols(stage)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Join(stage, "w"), 0o755); err != nil {
		return err
	}
	onTree, err := e.runGo(ref, false)
	if err != nil {
		return err
	}
	workDir := filepath.Join(stage, "w")
	if err := os.MkdirAll(filepath.Join(workDir, "scripts"), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(workDir, "scripts", "engine.rs2"), files["scripts/engine.rs2"], 0o644); err != nil {
		return err
	}
	treeOnly, differ := 0, 0
	for i, v := range ref {
		if classify(v, onTree[i]) != "" {
			differ++
			fmt.Printf("DIFFERS on the whole tree: %s (%s)\n", v.Label, classify(v, onTree[i]))
			continue
		}
		verdict, out, err := vectors.Compile(workDir, symbols, v.Src)
		if err != nil {
			return err
		}
		if vectors.Differs(v, verdict, out) != "" {
			ref[i].TreeOnly = true
			treeOnly++
		}
	}
	if err := os.RemoveAll(workDir); err != nil {
		return err
	}
	files["vectors.txt"] = vectors.Format(ref)

	// against what is committed
	changed := 0
	var names []string
	_ = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			rel, _ := filepath.Rel(dir, path)
			names = append(names, filepath.ToSlash(rel))
		}
		return nil
	})
	for _, name := range slices.Sorted(maps.Keys(files)) {
		if !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	for _, name := range names {
		old, _ := os.ReadFile(filepath.Join(dir, name))
		switch b, ok := files[name]; {
		case !ok:
			changed++
			fmt.Printf("  %s: committed, not made\n", name)
		case old == nil:
			changed++
			fmt.Printf("  %s: made, not committed\n", name)
		case !bytes.Equal(old, b):
			changed++
			fmt.Printf("  %s: differs\n", name)
		}
	}
	if old := map[string]vectors.Vector{}; changed > 0 {
		for _, v := range committed {
			old[v.Label] = v
		}
		shown := 0
		for _, v := range ref {
			o, ok := old[v.Label]
			if ok && (o.Verdict != v.Verdict || o.TreeOnly != v.TreeOnly || !slices.Equal(o.Out, v.Out)) {
				if shown++; shown <= 12 {
					fmt.Printf("  vector %s: committed %s tree=%v %q; made %s tree=%v %q\n", v.Label, o.Verdict, o.TreeOnly, clip(strings.Join(o.Out, " ¦ ")), v.Verdict, v.TreeOnly, clip(strings.Join(v.Out, " ¦ ")))
				}
			}
		}
		if shown > 0 {
			fmt.Printf("  %d committed vectors differ from the ones made\n", shown)
		}
	}
	fmt.Printf("%d vectors (%d new), %d marked tree, %d differ from goscape on the whole tree; %d files differ from the committed fixture\n",
		len(ref), len(ref)-len(committed), treeOnly, differ, changed)
	if !write {
		if changed > 0 {
			return fmt.Errorf("the fixture made is not the committed one")
		}
		return nil
	}
	for _, name := range names {
		path := filepath.Join(dir, name)
		b, ok := files[name]
		if !ok {
			if err := os.Remove(path); err != nil {
				return err
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(path, b, 0o644); err != nil {
			return err
		}
	}
	return nil
}

// content compiles the whole reference content with goscape into out (the
// scripts read in place, the name tables copied as the compiler wants them
// beside the scripts) and prints the hashes of script.dat and script.idx.
func (e *env) content(out string) error {
	content := filepath.Join(e.ref, "..", "content")
	src := filepath.Join(e.work, "content-src")
	if err := os.RemoveAll(src); err != nil {
		return err
	}
	if err := linkTree(filepath.Join(content, "pack"), filepath.Join(src, "pack"), func(name string) bool { return !strings.HasSuffix(name, ".pack") }); err != nil {
		return err
	}
	if err := os.Symlink(filepath.Join(content, "scripts"), filepath.Join(src, "scripts")); err != nil {
		return err
	}
	if err := os.RemoveAll(out); err != nil {
		return err
	}
	if _, err := compiler.RunServerCompiler(src, out, filepath.Join(e.ref, "data", "pack")); err != nil {
		return err
	}
	for _, name := range []string{"script.dat", "script.idx"} {
		b, err := os.ReadFile(filepath.Join(out, "server", name))
		if err != nil {
			return err
		}
		fmt.Printf("%x  %s (%d bytes)\n", sha256.Sum256(b), name, len(b))
	}
	return nil
}
