package validator

import (
	"encoding/json"
	"fmt"
	"slices"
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
		if version == "3.2.0" {
			locations = "query, querystring, header, path, cookie"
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
			{"schema and an empty content", `{name: q, in: query, schema: {type: string}, content: {}}`, both},
			{"two content entries", `{name: q, in: query, content: {text/plain: {}, text/csv: {}}}`,
				"Parameter content must have exactly one entry, not 2"},
			{"no content entry", `{name: q, in: query, content: {}}`,
				"Parameter content must have exactly one entry, not 0"},
			{"path parameter not required", `{name: q, in: path, schema: {type: string}}`,
				"Path parameters must have required: true"},
			{"style beside content", `{name: q, in: query, style: simple, content: {text/plain: {}}}`, ""},
			{"unknown location and style", `{name: q, in: body, style: simple, schema: {type: string}}`,
				`"body" is not a location of a parameter in this version; 'in' must be one of: ` + locations},
		})
	}
}

// TestParameterStyle checks each style of the Style Values table at its location,
// and others there. A combination outside the table is an error from OAS 3.2, the
// first version to forbid it.
func TestParameterStyle(t *testing.T) {
	const query = "form, spaceDelimited, pipeDelimited, deepObject"
	tests := []struct {
		in, style, defined string
	}{
		{"path", "matrix", ""},
		{"path", "label", ""},
		{"path", "simple", ""},
		{"path", "form", "matrix, label, simple"},
		{"query", "form", ""},
		{"query", "spaceDelimited", ""},
		{"query", "pipeDelimited", ""},
		{"query", "deepObject", ""},
		{"query", "simple", query},
		{"query", "comma", query},
		{"header", "simple", ""},
		{"header", "form", "simple"},
		{"cookie", "form", ""},
		{"cookie", "simple", "form"},
		{"cookie", "cookie", "form"},
	}
	for _, version := range oas3Versions {
		for _, p := range oas3ParameterPositions {
			if !p.in(version) {
				continue
			}
			for _, tt := range tests {
				t.Run(version+"/"+p.name+"/"+tt.style+" in "+tt.in, func(t *testing.T) {
					defined, wantErrors, wantWarnings := tt.defined, []string{}, []string{}
					if tt.in == "cookie" && version == "3.2.0" {
						defined = map[string]string{"simple": "form, cookie"}[tt.style]
					}
					switch {
					case defined == "":
					case version == "3.2.0":
						wantErrors = []string{fmt.Sprintf("style %q is not permitted on a parameter with in: %s; it must be one of: %s", tt.style, tt.in, defined)}
					default:
						wantWarnings = []string{fmt.Sprintf("style %q is not defined for a parameter with in: %s, so how its value is sent is unknown; the styles defined for it are: %s", tt.style, tt.in, defined)}
					}
					// The other rules have more to say about a path parameter that its
					// template does not name.
					result := validateSpec(t, p.at(version, fmt.Sprintf(`{name: p, in: %s, style: %s, required: true, schema: {type: string}}`, tt.in, tt.style)))
					assert.Equal(t, wantErrors, styleMessages(p.path, result.Errors))
					assert.Equal(t, wantWarnings, styleMessages(p.path, result.Warnings))
				})
			}
		}
	}
}

// styleMessages returns the messages about the style of the object at path.
func styleMessages(path string, issues []ValidationError) []string {
	messages := []string{}
	for _, issue := range issues {
		if issue.Path == path && issue.Field == "style" {
			messages = append(messages, issue.Message)
		}
	}
	return messages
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

	assertStructure(t, "3.2.0", oas3ParameterPositions[2:3], []structureCase{
		{"one content entry", `{name: q, in: querystring, content: {text/plain: {}}}`, ""},
		{"two content entries", `{name: q, in: querystring, content: {text/plain: {}, text/csv: {}}}`,
			"Parameter content must have exactly one entry, not 2"},
	})
}

