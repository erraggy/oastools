package mcpserver

import (
	"net"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestIsBlockedIP(t *testing.T) {
	tests := []struct {
		ip      string
		blocked bool
	}{
		{"127.0.0.1", true},      // loopback
		{"10.0.0.1", true},       // private (Class A)
		{"172.16.0.1", true},     // private (Class B)
		{"192.168.1.1", true},    // private (Class C)
		{"169.254.1.1", true},    // link-local
		{"::1", true},            // IPv6 loopback
		{"0.0.0.0", true},        // unspecified IPv4
		{"::", true},             // unspecified IPv6
		{"fe80::1", true},        // IPv6 link-local
		{"fd00::1", true},        // IPv6 ULA (private)
		{"8.8.8.8", false},       // public (Google DNS)
		{"1.1.1.1", false},       // public (Cloudflare DNS)
		{"93.184.216.34", false}, // public (example.com)
	}
	for _, tt := range tests {
		t.Run(tt.ip, func(t *testing.T) {
			ip := net.ParseIP(tt.ip)
			require.NotNil(t, ip, "failed to parse IP: %s", tt.ip)
			assert.Equal(t, tt.blocked, isBlockedIP(ip))
		})
	}
}

func TestNewSafeHTTPClient(t *testing.T) {
	client := newSafeHTTPClient()
	require.NotNil(t, client)
	assert.NotZero(t, client.Timeout)
	assert.NotNil(t, client.CheckRedirect)
	assert.NotNil(t, client.Transport)
}

func TestIsBlockedIP_ReservedRanges(t *testing.T) {
	for _, s := range []string{
		"0.1.2.3",              // 0.0.0.0/8
		"100.64.0.1",           // CGNAT lower bound
		"100.100.100.200",      // Alibaba metadata
		"100.127.255.254",      // CGNAT upper bound
		"198.18.0.1",           // benchmarking
		"198.19.255.254",       // benchmarking upper bound
		"64:ff9b::a9fe:a9fe",   // NAT64 embedding 169.254.169.254
		"fec0::1",              // site-local
		"224.0.0.1",            // multicast
		"239.255.255.250",      // multicast upper range
		"ff02::1",              // IPv6 multicast
		"240.0.0.1",            // reserved
		"255.255.255.255",      // broadcast
		"64:ff9b:1::a9fe:a9fe", // local-use NAT64
		"2002:a9fe:a9fe::1",    // 6to4
		"2001:0:4136:e378::1",  // Teredo
		"::7f00:1",             // IPv4-compatible
		"::ffff:0:7f00:1",      // IPv4-translated
		"192.0.0.192",          // IETF assignments (Oracle metadata)
		"100::1",               // discard prefix
	} {
		t.Run(s, func(t *testing.T) {
			ip := net.ParseIP(s)
			require.NotNil(t, ip)
			assert.True(t, isBlockedIP(ip))
		})
	}
	for _, s := range []string{"100.63.255.255", "100.128.0.0", "198.17.255.255", "198.20.0.0", "223.255.255.255", "2001:4860:4860::8888", "2003::1", "64:ff9b:2::1"} {
		t.Run("outside "+s, func(t *testing.T) {
			assert.False(t, isBlockedIP(net.ParseIP(s)))
		})
	}
}

// The client is built per request and discarded, so connections must not be
// kept alive: nothing could reuse them and each would stay open.
func TestNewSafeHTTPClient_DoesNotKeepConnectionsAlive(t *testing.T) {
	transport, ok := newSafeHTTPClient().Transport.(*http.Transport)
	require.True(t, ok)
	assert.True(t, transport.DisableKeepAlives)
}
