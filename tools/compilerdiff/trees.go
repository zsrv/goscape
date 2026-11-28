package main

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// The trees. Nothing is written under the reference checkout: each worker
// gets a private directory of links into it, with its own copies of what a
// compile writes.
//
//	<work>/ref<i>/engine/    links to the reference engine's node_modules, package.json, src, tools,
//	                         tsconfig.json and data/pack (but script.dat / script.idx), and refrun.ts
//	<work>/ref<i>/content/   pack/ (links to the reference's *.pack, and script.pack, written per source),
//	                         scripts/ (a link to engine.rs2, the constants, and t.rs2, written per source)
//	<work>/go<i>/            pack/ and scripts/ the same way, for goscape
//
// The constants are one file in either flavour: the fixture's
// literals.constant (flavour "fixture": the tree the committed vectors were
// made on), or every constant of the reference content followed by the
// fixture's that the content does not define (flavour "content": the tree
// generated sources are compiled on).
const (
	flavourFixture = "fixture"
	flavourContent = "content"
)

// constantsFile returns the constants of a flavour as the text of one
// .constant file.
func (e *env) constantsFile(flavour string) ([]byte, error) {
	fix, err := os.ReadFile(filepath.Join(e.fixture, "scripts", "literals.constant"))
	if err != nil {
		return nil, err
	}
	if flavour == flavourFixture {
		return fix, nil
	}
	var files []string
	err = filepath.WalkDir(filepath.Join(e.content, "scripts"), func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() && strings.HasSuffix(p, ".constant") {
			files = append(files, p)
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	slices.Sort(files)
	var out bytes.Buffer
	defined := map[string]bool{}
	name := func(line string) string {
		n, _, ok := strings.Cut(line, "=")
		if !ok {
			return ""
		}
		return strings.TrimPrefix(strings.TrimSpace(n), "^")
	}
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			return nil, err
		}
		for line := range strings.Lines(string(b)) {
			line = strings.TrimRight(line, "\r\n")
			if n := name(line); n != "" && !strings.HasPrefix(line, "//") {
				defined[n] = true
				out.WriteString(line + "\n")
			}
		}
	}
	for line := range strings.Lines(string(fix)) {
		line = strings.TrimRight(line, "\r\n")
		if n := name(line); n != "" && !defined[n] {
			out.WriteString(line + "\n")
		}
	}
	return out.Bytes(), nil
}

func link(from, to string) error {
	if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
		return err
	}
	return os.Symlink(from, to)
}

// contentTree builds dir/pack and dir/scripts for a flavour.
func (e *env) contentTree(dir, flavour string) error {
	packs, err := filepath.Glob(filepath.Join(e.content, "pack", "*.pack"))
	if err != nil || len(packs) == 0 {
		return fmt.Errorf("no pack files below %s: %v", e.content, err)
	}
	for _, p := range packs {
		if filepath.Base(p) != "script.pack" {
			if err := link(p, filepath.Join(dir, "pack", filepath.Base(p))); err != nil {
				return err
			}
		}
	}
	constants, err := e.constantsFile(flavour)
	if err != nil {
		return err
	}
	// The reference compiler reads scripts/ in directory order and goscape
	// in name order. The files are made in an order that gives both the
	// same one on the file systems tried (tmpfs lists the newest first,
	// btrfs the oldest); refTree checks that it did.
	scripts := filepath.Join(dir, "scripts")
	if err := os.MkdirAll(scripts, 0o755); err != nil {
		return err
	}
	make := []func() error{
		func() error {
			return os.Symlink(filepath.Join(e.content, "scripts", "engine.rs2"), filepath.Join(scripts, "engine.rs2"))
		},
		func() error { return os.WriteFile(filepath.Join(scripts, "t.constant"), constants, 0o644) },
		func() error { return os.WriteFile(filepath.Join(scripts, "t.rs2"), nil, 0o644) },
	}
	for attempt := range 2 {
		for _, f := range make {
			if err := f(); err != nil {
				return err
			}
		}
		if names, err := dirOrder(scripts); err != nil {
			return err
		} else if slices.IsSorted(names) {
			return nil
		} else if attempt == 1 {
			return fmt.Errorf("%s lists its files as %v whichever order they are made in; the reference compiler reads them in that order and goscape by name — use a work directory on another file system", scripts, names)
		}
		for _, n := range []string{"engine.rs2", "t.constant", "t.rs2"} {
			if err := os.Remove(filepath.Join(scripts, n)); err != nil {
				return err
			}
		}
		slices.Reverse(make)
	}
	return nil
}

// dirOrder lists a directory in the order the file system gives.
func dirOrder(dir string) ([]string, error) {
	f, err := os.Open(dir)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return f.Readdirnames(-1)
}

// refTree builds (anew) a reference worker's tree and returns its engine
// directory.
func (e *env) refTree(i int, flavour string) (string, error) {
	root := filepath.Join(e.work, fmt.Sprintf("ref%d", i))
	if err := os.RemoveAll(root); err != nil {
		return "", err
	}
	engine := filepath.Join(root, "engine")
	for _, f := range []string{"node_modules", "package.json", "src", "tools", "tsconfig.json"} {
		if err := link(filepath.Join(e.ref, f), filepath.Join(engine, f)); err != nil {
			return "", err
		}
	}
	if err := link(filepath.Join(e.ref, "data", "pack", "client"), filepath.Join(engine, "data", "pack", "client")); err != nil {
		return "", err
	}
	server, err := os.ReadDir(filepath.Join(e.ref, "data", "pack", "server"))
	if err != nil {
		return "", fmt.Errorf("the reference content is not packed: %w", err)
	}
	for _, f := range server {
		if f.Name() == "script.dat" || f.Name() == "script.idx" {
			continue
		}
		if err := link(filepath.Join(e.ref, "data", "pack", "server", f.Name()), filepath.Join(engine, "data", "pack", "server", f.Name())); err != nil {
			return "", err
		}
	}
	if err := os.WriteFile(filepath.Join(engine, "refrun.ts"), refrunTS, 0o644); err != nil {
		return "", err
	}
	return engine, e.contentTree(filepath.Join(root, "content"), flavour)
}

// goTree builds (anew) a goscape worker's tree. With cut it is a copy of the
// committed fixture — the names its sources use and no more.
func (e *env) goTree(i int, flavour string, cut bool) (string, error) {
	root := filepath.Join(e.work, fmt.Sprintf("go%d", i))
	if err := os.RemoveAll(root); err != nil {
		return "", err
	}
	if !cut {
		return root, e.contentTree(root, flavour)
	}
	for _, sub := range []string{"pack", "scripts"} {
		entries, err := os.ReadDir(filepath.Join(e.fixture, sub))
		if err != nil {
			return "", err
		}
		for _, f := range entries {
			b, err := os.ReadFile(filepath.Join(e.fixture, sub, f.Name()))
			if err != nil {
				return "", err
			}
			if err := os.MkdirAll(filepath.Join(root, sub), 0o755); err != nil {
				return "", err
			}
			if err := os.WriteFile(filepath.Join(root, sub, f.Name()), b, 0o644); err != nil {
				return "", err
			}
		}
	}
	return root, nil
}

var flavourLine = regexp.MustCompile(`^# flavour: (\w+)\n`)

// flavourOf reads the flavour a vectors file names in its first line
// (`# flavour: content`); a file without one is the fixture's.
func flavourOf(vectors string) (string, error) {
	b, err := os.ReadFile(vectors)
	if err != nil {
		return "", err
	}
	if m := flavourLine.FindSubmatch(b); m != nil {
		return string(m[1]), nil
	}
	return flavourFixture, nil
}
