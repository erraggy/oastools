package schemautil

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/erraggy/oastools/parser"
)

func withHeader() *parser.Encoding {
	return &parser.Encoding{Headers: map[string]*parser.Header{"X-H": {}}}
}

func headerPaths(mt *parser.MediaType) []string {
	var paths []string
	for path := range EncodingHeaders(mt, "m", DottedMember) {
		paths = append(paths, path)
	}
	return paths
}

func TestEncodingHeaders(t *testing.T) {
	assert.Empty(t, headerPaths(nil))
	assert.Empty(t, headerPaths(&parser.MediaType{}))

	nested := withHeader()
	nested.ItemEncoding = withHeader()
	mt := &parser.MediaType{
		Encoding: map[string]*parser.Encoding{
			"b":     withHeader(),
			"a":     nested,
			"none":  {},
			"empty": nil,
		},
		ItemEncoding:   withHeader(),
		PrefixEncoding: []*parser.Encoding{nil, withHeader()},
	}
	assert.Equal(t, []string{
		"m.encoding.a.headers",
		"m.encoding.a.itemEncoding.headers",
		"m.encoding.b.headers",
		"m.itemEncoding.headers",
		"m.prefixEncoding[1].headers",
	}, headerPaths(mt))
}

func TestEncodingHeadersEndsOnALoop(t *testing.T) {
	loop := withHeader()
	loop.ItemEncoding = loop
	assert.Equal(t, []string{"m.itemEncoding.headers"}, headerPaths(&parser.MediaType{ItemEncoding: loop}))
}

func TestEncodingHeadersStopsWhenAsked(t *testing.T) {
	mt := &parser.MediaType{ItemEncoding: withHeader(), PrefixEncoding: []*parser.Encoding{withHeader()}}
	count := 0
	for range EncodingHeaders(mt, "m", DottedMember) {
		count++
		break
	}
	assert.Equal(t, 1, count)
}

func TestEncodingWithoutHeadersAllocatesNothing(t *testing.T) {
	mt := &parser.MediaType{Encoding: map[string]*parser.Encoding{"a": {}, "b": {}}}
	assert.Zero(t, testing.AllocsPerRun(100, func() {
		for range EncodingHeaders(mt, "m", DottedMember) {
			require.Fail(t, "no headers to yield")
		}
	}))
}
