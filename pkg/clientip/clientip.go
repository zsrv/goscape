// Package clientip says which address an HTTP request came from when the
// server may stand behind a reverse proxy. The websites goscape serves (the
// account portal, the game website) use it to tell their visitors apart.
package clientip

import (
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"strings"
)

// ParseTrustedProxies turns a module's trusted_proxies config strings into
// prefixes. Blank entries are skipped; anything that is not a CIDR is an
// error, so a typo fails Validate instead of silently switching the
// forwarding header off.
func ParseTrustedProxies(cidrs []string) ([]netip.Prefix, error) {
	var out []netip.Prefix
	for _, s := range cidrs {
		s = strings.TrimSpace(s)
		if s == "" {
			continue
		}
		pfx, err := netip.ParsePrefix(s)
		if err != nil {
			return nil, fmt.Errorf("trusted_proxies entry %q is not a CIDR: %w", s, err)
		}
		out = append(out, pfx.Masked())
	}
	return out, nil
}

func addrInAny(ip netip.Addr, prefixes []netip.Prefix) bool {
	for _, pfx := range prefixes {
		if pfx.Contains(ip) {
			return true
		}
	}
	return false
}

// Normalize parses an address, unmapping IPv4-in-IPv6 and dropping
// any zone, so one client always has one textual form.
func Normalize(s string) (netip.Addr, bool) {
	ip, err := netip.ParseAddr(strings.TrimSpace(s))
	if err != nil {
		return netip.Addr{}, false
	}
	return ip.Unmap().WithZone(""), true
}

// From resolves the client address. With no trusted proxies it is
// the peer address, as before. When the peer is a trusted proxy it is the
// right-most X-Forwarded-For hop that is not itself a trusted proxy:
// walking from the right is what makes the result unspoofable, since
// everything to the left of the first untrusted hop was written by the
// client. A hop that does not parse ends the walk at the peer address.
//
// Behind a reverse proxy the peer address is the proxy's for every
// visitor, and without this a per-address limit is one bucket for the whole
// site.
func From(r *http.Request, trusted []netip.Prefix) string {
	peerHost := r.RemoteAddr
	if h, _, err := net.SplitHostPort(r.RemoteAddr); err == nil {
		peerHost = h
	}
	peer, peerOK := Normalize(peerHost)
	fallback := peerHost
	if peerOK {
		fallback = peer.String()
	}
	if len(trusted) == 0 || !peerOK || !addrInAny(peer, trusted) {
		return fallback
	}
	var hops []string
	for _, v := range r.Header.Values("X-Forwarded-For") {
		for hop := range strings.SplitSeq(v, ",") {
			if hop = strings.TrimSpace(hop); hop != "" {
				hops = append(hops, hop)
			}
		}
	}
	for i := len(hops) - 1; i >= 0; i-- {
		ip, ok := Normalize(hops[i])
		if !ok {
			return fallback
		}
		if !addrInAny(ip, trusted) {
			return ip.String()
		}
	}
	return fallback
}

// limitPrefix6 is how much of an IPv6 address says whose it is. One line has
// at least a /64, of which its owner can use every address.
const limitPrefix6 = 64

// LimitKey is who a limit for each address counts: the address of the request
// (From), and for IPv6 the network it is in.
func LimitKey(r *http.Request, trusted []netip.Prefix) string {
	from := From(r, trusted)
	ip, ok := Normalize(from)
	if !ok || ip.Is4() {
		return from
	}
	network, err := ip.Prefix(limitPrefix6)
	if err != nil {
		return from
	}
	return network.String()
}
