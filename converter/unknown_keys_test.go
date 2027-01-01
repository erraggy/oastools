package converter

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/erraggy/oastools/internal/docpath"
	"github.com/erraggy/oastools/parser"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v4"
)

// writtenBothWays returns the converted document as YAML and as JSON.
func writtenBothWays(t *testing.T, doc any) (asYAML, asJSON string) {
	t.Helper()
	var yamlBytes []byte
	require.NotPanics(t, func() {
		var err error
		yamlBytes, err = yaml.Marshal(doc)
		require.NoError(t, err)
	})
	jsonBytes, err := json.Marshal(doc)
	require.NoError(t, err)
	return string(yamlBytes), string(jsonBytes)
}

// A key the source object's type has no field for is carried across as an
// unknown key. One the target object does have a field for cannot be: it is
// left out with a warning, and the converted field is what the output holds.
func TestKeyTheTargetDefinesIsLeftOut(t *testing.T) {
	const advice = "Remove the key, or rename it to an 'x-' extension to have it carried"
	tests := []struct {
		name   string
		spec   string
		target string
		// issues maps each expected issue's path to its whole message.
		issues map[string]string
		// kept is text both written forms hold, and gone is text neither does.
		kept, gone []string
	}{
		{
			name: "OAS 3 root securityDefinitions",
			spec: `
openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
security: [{real: []}]
components:
  securitySchemes:
    real: {type: apiKey, name: k, in: header}
securityDefinitions:
  ghost: {type: basic}
`,
			target: "2.0",
			issues: map[string]string{
				"securityDefinitions": "Key 'securityDefinitions' is left out: it is no field of an OAS 3.0.3 document, and would be read as a field of the OAS 2.0 document it becomes",
			},
			kept: []string{"real", "apiKey"},
			gone: []string{"ghost"},
		},
		{
			name: "OAS 3 root keys of every OAS 2.0 kind",
			spec: `
openapi: 3.1.0
info: {title: t, version: "1"}
servers:
  - url: https://real.example.com/v1
components:
  schemas:
    Real: {type: string}
host: ghost.example.com
basePath: /ghost
schemes: [ghost]
consumes: [text/ghost]
produces: [text/ghost]
definitions:
  Ghost: {type: integer}
parameters:
  ghost: {name: ghost, in: query, type: string}
responses:
  ghost: {description: ghost}
paths: {}
`,
			target: "2.0",
			issues: map[string]string{
				"host":        "Key 'host' is left out: it is no field of an OAS 3.1.0 document, and would be read as a field of the OAS 2.0 document it becomes",
				"basePath":    "Key 'basePath' is left out: it is no field of an OAS 3.1.0 document, and would be read as a field of the OAS 2.0 document it becomes",
				"schemes":     "Key 'schemes' is left out: it is no field of an OAS 3.1.0 document, and would be read as a field of the OAS 2.0 document it becomes",
				"consumes":    "Key 'consumes' is left out: it is no field of an OAS 3.1.0 document, and would be read as a field of the OAS 2.0 document it becomes",
				"produces":    "Key 'produces' is left out: it is no field of an OAS 3.1.0 document, and would be read as a field of the OAS 2.0 document it becomes",
				"definitions": "Key 'definitions' is left out: it is no field of an OAS 3.1.0 document, and would be read as a field of the OAS 2.0 document it becomes",
				"parameters":  "Key 'parameters' is left out: it is no field of an OAS 3.1.0 document, and would be read as a field of the OAS 2.0 document it becomes",
				"responses":   "Key 'responses' is left out: it is no field of an OAS 3.1.0 document, and would be read as a field of the OAS 2.0 document it becomes",
			},
			kept: []string{"real.example.com", "/v1", "Real"},
			gone: []string{"ghost", "Ghost"},
		},
		{
			name: "OAS 2.0 root keys of every OAS 3 kind",
			spec: `
swagger: "2.0"
info: {title: t, version: "1"}
host: real.example.com
definitions:
  Real: {type: string}
components:
  schemas:
    Ghost: {type: integer}
servers:
  - url: https://ghost.example.com
webhooks:
  ghost: {}
jsonSchemaDialect: https://ghost.example.com/dialect
$self: https://ghost.example.com/self
paths: {}
`,
			target: "3.2.0",
			issues: map[string]string{
				"components":        "Key 'components' is left out: it is no field of an OAS 2.0 document, and would be read as a field of the OAS 3.2.0 document it becomes",
				"servers":           "Key 'servers' is left out: it is no field of an OAS 2.0 document, and would be read as a field of the OAS 3.2.0 document it becomes",
				"webhooks":          "Key 'webhooks' is left out: it is no field of an OAS 2.0 document, and would be read as a field of the OAS 3.2.0 document it becomes",
				"jsonSchemaDialect": "Key 'jsonSchemaDialect' is left out: it is no field of an OAS 2.0 document, and would be read as a field of the OAS 3.2.0 document it becomes",
				"$self":             "Key '$self' is left out: it is no field of an OAS 2.0 document, and would be read as a field of the OAS 3.2.0 document it becomes",
			},
			kept: []string{"real.example.com", "Real"},
			gone: []string{"ghost", "Ghost"},
		},
		{
			name: "keys spelled in another letter case",
			spec: `
openapi: 3.0.3
info: {title: t, version: "1"}
servers:
  - url: https://real.example.com/v1
Host: ghost.example.com
BASEPATH: /ghost
paths:
  /a:
    post:
      requestBody:
        IN: ghost
        content:
          application/json:
            schema: {type: object}
      responses:
        "200": {description: ok}
`,
			target: "2.0",
			issues: map[string]string{
				"Host":                         "Key 'Host' is left out: it is no field of an OAS 3.0.3 document, and would be read as a field of the OAS 2.0 document it becomes",
				"BASEPATH":                     "Key 'BASEPATH' is left out: it is no field of an OAS 3.0.3 document, and would be read as a field of the OAS 2.0 document it becomes",
				"paths./a.post.requestBody.IN": "Key 'IN' is left out: it is no field of an OAS 3.0.3 Request Body Object, and would be read as a field of the body parameter it becomes",
			},
			kept: []string{"real.example.com", "/v1"},
			gone: []string{"ghost"},
		},
		{
			name: "OAS 2.0 items object",
			spec: `
swagger: "2.0"
info: {title: t, version: "1"}
paths:
  /a:
    get:
      parameters:
        - name: q
          in: query
          type: array
          items:
            type: string
            description: ghost
            properties:
              ghost: {type: string}
      responses:
        "200":
          description: ok
          headers:
            X-A:
              type: array
              items:
                type: integer
                example: ghost
`,
			target: "3.0.3",
			issues: map[string]string{
				"paths./a.get.parameters[0].items.description":         "Key 'description' is left out: it is no field of an OAS 2.0 Items Object, and would be read as a field of the Schema Object it becomes",
				"paths./a.get.parameters[0].items.properties":          "Key 'properties' is left out: it is no field of an OAS 2.0 Items Object, and would be read as a field of the Schema Object it becomes",
				"paths./a.get.responses.200.headers.X-A.items.example": "Key 'example' is left out: it is no field of an OAS 2.0 Items Object, and would be read as a field of the Schema Object it becomes",
			},
			kept: []string{"string", "integer"},
			gone: []string{"ghost"},
		},
		{
			name: "OAS 2.0 form parameter",
			spec: `
swagger: "2.0"
info: {title: t, version: "1"}
paths:
  /a:
    post:
      consumes: [application/x-www-form-urlencoded]
      parameters:
        - name: f
          in: formData
          type: string
          title: ghost
          readOnly: true
          x-kept: carried
      responses:
        "200": {description: ok}
`,
			target: "3.0.3",
			issues: map[string]string{
				"paths./a.post.requestBody.properties.f.title":    "Key 'title' is left out: it is no field of an OAS 2.0 formData parameter, and would be read as a field of the Schema Object it becomes",
				"paths./a.post.requestBody.properties.f.readOnly": "Key 'readOnly' is left out: it is no field of an OAS 2.0 formData parameter, and would be read as a field of the Schema Object it becomes",
			},
			kept: []string{"x-kept", "carried"},
			gone: []string{"ghost", "readOnly"},
		},
		{
			name: "OAS 2.0 form parameter reference with a key beside it",
			spec: `
swagger: "2.0"
info: {title: t, version: "1"}
parameters:
  Form: {name: f, in: formData, type: string}
paths:
  /a:
    post:
      consumes: [application/x-www-form-urlencoded]
      parameters:
        - $ref: '#/parameters/Form'
          title: ghost
          x-kept: carried
      responses:
        "200": {description: ok}
`,
			target: "3.0.3",
			issues: map[string]string{
				"paths./a.post.requestBody.properties.f.title": "Key 'title' is left out: it is no field of an OAS 2.0 formData parameter, and would be read as a field of the Schema Object it becomes",
			},
			kept: []string{"x-kept", "carried"},
			gone: []string{"ghost"},
		},
		{
			name: "OAS 3 request body",
			spec: `
openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /a:
    post:
      requestBody:
        name: ghost
        in: query
        type: ghost
        collectionFormat: ghost
        x-kept: carried
        content:
          application/json:
            schema: {type: object}
      responses:
        "200": {description: ok}
`,
			target: "2.0",
			issues: map[string]string{
				"paths./a.post.requestBody.name":             "Key 'name' is left out: it is no field of an OAS 3.0.3 Request Body Object, and would be read as a field of the body parameter it becomes",
				"paths./a.post.requestBody.in":               "Key 'in' is left out: it is no field of an OAS 3.0.3 Request Body Object, and would be read as a field of the body parameter it becomes",
				"paths./a.post.requestBody.type":             "Key 'type' is left out: it is no field of an OAS 3.0.3 Request Body Object, and would be read as a field of the body parameter it becomes",
				"paths./a.post.requestBody.collectionFormat": "Key 'collectionFormat' is left out: it is no field of an OAS 3.0.3 Request Body Object, and would be read as a field of the body parameter it becomes",
			},
			kept: []string{`body`, "x-kept", "carried"},
			gone: []string{"ghost"},
		},
		{
			name: "OAS 3 request body component and a reference with a key beside it",
			spec: `
openapi: 3.0.3
info: {title: t, version: "1"}
components:
  requestBodies:
    Body:
      in: ghost
      content:
        application/json:
          schema: {type: object}
    Alias:
      $ref: '#/components/requestBodies/Body'
      type: ghost
paths:
  /a:
    post:
      requestBody:
        $ref: '#/components/requestBodies/Body'
        name: ghost
        x-kept: carried
      responses:
        "200": {description: ok}
`,
			target: "2.0",
			issues: map[string]string{
				"components.requestBodies.Body.in": "Key 'in' is left out: it is no field of an OAS 3.0.3 Request Body Object, and would be read as a field of the body parameter it becomes",
				// An alias is written as a copy of its target, whose key is not written at the alias.
				"components.requestBodies.Alias":      "Key 'in' of the request body referenced here is left out of the copy written for it: it is no field of an OAS 3.0.3 Request Body Object, and would be read as a field of the body parameter it becomes",
				"components.requestBodies.Alias.type": "Key 'type' is left out: it is no field of an OAS 3.0.3 Request Body Object, and would be read as a field of the body parameter it becomes",
				"paths./a.post.requestBody.name":      "Key 'name' is left out: it is no field of an OAS 3.0.3 Request Body Object, and would be read as a field of the body parameter it becomes",
			},
			kept: []string{"x-kept", "carried"},
			gone: []string{"ghost"},
		},
		{
			name: "OAS 3 reference to another operation's request body",
			spec: `
openapi: 3.1.0
info: {title: t, version: "1"}
paths:
  /a:
    post:
      requestBody:
        in: ghost
        content:
          application/json:
            schema: {type: object}
      responses:
        "200": {description: ok}
  /b:
    post:
      requestBody:
        $ref: '#/paths/~1a/post/requestBody'
        name: ghost
      responses:
        "200": {description: ok}
`,
			target: "2.0",
			issues: map[string]string{
				"paths./a.post.requestBody.in":   "Key 'in' is left out: it is no field of an OAS 3.1.0 Request Body Object, and would be read as a field of the body parameter it becomes",
				"paths./b.post.requestBody":      "Key 'in' of the request body referenced here is left out of the copy written for it: it is no field of an OAS 3.1.0 Request Body Object, and would be read as a field of the body parameter it becomes",
				"paths./b.post.requestBody.name": "Key 'name' is left out: it is no field of an OAS 3.1.0 Request Body Object, and would be read as a field of the body parameter it becomes",
			},
			kept: []string{"object"},
			gone: []string{"ghost"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := convertSpecText(t, tt.spec, tt.target)
			for path, message := range tt.issues {
				want := ConversionIssue{Path: path, Message: message, Severity: SeverityWarning, Context: advice}
				found := 0
				for _, issue := range issuesAt(res, path) {
					if strings.Contains(issue.Message, " is left out") {
						issue.Line, issue.Column, issue.File = 0, 0, ""
						assert.Equal(t, want, issue)
						found++
					}
				}
				assert.Equal(t, 1, found, path)
			}
			left := 0
			for _, issue := range res.Issues {
				if strings.Contains(issue.Message, " is left out") {
					left++
				}
			}
			assert.Equal(t, len(tt.issues), left, "keys reported as left out")

			asYAML, asJSON := writtenBothWays(t, res.Document)
			for _, text := range []string{asYAML, asJSON} {
				for _, kept := range tt.kept {
					assert.Contains(t, text, kept)
				}
				for _, gone := range tt.gone {
					assert.NotContains(t, text, gone)
				}
			}
		})
	}
}

