package ondemand

import (
	"bytes"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"testing"

	"github.com/goscape/goscape-services/pkg/dskit/middleware"
	"github.com/zsrv/goscape/pkg/cache"
	"github.com/zsrv/goscape/pkg/io/filestream"
)

// TestRootHandlerCrcEndpointServesOnEveryRequest pins the fix for the
// CrcBuffer-as-stateful-reader bug: both the first and second /crc request
// must return the full CRC bytes payload, not an empty body.
func TestRootHandlerCrcEndpointServesOnEveryRequest(t *testing.T) {
	prev := cache.CRC()
	t.Cleanup(func() { cache.SetCRCForTest(prev) })
	want := []byte{0x00, 0x00, 0x00, 0x00, 0xDE, 0xAD, 0xBE, 0xEF}
	cache.SetCRCForTest(&cache.CRCSnapshot{Bytes: want})

	a := &OnDemand{log: discardLogger()}

	for i := range 2 {
		req := httptest.NewRequest(http.MethodGet, "/crc", nil)
		rr := httptest.NewRecorder()
		a.RootHandler(rr, req)

		if rr.Code != http.StatusOK {
			t.Fatalf("request %d: status = %d, want 200", i+1, rr.Code)
		}
		got, _ := io.ReadAll(rr.Body)
		if !bytes.Equal(got, want) {
			t.Fatalf("request %d: body = %v, want %v", i+1, got, want)
		}
	}
}

func discardLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

// TestOnDemandClientIPExtractsTSParityHeaders pins source-IP wiring: the
// OnDemand server's SourceIPExtractor must consult cf-connecting-ip (the TS upstream's
// getIp() primary header in Engine-TS/src/web.ts) and return only the first
// comma-separated address to match TS' .split(',')[0].trim() behaviour.
//
// Note: dskit's SourceIPExtractor is single-source — when LogSourceIPsHeader
// is non-empty, only that header is consulted; the built-in Forwarded /
// X-Real-IP / X-Forwarded-For chain is bypassed. Operators wanting that
// chain (covering x-forwarded-for) must blank the header/regex flags.
func TestOnDemandClientIPExtractsTSParityHeaders(t *testing.T) {
	// Build the OnDemand server with the default flag values so the test covers the
	// production header/regex defaults wired in config.go.
	cfg := Config{Enable: true}
	cfg.RegisterFlagsAndApplyDefaults(flag.NewFlagSet("ondemand-test", flag.ContinueOnError))

	sourceIPs, err := middleware.NewSourceIPs(cfg.Server.LogSourceIPsHeader, cfg.Server.LogSourceIPsRegex, cfg.Server.LogSourceIPsFull)
	if err != nil {
		t.Fatalf("NewSourceIPs: %v", err)
	}
	a := &OnDemand{log: discardLogger(), sourceIPs: sourceIPs}

	tests := []struct {
		name    string
		headers map[string]string
		remote  string
		want    string
	}{
		{
			name:    "cf-connecting-ip extracted with remote suffix",
			headers: map[string]string{"CF-Connecting-IP": "203.0.113.7"},
			remote:  "10.0.0.1:5555",
			want:    "203.0.113.7, 10.0.0.1",
		},
		{
			name:    "cf-connecting-ip comma list returns only first",
			headers: map[string]string{"CF-Connecting-IP": "203.0.113.7, 192.0.2.1"},
			remote:  "10.0.0.1:5555",
			want:    "203.0.113.7, 10.0.0.1",
		},
		{
			name:    "cf-connecting-ip strips surrounding whitespace",
			headers: map[string]string{"CF-Connecting-IP": "  203.0.113.7  ,  192.0.2.1  "},
			remote:  "10.0.0.1:5555",
			want:    "203.0.113.7, 10.0.0.1",
		},
		{
			name:    "falls back to remote addr when header absent",
			headers: nil,
			remote:  "10.0.0.1:5555",
			want:    "10.0.0.1",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/title", nil)
			req.RemoteAddr = tc.remote
			for k, v := range tc.headers {
				req.Header.Set(k, v)
			}

			got := a.clientIP(req)
			if got != tc.want {
				t.Fatalf("clientIP() = %q, want %q", got, tc.want)
			}
		})
	}
}

