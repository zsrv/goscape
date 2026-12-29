package app

import (
	"os"
	"path"
	"strings"
	"testing"
)

// A world does not start without the chat filter's words, which it looks for
// relative to where it runs. The image has to have them there: nothing else
// says so before a pod is started.
func TestImageHasWhatTheWorldReads(t *testing.T) {
	b, err := os.ReadFile("../Dockerfile")
	if err != nil {
		t.Fatal(err)
	}
	_, final, ok := strings.Cut(string(b), "\nFROM gcr.io/")
	if !ok {
		t.Fatal("no final stage")
	}
	var dir string
	has := map[string]bool{}
	for line := range strings.Lines(final) {
		switch f := strings.Fields(line); {
		case len(f) == 2 && f[0] == "WORKDIR":
			dir = f[1]
		case len(f) == 4 && f[0] == "COPY" && dir != "":
			has[path.Join(dir, f[3])] = true
		}
	}
	if words := newDefaultTestConfig(t).World.WordEncPath; dir == "" || !has[path.Join(dir, words)] {
		t.Errorf("the image has no %s in %q, from where the world reads it", words, dir)
	}
}
