package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/zsrv/goscape/pkg/pack/compiler"
	"github.com/zsrv/goscape/pkg/pack/compiler/difftest"
)

// cmdContent compiles the whole reference content with goscape and compares
// the scripts with the ones in the reference's own pack
// (<engine>/data/pack/server/script.dat, written by the reference compiler
// when the content was packed): each script decoded, and its bytes but for
// the source path.
func cmdContent(e *env, args []string) error {
	if len(args) != 0 {
		return errors.New("usage: content")
	}
	out := filepath.Join(e.work, "content-out")
	if err := os.RemoveAll(out); err != nil {
		return err
	}
	start := time.Now()
	if err := compiler.RunServerCompiler(e.content, out, filepath.Join(e.ref, "data", "pack")); err != nil {
		return err
	}
	took := time.Since(start)
	got, gotRaw, err := difftest.DumpScripts(filepath.Join(out, "server"))
	if err != nil {
		return err
	}
	want, wantRaw, err := difftest.DumpScripts(filepath.Join(e.ref, "data", "pack", "server"))
	if err != nil {
		return err
	}
	differ := 0
	for i := range max(len(got), len(want)) {
		switch {
		case i >= len(got) || i >= len(want):
			differ++
		case got[i] != want[i] || gotRaw[i] != wantRaw[i]:
			if differ++; differ <= 5 {
				fmt.Printf("reference: %.200s\n           %s\ngoscape:   %.200s\n           %s\n", want[i], wantRaw[i], got[i], gotRaw[i])
			}
		}
	}
	fmt.Printf("the reference content: %d scripts in the reference pack, %d from goscape (%.1fs); %d differ\n", len(want), len(got), took.Seconds(), differ)
	if differ > 0 {
		os.Exit(1)
	}
	return nil
}
