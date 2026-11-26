package packall

import (
	"archive/zip"
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"github.com/zsrv/goscape/pkg/pack"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestPackAll_Ref244FullTreeParity is the B6 full-tree byte-parity acceptance
// gate. It runs PackAll over the real 244 content and asserts that the output
// matches the reference cache captured from Engine-TS 9aadcec4.
//
// The test is skipped unless GOSCAPE_REF244_DIR is set to the engine directory
// of a Server244-ref checkout, e.g.:
//
//	GOSCAPE_REF244_DIR=/path/to/Server244-ref/engine go test ./pkg/packall/ \
//	  -run Ref244FullTreeParity -v -count=1
//
// Content is derived as $GOSCAPE_REF244_DIR/../content. rawDir is the repo's
// data/raw (contains the wordenc blob; not the engine copy).
//
// Content is packed from a private copy: the packer regenerates pack/*.pack
// index files inside its source tree, and the reference checkout must stay
// untouched.
//
// server/script.dat and server/script.idx are not in the manifest. Every
// packed script embeds the path of its source file; TS records it as an
// absolute path of the machine that built the reference (the RuneScriptKt
// jar resolves its source directory), and goscape
// deliberately records it relative to the scripts root. Two TS builds in
// different directories do not agree on those two files either, so no
// checksum of them can be pinned. They are compared structurally against the
// reference tree instead (assertion E): same count, compiler version and
// unused ids, every name and body byte equal, and each source path equal
// once the reference's scripts root - one common prefix - is removed.
//
// Exemptions (not compared byte-for-byte against the manifest):
//   - .stamps/pack-format.txt — goscape's packer-format stamp (pack.BeginPack);
//     TS has no such file at this pin.
//   - server/build          — 4-byte wall-clock timestamp; asserted to be exactly 4 bytes.
//   - ondemand.zip          — zip container bytes differ (Go archive/zip vs fflate);
//     entry-level content parity is verified via ref244_ondemand_entries.txt.
//   - server/maps/free2play.csv  — goscape-extra runtime copy; not in TS pack output.
//   - server/maps/multiway.csv   — goscape-extra runtime copy; not in TS pack output.
//     See pkg/pack/maps/pack.go for the deviation rationale.
func TestPackAll_Ref244FullTreeParity(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping full-tree parity test in short mode (takes ~10-20s)")
	}

	ref := os.Getenv("GOSCAPE_REF244_DIR")
	if ref == "" {
		t.Skip("GOSCAPE_REF244_DIR not set; to run: " +
			"GOSCAPE_REF244_DIR=/path/to/Server244-ref/engine " +
			"go test ./pkg/packall/ -run Ref244FullTreeParity -v -count=1")
	}

	refContentDir := filepath.Join(ref, "..", "content")
	if _, err := os.Stat(refContentDir); err != nil {
		t.Fatalf("contentDir %q not found (derived from GOSCAPE_REF244_DIR/../content): %v", refContentDir, err)
	}
	// Pack a private copy: PackAll writes the generated pack/*.pack indexes
	// back into its source tree, and the reference checkout must stay
	// untouched.
	contentDir := filepath.Join(t.TempDir(), "content")
	if err := copyContentTree(refContentDir, contentDir); err != nil {
		t.Fatalf("copy content tree: %v", err)
	}

	// rawDir is the goscape repo's data/raw, not the engine's copy.
	// Resolve it relative to this test file's package directory.
	repoRoot := filepath.Join(filepath.Dir(ref), "..", "..", "..", "..", "..", "zsrv", "goscape")
	rawDir := filepath.Join(repoRoot, "data", "raw")
	// Prefer the environment or a well-known path; fall back to a path next
	// to the test binary's module root. The most robust approach is to derive
	// it from the source tree via a relative path from this file's package.
	// Since tests run with cwd = the package directory, use a relative path.
	rawDirRelative := filepath.Join("..", "..", "data", "raw")
	if abs, err := filepath.Abs(rawDirRelative); err == nil {
		if _, statErr := os.Stat(abs); statErr == nil {
			rawDir = abs
		}
	}
	if _, err := os.Stat(rawDir); err != nil {
		t.Fatalf("rawDir %q not found: %v (rawDir must be the goscape repo's data/raw)", rawDir, err)
	}

	outDir := t.TempDir()
	// dataPackDir: RunServerCompiler reads back the cache PackConfigs just wrote,
	// so pass outDir (same as the smoke test).
	// The pinned reference tree is the one content that passes Engine-TS's
	// build verification, so it packs under the TS defaults (all on): this
	// is also the gate that every pinned checksum, pack-id, folder and
	// texture check holds for it.
	if err := PackAll(contentDir, outDir, outDir, rawDir, pack.DefaultVerify()); err != nil {
		t.Fatalf("PackAll: %v", err)
	}

	// symbolsDir is a sibling of outDir named "symbols" — PackAll writes it
	// via filepath.Join(filepath.Dir(outDir), "symbols"). Since outDir is a
	// TempDir (e.g. /tmp/TestXxx123/001) the sibling lives at
	// /tmp/TestXxx123/symbols. We must create it at the same base.
	symbolsDir := filepath.Join(filepath.Dir(outDir), "symbols")

	// ── 1. Load manifest ────────────────────────────────────────────────────
	manifest, err := loadRef244Manifest(t)
	if err != nil {
		t.Fatalf("load manifest: %v", err)
	}

	// ── 2. Assertion A: every manifest file matches sha256 ──────────────────
	var mismatches []string
	for relPath, wantHex := range manifest {
		// Map manifest path prefix to output directory:
		//   "data/pack/..."     → outDir/<rest>
		//   "data/symbols/..."  → symbolsDir/<rest>
		var absPath string
		switch {
		case strings.HasPrefix(relPath, "data/pack/"):
			absPath = filepath.Join(outDir, strings.TrimPrefix(relPath, "data/pack/"))
		case strings.HasPrefix(relPath, "data/symbols/"):
			absPath = filepath.Join(symbolsDir, strings.TrimPrefix(relPath, "data/symbols/"))
		default:
			t.Errorf("manifest path %q has unexpected prefix (not data/pack/ or data/symbols/)", relPath)
			continue
		}

		gotHex, hashErr := sha256File(absPath)
		if hashErr != nil {
			mismatches = append(mismatches, fmt.Sprintf("MISSING  %s: %v", relPath, hashErr))
			continue
		}
		if gotHex != wantHex {
			mismatches = append(mismatches, fmt.Sprintf("SHA_MISMATCH %s\n  want %s\n  got  %s", relPath, wantHex, gotHex))
		}
	}
	if len(mismatches) > 0 {
		limit := min(len(mismatches), 10)
		t.Errorf("%d manifest file(s) failed parity (showing first %d):\n%s",
			len(mismatches), limit, strings.Join(mismatches[:limit], "\n"))
	}

	// ── 3. Assertion B: no unexpected extra files ────────────────────────────
	// Walk outDir and symbolsDir; every file must either be in the manifest or
	// on the explicit allowlist below.
	//
	// Allowlisted extras (relative to outDir for data/pack paths):
	//   server/build              — wall-clock timestamp, size-checked separately
	//   ondemand.zip              — zip container bytes differ; content-checked separately
	//   server/maps/free2play.csv — goscape runtime copy (pkg/pack/maps/pack.go:72)
	//   server/maps/multiway.csv  — goscape runtime copy (pkg/pack/maps/pack.go:72)
	//   .stamps/pack-format.txt   — goscape's packer-format stamp; no TS counterpart
	//   server/script.dat, .idx   — compared structurally (assertion E)
	allowlisted := map[string]bool{
		"data/pack/server/build":              true,
		"data/pack/ondemand.zip":              true,
		"data/pack/server/maps/free2play.csv": true,
		"data/pack/server/maps/multiway.csv":  true,
		// goscape's packer-format stamp (pack.BeginPack / format_stamp.go).
		"data/pack/.stamps/pack-format.txt": true,
		// Compared structurally in assertion E, not by checksum.
		"data/pack/server/script.dat": true,
		"data/pack/server/script.idx": true,
	}

	var unexpected []string
	walkExtra := func(root, prefix string) {
		_ = filepath.Walk(root, func(path string, info os.FileInfo, walkErr error) error {
			if walkErr != nil || info.IsDir() {
				return walkErr
			}
			rel, _ := filepath.Rel(root, path)
			manifestKey := prefix + "/" + filepath.ToSlash(rel)
			_, inManifest := manifest[manifestKey]
			if !inManifest && !allowlisted[manifestKey] {
				unexpected = append(unexpected, manifestKey)
			}
			return nil
		})
	}
	walkExtra(outDir, "data/pack")
	if _, statErr := os.Stat(symbolsDir); statErr == nil {
		walkExtra(symbolsDir, "data/symbols")
	}
	if len(unexpected) > 0 {
		t.Errorf("%d unexpected extra file(s) in output tree:\n  %s",
			len(unexpected), strings.Join(unexpected, "\n  "))
	}

	// ── 4. Assertion C: server/build is exactly 4 bytes ─────────────────────
	buildPath := filepath.Join(outDir, "server", "build")
	if fi, statErr := os.Stat(buildPath); statErr != nil {
		t.Errorf("server/build missing: %v", statErr)
	} else if fi.Size() != 4 {
		t.Errorf("server/build size = %d, want 4", fi.Size())
	}

	// ── 5. Assertion D: ondemand.zip entry-level content parity ─────────────
	checkOndemandZip(t, filepath.Join(outDir, "ondemand.zip"))

	// ── 6. Assertion E: script.dat / script.idx modulo the source path ───────
	assertScriptsMatchModuloSourcePath(t,
		filepath.Join(ref, "data", "pack", "server"),
		filepath.Join(outDir, "server"))
}