// An unknown key the target has no field for either is still carried, and a
// document with none is reported nothing.
func TestKeyTheTargetLacksIsCarried(t *testing.T) {
	res := convertSpecText(t, `
swagger: "2.0"
info: {title: t, version: "1"}
unknown-root: carried-root
paths:
  /a:
    get:
      parameters:
        - name: q
          in: query
          type: array
          items:
            type: string
            unknown-items: carried-items
      responses:
        "200": {description: ok}
`, "3.0.3")
	for _, issue := range res.Issues {
		assert.NotContains(t, issue.Message, "is left out")
	}
	asYAML, asJSON := writtenBothWays(t, res.Document)
	for _, text := range []string{asYAML, asJSON} {
		assert.Contains(t, text, "carried-root")
		assert.Contains(t, text, "carried-items")
	}
}

// fieldKeys returns the key of every field of the struct v points to that is
// written under a name of its own.
func fieldKeys(v any) []string {
	var keys []string
	typ := reflect.TypeOf(v).Elem()
	for i := range typ.NumField() {
		name, _, _ := strings.Cut(typ.Field(i).Tag.Get("json"), ",")
		if name != "" && name != "-" {
			keys = append(keys, name)
		}
	}
	return keys
}

// Every key a target object has a field for is tried at each place a conversion
// moves unknown keys to an object of another type, so a field added to the
// parser is covered without a case of its own. A key the source object has a
// field for as well is no unknown key, and the parser may refuse it written a
// second time or with this value: that document is skipped.
func TestNoTargetFieldKeyReachesTheWriter(t *testing.T) {
	places := []struct {
		name   string
		target string
		keys   []string
		// spec holds one %s, where the key is written with the value 'ghost'.
		spec string
	}{
		{
			name: "OAS 2.0 root", target: "3.2.0", keys: fieldKeys(&parser.OAS3Document{}),
			spec: `
swagger: "2.0"
info: {title: t, version: "1"}
paths: {}
%s: ghost
`,
		},
		{
			name: "OAS 3 root", target: "2.0", keys: fieldKeys(&parser.OAS2Document{}),
			spec: `
openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
%s: ghost
`,
		},
		{
			name: "OAS 2.0 items", target: "3.1.0", keys: fieldKeys(&parser.Schema{}),
			spec: `
swagger: "2.0"
info: {title: t, version: "1"}
paths:
  /a:
    get:
      parameters:
        - name: q
          in: query
          type: array
          items:
            type: string
            %s: ghost
      responses:
        "200": {description: ok}
`,
		},
		{
			name: "OAS 2.0 form parameter", target: "3.1.0", keys: fieldKeys(&parser.Schema{}),
			spec: `
swagger: "2.0"
info: {title: t, version: "1"}
paths:
  /a:
    post:
      consumes: [application/x-www-form-urlencoded]
      parameters:
        - name: f
          in: formData
          type: string
          %s: ghost
      responses:
        "200": {description: ok}
`,
		},
		{
			// No key reaches this one today: a Parameter has every field a Request
			// Body Object has.
			name: "OAS 2.0 body parameter", target: "3.1.0", keys: fieldKeys(&parser.RequestBody{}),
			spec: `
swagger: "2.0"
info: {title: t, version: "1"}
paths:
  /a:
    post:
      parameters:
        - name: body
          in: body
          schema: {type: object}
          %s: ghost
      responses:
        "200": {description: ok}
`,
		},
		{
			name: "OAS 3 request body component", target: "2.0", keys: fieldKeys(&parser.Parameter{}),
			spec: `
openapi: 3.0.3
info: {title: t, version: "1"}
components:
  requestBodies:
    Body:
      content:
        application/json:
          schema: {type: object}
      %s: ghost
paths: {}
`,
		},
		{
			name: "OAS 3 request body alias", target: "2.0", keys: fieldKeys(&parser.Parameter{}),
			spec: `
openapi: 3.0.3
info: {title: t, version: "1"}
components:
  requestBodies:
    Body:
      content:
        application/json:
          schema: {type: object}
    Alias:
      $ref: '#/components/requestBodies/Body'
      %s: ghost
paths: {}
`,
		},
		{
			name: "OAS 3 request body reference", target: "2.0", keys: fieldKeys(&parser.Parameter{}),
			spec: `
openapi: 3.0.3
info: {title: t, version: "1"}
components:
  requestBodies:
    Body:
      content:
        application/json:
          schema: {type: object}
paths:
  /a:
    post:
      requestBody:
        $ref: '#/components/requestBodies/Body'
        %s: ghost
      responses:
        "200": {description: ok}
`,
		},
		{
			name: "OAS 3 request body", target: "2.0", keys: fieldKeys(&parser.Parameter{}),
			spec: `
openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /a:
    post:
      requestBody:
        content:
          application/json:
            schema: {type: object}
        %s: ghost
      responses:
        "200": {description: ok}
`,
		},
	}
	for _, place := range places {
		t.Run(place.name, func(t *testing.T) {
			require.NotEmpty(t, place.keys)
			tried := 0
			for _, key := range place.keys {
				spec := fmt.Sprintf(place.spec, `"`+key+`"`)
				parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(spec)))
				if err != nil || len(parsed.Errors) > 0 {
					continue
				}
				res, err := ConvertWithOptions(WithParsed(*parsed), WithTargetVersion(place.target))
				require.NoError(t, err, key)
				asYAML, asJSON := writtenBothWays(t, res.Document)
				tried++
				// A key both types have a field for is converted, and may arrive.
				assert.Equal(t, strings.Contains(asJSON, "ghost"), strings.Contains(asYAML, "ghost"), key)
			}
			assert.Positive(t, tried, "documents converted")
		})
	}
}

