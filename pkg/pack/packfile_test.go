package pack

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestNewPackFileMissingNoError(t *testing.T) {
	dir := t.TempDir()
	ClearFsCache()
	pf, err := NewPackFile(dir, "ghost", nil)
	if err != nil {
		t.Fatal(err)
	}
	if pf.Size() != 0 {
		t.Fatalf("expected empty, size=%d", pf.Size())
	}
}

func TestPackFileLoadValid(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "pack"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "pack", "obj.pack"),
		[]byte("0=coins\n1=bronze_dagger\n2=oak_log\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	ClearFsCache()
	pf, err := NewPackFile(dir, "obj", nil)
	if err != nil {
		t.Fatal(err)
	}
	if pf.Size() != 3 {
		t.Fatalf("size=%d, want 3", pf.Size())
	}
	if pf.GetByID(1) != "bronze_dagger" {
		t.Fatalf("GetByID(1)=%q", pf.GetByID(1))
	}
	if pf.GetByName("coins") != 0 {
		t.Fatalf("GetByName(coins)=%d", pf.GetByName("coins"))
	}
	if pf.Max != 3 {
		t.Fatalf("Max=%d, want 3", pf.Max)
	}
}

func TestPackFileLoadGapMax(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "pack"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "pack", "x.pack"),
		[]byte("0=a\n5=b\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	ClearFsCache()
	pf, err := NewPackFile(dir, "x", nil)
	if err != nil {
		t.Fatal(err)
	}
	if pf.Max != 6 {
		t.Fatalf("Max=%d, want 6 (max id + 1)", pf.Max)
	}
}

func TestPackFileLoadEmptyNameErrors(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "pack"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "pack", "x.pack"),
		[]byte("0=ok\n1=\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	ClearFsCache()
	_, err := NewPackFile(dir, "x", nil)
	if err == nil {
		t.Fatal("expected error")
	}
	msg := err.Error()
	if !strings.Contains(msg, "empty name") {
		t.Fatalf("expected error to mention 'empty name', got: %v", err)
	}
	if !strings.Contains(msg, "x.pack:2") {
		t.Fatalf("expected error to name x.pack:2, got: %v", err)
	}
}

func TestPackFileRefreshNamesAsymmetry(t *testing.T) {
	// Pin TS PackFileBase.ts:refreshNames behavior (spec §3.7):
	// RefreshNames rebuilds Names + Max from Pack but does NOT rebuild
	// NameToID. NameToID is maintained incrementally by Register/Delete.
	pf := &PackFile{
		Pack:     map[int]string{},
		Names:    map[string]struct{}{},
		NameToID: map[string]int{},
	}
	pf.Register(0, "alpha")
	pf.Register(1, "beta")
	// Manually corrupt NameToID to verify RefreshNames does NOT fix it.
	pf.NameToID["stale"] = 99
	pf.RefreshNames()
	if _, ok := pf.NameToID["stale"]; !ok {
		t.Fatal("RefreshNames must NOT touch NameToID (TS parity)")
	}
	if _, ok := pf.Names["alpha"]; !ok {
		t.Fatal("Names should contain alpha after RefreshNames")
	}
	if pf.Max != 2 {
		t.Fatalf("Max=%d, want 2", pf.Max)
	}
}

func TestPackFileClearEmpties(t *testing.T) {
	pf := &PackFile{
		Pack:     map[int]string{},
		Names:    map[string]struct{}{},
		NameToID: map[string]int{},
	}
	pf.Register(0, "alpha")
	pf.RefreshNames()
	pf.Clear()
	if len(pf.Pack) != 0 || len(pf.Names) != 0 || len(pf.NameToID) != 0 || pf.Max != 0 {
		t.Fatalf("Clear left state: pack=%v names=%v nameToId=%v max=%d",
			pf.Pack, pf.Names, pf.NameToID, pf.Max)
	}
}

func TestPackFileSaveRoundTrip(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "pack"), 0o755); err != nil {
		t.Fatal(err)
	}
	original := []byte("0=alpha\n2=gamma\n5=epsilon\n")
	if err := os.WriteFile(filepath.Join(dir, "pack", "y.pack"), original, 0o644); err != nil {
		t.Fatal(err)
	}
	ClearFsCache()
	pf, err := NewPackFile(dir, "y", nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := pf.Save(); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(dir, "pack", "y.pack"))
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, original) {
		t.Fatalf("round-trip mismatch:\nwant %q\ngot  %q", original, got)
	}
}

func TestPackFileSaveCreatesPackDir(t *testing.T) {
	dir := t.TempDir()
	ClearFsCache()
	pf, err := NewPackFile(dir, "z", nil)
	if err != nil {
		t.Fatal(err)
	}
	pf.Register(0, "hello")
	pf.RefreshNames()
	if err := pf.Save(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "pack", "z.pack")); err != nil {
		t.Fatalf("expected pack dir created: %v", err)
	}
}

