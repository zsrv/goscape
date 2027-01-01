// Package maps ports tools/pack/map/Pack.js's packMaps entrypoint.
package maps

import (
	"cmp"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/zsrv/goscape/pkg/io/filestream"
	"github.com/zsrv/goscape/pkg/io/gziputil"
	"github.com/zsrv/goscape/pkg/io/packet"
	"github.com/zsrv/goscape/pkg/pack"
	"github.com/zsrv/goscape/pkg/pack/worldmap"
)

// packWorldmap is the worldmap entrypoint called at the end of Pack
// (TS Pack.js:383-385 @ 2e3bcf43). Package var so unit tests with
// synthetic map trees (no flo.dat/sprites/fonts fixtures) can stub it;
// production always runs worldmap.Pack.
var packWorldmap = worldmap.Pack

// Pack ports TS map/Pack.js:packMaps at revision 244.
//
// Walks <srcDir>/maps/*.jm2; for each, parses the four sections,
// encodes the land/loc/npc/obj streams, writes:
//
//	<outDir>/client/maps/m<XZ>  — gzip land    (TS Pack.js:275 @ 9aadcec4)
//	<outDir>/client/maps/l<XZ>  — gzip loc     (TS Pack.js:356 @ 9aadcec4)
//	<outDir>/server/maps/m<XZ>  — raw land
//	<outDir>/server/maps/l<XZ>  — raw loc
//	<outDir>/server/maps/n<XZ>  — raw npc
//	<outDir>/server/maps/o<XZ>  — raw obj
//
// mapPack is the map PackFile used for cache write-back keying. It is
// nil-safe: when nil the cache writes are skipped (pkg/packall passes nil
// until T15). Mirrors the wordenc/graphics/audio nil-cache convention.
//
// cache is the FileStream for archive-4 writes. Nil-safe per above.
//
// NPC/OBJ emission order: level 0..3 → x 0..63 → z 0..63 ascending,
// mirroring the 244 nested-array iteration. (TS Pack.js:366-447 @ 9aadcec4.)
// This replaced the 225 Map-insertion-order iteration. The Go struct
// representation (map[int][]int etc.) is kept; the output is equivalent.
//
// checks are what a map is held against besides; see Checks.
//
// Every map is packed on every run, and the world map after them if there are
// any. What is in outDir already is not looked at: it is for a directory of its
// own (packall.Build).
//
// NAI-213-D-PACKMAPS-PRINTWARN-LOG: TS uses printWarning for malformed
// lines; goscape silently skips them (parser-side guards). Permanent.
func Pack(srcDir, outDir string, mapPack *pack.PackFile, cache *filestream.FileStream, checks Checks) error {
	mapsSrc := filepath.Join(srcDir, "maps")
	if !pack.FileExists(mapsSrc) {
		return nil
	}

	mapsClient := filepath.Join(outDir, "client", "maps")
	mapsServer := filepath.Join(outDir, "server", "maps")
	if err := os.MkdirAll(mapsClient, 0o755); err != nil {
		return err
	}
	if err := os.MkdirAll(mapsServer, 0o755); err != nil {
		return err
	}

	// multiway.csv / free2play.csv are read verbatim by the runtime GameMap
	// from <cache>/server/maps/ (gamemap.Init → loadCsvMap). TS reads them
	// straight from the source maps dir at boot; goscape runs off the packed
	// cache, so copy them alongside the m/l/n/o streams here. Missing source
	// CSVs are not an error (a map pack without multi-combat/F2P data).
	for _, name := range []string{"multiway.csv", "free2play.csv"} {
		if err := copyIfExists(filepath.Join(mapsSrc, name), filepath.Join(mapsServer, name)); err != nil {
			return err
		}
	}

	// 254: TS packMaps iterates the MapPack registry in ID order, not the
	// source directory (Pack.js:179-197 @ 2e3bcf43: for id 0..MapPack.max,
	// keep names starting with 'm'; a registered map whose .jm2 is missing
	// warns and skips). The cache.write(4,...) sequence — and therefore the
	// main_file_cache.dat block layout and idx4 — depends on this order.
	// When mapPack is nil (unit tests without a registry) fall back to the
	// sorted directory scan; production callers always pass the registry.
	var files []string
	if mapPack != nil {
		for id := range mapPack.Max {
			name := mapPack.GetByID(id)
			if !strings.HasPrefix(name, "m") {
				continue
			}
			f := filepath.Join(mapsSrc, name+".jm2")
			if !pack.FileExists(f) {
				slog.Warn("missing map " + name)
				continue
			}
			files = append(files, f)
		}
	} else {
		files = pack.ListFilesExt(mapsSrc, ".jm2")
	}
	for _, file := range files {
		base := strings.TrimSuffix(filepath.Base(file), filepath.Ext(file))
		if len(base) < 2 {
			continue
		}
		mapXZ := base[1:] // drop leading "m"

		clientMap := filepath.Join(mapsClient, "m"+mapXZ)
		clientLoc := filepath.Join(mapsClient, "l"+mapXZ)
		serverMap := filepath.Join(mapsServer, "m"+mapXZ)
		serverLoc := filepath.Join(mapsServer, "l"+mapXZ)
		serverNpc := filepath.Join(mapsServer, "n"+mapXZ)
		serverObj := filepath.Join(mapsServer, "o"+mapXZ)

		// Parse source file (shared across all four output artifacts).
		raw, err := os.ReadFile(file)
		if err != nil {
			return err
		}
		lines := []string{}
		for line := range strings.SplitSeq(strings.ReplaceAll(string(raw), "\r", ""), "\n") {
			if line != "" {
				lines = append(lines, line)
			}
		}
		m := readMap(lines)
		if err := checks.ids(m, file); err != nil {
			return err
		}

		if err := writeLand(m, clientMap, serverMap); err != nil {
			return err
		}
		if err := writeLocs(m, clientLoc, serverLoc); err != nil {
			return err
		}
		if err := writeNpcs(m, serverNpc); err != nil {
			return err
		}
		if err := writeObjs(m, serverObj); err != nil {
			return err
		}

		// TS Pack.js:449-450 @ 9aadcec4:
		//   cache.write(4, MapPack.getByName(`m${mapX}_${mapZ}`), fs.readFileSync(mapFile), 1)
		//   cache.write(4, MapPack.getByName(`l${mapX}_${mapZ}`), fs.readFileSync(locFile), 1)
		if cache != nil && mapPack != nil {
			mID := mapPack.GetByName("m" + mapXZ)
			if mID >= 0 {
				mBytes, err := os.ReadFile(clientMap)
				if err != nil {
					return fmt.Errorf("maps.Pack: read client map %q: %w", clientMap, err)
				}
				cache.Write(4, mID, mBytes, 1)
			}
			lID := mapPack.GetByName("l" + mapXZ)
			if lID >= 0 {
				lBytes, err := os.ReadFile(clientLoc)
				if err != nil {
					return fmt.Errorf("maps.Pack: read client loc %q: %w", clientLoc, err)
				}
				cache.Write(4, lID, lBytes, 1)
			}
		}
	}

	if err := checks.sums(mapsServer); err != nil {
		return err
	}

	// TS Pack.js:383-385 @ 2e3bcf43. At 244/245.2 the world map was a tool of
	// its own.
	if len(files) > 0 {
		if err := packWorldmap(srcDir, outDir); err != nil {
			return fmt.Errorf("maps.Pack: worldmap: %w", err)
		}
	}
	return nil
}