// TestOnDemandClientIPDefaultChainFallback pins the alternative configuration:
// when LogSourceIPsHeader/Regex are blank, the dskit SourceIPExtractor falls
// back to its built-in Forwarded / X-Real-IP / X-Forwarded-For chain.
func TestOnDemandClientIPDefaultChainFallback(t *testing.T) {
	sourceIPs, err := middleware.NewSourceIPs("", "", false)
	if err != nil {
		t.Fatalf("NewSourceIPs: %v", err)
	}
	a := &OnDemand{log: discardLogger(), sourceIPs: sourceIPs}

	req := httptest.NewRequest(http.MethodGet, "/title", nil)
	req.RemoteAddr = "10.0.0.1:5555"
	req.Header.Set("X-Forwarded-For", "198.51.100.9, 10.1.1.1")

	if got, want := a.clientIP(req), "198.51.100.9, 10.0.0.1"; got != want {
		t.Fatalf("clientIP() = %q, want %q", got, want)
	}
}

// TestOnDemandClientIPNilExtractorReturnsEmpty pins the nil-extractor branch:
// if the OnDemand server was constructed without a SourceIPExtractor (e.g. tests that
// bypass New), clientIP must not panic.
func TestOnDemandClientIPNilExtractorReturnsEmpty(t *testing.T) {
	a := &OnDemand{log: discardLogger()}
	req := httptest.NewRequest(http.MethodGet, "/title", nil)
	req.RemoteAddr = "10.0.0.1:5555"
	req.Header.Set("CF-Connecting-IP", "203.0.113.7")

	if got := a.clientIP(req); got != "" {
		t.Fatalf("clientIP() with nil extractor = %q, want empty", got)
	}
}

// TestRootHandlerPublicFallbackServesKnownMime mirrors web.ts:114-119: after
// every named route misses, a file inside public/ is served with the
// project-specific Content-Type (here: application/javascript for .js).
func TestRootHandlerPublicFallbackServesKnownMime(t *testing.T) {
	dir := t.TempDir()
	body := []byte("console.log('hi');\n")
	if err := os.WriteFile(filepath.Join(dir, "foo.js"), body, 0o644); err != nil {
		t.Fatalf("write fixture: %v", err)
	}

	a := &OnDemand{log: discardLogger(), cfg: Config{PublicDir: dir}}

	req := httptest.NewRequest(http.MethodGet, "/foo.js", nil)
	rr := httptest.NewRecorder()
	a.RootHandler(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rr.Code)
	}
	if got := rr.Header().Get("Content-Type"); got != "application/javascript; charset=utf-8" {
		t.Fatalf("Content-Type = %q, want application/javascript; charset=utf-8", got)
	}
	if got, _ := io.ReadAll(rr.Body); !bytes.Equal(got, body) {
		t.Fatalf("body = %q, want %q", got, body)
	}
}

// TestRootHandlerPublicFallbackTypes pins the types Engine-TS's static files
// have (@fastify/static): its own table, and application/octet-stream for what
// is not in it. goscape used to call everything it did not know text/plain.
func TestRootHandlerPublicFallbackTypes(t *testing.T) {
	dir := t.TempDir()
	a := &OnDemand{log: discardLogger(), cfg: Config{PublicDir: dir}}
	for name, want := range map[string]string{
		"client.js":   "application/javascript; charset=utf-8",
		"page.html":   "text/html; charset=utf-8",
		"client.wasm": "application/wasm",
		"cursor.PNG":  "image/png",
		"fonts.sf2":   "application/octet-stream",
		"worldmap":    "application/octet-stream",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		rr := httptest.NewRecorder()
		a.RootHandler(rr, httptest.NewRequest(http.MethodGet, "/"+name, nil))
		if got := rr.Header().Get("Content-Type"); rr.Code != http.StatusOK || got != want {
			t.Errorf("%s: %d, Content-Type %q; want %q", name, rr.Code, got, want)
		}
	}
}

// TestRootHandlerPublicFallbackMissingFile404s asserts the TS else-branch
// behavior (web.ts:121): missing files surface as 404, not a stale named-route
// response or an empty 200.
func TestRootHandlerPublicFallbackMissingFile404s(t *testing.T) {
	dir := t.TempDir()
	a := &OnDemand{log: discardLogger(), cfg: Config{PublicDir: dir}}

	req := httptest.NewRequest(http.MethodGet, "/missing.js", nil)
	rr := httptest.NewRecorder()
	a.RootHandler(rr, req)

	if rr.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", rr.Code)
	}
}

