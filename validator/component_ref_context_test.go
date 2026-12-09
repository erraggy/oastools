package validator

import (
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/erraggy/oastools/parser"
)

func validateDocument(t *testing.T, doc *parser.OAS3Document) *ValidationResult {
	t.Helper()
	result, err := ValidateWithOptions(WithParsed(parser.ParseResult{
		Document: doc, OASVersion: doc.OASVersion, Version: doc.OpenAPI, Data: map[string]any{},
	}))
	require.NoError(t, err)
	return result
}

func TestDanglingNonSchemaRefReported(t *testing.T) {
	examples := func(name string) map[string]*parser.Example {
		return map[string]*parser.Example{"e": {Ref: "#/components/examples/" + name}}
	}
	doc := &parser.OAS3Document{
		OpenAPI:    "3.1.0",
		OASVersion: parser.OASVersion310,
		Info:       &parser.Info{Title: "t", Version: "1"},
		Paths: parser.Paths{"/a": {Get: &parser.Operation{
			Parameters: []*parser.Parameter{{Name: "q", In: parser.ParamInQuery, Schema: &parser.Schema{}, Examples: examples("InParameter")}},
			Responses: &parser.Responses{Default: &parser.Response{
				Description: "ok",
				Content:     map[string]*parser.MediaType{"application/json": {Examples: examples("InMediaType")}},
				Headers:     map[string]*parser.Header{"X-H": {Schema: &parser.Schema{}, Examples: examples("InHeader")}},
			}},
		}}},
		Components: &parser.Components{
			Examples:        map[string]*parser.Example{"A": {Ref: "#/components/examples/InComponent"}},
			Links:           map[string]*parser.Link{"L": {Ref: "#/components/links/InLink"}},
			SecuritySchemes: map[string]*parser.SecurityScheme{"K": {Ref: "#/components/securitySchemes/InScheme"}},
		},
	}

	var messages string
	for _, e := range validateDocument(t, doc).Errors {
		messages += e.Message + "\n"
	}

	for _, name := range []string{"InParameter", "InMediaType", "InHeader", "InComponent", "InLink", "InScheme"} {
		assert.Contains(t, messages, "/"+name)
	}
}

func TestOperationContextRecordsLinkRefs(t *testing.T) {
	doc := &parser.OAS3Document{
		OpenAPI: "3.0.3",
		Paths: parser.Paths{"/a": {Get: &parser.Operation{
			Responses: &parser.Responses{Default: &parser.Response{
				Links: map[string]*parser.Link{"next": {Ref: "#/components/links/L"}},
			}},
		}}},
	}

	assert.NotEmpty(t, buildRefTrackerOAS3(doc).componentToOps["components.links.L"])
}

// A path item shared inside a callback is reported at one place, whatever order
// the maps come out in.
func TestSharedCallbackPathItemReportedConsistently(t *testing.T) {
	shared := parser.Callback{"{$request.query.url}": {Parameters: []*parser.Parameter{
		{Name: "q", In: parser.ParamInQuery, Schema: &parser.Schema{Ref: "#/components/schemas/Missing"}},
	}}}
	nest := func() *parser.Operation {
		return &parser.Operation{Callbacks: map[string]*parser.Callback{"n": &shared}}
	}
	outer := parser.Callback{"{$request.query.url}": {Get: nest(), Post: nest(), Put: nest()}}
	doc := &parser.OAS3Document{
		OpenAPI:    "3.1.0",
		OASVersion: parser.OASVersion310,
		Info:       &parser.Info{Title: "t", Version: "1"},
		Paths:      parser.Paths{"/a": {Post: &parser.Operation{Callbacks: map[string]*parser.Callback{"c": &outer}}}},
	}
	refPaths := func() []string {
		var paths []string
		for _, e := range validateDocument(t, doc).Errors {
			if e.Value == "#/components/schemas/Missing" {
				paths = append(paths, e.Path)
			}
		}
		return paths
	}

	first := refPaths()
	require.NotEmpty(t, first)
	for range 30 {
		require.True(t, slices.Equal(first, refPaths()), "the reported path changed between runs")
	}
}
