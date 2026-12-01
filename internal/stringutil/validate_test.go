package stringutil

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestIsValidEmail(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  bool
	}{
		{name: "valid simple email", input: "user@example.com", want: true},
		{name: "valid with dots", input: "first.last@example.com", want: true},
		{name: "valid with plus", input: "user+tag@example.com", want: true},
		{name: "valid with subdomain", input: "user@sub.example.com", want: true},
		{name: "valid with percent", input: "user%name@example.com", want: true},
		{name: "valid with hyphen in domain", input: "user@my-domain.com", want: true},
		{name: "missing at sign", input: "userexample.com", want: false},
		{name: "missing domain", input: "user@", want: false},
		{name: "missing local part", input: "@example.com", want: false},
		{name: "a single-label domain is valid", input: "user@example", want: true},
		{name: "a one character final label is valid", input: "user@example.c", want: true},
		{name: "empty string", input: "", want: false},
		{name: "spaces", input: "user @example.com", want: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, IsValidEmail(tt.input))
		})
	}
}

// TestIsValidEmailMailboxRule checks IsValidEmail against the "Mailbox" rule of
// RFC 5321 section 4.1.2, which is what JSON Schema 2020-12 names for the `email`
// format. The cases are those of the JSON Schema Test Suite's format-email.json,
// the shared conformance baseline for validators, so the grammar is tested against
// the community's reading of the RFC and not only against this implementation's.
func TestIsValidEmailMailboxRule(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  bool
	}{
		{name: "a valid e-mail address", input: "joe.bloggs@example.com", want: true},
		{name: "an invalid e-mail address", input: "2962", want: false},
		{name: "tilde in local part is valid", input: "te~st@example.com", want: true},
		{name: "tilde before local part is valid", input: "~test@example.com", want: true},
		{name: "tilde after local part is valid", input: "test~@example.com", want: true},
		{name: "a quoted string with a space in the local part is valid", input: "\"joe bloggs\"@example.com", want: true},
		{name: "a quoted string with a double dot in the local part is valid", input: "\"joe..bloggs\"@example.com", want: true},
		{name: "a quoted string with a @ in the local part is valid", input: "\"joe@bloggs\"@example.com", want: true},
		{name: "an IPv4-address-literal after the @ is valid", input: "joe.bloggs@[127.0.0.1]", want: true},
		{name: "an IPv6-address-literal after the @ is valid", input: "joe.bloggs@[IPv6:::1]", want: true},
		{name: "dot before local part is not valid", input: ".test@example.com", want: false},
		{name: "dot after local part is not valid", input: "test.@example.com", want: false},
		{name: "two separated dots inside local part are valid", input: "te.s.t@example.com", want: true},
		{name: "two subsequent dots inside local part are not valid", input: "te..st@example.com", want: false},
		{name: "two email addresses is not valid", input: "user1@oceania.org, user2@oceania.org", want: false},
		{name: "full \"From\" header is invalid", input: "\"Winston Smith\" <winston.smith@recdep.minitrue> (Records Department)", want: false},
		{name: "local part is required", input: "@example.com", want: false},
		{name: "domain is required", input: "joe.bloggs@", want: false},
		{name: "unquoted space in local part is invalid", input: "joe bloggs@example.com", want: false},
		{name: "a domain that looks like an IPv4 address without brackets is valid", input: "test@255.255.255.255", want: true},
		{name: "an empty quoted string in the local part is valid", input: "\"\"@iana.org", want: true},
		{name: "a quoted string containing only a space in the local part is valid", input: "\" \"@iana.org", want: true},
		{name: "consecutive hyphens inside a domain label are valid", input: "test@c--n.com", want: true},
		{name: "a domain label starting with a digit is valid", input: "test@123.com", want: true},
		{name: "a non-ASCII character in the local part is not valid", input: "aé@iana.org", want: false},
		{name: "a non-ASCII character in the domain is not valid", input: "a@é.org", want: false},
		{name: "a fullwidth commercial at is not a valid separator", input: "a＠iana.org", want: false},
		{name: "a non-ASCII character in a quoted pair is not valid", input: "\"test\\©\"@iana.org", want: false},
		{name: "a trailing line feed is not valid", input: "test@iana.org\n", want: false},
		{name: "a trailing carriage return is not valid", input: "test@iana.org\r", want: false},
		{name: "a tab in the local part is not valid", input: "a\tb@iana.org", want: false},
		{name: "a delete character in the local part is not valid", input: "\x7f@iana.org", want: false},
		{name: "a quoted string with no special characters in the local part is valid", input: "\"test\"@iana.org", want: true},
		{name: "a quoted pair in the local part is valid", input: "\"\\a\"@iana.org", want: true},
		{name: "an escaped double quote in the local part is valid", input: "\"\\\"\"@iana.org", want: true},
		{name: "an escaped backslash in the local part is valid", input: "\"\\\\\"@iana.org", want: true},
		{name: "an unescaped double quote in an unquoted local part is not valid", input: "test\"@iana.org", want: false},
		{name: "text after the closing double quote in the local part is not valid", input: "\"test\"test@iana.org", want: false},
		{name: "an unclosed double quote in the local part is not valid", input: "\"test@iana.org", want: false},
		{name: "two unquoted @ signs are not valid", input: "a@b@c.org", want: false},
		{name: "a backslash-escaped @ in an unquoted local part is not valid", input: "test\\@test@iana.org", want: false},
		{name: "an address literal in the local part position is not valid", input: "[1.2.3.4]@iana.org", want: false},
		{name: "an empty string is not valid", input: "", want: false},
		{name: "a domain starting with a dot is not valid", input: "test@.iana.org", want: false},
		{name: "a domain ending with a dot is not valid", input: "test@iana.org.", want: false},
		{name: "two subsequent dots inside the domain are not valid", input: "test@iana..com", want: false},
		{name: "a single-label domain is valid", input: "test@io", want: true},
		{name: "an unclosed address literal is not valid", input: "test@[1.2.3.4", want: false},
		{name: "a domain label before the opening bracket is not valid", input: "test@a[255.255.255.255]", want: false},
		{name: "a lowercase IPv6 tag in an address literal is valid", input: "a@[ipv6:::1]", want: true},
		{name: "a comma in an unquoted local part is not valid", input: "a,b@iana.org", want: false},
		{name: "a semicolon in an unquoted local part is not valid", input: "a;b@iana.org", want: false},
		{name: "a colon in an unquoted local part is not valid", input: "a:b@iana.org", want: false},
		{name: "a parenthesis in an unquoted local part is not valid", input: "test(comment)@iana.org", want: false},
		{name: "a parenthesis in the domain is not valid", input: "a@b(c).org", want: false},
		{name: "bracketed content that is not an address is not valid", input: "test@[RFC-5322-domain-literal]", want: false},
		{name: "empty brackets after the @ are not valid", input: "a@[]", want: false},
		{name: "an IPv4-address-literal with three octets is not valid", input: "a@[1.2.3]", want: false},
		{name: "an IPv4-address-literal with five octets is not valid", input: "a@[1.2.3.4.5]", want: false},
		{name: "an invalid IPv4-address-literal", input: "joe.bloggs@[127.0.0.300]", want: false},
		{name: "a domain label starting with a hyphen is not valid", input: "test@-iana.org", want: false},
		{name: "a domain label ending with a hyphen is not valid", input: "test@iana-.com", want: false},
		{name: "an invalid domain", input: "joe.bloggs@invalid=domain.com", want: false},
		{name: "a leading space is not valid", input: " a@iana.org", want: false},
		{name: "a trailing space is not valid", input: "a@iana.org ", want: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, IsValidEmail(tt.input), "%q", tt.input)
		})
	}
}

