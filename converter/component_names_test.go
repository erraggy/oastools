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

func TestComponentRenamesRewriteRef(t *testing.T) {
	r := &componentRenames{
		schemas:  map[string]string{"*Pet": "Pet_2", "Foo Bar": "Foo_Bar"},
		security: map[string]string{"api key": "api_key"},
	}
	tests := map[string]string{
		"#/components/schemas/*Pet":              "#/components/schemas/Pet_2",
		"#/components/schemas/Foo%20Bar":         "#/components/schemas/Foo_Bar",
		"#/components/schemas/Other":             "#/components/schemas/Other",
		"#/components/securitySchemes/api%20key": "#/components/securitySchemes/api_key",
		"#/components/parameters/*Pet":           "#/components/parameters/*Pet",
		"https://example.com/x.json#/a":          "https://example.com/x.json#/a",
	}
	for in, want := range tests {
		assert.Equal(t, want, r.rewriteRef(in), in)
	}
}

func TestComponentRenamesSecurityRequirements(t *testing.T) {
	none := &componentRenames{}
	reqs := []parser.SecurityRequirement{{"k": {"s"}}}
	assert.Equal(t, reqs, none.securityRequirements(reqs))

	r := &componentRenames{security: map[string]string{"api key": "api_key"}}
	assert.Nil(t, r.securityRequirements(nil))

	src := []parser.SecurityRequirement{nil, {"api key": {"read"}}, {}}
	got := r.securityRequirements(src)
	require.Len(t, got, 3)
	assert.Nil(t, got[0])
	assert.Equal(t, []string{"read"}, got[1]["api_key"])
	assert.Contains(t, src[1], "api key", "the source slice is not written through")

	// A nil path item and a nil operation are skipped.
	doc := &parser.OAS3Document{
		OASVersion: parser.OASVersion310,
		Paths:      map[string]*parser.PathItem{"/nil": nil, "/a": {Get: nil}},
	}
	r.renameOperationSecurity(doc)
	none.renameOperationSecurity(doc)
}

func TestRewriteRefsWithNilAndHeaderShapes(t *testing.T) {
	rw := func(ref string) string { return "X" + ref }

	rewriteParameterRefsOAS2ToOAS3With(nil, rw)
	rewriteResponseRefsOAS2ToOAS3With(nil, rw)
	rewriteRequestBodyRefsOAS2ToOAS3With(nil, rw)
	rewritePathItemRefsOAS2ToOAS3With(nil, rw)

	resp := &parser.Response{
		Ref:     "#/r",
		Headers: map[string]*parser.Header{"H": {Ref: "#/h", Schema: &parser.Schema{Ref: "#/s"}}, "N": nil},
	}
	rewriteResponseRefsOAS2ToOAS3With(resp, rw)
	assert.Equal(t, "X#/r", resp.Ref)
	assert.Equal(t, "X#/h", resp.Headers["H"].Ref)
	assert.Equal(t, "X#/s", resp.Headers["H"].Schema.Ref)

	rb := &parser.RequestBody{Ref: "#/b", Content: map[string]*parser.MediaType{"a": nil, "b": {Schema: &parser.Schema{Ref: "#/s"}}}}
	rewriteRequestBodyRefsOAS2ToOAS3With(rb, rw)
	assert.Equal(t, "X#/b", rb.Ref)
	assert.Equal(t, "X#/s", rb.Content["b"].Schema.Ref)

	doc := &parser.OAS3Document{
		Components: &parser.Components{
			Headers:         map[string]*parser.Header{"H": {Ref: "#/h", Schema: &parser.Schema{Ref: "#/s"}}, "N": nil},
			RequestBodies:   map[string]*parser.RequestBody{"B": {Ref: "#/b"}},
			SecuritySchemes: map[string]*parser.SecurityScheme{"S": {Ref: "#/sec"}, "N": nil},
		},
		Webhooks: map[string]*parser.PathItem{"w": {Ref: "#/p"}},
	}
	New().rewriteAllRefsOAS2ToOAS3(doc, rw)
	assert.Equal(t, "X#/h", doc.Components.Headers["H"].Ref)
	assert.Equal(t, "X#/b", doc.Components.RequestBodies["B"].Ref)
	assert.Equal(t, "X#/sec", doc.Components.SecuritySchemes["S"].Ref)
	assert.Equal(t, "X#/p", doc.Webhooks["w"].Ref)
	New().rewriteAllRefsOAS2ToOAS3(nil, rw)
}

