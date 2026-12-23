package validator

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/erraggy/oastools/parser"
)

// structurePosition is a place an object can be written. spec holds one %s for
// the object, and path is where a fault in it is reported.
type structurePosition struct {
	name, path, spec string
	// since is the first version that has the position, as "3.1".
	since string
}

// at returns the document with object written at the position.
func (p structurePosition) at(version, object string) string {
	header := "openapi: " + version
	if version == "2.0" {
		header = `swagger: "2.0"`
	}
	spec := header + "\ninfo: {title: t, version: \"1\"}\n" + fmt.Sprintf(p.spec, object)
	if !strings.Contains(spec, "\npaths:") {
		spec += "\npaths: {}\n"
	}
	return spec
}

func (p structurePosition) in(version string) bool { return version >= p.since }

var oas3Versions = []string{"3.0.3", "3.1.0", "3.2.0"}

var oas2ParameterPositions = []structurePosition{
	{name: "operation", path: "paths./a.get.parameters[0]", spec: `
paths:
  /a:
    get:
      parameters: [%s]
      responses: {"200": {description: ok}}
`},
	{name: "path item", path: "paths./a.parameters[0]", spec: `
paths:
  /a:
    parameters: [%s]
    get:
      responses: {"200": {description: ok}}
`},
	{name: "root parameters", path: "parameters.P", spec: `
parameters:
  P: %s
`},
}

var oas3ParameterPositions = []structurePosition{
	oas2ParameterPositions[0],
	oas2ParameterPositions[1],
	{name: "components.parameters", path: "components.parameters.P", spec: `
components:
  parameters:
    P: %s
`},
	{name: "callback operation", path: "paths./a.get.callbacks.c.https://h.post.parameters[0]", spec: `
paths:
  /a:
    get:
      responses: {"200": {description: ok}}
      callbacks:
        c:
          https://h:
            post:
              parameters: [%s]
              responses: {"200": {description: ok}}
`},
	{name: "callback path item", path: "paths./a.get.callbacks.c.https://h.parameters[0]", spec: `
paths:
  /a:
    get:
      responses: {"200": {description: ok}}
      callbacks:
        c:
          https://h:
            parameters: [%s]
            post:
              responses: {"200": {description: ok}}
`},
	{name: "components.callbacks", path: "components.callbacks.c.https://h.post.parameters[0]", spec: `
components:
  callbacks:
    c:
      https://h:
        post:
          parameters: [%s]
          responses: {"200": {description: ok}}
`},
	{name: "webhook operation", since: "3.1", path: "webhooks.w.post.parameters[0]", spec: `
webhooks:
  w:
    post:
      parameters: [%s]
      responses: {"200": {description: ok}}
`},
	{name: "webhook path item", since: "3.1", path: "webhooks.w.parameters[0]", spec: `
webhooks:
  w:
    parameters: [%s]
    post:
      responses: {"200": {description: ok}}
`},
	{name: "components.pathItems operation", since: "3.1", path: "components.pathItems.I.get.parameters[0]", spec: `
components:
  pathItems:
    I:
      get:
        parameters: [%s]
        responses: {"200": {description: ok}}
`},
	{name: "components.pathItems item", since: "3.1", path: "components.pathItems.I.parameters[0]", spec: `
components:
  pathItems:
    I:
      parameters: [%s]
      get:
        responses: {"200": {description: ok}}
`},
	{name: "additional operation", since: "3.2", path: "paths./a.additionalOperations.PURGE.parameters[0]", spec: `
paths:
  /a:
    additionalOperations:
      PURGE:
        parameters: [%s]
        responses: {"200": {description: ok}}
`},
}

var oas2ResponsePositions = []structurePosition{
	{name: "status code", path: "paths./a.get.responses.200", spec: `
paths:
  /a:
    get:
      responses: {"200": %s}
`},
	{name: "default", path: "paths./a.get.responses.default", spec: `
paths:
  /a:
    get:
      responses: {"200": {description: ok}, default: %s}
`},
	{name: "root responses", path: "responses.R", spec: `
responses:
  R: %s
`},
}

var oas3ResponsePositions = []structurePosition{
	oas2ResponsePositions[0],
	oas2ResponsePositions[1],
	{name: "components.responses", path: "components.responses.R", spec: `
components:
  responses:
    R: %s
`},
	{name: "callback", path: "paths./a.get.callbacks.c.https://h.post.responses.200", spec: `
paths:
  /a:
    get:
      responses: {"200": {description: ok}}
      callbacks:
        c:
          https://h:
            post:
              responses: {"200": %s}
`},
	{name: "webhook", since: "3.1", path: "webhooks.w.post.responses.200", spec: `
webhooks:
  w:
    post:
      responses: {"200": %s}
`},
	{name: "components.pathItems", since: "3.1", path: "components.pathItems.I.get.responses.200", spec: `
components:
  pathItems:
    I:
      get:
        responses: {"200": %s}
`},
}

