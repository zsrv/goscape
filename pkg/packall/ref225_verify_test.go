package packall

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/zsrv/goscape/pkg/pack"
)

// TestPackAll_Ref225ContentPassesDefaultVerify packs the content tree
// Engine-TS pins at this revision under the TS default settings
// (pack.DefaultVerify(): BUILD_VERIFY, BUILD_VERIFY_FOLDER and
// BUILD_VERIFY_PACK all on) and expects it to pass every check — the eight
// client config checksums, the interface checksum, the pack-id checks, the
// folder rule and the texture check — as it does with the pinned TS packer.
// The two verified client archives must also come out byte-identical to the
// reference pack.
//
// Reference-gated: GOSCAPE_REF225_DIR names the engine directory, with the
// content checkout beside it (../content, Engine-TS's BUILD_SRC_DIR default)
// and its packed cache under data/pack. The content tree is not written to:
// the test packs a view of it in which only pack/ — the one directory the
// packer saves into — is a copy.
func TestPackAll_Ref225ContentPassesDefaultVerify(t *testing.T) {
	ref := os.Getenv("GOSCAPE_REF225_DIR")
	if ref == "" {
		t.Skip("GOSCAPE_REF225_DIR not set")
	}
	content := filepath.Join(filepath.Dir(filepath.Clean(ref)), "content")
	entries, err := os.ReadDir(content)
	if err != nil {
		t.Skipf("reference content unavailable: %v", err)
	}

	src := t.TempDir()
	for _, e := range entries {
		from, to := filepath.Join(content, e.Name()), filepath.Join(src, e.Name())
		if e.Name() != "pack" {
			if err := os.Symlink(from, to); err != nil {
				t.Fatal(err)
			}
			continue
		}
		if err := os.CopyFS(to, os.DirFS(from)); err != nil {
			t.Fatal(err)
		}
	}

	pack.ClearFsCache()
	out := t.TempDir()
	if err := PackAll(src, out, out, pack.DefaultVerify()); err != nil {
		t.Fatalf("the pinned content does not pack under the TS defaults: %v", err)
	}
	for _, name := range []string{"client/config", "client/interface"} {
		got, err := os.ReadFile(filepath.Join(out, name))
		if err != nil {
			t.Fatal(err)
		}
		want, err := os.ReadFile(filepath.Join(ref, "data", "pack", name))
		if err != nil {
			t.Skipf("reference pack unavailable: %v", err)
		}
		if !bytes.Equal(got, want) {
			t.Errorf("%s differs from the reference pack (%d bytes, want %d)", name, len(got), len(want))
		}
	}
}
