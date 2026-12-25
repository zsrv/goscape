// Package checksum implements the cache checksum debug tool.
//
// TS source: tools/unpack/checksum.ts @ d27dc320.
package checksum

import (
	"fmt"
	"io"
	"path/filepath"

	"github.com/zsrv/goscape/pkg/io/filestream"
	"github.com/zsrv/goscape/pkg/io/jagfile"
	"github.com/zsrv/goscape/pkg/io/packet"
)

// Run mirrors tools/unpack/checksum.ts: prints the CRC of the title, config,
// interface, media, wordenc and synth jags and of each of their members, and
// extracts each member to <cacheDir>/<jag>/<name>. The version list and the
// textures are not among them, in TS either.
//
// cacheDir is the FileStream root (contains main_file_cache.dat/idx*).
// out receives "<jagName> <signedInt32CRC>\n" for a jag and one line per
// member: "<jagName> <name> <signedInt32CRC>\n".
// Members are extracted to <cacheDir>/<jagName>/<name> (mkdir as needed).
//
// The CRC is printed as a signed int32 to match JavaScript's bitwise-NOT
// semantics: Packet.getcrc returns `~crc` which TypeScript/JS implicitly
// coerces to a signed 32-bit integer when printed via console.log.
func Run(cacheDir string, out io.Writer) error {
	// TS checksum.ts:5: const cache = new FileStream('data/unpack')
	// ctor signature: (dir, createNew=false, readOnly=false)
	cache, err := filestream.New(cacheDir, false, false)
	if err != nil {
		return fmt.Errorf("checksum: open cache: %w", err)
	}
	defer cache.Close()

	type jagSpec struct {
		name    string
		archive int
		file    int
	}

	// TS checksum.ts:19-24: six printCrcs calls
	specs := []jagSpec{
		{"title", 0, 1},
		{"config", 0, 2},
		{"interface", 0, 3},
		{"media", 0, 4},
		{"wordenc", 0, 7},
		{"synth", 0, 8},
	}

	for _, s := range specs {
		raw := cache.Read(s.archive, s.file, false)
		if raw == nil {
			return fmt.Errorf("Run: cache.Read(%d, %d) returned nil for %q", s.archive, s.file, s.name)
		}
		// TS checksum.ts:8: console.log(jagName, Packet.getcrc(src, 0, src.length))
		fmt.Fprintf(out, "%s %d\n", s.name, int32(packet.GetCRC(raw, 0, len(raw))))

		jag, err := jagfile.NewJagfile(packet.NewPacket(raw))
		if err != nil {
			return fmt.Errorf("Run: parse %q jagfile: %w", s.name, err)
		}
		if err := printCrcs(s.name, jag, cacheDir, out); err != nil {
			return err
		}
	}
	return nil
}

// printCrcs mirrors the loop of the local printCrcs in checksum.ts (lines 7-17).
// For each member in jagfile directory order it prints
// "<jagName> <name> <signedInt32CRC>" and saves the member bytes to
// <cacheDir>/<jagName>/<name>.
//
// TS checksum.ts:11-16:
//
//	for (const name of jag.fileName)
//	    const file = jag.read(name)!
//	    console.log(jagName, name, Packet.getcrc(file.data, 0, file.length))
//	    file.save(`data/unpack/${jagName}/${name}`, file.length)
func printCrcs(jagName string, jag *jagfile.Jagfile, cacheDir string, out io.Writer) error {
	for i, name := range jag.FileName {
		if name == "" {
			// Skip entries whose name hash is not in knownNames (unresolved).
			// jag.FileName is sized to FileCount; unresolved entries are "".
			_ = i
			continue
		}

		pkt, err := jag.Read(name)
		if err != nil {
			return fmt.Errorf("printCrcs %q read %q: %w", jagName, name, err)
		}

		// CRC printed as signed int32 — mirrors JS console.log(Packet.getcrc(...))
		// which returns ~crc (bitwise NOT), yielding a signed int32.
		crc := int32(packet.GetCRC(pkt.Data, 0, len(pkt.Data)))

		// TS checksum.ts:13: console.log(jagName, name, Packet.getcrc(...))
		fmt.Fprintf(out, "%s %s %d\n", jagName, name, crc)

		// TS checksum.ts:15: file.save(`data/unpack/${jagName}/${name}`, file.length)
		savePath := filepath.Join(cacheDir, jagName, name)
		if err := pkt.Save(savePath, len(pkt.Data), 0); err != nil {
			return fmt.Errorf("printCrcs %q save %q: %w", jagName, name, err)
		}
	}
	return nil
}
