package ondemand

import (
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strconv"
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

// archives are the client's files, in the order of the CRC table
// (web.ts:161 @ba0a2ae0). The table's first slot is not an archive.
var archives = []string{"title", "config", "interface", "media", "models", "textures", "wordenc", "sounds"}

// archiveCRCMatches reports whether suffix, what follows an archive's name in
// the request, is the CRC that archive currently has.
//
// TS parses with tryParseInt(crc, -1) and compares against CrcTable, so
// an absent or unparseable suffix yields -1 and can never match a real CRC.
// The CRC is a signed int32 on the wire (CrcTable holds getcrc output), so the
// comparison is done in int32 space; parsing into uint32 and comparing would
// reject every negative CRC.
func archiveCRCMatches(suffix string, archive int) bool {
	table := cache.CRC().Table
	if archive+1 >= len(table) {
		return false
	}
	got, err := strconv.ParseInt(suffix, 10, 64)
	if err != nil {
		return false
	}
	return int32(got) == int32(table[archive+1])
}

// isValidMapName matches the m{x}_{z} / l{x}_{z} cache-key convention used
// by goscape-client (see client.go:9479 / 9496). Anything else is rejected
// so the path joined under <cache_path>/client/maps cannot escape that dir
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

func (a *OnDemand) RootHandler(w http.ResponseWriter, r *http.Request) {
	// GET / — TS `handler: (_req, reply) => reply.redirect('/rs2.cgi', 302)`
	// (web.ts:74-79 @ba0a2ae0). The WebSocket upgrade on the same route is
	// WebSocketHandler's; a plain request for the root is sent to the
	// client page. (goscape answered 404.)
	if r.URL.Path == "/" {
		w.Header().Set("Location", "/rs2.cgi")
		w.WriteHeader(http.StatusFound)
		return
	}

	// /crc:cachebust — archive checksums, however the request ends.
	if strings.HasPrefix(r.URL.Path, "/crc") {
		w.Header().Set("Content-Type", "application/octet-stream")
		w.WriteHeader(http.StatusOK)
		w.Write(cache.CRC().Bytes)
		return
	}

	// /<archive>:crc — web.ts:161-175 @ba0a2ae0. The client appends the CRC
	// it holds, so a stale request fails fast instead of being served an
	// archive the client will reject anyway. /crc itself is how the client
	// learns the CRCs, so it is not gated.
	//
	// These routes start with fixed text and win over the song route below,
	// also for a request that ends in .mid.
	for i, name := range archives {
		if crc, ok := strings.CutPrefix(r.URL.Path, "/"+name); ok {
			if !archiveCRCMatches(crc, i) {
				http.NotFound(w, r)
				return
			}
			a.serveFile(w, r, name)
			return
		}
	}

	// /maps/ — goscape's own (no TS route): a client's signlink
	// CacheHTTPFallback fetches missing map/loc cache items here. Live clients
	// ask for map data over the game connection. The name is constrained to
	// ^[ml]\d+_\d+$ to guarantee the joined path stays under client/maps.
	if name, ok := strings.CutPrefix(r.URL.Path, "/maps/"); ok {
		if !isValidMapName(name) {
			http.NotFound(w, r)
			return
		}
		a.serveFile(w, r, "maps", name)
		return
	}

	// /rs2.cgi Java applet bootstrap — mirrors web.ts:88-113. Matched before
	// the public/ fallback to preserve TS dispatch order.
	if r.URL.Path == "/rs2.cgi" {
		a.Rs2CgiHandler(w, r)
		return
	}

	// /<song>_<crc>.mid
	if file := r.URL.Path[1:]; strings.HasSuffix(file, ".mid") && !strings.Contains(file, "/") {
		a.serveSong(w, r, file)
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

// serveSong answers a request for a song, "<name>_<crc>.mid" (web.ts:177-198
// @ba0a2ae0). The CRC is not checked. A client that has no CRC for a song says
// 12345678, and writes the spaces in its name as underscores.
func (a *OnDemand) serveSong(w http.ResponseWriter, r *http.Request, file string) {
	name, crc := "", file
	if i := strings.LastIndexByte(file, '_'); i != -1 {
		name, crc = file[:i], file[i+1:]
	}
	if crc == "12345678.mid" {
		name = strings.ReplaceAll(name, "_", " ")
	}
	name += ".mid"
	if strings.Contains(name, "..") {
		http.NotFound(w, r)
		return
	}
	a.serveFile(w, r, "songs", name)
}

// serveFile sends a file of the packed client, <cache_path>/client/<elem...>,
// or a 404 when it is not a regular file.
func (a *OnDemand) serveFile(w http.ResponseWriter, r *http.Request, elem ...string) {
	name := filepath.Join(append([]string{a.cfg.CachePath, "client"}, elem...)...)
	st, err := os.Stat(name)
	if err != nil || !st.Mode().IsRegular() {
		http.NotFound(w, r)
		return
	}
	data, err := os.ReadFile(name)
	if err != nil {
		a.log.Error("cannot read a client file", "file", name, "err", err)
		http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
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
