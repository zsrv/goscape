// Command unpackref writes the manifests in pkg/unpack/testdata from what
// Engine-TS's unpack tools did, as capture.sh in this directory recorded it.
// Run capture.sh; it runs this.
//
//	go run ./tools/unpackref -ref <checkout root> -out <manifest directory> <family>...
//
// The checkout root holds content/ (what the tools started from) and, in
// unpack-ref/, cache/ (the cache they read) and for every family F.post and
// F.cachepost (the content and the cache directory after the run), F.wrote (the
// files written during it), F.stdout and F.exit.
package main

import (
	"crypto/sha256"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"log"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

func main() {
	log.SetFlags(0)
	log.SetPrefix("unpackref: ")
	ref := flag.String("ref", "", "the checkout root: the directory with engine/, content/ and unpack-ref/")
	out := flag.String("out", "", "the directory of the manifests")
	flag.Parse()
	if *ref == "" || *out == "" || flag.NArg() == 0 {
		flag.Usage()
		os.Exit(2)
	}
	if err := run(*ref, *out, flag.Args()); err != nil {
		log.Fatal(err)
	}
}

func run(ref, out string, families []string) error {
	pins := make(map[string]string, 2)
	for _, repo := range []string{"engine", "content"} {
		b, err := exec.Command("git", "-C", filepath.Join(ref, repo), "rev-parse", "--short=9", "HEAD").Output()
		if err != nil {
			return fmt.Errorf("the commit of %s: %w", repo, err)
		}
		pins[repo] = strings.TrimSpace(string(b))
	}
	content, err := sums(filepath.Join(ref, "content"))
	if err != nil {
		return err
	}
	cache, err := sums(filepath.Join(ref, "unpack-ref", "cache"))
	if err != nil {
		return err
	}
	for _, family := range families {
		m, summary, err := manifest(ref, family, pins, content, cache)
		if err != nil {
			return fmt.Errorf("%s: %w", family, err)
		}
		if err := os.WriteFile(filepath.Join(out, family+".manifest.txt"), m, 0o644); err != nil {
			return err
		}
		fmt.Printf("%s: %s\n", family, summary)
	}
	return nil
}

const header = `# What Engine-TS's unpack tool of the family "%s" does: Engine-TS %s on the
# client cache it packed from Content %s, starting from that content.
# Written by tools/unpackref; pkg/unpack/unpacktest compares goscape's tool.
#
# ADDED, MODIFIED, DELETED: the files that differ afterwards, with the sha256 of
# the new bytes (CACHE-...: in the cache directory). WROTE: the files written,
# those that got the bytes they had included (CACHE:...: in the cache
# directory); a renamed file is not one of them. STDOUT-NORM: the sha256 of what
# it printed, without the date and level the logger puts in front of a line.
`

var (
	logPrefix = regexp.MustCompile(`^[0-9]{1,2}/[0-9]{1,2}/[0-9]{4} [0-9]{1,2}:[0-9]{2}:[0-9]{2} [AP]M\t [A-Z]+\t `)
	// A console.time line, such as "maps: 1.197s", is different every time.
	timeLine = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9 _-]*: [0-9]+(\.[0-9]+)?(ms|s)$`)
)

func manifest(ref, family string, pins, content, cache map[string]string) ([]byte, string, error) {
	dir := filepath.Join(ref, "unpack-ref")
	exit, err := os.ReadFile(filepath.Join(dir, family+".exit"))
	if err != nil {
		return nil, "", err
	}
	if code := strings.TrimSpace(string(exit)); code != "0" {
		return nil, "", fmt.Errorf("the tool ended with exit code %s; see %s.stderr", code, filepath.Join(dir, family))
	}

	b := fmt.Appendf(nil, header, family, pins["engine"], pins["content"])
	var summary []string
	for _, tree := range []struct {
		prefix, post string
		before       map[string]string
	}{{"", family + ".post", content}, {"CACHE-", family + ".cachepost", cache}} {
		after, err := sums(filepath.Join(dir, tree.post))
		if err != nil {
			return nil, "", err
		}
		var added, modified, deleted int
		for _, p := range slices.Sorted(maps.Keys(after)) {
			if _, ok := tree.before[p]; !ok {
				b = fmt.Appendf(b, "%sADDED %s %s\n", tree.prefix, p, after[p])
				added++
			}
		}
		for _, p := range slices.Sorted(maps.Keys(after)) {
			if was, ok := tree.before[p]; ok && was != after[p] {
				b = fmt.Appendf(b, "%sMODIFIED %s %s\n", tree.prefix, p, after[p])
				modified++
			}
		}
		for _, p := range slices.Sorted(maps.Keys(tree.before)) {
			if _, ok := after[p]; !ok {
				b = fmt.Appendf(b, "%sDELETED %s\n", tree.prefix, p)
				deleted++
			}
		}
		summary = append(summary, fmt.Sprintf("%s+%d ~%d -%d", tree.prefix, added, modified, deleted))
	}

	wrote, err := os.ReadFile(filepath.Join(dir, family+".wrote"))
	if err != nil {
		return nil, "", err
	}
	n := 0
	for p := range strings.Lines(string(wrote)) {
		b = fmt.Appendf(b, "WROTE %s", p)
		n++
	}
	summary = append(summary, fmt.Sprintf("wrote %d", n))

	stdout, err := os.ReadFile(filepath.Join(dir, family+".stdout"))
	if err != nil {
		return nil, "", err
	}
	h := sha256.New()
	for line := range strings.Lines(string(stdout)) {
		if line = logPrefix.ReplaceAllString(line, ""); !timeLine.MatchString(strings.TrimSuffix(line, "\n")) {
			io.WriteString(h, line)
		}
	}
	b = fmt.Appendf(b, "STDOUT-NORM %x\n", h.Sum(nil))
	return b, strings.Join(summary, ", "), nil
}

// sums is the sha256 of every file under root, .git aside, by its path in it.
func sums(root string) (map[string]string, error) {
	out := make(map[string]string)
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.Name() == ".git" {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			return nil
		}
		f, err := os.Open(p)
		if err != nil {
			return err
		}
		defer f.Close()
		h := sha256.New()
		if _, err := io.Copy(h, f); err != nil {
			return err
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		out[filepath.ToSlash(rel)] = fmt.Sprintf("%x", h.Sum(nil))
		return nil
	})
	return out, err
}
