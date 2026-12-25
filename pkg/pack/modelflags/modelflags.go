// Package modelflags works out what the client needs each model for, which
// is what it orders its downloads by. Ports tools/pack/media/ModelFlags.ts
// @fba2f4a3.
package modelflags

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/zsrv/goscape/pkg/io/packet"
	"github.com/zsrv/goscape/pkg/objtype"
	"github.com/zsrv/goscape/pkg/pack/compiler/runescript"
)

const (
	tutorial = 0x1 // seen on Tutorial Island
	dynamic  = 0x2 // may appear anywhere: a script, an enum or a param names it
	mapped   = 0x4 // stands somewhere on the map
)

// tutorialMaps are the mapsquares of Tutorial Island and its caves.
var tutorialMaps = map[string]bool{"47_48": true, "48_48": true, "49_48": true, "48_148": true}

// Collect adds to flags, which has an entry for every model, the npcs and
// the scenery of the pack in outDir: the bits of those on its map, and of
// those that references, the configs its scripts use as values, or an enum
// or a param name. It reads what the other stages have packed, so it comes
// after the configs and the maps.
func Collect(outDir string, flags []int, references []runescript.Reference) error {
	npcs, err := load(objtype.LoadNPCTypes, outDir)
	if err != nil {
		return err
	}
	locs, err := load(objtype.LoadLocTypes, outDir)
	if err != nil {
		return err
	}
	params, err := load(objtype.LoadParamTypes, outDir)
	if err != nil {
		return err
	}
	enums, err := load(objtype.LoadEnumTypes, outDir)
	if err != nil {
		return err
	}
	structs, err := load(objtype.LoadStructTypes, outDir)
	if err != nil {
		return err
	}

	add := func(models []uint16, bits int) {
		for _, model := range models {
			if int(model) < len(flags) {
				flags[model] |= bits
			}
		}
	}
	// An id nothing is packed under, null among them, has no models.
	addNPC := func(id, bits int) {
		if id >= 0 && id < len(npcs.Configs) && npcs.Configs[id] != nil {
			add(npcs.Configs[id].Models, bits)
			add(npcs.Configs[id].Heads, bits)
		}
	}
	addLoc := func(id, bits int) {
		if id >= 0 && id < len(locs.Configs) && locs.Configs[id] != nil {
			add(locs.Configs[id].Models, bits)
		}
	}
	addReference := func(kind objtype.ScriptVarType, id int) {
		switch kind {
		case objtype.ScriptVarTypeNPC:
			addNPC(id, dynamic)
		case objtype.ScriptVarTypeLoc:
			addLoc(id, dynamic)
		}
	}

	dir := filepath.Join(outDir, "server", "maps")
	entries, err := os.ReadDir(dir)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	for _, e := range entries {
		square := e.Name()[1:]
		bits := mapped
		if tutorialMaps[square] {
			bits |= tutorial
		}
		var ids func(*packet.Packet) []int
		var addID func(id, bits int)
		switch e.Name()[0] {
		case 'n':
			ids, addID = npcIDs, addNPC
		case 'l':
			ids, addID = locIDs, addLoc
		default:
			continue
		}
		data, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			return err
		}
		for _, id := range ids(packet.NewPacket(data)) {
			addID(id, bits)
		}
	}

	for _, ref := range references {
		if kind, ok := objtype.ScriptVarTypeFromName(ref.Type); ok {
			addReference(kind, ref.ID)
		}
	}
	for _, enum := range enums.Configs {
		if enum == nil {
			continue
		}
		for _, value := range enum.Values {
			if id, ok := value.(int32); ok {
				addReference(enum.OutputType, int(id))
			}
		}
	}
	for _, param := range params.Configs {
		if param != nil {
			addReference(param.Type, int(param.DefaultInt))
		}
	}
	addParams := func(values objtype.ParamMap) {
		for key, value := range values {
			if id, ok := value.(uint32); ok && int(key) < len(params.Configs) && params.Configs[key] != nil {
				addReference(params.Configs[key].Type, int(int32(id)))
			}
		}
	}
	for _, npc := range npcs.Configs {
		if npc != nil {
			addParams(npc.Params)
		}
	}
	for _, loc := range locs.Configs {
		if loc != nil {
			addParams(loc.Params)
		}
	}
	for _, s := range structs.Configs {
		if s != nil {
			addParams(s.Params)
		}
	}
	return nil
}

// load reads the configs of a type, none if the content has none.
func load[T any](from func(dir string) (*T, error), outDir string) (*T, error) {
	configs, err := from(outDir)
	if errors.Is(err, fs.ErrNotExist) {
		return new(T), nil
	}
	return configs, err
}

// npcIDs reads the npcs of a packed mapsquare: for every tile that has any,
// its position, how many, and their ids.
func npcIDs(p *packet.Packet) []int {
	var ids []int
	for p.Pos < len(p.Data) {
		p.Pos += 2
		for range p.G1() {
			ids = append(ids, int(p.G2()))
		}
	}
	return ids
}

// locIDs reads the scenery of a packed mapsquare: ids in ascending order,
// each as the distance from the last and followed by where it stands, a
// position (again a distance) and a byte at a time.
func locIDs(p *packet.Packet) []int {
	var ids []int
	id := -1
	for {
		delta := int(p.GSmartS())
		if delta == 0 {
			return ids
		}
		id += delta
		ids = append(ids, id)
		for p.GSmartS() != 0 {
			p.Pos++
		}
	}
}
