// Package wordenc ports the TS client-wordenc packer
// (tools/pack/chat/pack.ts@9aadcec4) to Go.
//
// Rev-244: the four-txt builder was removed in favour of a direct blob
// pass-through. packClientWordenc now reads the pre-built Jagfile from
// data/raw/wordenc and writes it to cache archive 0 file 7.
package wordenc

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/zsrv/goscape/pkg/pack"

	"github.com/zsrv/goscape/pkg/io/filestream"
)

// Pack ports TS tools/pack/chat/pack.ts:packClientWordenc at revision 244.
//
// Reads the pre-built wordenc Jagfile from <rawDir>/wordenc and writes it to
// cache archive 0 file 7. This mirrors the TS replacement of the four-txt
// builder with: `cache.write(0, 7, fs.readFileSync('data/raw/wordenc'))`.
//
// rawDir is the directory containing the engine-owned raw blobs. It mirrors
// the TS hardcoded 'data/raw' relative path; callers in pkg/packall pass
// "data/raw" (the project-root-relative location), which matches the TS
// convention. Tests may supply a custom rawDir pointing to a fixture.
//
// verify is the TS build.verify* settings: under `build.verify` the blob must
// match pack.WordencCRCMagic or the pack fails (chat/pack.ts:8-11 @1d25566c,
// new at 8139461a).
//
// cache is an optional *filestream.FileStream. When nil the blob is read and
// verified but the cache.Write is skipped.
func Pack(rawDir string, cache *filestream.FileStream, verify pack.Verify) error {
	blobPath := filepath.Join(rawDir, "wordenc")
	data, err := os.ReadFile(blobPath)
	if err != nil {
		return fmt.Errorf("wordenc.Pack: read %q: %w", blobPath, err)
	}
	if err := pack.VerifyChecksum(verify, "wordenc", data, pack.WordencCRCMagic); err != nil {
		return err
	}
	if cache != nil {
		cache.Write(0, 7, data, 0)
	}
	return nil
}
