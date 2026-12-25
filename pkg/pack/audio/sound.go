// Package audio ports the client-stage audio packers from
// tools/pack/sound/pack.ts and tools/pack/midi/pack.ts.
package audio

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/zsrv/goscape/pkg/io/jagfile"
	"github.com/zsrv/goscape/pkg/io/packet"
	"github.com/zsrv/goscape/pkg/pack"
)

// The sounds' build-verify checksum is pack.SoundCRCMagic: it is of the saved
// file, not of the packet before it is saved.

// PackSound ports packSounds of tools/pack/media/Client.ts (@ba0a2ae0).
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
// match pack.SoundCRCMagic or the pack fails.
func PackSound(reg *pack.Registry, srcDir, outDir string) error {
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

	jag.Write("sounds.dat", out)

	clientOut := filepath.Join(outDir, "client", "sounds")
	if err := os.MkdirAll(filepath.Dir(clientOut), 0o755); err != nil {
		return err
	}
	if err := jag.Save(clientOut); err != nil {
		return err
	}

	// build.verify checks the saved file (tools/pack/media/Client.ts
	// packSounds @ba0a2ae0).
	data, err := os.ReadFile(clientOut)
	if err != nil {
		return fmt.Errorf("PackSound: read client/sounds: %w", err)
	}
	return pack.VerifyChecksum(reg.Verify, "sounds", data, pack.SoundCRCMagic)
}
