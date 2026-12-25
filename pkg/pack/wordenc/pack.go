// Package wordenc ports the client's word filter packer (packWordenc of
// tools/pack/media/Client.ts @ba0a2ae0).
package wordenc

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/zsrv/goscape/pkg/pack"
)

// Pack copies the pre-built archive <rawDir>/wordenc to
// <outDir>/client/wordenc. rawDir is the directory of the engine's own raw
// files, data/raw in TS.
//
// Under `build.verify` it must be the original one (pack.WordencCRCMagic).
func Pack(rawDir, outDir string, verify pack.Verify) error {
	blobPath := filepath.Join(rawDir, "wordenc")
	data, err := os.ReadFile(blobPath)
	if err != nil {
		return fmt.Errorf("wordenc.Pack: read %q: %w", blobPath, err)
	}
	if err := pack.VerifyChecksum(verify, "wordenc", data, pack.WordencCRCMagic); err != nil {
		return err
	}
	dest := filepath.Join(outDir, "client", "wordenc")
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return err
	}
	return os.WriteFile(dest, data, 0o644)
}
