package ondemand

import (
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/zsrv/goscape/pkg/cache"
)

// publicMimeTypes mirrors web.ts:26-32 MIME_TYPES. The TS fallback Content-Type
// for unknown extensions is "text/plain" (web.ts:117), not the stdlib
// application/octet-stream sniff — so we mirror the map explicitly rather than
// rely on mime.TypeByExtension / http.ServeFile's sniffing.
var publicMimeTypes = map[string]string{
	".js":   "application/javascript",
	".mjs":  "application/javascript",
	".css":  "text/css",
	".html": "text/html",
	".wasm": "application/wasm",
	".sf2":  "application/octet-stream",
}

// archiveRoutes maps URL prefix → archive-0 file index.
// Verified against Engine-TS 9aadcec4 src/web.ts:65-80:
//
//	/title       → cache.read(0, 1)
//	/config      → cache.read(0, 2)
//	/interface   → cache.read(0, 3)
//	/media       → cache.read(0, 4)
//	/versionlist → cache.read(0, 5)  (NEW at 244; replaces 225's /models loose-file route)
//	/textures    → cache.read(0, 6)
//	/wordenc     → cache.read(0, 7)
//	/sounds      → cache.read(0, 8)
//
// Prefix order matters: more-specific prefixes must appear before less-specific
// ones (e.g. /versionlist before /v, if any). The table is checked in order.
var archiveRoutes = []struct {
	prefix string
	file   int
}{
	{"/title", 1},
	{"/config", 2},
	{"/interface", 3},
	{"/media", 4},
	{"/versionlist", 5},
	{"/textures", 6},
	{"/wordenc", 7},
	{"/sounds", 8},
}

// isValidMapName matches the m{x}_{z} / l{x}_{z} cache-key convention used
// by goscape-client (see client.go:9479 / 9496). Anything else is rejected
// so the path joined under data/pack/client/maps cannot escape that dir
// via "..", absolute paths, or unexpected segments.
func isValidMapName(s string) bool {
	if len(s) < 4 || (s[0] != 'm' && s[0] != 'l') {
		return false
	}
	underscore := -1
	for i := 1; i < len(s); i++ {
		c := s[i]
		if c == '_' {
			if underscore != -1 {
				return false
			}
			underscore = i
			continue
		}
		if c < '0' || c > '9' {
			return false
		}
	}
	// require at least one digit on each side of the single underscore
	return underscore > 1 && underscore < len(s)-1
}

// worldmapPath is where the packer writes the world map archive, relative to
// the cache root — TS 'data/pack/mapview/worldmap.jag' (web.ts:133
// @2e3bcf43), written by `goscape-cli worldmap`.
var worldmapPath = filepath.Join("mapview", "worldmap.jag")

