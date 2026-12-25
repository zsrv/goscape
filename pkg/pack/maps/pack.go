// Package maps ports tools/pack/map/Pack.js's packMaps entrypoint.
package maps

import (
	"cmp"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/zsrv/goscape/pkg/io/jagfile"
	"github.com/zsrv/goscape/pkg/io/packet"
	"github.com/zsrv/goscape/pkg/pack"
	"github.com/zsrv/goscape/pkg/pack/worldmap"
)

// packWorldmap packs the world map at the end of Pack. A variable, so that
// tests with a synthetic map tree, which has none of the pictures and fonts,
// can do without.
var packWorldmap = worldmap.Pack

// Pack ports packMaps of tools/pack/map/Maps.ts (@ba0a2ae0).
//
// Of every <srcDir>/maps/*.jm2 it writes what is older than its source, or not
// there:
//
//	<outDir>/client/maps/m<XZ>  the land, in bzip2 with its length in front
//	<outDir>/client/maps/l<XZ>  the scenery, likewise
//	<outDir>/server/maps/m<XZ>  the land
//	<outDir>/server/maps/l<XZ>  the scenery
//	<outDir>/server/maps/n<XZ>  the npcs, in the order of the source
//	<outDir>/server/maps/o<XZ>  the objs, likewise
//
// and the world map, when any of them changed. checks are what a map is held
// against besides; see Checks.
//
// NAI-213-D-PACKMAPS-PRINTWARN-LOG: TS uses printWarning for malformed
// lines; goscape silently skips them (parser-side guards). Permanent.
func Pack(srcDir, outDir string, checks Checks) error {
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

	// This gate is presence-only, so unlike the ShouldBuild* helpers it
	// does not see the format latch on its own — worldmap.jag would survive a
	// packer-format change untouched. It was one of the artifacts left stale
	// by the rev-274 sync. See pack.FormatVersion.
	rebuildWorldmap := pack.ForceRebuild() || !pack.FileExists(filepath.Join(outDir, "mapview", "worldmap.jag"))

	files := pack.ListFilesExt(mapsSrc, ".jm2")
	squares := make(map[string]bool, len(files))
	for _, file := range files {
		base := strings.TrimSuffix(filepath.Base(file), filepath.Ext(file))
		if len(base) < 2 {
			continue
		}
		mapXZ := base[1:] // drop leading "m"
		squares[mapXZ] = true

		clientMap := filepath.Join(mapsClient, "m"+mapXZ)
		clientLoc := filepath.Join(mapsClient, "l"+mapXZ)
		serverMap := filepath.Join(mapsServer, "m"+mapXZ)
		serverLoc := filepath.Join(mapsServer, "l"+mapXZ)
		serverNpc := filepath.Join(mapsServer, "n"+mapXZ)
		serverObj := filepath.Join(mapsServer, "o"+mapXZ)

		needLand := pack.ShouldBuildFile(file, clientMap) || pack.ShouldBuildFile(file, serverMap)
		needLoc := pack.ShouldBuildFile(file, clientLoc) || pack.ShouldBuildFile(file, serverLoc)
		needNpc := pack.ShouldBuildFile(file, serverNpc)
		needObj := pack.ShouldBuildFile(file, serverObj)

		if !needLand && !needLoc && !needNpc && !needObj {
			continue
		}
		rebuildWorldmap = true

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

		if needLand {
			if err := writeLand(m, clientMap, serverMap); err != nil {
				return err
			}
		}
		if needLoc {
			if err := writeLocs(m, clientLoc, serverLoc); err != nil {
				return err
			}
		}
		if needNpc {
			if err := writeNpcs(m, serverNpc); err != nil {
				return err
			}
		}
		if needObj {
			if err := writeObjs(m, serverObj); err != nil {
				return err
			}
		}
	}

	// A square whose source is gone leaves the pack with it; the world loads
	// every square it finds a file for. TS drops the keys it did not write
	// (Maps.ts `if (all) ... record(..., null)` @ba0a2ae0).
	for _, dir := range []string{mapsClient, mapsServer} {
		stale, err := removeStaleSquares(dir, squares)
		if err != nil {
			return fmt.Errorf("maps.Pack: %w", err)
		}
		rebuildWorldmap = rebuildWorldmap || stale
	}

	if err := checks.sums(mapsServer); err != nil {
		return err
	}

	if rebuildWorldmap {
		if err := packWorldmap(srcDir, outDir); err != nil {
			return fmt.Errorf("maps.Pack: worldmap: %w", err)
		}
	}
	return nil
}

// removeStaleSquares deletes the files of the mapsquares that are not in
// keep from a loose maps directory and reports whether there were any.
func removeStaleSquares(dir string, keep map[string]bool) (bool, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false, err
	}
	removed := false
	for _, e := range entries {
		var part string
		var x, z int
		if n, _ := fmt.Sscanf(e.Name(), "%1s%d_%d", &part, &x, &z); n != 3 || !strings.Contains("mlno", part) || keep[e.Name()[1:]] {
			continue
		}
		if err := os.Remove(filepath.Join(dir, e.Name())); err != nil {
			return removed, err
		}
		removed = true
	}
	return removed, nil
}

// PackServerMaps packs the server-side loose map streams that the runtime
// GameMap reads — <outDir>/server/maps/{m,l,n,o}<XZ> plus the multiway.csv /
// free2play.csv CSVs — from every <srcDir>/maps/*.jm2.
//
// It is the production Pack's per-mapsquare encode loop WITHOUT the id
// checks and the worldmap rebuild, which the server-side collision map does
// not need. It reuses the same writeLand/writeLocs/writeNpcs/writeObjs
// encoders Pack uses (so the server-stream bytes are identical), but does not
// require any sprites/fonts/flo config in outDir.
//
// Client files are written alongside (the shared encoders emit both) and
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

// writeLand encodes land data and writes bzip2 to clientPath, raw to serverPath.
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
	compressed, err := jagfile.BZip2Compress(raw, true, false, 1, 0)
	if err != nil {
		return err
	}
	if err := os.WriteFile(clientPath, compressed, 0o644); err != nil {
		return err
	}
	return os.WriteFile(serverPath, raw, 0o644)
}

type locRecord struct {
	ID, Level, X, Z, Shape, Angle int
}

// writeLocs encodes loc data and writes bzip2 to clientPath, raw to
// serverPath: the locs by id, those of one id by where they stand.
func writeLocs(m mapData, clientPath, serverPath string) error {
	list := []locRecord{}
	for key, entries := range m.Loc {
		level := (key >> 12) & 0x3
		x := (key >> 6) & 0x3f
		z := key & 0x3f
		for _, e := range entries {
			list = append(list, locRecord{ID: e.ID, Level: level, X: x, Z: z, Shape: e.Shape, Angle: e.Angle})
		}
	}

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
	compressed, err := jagfile.BZip2Compress(raw, true, false, 1, 0)
	if err != nil {
		return err
	}
	if err := os.WriteFile(clientPath, compressed, 0o644); err != nil {
		return err
	}
	return os.WriteFile(serverPath, raw, 0o644)
}

// writeNpcs encodes NPC spawn data and writes raw bytes to path.
//
// They are written in the order in which each tile first appears in the
// source's NPC section: TS iterates the JS Map readMap filled (map/Maps.ts
// packMaps @ba0a2ae0).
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
// the JS Map).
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