// TestIsValidEmailLimits covers the length limits of RFC 5321 section 4.5.3.1:
// 64 octets of local part, 63 per domain label and 254 for the whole address.
func TestIsValidEmailLimits(t *testing.T) {
	label := func(n int) string { return strings.Repeat("a", n) }

	tests := []struct {
		name  string
		input string
		want  bool
	}{
		{name: "a 64 character local part", input: label(64) + "@example.com", want: true},
		{name: "a 65 character local part", input: label(65) + "@example.com", want: false},
		{name: "a 63 character domain label", input: "a@" + label(63) + ".com", want: true},
		{name: "a 64 character domain label", input: "a@" + label(64) + ".com", want: false},
		{name: "an address of 254 characters", input: "a@" + label(63) + "." + label(63) + "." + label(63) + "." + label(60), want: true},
		{name: "an address of 255 characters", input: "a@" + label(63) + "." + label(63) + "." + label(63) + "." + label(61), want: false},
		{name: "a quoted local part counts its quotes", input: `"` + label(62) + `"@example.com`, want: true},
		{name: "a quoted local part of 65 with its quotes", input: `"` + label(63) + `"@example.com`, want: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, IsValidEmail(tt.input))
		})
	}
}

// TestIsValidEmailEdges covers boundaries the suite's cases do not reach.
func TestIsValidEmailEdges(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  bool
	}{
		{name: "an IPv6 literal with a zone", input: "a@[IPv6:fe80::1%eth0]", want: false},
		{name: "an IPv6 literal without its tag", input: "a@[::1]", want: false},
		{name: "an IPv4 address behind the IPv6 tag", input: "a@[IPv6:1.2.3.4]", want: false},
		{name: "an IPv6 address in an IPv4 literal", input: "a@[IPv6:::1", want: false},
		{name: "an IPv4 literal with a leading zero in an octet", input: "a@[127.0.0.01]", want: false},
		{name: "an IPv4-mapped IPv6 literal", input: "a@[IPv6:::ffff:1.2.3.4]", want: true},
		{name: "a quoted string holding the lowest control byte", input: "\"a\x1fb\"@iana.org", want: false},
		{name: "a quoted string holding the highest allowed byte", input: "\"a~b\"@iana.org", want: true},
		{name: "a quoted string holding DEL", input: "\"a\x7fb\"@iana.org", want: false},
		{name: "a quoted pair holding a control byte", input: "\"a\\\x01\"@iana.org", want: false},
		{name: "a quoted string with no at sign after it", input: "\"a\"xexample.com", want: false},
		{name: "a quoted string and nothing after it", input: "\"a\"", want: false},
		{name: "only an at sign", input: "@", want: false},
		{name: "a lone quote", input: "\"", want: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, IsValidEmail(tt.input), "%q", tt.input)
		})
	}
}

