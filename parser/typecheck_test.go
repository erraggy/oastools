package parser

import (
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"testing"
	"time"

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

// A wrong-typed value gets the same verdict from a parse of YAML or JSON, with
// reference resolution off or on: an error at its path and an empty field, with
// the rest of the document returned.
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
		"9223372036854774784":  strconv.IntSize == 32,
		"9223372036854775808":  true,
		"-9223372036854775808": strconv.IntSize == 32,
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

// A map whose only entry has the wrong type is not also reported as empty, and an
// object whose $ref has the wrong type is not held to the rules for one written in
// place. A fault beside what is missing hides nothing.
func TestFaultIsTheOnlyErrorAboutWhatItLeavesBehind(t *testing.T) {
	const (
		ok   = `responses: {"200": {description: ok}}`
		oas2 = `swagger: "2.0"`
		oas3 = `openapi: 3.0.3`
	)
	for _, tt := range []struct {
		name, version, operation string
		// missing is the field a second error calls missing, or empty for no such error.
		missing string
	}{
		{"request body content entry", oas3, `{requestBody: {content: {a/b: 5}}, ` + ok + `}`, ""},
		{"request body content", oas3, `{requestBody: {content: 5}, ` + ok + `}`, ""},
		{"request body $ref", oas3, `{requestBody: {$ref: 5}, ` + ok + `}`, ""},
		{"parameter $ref", oas3, `{parameters: [{$ref: 5}], ` + ok + `}`, ""},
		{"OAS 2.0 parameter $ref", oas2, `{parameters: [{$ref: 5}], ` + ok + `}`, ""},
		{"only response", oas3, `{responses: {"200": 5}}`, ""},
		{"only OAS 2.0 response", oas2, `{responses: {default: 5}}`, ""},
		{"request body description", oas3, `{requestBody: {description: 5}, ` + ok + `}`, "requestBody.content"},
		{"parameter name", oas3, `{parameters: [{name: 5}], ` + ok + `}`, "parameters[0].in"},
		{"another parameter's $ref", oas3, `{parameters: [{$ref: 5}, {in: query}], ` + ok + `}`, "parameters[1].name"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			result := parseSpec(t, tt.version+`
info: {title: T, version: "1"}
paths: {/a: {post: `+tt.operation+`}}
`)
			require.Len(t, faultPathsOf(t, result.Errors), 1)
			if tt.missing == "" {
				assert.Len(t, result.Errors, 1, "%v", result.Errors)
				return
			}
			require.Len(t, result.Errors, 2, "%v", result.Errors)
			assert.Contains(t, errors.Join(result.Errors...).Error(), "missing required field 'paths./a.post."+tt.missing+"'")
		})
	}
}

func parseSpec(t *testing.T, spec string) *ParseResult {
	t.Helper()
	result, err := ParseWithOptions(WithBytes([]byte(spec)))
	require.NoError(t, err)
	return result
}

