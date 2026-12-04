package api

import (
	"net/http"
	"net/netip"
	"strings"
)

// clientIP returns the address of the client: the connection's peer, or, when
// that peer is a trusted proxy, the right-most X-Forwarded-For entry that is
// not itself a trusted proxy.
func clientIP(r *http.Request, trusted []netip.Prefix) string {
	peer, ok := parseAddr(r.RemoteAddr)
	if !ok {
		return r.RemoteAddr
	}

	if !isTrusted(peer, trusted) {
		return peer.String()
	}

	client := peer
	entries := strings.Split(strings.Join(r.Header.Values("X-Forwarded-For"), ","), ",")

	for i := len(entries) - 1; i >= 0; i-- {
		addr, ok := parseAddr(strings.TrimSpace(entries[i]))
		if !ok {
			break
		}

		client = addr

		if !isTrusted(addr, trusted) {
			break
		}
	}

	return client.String()
}

// parseAddr reads "ip" or "ip:port".
func parseAddr(s string) (netip.Addr, bool) {
	if addrPort, err := netip.ParseAddrPort(s); err == nil {
		return addrPort.Addr().Unmap(), true
	}

	addr, err := netip.ParseAddr(s)

	return addr.Unmap(), err == nil
}

func isTrusted(addr netip.Addr, trusted []netip.Prefix) bool {
	for _, prefix := range trusted {
		if prefix.Contains(addr) {
			return true
		}
	}

	return false
}