// FuzzIsValidEmail holds the properties the hand-written parser has to keep
// whatever it is given: it never panics, and an address it accepts is printable
// ASCII, has an at sign, and is within the length limit.
func FuzzIsValidEmail(f *testing.F) {
	for _, seed := range []string{
		"user@example.com", `"a b"@example.com`, "a@[IPv6:::1]", "a@[1.2.3.4]",
		`"\\"@x`, `"`, `"\`, "@", "a@", "a@[", "a@[IPv6:", "a@b@c",
	} {
		f.Add(seed)
	}

	f.Fuzz(func(t *testing.T, s string) {
		if !IsValidEmail(s) {
			return
		}
		if len(s) > 254 || !strings.Contains(s, "@") {
			t.Fatalf("accepted %q", s)
		}
		for i := 0; i < len(s); i++ {
			if s[i] < 0x20 || s[i] > 0x7e {
				t.Fatalf("accepted %q, which holds byte %#x", s, s[i])
			}
		}
	})
}

func TestIsValidURL(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  bool
	}{
		{name: "https", input: "https://example.com/support", want: true},
		{name: "http", input: "http://example.com", want: true},
		{name: "host with port", input: "https://example.com:8443/path", want: true},
		{name: "root relative", input: "/support", want: true},
		{name: "dot relative", input: "./terms.html", want: true},
		{name: "parent relative", input: "../LICENSE", want: true},
		{name: "bare path", input: "terms.html", want: true},
		{name: "path with a dot in the first segment", input: "example.com/support", want: true},
		{name: "network path", input: "//example.com/x", want: true},
		{name: "query only", input: "?page=1", want: true},
		{name: "fragment only", input: "#terms", want: true},
		{name: "percent encoded", input: "/a%20b", want: true},
		{name: "mailto", input: "mailto:a@example.com", want: true},
		{name: "ftp", input: "ftp://example.com/x", want: true},
		{name: "urn", input: "urn:isbn:0451450523", want: true},
		{name: "empty string", input: "", want: false},
		{name: "space", input: "a b", want: false},
		{name: "space in path", input: "/a b", want: false},
		{name: "non ASCII", input: "https://example.com/caf\u00e9", want: false},
		{name: "bad percent escape", input: "/a%zz", want: false},
		{name: "truncated percent escape", input: "/a%2", want: false},
		{name: "angle bracket", input: "/a<b", want: false},
		{name: "second fragment delimiter", input: "/a#b#c", want: false},
		{name: "escaped hash in a fragment", input: "/a#b%23c", want: true},
		{name: "malformed host", input: "http://[::1", want: false},
		{name: "first segment with a colon", input: "1:2", want: false},
		{name: "https without host", input: "https://", want: false},
		{name: "http without host", input: "http:///path", want: false},
		{name: "port without host", input: "https://:443/path", want: false},
		{name: "bracket in a path", input: "https://example.com/a[b]", want: false},
		{name: "http host with an encoded character", input: "https://%65xample.com/x", want: true},
		{name: "two at signs in the authority", input: "https://u@@example.com/x", want: false},
		{name: "IPvFuture host", input: "https://[v1.a]/x", want: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, IsValidURL(tt.input))
		})
	}
}

// IsValidURIReference is IsValidURL without the host rule for http and https, so
// the two agree everywhere except a reference that names one of those schemes and
// no host.
func TestIsValidURIReference(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  bool
	}{
		{name: "https", input: "https://example.com/support", want: true},
		{name: "relative", input: "./terms.html", want: true},
		{name: "rootless path under http", input: "http:relative", want: true},
		{name: "https without host", input: "https://", want: true},
		{name: "http without host", input: "http:///path", want: true},
		{name: "urn", input: "urn:isbn:0451450523", want: true},
		{name: "empty string", input: "", want: false},
		{name: "space", input: "a b", want: false},
		{name: "bad percent escape", input: "/a%zz", want: false},
		{name: "second fragment delimiter", input: "/a#b#c", want: false},
		{name: "malformed host", input: "http://[::1", want: false},
		{name: "first segment with a colon", input: "1:2", want: false},

		// RFC 3986 allows a bracket only around an IP-literal host.
		{name: "bracket in a path", input: "/a[b]", want: false},
		{name: "bracket in a query", input: "/a?x[]=1", want: false},
		{name: "bracket in a fragment", input: "/a#f[", want: false},
		{name: "encoded brackets", input: "/a%5Bb%5D?x%5B%5D=1", want: true},
		{name: "bracket in the scheme position", input: "a[b:c", want: false},
		{name: "bracket in userinfo", input: "https://u[@host/", want: false},
		{name: "IPv6 host", input: "https://[::1]/x", want: true},
		{name: "IPv6 host with a port", input: "https://[::1]:8443/x", want: true},
		{name: "IPv6 host in a network path", input: "//[::1]/x", want: true},
		{name: "text after the closing bracket", input: "https://[::1]x/", want: false},
		{name: "a second bracketed host", input: "https://[::1][::2]/x", want: false},
		{name: "unclosed IP literal", input: "https://[v1.a/x", want: false},
		{name: "IPvFuture host", input: "https://[v1.a]/openapi", want: true},
		{name: "IPvFuture host with a port and userinfo", input: "https://u:p@[v1.a:b]:8443/x", want: true},
		{name: "IPvFuture with an uppercase tag", input: "https://[V1F.a]/x", want: true},
		{name: "IPvFuture with no characters after the dot", input: "https://[v1.]/x", want: false},
		{name: "IPvFuture with no hex digits", input: "https://[v.a]/x", want: false},
		{name: "IPvFuture with a non hex tag", input: "https://[vz.a]/x", want: false},
		{name: "IPvFuture with no dot", input: "https://[v1a]/x", want: false},
		{name: "percent encoded character in a host", input: "https://%65xample.com/schema", want: true},
		{name: "encoded at sign in userinfo", input: "https://u%40name@[v1.a]/schema", want: true},
		{name: "two at signs in the authority", input: "https://u@@[v1.a]/schema", want: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, IsValidURIReference(tt.input))
		})
	}
}

func TestIsValidSPDXExpression(t *testing.T) {
	tests := []struct {
		input string
		want  bool
	}{
		{"MIT", true},
		{"Apache-2.0", true},
		{"GPL-2.0+", true},
		{"MIT OR Apache-2.0", true},
		{"MIT AND BSD-3-Clause", true},
		{"GPL-2.0-only WITH Classpath-exception-2.0", true},
		{"MIT OR (Apache-2.0 AND BSD-3-Clause)", true},
		{"(MIT)", true},
		{"mit OR apache-2.0", true},
		{"DocumentRef-spdx-tool:LicenseRef-Custom", true},
		{"mit or apache-2.0", false},
		{"MIT And Apache-2.0", false},
		{"MIT AND @@@", false},
		{"MIT/Apache-2.0", false},
		{"GPL-2.0+ WITH Classpath-exception-2.0", true},
		{"GPL-2.0-only WITH Classpath-exception-2.0+", false},
		{"LicenseRef-Custom", true},
		{"", false},
		{"not spdx", false},
		{"MIT OR", false},
		{"OR MIT", false},
		{"MIT AND OR Apache-2.0", false},
		{"MIT WITH", false},
		{"(MIT", false},
		{"MIT)", false},
		{"()", false},
	}

	for _, tt := range tests {
		t.Run(tt.input, func(t *testing.T) {
			assert.Equal(t, tt.want, IsValidSPDXExpression(tt.input))
		})
	}
}
