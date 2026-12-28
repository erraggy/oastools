package parser

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/erraggy/oastools/internal/yamlutil"
)

// mergeMarkSpec writes a plain `<<` as a default, in an enum written both ways,
// as an example and inside one, in an extension and as a description.
const mergeMarkSpec = `
openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /a:
    get:
      parameters:
        - name: op
          in: query
          schema: {type: string, enum: [<<, a], default: <<}
          example: <<
      responses:
        "200":
          description: <<
          content:
            application/json:
              schema: {$ref: '#/components/schemas/Shift'}
              example: {op: <<, ops: [<<, [<<]]}
components:
  schemas:
    Shift:
      type: object
      x-marks: [<<]
      properties:
        op:
          type: string
          enum:
            - <<
            - ">>"
          default: <<
`

// mergeMarks lists what doc holds at each place mergeMarkSpec writes a `<<`.
func mergeMarks(t *testing.T, doc any) map[string]any {
	t.Helper()
	oas3, ok := doc.(*OAS3Document)
	require.True(t, ok, "%T", doc)
	get := oas3.Paths["/a"].Get
	require.NotNil(t, get)
	require.Len(t, get.Parameters, 1)
	parameter, response := get.Parameters[0], get.Responses.Codes["200"]
	require.NotNil(t, parameter.Schema)
	require.NotNil(t, response)
	media := response.Content["application/json"]
	require.NotNil(t, media)
	shift := oas3.Components.Schemas["Shift"]
	require.NotNil(t, shift)
	op := shift.Properties["op"]
	require.NotNil(t, op)
	return map[string]any{
		"parameter enum":    parameter.Schema.Enum,
		"parameter default": parameter.Schema.Default,
		"parameter example": parameter.Example,
		"description":       response.Description,
		"media example":     media.Example,
		"extension":         shift.Extra["x-marks"],
		"property enum":     op.Enum,
		"property default":  op.Default,
	}
}

// wantMergeMarks is what mergeMarks returns for a document that kept every `<<`.
func wantMergeMarks() map[string]any {
	return map[string]any{
		"parameter enum":    []any{"<<", "a"},
		"parameter default": "<<",
		"parameter example": "<<",
		"description":       "<<",
		"media example":     map[string]any{"op": "<<", "ops": []any{"<<", []any{"<<"}}},
		"extension":         []any{"<<"},
		"property enum":     []any{"<<", ">>"},
		"property default":  "<<",
	}
}

// A `<<` that is no key is the text written, however the document is parsed, and
// it is still there when the document is written and parsed again.
func TestParseReadsAMergeMarkThatIsNoKeyAsText(t *testing.T) {
	tests := map[string][]Option{
		"as it is":            nil,
		"with a source map":   {WithSourceMap(true)},
		"with the order kept": {WithPreserveOrder(true)},
		"with refs resolved":  {WithResolveRefs(true)},
	}
	for name, opts := range tests {
		t.Run(name, func(t *testing.T) {
			result, err := ParseWithOptions(append([]Option{WithBytes([]byte(mergeMarkSpec))}, opts...)...)
			require.NoError(t, err)
			require.Empty(t, result.Errors)
			assert.Equal(t, wantMergeMarks(), mergeMarks(t, result.Document))

			written, err := yamlutil.Marshal(result.Document)
			require.NoError(t, err)
			if result.HasPreservedOrder() {
				written, err = result.MarshalOrderedYAML()
				require.NoError(t, err)
			}
			again, err := ParseWithOptions(WithBytes(written))
			require.NoError(t, err)
			require.Empty(t, again.Errors)
			assert.Equal(t, wantMergeMarks(), mergeMarks(t, again.Document), "written as\n%s", written)
		})
	}
}

// The file a $ref names is read the same way.
func TestParseReadsAMergeMarkInAReferencedFileAsText(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "shared.yaml"), []byte(`
Shift:
  type: string
  enum: [<<, ">>"]
  default: <<
  example:
    - <<
`), 0o600))
	main := filepath.Join(dir, "openapi.yaml")
	require.NoError(t, os.WriteFile(main, []byte(`
openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    Shift: {$ref: "shared.yaml#/Shift"}
`), 0o600))

	result, err := ParseWithOptions(WithFilePath(main), WithResolveRefs(true))
	require.NoError(t, err)
	require.Empty(t, result.Errors)
	doc, ok := result.Document.(*OAS3Document)
	require.True(t, ok)
	shift := doc.Components.Schemas["Shift"]
	require.NotNil(t, shift)
	assert.Equal(t, []any{"<<", ">>"}, shift.Enum)
	assert.Equal(t, "<<", shift.Default)
	assert.Equal(t, []any{"<<"}, shift.Example)
}
