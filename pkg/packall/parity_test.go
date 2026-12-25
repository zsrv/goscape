package packall

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/zsrv/goscape/pkg/pack"
)

// TestPackAll_Ref225FullTreeParity is the full-tree byte-parity acceptance
// gate. It runs PackAll over the real 225 content and asserts that the output
// matches the reference build by Engine-TS ba0a2ae0 from Content 88b48be9c.
//
// The test is skipped unless GOSCAPE_REF225_DIR is set to the engine directory
// of a Server225-ref checkout, e.g.:
//
//	GOSCAPE_REF225_DIR=/path/to/Server225-ref/engine go test ./pkg/packall/ \
//	  -run Ref225FullTreeParity -v -count=1
//
// Content is derived as $GOSCAPE_REF225_DIR/../content and packed from a
// private copy: the packer regenerates pack/*.pack index files inside its
// source tree, and the reference checkout must stay untouched. rawDir is the
// repo's data/raw (contains the wordenc blob; not the engine copy).
//
// data/symbols is NOT part of the gate: upstream has no .sym pipeline (symbols
// live in-memory in @lostcityrs/runescript), so the reference has no symbols
// baseline. goscape's .sym export is a documented Go-only feature pinned by the
// self-consistency test (TestWriteCompilerSymbols_SelfConsistency).
//
// What is compared is:
//
//   - by checksum, with testdata/ref225_manifest.txt: the client's archives,
//     songs and jingles, server/*.dat / *.idx and mapview/worldmap.jag, 280 files;
//   - the maps with the reference itself (assertion C): the client's byte for
//     byte, and the server's, which goscape keeps in a file each and upstream in
//     one of its own (server/maps, src/io/BlobStore.ts), part by part.
//
// The reference's .build/ and .stamps/ directories are what upstream packs
// incrementally from; goscape does not have them.
//
// Exemptions (goscape's own files, with nothing to compare them with):
//   - .stamps/pack-format.txt    — goscape's packer-format stamp (pack.BeginPack);
//     TS has its own, unrelated .stamps files, which goscape does not emit.
//   - server/midi.pack           — goscape's copy of the content's track list
//     (audio.PackMidi).
//   - server/maps/free2play.csv, multiway.csv — copies of what the server reads
//     besides; see pkg/pack/maps/pack.go for the deviation rationale.
func TestPackAll_Ref225FullTreeParity(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping full-tree parity test in short mode (takes ~10-20s)")
	}

	ref := os.Getenv("GOSCAPE_REF225_DIR")
	if ref == "" {
		t.Skip("GOSCAPE_REF225_DIR not set; to run: " +
			"GOSCAPE_REF225_DIR=/path/to/Server225-ref/engine " +
			"go test ./pkg/packall/ -run Ref225FullTreeParity -v -count=1")
	}

	refContentDir := filepath.Join(ref, "..", "content")
	if _, err := os.Stat(refContentDir); err != nil {
		t.Fatalf("contentDir %q not found (derived from GOSCAPE_REF225_DIR/../content): %v", refContentDir, err)
	}
	// Pack a private copy: PackAll writes the generated pack/*.pack indexes
	// back into its source tree.
	contentDir := filepath.Join(t.TempDir(), "content")
	if err := copyContentTree(refContentDir, contentDir); err != nil {
		t.Fatalf("copy content tree: %v", err)
	}

	// rawDir is the goscape repo's data/raw, not the engine's copy. Tests run
	// with cwd = this package directory, so resolve it relatively.
	rawDir, err := filepath.Abs(filepath.Join("..", "..", "data", "raw"))
	if err != nil {
		t.Fatalf("resolve rawDir: %v", err)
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

	// ── 1. Load manifest ────────────────────────────────────────────────────
	manifest, err := loadRef225Manifest(t)
	if err != nil {
		t.Fatalf("load manifest: %v", err)
	}

	// ── 2. Assertion A: every manifest file matches sha256 ──────────────────
	var mismatches []string
	for relPath, wantHex := range manifest {
		// Manifest paths are all "data/pack/..." → outDir/<rest>.
		if !strings.HasPrefix(relPath, "data/pack/") {
			t.Errorf("manifest path %q has unexpected prefix (not data/pack/)", relPath)
			continue
		}
		absPath := filepath.Join(outDir, strings.TrimPrefix(relPath, "data/pack/"))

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
	// Walk outDir; every file must either be in the manifest, on the explicit
	// allowlist, or a map (validated in assertion C). The data/symbols sibling
	// PackAll writes is NOT walked: it is the Go-only .sym export.
	allowlisted := map[string]bool{
		"data/pack/server/midi.pack": true,
		// goscape's packer-format stamp (pack.BeginPack / format_stamp.go).
		"data/pack/.stamps/pack-format.txt": true,
	}
	// The maps are compared in assertion C.
	mapPrefixes := []string{
		"data/pack/client/maps/",
		"data/pack/server/maps/",
	}

	var unexpected []string
	_ = filepath.Walk(outDir, func(path string, info os.FileInfo, walkErr error) error {
		if walkErr != nil || info.IsDir() {
			return walkErr
		}
		rel, _ := filepath.Rel(outDir, path)
		manifestKey := "data/pack/" + filepath.ToSlash(rel)
		if _, inManifest := manifest[manifestKey]; inManifest {
			return nil
		}
		if allowlisted[manifestKey] {
			return nil
		}
		for _, p := range mapPrefixes {
			if strings.HasPrefix(manifestKey, p) {
				return nil
			}
		}
		unexpected = append(unexpected, manifestKey)
		return nil
	})
	if len(unexpected) > 0 {
		t.Errorf("%d unexpected extra file(s) in output tree:\n  %s",
			len(unexpected), strings.Join(unexpected, "\n  "))
	}

	// ── 4. Assertion C: the maps against the reference's ─────────────────────
	refPack := filepath.Join(ref, "data", "pack")
	store, err := readBlobStore(filepath.Join(refPack, "server", "maps"))
	if err != nil {
		t.Fatalf("maps: %v", err)
	}
	delete(store, "ready") // says that the store is complete
	assertMapsMatch(t, "server", store, outDir)

	client := map[string][]byte{}
	entries, err := os.ReadDir(filepath.Join(refPack, "client", "maps"))
	if err != nil {
		t.Fatalf("maps: %v", err)
	}
	for _, e := range entries {
		data, err := os.ReadFile(filepath.Join(refPack, "client", "maps", e.Name()))
		if err != nil {
			t.Fatalf("maps: %v", err)
		}
		client[e.Name()] = data
	}
	assertMapsMatch(t, "client", client, outDir)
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

// readBlobStore reads the records of an upstream BlobStore file: a log of
// puts (1) and deletes (2), each with the length of its key (2 bytes) and of
// its value (4 bytes) before them (src/io/BlobStore.ts @ba0a2ae0).
func readBlobStore(file string) (map[string][]byte, error) {
	data, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}
	blobs := map[string][]byte{}
	for len(data) > 0 {
		if len(data) < 7 {
			return nil, fmt.Errorf("%s: %d bytes after the last record", file, len(data))
		}
		kind, keyLen, valueLen := data[0], int(binary.BigEndian.Uint16(data[1:])), int(binary.BigEndian.Uint32(data[3:]))
		data = data[7:]
		if len(data) < keyLen+valueLen {
			return nil, fmt.Errorf("%s: a record runs past the end", file)
		}
		key, value := string(data[:keyLen]), data[keyLen:keyLen+valueLen]
		data = data[keyLen+valueLen:]
		switch kind {
		case 1:
			blobs[key] = value
		case 2:
			delete(blobs, key)
		default:
			return nil, fmt.Errorf("%s: a record of kind %d", file, kind)
		}
	}
	return blobs, nil
}

// assertMapsMatch compares the map files under outDir/<side>/maps with the
// reference's: the same parts of the same mapsquares, byte for byte.
func assertMapsMatch(t *testing.T, side string, want map[string][]byte, outDir string) {
	t.Helper()
	if len(want) == 0 {
		t.Errorf("maps: the reference has none for the %s", side)
	}
	var diffs []string
	seen := map[string]bool{}
	entries, err := os.ReadDir(filepath.Join(outDir, side, "maps"))
	if err != nil {
		t.Errorf("maps: %v", err)
	}
	for _, e := range entries {
		name := e.Name()
		if strings.HasSuffix(name, ".csv") {
			continue // goscape's copies of what the server reads besides
		}
		seen[name] = true
		got, err := os.ReadFile(filepath.Join(outDir, side, "maps", name))
		switch wanted, ok := want[name]; {
		case err != nil:
			diffs = append(diffs, fmt.Sprintf("%s: %v", name, err))
		case !ok:
			diffs = append(diffs, fmt.Sprintf("%s: not in the reference", name))
		case !bytes.Equal(got, wanted):
			diffs = append(diffs, fmt.Sprintf("%s: differs (%d bytes, reference %d)", name, len(got), len(wanted)))
		}
	}
	for name := range want {
		if !seen[name] {
			diffs = append(diffs, name+": missing")
		}
	}
	t.Logf("%s maps: %d parts in the reference, %d differences", side, len(want), len(diffs))
	if len(diffs) > 0 {
		slices.Sort(diffs)
		t.Errorf("%d of the %s's map files differ from the reference (showing at most 10):\n  %s", len(diffs), side, strings.Join(diffs[:min(len(diffs), 10)], "\n  "))
	}
}

// loadRef225Manifest reads testdata/ref225_manifest.txt and returns a map from
// manifest path (e.g. "data/pack/client/config") to its expected sha256 hex.
// The map doubles as a membership set for "in manifest" queries in the
// extra-files walk (presence check via _, ok := manifest[key]).
func loadRef225Manifest(t *testing.T) (map[string]string, error) {
	t.Helper()
	f, err := os.Open(filepath.Join("testdata", "ref225_manifest.txt"))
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
		sum, path, ok := strings.Cut(line, "  ")
		if !ok {
			return nil, fmt.Errorf("manifest: malformed line %q", line)
		}
		m[path] = sum
	}
	return m, scanner.Err()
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
