package parser_test

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v4"

	"github.com/erraggy/oastools/internal/blanktest"
	"github.com/erraggy/oastools/parser"
)

// blankDocuments returns, per version, a document holding a blank entry in
// every map of pointers.
func blankDocuments() map[string]any {
	return map[string]any{
		"OAS 3.2": blanktest.OAS3(),
		"OAS 2.0": blanktest.OAS2(),
	}
}

// TestDeepCopyKeepsBlankEntries checks that each document holds a blank entry
// in every map of pointers its types have, and that a copy keeps each key
// whose value is nil.
func TestDeepCopyKeepsBlankEntries(t *testing.T) {
	for name, doc := range blankDocuments() {
		t.Run(name, func(t *testing.T) {
			counts := blanktest.Count(doc)
			for _, field := range blanktest.Fields(doc) {
				assert.Positive(t, counts[field], "the document holds no blank entry in %s", field)
			}
			var copied any
			switch d := doc.(type) {
			case *parser.OAS3Document:
				copied = d.DeepCopy()
			case *parser.OAS2Document:
				copied = d.DeepCopy()
			}
			assert.Equal(t, doc, copied)
		})
	}
}

// TestBlankEntriesRoundTrip writes each document, parses what was written and
// checks the parse kept every blank entry, then checks that a copy of the
// parsed document writes the same bytes as the parsed document and that those
// bytes hold every blank entry, in JSON and in YAML.
func TestBlankEntriesRoundTrip(t *testing.T) {
	formats := map[string]func(any) ([]byte, error){
		"JSON": func(v any) ([]byte, error) { return json.MarshalIndent(v, "", "  ") },
		"YAML": yaml.Marshal,
	}
	for name, doc := range blankDocuments() {
		want := blanktest.AsParsed(blanktest.Count(doc))
		for format, marshal := range formats {
			t.Run(name+" "+format, func(t *testing.T) {
				written, err := marshal(doc)
				require.NoError(t, err)

				parsed, err := parser.ParseWithOptions(parser.WithBytes(written))
				require.NoError(t, err)
				require.Empty(t, parsed.Errors)
				require.Equal(t, want, blanktest.Count(parsed.Document), "the parse does not keep every blank entry the document holds")

				reparsed, err := marshal(parsed.Document)
				require.NoError(t, err)
				copied := parsed.Copy()
				rewritten, err := marshal(copied.Document)
				require.NoError(t, err)
				assert.Equal(t, string(reparsed), string(rewritten))

				again, err := parser.ParseWithOptions(parser.WithBytes(rewritten))
				require.NoError(t, err)
				assert.Equal(t, want, blanktest.Count(again.Document), "the copy does not write every blank entry back")
			})
		}
	}
}

// TestDeepCopyKeepsANilDependentRequiredEntry checks that a copy of a
// dependentRequired entry holding nil keeps the key and the nil, and that an
// empty list stays an empty list.
func TestDeepCopyKeepsANilDependentRequiredEntry(t *testing.T) {
	schema := &parser.Schema{DependentRequired: map[string][]string{"blank": nil, "empty": {}, "filled": {"a"}}}
	copied := schema.DeepCopy()
	require.Contains(t, copied.DependentRequired, "blank")
	assert.Nil(t, copied.DependentRequired["blank"])
	assert.NotNil(t, copied.DependentRequired["empty"])
	assert.Empty(t, copied.DependentRequired["empty"])
	assert.Equal(t, []string{"a"}, copied.DependentRequired["filled"])
}
