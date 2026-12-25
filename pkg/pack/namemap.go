package pack

import (
	"math"
	"os"
	"strconv"
	"strings"

	"github.com/zsrv/goscape/pkg/util/jsnum"
)

// NameMapCallback is the per-file callback for LoadDirExact /
// NameMapLoadDir. It receives the raw line slice, the file basename,
// and the parent directory path.
type NameMapCallback func(src []string, file, path string)

// LoadOrder reads numeric-only lines from path (one int per line,
// blank lines filtered). Returns nil for missing path.
//
// TS source: tools/pack/NameMap.ts:loadOrder.
func LoadOrder(path string) []int {
	if !FileExists(path) {
		return nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	out := []int{}
	for _, line := range splitLinesCRLF(decodeASCII(data)) {
		if line == "" {
			continue
		}
		// TS NameMap.ts:12: .map(x => parseInt(x)) — a line such as "12 "
		// or "12 // note" is 12. A line with no number is NaN in TS; it is
		// skipped here (no pack id is NaN).
		n := jsnum.ParseInt(line)
		if math.IsNaN(n) {
			continue
		}
		out = append(out, jsnum.ToInt(n))
	}
	return out
}

// LoadPack reads "id=name" lines into a sparse string slice indexed by
// id. Gaps in id space are represented by empty strings. Returns nil
// for missing path.
//
// TS source: tools/pack/NameMap.ts:loadPack.
func LoadPack(path string) []string {
	if !FileExists(path) {
		return nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	out := []string{}
	for _, line := range splitLinesCRLF(decodeASCII(data)) {
		if line == "" {
			continue
		}
		// `const [id, name] = x.split('=')`: the name ends at a second '='.
		parts := strings.Split(line, "=")
		if len(parts) < 2 {
			continue
		}
		idStr, name := parts[0], parts[1]
		id, err := strconv.Atoi(idStr)
		if err != nil {
			continue
		}
		for len(out) <= id {
			out = append(out, "")
		}
		out[id] = name
	}
	return out
}

// NameMapLoadDir invokes cb for each file under path with the given
// extension. Empty lines are filtered out before the callback.
//
// TS source: tools/pack/NameMap.ts:loadDir. Renamed in goscape to
// disambiguate from Parse.LoadDir (which has different callback shape).
func NameMapLoadDir(path, ext string, cb NameMapCallback) {
	for _, f := range ListDir(path) {
		if strings.HasSuffix(f, "/") {
			continue
		}
		if !strings.HasSuffix(f, ext) {
			continue
		}
		data, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		lines := splitLinesCRLF(decodeASCII(data))
		filtered := make([]string, 0, len(lines))
		for _, l := range lines {
			if l != "" {
				filtered = append(filtered, l)
			}
		}
		dir, base, _ := strings.CutLast(f, "/")
		cb(filtered, base, dir)
	}
}

// LoadDirExact is NameMapLoadDir but does NOT filter empty lines
// (TS-parity per spec §8.1 namemap_test (d)).
//
// TS source: tools/pack/NameMap.ts:loadDirExact.
func LoadDirExact(path, ext string, cb NameMapCallback) {
	for _, f := range ListDir(path) {
		if strings.HasSuffix(f, "/") {
			continue
		}
		if !strings.HasSuffix(f, ext) {
			continue
		}
		data, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		dir, base, _ := strings.CutLast(f, "/")
		cb(splitLinesCRLF(decodeASCII(data)), base, dir)
	}
}
