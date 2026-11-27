package runescript

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// The compiler Engine-TS runs at this pin, RuneScriptCompiler.jar, follows
// symbolic links when it walks its source root. RUN on the jar (one-file
// trees, the reference's commands.sym): with `scripts -> real` the scripts
// under real are compiled; with a link `scripts/linkdir -> ../elsewhere` the
// script in elsewhere is compiled too; so is one behind a link to a single
// .rs2 file.
//
//	real/sub/a.rs2
//	real/nested -> ../real2      (real2/b.rs2)
//	real/c.rs2 -> ../real2/b.rs2
//	rootlink -> real
//
// walkTopDown(rootlink) lists all three, in name order.
func TestWalkTopDownFollowsSymlinks(t *testing.T) {
	tmp := t.TempDir()
	mustMkdir := func(p string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Join(tmp, p), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	mustWrite := func(p string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(tmp, p), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	mustMkdir("real/sub")
	mustMkdir("real2")
	mustWrite("real/sub/a.rs2")
	mustWrite("real2/b.rs2")
	if err := os.Symlink(filepath.Join(tmp, "real"), filepath.Join(tmp, "rootlink")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if err := os.Symlink(filepath.Join(tmp, "real2"), filepath.Join(tmp, "real", "nested")); err != nil {
		t.Fatal(err)
	}

	if err := os.Symlink(filepath.Join(tmp, "real2", "b.rs2"), filepath.Join(tmp, "real", "c.rs2")); err != nil {
		t.Fatal(err)
	}
	got, err := walkTopDown(filepath.Join(tmp, "rootlink"))
	if err != nil {
		t.Fatal(err)
	}
	for i := range got {
		rel, err := filepath.Rel(tmp, got[i])
		if err != nil {
			t.Fatal(err)
		}
		got[i] = filepath.ToSlash(rel)
	}
	want := []string{"rootlink/c.rs2", "rootlink/nested/b.rs2", "rootlink/sub/a.rs2"}
	if !slices.Equal(got, want) {
		t.Fatalf("walkTopDown(rootlink) = %v, want %v", got, want)
	}
}

func TestWalkTopDownMissingRoot(t *testing.T) {
	if _, err := walkTopDown(filepath.Join(t.TempDir(), "absent")); !os.IsNotExist(err) {
		t.Fatalf("err = %v, want a not-exist error (parsePhase skips such a source path)", err)
	}
}

// A single script file as the source path — the `goscape-cli compile
// <file>` form — is compiled as itself, whether named directly or through a
// symbolic link.
func TestWalkTopDownSingleFileRoot(t *testing.T) {
	tmp := t.TempDir()
	file := filepath.Join(tmp, "helper.rs2")
	if err := os.WriteFile(file, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := walkTopDown(file)
	if err != nil || !slices.Equal(got, []string{file}) {
		t.Fatalf("walkTopDown(file) = %v, %v; want the file itself", got, err)
	}
	link := filepath.Join(tmp, "link.rs2")
	if err := os.Symlink(file, link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	got, err = walkTopDown(link)
	if err != nil || !slices.Equal(got, []string{link}) {
		t.Fatalf("walkTopDown(link to file) = %v, %v; want the link itself", got, err)
	}
}

// A link that leads back into the tree. RUN on the jar: the walk goes down
// loop/loop/loop/... until the operating system refuses the path, compiling
// the same script at every level — "[proc,v] is already defined", exit 1.
// Here the walk ends the same way: it is finite, and it lists the script more
// than once, which the compiler then reports as a redefinition.
func TestWalkTopDownLoopIsFinite(t *testing.T) {
	tmp := t.TempDir()
	if err := os.MkdirAll(filepath.Join(tmp, "scripts", "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tmp, "scripts", "sub", "v.rs2"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(".", filepath.Join(tmp, "scripts", "sub", "loop")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	got, err := walkTopDown(filepath.Join(tmp, "scripts"))
	if err != nil {
		t.Fatal(err)
	}
	scripts := 0
	for _, p := range got {
		if filepath.Base(p) == "v.rs2" {
			scripts++
		}
	}
	if scripts < 2 {
		t.Fatalf("v.rs2 listed %d times, want it met again through the loop", scripts)
	}
}
