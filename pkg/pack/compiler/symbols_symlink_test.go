package compiler

import (
	"os"
	"path/filepath"
	"testing"
)

// TestLoadCompilerConstants_SymlinkedScriptsRoot: TS reads the constants
// through FsCache.listDir (tools/pack/FsCache.ts:33-66 @3c16994c), whose
// readdirSync lists what the scripts directory POINTS at and recurses only
// into real directories. RUN on tools/pack/Build.ts at this pin: with
// `content/scripts -> ../real`, `^a = 1` / `^a = 2` in real/configs/c.constant
// is reported ("Duplicate constant found: a"); the same file behind a linked
// directory inside the tree is not read (the pack goes on to the next stage).
//
// goscape walked the root with filepath.WalkDir, which does not enter a root
// that is a link: a content tree whose scripts/ is a symlink compiled with no
// constants at all.
func TestLoadCompilerConstants_SymlinkedScriptsRoot(t *testing.T) {
	tmp := t.TempDir()
	write := func(rel, body string) {
		t.Helper()
		p := filepath.Join(tmp, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("real/configs/c.constant", "^inroot = 1\n")
	write("elsewhere/d.constant", "^behindlink = 2\n")
	if err := os.Symlink(filepath.Join(tmp, "real"), filepath.Join(tmp, "scripts")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if err := os.Symlink(filepath.Join(tmp, "elsewhere"), filepath.Join(tmp, "real", "configs", "linkdir")); err != nil {
		t.Fatal(err)
	}

	got, err := loadCompilerConstants(filepath.Join(tmp, "scripts"))
	if err != nil {
		t.Fatal(err)
	}
	if got["inroot"] != "1" {
		t.Errorf("constants through a symlinked root: got %v, want inroot=1", got)
	}
	if _, ok := got["behindlink"]; ok {
		t.Errorf("a linked directory inside the tree was entered: %v", got)
	}

	ordered, err := loadCompilerConstantsOrdered(filepath.Join(tmp, "scripts"))
	if err != nil {
		t.Fatal(err)
	}
	if len(ordered) != 1 {
		t.Errorf("ordered constants through a symlinked root: got %v, want the one under the root", ordered)
	}
}
