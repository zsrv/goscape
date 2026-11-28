package script

import (
	"encoding/binary"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
)

// CompilerVersion is the expected RuneScript compiler version stored in script.dat.
// Any mismatch is a fatal configuration error.
const CompilerVersion = 26

// Provider holds all loaded scripts indexed by lookup key and name.
type Provider struct {
	scripts []*ScriptFile
	byKey   map[uint32]*ScriptFile
	byName  map[string]*ScriptFile
	// log receives Load's per-script decode diagnostics. Optionally set via
	// NewProvider; when nil, logger() falls back to slog.Default().
	log *slog.Logger
}

// NewProvider allocates an empty Provider. An optional logger may be passed;
// Load emits its per-script decode diagnostics through it. When omitted (the
// common case for tests), those diagnostics fall back to slog.Default().
// Only the first logger argument is used.
func NewProvider(logger ...*slog.Logger) *Provider {
	p := &Provider{
		byKey:  make(map[uint32]*ScriptFile),
		byName: make(map[string]*ScriptFile),
	}
	if len(logger) > 0 {
		p.log = logger[0]
	}
	return p
}

// logger returns the Provider's configured logger, or slog.Default() when no
// logger was supplied to NewProvider.
func (p *Provider) logger() *slog.Logger {
	if p.log != nil {
		return p.log
	}
	return slog.Default()
}

// Errors Load and Parse return. Each names what Engine-TS does in the same
// situation (ScriptProvider.ts:35-88 @e1dea19f), which is not always what
// goscape does — see Parse.
var (
	// ErrNoServerCache: script.dat or script.idx is empty. Engine-TS prints
	// "No server cache found. Please build the cache first." and EXITS.
	ErrNoServerCache = errors.New("script: no server cache found (script.dat or script.idx is empty)")
	// ErrCompilerVersion: script.dat was written by another compiler version.
	// Engine-TS prints "Scripts were compiled with an incompatible RuneScript
	// compiler" and EXITS.
	ErrCompilerVersion = errors.New("script: scripts were compiled with an incompatible RuneScript compiler")
	// ErrPackTruncated: the pack's own framing is broken — script.dat shorter
	// than its 8-byte header, a negative entry count, or script.idx without a
	// size for every entry. Engine-TS reads past the end of the file outside
	// its try block and DIES of the uncaught RangeError.
	ErrPackTruncated = errors.New("script: script.dat / script.idx are truncated")
	// ErrScriptFailed: one script did not load. Engine-TS logs "Failed to
	// load script <id>, something may have been partially written", loads
	// NOTHING and returns -1.
	ErrScriptFailed = errors.New("script: failed to load script")
)

// maxScriptSize bounds the size script.idx may claim for one script. See
// Parse.
const maxScriptSize = 1 << 24

// Load reads script.dat and script.idx from cacheDir and hands them to Parse.
// A file that cannot be read is an error (and -1); Engine-TS dies of the
// exception fs.readFileSync throws.
//
// cacheDir is typically "data/pack/server" relative to the project root.
func (p *Provider) Load(cacheDir string) (int, error) {
	dat, err := os.ReadFile(filepath.Join(cacheDir, "script.dat"))
	if err != nil {
		return -1, fmt.Errorf("script.Load: read dat: %w", err)
	}
	idx, err := os.ReadFile(filepath.Join(cacheDir, "script.idx"))
	if err != nil {
		return -1, fmt.Errorf("script.Load: read idx: %w", err)
	}
	return p.Parse(dat, idx)
}

