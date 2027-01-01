package clientip

import (
	"net/http"
	"net/http/httptest"
	"net/netip"
	"testing"
)

func TestFrom(t *testing.T) {
	trusted, err := ParseTrustedProxies([]string{"10.0.0.0/8", " ", "fd00::/8"})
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
			if got := From(r, pfx); got != tc.want {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestParseTrustedProxies_RefusesAnythingButACIDR(t *testing.T) {
	if _, err := ParseTrustedProxies([]string{"10.0.0.0/8", "10.0.0.1"}); err == nil {
		t.Fatal("accepted an entry that is not a CIDR")
	}
}

func TestLimitKey(t *testing.T) {
	proxy := []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")}
	for _, c := range []struct{ peer, forwarded, want string }{
		{"203.0.113.9:1", "", "203.0.113.9"},
		{"[2001:db8:1:2:3:4:5:6]:1", "", "2001:db8:1:2::/64"},
		{"[2001:db8:1:2:ffff::1]:1", "", "2001:db8:1:2::/64"},
		{"[2001:db8:1:3::1]:1", "", "2001:db8:1:3::/64"},
		{"[::ffff:203.0.113.9]:1", "", "203.0.113.9"},
		{"10.0.0.1:1", "2001:db8:1:2::9", "2001:db8:1:2::/64"},
		{"10.0.0.1:1", "198.51.100.7", "198.51.100.7"},
		{"pipe", "", "pipe"},
	} {
		r := httptest.NewRequest("GET", "/", nil)
		r.RemoteAddr = c.peer
		if c.forwarded != "" {
			r.Header.Set("X-Forwarded-For", c.forwarded)
		}
		if got := LimitKey(r, proxy); got != c.want {
			t.Errorf("%s, forwarded for %q: %q, want %q", c.peer, c.forwarded, got, c.want)
		}
	}
}
