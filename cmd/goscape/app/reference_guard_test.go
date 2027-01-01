package app

import (
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"testing"
)

// TestReferenceVariableHasOneName fails on a test that is skipped for want of
// a variable with a revision in its name. It is GOSCAPE_REF_DIR on every
// branch: a test that came from another branch and asked for that one's would
// be skipped for good, by everybody.
func TestReferenceVariableHasOneName(t *testing.T) {
	old := regexp.MustCompile(`GOSCAPE_REF[0-9]+_`)
	root := moduleRoot(t)
	seen := 0
	for _, dir := range []string{"cmd", "modules", "pkg", "tools"} {
		err := filepath.WalkDir(filepath.Join(root, dir), func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || (filepath.Ext(path) != ".go" && filepath.Ext(path) != ".sh") {
				return err
			}
			src, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			seen++
			if at := old.FindIndex(src); at != nil {
				t.Errorf("%s:%d: %s with a revision in it; it is GOSCAPE_REF_DIR on every branch",
					path, 1+bytes.Count(src[:at[0]], []byte("\n")), src[at[0]:at[1]])
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if seen < 100 {
		t.Fatalf("looked at %d files only; the scan is broken", seen)
	}
}
