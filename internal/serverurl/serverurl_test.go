package serverurl

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/erraggy/oastools/parser"
)

func TestExpand(t *testing.T) {
	tests := []struct {
		name        string
		server      *parser.Server
		want        string
		wantMissing []string
	}{
		{
			name:   "no variables",
			server: &parser.Server{URL: "https://api.example.com/v1"},
			want:   "https://api.example.com/v1",
		},
		{
			name: "each variable takes its default",
			server: &parser.Server{
				URL: "{scheme}://{region}.example.com:{port}/{version}",
				Variables: map[string]parser.ServerVariable{
					"scheme":  {Default: "https"},
					"region":  {Default: "eu", Enum: []string{"eu", "us"}},
					"port":    {Default: "8443"},
					"version": {Default: "v2"},
				},
			},
			want: "https://eu.example.com:8443/v2",
		},
		{
			name: "a variable used twice",
			server: &parser.Server{
				URL:       "https://{v}.example.com/{v}",
				Variables: map[string]parser.ServerVariable{"v": {Default: "a"}},
			},
			want: "https://a.example.com/a",
		},
		{
			name: "an empty default is a default",
			server: &parser.Server{
				URL:       "https://example.com/{suffix}",
				Variables: map[string]parser.ServerVariable{"suffix": {}},
			},
			want: "https://example.com/",
		},
		{
			name:        "a name with no variable stays as written",
			server:      &parser.Server{URL: "https://{region}.example.com/{version}/{region}"},
			want:        "https://{region}.example.com/{version}/{region}",
			wantMissing: []string{"region", "version"},
		},
		{
			name: "a variable the document gave no default stays as written",
			server: &parser.Server{
				URL: "https://{region}.example.com/{version}",
				Variables: map[string]parser.ServerVariable{
					"region":  {DefaultAbsent: true},
					"version": {Default: "v1"},
				},
			},
			want:        "https://{region}.example.com/v1",
			wantMissing: []string{"region"},
		},
		{
			name:   "an unclosed brace is text",
			server: &parser.Server{URL: "https://example.com/{version"},
			want:   "https://example.com/{version",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, missing := Expand(tt.server)
			assert.Equal(t, tt.want, got)
			assert.Equal(t, tt.wantMissing, missing)
		})
	}
}

func TestExpandWithoutVariablesAllocatesNothing(t *testing.T) {
	server := &parser.Server{URL: "https://api.example.com/v1"}
	allocs := testing.AllocsPerRun(100, func() {
		_, _ = Expand(server)
	})
	assert.Zero(t, allocs)
}

func TestSplit(t *testing.T) {
	tests := []struct {
		url  string
		want Prefix
	}{
		{"https://api.example.com/v1", Prefix{Scheme: "https", Host: "api.example.com", Path: "/v1"}},
		{"https://api.example.com", Prefix{Scheme: "https", Host: "api.example.com"}},
		{"https://api.example.com:8443/v1/", Prefix{Scheme: "https", Host: "api.example.com:8443", Path: "/v1/"}},
		{"HTTPS://API.example.com/v1", Prefix{Scheme: "HTTPS", Host: "API.example.com", Path: "/v1"}},
		{"//api.example.com/v1", Prefix{Host: "api.example.com", Path: "/v1"}},
		{"/v1", Prefix{Path: "/v1"}},
		{"/", Prefix{Path: "/"}},
		{"v1", Prefix{Path: "v1"}},
		{"", Prefix{}},
		// The path is kept as written, so a basePath built from it is still a URL path.
		{"https://example.com/a%20b", Prefix{Scheme: "https", Host: "example.com", Path: "/a%20b"}},
		{"https://[::1]:8080/v1", Prefix{Scheme: "https", Host: "[::1]:8080", Path: "/v1"}},
		// Userinfo, a query and a fragment say nothing about where the API is served.
		{"https://user@example.com/v1", Prefix{Scheme: "https", Host: "example.com", Path: "/v1", Other: true}},
		{"https://example.com/v1?a=b", Prefix{Scheme: "https", Host: "example.com", Path: "/v1", Other: true}},
		{"https://example.com/v1#c", Prefix{Scheme: "https", Host: "example.com", Path: "/v1", Other: true}},
		{"https://:8080/v1", Prefix{Scheme: "https", Host: ":8080", Path: "/v1"}},
		// A character outside ASCII is read as its percent-encoding, which names the same resource.
		{"https://api.example.com/café", Prefix{Scheme: "https", Host: "api.example.com", Path: "/caf%C3%A9"}},
		{"/日本", Prefix{Path: "/%E6%97%A5%E6%9C%AC"}},
		{"https://api.example.com/café/v1?x", Prefix{Scheme: "https", Host: "api.example.com", Path: "/caf%C3%A9/v1", Other: true}},
		{"/\x80", Prefix{Path: "/%80"}},
		// A host name is kept as written, since it is a name and not a path.
		{"https://bücher.example:8443/café", Prefix{Scheme: "https", Host: "bücher.example:8443", Path: "/caf%C3%A9"}},
		{"//bücher.example", Prefix{Host: "bücher.example"}},
		{"https://b%C3%BCcher.example/x", Prefix{Scheme: "https", Host: "b%C3%BCcher.example", Path: "/x"}},
		{"https://a%41%2Fb%7eü%C3%BC.example/x", Prefix{Scheme: "https", Host: "a%41%2Fb%7eüü.example", Path: "/x"}},
		{"https://%e6%97%A5ü/x", Prefix{Scheme: "https", Host: "日ü", Path: "/x"}},
		{"https://%ea%aa%aa%c2%85ü/x", Prefix{Scheme: "https", Host: "\uaaaa\u0085ü", Path: "/x"}},
		{"/.//v1/api", Prefix{Path: "/.//v1/api"}},
	}

	for _, tt := range tests {
		t.Run(tt.url, func(t *testing.T) {
			got, err := Split(tt.url)
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestSplitRefusesWhatIsNotAURL(t *testing.T) {
	for _, url := range []string{
		"https://{region}.example.com/v1",
		"://invalid-url",
		"https://example.com/a b",
	} {
		t.Run(url, func(t *testing.T) {
			_, err := Split(url)
			assert.Error(t, err)
		})
	}
}