// PackServerMaps packs the server-side loose map streams that the runtime
// GameMap reads — <outDir>/server/maps/{m,l,n,o}<XZ> plus the multiway.csv /
// free2play.csv CSVs — from every <srcDir>/maps/*.jm2.
//
// It is the production Pack's per-mapsquare encode loop WITHOUT the
// client-cache registry ordering, archive-4 cache writes, id
// checks, or worldmap rebuild — none of which the server-side collision
// map needs. It reuses the same writeLand/writeLocs/writeNpcs/writeObjs
// encoders Pack uses (so the server-stream bytes are identical), but does not
// require any sprites/fonts/flo config in outDir.
//
// Client gzip files are written alongside (the shared encoders emit both) and
// can be ignored by server-only callers. A missing <srcDir>/maps is a no-op.
//
// Intended for callers that need only the loose server maps a fresh GameMap
// consumes (e.g. integration tests pointing gamemap.Init at a temp dir);
// production cache builds use Pack.
func PackServerMaps(srcDir, outDir string) error {
	mapsSrc := filepath.Join(srcDir, "maps")
	if !pack.FileExists(mapsSrc) {
		return nil
	}

	mapsClient := filepath.Join(outDir, "client", "maps")
	mapsServer := filepath.Join(outDir, "server", "maps")
	if err := os.MkdirAll(mapsClient, 0o755); err != nil {
		return err
	}
	if err := os.MkdirAll(mapsServer, 0o755); err != nil {
		return err
	}

	for _, name := range []string{"multiway.csv", "free2play.csv"} {
		if err := copyIfExists(filepath.Join(mapsSrc, name), filepath.Join(mapsServer, name)); err != nil {
			return err
		}
	}

	for _, file := range pack.ListFilesExt(mapsSrc, ".jm2") {
		base := strings.TrimSuffix(filepath.Base(file), filepath.Ext(file))
		if len(base) < 2 {
			continue
		}
		mapXZ := base[1:] // drop leading "m"

		raw, err := os.ReadFile(file)
		if err != nil {
			return err
		}
		lines := []string{}
		for line := range strings.SplitSeq(strings.ReplaceAll(string(raw), "\r", ""), "\n") {
			if line != "" {
				lines = append(lines, line)
			}
		}
		m := readMap(lines)

		if err := writeLand(m, filepath.Join(mapsClient, "m"+mapXZ), filepath.Join(mapsServer, "m"+mapXZ)); err != nil {
			return err
		}
		if err := writeLocs(m, filepath.Join(mapsClient, "l"+mapXZ), filepath.Join(mapsServer, "l"+mapXZ)); err != nil {
			return err
		}
		if err := writeNpcs(m, filepath.Join(mapsServer, "n"+mapXZ)); err != nil {
			return err
		}
		if err := writeObjs(m, filepath.Join(mapsServer, "o"+mapXZ)); err != nil {
			return err
		}
	}
	return nil
}

