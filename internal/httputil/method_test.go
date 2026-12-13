package httputil

import (
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestIsToken(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want bool
	}{
		{name: "empty", in: "", want: false},
		{name: "uppercase method", in: "PURGE", want: true},
		{name: "lowercase method", in: "get", want: true},
		{name: "every tchar symbol", in: "!#$%&'*+-.^_`|~", want: true},
		{name: "digits", in: "M2", want: true},
		{name: "space", in: "BAD METHOD", want: false},
		{name: "separator", in: "A/B", want: false},
		{name: "non-ASCII", in: "PÜRGE", want: false},
		{name: "control character", in: "A\tB", want: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, IsToken(tt.in))
		})
	}
}

// IsToken and IsTokenChar agree with the RFC 9110 token pattern for every byte.
func TestIsTokenAgreesWithPattern(t *testing.T) {
	pattern := regexp.MustCompile(`^[0-9A-Za-z!#$%&'*+.^_` + "`" + `|~-]+$`)
	assert.Equal(t, pattern.MatchString(""), IsToken(""), "empty string")
	for c := range 256 {
		s := string([]byte{byte(c)})
		want := pattern.MatchString(s)
		assert.Equal(t, want, IsToken(s), "byte %#x", c)
		assert.Equal(t, want, IsTokenChar(byte(c)), "byte %#x", c)
	}
}

func TestFixedFieldMethod(t *testing.T) {
	tests := []struct {
		in     string
		want   string
		wantOK bool
	}{
		{in: "get", want: MethodGet, wantOK: true},
		{in: "GET", want: MethodGet, wantOK: true},
		{in: "Get", want: MethodGet, wantOK: true},
		{in: "put", want: MethodPut, wantOK: true},
		{in: "POST", want: MethodPost, wantOK: true},
		{in: "Delete", want: MethodDelete, wantOK: true},
		{in: "options", want: MethodOptions, wantOK: true},
		{in: "HEAD", want: MethodHead, wantOK: true},
		{in: "patch", want: MethodPatch, wantOK: true},
		{in: "TRACE", want: MethodTrace, wantOK: true},
		{in: "Query", want: MethodQuery, wantOK: true},
		{in: "CONNECT", wantOK: false},
		{in: "PURGE", wantOK: false},
		{in: "", wantOK: false},
		{in: "gets", wantOK: false},
	}
	for _, tt := range tests {
		t.Run(tt.in, func(t *testing.T) {
			got, ok := FixedFieldMethod(tt.in)
			assert.Equal(t, tt.wantOK, ok)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestRequestMethod(t *testing.T) {
	tests := []struct {
		key  string
		want string
	}{
		{key: "get", want: "GET"},
		{key: "query", want: "QUERY"},
		{key: "trace", want: "TRACE"},
		{key: "PURGE", want: "PURGE"},
		{key: "Purge", want: "Purge"},
		{key: "purge", want: "purge"},
		{key: "Get", want: "Get"},
		{key: "connect", want: "connect"},
		{key: "", want: ""},
	}
	for _, tt := range tests {
		t.Run(tt.key, func(t *testing.T) {
			assert.Equal(t, tt.want, RequestMethod(tt.key))
		})
	}
}

func TestRequestMethodCoversEveryFixedField(t *testing.T) {
	require.Len(t, fixedFieldRequestMethods, len(fixedFieldMethods))
	for _, m := range fixedFieldMethods {
		assert.Equal(t, strings.ToUpper(m), RequestMethod(m))
		assert.Equal(t, strings.ToUpper(m), RequestMethod(strings.ToUpper(m)))
	}
}

func TestFixedFieldMethods(t *testing.T) {
	assert.Equal(t, [...]string{
		MethodGet, MethodPut, MethodPost, MethodDelete, MethodOptions,
		MethodHead, MethodPatch, MethodTrace, MethodQuery,
	}, FixedFieldMethods())
}