// loadRef244Manifest reads testdata/ref244_manifest.txt and returns a map from
// manifest path (e.g. "data/pack/client/config") to its expected sha256 hex.
// The map doubles as a membership set for "in manifest" queries in the
// extra-files walk (presence check via _, ok := manifest[key]).
func loadRef244Manifest(t *testing.T) (map[string]string, error) {
	t.Helper()
	f, err := os.Open(filepath.Join("testdata", "ref244_manifest.txt"))
	if err != nil {
		return nil, err
	}
	defer f.Close()

	m := make(map[string]string)
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) != 2 {
			return nil, fmt.Errorf("manifest: malformed line %q", line)
		}
		m[fields[1]] = fields[0]
	}
	return m, scanner.Err()
}

// checkOndemandZip opens outDir/ondemand.zip and verifies that its entry set
// and per-entry sha256 of uncompressed bytes match testdata/ref244_ondemand_entries.txt.
func checkOndemandZip(t *testing.T, zipPath string) {
	t.Helper()

	// Load expected entries: "name size sha256" per line.
	type wantEntry struct {
		size int64
		sha  string
	}
	want := make(map[string]wantEntry)
	ef, err := os.Open(filepath.Join("testdata", "ref244_ondemand_entries.txt"))
	if err != nil {
		t.Fatalf("open ref244_ondemand_entries.txt: %v", err)
	}
	defer ef.Close()

	scanner := bufio.NewScanner(ef)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		var name, shaHex string
		var size int64
		if _, scanErr := fmt.Sscanf(line, "%s %d %s", &name, &size, &shaHex); scanErr != nil {
			t.Fatalf("ref244_ondemand_entries.txt: malformed line %q: %v", line, scanErr)
		}
		want[name] = wantEntry{size: size, sha: shaHex}
	}
	if scanErr := scanner.Err(); scanErr != nil {
		t.Fatalf("scan ref244_ondemand_entries.txt: %v", scanErr)
	}

	// Open the actual zip.
	zipData, err := os.ReadFile(zipPath)
	if err != nil {
		t.Fatalf("ondemand.zip missing: %v", err)
	}
	zr, err := zip.NewReader(readerAtBytes(zipData), int64(len(zipData)))
	if err != nil {
		t.Fatalf("ondemand.zip: zip.NewReader: %v", err)
	}

	got := make(map[string]struct{})
	var errs []string
	for _, f := range zr.File {
		got[f.Name] = struct{}{}
		w, ok := want[f.Name]
		if !ok {
			errs = append(errs, fmt.Sprintf("ondemand.zip: unexpected entry %q", f.Name))
			continue
		}
		rc, openErr := f.Open()
		if openErr != nil {
			errs = append(errs, fmt.Sprintf("ondemand.zip: open entry %q: %v", f.Name, openErr))
			continue
		}
		h := sha256.New()
		n, copyErr := io.Copy(h, rc)
		rc.Close()
		if copyErr != nil {
			errs = append(errs, fmt.Sprintf("ondemand.zip: read entry %q: %v", f.Name, copyErr))
			continue
		}
		if n != w.size {
			errs = append(errs, fmt.Sprintf("ondemand.zip: entry %q size %d want %d", f.Name, n, w.size))
		}
		gotSha := hex.EncodeToString(h.Sum(nil))
		if gotSha != w.sha {
			errs = append(errs, fmt.Sprintf("ondemand.zip: entry %q sha mismatch\n  want %s\n  got  %s", f.Name, w.sha, gotSha))
		}
	}

	// Check for missing entries.
	for name := range want {
		if _, ok := got[name]; !ok {
			errs = append(errs, fmt.Sprintf("ondemand.zip: missing entry %q", name))
		}
	}

	if len(errs) > 0 {
		limit := min(len(errs), 10)
		t.Errorf("ondemand.zip parity failures (showing first %d of %d):\n%s",
			limit, len(errs), strings.Join(errs[:limit], "\n"))
	}
}