func TestConvertRenamedComponentKeepsPointerSuffix(t *testing.T) {
	spec := `
swagger: "2.0"
info: {title: t, version: "1"}
paths: {}
definitions:
  "*Pet":
    type: object
    properties:
      id: {type: integer}
  Holder:
    type: object
    properties:
      petId:
        $ref: "#/definitions/*Pet/properties/id"
`
	pr, err := parser.New().ParseBytes([]byte(spec))
	require.NoError(t, err)
	result, err := ConvertWithOptions(WithParsed(*pr), WithTargetVersion("3.1.2"))
	require.NoError(t, err)

	doc := result.Document.(*parser.OAS3Document)
	assert.Equal(t, "#/components/schemas/Pet/properties/id", doc.Components.Schemas["Holder"].Properties["petId"].Ref)
}

func TestComponentRenamesLookupTokenPrefersLongestName(t *testing.T) {
	r := &componentRenames{schemas: map[string]string{"a/b": "a_b", "a": "A"}}
	assert.Equal(t, "#/components/schemas/a_b/x", r.rewriteRef("#/components/schemas/a/b/x"))
	assert.Equal(t, "#/components/schemas/A/x", r.rewriteRef("#/components/schemas/a/x"))
}

func TestConvertRenamedChildKeepsDiscriminatorValue(t *testing.T) {
	spec := `
swagger: "2.0"
info: {title: t, version: "1"}
paths: {}
definitions:
  Pet:
    type: object
    discriminator: kind
    required: [kind]
    properties:
      kind: {type: string}
  "*Cat":
    allOf:
      - $ref: "#/definitions/Pet"
  Dog:
    allOf:
      - $ref: "#/definitions/Pet"
  "Odd Fish":
    allOf:
      - $ref: "#/definitions/Pet"
      - null
  "No Parent":
    allOf:
      - $ref: "#/definitions/Plain"
      - $ref: "https://example.com/x.json"
  Plain: {type: object}
`
	pr, err := parser.New().ParseBytes([]byte(spec))
	require.NoError(t, err)
	result, err := ConvertWithOptions(WithParsed(*pr), WithTargetVersion("3.1.2"))
	require.NoError(t, err)

	doc := result.Document.(*parser.OAS3Document)
	mapping := doc.Components.Schemas["Pet"].Discriminator.Mapping
	assert.Equal(t, "#/components/schemas/Cat", mapping["*Cat"])
	assert.Equal(t, "#/components/schemas/Odd_Fish", mapping["Odd Fish"])
	assert.NotContains(t, mapping, "Dog", "an unrenamed child is still selected by its name")
	assert.NotContains(t, mapping, "No Parent")

	// The source document is untouched.
	assert.Empty(t, pr.Document.(*parser.OAS2Document).Definitions["Pet"].Discriminator.Mapping)
}

func TestConvertRenamedChildKeepsExistingDiscriminatorMapping(t *testing.T) {
	d := &parser.Discriminator{PropertyName: "kind", Mapping: map[string]string{"*Cat": "#/components/schemas/Other"}}
	src := &parser.OAS2Document{Definitions: map[string]*parser.Schema{
		"Pet":  {},
		"*Cat": {AllOf: []*parser.Schema{{Ref: "#/definitions/Pet"}}},
	}}
	dst := &parser.OAS3Document{Components: &parser.Components{Schemas: map[string]*parser.Schema{"Pet": {Discriminator: d}}}}
	r := &componentRenames{schemas: map[string]string{"*Cat": "Cat"}}
	r.addDiscriminatorMappings(src, dst, &outputBudget{})
	assert.Equal(t, "#/components/schemas/Other", d.Mapping["*Cat"])
}

func TestConvertRenamedDiscriminatedBaseKeepsItsOwnName(t *testing.T) {
	spec := `
swagger: "2.0"
info: {title: t, version: "1"}
paths: {}
definitions:
  "*Pet":
    type: object
    discriminator: kind
    properties:
      kind: {type: string}
  "*Plain": {type: object}
`
	pr, err := parser.New().ParseBytes([]byte(spec))
	require.NoError(t, err)
	result, err := ConvertWithOptions(WithParsed(*pr), WithTargetVersion("3.1.2"))
	require.NoError(t, err)

	doc := result.Document.(*parser.OAS3Document)
	assert.Equal(t, "#/components/schemas/Pet", doc.Components.Schemas["Pet"].Discriminator.Mapping["*Pet"])
	assert.Nil(t, doc.Components.Schemas["Plain"].Discriminator)
}

// "~1" in a reference token is "/", so with both a/b and a~1b defined,
// "#/definitions/a~1b" is a/b and a literal a~1b is written a~01b.
func TestConvertRenamedTokenUnescapesTildeFirst(t *testing.T) {
	r := &componentRenames{schemas: map[string]string{"a/b": "slash", "a~1b": "tilde"}}
	assert.Equal(t, "#/components/schemas/slash", r.rewriteRef("#/components/schemas/a~1b"))
	assert.Equal(t, "#/components/schemas/tilde", r.rewriteRef("#/components/schemas/a~01b"))
	assert.Equal(t, "#/components/schemas/slash", r.rewriteRef("#/components/schemas/a/b"))
}