func TestPackFileValidatorRunsOnReload(t *testing.T) {
	called := 0
	validator := func(pf *PackFile) error {
		called++
		pf.Register(7, "from_validator")
		pf.RefreshNames()
		return nil
	}
	pf, err := NewPackFile(t.TempDir(), "v", validator)
	if err != nil {
		t.Fatal(err)
	}
	if called != 1 {
		t.Fatalf("validator called %d times, want 1", called)
	}
	if pf.GetByID(7) != "from_validator" {
		t.Fatalf("validator did not populate: %v", pf.Pack)
	}
}

func TestPackFileValidatorErrorSurfaces(t *testing.T) {
	wantErr := errors.New("boom")
	_, err := NewPackFile(t.TempDir(), "v", func(*PackFile) error { return wantErr })
	if !errors.Is(err, wantErr) {
		t.Fatalf("got %v, want %v", err, wantErr)
	}
}

func TestPackFileDeleteRefreshesNames(t *testing.T) {
	pf := &PackFile{
		Pack:     map[int]string{},
		Names:    map[string]struct{}{},
		NameToID: map[string]int{},
	}
	pf.Register(0, "alpha")
	pf.Register(1, "beta")
	pf.RefreshNames()
	pf.Delete(0)
	if pf.GetByID(0) != "" {
		t.Fatal("Delete(0) did not remove from Pack")
	}
	if _, ok := pf.NameToID["alpha"]; ok {
		t.Fatal("Delete(0) did not remove alpha from NameToID")
	}
	if _, ok := pf.Names["alpha"]; ok {
		t.Fatal("Delete(0) did not run RefreshNames (alpha still in Names)")
	}
}

func TestPackFileDeleteByName(t *testing.T) {
	pf := &PackFile{
		Pack:     map[int]string{},
		Names:    map[string]struct{}{},
		NameToID: map[string]int{},
	}
	pf.Register(0, "alpha")
	pf.RefreshNames()
	pf.DeleteByName("alpha")
	if pf.Size() != 0 {
		t.Fatalf("expected empty after DeleteByName, size=%d", pf.Size())
	}
}

func TestPackFileGetByNameMissingReturnsMinusOne(t *testing.T) {
	pf := &PackFile{
		Pack:     map[int]string{},
		Names:    map[string]struct{}{},
		NameToID: map[string]int{},
	}
	if id := pf.GetByName("nope"); id != -1 {
		t.Fatalf("got %d, want -1", id)
	}
}

func TestPackFileGetByIDMissingReturnsEmpty(t *testing.T) {
	pf := &PackFile{
		Pack:     map[int]string{},
		Names:    map[string]struct{}{},
		NameToID: map[string]int{},
	}
	if s := pf.GetByID(42); s != "" {
		t.Fatalf("got %q, want empty", s)
	}
}

// validatorFixture writes a pack file plus source files and returns the
// source root.
func validatorFixture(t *testing.T, packType, packContent string, files ...string) string {
	t.Helper()
	srcDir := t.TempDir()
	writeFile(t, filepath.Join(srcDir, "pack", packType+".pack"), packContent)
	for _, f := range files {
		writeFile(t, filepath.Join(srcDir, f), "")
	}
	ClearFsCache()
	return srcDir
}

// TestRegistry_FilesPackMissingIDLine pins validateFilesPack
// (PackFile.ts:11-44 @e1dea19f): a source file with no id line fails the pack for the
// verified families, with the TS message.
func TestRegistry_FilesPackMissingIDLine(t *testing.T) {
	for _, tc := range []struct {
		packType string
		ensure   func(*Registry) (*PackFile, error)
		file     string
	}{
		{"model", (*Registry).EnsureModel, "models/sub/extra.ob2"},
		{"synth", (*Registry).EnsureSynth, "synth/a/extra.synth"},
	} {
		srcDir := validatorFixture(t, tc.packType, "0=known\n", tc.file)
		_, err := tc.ensure(NewPackRegistry(srcDir, NoVerify()))
		want := tc.packType + ": extra is missing an ID line, you may need to edit " + srcDir + "/pack/" + tc.packType + ".pack"
		if err == nil || err.Error() != want {
			t.Errorf("%s: err = %v, want %q", tc.file, err, want)
		}
	}
}

// TestRegistry_FilesPackUnverifiedFamilies pins verify=false for anim and
// base (PackFile.ts:192,193 @e1dea19f): unlisted sources are accepted.
func TestRegistry_FilesPackUnverifiedFamilies(t *testing.T) {
	for _, tc := range []struct {
		packType string
		ensure   func(*Registry) (*PackFile, error)
		file     string
	}{
		{"anim", (*Registry).EnsureAnim, "models/extra.frame"},
		{"base", (*Registry).EnsureBase, "models/extra.base"},
	} {
		srcDir := validatorFixture(t, tc.packType, "0=known\n", tc.file)
		pf, err := tc.ensure(NewPackRegistry(srcDir, NoVerify()))
		if err != nil || pf.GetByName("known") != 0 {
			t.Errorf("%s: pf=%v err=%v, want the pack loaded without error", tc.packType, pf, err)
		}
	}
}

