package ondemand

import (
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strings"
)

// Players who come in through the WebSocket bridge may have a reverse proxy in
// front of them, and then all have the proxy's address: one address ban or one
// login limit for everybody. Engine-TS has the setting web.trustProxy for it
// (web.ts resolveTrustProxy @fba2f4a3; Fastify's trustProxy and req.ip).
// goscape's is a list like the portal's account.trusted_proxies, where TS has a
// string; TS's "true", which trusts whoever connects, is 0.0.0.0/0 and ::/0.

// parseTrustedProxies reads the configured addresses and networks. An entry
// that is neither is an error rather than a proxy that is silently not trusted.
func parseTrustedProxies(list []string) ([]netip.Prefix, error) {
	var out []netip.Prefix
	for _, s := range list {
		s = strings.TrimSpace(s)
		if s == "" {
			continue
		}
		pfx, err := netip.ParsePrefix(s)
		if err != nil {
			addr, addrErr := netip.ParseAddr(s)
			if addrErr != nil {
				return nil, fmt.Errorf("ondemand: websocket.trusted_proxies entry %q is not an address or a CIDR: %w", s, err)
			}
			addr = addr.Unmap()
			pfx = netip.PrefixFrom(addr, addr.BitLen())
		}
		out = append(out, pfx.Masked())
	}
	return out, nil
}

// remoteAddr is the address of the player behind r: the peer's, or with a
// trusted proxy in front the last X-Forwarded-For entry that is not a trusted
// proxy itself. What is further left was written by the client. If every entry
// is trusted it is the first one, as in TS. nil means the peer's.
func remoteAddr(r *http.Request, trusted []netip.Prefix) net.Addr {
	isTrusted := func(ip netip.Addr) bool {
		for _, pfx := range trusted {
			if pfx.Contains(ip) {
				return true
			}
		}
		return false
	}
	peer, err := netip.ParseAddrPort(r.RemoteAddr)
	if err != nil || !isTrusted(peer.Addr().Unmap().WithZone("")) {
		return nil
	}

	hops := strings.Split(strings.Join(r.Header.Values("X-Forwarded-For"), ","), ",")
	var client netip.Addr
	for _, hop := range slices.Backward(hops) {
		hop := strings.TrimSpace(hop)
		if hop == "" {
			continue
		}
		ip, err := netip.ParseAddr(hop)
		if err != nil {
			return nil
		}
		client = ip.Unmap().WithZone("")
		if !isTrusted(client) {
			break
		}
	}
	if !client.IsValid() {
		return nil
	}
	// The port is the proxy's: X-Forwarded-For has none, and nothing uses it.
	return net.TCPAddrFromAddrPort(netip.AddrPortFrom(client, peer.Port()))
}