// sha256File returns the lowercase hex sha256 of the named file.
func sha256File(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// readerAtBytes wraps a byte slice as an io.ReaderAt.
type readerAtBytes []byte

func (b readerAtBytes) ReadAt(p []byte, off int64) (int, error) {
	if off >= int64(len(b)) {
		return 0, io.EOF
	}
	n := copy(p, b[off:])
	if n < len(p) {
		return n, io.EOF
	}
	return n, nil
}

// copyContentTree copies the content checkout at src to dst, skipping its
// .git directory.
func copyContentTree(src, dst string) error {
	return filepath.WalkDir(src, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		if d.IsDir() {
			if d.Name() == ".git" {
				return filepath.SkipDir
			}
			return os.MkdirAll(filepath.Join(dst, rel), 0o755)
		}
		if !d.Type().IsRegular() {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(dst, rel), data, 0o644)
	})
}

// packedScript is one script.dat entry split at its two leading strings.
type packedScript struct {
	name, source string
	body         []byte
}

// readPackedScripts parses <dir>/script.dat + script.idx: idx is a count
// followed by one int32 size per script id; dat is the same count, the
// compiler version, then the entries back to back. An entry starts with two
// NUL-terminated strings, the script name and its source path. A zero size
// is an unused id (nil entry).
func readPackedScripts(dir string) (version uint32, scripts []*packedScript, err error) {
	dat, err := os.ReadFile(filepath.Join(dir, "script.dat"))
	if err != nil {
		return 0, nil, err
	}
	idx, err := os.ReadFile(filepath.Join(dir, "script.idx"))
	if err != nil {
		return 0, nil, err
	}
	if len(idx) < 4 || len(dat) < 8 {
		return 0, nil, fmt.Errorf("%s: script.dat/idx too short", dir)
	}
	count := int(binary.BigEndian.Uint32(idx))
	if int(binary.BigEndian.Uint32(dat)) != count || len(idx) != 4+count*4 {
		return 0, nil, fmt.Errorf("%s: script.dat and script.idx disagree on the script count", dir)
	}
	version = binary.BigEndian.Uint32(dat[4:])
	off := 8
	for i := range count {
		size := int(binary.BigEndian.Uint32(idx[4+i*4:]))
		if size == 0 {
			scripts = append(scripts, nil)
			continue
		}
		if off+size > len(dat) {
			return 0, nil, fmt.Errorf("%s: script %d runs past the end of script.dat", dir, i)
		}
		entry := dat[off : off+size]
		off += size
		name, rest, ok1 := bytes.Cut(entry, []byte{0})
		source, body, ok2 := bytes.Cut(rest, []byte{0})
		if !ok1 || !ok2 {
			return 0, nil, fmt.Errorf("%s: script %d has no name/source strings", dir, i)
		}
		scripts = append(scripts, &packedScript{name: string(name), source: string(source), body: body})
	}
	if off != len(dat) {
		return 0, nil, fmt.Errorf("%s: %d trailing bytes in script.dat", dir, len(dat)-off)
	}
	return version, scripts, nil
}