// headerPositions returns the positions of a Header Object in each of the
// response positions, and with them the ones extra names.
func headerPositions(responses []structurePosition, extra ...structurePosition) []structurePosition {
	var positions []structurePosition
	for _, p := range responses {
		p.name = "response at " + p.name
		p.path += ".headers.X"
		p.spec = strings.Replace(p.spec, "%s", "{description: ok, headers: {X: %s}}", 1)
		positions = append(positions, p)
	}
	return append(positions, extra...)
}

var oas3HeaderPositions = headerPositions(oas3ResponsePositions,
	structurePosition{name: "components.headers", path: "components.headers.X", spec: `
components:
  headers:
    X: %s
`},
	structurePosition{name: "encoding", path: "paths./a.post.requestBody.content.multipart/form-data.encoding.f.headers.X", spec: `
paths:
  /a:
    post:
      requestBody:
        content:
          multipart/form-data:
            schema: {type: object}
            encoding: {f: {headers: {X: %s}}}
      responses: {"200": {description: ok}}
`},
	structurePosition{name: "encoding in components.requestBodies", path: "components.requestBodies.B.content.multipart/form-data.encoding.f.headers.X", spec: `
components:
  requestBodies:
    B:
      content:
        multipart/form-data:
          schema: {type: object}
          encoding: {f: {headers: {X: %s}}}
`},
)

// structureCase is an object and the error expected for it, empty for none.
type structureCase struct {
	name, object, want string
}

// assertStructure writes every case at every position of a version, and requires
// the document's errors to be the one expected.
func assertStructure(t *testing.T, version string, positions []structurePosition, cases []structureCase) {
	t.Helper()
	for _, p := range positions {
		if !p.in(version) {
			continue
		}
		for _, tc := range cases {
			t.Run(version+"/"+p.name+"/"+tc.name, func(t *testing.T) {
				want := map[string]string{}
				if tc.want != "" {
					want[p.path] = tc.want
				}
				assert.Equal(t, want, errorsAt(t, p.at(version, tc.object)))
			})
		}
	}
}

func TestParameterStructureAtOAS2(t *testing.T) {
	const locations = "query, header, path, formData, body"
	assertStructure(t, "2.0", oas2ParameterPositions, []structureCase{
		{"complete", `{name: q, in: query, type: string}`, ""},
		{"complete body", `{name: b, in: body, schema: {type: string}}`, ""},
		{"no name", `{in: query, type: string}`, "Parameter must have a name"},
		{"no in", `{name: q, type: string}`, "Parameter must have an 'in', one of: " + locations},
		{"location of a later version", `{name: q, in: cookie, type: string}`,
			`"cookie" is not a location of a parameter in this version; 'in' must be one of: ` + locations},
		{"body without a schema", `{name: b, in: body}`, "Body parameter must have a schema"},
		{"no type", `{name: q, in: query}`, "Non-body parameter must have a type"},
		{"no in and no type", `{name: q}`, "Parameter must have an 'in', one of: " + locations},
	})
}

