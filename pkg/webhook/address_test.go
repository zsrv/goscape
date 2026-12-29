package webhook

import (
	"errors"
	"net"
	"net/netip"
	"strings"
	"testing"
)

func TestCheckAddress(t *testing.T) {
	for _, good := range []string{
		"https://app.example.com/goscape", "https://app.example.com", "https://app.example.com:443/x?y=1",
		"https://app.example.com:1024/", "https://app.example.com:8443/", "https://xn--bcher-kva.example/hook",
	} {
		if why := CheckAddress(good); why != "" {
			t.Errorf("%s: %s", good, why)
		}
	}
	for bad, want := range map[string]string{
		"":                                        "complete address",
		"app.example.com":                         "complete address",
		"/goscape":                                "complete address",
		"ftp://app.example.com/":                  "complete address",
		"https://":                                "complete address",
		"https://:443/":                           "complete address",
		"https://app.example.com:x/":              "complete address",
		"http://app.example.com/":                 "begin with https://",
		"https://app.example.com/#a":              "#fragment",
		"https://app.example.com/#":               "#fragment",
		"https://me@app.example.com/":             "user name",
		"https://app.example.com/a b":             "characters that do not belong",
		"https://app.example.com/<x>":             "characters that do not belong",
		"https://bücher.example/":                 "characters that do not belong",
		"https://localhost/":                      "known on the internet",
		"https://localhost./":                     "known on the internet",
		"https://intranet:8443/":                  "known on the internet",
		"https://192.0.2.1/":                      "known on the internet",
		"https://93.184.215.14/":                  "known on the internet",
		"https://[::1]:8443/":                     "known on the internet",
		"https://app.example.com:80/":             "The port",
		"https://app.example.com:22/":             "The port",
		"https://app.example.com:1023/":           "The port",
		"https://app.example.com:65536/":          "The port",
		"https://a.b/" + strings.Repeat("x", 300): "300 characters",
	} {
		if why := CheckAddress(bad); !strings.Contains(why, want) {
			t.Errorf("%s: %q, want something about %q", bad, why, want)
		}
	}
	// As long as it can be.
	if why := CheckAddress("https://a.b/" + strings.Repeat("x", maxAddress-len("https://a.b/"))); why != "" {
		t.Error(why)
	}
}

func TestReachable(t *testing.T) {
	none := func() ([]net.Addr, error) { return nil, nil }
	for _, a := range []string{"93.184.215.14", "8.8.8.8", "1.1.1.1", "100.63.255.255", "100.128.0.1", "172.15.0.1", "172.32.0.1", "192.0.1.1", "198.17.0.1", "198.20.0.1", "223.255.255.255", "2606:2800:21f:cb07::1", "2a00:1450::1", "::ffff:8.8.8.8"} {
		if !reachable(netip.MustParseAddr(a), nil, none) {
			t.Errorf("%s cannot be reached", a)
		}
	}
	for _, a := range []string{
		"0.0.0.0", "0.1.2.3", "10.0.0.1", "10.255.255.255", "100.64.0.1", "100.127.255.255", "127.0.0.1", "127.8.8.8",
		"169.254.169.254", "172.16.0.1", "172.31.255.255", "192.0.0.1", "192.0.2.1", "192.88.99.1", "192.168.0.1",
		"198.18.0.1", "198.19.255.255", "198.51.100.1", "203.0.113.1", "224.0.0.1", "239.1.1.1", "240.0.0.1", "255.255.255.255",
		"::", "::1", "::8.8.8.8", "::ffff:127.0.0.1", "::ffff:10.0.0.1", "::ffff:169.254.169.254", "64:ff9b::a00:1", "64:ff9b:1::1", "100::1",
		"2001::1", "2001:db8::1", "2002:a00:1::1", "3fff::1", "fc00::1", "fd12:3456::1", "fe80::1", "fe80::1%eth0", "fec0::1", "ff02::1", "2606:2800::1%eth0",
	} {
		if reachable(netip.MustParseAddr(a), nil, none) {
			t.Errorf("%s can be reached", a)
		}
	}
}

func TestReachable_Exceptions(t *testing.T) {
	mine := func() ([]net.Addr, error) {
		return []net.Addr{
			&net.IPNet{IP: net.ParseIP("93.184.215.14"), Mask: net.CIDRMask(24, 32)},
			&net.IPNet{IP: net.ParseIP("2606:2800::1"), Mask: net.CIDRMask(64, 128)},
		}, nil
	}
	allow := prefixes("10.1.0.0/16", "2606:2800::1/128")
	for a, want := range map[string]bool{
		// This machine's own address is inside, its neighbour's is not.
		"93.184.215.14": false, "::ffff:93.184.215.14": false, "93.184.215.15": true,
		"10.1.2.3": true, "::ffff:10.1.2.3": true, "10.2.0.1": false,
		"2606:2800::1": true, "2606:2800::2": true,
	} {
		if got := reachable(netip.MustParseAddr(a), allow, mine); got != want {
			t.Errorf("%s: %t", a, got)
		}
	}
	broken := func() ([]net.Addr, error) { return nil, errors.New("no") }
	if reachable(netip.MustParseAddr("8.8.8.8"), nil, broken) {
		t.Error("reached without knowing whether it is this machine")
	}
}
