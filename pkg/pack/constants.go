package pack

import (
	"fmt"
	"path/filepath"
	"strings"
)

// Constants maps a constant name (without leading "^") to its raw
// textual value. Substitution into config values is done via
// substituteConstants.
//
// TS source: tools/pack/config/PackShared.ts:86 (CONSTANTS module-level
// map). NAI-192 keeps the map non-global — caller threads it through
// LoadConstants → ReadTypedConfigs.
type Constants map[string]string

// LoadConstants walks <srcDir>/scripts recursively for *.constant
// files, parses `name=value` lines, and returns the aggregated map.
//
// This is a literal port of the constant loader inline in packConfigs
// (PackShared.ts:264-288 @e1dea19f), which reads through NameMap.loadDir — 'ascii' decoding,
// empty lines dropped — and then, per line:
//   - a line starting with `//` is skipped (no trimming first: an indented
//     comment or a whitespace-only line is NOT skipped and fails the next
//     rule);
//   - the line is split on every `=` and must have exactly two parts, else
//     "Bad constant declaration on line: <line>" — so a value cannot
//     contain `=`;
//   - both parts are trimmed, one leading `^` is dropped from the name;
//   - a repeated name is "Duplicate constant found: <name>".
//
// An inline `// comment` after the value is part of the value here (the
// compiler-side loader, which reads through loadDirExtFull, strips it).
//
// Missing <srcDir>/scripts directory returns an empty map without
// error.
func LoadConstants(srcDir string) (Constants, error) {
	c := Constants{}
	scriptsDir := filepath.Join(srcDir, "scripts")
	if !FileExists(scriptsDir) {
		return c, nil
	}
	var outerErr error
	NameMapLoadDir(scriptsDir, ".constant", func(lines []string, _, _ string) {
		if outerErr != nil {
			return
		}
		for _, line := range lines {
			if line == "" || strings.HasPrefix(line, "//") {
				continue
			}
			parts := strings.Split(line, "=")
			if len(parts) != 2 {
				outerErr = fmt.Errorf("bad constant declaration on line: %s", line)
				return
			}
			name := strings.TrimPrefix(strings.TrimSpace(parts[0]), "^")
			value := strings.TrimSpace(parts[1])
			if _, dup := c[name]; dup {
				outerErr = fmt.Errorf("duplicate constant found: %s", name)
				return
			}
			c[name] = value
		}
	})
	if outerErr != nil {
		return nil, outerErr
	}
	return c, nil
}

// substituteConstants scans value for `^NAME` runs (terminators: '\r'
// '\n' ',' ' ' end-of-string) and replaces with c[NAME] when present.
// Absent names leave the literal `^NAME` in place — TS parity, no
// error.
//
// TS source: tools/pack/config/PackShared.ts:200-223.
func substituteConstants(value string, c Constants) string {
	if !strings.ContainsRune(value, '^') {
		return value
	}
	var b strings.Builder
	b.Grow(len(value))
	i := 0
	for i < len(value) {
		if value[i] != '^' {
			b.WriteByte(value[i])
			i++
			continue
		}
		// Scan to terminator.
		end := i + 1
		for end < len(value) {
			ch := value[end]
			if ch == '\r' || ch == '\n' || ch == ',' || ch == ' ' {
				break
			}
			end++
		}
		name := value[i+1 : end]
		if sub, ok := c[name]; ok {
			b.WriteString(sub)
		} else {
			b.WriteString(value[i:end])
		}
		i = end
	}
	return b.String()
}
