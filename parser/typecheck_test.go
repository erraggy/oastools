package parser

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v4"
)

const wrongTypedSpec = `openapi: 3.1.0
info: {title: 5, version: "1"}
paths:
  /pets:
    get:
      operationId: listPets
      responses:
        "200": {description: ok}
components:
  schemas:
    A:
      title: 5
      deprecated: "yes"
      readOnly: "on"
      required: [1, true]
      minLength: "3"
    B:
      required: true
      properties:
        name: {type: string}
`

var wrongTypedPaths = []string{
	"info.title",
	"components.schemas.A.title",
	"components.schemas.A.deprecated",
	"components.schemas.A.readOnly",
	"components.schemas.A.required[0]",
	"components.schemas.A.required[1]",
	"components.schemas.A.minLength",
	"components.schemas.B.required",
}

func toJSON(t *testing.T, spec string) string {
	t.Helper()
	var v any
	require.NoError(t, yaml.Unmarshal([]byte(spec), &v))
	out, err := json.Marshal(v)
	require.NoError(t, err)
	return string(out)
}

func faultPathsOf(t *testing.T, errs []error) []string {
	t.Helper()
	var out []string
	for _, err := range errs {
		msg := err.Error()
		start := len("parser: invalid type at '")
		if !strings.HasPrefix(msg, "parser: invalid type at '") {
			continue // a structure error, which the empty field also draws
		}
		end := start
		for msg[end] != '\'' {
			end++
		}
		out = append(out, msg[start:end])
	}
	return out
}

// A wrong-typed value gets the same verdict from the YAML decoder, the JSON
// decoder and the resolved-refs decoder: an error at its path and an empty
// field, with the rest of the document returned.
func TestWrongTypedValueAgreesAcrossDecoders(t *testing.T) {
	jsonSpec := toJSON(t, wrongTypedSpec)
	for name, parse := range map[string]func() (*ParseResult, error){
		"yaml": func() (*ParseResult, error) { return ParseWithOptions(WithBytes([]byte(wrongTypedSpec))) },
		"json": func() (*ParseResult, error) { return ParseWithOptions(WithBytes([]byte(jsonSpec))) },
		"yaml resolved": func() (*ParseResult, error) {
			return ParseWithOptions(WithBytes([]byte(wrongTypedSpec)), WithResolveRefs(true))
		},
		"json resolved": func() (*ParseResult, error) {
			return ParseWithOptions(WithBytes([]byte(jsonSpec)), WithResolveRefs(true))
		},
	} {
		t.Run(name, func(t *testing.T) {
			result, err := parse()
			require.NoError(t, err)
			assert.ElementsMatch(t, wrongTypedPaths, faultPathsOf(t, result.Errors))

			doc := result.Document.(*OAS3Document)
			assert.Empty(t, doc.Info.Title)
			a := doc.Components.Schemas["A"]
			assert.Empty(t, a.Title)
			assert.False(t, a.Deprecated)
			assert.False(t, a.ReadOnly)
			assert.Nil(t, a.MinLength)
			assert.Nil(t, doc.Components.Schemas["B"].Required)
			assert.NotNil(t, doc.Components.Schemas["B"].Properties["name"])
			assert.NotNil(t, doc.Paths["/pets"].Get, "the rest of the document is returned")
		})
	}
}

func TestWellTypedDocumentHasNoFault(t *testing.T) {
	const spec = `openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /a:
    get:
      responses:
        200: {description: ok}
        default: {description: err}
    parameters: null
components:
  schemas:
    A: {type: object, nullable: null, required: [a], additionalProperties: false, items: [{type: string}]}
`
	result, err := ParseWithOptions(WithBytes([]byte(spec)))
	require.NoError(t, err)
	assert.Empty(t, result.Errors)
	assert.Contains(t, result.Document.(*OAS3Document).Paths["/a"].Get.Responses.Codes, "200",
		"an integer status code key is kept")
}

// A document whose faults sit in a part its reader never uses still parses, with
// no ResolveRefs needed to get it.
func TestWrongTypedValueDoesNotHideTheOperations(t *testing.T) {
	const spec = `{"swagger":"2.0","info":{"title":"Pets","version":"1"},
"paths":{"/pets":{"get":{"operationId":"listPets","responses":{"200":{"description":"ok","schema":{"$ref":"#/definitions/Pet"}}}}}},
"definitions":{"Pet":{"type":"object","required":"name","properties":{"name":{"type":"string"}}}}}`
	result, err := ParseWithOptions(WithBytes([]byte(spec)))
	require.NoError(t, err)
	assert.Equal(t, []string{"definitions.Pet.required"}, faultPathsOf(t, result.Errors))
	assert.Equal(t, "listPets", result.Document.(*OAS2Document).Paths["/pets"].Get.OperationID)
}
