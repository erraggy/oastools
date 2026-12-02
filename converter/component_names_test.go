package converter

import (
	"testing"

	"github.com/erraggy/oastools/parser"
	"github.com/erraggy/oastools/validator"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const illegalNamesOAS2Spec = `
swagger: "2.0"
info:
  title: petstore
  version: "1.0.0"
paths:
  /pet:
    post:
      operationId: addPet
      security:
        - "api key": []
      parameters:
        - in: body
          name: body
          required: true
          schema:
            $ref: "#/definitions/*Pet"
        - $ref: "#/parameters/page size"
      responses:
        "200":
          description: ok
          schema:
            $ref: "#/definitions/map[string]interface {}"
        "404":
          $ref: "#/responses/not found"
security:
  - "api key": []
securityDefinitions:
  "api key":
    type: apiKey
    name: X-Key
    in: header
parameters:
  "page size":
    name: size
    in: query
    type: integer
responses:
  "not found":
    description: missing
definitions:
  "*Pet":
    type: object
    properties:
      friend:
        $ref: "#/definitions/map%5Bstring%5Dinterface%20%7B%7D"
  "map[string]interface {}":
    type: object
    additionalProperties: true
  Pet:
    type: object
`

func TestConvertRenamesComponentNamesIllegalInOAS3(t *testing.T) {
	for _, target := range []string{"3.0.4", "3.1.2", "3.2.0"} {
		t.Run(target, func(t *testing.T) {
			parseResult, err := parser.New().ParseBytes([]byte(illegalNamesOAS2Spec))
			require.NoError(t, err)

			result, err := ConvertWithOptions(WithParsed(*parseResult), WithTargetVersion(target))
			require.NoError(t, err)

			doc, ok := result.Document.(*parser.OAS3Document)
			require.True(t, ok)

			schemas := doc.Components.Schemas
			assert.Contains(t, schemas, "Pet", "the existing Pet is untouched")
			assert.Contains(t, schemas, "Pet_2", "*Pet must not merge into Pet")
			assert.Contains(t, schemas, "map_string_interface")
			assert.Contains(t, doc.Components.Parameters, "page_size")
			assert.Contains(t, doc.Components.Responses, "not_found")
			assert.Contains(t, doc.Components.SecuritySchemes, "api_key")

			op := doc.Paths["/pet"].Post
			require.NotNil(t, op)
			assert.Equal(t, "#/components/schemas/Pet_2",
				op.RequestBody.Content["application/json"].Schema.Ref)
			assert.Equal(t, "#/components/parameters/page_size", op.Parameters[0].Ref)
			assert.Equal(t, "#/components/responses/not_found", op.Responses.Codes["404"].Ref)
			assert.Equal(t, "#/components/schemas/map_string_interface",
				op.Responses.Codes["200"].Content["application/json"].Schema.Ref)
			assert.Contains(t, op.Security[0], "api_key")
			assert.Contains(t, doc.Security[0], "api_key")
			assert.Equal(t, "#/components/schemas/map_string_interface",
				schemas["Pet_2"].Properties["friend"].Ref, "a percent-encoded ref follows the rename")

			assert.Positive(t, result.WarningCount, "renames must be reported")

			vr, err := validator.ValidateWithOptions(validator.WithParsed(*result.ToParseResult()))
			require.NoError(t, err)
			assert.True(t, vr.Valid, "converted document must validate: %v", vr.Errors)
		})
	}
}

func TestConvertLeavesLegalComponentNamesAlone(t *testing.T) {
	spec := `
swagger: "2.0"
info: {title: t, version: "1"}
paths: {}
definitions:
  Pet.v1-beta_2: {type: object}
`
	parseResult, err := parser.New().ParseBytes([]byte(spec))
	require.NoError(t, err)
	result, err := ConvertWithOptions(WithParsed(*parseResult), WithTargetVersion("3.1.2"))
	require.NoError(t, err)

	doc := result.Document.(*parser.OAS3Document)
	assert.Contains(t, doc.Components.Schemas, "Pet.v1-beta_2")
	assert.Zero(t, result.WarningCount)
}

func TestConvertNameWithNoUsableCharacterGetsFallback(t *testing.T) {
	spec := `
swagger: "2.0"
info: {title: t, version: "1"}
paths: {}
definitions:
  "***": {type: object}
  "???": {type: object}
`
	parseResult, err := parser.New().ParseBytes([]byte(spec))
	require.NoError(t, err)
	result, err := ConvertWithOptions(WithParsed(*parseResult), WithTargetVersion("3.1.2"))
	require.NoError(t, err)

	doc := result.Document.(*parser.OAS3Document)
	assert.Contains(t, doc.Components.Schemas, "Schema")
	assert.Contains(t, doc.Components.Schemas, "Schema_2")
}

// TestConvertingACopyLeavesTupleSourceIntact is #667 end to end.
func TestConvertingACopyLeavesTupleSourceIntact(t *testing.T) {
	parseResult, err := parser.New().ParseBytes([]byte(tupleItemsOAS2Spec))
	require.NoError(t, err)
	snapshot := parseResult.Copy()

	_, err = ConvertWithOptions(WithParsed(*snapshot), WithTargetVersion("3.1.2"))
	require.NoError(t, err)

	orig := parseResult.Document.(*parser.OAS2Document).Definitions["PetTuple"].Items.([]*parser.Schema)
	assert.Equal(t, "#/definitions/PetDetails", orig[1].Ref)
}

// A response given as a $ref keeps it in both directions; it was dropped, which
// left the operation with an empty response.
func TestConvertKeepsResponseRef(t *testing.T) {
	oas2 := `
swagger: "2.0"
info: {title: t, version: "1"}
paths:
  /a:
    get:
      responses:
        "404":
          $ref: "#/responses/NotFound"
responses:
  NotFound:
    description: missing
`
	pr, err := parser.New().ParseBytes([]byte(oas2))
	require.NoError(t, err)
	up, err := ConvertWithOptions(WithParsed(*pr), WithTargetVersion("3.1.2"))
	require.NoError(t, err)
	got := up.Document.(*parser.OAS3Document).Paths["/a"].Get.Responses.Codes["404"]
	assert.Equal(t, "#/components/responses/NotFound", got.Ref)

	down, err := ConvertWithOptions(WithParsed(*up.ToParseResult()), WithTargetVersion("2.0"))
	require.NoError(t, err)
	got = down.Document.(*parser.OAS2Document).Paths["/a"].Get.Responses.Codes["404"]
	assert.Equal(t, "#/responses/NotFound", got.Ref)
}
