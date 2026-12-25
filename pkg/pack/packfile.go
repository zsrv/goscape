package pack

import (
	"cmp"
	"fmt"
	"maps"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
)

// Validator is the optional pre-load hook on PackFile. When non-nil,
// PackFile.Reload calls Validator(pf) instead of the default Load
// path. Per-config packer slices (NAI-192+) supply validators.
type Validator func(pf *PackFile) error

// PackFile is a name↔id registry loaded from a .pack source file.
//
// NOT safe for concurrent use; callers must serialize Reload, Load,
// Save, Register, Delete*, RefreshNames.
//
// NAI-191-D-NO-GLOBAL-SRCDIR: TS PackFileBase reads
// Environment.BUILD_SRC_DIR; goscape takes srcDir as a struct field
// supplied at construction.
//
// TS source: tools/pack/PackFileBase.ts.
type PackFile struct {
	Type      string
	SrcDir    string
	Validator Validator
	// Verify is the TS build.verify* settings this pack is validated and
	// packed under (TS reads the Environment.build global; same shape as
	// SrcDir). The zero value is the TS default, all on. A Registry sets it
	// from its own.
	Verify   Verify
	Pack     map[int]string
	Names    map[string]struct{}
	NameToID map[string]int
	Max      int

	free int // no id below it is free
}

var packLineRE = regexp.MustCompile(`^\d+=`)

// NewPackFile constructs a PackFile and immediately Reloads.
//
// NAI-191-D-NO-PARENT-PORT: TS catches Reload errors and branches on
// parentPort (worker → printError, main → printFatalError). Goscape
// returns the error; callers handle logging policy.
func NewPackFile(srcDir, packType string, validator Validator) (*PackFile, error) {
	pf := newEmptyPackFile(srcDir, packType, validator)
	if err := pf.Reload(); err != nil {
		return nil, err
	}
	return pf, nil
}

// newEmptyPackFile constructs a PackFile WITHOUT reloading — the four
// maps are initialised empty and Max stays 0.
//
// This is the suspendAutoReload path: TS PackFileBase.ts constructor
// skips this.reload() when PackFile.suspendAutoReload is true (the
// static flag tools/pack/PackFile.ts:276 sets before the shared name
// registries are constructed, @dee467c8). The unpack tools that import
// those shared singletons therefore see them empty and emit default
// cross-reference names. See Registry.SuspendAutoReload.
func newEmptyPackFile(srcDir, packType string, validator Validator) *PackFile {
	return &PackFile{
		Type:      packType,
		SrcDir:    srcDir,
		Validator: validator,
		Pack:      map[int]string{},
		Names:     map[string]struct{}{},
		NameToID:  map[string]int{},
	}
}

// Size returns the number of registered (id, name) entries.
func (pf *PackFile) Size() int { return len(pf.Pack) }

// Reload runs the Validator if non-nil, else Loads the default file
// at <SrcDir>/pack/<Type>.pack.
func (pf *PackFile) Reload() error {
	if pf.Validator != nil {
		return pf.Validator(pf)
	}
	return pf.Load(filepath.Join(pf.SrcDir, "pack", pf.Type+".pack"))
}

