package maps

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/zsrv/goscape/pkg/io/packet"
	"github.com/zsrv/goscape/pkg/pack"
)

// Checks are what Pack holds the maps against. The zero value checks
// nothing.
type Checks struct {
	// Loc, Npc and Obj are the name tables of what stands on a map: an id
	// that is not in the table's range fails the pack. A nil table is not
	// checked against.
	Loc, Npc, Obj *pack.PackFile

	// CRCs is a file of lines "m50_50=<crc>" with the checksums the land
	// (m) and the scenery (l) of mapsquares must have, "" for none. It is
	// part of what `build.verify` checks: whether the content is the
	// original's.
	CRCs string
}

// ChecksFor are the checks of a whole pack: the ids against the name tables
// in reg, and with build verification on the maps against rawDir/maps.crc.
func ChecksFor(reg *pack.Registry, rawDir string, verify pack.Verify) Checks {
	c := Checks{Loc: reg.Loc, Npc: reg.Npc, Obj: reg.Obj}
	if verify.Build() {
		c.CRCs = filepath.Join(rawDir, "maps.crc")
	}
	return c
}

// ids reports the first id on a map that nothing can be packed under. TS
// map/Maps.ts packMaps @fba2f4a3.
func (c Checks) ids(m mapData, file string) error {
	invalid := func(kind string, table *pack.PackFile, id int) error {
		if table == nil || id >= 0 && id < table.Max {
			return nil
		}
		return fmt.Errorf("Invalid %s id %d in %s", kind, id, filepath.ToSlash(file))
	}
	for key := range 4 * 64 * 64 {
		for _, loc := range m.Loc[key] {
			if err := invalid("loc", c.Loc, loc.ID); err != nil {
				return err
			}
		}
	}
	for _, key := range m.NpcOrder {
		for _, id := range m.Npc[key] {
			if err := invalid("npc", c.Npc, id); err != nil {
				return err
			}
		}
	}
	for _, key := range m.ObjOrder {
		for _, obj := range m.Obj[key] {
			if err := invalid("obj", c.Obj, obj.ID); err != nil {
				return err
			}
		}
	}
	return nil
}

// sums compares the packed mapsquares in dir with the checksums they must
// have. A square there is no checksum for, or that is not in the pack, is
// not an error. TS map/Maps.ts packMaps @fba2f4a3.
func (c Checks) sums(dir string) error {
	if c.CRCs == "" {
		return nil
	}
	text, err := os.ReadFile(c.CRCs)
	if err != nil {
		return err
	}
	var mismatched []string
	for line := range strings.Lines(string(text)) {
		name, value, ok := strings.Cut(strings.TrimSpace(line), "=")
		if !ok {
			continue
		}
		want, err := strconv.ParseInt(value, 10, 32)
		if err != nil || !filepath.IsLocal(name) {
			return fmt.Errorf("%s: not a map's checksum: %q", c.CRCs, strings.TrimSpace(line))
		}
		data, err := os.ReadFile(filepath.Join(dir, name))
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		if !packet.CheckCRC(data, 0, len(data), uint32(int32(want))) {
			mismatched = append(mismatched, name)
		}
	}
	if len(mismatched) > 0 {
		return pack.VerifyErrorf("Maps do not match the original cache: %s", strings.Join(mismatched, ", "))
	}
	return nil
}
