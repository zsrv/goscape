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

// The ways a script pack fails to load. ScriptProvider.parse
// (ScriptProvider.ts:41-88 @9aadcec4) has three, and goscape answers all of
// them with -1 and one of these errors, the Provider keeping whatever it held:
//
//   - ErrScriptPackDecode: a script could not be decoded. parse catches the
//     throw, prints it with "Failed to load script <id>, something may have
//     been partially written" and returns -1, abandoning the scripts it had
//     already read from this pack.
//   - ErrScriptPackFatal: an empty script.dat or script.idx, or another
//     compiler's version. parse calls printFatalError, which ends the process.
//   - ErrScriptPackRange: a read past the end of script.idx, or a script count
//     below zero. These throw OUTSIDE parse's try/catch, so the exception
//     leaves ScriptProvider.load.
//
// What a caller does with them:
//
//   - At START-UP an ErrScriptPackFatal stops the server, as it stops the
//     reference: printFatalError prints "No server cache found. Please build
//     the cache first." or "Fatal: Scripts were compiled with an incompatible
//     RuneScript compiler. ..." and exits with status 1 (RUN at the pin: the
//     engine started on an empty script.dat and on one whose version word was
//     changed).
//   - DEVIATION (crash): the packs that kill the reference with an UNCAUGHT
//     exception — a missing file (ENOENT out of Packet.load; RUN), a dat or
//     idx too short for its header, an idx with fewer sizes than the dat's
//     script count, a negative count — fail the load here like any bad
//     script: (-1, ErrScriptPackRange or the read error), tables untouched.
//     The server starts, without scripts, and says so.
//   - DEVIATION (crash): on a RELOAD goscape survives all of them, the two the
//     reference exits on included: the caller reports the issue ("There was
//     an issue while reloading scripts.") and the scripts of the last good
//     load stay.
var (
	ErrScriptPackDecode = errors.New("script.Load: a script could not be decoded")
	ErrScriptPackFatal  = errors.New("script.Load: no script pack, or one from another compiler version")
	ErrScriptPackRange  = errors.New("script.Load: script.idx does not cover the pack's script count")
)

// maxScriptPadding is how far past the end of script.dat a script's indexed
// size may reach and still be decoded. The reference copies what bytes there
// are into a zeroed buffer of the indexed size (`new Uint8Array(size)`,
// Packet.gdata's subarray) and decodes that, so a pack whose last script lost
// its tail is decoded with zeros for the missing bytes — and goscape does the
// same.
//
// DEVIATION (freeze / memory): the reference does that for ANY size up to
// 2 GiB, allocating the buffer and reading zeros as instructions. goscape
// stops at 1 MiB of padding and fails the load (ErrScriptPackDecode).
const maxScriptPadding = 1 << 20

// Load reads script.dat and script.idx from cacheDir and loads them with
// Parse. Returns -1 and an error when a file cannot be read.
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

// Parse loads a script pack as ScriptProvider.parse does
// (ScriptProvider.ts:41-88 @9aadcec4) and returns the number of scripts
// loaded, or -1 and an error.
//
//	script.dat  [s32 script count][s32 compiler version][script 0][script 1]...
//	script.idx  [4 bytes, skipped][s32 size of script 0][s32 size of script 1]...
//
// A pack is loaded whole or not at all: the scripts and the two lookup tables
// are built aside and replace the Provider's only when every script decoded.
// One script that does not decode fails the load, and the Provider keeps what
// it held before — nothing, on a server that is starting; the previous pack,
// on a ::reload.
//
// Details that follow the reference:
//   - a size of 0 is an empty slot; a size below zero fails the load;
//   - a script reaching past the end of script.dat is decoded with zeros for
//     the missing bytes (see maxScriptPadding), and so is every script after
//     it;
//   - a later script of the same name or lookup key replaces the earlier one
//     in the tables (both stay reachable by id);
//   - a script with no trigger (lookup key -1) is entered in the key table
//     under -1 all the same: parse compares the signed key with 0xffffffff,
//     which no signed key equals. No lookup asks for that key.
func (p *Provider) Parse(dat, idx []byte) (int, error) {
	if len(dat) == 0 || len(idx) == 0 {
		return -1, fmt.Errorf("%w: empty file", ErrScriptPackFatal)
	}
	if len(dat) < 8 {
		// dat.g4s() past the end of the file
		return -1, fmt.Errorf("%w: script.dat is %d bytes", ErrScriptPackRange, len(dat))
	}
	entries := int(int32(binary.BigEndian.Uint32(dat[0:4])))
	if version := int(int32(binary.BigEndian.Uint32(dat[4:8]))); version != CompilerVersion {
		return -1, fmt.Errorf("%w: got %d, want %d", ErrScriptPackFatal, version, CompilerVersion)
	}
	if entries < 0 {
		// new Array(entries)
		return -1, fmt.Errorf("%w: a script count of %d", ErrScriptPackRange, entries)
	}

	// Never more slots than script.idx has sizes for: the read of the first
	// missing size is what fails the load below.
	scripts := make([]*ScriptFile, min(entries, len(idx)/4))
	byName := make(map[string]*ScriptFile)
	byKey := make(map[uint32]*ScriptFile)

	loaded := 0
	datPos := 8
	for id := range entries {
		idxPos := 4 + 4*id
		if idxPos+4 > len(idx) {
			return -1, fmt.Errorf("%w: %d scripts, sizes for %d", ErrScriptPackRange, entries, id)
		}
		size := int(int32(binary.BigEndian.Uint32(idx[idxPos : idxPos+4])))
		if size == 0 {
			continue
		}
		fail := func(err error) (int, error) {
			p.logger().Warn("script.Load: failed to load a script, something may have been partially written", "id", id, "err", err)
			return -1, fmt.Errorf("%w: script %d: %w", ErrScriptPackDecode, id, err)
		}
		if size < 0 {
			// new Uint8Array(size)
			return fail(fmt.Errorf("a size of %d", size))
		}
		have := dat[min(datPos, len(dat)):min(datPos+size, len(dat))]
		blob := have
		if len(have) < size {
			if size-len(have) > maxScriptPadding {
				return fail(fmt.Errorf("%d bytes indexed, %d left in script.dat", size, len(have)))
			}
			blob = make([]byte, size)
			copy(blob, have)
		}
		datPos += size

		f, err := Decode(blob)
		if err != nil {
			return fail(err)
		}
		scripts[id] = f
		byName[f.Name] = f
		byKey[f.LookupKey] = f
		loaded++
	}

	p.scripts = scripts
	p.byName = byName
	p.byKey = byKey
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
