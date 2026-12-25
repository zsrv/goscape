// Package graphics ports tools/pack/graphics/pack.ts at Engine-TS 9aadcec4
// (rev-244): per-file gzip cache archives for models and animation sets.
//
// Rev-244 replaces the 225 Jagfile aggregation (21 named streams written to
// client/models) with direct per-file gzip writes into a FileStream cache.
// The 225 packBaseStreams / packAnimStreams / packModelStreams helpers and the
// shouldBuildFileAny gate are all deleted upstream; this port follows suit.
package graphics

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/zsrv/goscape/pkg/io/filestream"
	"github.com/zsrv/goscape/pkg/io/gziputil"
	"github.com/zsrv/goscape/pkg/pack"
)

// Pack ports TS tools/pack/graphics/pack.ts:packClientGraphics at rev-244.
//
// For each <srcDir>/models/*.ob2 (lexical order via pack.ListFilesExt):
//   - id = ModelPack.getByName(basename sans ".ob2")
//   - data = file bytes; if len > 0: cache.Write(1, id, CompressGz(data), 1)
//
// For each <srcDir>/models/*.anim (lexical order):
//   - id = AnimSetPack.getByName(basename sans ".anim")
//   - data = file bytes; if len > 0: cache.Write(2, id, CompressGz(data), 1)
//
// cache is required for the write path. When nil the stage is a no-op (the
// cache is the only output at 244; there is no file fallback). Callers in
// pkg/packall pass nil until T15 wires the real FileStream handle.
//
// TS source: tools/pack/graphics/pack.ts:11-41 @ 9aadcec4 (rev-244).
func Pack(reg *pack.Registry, srcDir string, cache *filestream.FileStream) error {
	if cache == nil {
		// T15 comment: nil cache means real FileStream not yet wired; no-op.
		return nil
	}

	modelPack, err := reg.EnsureModel()
	if err != nil {
		return err
	}
	animSetPack, err := reg.EnsureAnimSet()
	if err != nil {
		return err
	}

	modelsSrc := filepath.Join(srcDir, "models")

	// TS line 12-19: pack .ob2 files → archive 1.
	ob2Files := pack.ListFilesExt(modelsSrc, ".ob2")
	for _, file := range ob2Files {
		base := filepath.Base(file)
		name := strings.TrimSuffix(base, ".ob2")
		id := modelPack.GetByName(name)
		data, err := os.ReadFile(file)
		if err != nil {
			return fmt.Errorf("graphics.Pack: read %q: %w", file, err)
		}
		// TS graphics/pack.ts:46-58: an empty source file is still written, as
		// an empty payload (cache.write appends the 2-byte version trailer),
		// so the id exists in the cache and is not reported as missing.
		packed := []byte{}
		if len(data) > 0 {
			packed = gziputil.CompressGz(data, 0, len(data))
		}
		if packed != nil {
			cache.Write(1, id, packed, 1)
		}
	}

	// TS line 32-40: pack .anim files → archive 2.
	animFiles := pack.ListFilesExt(modelsSrc, ".anim")
	for _, file := range animFiles {
		base := filepath.Base(file)
		name := strings.TrimSuffix(base, ".anim")
		id := animSetPack.GetByName(name)
		data, err := os.ReadFile(file)
		if err != nil {
			return fmt.Errorf("graphics.Pack: read %q: %w", file, err)
		}
		// TS graphics/pack.ts:83-95: an empty source file is still written, as
		// an empty payload (cache.write appends the 2-byte version trailer),
		// so the id exists in the cache and is not reported as missing.
		packed := []byte{}
		if len(data) > 0 {
			packed = gziputil.CompressGz(data, 0, len(data))
		}
		if packed != nil {
			cache.Write(2, id, packed, 1)
		}
	}

	return nil
}