func TestParameterStructureAtOAS3(t *testing.T) {
	const (
		neither = "Parameter must have either a schema or content"
		both    = "Parameter must not have both schema and content"
	)
	for _, version := range oas3Versions {
		locations := "query, header, path, cookie"
		cookieStyle := `style "cookie" is not permitted on a parameter with in: cookie; it must be one of: form`
		if version == "3.2.0" {
			locations = "query, querystring, header, path, cookie"
			cookieStyle = ""
		}
		assertStructure(t, version, oas3ParameterPositions, []structureCase{
			{"schema", `{name: q, in: query, schema: {type: string}}`, ""},
			{"content", `{name: q, in: query, content: {text/plain: {}}}`, ""},
			{"no name", `{in: query, schema: {type: string}}`, "Parameter must have a name"},
			{"no in", `{name: q, schema: {type: string}}`, "Parameter must have an 'in', one of: " + locations},
			{"location of OAS 2.0", `{name: q, in: body, schema: {type: string}}`,
				`"body" is not a location of a parameter in this version; 'in' must be one of: ` + locations},
			{"neither", `{name: q, in: query}`, neither},
			{"both", `{name: q, in: query, schema: {type: string}, content: {text/plain: {}}}`, both},
			{"two content entries", `{name: q, in: query, content: {text/plain: {}, text/csv: {}}}`,
				"Parameter content must have exactly one entry, not 2"},
			{"no content entry", `{name: q, in: query, content: {}}`,
				"Parameter content must have exactly one entry, not 0"},
			{"path parameter not required", `{name: q, in: path, schema: {type: string}}`,
				"Path parameters must have required: true"},
			{"style of another location", `{name: q, in: query, style: simple, schema: {type: string}}`,
				`style "simple" is not permitted on a parameter with in: query; it must be one of: form, spaceDelimited, pipeDelimited, deepObject`},
			{"style of a header", `{name: X, in: header, style: form, schema: {type: string}}`,
				`style "form" is not permitted on a parameter with in: header; it must be one of: simple`},
			{"cookie style", `{name: c, in: cookie, style: cookie, schema: {type: string}}`, cookieStyle},
			{"style beside content", `{name: q, in: query, style: simple, content: {text/plain: {}}}`, ""},
			{"unknown location and style", `{name: q, in: body, style: simple, schema: {type: string}}`,
				`"body" is not a location of a parameter in this version; 'in' must be one of: ` + locations},
		})
	}
}

// TestQueryStringParameterHasOneOwner checks that the rule for a querystring
// parameter is the only one to speak about its schema and content.
func TestQueryStringParameterHasOneOwner(t *testing.T) {
	result := validateSpec(t, `
openapi: 3.2.0
info: {title: t, version: "1"}
paths: {}
components:
  parameters:
    P: {name: q, in: querystring}
`)
	require.Len(t, result.Errors, 1)
	assert.Equal(t, "A querystring parameter must be specified using the content field", result.Errors[0].Message)
}

func TestHeaderStructureAtOAS2(t *testing.T) {
	assertStructure(t, "2.0", headerPositions(oas2ResponsePositions), []structureCase{
		{"complete", `{type: string}`, ""},
		{"no type", `{description: d}`, "Header must have a type"},
	})
}

func TestHeaderStructureAtOAS3(t *testing.T) {
	for _, version := range oas3Versions {
		assertStructure(t, version, oas3HeaderPositions, []structureCase{
			{"schema", `{schema: {type: string}}`, ""},
			{"schema with its style", `{style: simple, schema: {type: string}}`, ""},
			{"content", `{content: {text/plain: {}}}`, ""},
			{"neither", `{description: d}`, "Header must have either a schema or content"},
			{"both", `{schema: {type: string}, content: {text/plain: {}}}`, "Header must not have both schema and content"},
			{"two content entries", `{content: {text/plain: {}, text/csv: {}}}`, "Header content must have exactly one entry, not 2"},
			{"style of a query parameter", `{style: form, schema: {type: string}}`,
				`style "form" is not permitted on a Header Object; it must be one of: simple`},
		})
	}
}

func TestResponseDescription(t *testing.T) {
	for _, version := range append([]string{"2.0"}, oas3Versions...) {
		positions, want := oas3ResponsePositions, "Response must have a description"
		switch version {
		case "2.0":
			positions = oas2ResponsePositions
		case "3.2.0":
			want = ""
		}
		assertStructure(t, version, positions, []structureCase{
			{"described", `{description: ok}`, ""},
			{"empty description", `{description: ""}`, ""},
			{"no description", `{}`, want},
			{"null description", `{description: null}`, want},
		})
	}
}

// TestReferenceIsNotHeldToTheObjectsRules checks that a $ref entry is accepted as
// it is, and a fault in the component is reported once, where that is declared.
func TestReferenceIsNotHeldToTheObjectsRules(t *testing.T) {
	assert.Equal(t, map[string]string{
		"components.parameters.P": "Parameter must have either a schema or content",
		"components.headers.H":    "Header must have either a schema or content",
		"components.responses.R":  "Response must have a description",
	}, errorsAt(t, `
openapi: 3.1.0
info: {title: t, version: "1"}
paths:
  /a:
    parameters: [{$ref: '#/components/parameters/P'}]
    get:
      responses:
        "200": {$ref: '#/components/responses/R'}
        "400": {description: bad, headers: {X: {$ref: '#/components/headers/H'}}}
    put:
      parameters: [{$ref: '#/components/parameters/P'}]
      responses:
        "200": {$ref: '#/components/responses/R'}
components:
  parameters:
    P: {name: q, in: query}
    Alias: {$ref: '#/components/parameters/P'}
  headers:
    H: {description: d}
    Alias: {$ref: '#/components/headers/H'}
  responses:
    R: {}
    Alias: {$ref: '#/components/responses/R'}
`))

	assert.Equal(t, map[string]string{
		"parameters.P": "Non-body parameter must have a type",
		"responses.R":  "Response must have a description",
	}, errorsAt(t, `
swagger: "2.0"
info: {title: t, version: "1"}
paths:
  /a:
    parameters: [{$ref: '#/parameters/P'}]
    get:
      responses:
        "200": {$ref: '#/responses/R'}
parameters:
  P: {name: q, in: query}
responses:
  R: {}
  Alias: {$ref: '#/responses/R'}
`))
}

