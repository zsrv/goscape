// Command notices writes THIRD_PARTY_NOTICES: the licence texts that have to
// go along with a program, of every module that is linked into it, of Go
// itself, and of the code that was taken into this repository.
//
//	go run ./tools/notices -o THIRD_PARTY_NOTICES ./cmd/goscape ./cmd/goscape-cli
//
// What is linked depends on the system a program is for, so -targets says for
// which ones (GOOS/GOARCH, separated by commas). Build tags and cgo are taken
// from -tags and from the environment, as `go build` would take them.
//
// It fails, and writes nothing, when a linked module has no licence text.
// -check does only that.
//
// Code that was taken into the repository is described in the files of the
// folder "own" beside this one (see readOwn for their format). A linked module
// that has such a folder too has its descriptions taken over.
package main

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
)

func main() {
	out := flag.String("o", "THIRD_PARTY_NOTICES", "file to write")
	check := flag.Bool("check", false, "only see that every text is there, and write nothing")
	targets := flag.String("targets", "", "systems the programs are for, as GOOS/GOARCH,GOOS/GOARCH (default: the one this runs for)")
	tags := flag.String("tags", "", "build tags, as for go build")
	flag.Parse()
	if flag.NArg() == 0 {
		fmt.Fprintln(os.Stderr, "notices: name the packages of the programs, for example ./cmd/goscape")
		os.Exit(2)
	}

	text, err := notices(options{
		dir:      ".",
		tags:     *tags,
		targets:  strings.FieldsFunc(*targets, func(r rune) bool { return r == ',' }),
		packages: flag.Args(),
	})
	if err == nil && !*check {
		err = os.WriteFile(*out, text, 0o644)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "notices:", err)
		os.Exit(1)
	}
}

type options struct {
	dir      string // in the program's module
	tags     string
	targets  []string
	packages []string
}

// A text is one licence or notice, and who it is for. Most modules under the
// same licence have the same file, so each text is written once.
type text struct {
	body string
	of   []string
}

type texts struct {
	list []*text
	by   map[string]*text
}

func (t *texts) add(body, of string) {
	body = strings.TrimSpace(strings.ReplaceAll(body, "\r\n", "\n"))
	// Line breaks and indentation differ between copies of one text.
	key := strings.Join(strings.Fields(body), " ")
	e := t.by[key]
	if e == nil {
		e = &text{body: body}
		if t.by == nil {
			t.by = map[string]*text{}
		}
		t.by[key] = e
		t.list = append(t.list, e)
	}
	if !slices.Contains(e.of, of) {
		e.of = append(e.of, of)
	}
}

func notices(o options) ([]byte, error) {
	modules, err := linked(o)
	if err != nil {
		return nil, err
	}
	var taken []ownCode
	for _, m := range modules {
		own, err := readOwn(m.dir)
		if err != nil {
			return nil, err
		}
		if !m.program {
			for i := range own {
				own[i].where = append([]string{m.name}, own[i].where...)
			}
		}
		taken = append(taken, own...)
	}

	var t texts
	var missing []string
	for _, m := range modules {
		if m.program {
			continue
		}
		found := false
		for _, file := range m.files {
			body, err := os.ReadFile(file)
			if err != nil {
				return nil, err
			}
			rel, err := filepath.Rel(m.dir, file)
			if err != nil {
				return nil, err
			}
			rel = filepath.ToSlash(rel)
			found = found || isLicence(filepath.Base(file))
			name := m.name
			if rel != "LICENSE" {
				name += " (" + rel + ")"
			}
			t.add(string(body), name)
		}
		if !found {
			missing = append(missing, m.name)
		}
	}
	if len(missing) > 0 {
		return nil, fmt.Errorf("no licence text found for:\n  %s", strings.Join(missing, "\n  "))
	}

	var b bytes.Buffer
	fmt.Fprintln(&b, "Third-party notices")
	fmt.Fprintln(&b, "===================")
	fmt.Fprintln(&b, "\nThe licences and notices of the software that is part of this program:")
	fmt.Fprintln(&b, "of the code that was taken into it, of the modules that are linked into")
	fmt.Fprintln(&b, "it, and of Go itself. The program's own licence is in LICENSE.")
	for _, e := range taken {
		rule(&b)
		fmt.Fprintf(&b, "%s\n\n", e.title)
		if e.from != "" {
			fmt.Fprintf(&b, "From:  %s\n", e.from)
		}
		fmt.Fprintf(&b, "Where: %s\n\n%s\n", strings.Join(e.where, ", "), e.body)
	}
	for _, e := range t.list {
		rule(&b)
		fmt.Fprintf(&b, "%s\n\n%s\n", strings.Join(e.of, "\n"), e.body)
	}
	return b.Bytes(), nil
}