// Parse is ScriptProvider.parse (ScriptProvider.ts:41-88 @e1dea19f): it
// decodes every script of a pack and, only if EVERY one decodes, replaces the
// provider's tables and returns the number loaded. On any failure it returns
// -1 and an error and leaves the tables exactly as they were — the scripts of
// the last good load keep running; on a first load there are none.
//
// script.dat is [i32 entries][i32 compiler version][blob 0][blob 1]…, and
// script.idx is [i32, ignored][i32 size 0][i32 size 1]…; a size of zero is an
// empty slot.
//
// What the reference does, case by case (RUN: testdata/parse_fuzz.tsv.gz is
// its output on 79 packs):
//
//   - A script that does not decode (Decode's errors), or a NEGATIVE size:
//     the load is abandoned, nothing is replaced, -1. ErrScriptFailed.
//     One bad script therefore costs the whole pack, not just itself.
//   - A size that runs past the end of script.dat is not an error: the blob
//     is the bytes that are there followed by ZEROS up to the size, and it is
//     decoded like any other (a blob of zeros decodes — to a script with an
//     empty name and one PUSH_CONSTANT_INT per six bytes). The scripts after
//     it are all zeros.
//   - Every script is filed under its lookup key, the key -1 of a script
//     without a trigger included: the reference compares the signed key it
//     read with 0xffffffff, which it never equals. Nothing looks -1 up.
//   - A name or key used twice belongs to the later script.
//   - Bytes after the last script, and the count at the head of script.idx,
//     are ignored.
//
// DEVIATION (crash): where Engine-TS exits or dies, goscape returns an error
// and keeps running on the tables it has.
//   - ErrNoServerCache, ErrCompilerVersion: the reference calls
//     printFatalError, which is process.exit(1) — on a content reload as much
//     as at startup.
//   - ErrPackTruncated: the reference's reads of the pack header and of each
//     size are outside its try block; a short file is an uncaught RangeError
//     ("Out of bounds access"), a negative entry count an uncaught "Array
//     length must be a positive integer".
//
// DEVIATION (freeze): a size over maxScriptSize (16 MiB) fails the load
// (ErrScriptFailed). The reference allocates whatever the size says — up to
// 2 GiB — and decodes the zero padding one instruction per six bytes.
func (p *Provider) Parse(dat, idx []byte) (int, error) {
	if len(dat) == 0 || len(idx) == 0 {
		return -1, ErrNoServerCache
	}
	if len(dat) < 8 {
		return -1, fmt.Errorf("%w: script.dat is %d bytes", ErrPackTruncated, len(dat))
	}
	entries := int(int32(binary.BigEndian.Uint32(dat[0:4])))
	if version := int(int32(binary.BigEndian.Uint32(dat[4:8]))); version != CompilerVersion {
		return -1, fmt.Errorf("%w: got %d, want %d", ErrCompilerVersion, version, CompilerVersion)
	}
	if entries < 0 {
		return -1, fmt.Errorf("%w: %d entries", ErrPackTruncated, entries)
	}

	// The slots are allocated as the sizes are read, not up front: the entry
	// count is the file's word for it, and a count the idx cannot back fails
	// below long before it could size anything.
	scripts := make([]*ScriptFile, 0, min(entries, len(idx)/4))
	byKey := make(map[uint32]*ScriptFile)
	byName := make(map[string]*ScriptFile)

	idxOffset := 4
	datOffset := 8
	loaded := 0
	for id := range entries {
		if idxOffset+4 > len(idx) {
			return -1, fmt.Errorf("%w: script.idx has no size for script %d of %d", ErrPackTruncated, id, entries)
		}
		size := int(int32(binary.BigEndian.Uint32(idx[idxOffset : idxOffset+4])))
		idxOffset += 4
		if size == 0 {
			scripts = append(scripts, nil)
			continue
		}
		if size < 0 || size > maxScriptSize {
			p.logger().Warn("Failed to load script, something may have been partially written", "id", id, "size", size)
			return -1, fmt.Errorf("%w %d: size %d", ErrScriptFailed, id, size)
		}

		// Packet.gdata: what is there, then zeros; the position moves on by
		// the full size either way.
		blob := make([]byte, size)
		if datOffset < len(dat) {
			copy(blob, dat[datOffset:])
		}
		datOffset += size

		f, err := Decode(blob)
		if err != nil {
			p.logger().Warn("Failed to load script, something may have been partially written", "id", id, "err", err)
			return -1, fmt.Errorf("%w %d: %w", ErrScriptFailed, id, err)
		}
		scripts = append(scripts, f)
		byName[f.Name] = f
		byKey[f.LookupKey] = f
		loaded++
	}

	p.scripts = scripts
	p.byKey = byKey
	p.byName = byName
	return loaded, nil
}

