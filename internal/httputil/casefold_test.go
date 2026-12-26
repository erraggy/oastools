package httputil

import (
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestHeaderKey(t *testing.T) {
	// The key is net/http's canonical form, the one a request's header map uses.
	assert.Equal(t, "X-Trace", HeaderKey("X-Trace"))
	assert.Equal(t, "X-Trace", HeaderKey("x-trace"))
	assert.Equal(t, "X-Trace", HeaderKey("X-TRACE"))
	assert.Equal(t, "Content-Type", HeaderKey("content-type"))
	// A name that is not a token is returned as written, as net/http does, so
	// two spellings of it stay two names.
	assert.Equal(t, "x trace", HeaderKey("x trace"))
}

func TestEqualHeaderName(t *testing.T) {
	assert.True(t, EqualHeaderName("X-Trace", "x-trace"))
	assert.True(t, EqualHeaderName("Content-Type", "CONTENT-TYPE"))
	assert.False(t, EqualHeaderName("X-Trace", "X-Trace-Id"))
	assert.False(t, EqualHeaderName("", "X-Trace"))
	// Equality is the key's equality, so it agrees with a map keyed by HeaderKey.
	assert.False(t, EqualHeaderName("x trace", "X Trace"))
}

func TestIsIgnoredHeaderParam(t *testing.T) {
	for _, name := range []string{"Accept", "accept", "Content-Type", "CONTENT-TYPE", "authorization", "Authorization"} {
		assert.True(t, IsIgnoredHeaderParam(name), name)
	}
	for _, name := range []string{"Accept-Language", "Content-Length", "X-Authorization", ""} {
		assert.False(t, IsIgnoredHeaderParam(name), name)
	}
}

// A response or encoding header is ignored only when it is Content-Type.
func TestIsIgnoredHeaderField(t *testing.T) {
	assert.True(t, IsIgnoredHeaderField("Content-Type"))
	assert.True(t, IsIgnoredHeaderField("content-type"))
	for _, name := range []string{"Accept", "Authorization", "Content-Length", ""} {
		assert.False(t, IsIgnoredHeaderField(name), name)
	}
}

func TestEqualScheme(t *testing.T) {
	assert.True(t, EqualScheme("Basic", "basic"))
	assert.True(t, EqualScheme("BEARER", "bearer"))
	assert.False(t, EqualScheme("basic", "bearer"))
}

func TestMediaTypeKey(t *testing.T) {
	assert.Equal(t, "application/json", MediaTypeKey("Application/JSON"))
	assert.Equal(t, "application/json", MediaTypeKey("application/json"))
	// Parameter names are case-insensitive; values are kept as written.
	assert.Equal(t, MediaTypeKey("text/plain; charset=UTF-8"), MediaTypeKey("TEXT/PLAIN;CHARSET=UTF-8"))
	assert.NotEqual(t, MediaTypeKey("text/plain; charset=UTF-8"), MediaTypeKey("text/plain; charset=utf-16"))
	// Ranges and text that does not parse fall back to lower case.
	assert.Equal(t, "*/*", MediaTypeKey("*/*"))
	assert.Equal(t, "application/*", MediaTypeKey("APPLICATION/*"))
	assert.Equal(t, "not a media type", MediaTypeKey("Not A Media Type"))
}

func TestIsMultipart(t *testing.T) {
	for mediaType, want := range map[string]bool{
		"multipart/form-data":               true,
		" Multipart/MIXED; boundary=b":      true,
		"multipart/*":                       true,
		"multipart":                         false,
		"text/multipart/form-data":          false,
		"application/x-www-form-urlencoded": false,
		"*/*":                               false,
		"":                                  false,
	} {
		assert.Equal(t, want, IsMultipart(mediaType), "%q", mediaType)
	}
}

func TestSplitMediaTypes(t *testing.T) {
	for _, tt := range []struct {
		name, list string
		want       []string
	}{
		{"empty", ``, nil},
		{"one", `image/png`, []string{`image/png`}},
		{"plain list", `image/png,image/*,text/plain`, []string{`image/png`, `image/*`, `text/plain`}},
		{"spaces", "  image/png ,\ttext/plain; charset=utf-8  ", []string{`image/png`, `text/plain; charset=utf-8`}},
		{"empty entries", `,image/png,, ,text/plain,`, []string{`image/png`, `text/plain`}},
		{"quoted comma", `a/b; p="x,y", c/d`, []string{`a/b; p="x,y"`, `c/d`}},
		{"two quoted strings", `a/b; p="x,y"; q="z,", c/d`, []string{`a/b; p="x,y"; q="z,"`, `c/d`}},
		{"escaped quote", `a/b; p="x\",y", c/d`, []string{`a/b; p="x\",y"`, `c/d`}},
		{"escaped backslash", `a/b; p="x\\",c/d`, []string{`a/b; p="x\\"`, `c/d`}},
		{"backslash outside quotes", `a/b\,c/d`, []string{`a/b\`, `c/d`}},
		{"backslash before a quote outside quotes", `a/b\"x,y",c/d`, []string{`a/b\"x,y"`, `c/d`}},
		{"unterminated quote", `a/b, c/d; p="x,y`, []string{`a/b`, `c/d; p="x,y`}},
		{"trailing backslash in a quote", `a/b; p="x,\`, []string{`a/b; p="x,\`}},
	} {
		assert.Equal(t, tt.want, slices.Collect(SplitMediaTypes(tt.list)), tt.name)
	}
	for first := range SplitMediaTypes(`a/b,c/d`) {
		assert.Equal(t, `a/b`, first)
		break
	}
}

func TestMatchMediaType(t *testing.T) {
	for _, tc := range []struct {
		pattern, mediaType string
		want               bool
	}{
		{"application/json", "application/json", true},
		{"Application/JSON", "application/json", true},
		{"application/json", "APPLICATION/JSON", true},
		{"*/*", "text/plain", true},
		{"application/*", "application/json", true},
		{"APPLICATION/*", "application/json", true},
		{"application/*", "text/plain", false},
		{"application/json", "application/xml", false},
		// A prefix of a type is not the type.
		{"app/*", "application/json", false},
		// Parameters on the pattern do not decide the match.
		{"application/json; charset=utf-8", "application/json", true},
	} {
		assert.Equal(t, tc.want, MatchMediaType(tc.pattern, tc.mediaType), "%q vs %q", tc.pattern, tc.mediaType)
	}
}

// A key that names the media type outranks `type/*`, which outranks `*/*`, with
// or without parameters on the key: the specification says "only the most
// specific key is applicable".
func TestMediaTypeMatchRank(t *testing.T) {
	exact, _ := MediaTypeMatchRank("application/json", "application/json")
	typeRange, _ := MediaTypeMatchRank("application/*", "application/json")
	anyRange, _ := MediaTypeMatchRank("*/*", "application/json")
	assert.Greater(t, exact, typeRange)
	assert.Greater(t, typeRange, anyRange)
	assert.Positive(t, anyRange)

	for _, pattern := range []string{"Application/JSON", "application/json; charset=utf-8"} {
		got, ok := MediaTypeMatchRank(pattern, "application/json")
		assert.True(t, ok, pattern)
		assert.Equal(t, exact, got, pattern)
	}
	for _, pattern := range []string{"application/*; charset=utf-8", "APPLICATION/*"} {
		got, ok := MediaTypeMatchRank(pattern, "application/json")
		assert.True(t, ok, pattern)
		assert.Equal(t, typeRange, got, pattern)
	}
	got, ok := MediaTypeMatchRank("*/*; q=0.5", "application/json")
	assert.True(t, ok)
	assert.Equal(t, anyRange, got)

	_, ok = MediaTypeMatchRank("text/*", "application/json")
	assert.False(t, ok)
	_, ok = MediaTypeMatchRank("application/xml", "application/json")
	assert.False(t, ok)
}

// A range covers a media type that has a subtype. A bare token parses as a media
// type but is not one, so no range covers it.
func TestMediaTypeRangeNeedsASubtype(t *testing.T) {
	for _, mediaType := range []string{"application", "application/", "/json", ""} {
		_, ok := MediaTypeMatchRank("application/*", mediaType)
		assert.False(t, ok, "application/* vs %q", mediaType)
	}
	_, ok := MediaTypeMatchRank("application/*", "application/json")
	assert.True(t, ok)
}