// TestWrongTypeIsNotAlsoMissing checks that a field the parser reports for the
// type of its value is not reported as missing too.
func TestWrongTypeIsNotAlsoMissing(t *testing.T) {
	tests := []struct{ name, spec, path string }{
		{"parameter name", oas3ParameterPositions[0].at("3.0.3", `{name: 5, in: query, schema: {type: string}}`), "name"},
		{"parameter in", oas3ParameterPositions[0].at("3.0.3", `{name: q, in: 5, schema: {type: string}}`), "in"},
		{"parameter schema", oas3ParameterPositions[0].at("3.0.3", `{name: q, in: query, schema: 5}`), "schema"},
		{"parameter content", oas3ParameterPositions[0].at("3.0.3", `{name: q, in: query, content: 5}`), "content"},
		{"path parameter required", oas3ParameterPositions[0].at("3.0.3", `{name: q, in: path, required: "yes", schema: {type: string}}`), "required"},
		{"OAS 2.0 parameter type", oas2ParameterPositions[0].at("2.0", `{name: q, in: query, type: 5}`), "type"},
		{"response description", oas3ResponsePositions[0].at("3.0.3", `{description: 5}`), "description"},
		{"response", oas3ResponsePositions[1].at("3.0.3", `5`), "default"},
		{"component response", oas3ResponsePositions[2].at("3.0.3", `5`), "R"},
		{"component parameter", oas3ParameterPositions[2].at("3.0.3", `5`), "P"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			parsed, err := parser.New().ParseBytes([]byte(tt.spec))
			require.NoError(t, err)
			result, err := New().ValidateParsed(*parsed)
			require.NoError(t, err)

			require.Len(t, result.Errors, 1, "%v", result.Errors)
			assert.Contains(t, result.Errors[0].Message, "."+tt.path+"': expected ")
		})
	}
}

// TestStructureErrorsStaySmall checks that a value from the document is cut in
// the message and in Value.
func TestStructureErrorsStaySmall(t *testing.T) {
	long := strings.Repeat("x", 500_000)
	for _, object := range []string{
		`{name: q, in: ` + long + `, schema: {type: string}}`,
		`{name: q, in: query, style: ` + long + `, schema: {type: string}}`,
	} {
		result := validateSpec(t, oas3ParameterPositions[2].at("3.1.0", object))
		require.Len(t, result.Errors, 1)
		assert.Less(t, len(result.Errors[0].Message), 400)
		assert.Less(t, len(fmt.Sprint(result.Errors[0].Value)), 200)
	}
}

// TestStructureErrorsComeInOneOrder validates a document with many faults, in
// many maps, and requires one outcome.
func TestStructureErrorsComeInOneOrder(t *testing.T) {
	var spec strings.Builder
	spec.WriteString(`
openapi: 3.1.0
info: {title: t, version: "1"}
paths:
`)
	for i := range 8 {
		fmt.Fprintf(&spec, `
  /p%d:
    parameters: [{in: nowhere}, {name: q}]
    get:
      responses:
        "200": {headers: {A: {}, B: {style: form, schema: {type: 5}}}}
        "400": {}
        default: {}
`, i)
	}
	spec.WriteString(`
components:
  parameters: {A: {}, B: {in: path}, C: {name: c, in: query, content: {}}}
  headers: {A: {}, B: {}, C: {content: {}}}
  responses: {A: {}, B: {}}
  schemas:
    S: {properties: {a: {type: text}, b: {type: [string, string]}, c: {type: 5}}}
`)
	outcomes := map[string]int{}
	for range 50 {
		parsed, err := parser.New().ParseBytes([]byte(spec.String()))
		require.NoError(t, err)
		result, err := New().ValidateParsed(*parsed)
		require.NoError(t, err)
		require.Greater(t, len(result.Errors), 60)
		encoded, err := json.Marshal(result.Errors)
		require.NoError(t, err)
		outcomes[string(encoded)]++
	}
	assert.Len(t, outcomes, 1)
}
