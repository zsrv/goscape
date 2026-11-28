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
// 27 at the rev-254 pin-advance: `@lostcityrs/runescript@0.9.6` emits the
// 750291c marker bump (no layout change) and the 2e3bcf43 reference cache
// header reads 27. Keep in lockstep with pkg/pack/.../jag_file_writer.go
// jagFileVersion.
const CompilerVersion = 27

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

// maxScriptBlob bounds one script's size as script.idx gives it. See Load.
const maxScriptBlob = 16 << 20

// The two packs the reference does not survive: ScriptProvider.parse calls
// printFatalError — process.exit(1) — on them. Load returns these; a server
// that is starting does not start (modules/world NewServer).
var (
	// ErrNoServerCache: script.dat or script.idx is empty ('No server cache
	// found. Please build the cache first.').
	ErrNoServerCache = errors.New("script.Load: no server cache found (empty script.dat or script.idx)")
	// ErrCompilerVersion: the scripts were compiled by another compiler
	// version.
	ErrCompilerVersion = errors.New("script.Load: scripts were compiled with an incompatible script compiler")
)

// Load reads script.dat and script.idx from cacheDir and replaces the
// provider's scripts with what they hold. It is ScriptProvider.load / parse
// (Engine-TS src/engine/script/ScriptProvider.ts:35-91 @1d25566c):
//
//	script.dat  [s32 entries][s32 compiler version][blob 0][blob 1]...
//	script.idx  [4 bytes, skipped][s32 size 0][s32 size 1]...
//
// For each id below `entries`: a size of 0 is no script; otherwise `size`
// bytes are taken from the dat and decoded. The reference builds its three
// tables aside and installs them only when EVERY script has decoded: one
// script that throws (ScriptFile.decode on a short or broken blob, a negative
// size) is caught, logged — "Failed to load script <id>, something may have
// been partially written" — and parse returns -1 with the tables as they
// were. At start-up that is a server without scripts ("There was an issue
// while reloading scripts."); on a reload the scripts of the previous load
// stay in force. Load returns (-1, error) in that case and changes nothing.
//
// goscape skipped the script that failed and installed the rest, so a pack
// with one bad script ran with that script missing (and its trigger silently
// dead) where the reference refuses the pack; and it filled its tables in
// place, so a failed reload left a mixture — and names that no longer exist
// stayed in the name table for ever.
//
// A blob that reaches past the end of the dat is NOT an error in the
// reference: Packet.gdata copies what there is and leaves the rest of the
// buffer zero, and the zero-padded blob is decoded like any other (it usually
// decodes — to a run of `push_constant_int 0`). Reproduced.
//
// Every script is filed under its lookup key, the -1 of a script without a
// trigger included: the reference compares the key, read signed, with
// 0xffffffff, which it never equals.
//
// An empty file or another compiler version is printFatalError in the
// reference — process.exit(1), at start-up and on a reload alike:
// ErrNoServerCache, ErrCompilerVersion.
//
// DEVIATION (deliberate, crash class): the malformed packs that kill the
// reference with an uncaught exception, or make it allocate without bound,
// fail the load here like any bad script — (-1, error), tables untouched:
//   - a missing file; a dat or idx too short for its header;
//   - an idx with fewer sizes than the dat's entry count (idx.g4s() throws a
//     RangeError out of parse), which also covers a negative count (new
//     Array(-1) throws) and an absurd one;
//   - a size above 16 MiB (the reference allocates what the size says and
//     decodes the zero padding, one instruction per six bytes).
//
// And on a RELOAD goscape survives the two packs the reference exits on: the
// caller reports the issue and the scripts of the last good load stay.
func (p *Provider) Load(cacheDir string) (int, error) {
	datPath := filepath.Join(cacheDir, "script.dat")
	idxPath := filepath.Join(cacheDir, "script.idx")

	dat, err := os.ReadFile(datPath)
	if err != nil {
		return -1, fmt.Errorf("script.Load: read dat: %w", err)
	}
	idx, err := os.ReadFile(idxPath)
	if err != nil {
		return -1, fmt.Errorf("script.Load: read idx: %w", err)
	}
	return p.parse(dat, idx)
}

// parse is ScriptProvider.parse; see Load.
func (p *Provider) parse(dat, idx []byte) (int, error) {
	if len(dat) == 0 || len(idx) == 0 {
		return -1, ErrNoServerCache
	}
	if len(dat) < 8 {
		return -1, fmt.Errorf("script.Load: dat file too short (%d bytes)", len(dat))
	}
	if len(idx) < 4 {
		return -1, fmt.Errorf("script.Load: idx file too short (%d bytes)", len(idx))
	}

	entryCount := int(int32(binary.BigEndian.Uint32(dat[0:4])))
	version := int(binary.BigEndian.Uint32(dat[4:8]))
	if version != CompilerVersion {
		return -1, fmt.Errorf("%w: got version %d, want %d", ErrCompilerVersion, version, CompilerVersion)
	}
	if entryCount < 0 || entryCount > (len(idx)-4)/4 {
		return -1, fmt.Errorf("script.Load: dat says %d scripts, idx holds %d sizes", entryCount, (len(idx)-4)/4)
	}

	scripts := make([]*ScriptFile, entryCount)
	byName := make(map[string]*ScriptFile, entryCount)
	byKey := make(map[uint32]*ScriptFile, entryCount)

	datOffset := 8
	loaded := 0
	for id := range entryCount {
		size := int(int32(binary.BigEndian.Uint32(idx[4+4*id:])))
		if size == 0 {
			continue
		}
		fail := func(err error) (int, error) {
			// TS: console.error(err); printWarning(`Warning: Failed to load script ${id}, ...`)
			p.logger().Warn("script.Load: failed to load script, something may have been partially written; no script of this pack is installed", "id", id, "err", err)
			return -1, fmt.Errorf("script.Load: script %d: %w", id, err)
		}
		if size < 0 {
			return fail(fmt.Errorf("size %d (RangeError: Invalid typed array length)", size))
		}
		if size > maxScriptBlob {
			return fail(fmt.Errorf("size %d is over the %d bytes Load accepts", size, maxScriptBlob))
		}
		// `dat.gdata(data, 0, data.length)`: what the dat still has, the rest zero.
		blob := make([]byte, size)
		if datOffset < len(dat) {
			copy(blob, dat[datOffset:])
		}
		datOffset += size

		f, err := Decode(blob)
		if err != nil {
			return fail(err)
		}
		scripts[id] = f
		byName[f.Name] = f
		byKey[f.LookupKey] = f
		loaded++
	}

	p.scripts, p.byName, p.byKey = scripts, byName, byKey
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