func (a *OnDemand) RootHandler(w http.ResponseWriter, r *http.Request) {
	// GET /worldmap.jag — TS web.ts:132-139 @2e3bcf43:
	//
	//	} else if (url.pathname === '/worldmap.jag') {
	//	    if (fs.existsSync('data/pack/mapview/worldmap.jag')) {
	//	        return new Response(Bun.file('data/pack/mapview/worldmap.jag'), {
	//	            headers: { 'Content-Type': 'application/octet-stream' } });
	//	    }
	//	}
	//
	// Served on every world at this pin (the debug-only registration is the
	// 274 pin's). When the file is missing the request falls through to the
	// static files like any other path.
	if r.URL.Path == "/worldmap.jag" && a.serveWorldmap(w) {
		return
	}

	// /crc — archive checksums (unchanged from 225).
	if strings.HasPrefix(r.URL.Path, "/crc") {
		w.Header().Set("Content-Type", "application/octet-stream")
		w.WriteHeader(http.StatusOK)
		w.Write(cache.CRC().Bytes)
		return
	}

	// Archive-0 routes: /title, /config, /interface, /media, /versionlist,
	// /textures, /wordenc, /sounds — each reads from FileStream cache.read(0, N).
	// Verified against Engine-TS 9aadcec4 src/web.ts:65-80.
	// Missing-file posture: 404 (established goscape-ondemand posture; TS would
	// 500 via Bun non-null assertion on cache.read(0, N)! — decision row).
	for _, ar := range archiveRoutes {
		if strings.HasPrefix(r.URL.Path, ar.prefix) {
			a.serveArchive(w, r, 0, ar.file)
			return
		}
	}

	// /ondemand.zip — new at 244 (web.ts:81-82): static file served from CWD.
	if strings.HasPrefix(r.URL.Path, "/ondemand.zip") {
		a.serveStaticFile(w, r, filepath.Join("data", "pack", "ondemand.zip"))
		return
	}

	// /build — new at 244 (web.ts:83-84): static file served from CWD.
	if strings.HasPrefix(r.URL.Path, "/build") {
		a.serveStaticFile(w, r, filepath.Join("data", "pack", "server", "build"))
		return
	}

	// /maps/ — goscape-specific HTTP cache fallback for per-zone map/loc files.
	// No analog in 244 web.ts; kept as-is for the goscape-client CacheHTTPFallback
	// arrangement. Revisit at B6 when the client arrangement changes.
	if after, ok := strings.CutPrefix(r.URL.Path, "/maps/"); ok {
		// The name is constrained to ^[ml]\d+_\d+$ to guarantee the joined path
		// resolves under data/pack/client/maps.
		name := after
		if !isValidMapName(name) {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		http.ServeFile(w, r, filepath.Join("data", "pack", "client", "maps", name))
		return
	}

	// /rs2.cgi Java applet bootstrap — mirrors web.ts:88-113. Matched before
	// the public/ fallback to preserve TS dispatch order.
	if r.URL.Path == "/rs2.cgi" {
		a.Rs2CgiHandler(w, r)
		return
	}

	// public/ static-file fallback — mirrors web.ts:114-119.
	// http.Dir handles path-traversal safety (rejects ".." escape and absolute
	// paths via cleaning + filepath.Join scoped to the root).
	if a.servePublic(w, r) {
		return
	}

	a.log.Debug("unmatched path", "path", r.URL.Path, "sourceIPs", a.clientIP(r))
	http.NotFound(w, r)
}

// serveWorldmap streams <cache_path>/mapview/worldmap.jag as
// application/octet-stream and reports true, or writes nothing and reports
// false when there is no such regular file.
func (a *OnDemand) serveWorldmap(w http.ResponseWriter) bool {
	f, err := os.Open(filepath.Join(a.cfg.CachePath, worldmapPath))
	if err != nil {
		return false
	}
	defer f.Close()
	if st, err := f.Stat(); err != nil || !st.Mode().IsRegular() {
		return false
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.WriteHeader(http.StatusOK)
	_, _ = io.Copy(w, f)
	return true
}

// serveArchive serves archive/file from the module's FileStream under cacheMu.
// Returns 404 when the cache is not configured or the file is not present.
func (a *OnDemand) serveArchive(w http.ResponseWriter, r *http.Request, archive, file int) {
	a.cacheMu.Lock()
	var data []byte
	if a.cache != nil {
		data = a.cache.Read(archive, file, false)
	}
	a.cacheMu.Unlock()

	if data == nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.WriteHeader(http.StatusOK)
	w.Write(data)
}

// serveStaticFile serves a static file at filePath relative to the CWD.
// Returns 404 when the file is absent (goscape-ondemand posture; TS would 500).
// Reads + writes explicitly (mirroring serveArchive) so the module's
// octet-stream Content-Type posture sticks — http.ServeFile would sniff and
// overwrite a pre-set Content-Type header.
func (a *OnDemand) serveStaticFile(w http.ResponseWriter, r *http.Request, filePath string) {
	data, err := os.ReadFile(filePath)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.WriteHeader(http.StatusOK)
	w.Write(data)
}

// clientIP returns the request's source IP per the configured
// SourceIPExtractor (defaults to cf-connecting-ip / x-forwarded-for to match
// the TS upstream's web.ts getIp()), falling back to r.RemoteAddr. Returns
// the empty string when no extractor is configured.
func (a *OnDemand) clientIP(r *http.Request) string {
	if a.sourceIPs == nil {
		return ""
	}
	return a.sourceIPs.Get(r)
}

// servePublic serves r from the configured public dir. Returns true if the
// request was handled (success or 4xx surfaced by the stdlib), false if no
// public root is configured or the path did not resolve to a regular file —
// in which case the caller should fall through to 404.
func (a *OnDemand) servePublic(w http.ResponseWriter, r *http.Request) bool {
	if a.cfg.PublicDir == "" {
		return false
	}

	root := http.Dir(a.cfg.PublicDir)
	f, err := root.Open(r.URL.Path)
	if err != nil {
		return false
	}
	defer f.Close()

	stat, err := f.Stat()
	if err != nil || stat.IsDir() {
		return false
	}

	ct, ok := publicMimeTypes[strings.ToLower(path.Ext(r.URL.Path))]
	if !ok {
		ct = "text/plain"
	}
	w.Header().Set("Content-Type", ct)

	http.ServeContent(w, r, stat.Name(), stat.ModTime(), f)
	return true
}