// Load reads an "id=name" file, as TS PackFile.load does
// (tools/pack/PackFileBase.ts:56-77 @ 1d25566c):
//
//	if (line.length === 0 || !/^\d+=/g.test(line)) continue;
//	const parts = line.split('=');
//	if (parts[1].length === 0) throw new Error(`Pack file has an empty name ${path}:${i + 1}`);
//	this.register(parseInt(parts[0]), parts[1]);
//
// A missing path is an empty registry. A line that does not start with
// digits and '=' is skipped. The name is what lies between the first '='
// and the second, if there is one: "1=b=c" registers "b", and "1==d" is an
// empty name — an error, like "1=". Spaces are part of the name.
//
// One thing is not TS's: an id too large for an int is skipped. TS registers
// it as a float (99999999999999999999 becomes 1e20) and sets max past it,
// after which every `for (id = 0; id < max; id++)` over the pack never ends.
func (pf *PackFile) Load(path string) error {
	pf.Pack = map[int]string{}
	pf.free = 0
	if !FileExists(path) {
		pf.RefreshNames()
		return nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	lines := splitLinesCRLF(string(data))
	for i, line := range lines {
		if len(line) == 0 || !packLineRE.MatchString(line) {
			continue
		}
		parts := strings.Split(line, "=")
		name := parts[1]
		if len(name) == 0 {
			return fmt.Errorf("pack file has an empty name %s:%d", path, i+1)
		}
		id, err := strconv.Atoi(parts[0])
		if err != nil {
			continue
		}
		pf.Register(id, name)
	}
	pf.RefreshNames()
	return nil
}

// Clear empties all four maps and resets Max.
func (pf *PackFile) Clear() {
	pf.Pack = map[int]string{}
	pf.Names = map[string]struct{}{}
	pf.NameToID = map[string]int{}
	pf.Max = 0
	pf.free = 0
}

// Register inserts (id, name) into Pack and NameToID. Does NOT touch
// Names or Max — call RefreshNames if needed.
func (pf *PackFile) Register(id int, name string) {
	pf.Pack[id] = name
	pf.NameToID[name] = id
}

// Add gives name the lowest id that is not taken and returns it. TS IdPack.add
// (tools/pack/core/IdPack.ts @ fba2f4a3).
func (pf *PackFile) Add(name string) int {
	for {
		if _, taken := pf.Pack[pf.free]; !taken {
			break
		}
		pf.free++
	}
	pf.Register(pf.free, name)
	pf.Names[name] = struct{}{}
	pf.Max = max(pf.Max, pf.free+1)
	return pf.free
}

// Delete removes the entry at id and calls RefreshNames. No-op if id
// is absent.
func (pf *PackFile) Delete(id int) {
	name, ok := pf.Pack[id]
	if !ok {
		return
	}
	delete(pf.Pack, id)
	delete(pf.NameToID, name)
	pf.free = min(pf.free, id)
	pf.RefreshNames()
}

// DeleteByName removes the entry with the given name and calls
// RefreshNames. No-op if name is absent.
func (pf *PackFile) DeleteByName(name string) {
	id, ok := pf.NameToID[name]
	if !ok {
		return
	}
	delete(pf.NameToID, name)
	delete(pf.Pack, id)
	pf.free = min(pf.free, id)
	pf.RefreshNames()
}

// RefreshNames rebuilds Names from Pack values and recomputes Max as
// (max id + 1) when Names is non-empty. Does NOT rebuild NameToID
// (TS parity per spec §3.7).
func (pf *PackFile) RefreshNames() {
	pf.Names = make(map[string]struct{}, len(pf.Pack))
	for _, name := range pf.Pack {
		pf.Names[name] = struct{}{}
	}
	if len(pf.Names) == 0 {
		return
	}
	maxID := 0
	for id := range pf.Pack {
		if id > maxID {
			maxID = id
		}
	}
	pf.Max = maxID + 1
}

// Save writes the registry to <SrcDir>/pack/<Type>.pack, sorted by id
// ascending, "id=name\n" form with trailing newline. Creates the pack
// directory recursively if absent.
//
// The content mirrors TS PackFileBase.save() exactly:
// entries.map(([id,name]) => `${id}=${name}`).join('\n') + '\n'.
// For a NON-empty pack that is "0=a\n1=b\n" (each line newline-terminated);
// for an EMPTY pack it is a single "\n" (the join yields "" + the trailing
// '\n'). The empty case matters under 274 suspendAutoReload, where the
// unpack tools save empty shared registries (e.g. an empty model.pack).
//
// TS source: tools/pack/PackFileBase.ts:120-127 @ dee467c8.
func (pf *PackFile) Save() error {
	packDir := filepath.Join(pf.SrcDir, "pack")
	if err := os.MkdirAll(packDir, 0o755); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(packDir, pf.Type+".pack"), []byte(pf.content()), 0o644)
}

// content renders the pack file text Save writes.
func (pf *PackFile) content() string {
	ids := slices.Sorted(maps.Keys(pf.Pack))
	lines := make([]string, len(ids))
	for i, id := range ids {
		lines[i] = strconv.Itoa(id) + "=" + pf.Pack[id]
	}
	return strings.Join(lines, "\n") + "\n"
}

// saveIfChanged is Save for the validators: TS PackFileBase.save() goes
// through writeFileIfChanged (FsCache.ts), which leaves an identical file
// — and its mtime, which the freshness gates read — untouched.
func (pf *PackFile) saveIfChanged() error {
	path := filepath.Join(pf.SrcDir, "pack", pf.Type+".pack")
	if cur, err := os.ReadFile(path); err == nil && string(cur) == pf.content() {
		return nil
	}
	return pf.Save()
}