// TestRegistry_FilesPackWithoutValidation pins that a plain Registry (the
// TS unpack tools' validator-less `new PackFile('model')`) does not
// validate sources.
func TestRegistry_FilesPackWithoutValidation(t *testing.T) {
	srcDir := validatorFixture(t, "model", "0=known\n", "models/extra.ob2")
	if _, err := (&Registry{SrcDir: srcDir}).EnsureModel(); err != nil {
		t.Fatalf("EnsureModel on a plain Registry: %v", err)
	}
}

// TestRegistry_ImagePack pins validateImagePack (PackFile.ts:46-76
// @e1dea19f): files under a `meta` directory need no id line but count as
// present on disk, and — under BUILD_VERIFY_PACK, the TS default — a pack
// name with no file is rejected.
func TestRegistry_ImagePack(t *testing.T) {
	srcDir := validatorFixture(t, "texture", "0=door\n1=tiled\n",
		"textures/door.png", "textures/meta/tiled.png", "textures/meta/unlisted.png")
	if _, err := NewPackRegistry(srcDir, NoVerify()).EnsureTexture(); err != nil {
		t.Fatalf("EnsureTexture: %v", err)
	}

	srcDir = validatorFixture(t, "texture", "0=door\n", "textures/door.png", "textures/extra.png")
	_, err := NewPackRegistry(srcDir, NoVerify()).EnsureTexture()
	want := "texture: extra is missing an ID line, you may need to edit " + srcDir + "/pack/texture.pack"
	if err == nil || err.Error() != want {
		t.Errorf("unlisted file: err = %v, want %q", err, want)
	}

	srcDir = validatorFixture(t, "texture", "0=door\n1=gone\n2=also_gone\n", "textures/door.png")
	_, err = NewPackRegistry(srcDir, DefaultVerify()).EnsureTexture()
	want = "texture: gone was not found on your disk, you may need to edit " + srcDir + "/pack/texture.pack"
	if err == nil || err.Error() != want {
		t.Errorf("orphan name: err = %v, want %q", err, want)
	}
	if !errors.Is(err, ErrVerify) {
		t.Errorf("orphan name: the error is not an ErrVerify: %v", err)
	}
}

// TestRegistry_ImagePackVerifyPackOff: the reverse check is the one
// BUILD_VERIFY_PACK switches (PackFile.ts:67-73 @e1dea19f). With it off a
// pack name with no file is accepted; the forward check (a file with no id
// line) is not a setting and still fails. goscape ran the reverse check
// unconditionally.
func TestRegistry_ImagePackVerifyPackOff(t *testing.T) {
	srcDir := validatorFixture(t, "texture", "0=door\n1=gone\n", "textures/door.png")
	pf, err := NewPackRegistry(srcDir, Verify{SkipPack: true}).EnsureTexture()
	if err != nil {
		t.Fatalf("EnsureTexture with BUILD_VERIFY_PACK off: %v", err)
	}
	if pf.GetByName("gone") != 1 {
		t.Errorf("the orphan id line was dropped: %v", pf.Pack)
	}
	// The other two settings do not switch it off.
	if _, err := NewPackRegistry(srcDir, Verify{SkipBuild: true, SkipFolder: true}).EnsureTexture(); !errors.Is(err, ErrVerify) {
		t.Errorf("BUILD_VERIFY and BUILD_VERIFY_FOLDER off: err = %v, want the not-found-on-disk ErrVerify", err)
	}

	srcDir = validatorFixture(t, "texture", "0=door\n", "textures/door.png", "textures/extra.png")
	_, err = NewPackRegistry(srcDir, NoVerify()).EnsureTexture()
	if err == nil || !strings.Contains(err.Error(), "texture: extra is missing an ID line") || errors.Is(err, ErrVerify) {
		t.Errorf("unlisted file with everything off: err = %v, want the plain missing-ID error", err)
	}
}

// TestRegistry_ValidatorSavesCanonicalPack pins the trailing pack.save()
// (PackFile.ts:43,75): a validated pack is rewritten in canonical form,
// and an already-canonical file is left untouched (writeFileIfChanged).
func TestRegistry_ValidatorSavesCanonicalPack(t *testing.T) {
	srcDir := validatorFixture(t, "model", "# comment\r\n2=b\r\n0=a\r\n")
	path := filepath.Join(srcDir, "pack", "model.pack")
	if _, err := NewPackRegistry(srcDir, NoVerify()).EnsureModel(); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(path)
	if string(got) != "0=a\n2=b\n" {
		t.Fatalf("pack file = %q, want canonical %q", got, "0=a\n2=b\n")
	}

	old := time.Now().Add(-time.Hour)
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatal(err)
	}
	ClearFsCache()
	if _, err := NewPackRegistry(srcDir, NoVerify()).EnsureModel(); err != nil {
		t.Fatal(err)
	}
	info, _ := os.Stat(path)
	if !info.ModTime().Equal(old) {
		t.Errorf("canonical pack file was rewritten (mtime %v, want %v)", info.ModTime(), old)
	}
}
