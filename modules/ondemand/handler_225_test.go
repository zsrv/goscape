package ondemand

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/zsrv/goscape/pkg/cache"
)

// newClientFiles creates an OnDemand over a cache root that holds the given
// files under client/, with the CRC table made from them.
func newClientFiles(t *testing.T, files map[string]string) *OnDemand {
	t.Helper()
	prev := cache.CRC()
	t.Cleanup(func() { cache.SetCRCForTest(prev) })
	dir := t.TempDir()
	for name, text := range files {
		writeClientFile(t, dir, name, text)
	}
	cache.MakeCRCs(dir)
	return &OnDemand{log: discardLogger(), cfg: Config{CachePath: dir}}
}

func writeClientFile(t *testing.T, dir, name, text string) {
	t.Helper()
	p := filepath.Join(dir, "client", name)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func archiveFiles() map[string]string {
	files := make(map[string]string)
	for _, name := range archives {
		files[name] = "the bytes of " + name
	}
	return files
}

// archiveURL is what a client that has the current CRC table asks for.
func archiveURL(name string, archive int) string {
	return "/" + name + strconv.FormatInt(int64(int32(cache.CRC().Table[archive+1])), 10)
}

func get(a *OnDemand, path string) *httptest.ResponseRecorder {
	rr := httptest.NewRecorder()
	a.RootHandler(rr, httptest.NewRequest(http.MethodGet, path, nil))
	return rr
}

// TestArchiveRoutes pins web.ts:161-175 @ba0a2ae0: each archive is its file in
// the packed client, for a request that carries its current CRC. Asked for all
// of them, so that an off-by-one in the CRC table cannot hide.
func TestArchiveRoutes(t *testing.T) {
	files := archiveFiles()
	a := newClientFiles(t, files)
	for i, name := range archives {
		rr := get(a, archiveURL(name, i))
		if rr.Code != http.StatusOK || rr.Body.String() != files[name] {
			t.Errorf("%s: status %d, body %q", name, rr.Code, rr.Body)
		}
		if got := rr.Header().Get("Content-Type"); got != "application/octet-stream" {
			t.Errorf("%s: Content-Type %q", name, got)
		}
	}
}

func TestArchiveRouteRejectsWrongCRC(t *testing.T) {
	a := newClientFiles(t, archiveFiles())
	for _, path := range []string{
		"/title",
		"/title12345",
		"/titleabc",
		archiveURL("title", 1), // another archive's
		"/versionlist12345",    // a later revision's archive
	} {
		if rr := get(a, path); rr.Code != http.StatusNotFound {
			t.Errorf("GET %s: status %d, want 404", path, rr.Code)
		}
	}
}

// Before there is a CRC table, or without the file, there is nothing to serve.
func TestArchiveRouteWithoutFile(t *testing.T) {
	a := newClientFiles(t, nil)
	for i, name := range archives {
		if rr := get(a, archiveURL(name, i)); rr.Code != http.StatusNotFound {
			t.Errorf("%s without its file: status %d, want 404", name, rr.Code)
		}
	}
	cache.ResetCRCForTest()
	if rr := get(a, "/title0"); rr.Code != http.StatusNotFound {
		t.Errorf("without a CRC table: status %d, want 404", rr.Code)
	}
}

// TestCRCRouteStaysUngated pins that /crc itself is not gated: it is how the
// client learns the CRCs that it must then present.
func TestCRCRouteStaysUngated(t *testing.T) {
	a := newClientFiles(t, archiveFiles())
	for _, path := range []string{"/crc", "/crc123456"} {
		if rr := get(a, path); rr.Code != http.StatusOK || rr.Body.Len() != 4*9 {
			t.Errorf("GET %s: status %d, %d bytes; want 200 and 36", path, rr.Code, rr.Body.Len())
		}
	}
}

// A rebuild of the running world replaces the files and the CRC table; the
// archives are read for each request, so the new ones are served at once.
func TestArchiveAfterRebuild(t *testing.T) {
	a := newClientFiles(t, archiveFiles())
	writeClientFile(t, a.cfg.CachePath, "config", "new config")
	cache.MakeCRCs(a.cfg.CachePath)
	if rr := get(a, archiveURL("config", 1)); rr.Body.String() != "new config" {
		t.Errorf("after the rebuild: status %d, body %q", rr.Code, rr.Body)
	}
}

// TestSongRoute pins web.ts:177-198 @ba0a2ae0.
func TestSongRoute(t *testing.T) {
	files := archiveFiles()
	files["songs/autumn_voyage.mid"] = "with an underscore"
	files["songs/sea shanty2.mid"] = "with a space"
	files["songs/config.mid"] = "a song called config"
	a := newClientFiles(t, files)
	a.cfg.PublicDir = t.TempDir()
	if err := os.WriteFile(filepath.Join(a.cfg.PublicDir, "scape_1.mid"), []byte("public"), 0o644); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct{ path, want string }{
		{"/autumn_voyage_-1887201.mid", "with an underscore"},
		{"/sea%20shanty2_55.mid", "with a space"},
		// 12345678 stands for "no CRC", and then underscores are spaces.
		{"/sea_shanty2_12345678.mid", "with a space"},
		{"/autumn_voyage_12345678.mid", ""},
		{"/sea_shanty2_55.mid", ""},
		// No name, no such song.
		{"/x.mid", ""},
		{"/.mid", ""},
		{"/_1.mid", ""},
		{"/missing_1.mid", ""},
		// The archive's route starts with fixed text and wins.
		{"/config_1.mid", ""},
		// A song is never a file of the public directory.
		{"/scape_1.mid", ""},
	} {
		rr := get(a, tc.path)
		if tc.want == "" {
			if rr.Code != http.StatusNotFound {
				t.Errorf("GET %s: status %d, want 404; body %q", tc.path, rr.Code, rr.Body)
			}
			continue
		}
		if rr.Code != http.StatusOK || rr.Body.String() != tc.want {
			t.Errorf("GET %s: status %d, body %q, want %q", tc.path, rr.Code, rr.Body, tc.want)
		}
	}
}

// No request may leave the songs directory.
func TestSongRouteStaysInTheSongs(t *testing.T) {
	a := newClientFiles(t, map[string]string{"secret.mid": "nope", "songs/a.mid": "a"})
	for _, path := range []string{"/..%2Fsecret_1.mid", "/..\\secret_1.mid", "/%2e%2e%2fsecret_1.mid"} {
		if rr := get(a, path); rr.Code == http.StatusOK {
			t.Errorf("GET %s: served %q", path, rr.Body)
		}
	}
}

// TestMapsRoute pins goscape's own route for one mapsquare's files.
func TestMapsRoute(t *testing.T) {
	a := newClientFiles(t, map[string]string{"maps/m48_50": "MAPDATA"})
	if rr := get(a, "/maps/m48_50"); rr.Code != http.StatusOK || rr.Body.String() != "MAPDATA" {
		t.Errorf("status %d, body %q", rr.Code, rr.Body)
	}
	for _, path := range []string{"/maps/m48_51", "/maps/x", "/maps/..%2Ftitle"} {
		if rr := get(a, path); rr.Code != http.StatusNotFound {
			t.Errorf("GET %s: status %d, want 404", path, rr.Code)
		}
	}
}
