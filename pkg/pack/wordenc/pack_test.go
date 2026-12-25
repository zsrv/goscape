package wordenc

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zsrv/goscape/pkg/pack"
)

// The archive comes ready-made: it is copied as it is.
func TestPack_Copies(t *testing.T) {
	blob := []byte{0x01, 0x02, 0x03, 0x04}
	rawDir, outDir := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(rawDir, "wordenc"), blob, 0o644); err != nil {
		t.Fatal(err)
	}
	// A made-up blob cannot have the original's checksum: build.verify off.
	if err := Pack(rawDir, outDir, pack.NoVerify()); err != nil {
		t.Fatalf("Pack: %v", err)
	}
	got, err := os.ReadFile(filepath.Join(outDir, "client", "wordenc"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, blob) {
		t.Errorf("client/wordenc = % x, want % x", got, blob)
	}
}

func TestPack_MissingBlobIsAnError(t *testing.T) {
	if err := Pack(t.TempDir(), t.TempDir(), pack.DefaultVerify()); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("Pack = %v, want a missing file", err)
	}
}

// Under build.verify a blob other than the original one fails the pack and is
// not written. TS packWordenc, tools/pack/media/Client.ts @ba0a2ae0.
func TestPack_VerifyRejectsForeignBlob(t *testing.T) {
	rawDir, outDir := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(rawDir, "wordenc"), []byte{0x01, 0x02, 0x03, 0x04}, 0o644); err != nil {
		t.Fatal(err)
	}
	err := Pack(rawDir, outDir, pack.DefaultVerify())
	if !errors.Is(err, pack.ErrVerify) || !strings.Contains(err.Error(), "wordenc checksum mismatch!") {
		t.Fatalf("Pack = %v, want a checksum mismatch", err)
	}
	if _, err := os.Stat(filepath.Join(outDir, "client", "wordenc")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("client/wordenc: %v, want none", err)
	}
}

// The blob that this repository ships is the original one.
func TestPack_VerifyAcceptsShippedBlob(t *testing.T) {
	rawDir := filepath.Join("..", "..", "..", "data", "raw")
	if err := Pack(rawDir, t.TempDir(), pack.DefaultVerify()); err != nil {
		t.Fatalf("Pack(data/raw): %v", err)
	}
}
