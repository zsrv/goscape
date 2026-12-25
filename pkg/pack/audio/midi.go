// Package audio ports the client-stage audio packers: packSounds of
// tools/pack/media/Client.ts and packMidi of tools/pack/media/Midi.ts.
package audio

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/zsrv/goscape/pkg/io/jagfile"
	"github.com/zsrv/goscape/pkg/midi"
	"github.com/zsrv/goscape/pkg/pack"
)

// PackMidi ports packMidi of tools/pack/media/Midi.ts (@ba0a2ae0).
//
// Every .mid file of <srcDir>/jingles and <srcDir>/songs is packed, in bzip2
// with its length in front, to a file of the same name in
// <outDir>/client/{jingles,songs}, when it is newer than that file or there is
// none. A packed file whose source is gone goes with it.
//
// A content tree without one of the two directories has none of its files.
//
// The list of the tracks' ids and names, <srcDir>/pack/midi.pack, is copied to
// <outDir>/server/midi.pack: TS's world reads it from the content (Midi.ts),
// goscape's runs off the packed cache (pkg/midi).
func PackMidi(srcDir, outDir string) error {
	for _, root := range []string{"jingles", "songs"} {
		if err := packMidiDir(filepath.Join(srcDir, root), filepath.Join(outDir, "client", root)); err != nil {
			return fmt.Errorf("audio.PackMidi: %w", err)
		}
	}
	if err := copyMidiPack(srcDir, outDir); err != nil {
		return fmt.Errorf("audio.PackMidi: %w", err)
	}
	return nil
}

// copyMidiPack copies the track list as it is; without one in the content the
// packed cache has none either.
func copyMidiPack(srcDir, outDir string) error {
	dest := filepath.Join(outDir, filepath.FromSlash(midi.PackFileName))
	list, err := os.ReadFile(filepath.Join(srcDir, "pack", "midi.pack"))
	if errors.Is(err, fs.ErrNotExist) {
		if err := os.Remove(dest); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		return nil
	}
	if err != nil {
		return err
	}
	if old, err := os.ReadFile(dest); err == nil && bytes.Equal(old, list) {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return err
	}
	return os.WriteFile(dest, list, 0o644)
}

func packMidiDir(src, out string) error {
	if err := os.MkdirAll(out, 0o755); err != nil {
		return err
	}
	keep := map[string]bool{}
	for _, file := range pack.ListFilesExt(src, ".mid") {
		name := filepath.Base(file)
		keep[name] = true
		dest := filepath.Join(out, name)
		if !pack.ShouldBuildFile(file, dest) {
			continue
		}
		data, err := os.ReadFile(file)
		if err != nil {
			return err
		}
		packed, err := jagfile.BZip2Compress(data, true, false, 1, 0)
		if err != nil {
			return fmt.Errorf("%s: %w", file, err)
		}
		if err := os.WriteFile(dest, packed, 0o644); err != nil {
			return err
		}
	}

	entries, err := os.ReadDir(out)
	if err != nil {
		return err
	}
	for _, e := range entries {
		if filepath.Ext(e.Name()) != ".mid" || keep[e.Name()] {
			continue
		}
		if err := os.Remove(filepath.Join(out, e.Name())); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	return nil
}
