package schemarefs

import (
	"runtime"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/erraggy/oastools/parser"
)

// Collecting which schemas refer to which reads no path, so it writes none.
func TestCollectWritesNoPath(t *testing.T) {
	const length, schemas = 100_000, 500
	params := make([]*parser.Parameter, schemas)
	for i := range params {
		params[i] = &parser.Parameter{Name: "q", In: "query", Schema: &parser.Schema{Ref: "#/components/schemas/Pet"}}
	}
	doc := &parser.OAS3Document{OpenAPI: "3.0.3", OASVersion: parser.OASVersion303,
		Paths:      parser.Paths{"/" + strings.Repeat("a", length): {Get: &parser.Operation{Parameters: params}}},
		Components: &parser.Components{Schemas: map[string]*parser.Schema{"Pet": {Type: "object"}}},
	}

	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	_, err := Collect(doc)
	runtime.ReadMemStats(&after)
	require.NoError(t, err)
	// The text of the paths alone would be 50 MB.
	assert.Less(t, after.TotalAlloc-before.TotalAlloc, uint64(1_000_000))
}

// Nor does it write where in a schema each subschema sits.
func TestCollectWritesNoPlaceInsideASchema(t *testing.T) {
	const length, members = 100_000, 500
	anyOf := make([]*parser.Schema, members)
	for i := range anyOf {
		anyOf[i] = &parser.Schema{Ref: "#/components/schemas/Pet"}
	}
	doc := &parser.OAS3Document{OpenAPI: "3.0.3", OASVersion: parser.OASVersion303,
		Components: &parser.Components{Schemas: map[string]*parser.Schema{
			"Pet":    {Type: "object"},
			"Holder": {Properties: map[string]*parser.Schema{strings.Repeat("a", length): {AnyOf: anyOf}}},
		}},
	}

	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	distinct, err := Collect(doc)
	runtime.ReadMemStats(&after)
	require.NoError(t, err)
	assert.Len(t, distinct.trees["Pet"], 1)
	// The text of the places would be 50 MB.
	assert.Less(t, after.TotalAlloc-before.TotalAlloc, uint64(1_000_000))
}