func rule(w io.Writer) { fmt.Fprintf(w, "\n%s\n", strings.Repeat("-", 72)) }

var (
	licenceName = regexp.MustCompile(`(?i)^(un)?licen[cs]e|^copying|^copyright`)
	noticeName  = regexp.MustCompile(`(?i)^notice|^patents`)
	// "license.go" is code.
	sourceName = regexp.MustCompile(`(?i)\.(go|c|h|s|py|sh|js|ts)$`)
)

func isLicence(name string) bool {
	return licenceName.MatchString(name) && !sourceName.MatchString(name)
}

func isText(name string) bool {
	return isLicence(name) || noticeName.MatchString(name) && !sourceName.MatchString(name)
}

type module struct {
	name    string // with its version
	dir     string
	program bool     // the module that the program is in, whose licence is not a third party's
	files   []string // sorted, the module's own folder first
}

// linked lists the modules that are linked into the packages for any of the
// targets, the program's own and Go itself first, with the licence files that
// are for what is linked: those beside the packages and in every folder above
// them, and those of folders below them that hold no Go code (C sources and
// data).
func linked(o options) ([]*module, error) {
	targets := o.targets
	if len(targets) == 0 {
		targets = []string{""}
	}
	root, err := goCommand(o, "", "list", "-m", "-f", "{{.Dir}}")
	if err != nil {
		return nil, err
	}
	// In a workspace, that lists all of its modules. The program's is the one
	// this is run in, and the others are linked like any other.
	here, err := filepath.Abs(o.dir)
	if err != nil {
		return nil, err
	}
	program := &module{program: true}
	for dir := range strings.Lines(string(root)) {
		dir = strings.TrimSpace(dir)
		if in, err := filepath.Rel(dir, here); err == nil && filepath.IsLocal(in) && len(dir) > len(program.dir) {
			program.dir = dir
		}
	}
	if program.dir == "" {
		return nil, fmt.Errorf("%s is in no module", here)
	}

	byDir := map[string]*module{}
	files := map[string]map[string]bool{}
	goroot := ""
	for _, target := range targets {
		pkgs, err := list(o, target)
		if err != nil {
			return nil, err
		}
		for _, p := range pkgs {
			switch {
			case p.Standard:
				goroot = cmp.Or(goroot, p.Root)
				continue
			case p.Module == nil:
				return nil, fmt.Errorf("package %s belongs to no module", p.ImportPath)
			case p.Module.Dir == program.dir:
				continue
			case p.Module.Dir == "":
				return nil, fmt.Errorf("the source of %s is not there (is this a vendored build?)", p.Module.Path)
			}
			m := p.Module
			if byDir[m.Dir] == nil {
				byDir[m.Dir] = &module{name: strings.TrimSpace(m.Path + " " + m.Version), dir: m.Dir}
				files[m.Dir] = map[string]bool{}
			}
			if err := collect(files[m.Dir], m.Dir, p.Dir); err != nil {
				return nil, err
			}
		}
	}

	var all []*module
	for dir, m := range byDir {
		for f := range files[dir] {
			m.files = append(m.files, f)
		}
		slices.SortFunc(m.files, func(a, b string) int {
			return cmp.Or(cmp.Compare(strings.Count(a, "/"), strings.Count(b, "/")), cmp.Compare(a, b))
		})
		all = append(all, m)
	}
	slices.SortFunc(all, func(a, b *module) int { return cmp.Compare(a.name, b.name) })

	std := &module{name: "Go's standard library and runtime", dir: goroot}
	if err := textsIn(goroot, func(f string) { std.files = append(std.files, f) }); err != nil {
		return nil, err
	}
	return append([]*module{program, std}, all...), nil
}

func collect(into map[string]bool, moduleDir, packageDir string) error {
	add := func(f string) { into[f] = true }
	for dir := packageDir; ; dir = filepath.Dir(dir) {
		if err := textsIn(dir, add); err != nil {
			return err
		}
		if dir == moduleDir || len(dir) <= len(moduleDir) {
			break
		}
	}
	return filepath.WalkDir(packageDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || !d.IsDir() || path == packageDir {
			return err
		}
		code, err := filepath.Glob(filepath.Join(path, "*.go"))
		if err != nil {
			return err
		}
		if len(code) > 0 || d.Name() == "testdata" {
			return filepath.SkipDir
		}
		return textsIn(path, add)
	})
}

