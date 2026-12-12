package uriref

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The examples RFC 3986 gives for itself: section 1.1.2 for URIs, and sections
// 5.4.1 and 5.4.2 for the relative references its resolution algorithm is shown
// against. Every one is a valid URI reference.
func TestParseAcceptsTheRFC3986Examples(t *testing.T) {
	for _, s := range []string{
		// Section 1.1.2.
		"ftp://ftp.is.co.za/rfc/rfc1808.txt",
		"http://www.ietf.org/rfc/rfc2396.txt",
		"ldap://[2001:db8::7]/c=GB?objectClass?one",
		"mailto:John.Doe@example.com",
		"news:comp.infosystems.www.servers.unix",
		"tel:+1-816-555-1212",
		"telnet://192.0.2.16:80/",
		"urn:oasis:names:specification:docbook:dtd:xml:4.1.2",
		// Section 5.4.1, normal examples.
		"g:h", "g", "./g", "g/", "/g", "//g", "?y", "g?y", "#s", "g#s", "g?y#s",
		";x", "g;x", "g;x?y#s", "", ".", "./", "..", "../", "../g", "../..", "../../g",
		// Section 5.4.2, abnormal examples.
		"../../../g", "/./g", "/../g", "g.", ".g", "g..", "..g", "./../g", "./g/.",
		"g/./h", "g/../h", "g;x=1/./y", "g?y/./x", "g?y/../x", "g#s/./x", "g#s/../x",
		"http:g",
	} {
		t.Run(s, func(t *testing.T) {
			_, err := Parse(s)
			assert.NoError(t, err)
		})
	}
}

