package mcpserver

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"time"
)

// blockedNets lists ranges that net.IP's predicates do not cover but that reach
// internal hosts or cloud metadata endpoints.
var blockedNets = mustParseCIDRs(
	"0.0.0.0/8",       // "this network"
	"100.64.0.0/10",   // carrier-grade NAT (includes 100.100.100.200 metadata)
	"198.18.0.0/15",   // benchmarking
	"192.0.0.0/24",    // IETF protocol assignments (includes 192.0.0.192 metadata)
	"100::/64",        // discard
	"::ffff:0:0:0/96", // IPv4-translated: embeds an IPv4 address
	"240.0.0.0/4",     // reserved, and the broadcast address
	"::/96",           // IPv4-compatible: embeds an IPv4 address
	"64:ff9b::/96",    // NAT64: embeds an IPv4 address
	"64:ff9b:1::/48",  // local-use NAT64
	"2001::/32",       // Teredo: embeds an IPv4 address
	"2002::/16",       // 6to4: embeds an IPv4 address
	"fec0::/10",       // deprecated site-local
)

func mustParseCIDRs(cidrs ...string) []*net.IPNet {
	nets := make([]*net.IPNet, len(cidrs))
	for i, c := range cidrs {
		_, n, err := net.ParseCIDR(c)
		if err != nil {
			panic(err)
		}
		nets[i] = n
	}
	return nets
}

// isBlockedIP returns true if the IP is private, loopback, link-local,
// multicast, unspecified, or in one of blockedNets.
func isBlockedIP(ip net.IP) bool {
	if ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.IsMulticast() || ip.IsUnspecified() {
		return true
	}
	for _, n := range blockedNets {
		if n.Contains(ip) {
			return true
		}
	}
	return false
}

// urlHTTPClient returns the client for fetching a user-supplied URL: the
// SSRF-safe client unless OASTOOLS_ALLOW_PRIVATE_IPS is set, in which case it
// returns nil so the caller uses its default.
func urlHTTPClient() *http.Client {
	if cfg.AllowPrivateIPs {
		return nil
	}
	return newSafeHTTPClient()
}

// newSafeHTTPClient creates an HTTP client that blocks requests to
// private/loopback/link-local IPs. Used by the MCP server to prevent
// SSRF when resolving specs from URLs provided by AI agents.
func newSafeHTTPClient() *http.Client {
	dialer := &net.Dialer{Timeout: 10 * time.Second}

	return &http.Client{
		Timeout: 30 * time.Second,
		Transport: &http.Transport{
			// Each caller builds a client for one request and drops it, so a kept
			// alive connection could never be reused and would stay open.
			DisableKeepAlives: true,
			DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
				host, port, err := net.SplitHostPort(addr)
				if err != nil {
					return nil, err
				}
				ips, err := net.DefaultResolver.LookupIPAddr(ctx, host)
				if err != nil {
					return nil, err
				}
				for _, ipAddr := range ips {
					if isBlockedIP(ipAddr.IP) {
						return nil, fmt.Errorf("blocked request to private/loopback IP: %s (%s); set OASTOOLS_ALLOW_PRIVATE_IPS=true to allow", host, ipAddr.IP)
					}
				}
				if len(ips) == 0 {
					return nil, fmt.Errorf("no IP addresses found for host: %s", host)
				}
				// Dial the first resolved address.
				return dialer.DialContext(ctx, network, net.JoinHostPort(ips[0].IP.String(), port))
			},
		},
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 10 {
				return fmt.Errorf("stopped after 10 redirects")
			}
			// Re-resolve and check the redirect target.
			host := req.URL.Hostname()
			ips, err := net.DefaultResolver.LookupIPAddr(req.Context(), host)
			if err != nil {
				return err
			}
			for _, ipAddr := range ips {
				if isBlockedIP(ipAddr.IP) {
					return fmt.Errorf("redirect to private/loopback IP blocked: %s (%s); set OASTOOLS_ALLOW_PRIVATE_IPS=true to allow", host, ipAddr.IP)
				}
			}
			return nil
		},
	}
}
