package generator

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/erraggy/oastools/parser"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Two parameters that are one parameter would each become a field of the same
// name, so the generated code would not compile. Generation refuses the document
// instead, which is what it does for a name it cannot carry.
func TestGenerateRefusesDuplicateParameters(t *testing.T) {
	tests := []struct {
		name   string
		params string
	}{
		{"same query name", `
        - {name: limit, in: query, schema: {type: integer}}
        - {name: limit, in: query, schema: {type: integer}}`},
		{"header names differing only in case", `
        - {name: X-Trace, in: header, schema: {type: string}}
        - {name: x-trace, in: header, schema: {type: string}}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			spec := `
openapi: 3.0.3
info: {title: T, version: "1"}
paths:
  /pets:
    get:
      operationId: listPets
      parameters:` + tt.params + `
      responses: {"200": {description: OK}}
`
			file := filepath.Join(t.TempDir(), "spec.yaml")
			require.NoError(t, os.WriteFile(file, []byte(spec), 0o600))

			_, err := GenerateWithOptions(WithFilePath(file), WithPackageName("api"), WithClient(true), WithServer(true))
			require.Error(t, err)
			assert.Contains(t, err.Error(), "duplicate parameter")
			assert.Contains(t, err.Error(), "paths./pets.get.parameters[1]")
		})
	}
}

// A path item parameter and an operation parameter of the same name and location
// are an override, which the specification allows, and a query name in another
// case is another parameter.
func TestGenerateAcceptsOverridesAndCaseSensitiveNames(t *testing.T) {
	spec := `
openapi: 3.0.3
info: {title: T, version: "1"}
paths:
  /pets:
    parameters:
      - {name: limit, in: query, schema: {type: integer}}
    get:
      operationId: listPets
      parameters:
        - {name: limit, in: query, schema: {type: integer}}
        - {name: Limit, in: query, schema: {type: integer}}
      responses: {"200": {description: OK}}
`
	file := filepath.Join(t.TempDir(), "spec.yaml")
	require.NoError(t, os.WriteFile(file, []byte(spec), 0o600))

	_, err := GenerateWithOptions(WithFilePath(file), WithPackageName("api"), WithClient(true))
	assert.NoError(t, err)
}

// The check reads the operations the builders emit, which they choose by the
// document's own version. A result assembled in Go may carry none of its own.
func TestGenerateRefusesDuplicateParametersByDocumentVersion(t *testing.T) {
	parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(`
openapi: 3.0.3
info: {title: T, version: "1"}
paths:
  /pets:
    trace:
      operationId: tracePets
      parameters:
        - {name: limit, in: query, schema: {type: integer}}
        - {name: limit, in: query, schema: {type: integer}}
      responses: {"204": {description: ok}}
`)))
	require.NoError(t, err)
	parsed.OASVersion = parser.Unknown

	_, err = GenerateWithOptions(WithParsed(*parsed), WithPackageName("api"), WithClient(true))
	require.ErrorContains(t, err, "duplicate parameter")
}
