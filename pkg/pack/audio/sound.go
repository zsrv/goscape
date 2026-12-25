// Package audio ports the client-stage audio packers from
// tools/pack/sound/pack.ts and tools/pack/midi/pack.ts.
package audio

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/zsrv/goscape/pkg/io/filestream"
	"github.com/zsrv/goscape/pkg/io/jagfile"
	"github.com/zsrv/goscape/pkg/io/packet"
	"github.com/zsrv/goscape/pkg/pack"
)

// The sounds' build-verify checksum is pack.SoundCRCMagic: it is of the saved
// file, not of the packet before it is saved.

// PackSound ports TS sound/pack.ts:packClientSound at revision 244.
//
// Reads <srcDir>/synth/*.synth, gates each by reg.Synth.GetByName(),
// emits in <srcDir>/pack/synth.order order as:
//
//	[id u16][synth-bytes...]
//	...
//	[0xffff terminator]
//
// Wraps in a Jagfile saved to <outDir>/client/sounds.
//
// Build-verify: under `build.verify` (reg.Verify) the saved archive must
// match pack.SoundCRCMagic or the pack fails (TS sound/pack.ts:63-66
// @1d25566c).
//
// cache is an optional *filestream.FileStream. When non-nil, the packed
// client/sounds jagfile bytes are written to cache.Write(0, 8, data, 0),
// mirroring TS: `cache.write(0, 8, fs.readFileSync('data/pack/client/sounds'))`.
func PackSound(reg *pack.Registry, srcDir, outDir string, cache *filestream.FileStream) error {
	synthPack, err := reg.EnsureSynth()
	if err != nil {
		return err
	}

	order := pack.LoadOrder(filepath.Join(srcDir, "pack", "synth.order"))
	files := pack.ListFilesExt(filepath.Join(srcDir, "synth"), ".synth")
	nameToFile := map[string]string{}
	for _, file := range files {
		name := strings.TrimSuffix(filepath.Base(file), filepath.Ext(file))
		if synthPack.GetByName(name) == -1 {
			continue
		}
		nameToFile[name] = file
	}

	jag := jagfile.NewEmptyJagfile(false)
	out := packet.Alloc(5)
	defer out.Release()

	for _, id := range order {
		name := synthPack.GetByID(id)
		if name == "" {
			continue
		}
		file, ok := nameToFile[name]
		if !ok {
			continue
		}
		out.P2(uint16(id))
		data, err := os.ReadFile(file)
		if err != nil {
			return err
		}
		out.PData(data)
	}
	out.P2(0xffff) // TS out.p2(-1) terminator

	// Build-verify: TS sound/pack.ts:47-49 at 9aadcec4.
	// The synth CRC gate moved to the saved file bytes at the cache-write site
	// below (TS sound/pack.ts:63-68 @1d25566c). It used to run here against
	// the pre-save out packet with magic 2127412105.

	jag.Write("sounds.dat", out)

	clientOut := filepath.Join(outDir, "client", "sounds")
	if err := os.MkdirAll(filepath.Dir(clientOut), 0o755); err != nil {
		return err
	}
	if err := jag.Save(clientOut); err != nil {
		return err
	}

	// build.verify checks the saved file (tools/pack/media/Client.ts
	// packSounds @8a984057).
	data, err := os.ReadFile(clientOut)
	if err != nil {
		return fmt.Errorf("PackSound: read client/sounds: %w", err)
	}
	if err := pack.VerifyChecksum(reg.Verify, "sounds", data, pack.SoundCRCMagic); err != nil {
		return err
	}
	if cache != nil {
		cache.Write(0, 8, data, 0)
	}
	return nil
}