func textsIn(dir string, add func(string)) error {
	entries, err := os.ReadDir(dir)
	for _, e := range entries {
		if !e.IsDir() && isText(e.Name()) {
			add(filepath.Join(dir, e.Name()))
		}
	}
	return err
}

type pkg struct {
	Dir, ImportPath, Root string
	Standard              bool
	Module                *struct {
		Path, Version, Dir string
	}
}

func list(o options, target string) ([]pkg, error) {
	args := []string{"list", "-deps", "-json=Dir,ImportPath,Root,Standard,Module"}
	if o.tags != "" {
		args = append(args, "-tags", o.tags)
	}
	stdout, err := goCommand(o, target, append(args, o.packages...)...)
	if err != nil {
		return nil, err
	}
	var pkgs []pkg
	dec := json.NewDecoder(bytes.NewReader(stdout))
	for {
		var p pkg
		if err := dec.Decode(&p); errors.Is(err, io.EOF) {
			return pkgs, nil
		} else if err != nil {
			return nil, err
		}
		pkgs = append(pkgs, p)
	}
}

func goCommand(o options, target string, args ...string) ([]byte, error) {
	cmd := exec.Command("go", args...)
	cmd.Dir = o.dir
	cmd.Env = os.Environ()
	if target != "" {
		goos, goarch, ok := strings.Cut(target, "/")
		if !ok {
			return nil, fmt.Errorf("target %q is not GOOS/GOARCH", target)
		}
		cmd.Env = append(cmd.Env, "GOOS="+goos, "GOARCH="+goarch)
		// Listing compiles nothing, so the packages that need cgo can be
		// listed for another system too, where go would leave them out.
		if goos+"/"+goarch != runtime.GOOS+"/"+runtime.GOARCH && os.Getenv("CGO_ENABLED") == "" && goos != "js" {
			cmd.Env = append(cmd.Env, "CGO_ENABLED=1")
		}
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	stdout, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("go %s %s: %w\n%s", args[0], target, err, &stderr)
	}
	return stdout, nil
}

type ownCode struct {
	title, from string
	where       []string
	body        string
}

// readOwn reads the descriptions of the code that was taken into a module's
// repository, tools/notices/own/*.txt, one a file:
//
//	Title: libbzip2's Huffman coding
//	From: https://sourceware.org/bzip2/
//	Where: pkg/io/bzip2/huffman.go
//	Text: pkg/io/bzip2/LICENSE
//
//	<the licence, unless Text names a file of the repository that has it>
//
// "Where" can name several places, separated by commas. Each has to be there:
// a description must go with the code it is for.
func readOwn(dir string) ([]ownCode, error) {
	files, err := filepath.Glob(filepath.Join(dir, "tools", "notices", "own", "*.txt"))
	if err != nil {
		return nil, err
	}
	var all []ownCode
	for _, file := range files {
		raw, err := os.ReadFile(file)
		if err != nil {
			return nil, err
		}
		head, body, _ := strings.Cut(strings.ReplaceAll(string(raw), "\r\n", "\n"), "\n\n")
		e := ownCode{body: strings.TrimSpace(body)}
		for line := range strings.Lines(head) {
			key, value, _ := strings.Cut(strings.TrimSpace(line), ": ")
			switch key {
			case "Title":
				e.title = value
			case "From":
				e.from = value
			case "Where":
				for w := range strings.SplitSeq(value, ",") {
					e.where = append(e.where, strings.TrimSpace(w))
				}
			case "Text":
				text, err := os.ReadFile(filepath.Join(dir, value))
				if err != nil {
					return nil, fmt.Errorf("%s: %w", file, err)
				}
				e.body = strings.TrimSpace(string(text) + "\n\n" + e.body)
			default:
				return nil, fmt.Errorf("%s: unknown line %q", file, strings.TrimSpace(line))
			}
		}
		if e.title == "" || len(e.where) == 0 || e.body == "" {
			return nil, fmt.Errorf("%s: needs a Title, a Where and a text", file)
		}
		for _, w := range e.where {
			if _, err := os.Stat(filepath.Join(dir, w)); err != nil {
				return nil, fmt.Errorf("%s is about something that is not there: %w", file, err)
			}
		}
		all = append(all, e)
	}
	return all, nil
}
