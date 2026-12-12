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
		// A host name is encoded the same way, and an escape the url wrote is left alone.
		{"https://bücher.example:8443/café", Prefix{Scheme: "https", Host: "b%C3%BCcher.example:8443", Path: "/caf%C3%A9"}},
		{"https://a%FF%c3%bc.example/é", Prefix{Scheme: "https", Host: "a%FF%c3%bc.example", Path: "/%C3%A9"}},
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

func TestCutPath(t *testing.T) {
	region := map[string]parser.ServerVariable{"region": {Default: "eu"}}
	tests := []struct {
		name     string
		server   *parser.Server
		wantBase string
		wantPath string
		wantOK   bool
	}{
		{name: "a path", server: &parser.Server{URL: "https://api.example.com/v1"}, wantBase: "https://api.example.com", wantPath: "/v1", wantOK: true},
		{name: "a trailing slash is kept", server: &parser.Server{URL: "https://api.example.com/v1/"}, wantBase: "https://api.example.com", wantPath: "/v1/", wantOK: true},
		{name: "no path", server: &parser.Server{URL: "https://api.example.com"}, wantBase: "https://api.example.com", wantOK: true},
		{name: "a port", server: &parser.Server{URL: "https://api.example.com:8443/a/b"}, wantBase: "https://api.example.com:8443", wantPath: "/a/b", wantOK: true},
		{name: "no scheme", server: &parser.Server{URL: "//api.example.com/v1"}, wantBase: "//api.example.com", wantPath: "/v1", wantOK: true},
		{name: "a path alone", server: &parser.Server{URL: "/v1"}, wantPath: "/v1", wantOK: true},
		{name: "the root", server: &parser.Server{URL: "/"}, wantPath: "/", wantOK: true},
		{name: "a colon in the path", server: &parser.Server{URL: "/v1:beta"}, wantPath: "/v1:beta", wantOK: true},
		{name: "outside ASCII, as written", server: &parser.Server{URL: "https://api.example.com/café"}, wantBase: "https://api.example.com", wantPath: "/café", wantOK: true},
		{
			name:     "a variable before the path stays",
			server:   &parser.Server{URL: "https://{region}.example.com/v1", Variables: region},
			wantBase: "https://{region}.example.com", wantPath: "/v1", wantOK: true,
		},
		{
			name: "a value the variable may take reaches into the path",
			server: &parser.Server{
				URL:       "https://{slot}/v1",
				Variables: map[string]parser.ServerVariable{"slot": {Default: "api.example.com", Enum: []string{"api.example.com", "api.example.com/v2"}}},
			},
		},
		{
			name: "a variable that may take another host",
			server: &parser.Server{
				URL: "https://{slot}/v1",
				Variables: map[string]parser.ServerVariable{
					"slot":   {Default: "api.example.com", Enum: []string{"api.example.com", "staging.example.com"}},
					"unused": {Default: "a", Enum: []string{"a/b"}},
				},
			},
			wantBase: "https://{slot}", wantPath: "/v1", wantOK: true,
		},
		{
			name: "a variable for the scheme",
			server: &parser.Server{
				URL:       "{scheme}://api.example.com/v1",
				Variables: map[string]parser.ServerVariable{"scheme": {Default: "https"}},
			},
			wantBase: "{scheme}://api.example.com", wantPath: "/v1", wantOK: true,
		},
		{
			name: "a name holding a slash is no path",
			server: &parser.Server{
				URL:       "https://{a/b}.example.com/v1",
				Variables: map[string]parser.ServerVariable{"a/b": {Default: "eu"}},
			},
			wantBase: "https://{a/b}.example.com", wantPath: "/v1", wantOK: true,
		},
		{
			name: "a variable in the path",
			server: &parser.Server{
				URL:       "https://api.example.com/{version}",
				Variables: map[string]parser.ServerVariable{"version": {Default: "v1"}},
			},
		},
		{
			name: "a default that reaches into the path",
			server: &parser.Server{
				URL:       "https://{host}/v1",
				Variables: map[string]parser.ServerVariable{"host": {Default: "api.example.com/base"}},
			},
		},
		{
			name: "a variable that is the whole url",
			server: &parser.Server{
				URL:       "{base}",
				Variables: map[string]parser.ServerVariable{"base": {Default: "https://api.example.com/v1"}},
			},
		},
		{name: "a variable with no default", server: &parser.Server{URL: "https://{region}.example.com/v1"}},
		{name: "relative to the document", server: &parser.Server{URL: "v1"}},
		{name: "relative to the document, with a dot", server: &parser.Server{URL: "./v1"}},
		{name: "empty", server: &parser.Server{}},
		{name: "a query", server: &parser.Server{URL: "https://api.example.com/v1?tenant=a"}},
		{name: "a query and no path", server: &parser.Server{URL: "https://api.example.com?tenant=a"}},
		{name: "a fragment", server: &parser.Server{URL: "https://api.example.com/v1#top"}},
		{name: "userinfo", server: &parser.Server{URL: "https://user@api.example.com/v1"}},
		{name: "not a url", server: &parser.Server{URL: "https://api.example.com:port/v1"}},
		{name: "an unclosed variable", server: &parser.Server{URL: "https://api.example.com/{v1"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			base, path, ok := CutPath(tt.server)
			assert.Equal(t, tt.wantOK, ok)
			assert.Equal(t, tt.wantBase, base)
			assert.Equal(t, tt.wantPath, path)
			if ok {
				assert.Equal(t, tt.server.URL, base+path, "the two parts are the url")
			}
		})
	}
}

func TestSameSchemes(t *testing.T) {
	tests := []struct {
		name string
		a, b []string
		want bool
	}{
		{name: "both absent", want: true},
		{name: "absent and written empty", b: []string{}, want: true},
		{name: "another order", a: []string{"http", "https"}, b: []string{"https", "http"}, want: true},
		{name: "another case", a: []string{"HTTPS"}, b: []string{"https"}, want: true},
		{name: "one repeated", a: []string{"https", "https"}, b: []string{"https"}, want: true},
		{name: "one more on the left", a: []string{"http", "https"}, b: []string{"https"}},
		{name: "one more on the right", a: []string{"https"}, b: []string{"https", "wss"}},
		{name: "none against one", b: []string{"https"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, SameSchemes(tt.a, tt.b))
		})
	}
}
