package app

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The admin listener's package imports net/http/pprof, which registers the
// profiler on http.DefaultServeMux. That does no harm as long as nothing
// serves that mux. goscape-services has the same test for its own code.
func TestNothingServesTheDefaultMux(t *testing.T) {
	root := moduleRoot(t)
	banned := []string{
		"http.DefaultServeMux", "http.ListenAndServe(", "http.ListenAndServeTLS(",
		"http.Handle(", "http.HandleFunc(", "http.Serve(", "http.ServeTLS(",
	}
	checked := 0
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			switch d.Name() {
			case ".git", ".cache", "testdata", "data", "dist", "bin":
				return fs.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		checked++
		n := 0
		for line := range strings.SplitSeq(string(raw), "\n") {
			n++
			code, _, _ := strings.Cut(line, "//")
			for _, b := range banned {
				if strings.Contains(code, b) {
					t.Errorf("%s:%d uses %s, which serves or fills http.DefaultServeMux", path, n, b)
				}
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if checked == 0 {
		t.Fatal("no Go files found")
	}
}