// validateFilesPack loads a pack whose ids belong to source files and gives
// every file `<name><ext>` under paths that has none the next free id. Under
// `build.verify` a file without one fails the pack instead. TS
// declareFileIds (tools/pack/Pipeline.ts @ fba2f4a3); names tells which names
// a file stands for, nil its own.
//
// TS also remembers the files of the pack before and lets a file that takes
// the place of another keep its id. goscape keeps no such record: a renamed
// file is a new one. See docs/PORTING.md.
func validateFilesPack(paths []string, ext string, verify Verify, names func(file string) []string) Validator {
	return func(pf *PackFile) error {
		if err := pf.Load(filepath.Join(pf.SrcDir, "pack", pf.Type+".pack")); err != nil {
			return err
		}
		var added []string
		for _, path := range paths {
			for _, file := range ListFilesExt(path, ext) {
				list := []string{sourceBaseName(file, ext)}
				if names != nil {
					list = names(list[0])
				}
				for _, name := range list {
					if _, ok := pf.Names[name]; !ok && !slices.Contains(added, name) {
						added = append(added, name)
					}
				}
			}
		}
		if len(added) > 0 && verify.Build() {
			return missingIDs(pf, added)
		}
		var ids []int
		for _, name := range added {
			ids = append(ids, pf.Add(name))
		}
		if pf.Type == "synth" && len(ids) > 0 {
			// the client is sent the sounds in this order
			order := filepath.Join(pf.SrcDir, "pack", "synth.order")
			if err := saveOrder(order, append(LoadOrder(order), ids...)); err != nil {
				return err
			}
		}
		return pf.saveIfChanged()
	}
}

// missingIDs is the error for sources that have no id in their .pack file.
func missingIDs(pf *PackFile, names []string) error {
	return verifyErrorf("Missing %s IDs in %s/pack/%s.pack: %s", pf.Type, pf.SrcDir, pf.Type, strings.Join(names, ", "))
}

// mapNames are the two names a mapsquare's file has in map.pack: its land and
// its scenery.
func mapNames(file string) []string {
	if square, ok := strings.CutPrefix(file, "m"); ok {
		return []string{file, "l" + square}
	}
	return nil
}

func saveOrder(path string, ids []int) error {
	var out []byte
	for _, id := range ids {
		out = strconv.AppendInt(out, int64(id), 10)
		out = append(out, '\n')
	}
	return os.WriteFile(path, out, 0o644)
}

// validateImagePack ports validateImagePack (tools/pack/PackFile.ts:93-128
// @ 1d25566c). Files in a `meta` directory need no id line, but their
// basenames still count as present for the reverse check. That reverse
// check — every name in the pack file has a file on disk — is the one
// `build.verifyPack` switches (PackFile.ts:120, default true at
// WorldConfig.ts:140).
func validateImagePack(path, ext string, verify Verify) Validator {
	return func(pf *PackFile) error {
		if err := pf.Load(filepath.Join(pf.SrcDir, "pack", pf.Type+".pack")); err != nil {
			return err
		}
		files := ListFilesExt(path, ext)
		fileNames := make(map[string]struct{}, len(files))
		for _, file := range files {
			fileNames[sourceBaseName(file, ext)] = struct{}{}
		}
		for _, file := range files {
			dir, _, _ := strings.CutLast(file, "/")
			if _, parent, _ := strings.CutLast(dir, "/"); parent == "meta" {
				continue
			}
			name := sourceBaseName(file, ext)
			if _, ok := pf.Names[name]; !ok {
				return fmt.Errorf("%s: %s is missing an ID line, you may need to edit %s/pack/%s.pack",
					pf.Type, name, pf.SrcDir, pf.Type)
			}
		}
		if verify.Pack() {
			// pack.names is a Set in pack-file line order; report the
			// lowest-id orphan (same reasoning as ValidateConfigPackNames).
			for _, id := range slices.Sorted(maps.Keys(pf.Pack)) {
				name := pf.Pack[id]
				if _, ok := fileNames[name]; !ok {
					return verifyErrorf("%s: %s was not found on your disk, you may need to edit %s/pack/%s.pack",
						pf.Type, name, pf.SrcDir, pf.Type)
				}
			}
		}
		return pf.saveIfChanged()
	}
}