// TestQueryStringBeforeOAS32 checks that a location the version does not have
// leaves the rule for schema and content as it is.
func TestQueryStringBeforeOAS32(t *testing.T) {
	for _, version := range []string{"3.0.3", "3.1.0"} {
		result := validateSpec(t, oas3ParameterPositions[2].at(version, `{name: q, in: querystring}`))
		assert.Equal(t, []string{
			`components.parameters.P: "querystring" is not a location of a parameter in this version; 'in' must be one of: query, header, path, cookie`,
			"components.parameters.P: Parameter must have either a schema or content",
		}, issueLines(result.Errors))
	}
}

func TestHeaderStructureAtOAS2(t *testing.T) {
	assertStructure(t, "2.0", headerPositions(oas2ResponsePositions), []structureCase{
		{"complete", `{type: string}`, ""},
		{"no type", `{description: d}`, "Header must have a type"},
	})
}

// TestItemsStructureAtOAS2 writes an Items Object in a parameter and in a header,
// and inside another.
func TestItemsStructureAtOAS2(t *testing.T) {
	const noType = "Items must have a type"
	nest := func(positions []structurePosition, object string) []structurePosition {
		nested := make([]structurePosition, 0, 2*len(positions))
		for _, p := range positions {
			items := p
			items.path += ".items"
			items.spec = strings.Replace(p.spec, "%s", object+"%s}", 1)
			deeper := p
			deeper.name += ", nested"
			deeper.path += ".items.items"
			deeper.spec = strings.Replace(p.spec, "%s", object+"{type: array, items: %s}}", 1)
			nested = append(nested, items, deeper)
		}
		return nested
	}
	cases := []structureCase{
		{"type", `{type: string}`, ""},
		{"no type", `{}`, noType},
		{"other fields and no type", `{format: int32}`, noType},
	}
	assertStructure(t, "2.0", nest(oas2ParameterPositions, "{name: q, in: query, type: array, items: "), cases)
	assertStructure(t, "2.0", nest(headerPositions(oas2ResponsePositions), "{type: array, items: "), cases)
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
			{"style beside content", `{style: form, content: {text/plain: {}}}`, ""},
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
		"parameters.P":    "Non-body parameter must have a type",
		"responses.R":     "Response must have a description",
		"responses.Alias": "Response must have a description", // the root takes no Reference Object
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

// TestHeadersBesideARefInTheRootResponses checks the headers of an entry of the
// OAS 2.0 root responses that has a $ref. The entry is a Response Object, where an
// operation's response with a $ref is a Reference Object.
func TestHeadersBesideARefInTheRootResponses(t *testing.T) {
	const headers = `{$ref: '#/responses/T', description: ok, headers: {
        NoItems: {type: array},
        NoType: {description: d},
        BadType: {type: strang},
        BadItems: {type: array, items: {}},
        Fine: {type: string},
        Ref: {$ref: '#/responses/T', type: array}}}`
	spec := func(operation, root string) string {
		return `
swagger: "2.0"
info: {title: t, version: "1"}
paths:
  /a:
    get:
      responses:
        "200": ` + operation + `
responses:
  T: {description: ok}
  R: ` + root + `
`
	}
	at := func(document string) map[string]string {
		found := map[string]string{}
		for path, message := range errorsAt(t, document) {
			if strings.Contains(path, ".headers.") {
				found[path] = message
			}
		}
		return found
	}

	assert.Equal(t, map[string]string{
		"responses.R.headers.NoItems":        `Header with type "array" must have 'items' defined`,
		"responses.R.headers.NoType":         "Header must have a type",
		"responses.R.headers.BadType.type":   notOAS2Item,
		"responses.R.headers.BadItems.items": "Items must have a type",
	}, at(spec(`{$ref: '#/responses/R'}`, headers)))
	assert.Empty(t, at(spec(headers, `{description: ok}`)))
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
		{"parameter content entry", oas3ParameterPositions[0].at("3.0.3", `{name: q, in: query, content: {a/b: 5}}`), "a/b"},
		{"component parameter content entry", oas3ParameterPositions[2].at("3.0.3", `{name: q, in: query, content: {a/b.c: 5}}`), "a/b.c"},
		{"querystring content", oas3ParameterPositions[0].at("3.2.0", `{name: q, in: querystring, content: 5}`), "content"},
		{"querystring content entry", oas3ParameterPositions[0].at("3.2.0", `{name: q, in: querystring, content: {a/b: 5}}`), "a/b"},
		{"header content entry", oas3HeaderPositions[0].at("3.0.3", `{content: {a/b: 5}}`), "a/b"},
		{"component header content entry", oas3HeaderPositions[len(oas3HeaderPositions)-3].at("3.1.0", `{content: {a/b: 5}}`), "a/b"},
		{"OAS 2.0 items type", oas2ParameterPositions[0].at("2.0", `{name: q, in: query, type: array, items: {type: 5}}`), "items.type"},
		{"component parameter", oas3ParameterPositions[2].at("3.0.3", `5`), "P"},
		{"only response", oas3ResponsePositions[0].at("3.0.3", `5`), "200"},
		{"only OAS 2.0 response", oas2ResponsePositions[0].at("2.0", `5`), "200"},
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

// TestWrongTypedResponseIsNotAlsoIncomplete writes a value that is no object under
// a key that is no status code, which the parser keeps to report the key.
func TestWrongTypedResponseIsNotAlsoIncomplete(t *testing.T) {
	for _, header := range []string{"openapi: 3.0.3", `swagger: "2.0"`} {
		result := validateSpec(t, header+`
info: {title: t, version: "1"}
paths:
  /a: {get: {responses: {"200": {description: ok}, "2": 5}}}
`)
		assert.Equal(t, []string{"Invalid HTTP status code: 2"}, messagesAt("paths./a.get.responses.2", result.Errors))
	}
}

// TestWrongContentEntryCounts checks that an entry with the wrong type is counted
// beside a good one.
func TestWrongContentEntryCounts(t *testing.T) {
	for _, tt := range []struct {
		version      string
		position     structurePosition
		object, want string
	}{
		{"3.0.3", oas3ParameterPositions[2], `{name: q, in: query, content: {a/b: 5, c/d: {}}}`, "Parameter content must have exactly one entry, not 2"},
		{"3.2.0", oas3ParameterPositions[2], `{name: q, in: querystring, content: {a/b: 5, c/d: {}}}`, "Parameter content must have exactly one entry, not 2"},
		{"3.0.3", oas3HeaderPositions[len(oas3HeaderPositions)-3], `{content: {a/b: 5, c/d: 6}}`, "Header content must have exactly one entry, not 2"},
	} {
		found := map[string]bool{}
		for _, e := range validateSpec(t, tt.position.at(tt.version, tt.object)).Errors {
			if e.Path == tt.position.path {
				found[e.Message] = true
			}
		}
		assert.Equal(t, map[string]bool{tt.want: true}, found)
	}
}

// TestWrongRequestBodyContentIsNotAlsoMissing is the same for a Request Body
// Object, which may have more than one entry.
func TestWrongRequestBodyContentIsNotAlsoMissing(t *testing.T) {
	const operation = `{summary: s, responses: {"200": {description: ok}}, requestBody: {content: %s}}`
	for _, spec := range []string{
		"\npaths: {}\ncomponents: {requestBodies: {B: {content: %s}}}\n",
		"\npaths: {/a: {post: " + operation + "}}\n",
	} {
		for _, content := range []string{`5`, `{a/b: 5}`} {
			result := validateSpec(t, "openapi: 3.0.3\ninfo: {title: t, version: \"1\"}"+fmt.Sprintf(spec, content))
			require.Len(t, result.Errors, 1, "%v", issueLines(result.Errors))
			assert.Contains(t, result.Errors[0].Message, "expected object, got number")
		}
	}
}

// TestWrongTypedRefIsAReference writes a $ref that is no string in each place that
// takes a Reference Object. The parser reports it, and the object is not held to
// the rules for one written in place.
func TestWrongTypedRefIsAReference(t *testing.T) {
	const object = `{$ref: 5, schema: {type: strang}, content: {a/b: {schema: {type: strang}}, c/d: {}}, headers: {X: {}}}`
	for _, version := range append([]string{"2.0"}, oas3Versions...) {
		var positions []structurePosition
		if version == "2.0" {
			positions = append(positions, oas2ParameterPositions...)
			positions = append(positions, headerPositions(oas2ResponsePositions, oas2ResponsePositions...)...)
		} else {
			positions = append(positions, structurePosition{
				name: "components.securitySchemes", path: "components.securitySchemes.S", spec: "\ncomponents: {securitySchemes: {S: %s}}\n",
			})
			positions = append(positions, oas3ParameterPositions...)
			positions = append(positions, oas3HeaderPositions...)
			positions = append(positions, oas3ResponsePositions...)
			positions = append(positions, requestBodyPositions...)
		}
		for _, p := range positions {
			if !p.in(version) {
				continue
			}
			for _, object := range []string{`{$ref: 5}`, object} {
				t.Run(version+"/"+p.name+"/"+object, func(t *testing.T) {
					result := validateSpec(t, p.at(version, object))
					require.Len(t, result.Errors, 1, "%v", issueLines(result.Errors))
					assert.Contains(t, result.Errors[0].Message, "invalid type at '"+p.path+".$ref': expected string, got number")
				})
			}
		}
	}

	t.Run("3.2.0/querystring parameter", func(t *testing.T) {
		assert.Len(t, validateSpec(t, oas3ParameterPositions[0].at("3.2.0", `{$ref: 5, in: querystring}`)).Errors, 1)
	})
	t.Run("schema", func(t *testing.T) {
		const schema = `
openapi: %s
info: {title: t, version: "1"}
paths: {}
components: {schemas: {S: {$ref: 5, type: strang}}}
`
		assert.Len(t, validateSpec(t, fmt.Sprintf(schema, "3.0.3")).Errors, 1)
		assert.Len(t, validateSpec(t, fmt.Sprintf(schema, "3.1.0")).Errors, 2, "what is beside a schema's $ref counts from 3.1")
	})
	t.Run("schema of an OAS 2.0 body parameter", func(t *testing.T) {
		assert.Len(t, validateSpec(t, oas2ParameterPositions[2].at("2.0", `{name: b, in: body, schema: {$ref: 5, type: file}}`)).Errors, 1)
	})
	t.Run("schema of an OAS 2.0 response", func(t *testing.T) {
		result := validateSpec(t, oas2ResponsePositions[2].at("2.0", `{description: d, schema: {$ref: 5, type: integer, enum: [a]}}`))
		assert.Len(t, result.Errors, 1)
		assert.Empty(t, messagesAt("responses.R", result.Warnings))
	})
}

// messagesAt returns the messages of the issues at or below path.
func messagesAt(path string, issues []ValidationError) []string {
	var messages []string
	for _, issue := range issues {
		if strings.HasPrefix(issue.Path, path) {
			messages = append(messages, issue.Message)
		}
	}
	return messages
}

var requestBodyPositions = []structurePosition{
	{name: "operation request body", path: "paths./a.post.requestBody", spec: `
paths:
  /a: {post: {responses: {"200": {description: ok}}, requestBody: %s}}
`},
	{name: "components.requestBodies", path: "components.requestBodies.B", spec: `
components: {requestBodies: {B: %s}}
`},
	{name: "callback request body", path: "components.callbacks.c.https://h.post.requestBody", spec: `
components: {callbacks: {c: {https://h: {post: {requestBody: %s, responses: {"200": {description: ok}}}}}}}
`},
}

// TestWrongTypeIsNotAlsoMissingPastTheLimits validates more wrong values than the
// parser lists, and one at a path too long for a message.
func TestWrongTypeIsNotAlsoMissingPastTheLimits(t *testing.T) {
	var spec strings.Builder
	spec.WriteString("openapi: 3.0.3\ninfo: {title: t, version: \"1\"}\npaths:\n")
	for i := range 1200 {
		fmt.Fprintf(&spec, "  /p%d: {parameters: [{name: 5, in: query, content: {a/b: 5}}]}\n", i)
	}
	fmt.Fprintf(&spec, "  /%s: {parameters: [{name: 5, in: query, content: {a/b: 5}}]}\n", strings.Repeat("a", 2000))
	result := validateSpec(t, spec.String())
	require.True(t, slices.ContainsFunc(result.Errors, func(e ValidationError) bool {
		return strings.HasSuffix(e.Message, " more values are not listed")
	}), "the parser found more wrong values than it lists")
	for _, e := range result.Errors {
		require.Equal(t, "document", e.Path, e.Message)
	}
}

// TestValidatorForgetsTheLastDocument validates two documents with one Validator:
// a name of the wrong type, and then no name at the same place.
func TestValidatorForgetsTheLastDocument(t *testing.T) {
	v := New()
	for _, tt := range []struct{ object, want string }{
		{`{name: 5, in: query, schema: {type: string}}`, "invalid type"},
		{`{in: query, schema: {type: string}}`, "Parameter must have a name"},
	} {
		parsed, err := parser.New().ParseBytes([]byte(oas3ParameterPositions[0].at("3.0.3", tt.object)))
		require.NoError(t, err)
		result, err := v.ValidateParsed(*parsed)
		require.NoError(t, err)
		require.Len(t, result.Errors, 1)
		assert.Contains(t, result.Errors[0].Message, tt.want)
	}
}

// TestStructureErrorsStaySmall checks that a value from the document is cut in
// the message and in Value.
func TestStructureErrorsStaySmall(t *testing.T) {
	long := strings.Repeat("x", 500_000)
	for _, version := range oas3Versions {
		for _, object := range []string{
			`{name: q, in: ` + long + `, schema: {type: string}}`,
			`{name: q, in: query, style: ` + long + `, schema: {type: string}}`,
		} {
			result := validateSpec(t, oas3ParameterPositions[2].at(version, object))
			issues := append(slices.Clone(result.Errors), result.Warnings...)
			require.Len(t, issues, 1)
			assert.Less(t, len(issues[0].Message), 400)
			assert.Less(t, len(fmt.Sprint(issues[0].Value)), 200)
		}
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

// TestWrongTypedItemsAreNotMissing writes `items` with the wrong type in each OAS
// 2.0 object that must have one, beside an object that has none.
func TestWrongTypedItemsAreNotMissing(t *testing.T) {
	result := validateSpec(t, `
swagger: "2.0"
info: {title: t, version: "1"}
paths:
  /a:
    parameters:
      - {name: a, in: query, type: array, items: 5}
    get:
      summary: s
      parameters:
        - {name: b, in: query, type: array, items: [{type: string}]}
      responses:
        "200": {description: ok, headers: {H: {type: array, items: x}}}
parameters:
  Wrong: {name: a, in: query, type: array, items: 5}
  WrongBelow: {name: a, in: query, type: array, items: {type: array, items: 5}}
  Missing: {name: a, in: query, type: array}
  MissingBelow: {name: a, in: query, type: array, items: {type: array}}
responses:
  R: {description: ok, headers: {Wrong: {type: array, items: true}, Missing: {type: array}}}
`)
	const document = "document: parser: invalid type at "
	assert.Equal(t, []string{
		document + "'parameters.Wrong.items': expected object, got number",
		document + "'parameters.WrongBelow.items.items': expected object, got number",
		document + "'paths./a.get.parameters[0].items': expected object, got array",
		document + "'paths./a.get.responses.200.headers.H.items': expected object, got string",
		document + "'paths./a.parameters[0].items': expected object, got number",
		document + "'responses.R.headers.Wrong.items': expected object, got boolean",
		`parameters.Missing: Non-body parameter with type "array" must have 'items' defined`,
		`parameters.MissingBelow.items: Items with type "array" must have 'items' defined`,
		`responses.R.headers.Missing: Header with type "array" must have 'items' defined`,
	}, issueLines(result.Errors))
	assert.Equal(t, "https://spec.openapis.org/oas/v2.0.html#items-object", result.Errors[7].SpecRef)
}
