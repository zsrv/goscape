package account

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestClientIPFrom(t *testing.T) {
	trusted, err := parseTrustedProxies([]string{"10.0.0.0/8", " ", "fd00::/8"})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name    string
		trusted bool
		peer    string
		xff     []string
		want    string
	}{
		{"no proxies configured: the header is ignored", false, "10.0.0.1:4000", []string{"203.0.113.9"}, "10.0.0.1"},
		{"peer is not a trusted proxy: the header is ignored", true, "198.51.100.7:4000", []string{"203.0.113.9"}, "198.51.100.7"},
		{"one trusted proxy", true, "10.0.0.1:4000", []string{"203.0.113.9"}, "203.0.113.9"},
		{"the client's own entries are to the left and do not count", true, "10.0.0.1:4000", []string{"1.2.3.4, 203.0.113.9"}, "203.0.113.9"},
		{"two trusted proxies in a chain", true, "10.0.0.1:4000", []string{"203.0.113.9, 10.0.0.2"}, "203.0.113.9"},
		{"several header lines read as one list", true, "10.0.0.1:4000", []string{"1.2.3.4", "203.0.113.9"}, "203.0.113.9"},
		{"no header from a trusted proxy: the peer", true, "10.0.0.1:4000", nil, "10.0.0.1"},
		{"only trusted hops: the peer", true, "10.0.0.1:4000", []string{"10.0.0.3, 10.0.0.2"}, "10.0.0.1"},
		{"a hop that is no address ends the walk at the peer", true, "10.0.0.1:4000", []string{"203.0.113.9, nonsense"}, "10.0.0.1"},
		{"an IPv4-mapped peer is the IPv4 address", true, "[::ffff:10.0.0.1]:4000", []string{"203.0.113.9"}, "203.0.113.9"},
		{"IPv6", true, "[fd00::1]:4000", []string{"2001:db8::5"}, "2001:db8::5"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodGet, "/", nil)
			r.RemoteAddr = tc.peer
			for _, v := range tc.xff {
				r.Header.Add("X-Forwarded-For", v)
			}
			pfx := trusted
			if !tc.trusted {
				pfx = nil
			}
			if got := clientIPFrom(r, pfx); got != tc.want {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestConfig_TrustedProxiesMustBeCIDRs(t *testing.T) {
	cfg := defaultConfig(t)
	cfg.Enable = true
	cfg.PublicURL = "http://portal.test"
	cfg.TrustedProxies = []string{"10.0.0.1"}
	if err := cfg.Validate(); err == nil {
		t.Fatal("Validate accepted a trusted_proxies entry that is not a CIDR")
	}
	cfg.TrustedProxies = []string{"10.0.0.1/32"}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("Validate: %v", err)
	}
}

// TestRegisterLimit_IsPerClientBehindAProxy: behind a reverse proxy every
// request has the proxy's peer address. The registration limit (5 an hour
// an address) used to be one bucket for the whole site there.
func TestRegisterLimit_IsPerClientBehindAProxy(t *testing.T) {
	p, _ := newTestPortal(t)
	p.trustedProxies, _ = parseTrustedProxies([]string{"127.0.0.0/8", "::1/128"})
	srv, c := portalClient(t, p)

	register := func(client, email string) int {
		form := url.Values{"email": {email}, "password": {"hunter2hunter2"}, "password2": {"hunter2hunter2"}}
		form.Set("csrf", csrfFor(t, c, srv.URL+"/register"))
		req, err := http.NewRequest(http.MethodPost, srv.URL+"/register", strings.NewReader(form.Encode()))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("X-Forwarded-For", client)
		resp, err := c.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	for i := range registerLimit {
		if code := register("203.0.113.1", "a"+string(rune('0'+i))+"@example.com"); code == http.StatusTooManyRequests {
			t.Fatalf("registration %d from the first client was limited", i+1)
		}
	}
	if code := register("203.0.113.1", "over@example.com"); code != http.StatusTooManyRequests {
		t.Errorf("registration %d from the first client: status %d, want 429", registerLimit+1, code)
	}
	if code := register("203.0.113.2", "other@example.com"); code == http.StatusTooManyRequests {
		t.Error("a second client behind the same proxy was limited by the first client's registrations")
	}
}