// copyIfExists copies src to dst verbatim. A missing src is not an error.
func copyIfExists(src, dst string) error {
	data, err := os.ReadFile(src)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	return os.WriteFile(dst, data, 0o644)
}

const tileStride = 4 * 64 * 64

// writeLand encodes land data and writes gzip to clientPath, raw to serverPath.
// TS Pack.js:140-278 @ 9aadcec4. Changed from bzip2 → gzip at rev-244.
func writeLand(m mapData, clientPath, serverPath string) error {
	heightmap := make([]int16, tileStride)
	overlayIDs := make([]int16, tileStride)
	overlayShape := make([]int16, tileStride)
	overlayRot := make([]int16, tileStride)
	flags := make([]int16, tileStride)
	underlay := make([]int16, tileStride)
	for i := range tileStride {
		overlayIDs[i] = -1
		overlayShape[i] = -1
		overlayRot[i] = -1
		flags[i] = -1
		underlay[i] = -1
	}
	for key, tile := range m.Land {
		heightmap[key] = int16(tile.H)
		overlayIDs[key] = int16(tile.OverlayID)
		overlayShape[key] = int16(tile.OverlayShape)
		overlayRot[key] = int16(tile.OverlayRot)
		flags[key] = int16(tile.Flags)
		underlay[key] = int16(tile.Underlay)
	}

	out := packet.Alloc(3)
	defer out.Release()

	for i := range tileStride {
		h := heightmap[i]
		ov := overlayIDs[i]
		sh := overlayShape[i]
		rt := overlayRot[i]
		fl := flags[i]
		un := underlay[i]

		if h == 0 && ov == -1 && fl == -1 && un == -1 {
			out.P1(0)
			continue
		}

		if ov != -1 {
			opcode := int16(2)
			if sh != -1 {
				opcode += sh << 2
			}
			if rt != -1 {
				opcode += rt
			}
			out.P1(uint8(opcode))
			out.P1(uint8(ov))
		}

		if fl != -1 {
			out.P1(uint8(fl + 49))
		}
		if un != -1 {
			out.P1(uint8(un + 81))
		}
		if h != 0 {
			out.P1(1)
			out.P1(uint8(h))
		} else {
			out.P1(0)
		}
	}

	raw := out.Data
	// Rev-244: client file compressed with gzip (TS Pack.js:275 @ 9aadcec4).
	// 225 used BZip2.compress; 244 replaced with compressGz.
	compressed := gziputil.CompressGz(raw, 0, len(raw))
	if compressed == nil {
		return fmt.Errorf("maps.Pack: gzip compress land failed")
	}
	if err := os.WriteFile(clientPath, compressed, 0o644); err != nil {
		return err
	}
	return os.WriteFile(serverPath, raw, 0o644)
}