// validateInterfacePack loads interface.pack: every .if file under scripts/
// needs an id for the interface (its file name) and one for each
// `[component]` in it. Without `build.verify` those that have none are given
// the next free ones, and a place in interface.order after the last component
// of their interface (TS declareInterfaces, tools/pack/interface/Interfaces.ts
// @ fba2f4a3; without its record of renamed files and components, as for
// validateFilesPack). Under `build.verifyFolder` the file must also sit in a
// directory named `interfaces`, or one level below one (validateFile there).
func validateInterfacePack(verify Verify) Validator {
	return func(pf *PackFile) error {
		if err := pf.Load(filepath.Join(pf.SrcDir, "pack", pf.Type+".pack")); err != nil {
			return err
		}
		orderFile := filepath.Join(pf.SrcDir, "pack", "interface.order")
		var order []int
		add := func(inter, name string) {
			if order == nil {
				order = LoadOrder(orderFile)
			}
			id, at := pf.Add(name), len(order)
			for i, other := range slices.Backward(order) {
				if n := pf.GetByID(other); n == inter || strings.HasPrefix(n, inter+":") {
					at = i + 1
					break
				}
			}
			order = slices.Insert(order, at, id)
		}
		var cbErr error
		err := LoadDirExtFull(pf.SrcDir+"/scripts", ".if", func(lines []string, file string) {
			if cbErr != nil {
				return
			}
			if verify.Folder() {
				dir := path.Base(path.Dir(file))
				parent := path.Base(path.Dir(path.Dir(file)))
				if dir != "interfaces" && parent != "interfaces" {
					cbErr = verifyErrorf("Interface file %s must be located inside an \"interfaces\" directory.", file)
					return
				}
			}
			inter := sourceBaseName(file, ".if")
			if _, ok := pf.Names[inter]; !ok {
				if verify.Build() {
					cbErr = verifyErrorf("%s/pack/interface.pack is missing ID for interface %s from %s", pf.SrcDir, inter, file)
					return
				}
				add(inter, inter)
			}
			for _, line := range lines {
				if !strings.HasPrefix(line, "[") {
					continue
				}
				// TS: line.substring(1, line.length - 1).
				name := inter + ":" + jsSubstring1ToLast(line)
				if _, ok := pf.Names[name]; !ok {
					if verify.Build() {
						cbErr = verifyErrorf("%s/pack/interface.pack is missing ID for component %s from %s", pf.SrcDir, name, file)
						return
					}
					add(inter, name)
				}
			}
		})
		if err = cmp.Or(err, cbErr); err != nil || order == nil {
			return err
		}
		if err := saveOrder(orderFile, order); err != nil {
			return err
		}
		return pf.saveIfChanged()
	}
}

// jsSubstring1ToLast is JS `s.substring(1, s.length - 1)` for a non-empty
// string. A one-character string gives itself back: substring swaps its
// arguments when start > end.
func jsSubstring1ToLast(s string) string {
	if len(s) < 2 {
		return s
	}
	return s[1 : len(s)-1]
}

// sourceBaseName strips the directory and the extension from a listed
// source path (TS: substring(lastIndexOf('/') + 1) then drop ext.length).
func sourceBaseName(file, ext string) string {
	return strings.TrimSuffix(file[strings.LastIndexByte(file, '/')+1:], ext)
}

// GetByID returns the name at id, or "" if absent.
func (pf *PackFile) GetByID(id int) string { return pf.Pack[id] }

// GetByName returns the id for name, or -1 if absent.
func (pf *PackFile) GetByName(name string) int {
	if id, ok := pf.NameToID[name]; ok {
		return id
	}
	return -1
}

// ValidateConfigPackNames checks that every name registered in pf also
// appears in configNames. Returns an error for the first name that is
// absent, unless the name has the "cert_" prefix (those are synthesised
// by the obj packer and have no source counterpart).
//
// TS runs this only for transmitted packs and only under `build.verify`
// (PackFile.ts:176-182 @ 1d25566c). Both gates live in the caller
// (syncConfigPackNames in pack_configs.go), keeping this function's
// contract unconditional. The error is an ErrVerify.
//
// Error format mirrors TS PackFile.ts:119 @ 9aadcec4:
//
//	"<type>: <name> was not found in any <ext> files, you may need to
//	 edit <srcDir>/pack/<type>.pack"
//
// With multiple orphans, the reported name is the LOWEST-id one: TS
// iterates pack.names, a JS Set in insertion order — .pack file line
// order, which the machine-written pack files keep id-ascending — so the
// first throw is the lowest-id orphan. Go's map range was random here
// (the rev-244-era multi-orphan map-order residual); ordering by
// NameToID restores determinism and the TS report for sorted pack files.
//
// TS source: tools/pack/PackFile.ts:117-124 @ 2e3bcf43 (orphan loop;
// rev-244 B6 origin @9aadcec4, transmitted gate restored at rev-254).
func ValidateConfigPackNames(pf *PackFile, configNames map[string]struct{}, ext string) error {
	names := make([]string, 0, len(pf.Names))
	for name := range pf.Names {
		names = append(names, name)
	}
	sort.Slice(names, func(i, j int) bool {
		return pf.NameToID[names[i]] < pf.NameToID[names[j]]
	})
	for _, name := range names {
		if strings.HasPrefix(name, "cert_") {
			continue
		}
		if _, ok := configNames[name]; !ok {
			return verifyErrorf("%s: %s was not found in any %s files, you may need to edit %s/pack/%s.pack",
				pf.Type, name, ext, pf.SrcDir, pf.Type)
		}
	}
	return nil
}
