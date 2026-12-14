// Package netguard keeps requests to addresses people type in (a channel's
// webhook, an AI model's base URL) off the server's own network: loopback,
// private, link-local (cloud metadata) and other addresses not on the public
// internet. Otherwise anyone with an account could make the server reach,
// and read back from, services only it can see.
package netguard

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"strings"
	"syscall"
	"time"
)

// ErrBlocked is the error for a request to an address that isn't public.
var ErrBlocked = errors.New("Paylist doesn't connect to addresses on a private network")

// Blocked reports whether ip is not a public internet address.
func Blocked(ip netip.Addr) bool {
	ip = ip.Unmap()
	if !ip.IsValid() || ip.IsLoopback() || ip.IsPrivate() || ip.IsUnspecified() ||
		ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsInterfaceLocalMulticast() || ip.IsMulticast() {
		return true
	}
	for _, p := range reserved {
		if p.Contains(ip) {
			return true
		}
	}
	return false
}

var reserved = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),      // "this network"
	netip.MustParsePrefix("100.64.0.0/10"),  // carrier-grade NAT, Tailscale
	netip.MustParsePrefix("192.0.0.0/24"),   // IETF protocol assignments
	netip.MustParsePrefix("198.18.0.0/15"),  // benchmarking
	netip.MustParsePrefix("240.0.0.0/4"),    // reserved, broadcast
	netip.MustParsePrefix("64:ff9b::/96"),   // NAT64, which can reach IPv4 inside
	netip.MustParsePrefix("64:ff9b:1::/48"), // local NAT64
	netip.MustParsePrefix("2002::/16"),      // 6to4, IPv4 inside
	netip.MustParsePrefix("fec0::/10"),      // site-local
}

// Transport is an HTTP transport (proxies from the environment) that, unless
// allowPrivate says so at the time, refuses to connect to addresses that
// aren't public. It checks
// the address it actually connects to, after DNS, so a name that resolves to
// a private address, or a redirect to one, is refused too. Through a proxy
// (HTTP_PROXY, HTTPS_PROXY), which may itself be on a private address, the
// destination's name is resolved and checked before the request goes.
func Transport(allowPrivate func() bool) *http.Transport {
	dialer := &net.Dialer{Timeout: 30 * time.Second, KeepAlive: 30 * time.Second}
	t := &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		DialContext:           dialer.DialContext,
		ForceAttemptHTTP2:     true,
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: 5 * time.Minute,
		IdleConnTimeout:       90 * time.Second,
		MaxIdleConnsPerHost:   16,
	}
	guarded := &net.Dialer{Timeout: dialer.Timeout, KeepAlive: dialer.KeepAlive, Control: control}
	proxies := proxyAddrs()
	t.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		if allowPrivate() || proxies[strings.ToLower(addr)] {
			return dialer.DialContext(ctx, network, addr) // the proxy the operator set
		}
		return guarded.DialContext(ctx, network, addr)
	}
	t.Proxy = func(r *http.Request) (*url.URL, error) {
		p, err := http.ProxyFromEnvironment(r)
		if err != nil || p == nil || allowPrivate() {
			return p, err
		}
		if err := checkHost(r.Context(), r.URL.Hostname()); err != nil {
			return nil, err
		}
		return p, nil
	}
	return t
}

// control refuses a connection to an address that isn't public.
func control(_, address string, _ syscall.RawConn) error {
	ap, err := netip.ParseAddrPort(address)
	if err != nil {
		return fmt.Errorf("%w: %s", ErrBlocked, address)
	}
	if Blocked(ap.Addr()) {
		return ErrBlocked
	}
	return nil
}

// checkHost resolves host and refuses it if any of its addresses isn't public.
func checkHost(ctx context.Context, host string) error {
	if ip, err := netip.ParseAddr(host); err == nil {
		if Blocked(ip) {
			return ErrBlocked
		}
		return nil
	}
	ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	if err != nil {
		// Not left to the proxy, which may know names (its network's) that aren't public.
		return fmt.Errorf("can't find %s: %w", host, err)
	}
	for _, ip := range ips {
		if Blocked(ip) {
			return ErrBlocked
		}
	}
	return nil
}

// proxyAddrs are the host:port of the proxies set in the environment.
func proxyAddrs() map[string]bool {
	out := map[string]bool{}
	for _, k := range []string{"HTTP_PROXY", "http_proxy", "HTTPS_PROXY", "https_proxy"} {
		v := strings.TrimSpace(os.Getenv(k))
		if v == "" {
			continue
		}
		if !strings.Contains(v, "://") {
			v = "http://" + v
		}
		u, err := url.Parse(v)
		if err != nil || u.Hostname() == "" {
			continue
		}
		port := u.Port()
		if port == "" {
			port = map[string]string{"https": "443", "socks5": "1080"}[u.Scheme]
			if port == "" {
				port = "80"
			}
		}
		out[strings.ToLower(net.JoinHostPort(u.Hostname(), port))] = true
	}
	return out
}
