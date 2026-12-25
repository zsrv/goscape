package audio

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zsrv/goscape/pkg/io/jagfile"
	"github.com/zsrv/goscape/pkg/pack"
)

func TestPackSound_BytePinned(t *testing.T) {
	tmp := t.TempDir()
	src := filepath.Join(tmp, "src")
	synthDir := filepath.Join(src, "synth")
	packDir := filepath.Join(src, "pack")
	if err := os.MkdirAll(synthDir, 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	if err := os.MkdirAll(packDir, 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}

	if err := os.WriteFile(filepath.Join(synthDir, "a.synth"), []byte{1, 2}, 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	if err := os.WriteFile(filepath.Join(synthDir, "b.synth"), []byte{3, 4, 5}, 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	if err := os.WriteFile(filepath.Join(packDir, "synth.pack"), []byte("0=a\n1=b\n"), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	if err := os.WriteFile(filepath.Join(packDir, "synth.order"), []byte("0\n1\n"), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	reg := &pack.Registry{SrcDir: src, Verify: pack.NoVerify()}
	if _, err := reg.EnsureSynth(); err != nil {
		t.Fatalf("EnsureSynth: %v", err)
	}

	outDir := filepath.Join(tmp, "out")
	if err := PackSound(reg, src, outDir); err != nil {
		t.Fatalf("PackSound: %v", err)
	}

	jag, err := jagfile.LoadJagfile(filepath.Join(outDir, "client", "sounds"))
	if err != nil {
		t.Fatalf("LoadJagfile: %v", err)
	}
	soundsDat, err := jag.Read("sounds.dat")
	if err != nil {
		t.Fatalf("Read sounds.dat: %v", err)
	}
	want := []byte{0, 0, 1, 2, 0, 1, 3, 4, 5, 0xff, 0xff}
	got := make([]byte, soundsDat.Length())
	soundsDat.GData(got, soundsDat.Length())
	if string(got) != string(want) {
		t.Errorf("sounds.dat = %v, want %v", got, want)
	}
}

// TestPackSound_VerifyRejectsForeignArchive: under build.verify, which a
// Registry's zero Verify has on, an archive other than the original one fails
// the pack. TS packSounds, tools/pack/media/Client.ts @ba0a2ae0.
func TestPackSound_VerifyRejectsForeignArchive(t *testing.T) {
	tmp := t.TempDir()
	src := filepath.Join(tmp, "src")
	_ = os.MkdirAll(filepath.Join(src, "synth"), 0o755)
	_ = os.MkdirAll(filepath.Join(src, "pack"), 0o755)
	_ = os.WriteFile(filepath.Join(src, "pack", "synth.order"), []byte(""), 0o644)

	err := PackSound(&pack.Registry{SrcDir: src}, src, filepath.Join(tmp, "out"))
	if !errors.Is(err, pack.ErrVerify) || !strings.Contains(err.Error(), "sounds checksum mismatch!") {
		t.Fatalf("PackSound(build.verify on) = %v, want the TS checksum error as a pack.ErrVerify", err)
	}

	reg := &pack.Registry{SrcDir: src, Verify: pack.Verify{SkipBuild: true}}
	if err := PackSound(reg, src, filepath.Join(tmp, "out")); err != nil {
		t.Fatalf("PackSound(build.verify off) = %v, want nil", err)
	}
}
