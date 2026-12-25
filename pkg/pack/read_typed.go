package pack

import (
	"fmt"
	"path/filepath"
	"strings"
)

// ParseFn is the per-key=value callback used by ReadTypedConfigs.
//
// Return convention:
//   - ok=true, err=nil  → accepted; value goes into the ConfigLine
//   - ok=false, err=nil → invalid key  (TS parity for `undefined` →
//     "Invalid property key")
//   - err != nil        → invalid value (TS parity for `null`      →
//     "Invalid property value")
//
// TS source: tools/pack/config/PackShared.ts:135 (ConfigParseCallback).
type ParseFn func(key, value string) (ConfigValue, bool, error)

// ReadTypedConfigs walks <srcDir>/scripts/*.<ext>, splits each file
// into [name]-delimited blocks, applies constants substitution to
// every value, calls parseFn per key=value line, and enforces
// required-properties at block close. Returns map[debugname][]ConfigLine.
//
// NAI-192-D-COMMENT-STRIP-EAGER: CLOSED by the 289 sync. goscape used to
// route config files through LoadDirExtFull, which trims each line and strips
// // and /* */ comments; TS PackShared.readConfigs uses raw readline with only
// an empty-line and //-prefix skip. The old note called this harmless "for
// varn/vars whose values cannot contain comment markers" — Content 2b62ae68d
// falsified it: fishing_equipment.struct gained a param value ending in a
// space, and the trim cost one byte of server/struct.dat against the
// reference. Config families now use LoadDirExtConfig, which implements the
// readConfigs contract exactly. Scripts still use LoadDirExtFull.
//
// Errors read "<file>:<line>: <message>" (Codec.ts parseStepError @fba2f4a3).
//
// TS source: tools/pack/config/PackShared.ts:141-247.
func ReadTypedConfigs(srcDir, ext string, required []string, parseFn ParseFn, c Constants) (map[string][]ConfigLine, error) {
	configs := map[string][]ConfigLine{}
	owner := map[string]string{} // the file each config is in
	scriptsDir := filepath.Join(srcDir, "scripts")
	if !FileExists(scriptsDir) {
		return configs, nil
	}
	var outerErr error
	LoadDirExtConfig(scriptsDir, ext, func(lines []string, file string) {
		if outerErr != nil {
			return
		}
		fail := func(line int, format string, args ...any) bool {
			outerErr = fmt.Errorf("%s:%d: "+format, append([]any{file, line}, args...)...)
			return false
		}
		current := ""
		var block []ConfigLine

		flush := func() bool {
			if current == "" {
				return true
			}
			for _, prop := range required {
				found := false
				for _, ln := range block {
					if ln.Key == prop {
						found = true
						break
					}
				}
				if !found {
					// TS gives no line either: parseStepError(file, -1, ...).
					return fail(0, "Missing required property: %s", prop)
				}
			}
			configs[current] = block
			return true
		}

		for i, line := range lines {
			if line == "" || strings.HasPrefix(line, "//") {
				continue
			}
			if strings.HasPrefix(line, "[") {
				if !strings.HasSuffix(line, "]") {
					fail(i+1, "Missing closing bracket: %s", line)
					return
				}
				if !flush() {
					return
				}
				name := line[1 : len(line)-1]
				if name == "" {
					fail(i+1, "No config name")
					return
				}
				if other, dup := owner[name]; dup {
					if other == file {
						fail(i+1, "Duplicate config found: %s", name)
					} else {
						fail(i+1, "Duplicate config found: %s (also in %s)", name, other)
					}
					return
				}
				owner[name] = file
				current = name
				block = nil
				continue
			}
			key, value, ok := strings.Cut(line, "=")
			if !ok {
				fail(i+1, "Missing property separator: %s", line)
				return
			}
			value = substituteConstants(value, c)

			parsed, parseOk, perr := parseFn(key, value)
			if perr != nil {
				fail(i+1, "Invalid property value: %s", line)
				return
			}
			if !parseOk {
				fail(i+1, "Invalid property key: %s", line)
				return
			}
			block = append(block, ConfigLine{Key: key, Value: parsed})
		}
		flush()
	})
	if outerErr != nil {
		return nil, outerErr
	}
	return configs, nil
}
