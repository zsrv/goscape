package world

import (
	"os"
	"path/filepath"
	"sync"
	"testing"

	packmaps "github.com/zsrv/goscape/pkg/pack/maps"
)

// ref245Cache is the rev-254 reference cache: what the pinned Engine-TS packs
// from the pinned Content. ALL modules/world tests that read a packed cache
// resolve it here, never the repo's own data/pack: that is generated output of
// whichever revision was packed last, and the numbering of the script commands
// differs between revisions, so another revision's script.dat would run as
// other commands.
//
// Resolved from GOSCAPE_REF245_DIR (pointing at .../engine, pack derived as
// data/pack); returns "" when the env var is unset.
func ref245Cache() string {
	if ref := os.Getenv("GOSCAPE_REF245_DIR"); ref != "" {
		return filepath.Join(ref, "data", "pack")
	}
	return ""
}

// ref245Content is the rev-254 Content worktree (the source maps/ tree the
// reference toolchain packs). The reference engine keeps its server-side maps
// in one file, data/pack/server/maps (src/io/BlobStore.ts), which goscape
// neither writes nor reads, so there is no loose maps directory. The
// map-dependent collision and pathing tests therefore take LOOSE maps from
// this Content tree through goscape's own pkg/pack/maps packer (see
// packTestServerMapsLoose). The other cache data (loc.dat, script.dat, ...)
// still resolves from ref245Cache, which has it.
//
// Resolved from GOSCAPE_REF245_DIR (content derived as a sibling of
// .../engine); returns "" when the env var is unset.
func ref245Content() string {
	if ref := os.Getenv("GOSCAPE_REF245_DIR"); ref != "" {
		return filepath.Join(ref, "..", "content")
	}
	return ""
}

// ref245CacheDir returns the reference cache-pack dir, skipping the test when
// GOSCAPE_REF245_DIR is unset or the reference checkout is not present.
func ref245CacheDir(t *testing.T) string {
	t.Helper()
	cache := ref245Cache()
	if cache == "" {
		t.Skip("Server245.2-ref cache unavailable: GOSCAPE_REF245_DIR not set")
	}
	if _, err := os.Stat(cache); err != nil {
		t.Skipf("Server245.2-ref cache unavailable: %v", err)
	}
	return cache
}

var (
	looseMapsOnce sync.Once
	looseMapsDir  string
	looseMapsErr  error
)

// TestMain removes what packTestServerMapsLoose packed for the whole process.
func TestMain(m *testing.M) {
	code := m.Run()
	if looseMapsDir != "" {
		_ = os.RemoveAll(looseMapsDir)
	}
	os.Exit(code)
}

// packTestServerMapsLoose packs the rev-254 Content's maps into a temporary
// cache directory with the loose server/maps/ layout (m/l/n/o + CSVs) that
// gamemap.Init reads, using goscape's own pkg/pack/maps packer — the exact
// production path, byte-parity-verified at plan Task T20.
//
// The reference engine cache keeps maps in one file, server/maps, so it
// has no loose server/maps/. This helper restores that loose layout for the
// map-dependent collision/pathing tests (NAI-95, NAI-101) without reading the
// upstream build-infra zip. The result is cached per test process (~1.3s to
// pack all 483 mapsquares) and shared via t.TempDir-independent storage
// (os.MkdirTemp) so it survives across the subtests of every caller; TestMain
// removes it.
//
// Skips the test when the Content worktree is absent.
func packTestServerMapsLoose(t *testing.T) string {
	t.Helper()
	content := ref245Content()
	if content == "" {
		t.Skip("Server245.2-ref content unavailable: GOSCAPE_REF245_DIR not set")
	}
	if _, err := os.Stat(filepath.Join(content, "maps")); err != nil {
		t.Skipf("Server245.2-ref content maps unavailable: %v", err)
	}
	looseMapsOnce.Do(func() {
		out, err := os.MkdirTemp("", "goscape-loosemaps-")
		if err != nil {
			looseMapsErr = err
			return
		}
		looseMapsDir = out
		// PackServerMaps writes only the loose server m/l/n/o streams + CSVs
		// that gamemap.Init reads — the same byte-parity-verified encoders the
		// production Pack uses, without the worldmap rebuild or NPC validation
		// (which would need config artifacts these collision tests don't load).
		looseMapsErr = packmaps.PackServerMaps(content, out)
	})
	if looseMapsErr != nil {
		t.Fatalf("packTestServerMapsLoose: %v", looseMapsErr)
	}
	return looseMapsDir
}
