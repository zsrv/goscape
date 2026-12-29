package webhook

import (
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"
)

// maxAddress is how long an address can be.
const maxAddress = 300

// CheckAddress says what is wrong with an address that somebody wants
// deliveries sent to, in words for whoever typed it; "" when nothing is. It
// goes by what is written: where the address leads is looked at with every
// connection (reachable).
func CheckAddress(raw string) string {
	u, err := url.Parse(raw)
	switch {
	case err != nil || u.Hostname() == "" || (u.Scheme != "https" && u.Scheme != "http"):
		return "It must be a complete address, such as https://app.example.com/goscape."
	case u.Scheme != "https":
		return "It must begin with https://."
	case len(raw) > maxAddress:
		return fmt.Sprintf("It can have %d characters.", maxAddress)
	case strings.Contains(raw, "#") || u.User != nil:
		return "It must have neither a #fragment nor a user name in it."
	case strings.ContainsFunc(raw, func(r rune) bool { return r <= ' ' || r >= 0x7f || strings.ContainsRune("\"'<>\\", r) }):
		return "It has characters that do not belong in an address."
	}
	if _, err := netip.ParseAddr(u.Hostname()); err == nil || !strings.Contains(strings.Trim(u.Hostname(), "."), ".") {
		return "It must have a name that is known on the internet, such as app.example.com. Your own machine cannot be reached from here."
	}
	if p := u.Port(); p != "" {
		if n, err := strconv.Atoi(p); err != nil || n > 65535 || (n != 443 && n < 1024) {
			return "The port must be 443, or one from 1024 on."
		}
	}
	return ""
}

// Not everything that looks like an address of the internet is somebody's
// place there. These are IANA's special-purpose registries, as far as netip
// does not know them by itself. Of IPv6 only 2000::/3 is given out at all, so
// what is taken away from it is all there is to list.
var (
	ipv6      = netip.MustParsePrefix("2000::/3")
	notPublic = prefixes(
		"0.0.0.0/8", "100.64.0.0/10", "192.0.0.0/24", "192.0.2.0/24", "192.88.99.0/24", "198.18.0.0/15",
		"198.51.100.0/24", "203.0.113.0/24", "240.0.0.0/4",
		"2001::/23", "2001:db8::/32", "2002::/16", "3fff::/20",
	)
)

func prefixes(list ...string) (out []netip.Prefix) {
	for _, s := range list {
		out = append(out, netip.MustParsePrefix(s))
	}
	return out
}

func within(a netip.Addr, list []netip.Prefix) bool {
	return slices.ContainsFunc(list, func(p netip.Prefix) bool { return p.Contains(a) })
}

// public is whether a is an address that anybody on the internet could reach.
func public(a netip.Addr) bool {
	if !a.IsGlobalUnicast() || a.IsPrivate() || a.Zone() != "" || within(a, notPublic) {
		return false
	}
	return a.Is4() || ipv6.Contains(a)
}

// reachable is whether a connection to a may be made. What is asked for comes
// from outside, and what answers must be outside too: the rest of the
// operator's network trusts requests from here more than it should trust
// whoever is behind them. This machine's own address counts as inside, even
// where it is a public one, because a firewall does not stand in between.
// allow names what may be reached all the same.
func reachable(a netip.Addr, allow []netip.Prefix, own func() ([]net.Addr, error)) bool {
	a = a.Unmap()
	if within(a, allow) {
		return true
	}
	if !public(a) {
		return false
	}
	mine, err := own()
	return err == nil && !slices.ContainsFunc(mine, func(m net.Addr) bool {
		n, ok := m.(*net.IPNet)
		return ok && n.IP.Equal(a.AsSlice())
	})
}
