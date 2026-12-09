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

// A fault leaves its field empty, and the empty field is not also reported as
// missing: the fault already says why.
func TestFaultedFieldIsNotAlsoReportedMissing(t *testing.T) {
	result, err := ParseWithOptions(WithBytes([]byte(wrongTypedSpec)))
	require.NoError(t, err)
	for _, e := range result.Errors {
		assert.NotContains(t, e.Error(), "missing required field 'info.title'")
	}

	absent, err := ParseWithOptions(WithBytes([]byte("openapi: 3.1.0\ninfo: {version: \"1\"}\npaths: {}\n")))
	require.NoError(t, err)
	require.NotEmpty(t, absent.Errors)
	assert.Contains(t, absent.Errors[0].Error(), "missing required field 'info.title'")
}

func TestIntegerBounds(t *testing.T) {
	spec := func(n string) []byte {
		return []byte(`{"openapi":"3.1.0","info":{"title":"t","version":"1"},"paths":{},"components":{"schemas":{"A":{"minLength":` + n + `}}}}`)
	}
	for n, wantFault := range map[string]bool{
		"3":                    false,
		"9223372036854774784":  false,
		"9223372036854775808":  true,
		"-9223372036854775808": false,
		"3.5":                  true,
	} {
		result, err := ParseWithOptions(WithBytes(spec(n)))
		require.NoError(t, err, n)
		assert.Equal(t, wantFault, len(faultPathsOf(t, result.Errors)) > 0, n)
		minLength := result.Document.(*OAS3Document).Components.Schemas["A"].MinLength
		if wantFault {
			assert.Nil(t, minLength, n)
		} else {
			assert.NotNil(t, minLength, n)
		}
	}
}

func TestServerVariableDefaultFaultIsReportedOnce(t *testing.T) {
	result, err := ParseWithOptions(WithBytes([]byte(`openapi: 3.0.3
info: {title: T, version: "1"}
servers:
  - url: https://{v}.example.com
    variables:
      v: {default: 5}
paths: {}
`)))
	require.NoError(t, err)
	assert.Equal(t, []string{"servers[0].variables.v.default"}, faultPathsOf(t, result.Errors))
}

// Two keys that read alike as strings cannot both be kept; the loss is reported.
func TestCollidingKeysAreReported(t *testing.T) {
	result, err := ParseWithOptions(WithBytes([]byte(`openapi: 3.1.0
info: {title: T, version: "1"}
paths: {}
components:
  schemas:
    A:
      title: 5
      properties:
        01: {type: string}
        "1": {type: integer}
`)))
	if err != nil {
		t.Skip("the YAML decoder refuses the duplicate before the check sees it: ", err)
	}
	var found bool
	for _, e := range result.Errors {
		found = found || strings.Contains(e.Error(), "duplicate key at 'components.schemas.A.properties.1'")
	}
	assert.True(t, found, "%v", result.Errors)
}

func TestFaultedRequiredIsNotAlsoReportedAsMissing(t *testing.T) {
	const spec = `openapi: 3.0.3
info: {title: T, version: "1"}
paths:
  /pets/{id}:
    get:
      parameters:
        - {name: id, in: path, required: "yes", schema: {type: string}}
      responses:
        "200": {description: ok}
`
	result, err := ParseWithOptions(WithBytes([]byte(spec)))
	require.NoError(t, err)
	require.Len(t, result.Errors, 1, "%v", result.Errors)
	assert.Contains(t, result.Errors[0].Error(), "parameters[0].required")

	explicit := parseSpec(t, `openapi: 3.0.3
info: {title: T, version: "1"}
paths:
  /pets/{id}:
    get:
      parameters:
        - {name: id, in: path, required: false, schema: {type: string}}
      responses:
        "200": {description: ok}
`)
	require.NotEmpty(t, explicit.Errors, "an explicit false is still reported")
}

func parseSpec(t *testing.T, spec string) *ParseResult {
	t.Helper()
	result, err := ParseWithOptions(WithBytes([]byte(spec)))
	require.NoError(t, err)
	return result
}

func TestFaultsComeBackInOrder(t *testing.T) {
	var spec strings.Builder
	spec.WriteString("openapi: 3.1.0\ninfo: {title: T, version: \"1\"}\npaths: {}\ncomponents:\n  schemas:\n")
	for _, name := range []string{"E", "B", "D", "A", "C"} {
		spec.WriteString("    " + name + ": {title: 5}\n")
	}
	for range 10 {
		result, err := ParseWithOptions(WithBytes([]byte(spec.String())))
		require.NoError(t, err)
		assert.Equal(t, []string{
			"components.schemas.A.title", "components.schemas.B.title", "components.schemas.C.title",
			"components.schemas.D.title", "components.schemas.E.title",
		}, faultPathsOf(t, result.Errors))
	}
}
