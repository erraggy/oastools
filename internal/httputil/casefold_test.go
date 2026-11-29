package httputil

import (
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
