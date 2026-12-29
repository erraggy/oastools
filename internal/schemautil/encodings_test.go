package schemautil

import (
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/erraggy/oastools/parser"
)

func withHeader() *parser.Encoding {
	return &parser.Encoding{Headers: map[string]*parser.Header{"X-H": {}}}
}

// textPath writes places as dotted text.
type textPath struct{}

func (textPath) Field(p, name string) string { return p + "." + name }

func (textPath) Key(p, field, key string) string { return p + "." + field + "." + key }

func (textPath) Index(p, field string, i int) string {
	return p + "." + field + "[" + strconv.Itoa(i) + "]"
}

func headerPaths(mt *parser.MediaType) []string {
	var paths []string
	for path := range EncodingHeadersAt(mt, "m", textPath{}) {
		paths = append(paths, path)
	}
	return paths
}

func TestEncodingHeadersAt(t *testing.T) {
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

func TestEncodingHeadersAtEndsOnALoop(t *testing.T) {
	loop := withHeader()
	loop.ItemEncoding = loop
	assert.Equal(t, []string{"m.itemEncoding.headers"}, headerPaths(&parser.MediaType{ItemEncoding: loop}))
}

func TestEncodingHeadersAtStopsWhenAsked(t *testing.T) {
	// Whichever of the three places the first headers are found in, breaking
	// there reads no further.
	for name, mt := range map[string]*parser.MediaType{
		"by name":     {Encoding: map[string]*parser.Encoding{"a": withHeader()}, ItemEncoding: withHeader()},
		"per item":    {ItemEncoding: withHeader(), PrefixEncoding: []*parser.Encoding{withHeader()}},
		"by position": {PrefixEncoding: []*parser.Encoding{withHeader(), withHeader()}},
	} {
		t.Run(name, func(t *testing.T) {
			count := 0
			for range EncodingHeadersAt(mt, "m", textPath{}) {
				count++
				break
			}
			assert.Equal(t, 1, count)
		})
	}
}

func TestEncodingWithoutHeadersAllocatesNothing(t *testing.T) {
	mt := &parser.MediaType{Encoding: map[string]*parser.Encoding{"a": {}, "b": {}}}
	assert.Zero(t, testing.AllocsPerRun(100, func() {
		for range EncodingHeadersAt(mt, "m", textPath{}) {
			require.Fail(t, "no headers to yield")
		}
	}))
}

// headerMapsTestMediaType holds headers at every kind of place, each map with a
// header named after where it is.
func headerMapsTestMediaType() *parser.MediaType {
	named := func(name string) *parser.Encoding {
		return &parser.Encoding{Headers: map[string]*parser.Header{name: {}}}
	}
	nested := named("a")
	nested.ItemEncoding = named("a.item")
	nested.Encoding = map[string]*parser.Encoding{"z": named("a.z"), "y": named("a.y")}
	return &parser.MediaType{
		Encoding:       map[string]*parser.Encoding{"b": named("b"), "a": nested, "none": {}, "empty": nil},
		ItemEncoding:   named("item"),
		PrefixEncoding: []*parser.Encoding{nil, named("prefix1")},
	}
}

func TestEncodingHeaderMapsYieldsTheMapsOfEncodingHeadersAtInItsOrder(t *testing.T) {
	names := func(headers map[string]*parser.Header) string {
		require.Len(t, headers, 1)
		for name := range headers {
			return name
		}
		return ""
	}
	for name, mt := range map[string]*parser.MediaType{
		"none":       nil,
		"empty":      {},
		"every kind": headerMapsTestMediaType(),
	} {
		t.Run(name, func(t *testing.T) {
			var want, got []string
			for _, headers := range EncodingHeadersAt(mt, "m", textPath{}) {
				want = append(want, names(headers))
			}
			for headers := range EncodingHeaderMaps(mt) {
				got = append(got, names(headers))
			}
			assert.Equal(t, want, got)
		})
	}
	var got []string
	for headers := range EncodingHeaderMaps(headerMapsTestMediaType()) {
		got = append(got, names(headers))
	}
	assert.Equal(t, []string{"a", "a.y", "a.z", "a.item", "b", "item", "prefix1"}, got)
}

func TestEncodingHeaderMapsEndsOnALoop(t *testing.T) {
	loop := withHeader()
	loop.ItemEncoding = loop
	count := 0
	for range EncodingHeaderMaps(&parser.MediaType{ItemEncoding: loop}) {
		count++
	}
	assert.Equal(t, 1, count)
}

func TestEncodingHeaderMapsStopsWhenAsked(t *testing.T) {
	count := 0
	for range EncodingHeaderMaps(headerMapsTestMediaType()) {
		count++
		if count == 2 {
			break
		}
	}
	assert.Equal(t, 2, count)
}

// A long name above nested encodings is written for none of them.
func TestEncodingHeaderMapsAllocatesNothingPerEncoding(t *testing.T) {
	inner := make(map[string]*parser.Encoding, 50)
	for i := range 50 {
		inner[strconv.Itoa(i)] = withHeader()
	}
	mt := &parser.MediaType{Encoding: map[string]*parser.Encoding{strings.Repeat("a", 1<<10): {Encoding: inner}}}
	count := 0
	allocs := testing.AllocsPerRun(100, func() {
		for range EncodingHeaderMaps(mt) {
			count++
		}
	})
	assert.Positive(t, count)
	// The sorted names of each map of encodings and the set of those that hold
	// others, and no path.
	assert.LessOrEqual(t, allocs, 8.0)
}