func TestParseSplitsTheComponents(t *testing.T) {
	tests := []struct {
		input string
		want  Reference
	}{
		{
			"https://user:pw@example.com:8443/a/b?x=1&y=2#frag",
			Reference{Scheme: "https", HasAuthority: true, Userinfo: "user:pw", Host: "example.com", Port: "8443", Path: "/a/b", Query: "x=1&y=2", Fragment: "frag"},
		},
		{"//example.com/x", Reference{HasAuthority: true, Host: "example.com", Path: "/x"}},
		{"http:///path", Reference{Scheme: "http", HasAuthority: true, Path: "/path"}},
		{"https://example.com:/x", Reference{Scheme: "https", HasAuthority: true, Host: "example.com", Path: "/x"}},
		// An "@" ends the userinfo whatever precedes it, so this host is empty.
		{"https://example.com@/x", Reference{Scheme: "https", HasAuthority: true, Userinfo: "example.com", Path: "/x"}},
		{"ldap://[2001:db8::7]/c=GB?objectClass?one", Reference{Scheme: "ldap", HasAuthority: true, Host: "[2001:db8::7]", Path: "/c=GB", Query: "objectClass?one"}},
		{"https://[::1]:8443/x", Reference{Scheme: "https", HasAuthority: true, Host: "[::1]", Port: "8443", Path: "/x"}},
		{"mailto:a@example.com", Reference{Scheme: "mailto", Path: "a@example.com"}},
		{"http:relative", Reference{Scheme: "http", Path: "relative"}},
		{"./terms.html", Reference{Path: "./terms.html"}},
		{"?page=1", Reference{Query: "page=1"}},
		{"#terms", Reference{Fragment: "terms"}},
		{"/a#b%23c", Reference{Path: "/a", Fragment: "b%23c"}},
		{"", Reference{}},
	}

	for _, tt := range tests {
		t.Run(tt.input, func(t *testing.T) {
			got, err := Parse(tt.input)
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

// Each of these is a string the grammar refuses. The component says where, which
// is what a caller building a message relies on.
func TestParseRefusesWhatTheGrammarRefuses(t *testing.T) {
	tests := []struct {
		name      string
		input     string
		component string
	}{
		{"space", "a b", "path"},
		{"space in a path", "/a b", "path"},
		{"non ASCII", "https://example.com/café", "path"},
		{"bad percent escape", "/a%zz", "path"},
		{"truncated percent escape", "/a%2", "path"},
		{"angle bracket", "/a<b", "path"},
		{"second fragment delimiter", "/a#b#c", "fragment"},
		{"bad escape in a query", "/a?x=%zz", "query"},
		{"bracket in a path", "/a[b]", "path"},
		{"bracket in a query", "/a?x[]=1", "query"},
		{"bracket in a fragment", "/a#f[", "fragment"},
		{"first segment with a colon", "1:2", "path"},
		{"leading colon", ":x", "path"},
		{"scheme starting with a digit", "1a:b", "path"},
		{"space in the scheme position", "a b:c", "path"},
		{"bracket in the scheme position", "a[b:c", "path"},

		{"unclosed IP literal", "https://[::1/x", "host"},
		{"text after an IP literal", "https://[::1]x/", "host"},
		{"two IP literals", "https://[::1][::2]/x", "host"},
		{"IPv4 in brackets", "https://[1.2.3.4]/x", "host"},
		{"IPv6 zone identifier", "https://[fe80::1%25eth0]/x", "host"},
		{"not an address", "https://[hello]/x", "host"},
		{"bracket in a registered name", "https://exa[mple.com/x", "host"},
		{"bracket in userinfo", "https://u[@host/", "userinfo"},
		{"two at signs before an IP literal", "https://u@@[v1.a]/schema", "host"},
		{"two at signs before a registered name", "https://u@x@example.com/", "host"},
		{"at sign inside the host", "https://exam@ple@.com/", "host"},
		{"non digit port", "https://example.com:80x/", "port"},
		{"second colon in the port", "https://example.com:80:90/", "port"},
		{"port after an IP literal with a letter", "https://[::1]:80x/", "port"},

		{"IPvFuture with no characters after the dot", "https://[v1.]/x", "host"},
		{"IPvFuture with no hex digits", "https://[v.a]/x", "host"},
		{"IPvFuture with a non hex tag", "https://[vz.a]/x", "host"},
		{"IPvFuture with no dot", "https://[v1a]/x", "host"},
		{"IPvFuture with a character outside its set", "https://[v1.a b]/x", "host"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Parse(tt.input)
			require.Error(t, err)

			var syntax *SyntaxError
			require.True(t, errors.As(err, &syntax), "want a *SyntaxError, got %T", err)
			assert.Equal(t, tt.component, syntax.Component, "error: %v", err)
			assert.Contains(t, err.Error(), tt.component)
		})
	}
}

// What a percent-encoding may stand for. A reg-name may hold an encoded unreserved
// character (%65 is "e"), which is a different spelling of the same host, and
// userinfo may hold an encoded "@" without it being a separator.
func TestParseAcceptsPercentEncodingWhereTheGrammarAllowsIt(t *testing.T) {
	tests := []struct {
		input string
		want  Reference
	}{
		{"https://%65xample.com/schema", Reference{Scheme: "https", HasAuthority: true, Host: "%65xample.com", Path: "/schema"}},
		{"https://u%40name@[v1.a]/schema", Reference{Scheme: "https", HasAuthority: true, Userinfo: "u%40name", Host: "[v1.a]", Path: "/schema"}},
		{"/a%5Bb%5D?x%5B%5D=1", Reference{Path: "/a%5Bb%5D", Query: "x%5B%5D=1"}},
		{"/a%2fb", Reference{Path: "/a%2fb"}},
	}

	for _, tt := range tests {
		t.Run(tt.input, func(t *testing.T) {
			got, err := Parse(tt.input)
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

// IPvFuture is an IP-literal the grammar reserves for address forms that do not
// exist yet, so it is accepted without reading what it names.
func TestParseAcceptsIPvFuture(t *testing.T) {
	for _, s := range []string{
		"https://[v1.a]/openapi",
		"https://u:p@[v1.a:b]:8443/x",
		"https://[V1F.a]/x",
		"//[v9.~!$&'()*+,;=:]/x",
	} {
		t.Run(s, func(t *testing.T) {
			got, err := Parse(s)
			require.NoError(t, err)
			assert.True(t, got.HasAuthority)
		})
	}
}

func TestIPv6LiteralForms(t *testing.T) {
	for _, s := range []string{"::1", "2001:db8::7", "::ffff:192.0.2.128", "FE80::1", "1:2:3:4:5:6:7:8"} {
		assert.NoError(t, checkIPLiteral(s), s)
	}
	for _, s := range []string{"", "1.2.3.4", ":::", "1:2:3:4:5:6:7:8:9", "fe80::1%eth0", "g::1"} {
		assert.Error(t, checkIPLiteral(s), s)
	}
}

// A character the grammar refuses is named whole, not by its first byte.
func TestParseNamesTheCharacterItRefuses(t *testing.T) {
	_, err := Parse("https://b\u00fccher.example/v1")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "'\u00fc'")
}
