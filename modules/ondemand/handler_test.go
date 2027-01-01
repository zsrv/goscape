package ondemand

import (
	"bytes"
	"flag"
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

// TestRootHandler_RootRedirectsToRs2Cgi pins TS web.ts:74-79 @ba0a2ae0:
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
		if got := archiveCRCMatches(suffix, 0); got != want {
			t.Errorf("archiveCRCMatches(%q) = %v, want %v", suffix, got, want)
		}
	}
	// No number at all is -1, which could be a CRC too.
	cache.SetCRCForTest(&cache.CRCSnapshot{Table: []uint32{0, 0xffffffff}})
	if !archiveCRCMatches("", 0) {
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