// TestRootHandlerPublicFallbackBlocksPathTraversal verifies that http.Dir
// rejects ".." escape attempts so a sibling file outside PublicDir cannot
// be served via the public fallback.
func TestRootHandlerPublicFallbackBlocksPathTraversal(t *testing.T) {
	parent := t.TempDir()
	if err := os.WriteFile(filepath.Join(parent, "secret.txt"), []byte("nope"), 0o644); err != nil {
		t.Fatalf("write secret: %v", err)
	}
	publicDir := filepath.Join(parent, "public")
	if err := os.Mkdir(publicDir, 0o755); err != nil {
		t.Fatalf("mkdir public: %v", err)
	}

	a := &OnDemand{log: discardLogger(), cfg: Config{PublicDir: publicDir}}

	// http.ServeFile / http.Dir reject ".." path elements. We also test that
	// even if the URL parser collapses the path, the file outside the root is
	// not reachable.
	for _, p := range []string{"/../secret.txt", "/..%2Fsecret.txt"} {
		req := httptest.NewRequest(http.MethodGet, p, nil)
		rr := httptest.NewRecorder()
		a.RootHandler(rr, req)

		if rr.Code == http.StatusOK {
			body, _ := io.ReadAll(rr.Body)
			if bytes.Contains(body, []byte("nope")) {
				t.Fatalf("path %q: served secret outside PublicDir; body=%q", p, body)
			}
		}
	}
}

// TestRootHandlerPublicFallbackDisabledWhenUnset asserts that an empty
// PublicDir disables the fallback entirely — requests fall through to the
// stdlib 404 instead of probing the working directory.
func TestRootHandlerPublicFallbackDisabledWhenUnset(t *testing.T) {
	a := &OnDemand{log: discardLogger(), cfg: Config{PublicDir: ""}}

	req := httptest.NewRequest(http.MethodGet, "/foo.js", nil)
	rr := httptest.NewRecorder()
	a.RootHandler(rr, req)

	if rr.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", rr.Code)
	}
}

// TestRootHandlerPublicFallbackDirectory404s asserts that requesting a
// directory under public/ returns 404 rather than rendering an index listing —
// the TS Bun.file path serves files only.
func TestRootHandlerPublicFallbackDirectory404s(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "sub"), 0o755); err != nil {
		t.Fatalf("mkdir sub: %v", err)
	}

	a := &OnDemand{log: discardLogger(), cfg: Config{PublicDir: dir}}

	req := httptest.NewRequest(http.MethodGet, "/sub", nil)
	rr := httptest.NewRecorder()
	a.RootHandler(rr, req)

	if rr.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", rr.Code)
	}
}

// TestRootHandler_MidWithoutUnderscore404s pins that a ".mid" request returns
// 404. At rev-244, the .mid route is removed entirely (midi now flows over TCP
// OnDemand archive 3 per web.ts 9aadcec4). The Arc-31 M28 no-underscore
// panic guard is also gone since the whole branch is deleted.
func TestRootHandler_MidWithoutUnderscore404s(t *testing.T) {
	a := &OnDemand{log: discardLogger()}

	for _, p := range []string{"/x.mid", "/.mid", "/nounderscore.mid"} {
		req := httptest.NewRequest(http.MethodGet, p, nil)
		rr := httptest.NewRecorder()

		// Must not panic, must 404 (route is gone at rev-244).
		a.RootHandler(rr, req)

		if rr.Code != http.StatusNotFound {
			t.Errorf("GET %s: status = %d, want 404", p, rr.Code)
		}
	}
}

