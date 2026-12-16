package parser_test

import (
	"encoding/json"
	"reflect"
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

// countBlankEntries counts the nil values in every map of pointers reachable
// from v. A nil under Responses.Codes is counted only when withCodes is set:
// a parse reads a status code written with no value as an empty Response.
func countBlankEntries(v reflect.Value, withCodes bool) int {
	switch v.Kind() {
	case reflect.Pointer, reflect.Interface:
		if v.IsNil() {
			return 0
		}
		return countBlankEntries(v.Elem(), withCodes)
	case reflect.Struct:
		n := 0
		for i := range v.NumField() {
			f := v.Type().Field(i)
			if !f.IsExported() {
				continue
			}
			if f.Name == "Codes" && !withCodes {
				n += countFilled(v.Field(i), withCodes)
				continue
			}
			n += countBlankEntries(v.Field(i), withCodes)
		}
		return n
	case reflect.Slice:
		n := 0
		for i := range v.Len() {
			n += countBlankEntries(v.Index(i), withCodes)
		}
		return n
	case reflect.Map:
		n := 0
		iter := v.MapRange()
		for iter.Next() {
			if blanktest.PointerMap(v.Type()) && iter.Value().IsNil() {
				n++
				continue
			}
			n += countBlankEntries(iter.Value(), withCodes)
		}
		return n
	}
	return 0
}

// countFilled counts the blank entries inside the non-nil values of the map m.
func countFilled(m reflect.Value, withCodes bool) int {
	n := 0
	iter := m.MapRange()
	for iter.Next() {
		n += countBlankEntries(iter.Value(), withCodes)
	}
	return n
}

// TestDeepCopyKeepsBlankEntries checks that a copy keeps each key whose value
// is nil, in every map of pointers.
func TestDeepCopyKeepsBlankEntries(t *testing.T) {
	for name, doc := range blankDocuments() {
		t.Run(name, func(t *testing.T) {
			require.Positive(t, countBlankEntries(reflect.ValueOf(doc), true))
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
// bytes hold every blank entry, in JSON and in YAML. A nil Reference under CallbackRefs is written as a blank callbacks
// entry, which a parse reads as a nil Callback, so the count is unchanged.
func TestBlankEntriesRoundTrip(t *testing.T) {
	formats := map[string]func(any) ([]byte, error){
		"JSON": func(v any) ([]byte, error) { return json.MarshalIndent(v, "", "  ") },
		"YAML": yaml.Marshal,
	}
	for name, doc := range blankDocuments() {
		for format, marshal := range formats {
			t.Run(name+" "+format, func(t *testing.T) {
				written, err := marshal(doc)
				require.NoError(t, err)

				parsed, err := parser.ParseWithOptions(parser.WithBytes(written))
				require.NoError(t, err)
				require.Empty(t, parsed.Errors)
				require.Equal(t, countBlankEntries(reflect.ValueOf(doc), false), countBlankEntries(reflect.ValueOf(parsed.Document), false),
					"the parse does not keep every blank entry the document holds")

				reparsed, err := marshal(parsed.Document)
				require.NoError(t, err)
				copied := parsed.Copy()
				rewritten, err := marshal(copied.Document)
				require.NoError(t, err)
				assert.Equal(t, string(reparsed), string(rewritten))

				again, err := parser.ParseWithOptions(parser.WithBytes(rewritten))
				require.NoError(t, err)
				assert.Equal(t, countBlankEntries(reflect.ValueOf(doc), false), countBlankEntries(reflect.ValueOf(again.Document), false),
					"the copy does not write every blank entry back")
			})
		}
	}
}
