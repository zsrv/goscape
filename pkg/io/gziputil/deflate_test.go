package gziputil

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/zsrv/goscape/pkg/io/filestream"
)

// TestCompressGz_Caches compresses every file of a whole game cache again and
// compares: the one that Engine-TS has packed (GOSCAPE_REF_DIR), and one from
// the time (GOSCAPE_ORIG_CACHE_DIR), which was made with the same zlib.
func TestCompressGz_Caches(t *testing.T) {
	for name, dir := range map[string]string{
		"packed by Engine-TS": os.Getenv("GOSCAPE_REF_DIR"),
		"original":            os.Getenv("GOSCAPE_ORIG_CACHE_DIR"),
	} {
		t.Run(name, func(t *testing.T) {
			if dir == "" {
				t.Skip("GOSCAPE_REF_DIR or GOSCAPE_ORIG_CACHE_DIR not set")
			}
			if name == "packed by Engine-TS" {
				dir = filepath.Join(dir, "data", "pack")
			}
			compressAgain(t, dir)
		})
	}
}

func compressAgain(t *testing.T, dir string) {
	cache, err := filestream.New(dir, false, true)
	if err != nil {
		t.Fatal(err)
	}
	defer cache.Close()

	files, wrong := 0, 0
	for archive := 1; archive <= 4; archive++ { // models, animations, music, maps
		for file := range cache.Count(archive) {
			member := cache.Read(archive, file, false)
			if len(member) < 2 {
				continue
			}
			want := member[:len(member)-2] // what follows is its version
			raw := DecompressGz(want, 0, len(want))
			if raw == nil {
				t.Errorf("archive %d, file %d is not compressed", archive, file)
				continue
			}
			files++
			if got := CompressGz(raw, 0, len(raw)); !bytes.Equal(got, want) {
				if wrong++; wrong <= 10 {
					t.Errorf("archive %d, file %d: %d bytes become %d, want %d", archive, file, len(raw), len(got), len(want))
				}
			}
		}
	}
	if files == 0 {
		t.Fatal("there is nothing in this cache")
	}
	t.Logf("%d files, %d not the same", files, wrong)
}

// TestCompressGz_StoredMember pins a tiny (1-byte) member from the original
// cache (idx4/file1).  A 1-byte input is too short for any match, so this
// exercises the stored/static block tail path and the gzip wrapper.  Pinned
// hard-coded so the port keeps fast regression coverage without the cache.
func TestCompressGz_StoredMember(t *testing.T) {
	raw := []byte{0x00}
	want := []byte{
		0x1f, 0x8b, 0x08, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
		0x63, 0x00, 0x00, 0x8d, 0xef, 0x02, 0xd2, 0x01, 0x00, 0x00, 0x00,
	}
	got := CompressGz(raw, 0, len(raw))
	if !bytes.Equal(got, want) {
		t.Fatalf("stored member: got % x\nwant % x", got, want)
	}
}

// TestCompressGz_DynMember pins a real 383-byte model member (idx1/file1864)
// from the original cache.  It compresses to a 251-byte dynamic-Huffman gzip
// stream with back-references, exercising longest_match, the rolling hash,
// lazy matching, and dynamic-tree emission end-to-end.
func TestCompressGz_DynMember(t *testing.T) {
	raw := szDynMemberRaw
	want := szDynMemberGz
	got := CompressGz(raw, 0, len(raw))
	if !bytes.Equal(got, want) {
		fd := -1
		for i := 0; i < min(len(got), len(want)); i++ {
			if got[i] != want[i] {
				fd = i
				break
			}
		}
		t.Fatalf("dyn member: len got=%d want=%d firstdiff@%d", len(got), len(want), fd)
	}
}
