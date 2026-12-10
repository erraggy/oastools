package parser

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A security requirement with no scopes written still requires its scheme. The
// map decoder reads a document with references resolved, or with a type fault
// anywhere, and has to keep the key as the struct decoders do.
func TestNullEntriesKeptByEveryDecoder(t *testing.T) {
	spec := []byte(`
openapi: 3.1.0
info: {title: t, version: "1"}
paths: {}
security: [{api_key: }]
components:
  securitySchemes:
    o: {type: oauth2, flows: {implicit: {authorizationUrl: "https://example.com", scopes: {read: }}}}
  schemas:
    A: {dependentRequired: {x: }}
`)
	for name, opts := range map[string][]Option{
		"struct":   {WithBytes(spec)},
		"resolved": {WithBytes(spec), WithResolveRefs(true)},
	} {
		t.Run(name, func(t *testing.T) {
			result, err := ParseWithOptions(opts...)
			require.NoError(t, err)
			doc, ok := result.OAS3Document()
			require.True(t, ok)

			require.Len(t, doc.Security, 1)
			assert.Contains(t, doc.Security[0], "api_key")
			assert.Contains(t, doc.Components.SecuritySchemes["o"].Flows.Implicit.Scopes, "read")
			assert.Contains(t, doc.Components.Schemas["A"].DependentRequired, "x")
		})
	}
}
