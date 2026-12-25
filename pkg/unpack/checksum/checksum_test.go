package checksum

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zsrv/goscape/pkg/io/filestream"
	"github.com/zsrv/goscape/pkg/io/jagfile"
	"github.com/zsrv/goscape/pkg/io/packet"
	"github.com/zsrv/goscape/pkg/unpack/unpacktest"
)

// ---- synthetic helpers ----

// buildSimpleJag builds a jagfile with the given (name→data) members in order.
// Names must be in jagfile.knownNames for hash resolution to work.
func buildSimpleJag(members []struct {
	name string
	data []byte
}) *jagfile.Jagfile {
	jag := jagfile.NewEmptyJagfile(true)
	for _, m := range members {
		jag.Write(m.name, packet.NewPacket(m.data))
	}
	return jag
}

// writeCacheJag saves a jagfile into a FileStream cache at cacheDir, archive,
// file. When createNew=true the cache files are created from scratch.
func writeCacheJag(t *testing.T, cacheDir string, createNew bool, archive, file int, jag *jagfile.Jagfile) {
	t.Helper()
	dir := t.TempDir()
	tmpPath := filepath.Join(dir, "tmp.jag")
	if err := jag.Save(tmpPath); err != nil {
		t.Fatalf("jag.Save: %v", err)
	}
	data, err := os.ReadFile(tmpPath)
	if err != nil {
		t.Fatalf("read tmp jag: %v", err)
	}
	fs2, err := filestream.New(cacheDir, createNew, false)
	if err != nil {
		t.Fatalf("filestream.New: %v", err)
	}
	if !fs2.Write(archive, file, data, 0) {
		t.Fatalf("filestream.Write(%d,%d) failed", archive, file)
	}
	fs2.Close()
}

// ---- unit tests ----

// TestRun checks that every archive gets a line with its CRC and, after it, one
// for each of its members in the order of its directory, and that the members
// are extracted to <cacheDir>/<jag>/<name>. CRCs are signed, as console.log
// prints what Packet.getcrc returns.
func TestRun(t *testing.T) {
	type members = []struct {
		name string
		data []byte
	}
	jags := []struct {
		name    string
		file    int
		members members
	}{
		{"title", 1, members{{"title.dat", []byte{0xff, 0xd8}}}},
		{"config", 2, members{{"flo.dat", []byte{0xff, 0xff, 0xff, 0xff}}, {"flo.idx", []byte{0x30}}}},
		{"interface", 3, members{{"data", []byte{0xaa, 0xbb, 0xcc}}}},
		{"media", 4, members{{"index.dat", []byte{1, 2, 3}}}},
		{"wordenc", 7, members{{"badenc.txt", []byte{0}}, {"domainenc.txt", []byte{4, 5}}}},
		{"synth", 8, members{{"sounds.dat", []byte{0xff}}}},
	}

	cacheDir := t.TempDir()
	for i, j := range jags {
		writeCacheJag(t, cacheDir, i == 0, 0, j.file, buildSimpleJag(j.members))
	}
	cache, err := filestream.New(cacheDir, false, true)
	if err != nil {
		t.Fatal(err)
	}
	defer cache.Close()

	var out bytes.Buffer
	if err := Run(cacheDir, &out); err != nil {
		t.Fatalf("Run: %v", err)
	}

	var want strings.Builder
	crc := func(b []byte) int32 { return int32(packet.GetCRC(b, 0, len(b))) }
	negative := false
	for _, j := range jags {
		raw := cache.Read(0, j.file, false)
		fmt.Fprintf(&want, "%s %d\n", j.name, crc(raw))
		for _, m := range j.members {
			fmt.Fprintf(&want, "%s %s %d\n", j.name, m.name, crc(m.data))
			negative = negative || crc(m.data) < 0
			if got, err := os.ReadFile(filepath.Join(cacheDir, j.name, m.name)); err != nil || !bytes.Equal(got, m.data) {
				t.Errorf("%s/%s = %x, %v; want %x", j.name, m.name, got, err, m.data)
			}
		}
	}
	if out.String() != want.String() {
		t.Errorf("printed:\n%s\nwant:\n%s", out.String(), want.String())
	}
	if !negative {
		t.Error("no CRC of this test is negative, so it does not show the sign")
	}
}

// ---- parity test ----

// TestChecksumParity is the env-gated full parity test for checksum.Run.
// It requires GOSCAPE_REF289_DIR to point at the engine directory of a
// Server289-ref checkout. Run with:
//
//	GOSCAPE_REF289_DIR=/path/to/Server289-ref/engine \
//	  GOPATH=$TMPDIR/go GOCACHE=$TMPDIR/go-cache \
//	  go test ./pkg/unpack/checksum/ -run TestChecksumParity -v -count=1 -timeout 600s
func TestChecksumParity(t *testing.T) {
	refRoot := unpacktest.RefDir(t)
	cacheDir := unpacktest.CacheDir(t)
	marker := unpacktest.Marker(t)

	var out bytes.Buffer
	if err := Run(cacheDir, &out); err != nil {
		t.Fatalf("Run: %v", err)
	}

	// Cache changed-set: pristine vs post-run cacheDir.
	cachePristine := filepath.Join(refRoot, "unpack-ref", "cache")
	cache := unpacktest.ChangedSet(t, cachePristine, cacheDir)

	// WROTE: files written to cacheDir since marker, with "CACHE:" prefix.
	wroteRaw := unpacktest.WroteSince(t, cacheDir, marker)
	wrote := make([]string, len(wroteRaw))
	for i, p := range wroteRaw {
		wrote[i] = "CACHE:" + p
	}

	r := unpacktest.Result{
		Content:      nil, // checksum does not write content
		Cache:        cache,
		Wrote:        wrote,
		Stdout:       out.Bytes(),
		PostDir:      "",
		CachePostDir: cacheDir,
	}

	unpacktest.AssertManifest(t, refRoot, "checksum", r)
}
