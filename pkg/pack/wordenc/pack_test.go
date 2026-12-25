package wordenc

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zsrv/goscape/pkg/io/filestream"
	"github.com/zsrv/goscape/pkg/pack"
)

// TestPack_WritesToCache pins the rev-244 behaviour: Pack reads the raw
// wordenc blob from <rawDir>/wordenc and writes it to cache(0, 7).
func TestPack_WritesToCache(t *testing.T) {
	// Build a synthetic wordenc blob (any non-empty bytes suffice for
	// the round-trip check; real format is validated by encfilter tests).
	blobBytes := []byte{0x01, 0x02, 0x03, 0x04}

	rawDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(rawDir, "wordenc"), blobBytes, 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	cacheDir := t.TempDir()
	fs, err := filestream.New(cacheDir, true, false)
	if err != nil {
		t.Fatalf("filestream.New: %v", err)
	}
	defer fs.Close()

	// A made-up blob cannot match the pinned checksum: build.verify off.
	if err := Pack(rawDir, fs, pack.NoVerify()); err != nil {
		t.Fatalf("Pack: %v", err)
	}

	if !fs.Has(0, 7) {
		t.Fatal("cache(0,7) has no entry after Pack")
	}
	got := fs.Read(0, 7, false)
	if string(got) != string(blobBytes) {
		t.Errorf("cache(0,7) = %v, want %v", got, blobBytes)
	}
}

// TestPack_NilCache_NoError pins that Pack with a nil cache returns nil
// (file read succeeds, write is skipped).
func TestPack_NilCache_NoError(t *testing.T) {
	rawDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(rawDir, "wordenc"), []byte{0xAB}, 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	if err := Pack(rawDir, nil, pack.NoVerify()); err != nil {
		t.Errorf("Pack(nil cache): %v, want nil", err)
	}
}

// TestPack_MissingBlob_ReturnsError pins that a missing data/raw/wordenc
// blob causes Pack to return an error (fail-fast; no silent no-op).
func TestPack_MissingBlob_ReturnsError(t *testing.T) {
	rawDir := t.TempDir()
	// No wordenc file written.
	if err := Pack(rawDir, nil, pack.DefaultVerify()); err == nil {
		t.Error("Pack(missing blob): want error, got nil")
	}
}

// TestPack_VerifyRejectsForeignBlob pins TS chat/pack.ts:8-11 @1d25566c:
//
//	if (Environment.build.verify && !Packet.checkcrc(packed, 0, packed.length, 1385372455)) {
//	    throw new Error('wordenc checksum mismatch!...');
//	}
//	cache.write(0, 7, packed);
//
// Under the TS default a blob other than the pinned one fails the pack and
// never reaches the cache. goscape used to log the mismatch and write it.
func TestPack_VerifyRejectsForeignBlob(t *testing.T) {
	rawDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(rawDir, "wordenc"), []byte{0x01, 0x02, 0x03, 0x04}, 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	fs, err := filestream.New(t.TempDir(), true, false)
	if err != nil {
		t.Fatalf("filestream.New: %v", err)
	}
	defer fs.Close()

	err = Pack(rawDir, fs, pack.DefaultVerify())
	if !errors.Is(err, pack.ErrVerify) {
		t.Fatalf("Pack(foreign blob, build.verify on) = %v, want a pack.ErrVerify", err)
	}
	if !strings.Contains(err.Error(), "wordenc checksum mismatch!") {
		t.Errorf("error %q does not carry the TS message", err)
	}
	if fs.Has(0, 7) {
		t.Error("cache(0,7) was written although verification failed")
	}

	// build.verify alone decides; the folder and pack settings do not.
	if err := Pack(rawDir, fs, pack.Verify{SkipBuild: true}); err != nil {
		t.Fatalf("Pack(foreign blob, build.verify off) = %v, want nil", err)
	}
	if !fs.Has(0, 7) {
		t.Error("cache(0,7) missing after an unverified pack")
	}
}

// TestPack_VerifyAcceptsShippedBlob pins that the data/raw/wordenc this
// repository ships is the one the checksum is pinned for.
func TestPack_VerifyAcceptsShippedBlob(t *testing.T) {
	rawDir := filepath.Join("..", "..", "..", "data", "raw")
	if _, err := os.Stat(filepath.Join(rawDir, "wordenc")); err != nil {
		t.Skipf("no shipped wordenc blob: %v", err)
	}
	if err := Pack(rawDir, nil, pack.DefaultVerify()); err != nil {
		t.Fatalf("Pack(shipped data/raw/wordenc, build.verify on): %v", err)
	}
}
