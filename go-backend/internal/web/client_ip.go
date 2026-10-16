package web

import (
	"net"
	"net/http"
	"net/netip"
	"strings"
)

// ClientIP only accepts forwarding headers from explicitly trusted peers. Walk
// XFF right-to-left so an untrusted client's supplied prefix cannot bypass limits.
func ClientIP(r *http.Request, trustedCIDRs string) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	peer, err := netip.ParseAddr(host)
	if err != nil {
		return host
	}
	trusted := func(ip netip.Addr) bool {
		for _, value := range strings.Split(trustedCIDRs, ",") {
			if prefix, err := netip.ParsePrefix(strings.TrimSpace(value)); err == nil && prefix.Contains(ip.Unmap()) {
				return true
			}
		}
		return false
	}
	if !trusted(peer) {
		return peer.Unmap().String()
	}
	forwarded := r.Header.Get("X-Forwarded-For")
	if forwarded == "" {
		forwarded = r.Header.Get("X-Real-IP")
	}
	if len(forwarded) > 2048 {
		return peer.Unmap().String()
	}
	chain := strings.Split(forwarded, ",")
	for i := len(chain) - 1; i >= 0 && trusted(peer); i-- {
		ip, err := netip.ParseAddr(strings.TrimSpace(chain[i]))
		if err != nil {
			return peer.Unmap().String()
		}
		peer = ip
	}
	return peer.Unmap().String()
}