// GetByTrigger performs the TS-standard three-step lookup for a trigger + type/category:
//  1. Specific: trigger | (0x2 << 8) | (typeID << 10)
//  2. Category: trigger | (0x1 << 8) | (categoryID << 10)
//  3. Global:   trigger
//
// Returns nil if no script is found at any level.
func (p *Provider) GetByTrigger(trigger ServerTriggerType, typeID, categoryID int) *ScriptFile {
	specific := LookupKeyForType(trigger, typeID)
	if f, ok := p.byKey[specific]; ok {
		return f
	}
	category := LookupKeyForCategory(trigger, categoryID)
	if f, ok := p.byKey[category]; ok {
		return f
	}
	if f, ok := p.byKey[uint32(trigger)]; ok {
		return f
	}
	return nil
}

// GetByTriggerSpecific returns the script for a single tier without the
// 3-level fallback that GetByTrigger does. Caller picks which tier by
// passing -1 for the others:
//   - typeID != -1: returns only the type-specific lookup (no fallback)
//   - else categoryID != -1: returns only the category lookup
//   - else: returns the global lookup
//
// Returns nil if the chosen tier has no registered script. Matches TS
// ScriptProvider.getByTriggerSpecific (ScriptProvider.ts:147-154).
//
// Used by Player.advanceStat to enforce the contract that
// [advancestat,<skill>] scripts must skill-key — a global [advancestat,_]
// script would fire on every stat advance regardless of which skill,
// which is almost certainly a bug not a feature. ChangeStat keeps the
// 3-tier GetByTrigger fallback because "any stat changed" handlers
// (combat-level recompute, regen) are meaningful.
func (p *Provider) GetByTriggerSpecific(trigger ServerTriggerType, typeID, categoryID int) *ScriptFile {
	if typeID != -1 {
		return p.byKey[LookupKeyForType(trigger, typeID)]
	}
	if categoryID != -1 {
		return p.byKey[LookupKeyForCategory(trigger, categoryID)]
	}
	return p.byKey[uint32(trigger)]
}

// GetByName returns the script with the given identifier, or nil if not found.
func (p *Provider) GetByName(name string) *ScriptFile {
	return p.byName[name]
}

// GetByLookupKey returns a script by its raw uint32 key (as stored in
// byKey). Returns nil if unknown. Used for trigger-based dispatch
// where the scriptID comes from an encoded (trigger | typeID) key.
func (p *Provider) GetByLookupKey(key uint32) *ScriptFile {
	return p.byKey[key]
}

// GetByID returns the script at the given script-id slot (the zero-
// based index in the loaded scripts array). Used by GOSUB_WITH_PARAMS,
// JUMP_WITH_PARAMS, QUEUE and similar opcodes whose operand is a raw
// script id, matching TS ScriptProvider.get(id). Returns nil if id is
// out of range or the script at that slot failed to decode.
func (p *Provider) GetByID(id uint32) *ScriptFile {
	if int(id) < 0 || int(id) >= len(p.scripts) {
		return nil
	}
	return p.scripts[id]
}

// Register adds a pre-built ScriptFile to the provider. Intended for tests
// that want to exercise the provider without loading a real cache.
// Duplicate names/keys overwrite; the caller is responsible.
func (p *Provider) Register(f *ScriptFile) {
	p.scripts = append(p.scripts, f)
	if f.Name != "" {
		p.byName[f.Name] = f
	}
	if f.LookupKey != 0xFFFFFFFF {
		p.byKey[f.LookupKey] = f
	}
}

// RegisterAt places a pre-built ScriptFile at the given script-id slot,
// growing the scripts slice as needed. Used by tests that target
// specific script ids via GOSUB/JUMP/QUEUE/TIMER ops which look up by
// id, not by LookupKey.
func (p *Provider) RegisterAt(id uint32, f *ScriptFile) {
	for uint32(len(p.scripts)) <= id {
		p.scripts = append(p.scripts, nil)
	}
	p.scripts[id] = f
	if f.Name != "" {
		p.byName[f.Name] = f
	}
	if f.LookupKey != 0xFFFFFFFF {
		p.byKey[f.LookupKey] = f
	}
}

// Count returns the number of successfully loaded scripts.
func (p *Provider) Count() int {
	count := 0
	for _, f := range p.scripts {
		if f != nil {
			count++
		}
	}
	return count
}

// Names returns the slice of all registered script names. Order is map
// iteration order (unstable). Used by NAI-114 Stage 3 instrumentation to
// filter for [opheldu,*] entries at boot. Tests should sort the result
// before comparing.
func (p *Provider) Names() []string {
	out := make([]string, 0, len(p.byName))
	for name := range p.byName {
		out = append(out, name)
	}
	return out
}