// assertScriptsMatchModuloSourcePath compares goscape's script.dat/idx with
// the reference's. Everything must be identical — script count, compiler
// version, which ids are unused, every name and every body byte — except
// the source path: the reference holds `<scripts root>/<relative path>` with
// the scripts root of the machine that built it, goscape holds the relative
// path alone. The root must be the same for every script.
func assertScriptsMatchModuloSourcePath(t *testing.T, refServerDir, gotServerDir string) {
	t.Helper()
	refVersion, ref, err := readPackedScripts(refServerDir)
	if err != nil {
		t.Errorf("scripts: reference: %v", err)
		return
	}
	gotVersion, got, err := readPackedScripts(gotServerDir)
	if err != nil {
		t.Errorf("scripts: goscape: %v", err)
		return
	}
	if gotVersion != refVersion || len(got) != len(ref) {
		t.Errorf("scripts: goscape has version %d and %d ids, reference has version %d and %d ids",
			gotVersion, len(got), refVersion, len(ref))
		return
	}

	diffs := diffPackedScripts(ref, got)
	t.Logf("scripts: %d ids, version %d, %d differences (source paths compared relative to the reference scripts root)",
		len(ref), refVersion, len(diffs))
	if len(diffs) > 0 {
		limit := min(len(diffs), 10)
		t.Errorf("scripts: %d script(s) differ from the reference beyond the source path (showing first %d):\n  %s",
			len(diffs), limit, strings.Join(diffs[:limit], "\n  "))
	}
}

