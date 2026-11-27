package runescript

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// The tree:
//
//	real/sub/a.rs2
//	real/nested -> ../real2      (real2/b.rs2)
//	rootlink -> real
//
//	walkTopDown('rootlink') == ['rootlink/nested', 'rootlink/sub/a.rs2']
//
// The symlinked ROOT is entered; the symlinked directory inside it is listed
// as if it were a file and b.rs2 is never seen. At this pin the reference
// compiler is the jar: RUN, it compiles a symlinked root (as here) and would
// also enter `nested` — see walkTopDown for why goscape does not.
func TestWalkTopDownFollowsASymlinkedRootOnly(t *testing.T) {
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
	want := []string{"rootlink/nested", "rootlink/sub/a.rs2"}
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
