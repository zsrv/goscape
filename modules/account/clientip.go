package account

import (
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"strings"
)

// parseTrustedProxies turns the trusted_proxies config strings into
// prefixes. Blank entries are skipped; anything that is not a CIDR is an
// error, so a typo fails Validate instead of silently switching the
// forwarding header off.
func parseTrustedProxies(cidrs []string) ([]netip.Prefix, error) {
	var out []netip.Prefix
	for _, s := range cidrs {
		s = strings.TrimSpace(s)
		if s == "" {
			continue
		}
		pfx, err := netip.ParsePrefix(s)
		if err != nil {
			return nil, fmt.Errorf("account: trusted_proxies entry %q is not a CIDR: %w", s, err)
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

// normalizeAddr parses an address, unmapping IPv4-in-IPv6 and dropping
// any zone, so one client always has one textual form.
func normalizeAddr(s string) (netip.Addr, bool) {
	ip, err := netip.ParseAddr(strings.TrimSpace(s))
	if err != nil {
		return netip.Addr{}, false
	}
	return ip.Unmap().WithZone(""), true
}

// clientIP is the address the portal takes for the caller's: it keys the
// rate limiters and is written to audit rows and sessions.
func (p *portal) clientIP(r *http.Request) string {
	return clientIPFrom(r, p.trustedProxies)
}

// clientIPFrom resolves the client address. With no trusted proxies it is
// the peer address, as before. When the peer is a trusted proxy it is the
// right-most X-Forwarded-For hop that is not itself a trusted proxy:
// walking from the right is what makes the result unspoofable, since
// everything to the left of the first untrusted hop was written by the
// client. A hop that does not parse ends the walk at the peer address.
//
// Behind a reverse proxy the peer address is the proxy's for every
// visitor, and without this the per-address limits (registrations, mail)
// are one bucket for the whole site.
func clientIPFrom(r *http.Request, trusted []netip.Prefix) string {
	peerHost := r.RemoteAddr
	if h, _, err := net.SplitHostPort(r.RemoteAddr); err == nil {
		peerHost = h
	}
	peer, peerOK := normalizeAddr(peerHost)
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
		ip, ok := normalizeAddr(hops[i])
		if !ok {
			return fallback
		}
		if !addrInAny(ip, trusted) {
			return ip.String()
		}
	}
	return fallback
}