// diffPackedScripts lists every way got differs from ref other than by the
// reference's scripts-root prefix on the source path. Both slices are indexed
// by script id and have the same length.
func diffPackedScripts(ref, got []*packedScript) []string {
	root, rootSet := "", false
	var diffs []string
	for id := range ref {
		r, g := ref[id], got[id]
		switch {
		case r == nil && g == nil:
			continue
		case r == nil || g == nil:
			diffs = append(diffs, fmt.Sprintf("id %d: unused on one side only", id))
			continue
		case g.name != r.name:
			diffs = append(diffs, fmt.Sprintf("id %d: name %q, reference %q", id, g.name, r.name))
			continue
		case !bytes.Equal(g.body, r.body):
			diffs = append(diffs, fmt.Sprintf("id %d %s: body differs (%d bytes, reference %d)", id, g.name, len(g.body), len(r.body)))
			continue
		}
		prefix, ok := strings.CutSuffix(r.source, g.source)
		if !ok || filepath.IsAbs(g.source) {
			diffs = append(diffs, fmt.Sprintf("id %d %s: source %q is not the relative tail of reference %q", id, g.name, g.source, r.source))
			continue
		}
		if !rootSet {
			root, rootSet = prefix, true
		}
		if prefix != root || !strings.HasSuffix(prefix, "/scripts/") {
			diffs = append(diffs, fmt.Sprintf("id %d %s: reference source root %q, expected the common %q", id, g.name, prefix, root))
		}
	}
	return diffs
}

// TestDiffPackedScripts checks the comparison behind assertion D of the
// full-tree gate on hand-built entries, so the gate cannot pass vacuously.
func TestDiffPackedScripts(t *testing.T) {
	const root = "/builds/ref/content/scripts/"
	entry := func(name, source, body string) *packedScript {
		return &packedScript{name: name, source: source, body: []byte(body)}
	}
	ref := []*packedScript{
		entry("[proc,a]", root+"skill/scripts/a.rs2", "AAAA"),
		nil,
		entry("[proc,b]", root+"b.rs2", "BBBB"),
	}
	same := []*packedScript{
		entry("[proc,a]", "skill/scripts/a.rs2", "AAAA"),
		nil,
		entry("[proc,b]", "b.rs2", "BBBB"),
	}
	if diffs := diffPackedScripts(ref, same); len(diffs) != 0 {
		t.Errorf("relative paths under one root: unexpected differences %q", diffs)
	}

	for name, got := range map[string][]*packedScript{
		"body byte":       {entry("[proc,a]", "skill/scripts/a.rs2", "AAAB"), nil, same[2]},
		"name":            {entry("[proc,x]", "skill/scripts/a.rs2", "AAAA"), nil, same[2]},
		"unused id":       {same[0], same[2], same[2]},
		"other file":      {entry("[proc,a]", "skill/scripts/z.rs2", "AAAA"), nil, same[2]},
		"absolute path":   {entry("[proc,a]", root+"skill/scripts/a.rs2", "AAAA"), nil, same[2]},
		"different roots": {entry("[proc,a]", "scripts/a.rs2", "AAAA"), nil, same[2]},
	} {
		if diffs := diffPackedScripts(ref, got); len(diffs) == 0 {
			t.Errorf("%s: difference not detected", name)
		}
	}
}