// TestRootHandler_MidBeatsArchivePrefix was testing the L47 dispatch order
// (the .mid branch preceding archive startsWith branches in TS web.ts:62-86).
// At rev-244, the .mid route is removed entirely from web.ts; the dispatch
// concern no longer applies. A /config_123.mid request now 404s (the .mid
// branch is gone; /config prefix only matches when the path starts with
// "/config" but ends in .mid — however the archive route for /config fires
// first without a FileStream; result is 404 regardless since no cache is
// configured here).
//
// This test is kept as a regression guard: the request must not accidentally
// serve the config archive as if it were a song.
func TestRootHandler_MidBeatsArchivePrefix(t *testing.T) {
	// No cache wired — /config archive route will 404. The test confirms the
	// old "serve a song file" path is gone regardless.
	t.Chdir(t.TempDir())

	songDir := filepath.Join("data", "pack", "client", "songs")
	if err := os.MkdirAll(songDir, 0o755); err != nil {
		t.Fatalf("mkdir songs: %v", err)
	}
	// The song file that the old handler would have served.
	if err := os.WriteFile(filepath.Join(songDir, "config.mid"), []byte("THE-SONG"), 0o644); err != nil {
		t.Fatalf("write song: %v", err)
	}
	// The decoy archive file (would be served by /config if cache were present).
	if err := os.WriteFile(filepath.Join("data", "pack", "client", "config"), []byte("THE-ARCHIVE"), 0o644); err != nil {
		t.Fatalf("write archive: %v", err)
	}

	a := &OnDemand{log: discardLogger()} // no cache
	req := httptest.NewRequest(http.MethodGet, "/config_123.mid", nil)
	rr := httptest.NewRecorder()
	a.RootHandler(rr, req)

	// .mid route is gone; /config archive route fires but cache is nil → 404.
	// Must never serve "THE-SONG" (old .mid path is dead) or "THE-ARCHIVE"
	// (cache is nil so archive route also 404s).
	if rr.Code == http.StatusOK {
		body, _ := io.ReadAll(rr.Body)
		t.Fatalf("status = 200, want 404; body = %q (old .mid or archive path still active?)", body)
	}
}

// TestRootHandler_RootRedirectsToRs2Cgi pins TS web.ts:82-87 @1d25566c:
// `fastify.route({ method: 'GET', url: '/', handler: (_req, reply) =>
// reply.redirect('/rs2.cgi', 302), ... })`.
func TestRootHandler_RootRedirectsToRs2Cgi(t *testing.T) {
	a := &OnDemand{log: discardLogger(), cfg: Config{PublicDir: t.TempDir()}}
	rr := httptest.NewRecorder()
	a.RootHandler(rr, httptest.NewRequest(http.MethodGet, "/", nil))

	if rr.Code != http.StatusFound {
		t.Fatalf("status = %d, want 302", rr.Code)
	}
	if got := rr.Header().Get("Location"); got != "/rs2.cgi" {
		t.Errorf("Location = %q, want /rs2.cgi", got)
	}
}

// TestRootHandler_WorldmapJag pins TS web.ts:249-260 @1d25566c: on a debug
// world GET /worldmap.jag streams data/pack/mapview/worldmap.jag as
// application/octet-stream, 404 when the file is absent; without debug the
// route does not exist.
func TestRootHandler_WorldmapJag(t *testing.T) {
	cacheDir := t.TempDir()
	get := func(a *OnDemand) *httptest.ResponseRecorder {
		rr := httptest.NewRecorder()
		a.RootHandler(rr, httptest.NewRequest(http.MethodGet, "/worldmap.jag", nil))
		return rr
	}
	debug := &OnDemand{log: discardLogger(), cfg: Config{Debug: true, CachePath: cacheDir}}

	if rr := get(debug); rr.Code != http.StatusNotFound {
		t.Errorf("debug world, no file: status = %d, want 404", rr.Code)
	}

	want := []byte("JAG\x00worldmap bytes")
	if err := os.MkdirAll(filepath.Join(cacheDir, "mapview"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cacheDir, "mapview", "worldmap.jag"), want, 0o644); err != nil {
		t.Fatal(err)
	}

	rr := get(debug)
	if rr.Code != http.StatusOK {
		t.Fatalf("debug world: status = %d, want 200", rr.Code)
	}
	if got := rr.Header().Get("Content-Type"); got != "application/octet-stream" {
		t.Errorf("Content-Type = %q, want application/octet-stream", got)
	}
	if !bytes.Equal(rr.Body.Bytes(), want) {
		t.Errorf("body = %q, want %q", rr.Body.Bytes(), want)
	}

	production := &OnDemand{log: discardLogger(), cfg: Config{Debug: false, CachePath: cacheDir}}
	if rr := get(production); rr.Code != http.StatusNotFound {
		t.Errorf("non-debug world: status = %d, want 404 (no such route)", rr.Code)
	}
}