func TestFaultsComeBackInOrder(t *testing.T) {
	var spec strings.Builder
	spec.WriteString(`openapi: 3.1.0
info: {title: T, version: "1"}
paths: {}
components:
  schemas:
`)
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

// A key is read as the text the document wrote, as the typed YAML decode reads
// it, even when the document also has a fault.
func TestYAMLKeysKeepTheirSpellingBesideAFault(t *testing.T) {
	result, err := ParseWithOptions(WithBytes([]byte(`openapi: 3.1.0
info: {title: 5, version: "1"}
paths: {}
components:
  schemas:
    A:
      properties:
        1.10: {type: string}
        2024-01-01: {type: string}
        0x1F: {type: string}
        1: {type: string}
        1.0: {type: integer}
`)))
	require.NoError(t, err)
	assert.Equal(t, []string{"info.title"}, faultPathsOf(t, result.Errors))
	props := result.Document.(*OAS3Document).Components.Schemas["A"].Properties
	for _, key := range []string{"1.10", "2024-01-01", "0x1F", "1", "1.0"} {
		assert.Contains(t, props, key)
	}
	assert.Len(t, props, 5)
}

// A date written without quotes is the text of a string in YAML 1.2, so it is no
// fault in a string field.
func TestUnquotedDateIsAString(t *testing.T) {
	result, err := ParseWithOptions(WithBytes([]byte(`openapi: 3.1.0
info: {title: T, version: 2024-01-01, description: 2021-01-01}
paths: {}
`)))
	require.NoError(t, err)
	assert.Empty(t, result.Errors)
	info := result.Document.(*OAS3Document).Info
	assert.Equal(t, "2024-01-01", info.Version)
	assert.Equal(t, "2021-01-01", info.Description)
}

// One fault in a schema that references share is reported once, however many
// places resolving the references inlines it.
func TestFaultInSharedSchemaIsReportedOnce(t *testing.T) {
	const spec = `openapi: 3.1.0
info: {title: T, version: "1"}
paths: {}
components:
  schemas:
    Shared: {title: 5}
    Left: {properties: {a: {$ref: "#/components/schemas/Shared"}, b: {$ref: "#/components/schemas/Shared"}}}
    Right: {properties: {a: {$ref: "#/components/schemas/Left"}, b: {$ref: "#/components/schemas/Left"}}}
`
	for _, resolve := range []bool{false, true} {
		result, err := ParseWithOptions(WithBytes([]byte(spec)), WithResolveRefs(resolve))
		require.NoError(t, err)
		assert.Equal(t, []string{"components.schemas.Shared.title"}, faultPathsOf(t, result.Errors), "resolve=%v", resolve)
	}
}

// An integral number written with a decimal point fills an integer field in
// every decoder.
func TestIntegralFloatFillsAnIntegerFieldInJSON(t *testing.T) {
	const spec = `{"openapi":"3.1.0","info":{"title":"t","version":"1"},"paths":{},
"components":{"schemas":{"A":{"maxLength":3.0,"minLength":1e1}}}}`
	for _, resolve := range []bool{false, true} {
		result, err := ParseWithOptions(WithBytes([]byte(spec)), WithResolveRefs(resolve))
		require.NoError(t, err, "resolve=%v", resolve)
		assert.Empty(t, result.Errors)
		a := result.Document.(*OAS3Document).Components.Schemas["A"]
		require.NotNil(t, a.MaxLength)
		assert.Equal(t, 3, *a.MaxLength)
		assert.Equal(t, 10, *a.MinLength)
	}
}

// A YAML spelling that resolves to null is still the name of a mapping key.
func TestNullYAMLMappingKeysKeepTheirSpelling(t *testing.T) {
	const spec = `openapi: 3.1.0
info: {title: T, version: "1"}
paths: {}
components:
  schemas:
    Null:
      properties:
        null: {type: string}
        NULL: {type: number}
        ~: {type: boolean}
        1: {type: integer}
`
	for _, resolve := range []bool{false, true} {
		result, err := ParseWithOptions(WithBytes([]byte(spec)), WithResolveRefs(resolve))
		require.NoError(t, err)
		assert.Empty(t, result.Errors, "resolve=%v", resolve)
		schemas := result.Document.(*OAS3Document).Components.Schemas
		require.Contains(t, schemas, "Null")
		props := schemas["Null"].Properties
		assert.Len(t, props, 4)
		for _, key := range []string{"null", "NULL", "~", "1"} {
			assert.Contains(t, props, key)
		}
	}
}

func TestParseRejectsAnEmptyYAMLMappingKey(t *testing.T) {
	const spec = `openapi: 3.1.0
info: {title: T, version: "1"}
paths: {}
components:
  schemas:
    A:
      properties:
        !!null "": {type: string}
`
	_, err := ParseWithOptions(WithBytes([]byte(spec)))
	require.ErrorContains(t, err, "empty YAML mapping key at line 8, column 9")
}

// A date in a field that holds any value keeps the meaning it has always had, with
// and without an unquoted status code elsewhere in the document.
func TestDateInAnyFieldDoesNotDependOnOtherKeys(t *testing.T) {
	for _, extra := range []string{"", "\npaths:\n  /a:\n    get:\n      responses:\n        200: {description: ok}"} {
		spec := "openapi: 3.1.0\ninfo: {title: T, version: \"1\"}\ncomponents:\n  schemas:\n    D: {example: 2021-01-01}" + extra
		if extra == "" {
			spec += "\npaths: {}"
		}
		for _, resolve := range []bool{false, true} {
			result, err := ParseWithOptions(WithBytes([]byte(spec)), WithResolveRefs(resolve))
			require.NoError(t, err)
			example := result.Document.(*OAS3Document).Components.Schemas["D"].Example
			assert.IsType(t, time.Time{}, example, "resolve=%v extra=%q", resolve, extra)
		}
	}
}

// encoding/json matches a field name ignoring case and no other decoder does, so
// a key spelled in another case is a key the specification does not define: it
// is kept as written and sets no field, in both formats.
func TestKeySpelledInAnotherCaseIsNotTheField(t *testing.T) {
	for format, spec := range map[string]string{
		"json": `{"openapi":"3.1.0","info":{"title":"t","version":"1"},"paths":{},"components":{"schemas":{"A":{"MaxLength":"x","minLength":1}}}}`,
		"yaml": `
openapi: 3.1.0
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    A: {MaxLength: x, minLength: 1}
`,
	} {
		t.Run(format, func(t *testing.T) {
			result, doc := parseOAS3(t, spec)
			assert.Empty(t, result.Errors)
			schema := doc.Components.Schemas["A"]
			assert.Nil(t, schema.MaxLength)
			require.NotNil(t, schema.MinLength)
			assert.Equal(t, 1, *schema.MinLength)
			assert.Equal(t, map[string]any{"MaxLength": "x"}, schema.Extra)
		})
	}
}

// Only the dates a fault names are read as text: a date in a field that holds any
// value is the same with and without resolution and without a date elsewhere.
func TestOnlyDatesInStringFieldsAreReadAsText(t *testing.T) {
	const spec = `openapi: 3.1.0
info: {title: T, version: 2024-01-01}
paths: {}
components:
  schemas:
    D: {example: 2021-01-01}
`
	for _, resolve := range []bool{false, true} {
		result, err := ParseWithOptions(WithBytes([]byte(spec)), WithResolveRefs(resolve))
		require.NoError(t, err)
		doc := result.Document.(*OAS3Document)
		assert.Equal(t, "2024-01-01", doc.Info.Version, "resolve=%v", resolve)
		assert.IsType(t, time.Time{}, doc.Components.Schemas["D"].Example, "resolve=%v", resolve)
	}
}

// Whatever tag a key carries, it is read as its text and the document can be
// written back out.
func TestKeyWithAnUnusualTagIsReadAsText(t *testing.T) {
	result, err := ParseWithOptions(WithBytes([]byte(`openapi: 3.1.0
info: {title: T, version: "1"}
paths: {}
x-k:
  !!binary aGk=: b
`)))
	require.NoError(t, err)
	_, err = json.Marshal(result.Data)
	assert.NoError(t, err)
}

// A date reached through an alias or a `<<` merge is read as text too, and one that
// still cannot be is reported, not dropped without a word.
func TestDateThroughAliasOrMergeIsText(t *testing.T) {
	for name, spec := range map[string]string{
		"alias": `openapi: 3.1.0
x-d: &d 2024-01-01
info: {title: T, version: *d}
paths: {}
`,
		"merge": `openapi: 3.1.0
x-base: &base {version: 2024-01-01}
info: {<<: *base, title: T}
paths: {}
`,
		"merge list": `openapi: 3.1.0
x-a: &a {title: T}
x-b: &b {version: 2024-01-01}
info: {<<: [*a, *b]}
paths: {}
`,
	} {
		for _, resolve := range []bool{false, true} {
			result, err := ParseWithOptions(WithBytes([]byte(spec)), WithResolveRefs(resolve))
			require.NoError(t, err, name)
			assert.Equal(t, "2024-01-01", result.Document.(*OAS3Document).Info.Version, "%s resolve=%v", name, resolve)
			assert.Empty(t, result.Errors, "%s resolve=%v", name, resolve)
		}
	}
}
