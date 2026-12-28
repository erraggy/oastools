package converter

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/erraggy/oastools/internal/yamlutil"
	"github.com/erraggy/oastools/parser"
)

// A plain `<<` written as a value is text, and a conversion carries it to every
// version, where the written result still holds it.
func TestConvertKeepsAMergeMarkThatIsNoKey(t *testing.T) {
	const spec = `
openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /a:
    get:
      parameters:
        - name: op
          in: query
          schema: {type: string, enum: [<<, a], default: <<}
      responses:
        "200":
          description: <<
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
          example: {op: <<, ops: [<<, [<<]]}
`
	type marks struct {
		parameterEnum    []any
		parameterDefault any
		description      string
		extension        any
		enum             []any
		fallback         any
		example          any
	}
	want := marks{
		parameterEnum:    []any{"<<", "a"},
		parameterDefault: "<<",
		description:      "<<",
		extension:        []any{"<<"},
		enum:             []any{"<<", ">>"},
		fallback:         "<<",
		example:          map[string]any{"op": "<<", "ops": []any{"<<", []any{"<<"}}},
	}
	read := func(t *testing.T, doc any) marks {
		t.Helper()
		var got marks
		var shift *parser.Schema
		switch doc := doc.(type) {
		case *parser.OAS2Document:
			get := doc.Paths["/a"].Get
			require.Len(t, get.Parameters, 1)
			got.parameterEnum, got.parameterDefault = get.Parameters[0].Enum, get.Parameters[0].Default
			got.description = get.Responses.Codes["200"].Description
			shift = doc.Definitions["Shift"]
		case *parser.OAS3Document:
			get := doc.Paths["/a"].Get
			require.Len(t, get.Parameters, 1)
			require.NotNil(t, get.Parameters[0].Schema)
			got.parameterEnum, got.parameterDefault = get.Parameters[0].Schema.Enum, get.Parameters[0].Schema.Default
			got.description = get.Responses.Codes["200"].Description
			shift = doc.Components.Schemas["Shift"]
		default:
			require.Failf(t, "no document", "%T", doc)
		}
		require.NotNil(t, shift)
		op := shift.Properties["op"]
		require.NotNil(t, op)
		got.extension, got.enum, got.fallback, got.example = shift.Extra["x-marks"], op.Enum, op.Default, op.Example
		return got
	}

	for _, target := range []string{"2.0", "3.0.4", "3.1.2", "3.2.0"} {
		t.Run(target, func(t *testing.T) {
			parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(spec)))
			require.NoError(t, err)
			require.Empty(t, parsed.Errors)

			result, err := ConvertWithOptions(WithParsed(*parsed), WithTargetVersion(target))
			require.NoError(t, err)
			assert.Equal(t, want, read(t, result.Document))

			written, err := yamlutil.Marshal(result.Document)
			require.NoError(t, err)
			again, err := parser.ParseWithOptions(parser.WithBytes(written))
			require.NoError(t, err)
			require.Empty(t, again.Errors)
			assert.Equal(t, want, read(t, again.Document), "written as\n%s", written)
		})
	}
}