// TestRootHandler_ArchiveAfterRebuild: a rebuild of the running world puts new
// cache files in place of the ones that are open, and announces them with a new
// CRC table. The archives are served from the new files from then on (TS
// OnDemand.reloadCache @fba2f4a3), and from the old ones until then.
func TestRootHandler_ArchiveAfterRebuild(t *testing.T) {
	prev := cache.CRC()
	t.Cleanup(func() { cache.SetCRCForTest(prev) })
	dir := t.TempDir()
	pack := func(text string) {
		t.Helper()
		built := t.TempDir()
		fs, err := filestream.New(built, true, false)
		if err != nil {
			t.Fatal(err)
		}
		if !fs.Write(0, 2, []byte(text), 0) || fs.Close() != nil {
			t.Fatal("cannot write the cache")
		}
		files, err := os.ReadDir(built)
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range files {
			if err := os.Rename(filepath.Join(built, f.Name()), filepath.Join(dir, f.Name())); err != nil {
				t.Fatal(err)
			}
		}
	}
	get := func(a *OnDemand) string {
		rr := httptest.NewRecorder()
		a.RootHandler(rr, httptest.NewRequest(http.MethodGet, fmt.Sprintf("/config%d", cache.CRC().Table[2]), nil))
		return rr.Body.String()
	}

	pack("old config")
	cache.SetCRCForTest(&cache.CRCSnapshot{Table: []uint32{0, 0, 1}})
	fs, err := filestream.New(dir, false, true)
	if err != nil {
		t.Fatal(err)
	}
	a := &OnDemand{log: discardLogger(), cfg: Config{CachePath: dir}, cache: fs, cacheOf: cache.CRC()}
	t.Cleanup(func() { _ = a.Close() })
	if got := get(a); got != "old config" {
		t.Fatalf("before the rebuild: %q", got)
	}

	pack("new config")
	if got := get(a); got != "old config" {
		t.Errorf("before the new CRC table: %q, want the old file", got)
	}
	cache.SetCRCForTest(&cache.CRCSnapshot{Table: []uint32{0, 0, 2}})
	if got := get(a); got != "new config" {
		t.Errorf("after the rebuild: %q, want the new file", got)
	}
}

// TestRouteParam pins what Engine-TS's routes "<name>:param" take: one segment,
// which may be empty. Asked of its own router (Fastify 5).
func TestRouteParam(t *testing.T) {
	for path, want := range map[string]struct {
		param string
		ok    bool
	}{
		"/crc":     {"", true},
		"/crc123":  {"123", true},
		"/crc.mid": {".mid", true},
		"/crc123/": {"", false},
		"/crc/":    {"", false},
		"/crc/12":  {"", false},
		"/cr":      {"", false},
	} {
		param, ok := routeParam(path, "/crc")
		if ok != want.ok || ok && param != want.param {
			t.Errorf("routeParam(%q) = %q, %v; want %q, %v", path, param, ok, want.param, want.ok)
		}
	}
}

// TestArchiveCRCMatches pins that the CRC in a request is read as Engine-TS
// reads it: tryParseInt(crc, -1) !== CrcTable[n].
func TestArchiveCRCMatches(t *testing.T) {
	defer cache.SetCRCForTest(cache.CRC())
	cache.SetCRCForTest(&cache.CRCSnapshot{Table: []uint32{0, 0xde5b0d05}}) // -564458235
	for suffix, want := range map[string]bool{
		"-564458235":    true,
		" -564458235":   true,
		"-564458235x":   true,
		"-564458235.5":  true,
		"3730509061":    false, // the same bits, without the sign
		"-564458236":    false,
		"":              false,
		"x":             false,
		"-564458235000": false,
	} {
		if got := archiveCRCMatches(suffix, 1); got != want {
			t.Errorf("archiveCRCMatches(%q) = %v, want %v", suffix, got, want)
		}
	}
	// No number at all is -1, which could be a CRC too.
	cache.SetCRCForTest(&cache.CRCSnapshot{Table: []uint32{0, 0xffffffff}})
	if !archiveCRCMatches("", 1) {
		t.Error("nothing does not match a CRC of -1")
	}
}

// TestClientPage_CanvasIsOpaque: the client draws to a canvas without an alpha
// channel, as on Engine-TS's page (view/client.ejs).
func TestClientPage_CanvasIsOpaque(t *testing.T) {
	page, err := os.ReadFile("templates/client.html")
	if err != nil {
		t.Fatal(err)
	}
	if opaque := regexp.MustCompile(`getContext\('2d', \{\s*alpha: false\s*\}\)`); !opaque.Match(page) {
		t.Error("the canvas has an alpha channel")
	}
}
