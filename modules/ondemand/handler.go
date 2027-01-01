package ondemand

import (
	"io"
	"math"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/zsrv/goscape/pkg/cache"
	"github.com/zsrv/goscape/pkg/util/jsnum"
)

// publicMimeTypes are the types Engine-TS's static files (@fastify/static) have,
// for what may lie in public_dir. Anything else is application/octet-stream.
// They are written out here so that they do not depend on the computer's own
// table, which mime.TypeByExtension reads.
var publicMimeTypes = map[string]string{
	".css":   "text/css; charset=utf-8",
	".gif":   "image/gif",
	".html":  "text/html; charset=utf-8",
	".ico":   "image/vnd.microsoft.icon",
	".jpg":   "image/jpeg",
	".js":    "application/javascript; charset=utf-8",
	".json":  "application/json; charset=utf-8",
	".mid":   "audio/midi",
	".mjs":   "application/javascript; charset=utf-8",
	".png":   "image/png",
	".svg":   "image/svg+xml",
	".txt":   "text/plain; charset=utf-8",
	".wasm":  "application/wasm",
	".webp":  "image/webp",
	".woff2": "font/woff2",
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

// archiveCRCMatches reports whether the trailing portion of an archive route
// parses as the CRC that archive currently has.
//
// It reads the number as TS does (tryParseInt(crc, -1)): what follows the
// digits is ignored, and no number at all is -1. CRCs are signed.
func archiveCRCMatches(suffix string, file int) bool {
	snap := cache.CRC()
	if snap == nil || file < 0 || file >= len(snap.Table) {
		return false
	}
	got := jsnum.ParseInt(suffix)
	if math.IsNaN(got) {
		got = -1
	}
	return got == float64(int32(snap.Table[file]))
}

// worldmapPath is where the packer writes the world map archive, relative to
// the cache root — TS 'data/pack/mapview/worldmap.jag' (web.ts:252
// @1d25566c), written by `goscape-cli worldmap`.
var worldmapPath = filepath.Join("mapview", "worldmap.jag")

// routeParam returns what follows name in a path of Engine-TS's route
// "<name>:param", which is one segment: a path that goes on behind a slash is
// not of that route.
func routeParam(path, name string) (string, bool) {
	param, ok := strings.CutPrefix(path, name)
	return param, ok && !strings.Contains(param, "/")
}

func (a *OnDemand) RootHandler(w http.ResponseWriter, r *http.Request) {
	// GET / — TS `handler: (_req, reply) => reply.redirect('/rs2.cgi', 302)`
	// (web.ts:82-87 @1d25566c). The WebSocket upgrade on the same route is
	// WebSocketHandler's; a plain request for the root is sent to the
	// client page. (goscape answered 404.)
	if r.URL.Path == "/" {
		w.Header().Set("Location", "/rs2.cgi")
		w.WriteHeader(http.StatusFound)
		return
	}

	// GET /worldmap.jag — the first of TS's "map editor routes", registered
	// only on a debug world (web.ts:249-260 @1d25566c):
	//
	//	if (Environment.node.debug) {
	//	    fastify.get('/worldmap.jag', async (_req, reply) => {
	//	        const filePath = 'data/pack/mapview/worldmap.jag';
	//	        if (!fileExists(filePath)) { reply.status(404); return; }
	//	        return reply.type('application/octet-stream').send(fs.createReadStream(filePath));
	//	    });
	//
	// With debug off there is no such route and the request falls through
	// to the static files like any other path.
	if a.cfg.Debug && r.URL.Path == "/worldmap.jag" {
		a.serveWorldmap(w, r)
		return
	}

	// /crc:cachebust — archive checksums, whatever follows.
	if _, ok := routeParam(r.URL.Path, "/crc"); ok {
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
		if crc, ok := routeParam(r.URL.Path, ar.prefix); ok {
			// CRC gate — TS web.ts:164-250 @1d25566c. Engine-TS 8139461a
			// moved these routes from unconditional prefix matches to
			// `/<name>:crc` handlers that 404 unless the trailing value
			// equals CrcTable[n]. The client always appends the CRC it holds,
			// so a stale request now fails fast instead of being served an
			// archive the client will reject anyway.
			//
			// /crc itself stays ungated (handled above): it is how the client
			// learns the CRCs in the first place.
			if !archiveCRCMatches(crc, ar.file) {
				http.NotFound(w, r)
				return
			}
			a.serveArchive(w, r, 0, ar.file)
			return
		}
	}

	// rev-274: the /ondemand.zip and /build static routes (added at 244 from
	// web.ts:81-84) were DROPPED upstream — TS web.ts (dee467c8) no longer
	// serves either, and PackAll.ts no longer emits the backing
	// data/pack/ondemand.zip or data/pack/server/build artifacts. Routes
	// removed; the rev244-b6-* exceptions are retired (see docs/PORTING.md, T26).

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
// application/octet-stream, or answers a bare 404 when it is not a regular
// file (TS fileExists: `fs.statSync(filePath).isFile()`).
func (a *OnDemand) serveWorldmap(w http.ResponseWriter, _ *http.Request) {
	f, err := os.Open(filepath.Join(a.cfg.CachePath, worldmapPath))
	if err != nil {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	defer f.Close()
	if st, err := f.Stat(); err != nil || !st.Mode().IsRegular() {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.WriteHeader(http.StatusOK)
	_, _ = io.Copy(w, f)
}

// serveArchive serves archive/file from the module's FileStream under cacheMu.
// Returns 404 when the cache is not configured or the file is not present.
func (a *OnDemand) serveArchive(w http.ResponseWriter, r *http.Request, archive, file int) {
	a.cacheMu.Lock()
	var data []byte
	if fs := a.openCache(); fs != nil {
		data = fs.Read(archive, file, false)
	}
	a.cacheMu.Unlock()

	if data == nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	// Without it net/http sends an archive in chunks, and a client cannot tell
	// how much there is, nor a proxy that some of it is missing.
	w.Header().Set("Content-Length", strconv.Itoa(len(data)))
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
		ct = "application/octet-stream"
	}
	w.Header().Set("Content-Type", ct)

	http.ServeContent(w, r, stat.Name(), stat.ModTime(), f)
	return true
}
