package hiscore

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
)

// The limit of an address holds whatever headers its requests have, unless
// they come from a proxy that the config names: then it is each caller's own.
func TestBackstop_WhoseAddress(t *testing.T) {
	const proxy, caller = "10.42.0.7", "198.51.100.7"
	for name, c := range map[string]struct {
		peer, header string
		values       []string // of the header, one for each request
		want         []int
	}{
		"Forwarded by the caller":       {caller, "Forwarded", []string{"for=192.0.2.1", "for=192.0.2.2"}, []int{200, 429}},
		"X-Real-IP by the caller":       {caller, "X-Real-IP", []string{"192.0.2.1", "192.0.2.2"}, []int{200, 429}},
		"X-Forwarded-For by the caller": {caller, "X-Forwarded-For", []string{"192.0.2.1", "192.0.2.2"}, []int{200, 429}},
		"Forwarded through the proxy":   {proxy, "Forwarded", []string{"for=192.0.2.1", "for=192.0.2.2"}, []int{200, 429}},
		"a made-up hop before the real": {proxy, "X-Forwarded-For", []string{"192.0.2.1, " + caller, "192.0.2.2, " + caller}, []int{200, 429}},
		"two callers of the proxy's":    {proxy, "X-Forwarded-For", []string{caller, "198.51.100.8", caller}, []int{200, 200, 429}},
	} {
		t.Run(name, func(t *testing.T) {
			b := newBoth(t, func(c *Config) { c.BackstopRate, c.TrustedProxies = 1, []string{"10.42.0.0/16"} })
			var got []int
			for _, v := range c.values {
				r := httptest.NewRequest(http.MethodGet, "/v1/skills", nil)
				r.RemoteAddr = c.peer + ":1"
				r.Header.Set(c.header, v)
				w := httptest.NewRecorder()
				b.mux.ServeHTTP(w, r)
				got = append(got, w.Code)
			}
			if !slices.Equal(got, c.want) {
				t.Errorf("%v, want %v", got, c.want)
			}
		})
	}
}
