package safehttp

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"time"
)

var deniedNetworks = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"), netip.MustParsePrefix("10.0.0.0/8"),
	netip.MustParsePrefix("100.64.0.0/10"), netip.MustParsePrefix("127.0.0.0/8"),
	netip.MustParsePrefix("169.254.0.0/16"), netip.MustParsePrefix("172.16.0.0/12"),
	netip.MustParsePrefix("192.0.0.0/24"), netip.MustParsePrefix("192.0.2.0/24"),
	netip.MustParsePrefix("192.88.99.0/24"), netip.MustParsePrefix("192.168.0.0/16"),
	netip.MustParsePrefix("198.18.0.0/15"), netip.MustParsePrefix("198.51.100.0/24"),
	netip.MustParsePrefix("203.0.113.0/24"), netip.MustParsePrefix("224.0.0.0/3"),
	netip.MustParsePrefix("2001::/23"), netip.MustParsePrefix("2001:db8::/32"),
	netip.MustParsePrefix("2002::/16"), netip.MustParsePrefix("3fff::/20"),
}

func publicIP(ip netip.Addr) bool {
	if !ip.IsValid() || ip.Zone() != "" {
		return false
	}
	ip = ip.Unmap()
	if !ip.IsGlobalUnicast() || ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast() {
		return false
	}
	if ip.Is6() && !netip.MustParsePrefix("2000::/3").Contains(ip) {
		return false
	}
	for _, network := range deniedNetworks {
		if network.Contains(ip) {
			return false
		}
	}
	return true
}

// allowedHost checks the optional AI_ALLOWED_HOSTS list. An empty list (or
// "*") allows any host: the destination must still be a public address,
// which ValidateURL and dialPublic enforce for every request.
func allowedHost(host, hosts string) bool {
	if host == "" {
		return false
	}
	if list := strings.TrimSpace(hosts); list == "" || list == "*" {
		return true
	}
	for _, candidate := range strings.Split(hosts, ",") {
		if strings.EqualFold(host, strings.TrimSpace(candidate)) && host != "" {
			return true
		}
	}
	return false
}

func ValidateURL(raw, hosts string) error {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || strings.Contains(raw, "#") || u.Opaque != "" || (u.Port() != "" && u.Port() != "443") {
		return errors.New("AI base_url must be HTTPS on port 443 without credentials, query or fragment")
	}
	if !allowedHost(u.Hostname(), hosts) {
		return errors.New("AI base_url host is not in AI_ALLOWED_HOSTS")
	}
	if ip, err := netip.ParseAddr(u.Hostname()); err == nil && !publicIP(ip) {
		return errors.New("AI base_url must not address a private or reserved network")
	}
	return nil
}

type guardedTransport struct {
	hosts string
	base  *http.Transport
}

func (t *guardedTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if err := ValidateURL(req.URL.String(), t.hosts); err != nil {
		return nil, err
	}
	return t.base.RoundTrip(req)
}

// Resolve once per connection and dial the validated IP directly to prevent DNS rebinding.
func dialPublic(ctx context.Context, network, address string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(address)
	if err != nil || port != "443" {
		return nil, errors.New("invalid AI destination")
	}
	ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	if err != nil {
		return nil, err
	}
	if len(ips) == 0 {
		return nil, errors.New("AI destination has no addresses")
	}
	for _, ip := range ips {
		if !publicIP(ip) {
			return nil, errors.New("AI destination resolves to a private or reserved network")
		}
	}
	dialer := net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}
	for _, ip := range ips {
		conn, dialErr := dialer.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
		if dialErr == nil {
			return conn, nil
		}
		err = dialErr
	}
	return nil, err
}

func NewClient(hosts string, timeout time.Duration) *http.Client {
	transport := &http.Transport{
		DialContext: dialPublic, MaxIdleConns: 64, MaxIdleConnsPerHost: 16,
		IdleConnTimeout: 90 * time.Second, TLSHandshakeTimeout: 10 * time.Second,
		ResponseHeaderTimeout: timeout, ForceAttemptHTTP2: true,
	}
	return &http.Client{
		Timeout:   timeout,
		Transport: &guardedTransport{hosts: hosts, base: transport},
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return errors.New("AI redirects are disabled")
		},
	}
}