type locRecord struct {
	ID, Level, X, Z, Shape, Angle int
}

// writeLocs encodes loc data and writes gzip to clientPath, raw to serverPath.
// TS Pack.js:281-359 @ 9aadcec4. Changed from bzip2 → gzip at rev-244.
func writeLocs(m mapData, clientPath, serverPath string) error {
	// 225 used map insertion order; 244 uses level→x→z nested loop.
	// Go mirrors the 225 approach (collect+sort by id then coord) which
	// produces identical output bytes: locs with the same id are emitted
	// in coord-ascending order regardless of iteration order.
	// NAI-213-D-PACKMAPS-DETERMINISTIC-ORDER: permanent deviation (map key
	// sort gives same result as nested-array sorted traversal for locs).
	list := []locRecord{}
	for key, entries := range m.Loc {
		level := (key >> 12) & 0x3
		x := (key >> 6) & 0x3f
		z := key & 0x3f
		for _, e := range entries {
			list = append(list, locRecord{ID: e.ID, Level: level, X: x, Z: z, Shape: e.Shape, Angle: e.Angle})
		}
	}

	// Sort: primary by id ascending, secondary by packed coord ascending.
	// Mirrors TS Pack.js:327-329 locIds.sort + locData implicit order.
	slices.SortStableFunc(list, func(a, b locRecord) int {
		if c := cmp.Compare(a.ID, b.ID); c != 0 {
			return c
		}
		aKey := (a.Level << 12) | (a.X << 6) | a.Z
		bKey := (b.Level << 12) | (b.X << 6) | b.Z
		return cmp.Compare(aKey, bKey)
	})

	out := packet.Alloc(3)
	defer out.Release()
	lastLocID := -1
	lastLocData := int32(0)
	i := 0
	for i < len(list) {
		id := list[i].ID
		out.PSmart(int32(id - lastLocID))
		lastLocID = id
		lastLocData = 0

		for i < len(list) && list[i].ID == id {
			r := list[i]
			i++
			currentLocData := int32((r.Level << 12) | (r.X << 6) | r.Z)
			out.PSmart(currentLocData - lastLocData + 1)
			lastLocData = currentLocData
			out.P1(uint8((r.Shape << 2) | r.Angle))
		}
		out.PSmart(0) // end of this loc
	}
	out.PSmart(0) // end of map

	raw := out.Data
	// Rev-244: client file compressed with gzip (TS Pack.js:356 @ 9aadcec4).
	compressed := gziputil.CompressGz(raw, 0, len(raw))
	if compressed == nil {
		return fmt.Errorf("maps.Pack: gzip compress loc failed")
	}
	if err := os.WriteFile(clientPath, compressed, 0o644); err != nil {
		return err
	}
	return os.WriteFile(serverPath, raw, 0o644)
}

// writeNpcs encodes NPC spawn data and writes raw bytes to path.
//
// Emission order is the order in which each tile first appears in the
// source's NPC section: TS iterates the JS Map readMap filled
// (map/Pack.js:436-442 @ 1d25566c). The rev-244..254 packer walked nested
// level/x/z arrays instead, and this function kept doing so after the pin
// moved; the two only agree for a source that is already sorted that way.
//
// TS map/Maps.ts packMaps @fba2f4a3.
func writeNpcs(m mapData, path string) error {
	out := packet.Alloc(1)
	defer out.Release()

	for _, key := range m.NpcOrder {
		ids := m.Npc[key]
		out.P2(uint16(key))
		out.P1(uint8(len(ids)))
		for _, id := range ids {
			out.P2(uint16(id))
		}
	}
	return os.WriteFile(path, out.Data, 0o644)
}

// writeObjs encodes OBJ spawn data and writes raw bytes to path, in the
// order each tile first appears in the source's OBJ section (TS iterates
// the JS Map, map/Pack.js:452-459 @ 1d25566c).
func writeObjs(m mapData, path string) error {
	out := packet.Alloc(1)
	defer out.Release()

	for _, key := range m.ObjOrder {
		objs := m.Obj[key]
		out.P2(uint16(key))
		out.P1(uint8(len(objs)))
		for _, o := range objs {
			out.P2(uint16(o.ID))
			out.P1(uint8(o.Count))
		}
	}
	return os.WriteFile(path, out.Data, 0o644)
}
