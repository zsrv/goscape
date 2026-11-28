package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zsrv/goscape/pkg/pack/compiler/difftest"
)

// TestGenerate: the same seed gives the same sources, every source can be a
// record of a vectors file, and every kind comes. Needs GOSCAPE_REF225_DIR
// (the reference `engine` directory): the generator draws on the reference
// content's commands and symbols.
func TestGenerate(t *testing.T) {
	ref := os.Getenv(envRef)
	if ref == "" {
		t.Skip(envRef + " not set")
	}
	fixture, err := filepath.Abs(filepath.FromSlash("../../pkg/pack/compiler/testdata/literals225"))
	if err != nil {
		t.Fatal(err)
	}
	e := &env{ref: ref, content: filepath.Join(ref, "..", "content"), work: t.TempDir(), fixture: fixture}
	w, err := e.loadWorld()
	if err != nil {
		t.Fatal(err)
	}
	a, b := generate(w, 42, 300, defaultKinds), generate(w, 42, 300, defaultKinds)
	kinds := map[byte]int{}
	for i := range a {
		if a[i].Label != b[i].Label || a[i].Src != b[i].Src {
			t.Fatalf("source %d differs between two runs of one seed", i)
		}
		if why := difftest.ValidSource(a[i].Src); why != "" {
			t.Errorf("%s %s", a[i].Label, why)
		}
		kinds[a[i].Label[strings.Index(a[i].Label, "-")+1]]++
	}
	for _, k := range "vtwscm" {
		if kinds[byte(k)] == 0 {
			t.Errorf("no source of kind %c among 300", k)
		}
	}
	if c := generate(w, 43, 300, defaultKinds); c[0].Src == a[0].Src && c[1].Src == a[1].Src {
		t.Error("another seed gave the same sources")
	}
}
