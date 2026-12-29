package hiscore

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestCORS(t *testing.T) {
	const site, other = "https://site.example", "https://other.example"
	some, all := []string{"https://a.example", site}, []string{anyOrigin}
	for name, c := range map[string]struct {
		origins              []string
		method, path, origin string
		asks                 bool // with Access-Control-Request-Method
		status               int
		allowed, vary        string
	}{
		"off":                        {nil, "GET", "/v1/skills", site, false, 200, "", ""},
		"off, asked first":           {nil, "OPTIONS", "/v1/skills", site, true, 404, "", ""},
		"a site that may":            {some, "GET", "/v1/skills", site, false, 200, site, "Origin"},
		"in the test environment":    {some, "GET", "/test/v1/skills", site, false, 200, site, "Origin"},
		"an error":                   {some, "GET", "/v1/players/nobody", site, false, 404, site, "Origin"},
		"a site that may not":        {some, "GET", "/v1/skills", other, false, 200, "", "Origin"},
		"no site":                    {some, "GET", "/v1/skills", "", false, 200, "", "Origin"},
		"everybody":                  {all, "GET", "/v1/skills", other, false, 200, "*", ""},
		"everybody, and no site":     {all, "GET", "/v1/skills", "", false, 200, "*", ""},
		"asked first":                {some, "OPTIONS", "/v1/skills", site, true, 204, site, "Origin"},
		"asked first by another":     {some, "OPTIONS", "/v1/skills", other, true, 404, "", "Origin"},
		"asked first, everybody":     {all, "OPTIONS", "/test/v1/leaderboards/overall", other, true, 204, "*", ""},
		"OPTIONS for something else": {all, "OPTIONS", "/v1/skills", site, false, 404, "*", ""},
	} {
		t.Run(name, func(t *testing.T) {
			b := newBoth(t, func(cfg *Config) { cfg.CORSOrigins = c.origins })
			r := httptest.NewRequest(c.method, c.path, nil)
			if c.origin != "" {
				r.Header.Set("Origin", c.origin)
			}
			if c.asks {
				r.Header.Set("Access-Control-Request-Method", "GET")
			}
			w := httptest.NewRecorder()
			b.mux.ServeHTTP(w, r)
			h := w.Header()
			if w.Code != c.status || h.Get("Access-Control-Allow-Origin") != c.allowed || h.Get("Vary") != c.vary {
				t.Errorf("%d %v, want %d with %q", w.Code, h, c.status, c.allowed)
			}
			if h.Get("Access-Control-Allow-Credentials") != "" {
				t.Error("nothing here goes by a cookie")
			}
			if answered := h.Get("Access-Control-Allow-Headers") != ""; answered != (c.status == http.StatusNoContent) {
				t.Errorf("says which headers may be sent: %v", answered)
			}
			if exposed := h.Get("Access-Control-Expose-Headers") != ""; exposed != (c.allowed != "" && c.status != http.StatusNoContent) {
				t.Errorf("says which headers may be read: %v", exposed)
			}
		})
	}
}

// Asking first costs a caller nothing, and one who is over the limit is told
// so in a way that the site's script can read.
func TestCORS_Limit(t *testing.T) {
	b := newBoth(t, func(cfg *Config) { cfg.BackstopRate, cfg.CORSOrigins = 1, []string{anyOrigin} })
	for i, want := range []int{204, 204, 200, 429, 204} {
		method := http.MethodGet
		if want == 204 {
			method = http.MethodOptions
		}
		r := httptest.NewRequest(method, "/v1/skills", nil)
		r.Header.Set("Origin", "https://site.example")
		r.Header.Set("Access-Control-Request-Method", "GET")
		w := httptest.NewRecorder()
		b.mux.ServeHTTP(w, r)
		if w.Code != want || w.Header().Get("Access-Control-Allow-Origin") != anyOrigin {
			t.Errorf("request %d: %d %v, want %d", i+1, w.Code, w.Header(), want)
		}
	}
}
