package hiscore

import (
	"net/http"
	"net/url"
	"slices"
	"strings"
	"unicode"
)

// anyOrigin in Config.CORSOrigins stands for every site.
const anyOrigin = "*"

// isOrigin is whether s is an origin the way a browser writes it in the
// Origin header, which is what it is compared with: anything else would never
// match, and nobody would be told why.
func isOrigin(s string) bool {
	u, err := url.Parse(s)
	if err != nil || u.Hostname() == "" || strings.ContainsFunc(s, func(r rune) bool { return r > unicode.MaxASCII }) {
		return false
	}
	switch u.Scheme {
	case "https":
		return u.Port() != "443" && s == strings.ToLower("https://"+u.Host)
	case "http":
		return u.Port() != "80" && s == strings.ToLower("http://"+u.Host)
	}
	return false
}

// share lets scripts of the configured sites read the reply to r. It reports
// whether that was all there is to do: before some requests a browser asks if
// it may send them. Nothing here goes by a cookie, so it makes no difference
// who is at the browser.
func (a *api) share(w http.ResponseWriter, r *http.Request) (answered bool) {
	origins := a.cfg.CORSOrigins
	if len(origins) == 0 {
		return false
	}
	h := w.Header()
	origin := r.Header.Get("Origin")
	if slices.Contains(origins, anyOrigin) {
		h.Set("Access-Control-Allow-Origin", anyOrigin)
	} else {
		// Also without an Origin: a cache must not give one site's reply, or
		// nobody's, to another.
		h.Add("Vary", "Origin")
		if origin == "" || !slices.Contains(origins, origin) {
			return false
		}
		h.Set("Access-Control-Allow-Origin", origin)
	}
	if r.Method == http.MethodOptions && r.Header.Get("Access-Control-Request-Method") != "" {
		h.Set("Access-Control-Allow-Methods", "GET, HEAD")
		h.Set("Access-Control-Allow-Headers", "Authorization, If-None-Match")
		h.Set("Access-Control-Max-Age", "600")
		w.WriteHeader(http.StatusNoContent)
		return true
	}
	h.Set("Access-Control-Expose-Headers", "ETag, Retry-After, Deprecation, Sunset, Link")
	return false
}