// The parser has fields for what an operation and a response hold in every version. One
// the source version does not define is not converted, so it is reported (#885).
func TestFieldOfTheOtherVersionIsReported(t *testing.T) {
	const oas2, oas3 = `
swagger: "2.0"
info: {title: t, version: "1"}
host: api.example.com
schemes: [https]
`, `
openapi: 3.0.3
info: {title: t, version: "1"}
`
	leftOut := func(key, object string) string {
		return "Key '" + key + "' is left out: it is no field of an OAS " + object + " Object"
	}
	for _, tt := range []struct {
		name, spec, target string
		want               map[string]string
	}{
		{"an OAS 2.0 operation", oas2 + `
paths:
  /a:
    post:
      requestBody: {content: {application/json: {schema: {type: string}}}}
      callbacks: {done: {"{$request.query.u}": {post: {responses: {"200": {description: ok}}}}}}
      servers: [{url: https://other.example.com}]
      responses:
        "200":
          description: ok
          summary: s
          content: {application/json: {schema: {type: integer}}}
          links: {next: {operationId: n}}
        default: {description: d, content: {application/json: {}}}
`, "3.0.3", map[string]string{
			"paths./a.post.requestBody":               leftOut("requestBody", "2.0 Operation"),
			"paths./a.post.callbacks":                 leftOut("callbacks", "2.0 Operation"),
			"paths./a.post.servers":                   leftOut("servers", "2.0 Operation"),
			"paths./a.post.responses.200.content":     leftOut("content", "2.0 Response"),
			"paths./a.post.responses.200.links":       leftOut("links", "2.0 Response"),
			"paths./a.post.responses.200.summary":     leftOut("summary", "2.0 Response"),
			"paths./a.post.responses.default.content": leftOut("content", "2.0 Response"),
		}},
		{"a callback by reference", oas2 + `
paths:
  /a:
    post:
      callbacks: {done: {$ref: "#/components/callbacks/Done"}}
      responses: {"200": {description: ok}}
`, "3.1.0", map[string]string{"paths./a.post.callbacks": leftOut("callbacks", "2.0 Operation")}},
		{"an OAS 3.x operation", oas3 + `
paths:
  /a:
    post:
      schemes: [https]
      consumes: [application/json]
      produces: []
      responses:
        "200":
          description: ok
          schema: {type: integer}
          examples: {application/json: 1}
`, "2.0", map[string]string{
			"paths./a.post.schemes":                leftOut("schemes", "3.0.3 Operation"),
			"paths./a.post.consumes":               leftOut("consumes", "3.0.3 Operation"),
			"paths./a.post.produces":               leftOut("produces", "3.0.3 Operation"),
			"paths./a.post.responses.200.schema":   leftOut("schema", "3.0.3 Response"),
			"paths./a.post.responses.200.examples": leftOut("examples", "3.0.3 Response"),
		}},
		{"component responses", oas3 + `
paths: {}
components:
  responses:
    Bad: {description: bad, schema: {type: string}}
`, "2.0", map[string]string{"components.responses.Bad.schema": leftOut("schema", "3.0.3 Response")}},
		{"what stands beside a $ref is ignored at both versions", oas3 + `
paths:
  /a:
    get: {responses: {"400": {$ref: "#/components/responses/Bad", schema: {type: string}}}}
components:
  responses:
    Bad: {description: bad}
`, "2.0", map[string]string{}},
		{"the fields of OAS 2.0 itself", oas2 + `
paths:
  /a:
    post:
      consumes: [application/json]
      produces: [application/json]
      schemes: [http]
      parameters: [{name: b, in: body, schema: {type: string}}]
      responses: {"200": {description: ok, schema: {type: integer}}}
`, "3.0.3", map[string]string{}},
		{"the fields of OAS 3.x itself", oas3 + `
paths:
  /a:
    post:
      servers: [{url: https://api.example.com}]
      requestBody: {content: {application/json: {schema: {type: string}}}}
      responses: {"200": {description: ok, content: {application/json: {schema: {type: integer}}}}}
`, "2.0", map[string]string{}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			parsed, err := parser.New().ParseBytes([]byte(tt.spec))
			require.NoError(t, err)
			result, err := New().ConvertParsed(*parsed, tt.target)
			require.NoError(t, err)
			found := map[string]string{}
			for _, issue := range result.Issues {
				if strings.Contains(issue.Message, "is left out") {
					assert.Equal(t, SeverityWarning, issue.Severity, issue.Path)
					assert.NotContains(t, found, issue.Path, "reported twice")
					found[issue.Path] = issue.Message
				}
			}
			assert.Equal(t, tt.want, found)
		})
	}
}

// Every object with an extension passes through the check, so one that leaves
// nothing out must cost no allocation.
func TestLeaveOutTargetFieldsAllocatesNothingForExtensions(t *testing.T) {
	c := New()
	result := &ConversionResult{}
	extra := map[string]any{"x-a": 1, "x-b": 2, "x-description": 3}
	path := docpath.RouteOf("path")
	allocs := testing.AllocsPerRun(100, func() {
		c.leaveOutTargetFields(extra, parser.Declares[parser.Schema], result, path, "a source", "the target")
	})
	assert.Zero(t, allocs)
	assert.Empty(t, result.Issues)
	assert.Len(t, extra, 3)
}
