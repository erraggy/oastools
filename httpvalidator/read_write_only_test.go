package httpvalidator

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/erraggy/oastools/parser"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// userSchema requires one property of each kind.
const userSchema = `{
  type: object,
  required: [id, name, password],
  properties: {
    id: {type: string, readOnly: true},
    name: {type: string},
    password: {type: string, writeOnly: true}
  }
}`

// readWriteSpec is a document of a version whose POST /users takes the schema as
// its JSON body and returns it with a 200.
func readWriteSpec(version, schema string) string {
	schema = strings.Join(strings.Fields(schema), " ") // a flow mapping on one line
	if version == "2.0" {
		return fmt.Sprintf(`
swagger: "2.0"
info: {title: t, version: "1"}
consumes: [application/json]
produces: [application/json]
paths:
  /users:
    post:
      parameters:
        - {name: body, in: body, schema: %[1]s}
      responses:
        "200": {description: ok, schema: %[1]s}
`, schema)
	}
	return fmt.Sprintf(`
openapi: %[1]s
info: {title: t, version: "1"}
paths:
  /users:
    post:
      requestBody:
        content:
          application/json: {schema: %[2]s}
          application/x-www-form-urlencoded: {schema: %[2]s}
      responses:
        "200":
          description: ok
          content:
            application/json: {schema: %[2]s}
`, version, schema)
}

// requestErrors sends body as the request of POST /users and returns the errors.
func requestErrors(t *testing.T, v *Validator, body string) []string {
	t.Helper()
	result, err := v.ValidateRequest(jsonRequest(http.MethodPost, "/users", body))
	require.NoError(t, err)
	assert.Equal(t, len(result.Errors) == 0, result.Valid)
	return issueTexts(result.Errors)
}

// responseErrors returns body as the response of POST /users and returns the
// errors.
func responseErrors(t *testing.T, v *Validator, body string) []string {
	t.Helper()
	result, err := v.ValidateResponseData(jsonRequest(http.MethodPost, "/users", `{}`), http.StatusOK,
		http.Header{"Content-Type": {"application/json"}}, []byte(body))
	require.NoError(t, err)
	assert.Equal(t, len(result.Errors) == 0, result.Valid)
	return issueTexts(result.Errors)
}

func issueTexts(issues []ValidationError) []string {
	if len(issues) == 0 {
		return nil
	}
	texts := make([]string, 0, len(issues))
	for _, issue := range issues {
		texts = append(texts, issue.Path+": "+issue.Message)
	}
	return texts
}

// TestRequiredFollowsReadOnlyAndWriteOnly holds each version to its own text. In
// OAS 3.0 a required readOnly property is required of a response only, and a
// required writeOnly one of a request only. OAS 2.0 has readOnly alone, and says
// such a property must not be sent in a request. From OAS 3.1 both are
// annotations, and required says what it says in JSON Schema.
func TestRequiredFollowsReadOnlyAndWriteOnly(t *testing.T) {
	const (
		idMissing       = `required property "id" is missing`
		passwordMissing = `required property "password" is missing`
	)
	tests := []struct {
		version string
		// request is what a request without its readOnly property is told, and
		// response what a response without its writeOnly property is told.
		request, response []string
	}{
		{version: "2.0", response: []string{"response.body.password: " + passwordMissing}},
		{version: "3.0.0"},
		{version: "3.0.3"},
		{version: "3.0.4"},
		{version: "3.1.0", request: []string{"requestBody.id: " + idMissing}, response: []string{"response.body.password: " + passwordMissing}},
		{version: "3.1.2", request: []string{"requestBody.id: " + idMissing}, response: []string{"response.body.password: " + passwordMissing}},
		{version: "3.2.0", request: []string{"requestBody.id: " + idMissing}, response: []string{"response.body.password: " + passwordMissing}},
	}
	for _, tt := range tests {
		t.Run(tt.version, func(t *testing.T) {
			v := newTestValidator(t, readWriteSpec(tt.version, userSchema))

			assert.Equal(t, tt.request, requestErrors(t, v, `{"name": "ada", "password": "pw"}`))
			assert.Equal(t, tt.response, responseErrors(t, v, `{"id": "u1", "name": "ada"}`))

			// The direction each keyword leaves alone keeps its requirement, as does a
			// property with neither keyword.
			assert.Equal(t, []string{"requestBody.name: " + `required property "name" is missing`, "requestBody.password: " + passwordMissing},
				requestErrors(t, v, `{}`)[len(tt.request):])
			assert.Equal(t, []string{"response.body.id: " + idMissing, "response.body.name: " + `required property "name" is missing`},
				responseErrors(t, v, `{}`)[:2])
		})
	}
}

// TestReadOnlyPropertySentInOAS2Request: OAS 2.0 says a readOnly property MUST
// NOT be sent as part of the request. OAS 3.0 says SHOULD NOT, and later
// versions leave it to the server.
func TestReadOnlyPropertySentInOAS2Request(t *testing.T) {
	const body = `{"id": "u1", "name": "ada", "password": "pw"}`
	tests := []struct {
		version string
		want    []string
	}{
		{version: "2.0", want: []string{"requestBody.id: a readOnly property must not be sent in a request"}},
		{version: "3.0.3"},
		{version: "3.1.0"},
		{version: "3.2.0"},
	}
	for _, tt := range tests {
		t.Run(tt.version, func(t *testing.T) {
			v := newTestValidator(t, readWriteSpec(tt.version, userSchema))
			assert.Equal(t, tt.want, requestErrors(t, v, body))
			assert.Empty(t, responseErrors(t, v, body), "a response may hold it")
		})
	}

	t.Run("below the body", func(t *testing.T) {
		v := newTestValidator(t, readWriteSpec("2.0", `{
  type: object,
  properties: {
    owner: {type: object, properties: {id: {type: string, readOnly: true}}},
    pets: {type: array, items: {type: object, properties: {id: {allOf: [{type: string, readOnly: true}]}}}}
  }
}`))
		assert.Equal(t, []string{
			"requestBody.owner.id: a readOnly property must not be sent in a request",
			"requestBody.pets[1].id: a readOnly property must not be sent in a request",
		}, requestErrors(t, v, `{"owner": {"id": "o"}, "pets": [{}, {"id": "p"}]}`))
	})
}

// TestPropertySentTheWrongWayWarnsInOAS30: OAS 3.0 says a readOnly property
// SHOULD NOT be sent in a request, nor a writeOnly one in a response.
func TestPropertySentTheWrongWayWarnsInOAS30(t *testing.T) {
	const body = `{"id": "u1", "name": "ada", "password": "pw"}`
	const (
		sent     = "requestBody.id: a readOnly property should not be sent in a request"
		returned = "response.body.password: a writeOnly property should not be sent in a response"
	)
	warnings := func(t *testing.T, v *Validator, body string) (request, response []string) {
		t.Helper()
		req := jsonRequest(http.MethodPost, "/users", body)
		sentResult, err := v.ValidateRequest(req)
		require.NoError(t, err)
		returnedResult, err := v.ValidateResponseData(req, http.StatusOK, http.Header{"Content-Type": {"application/json"}}, []byte(body))
		require.NoError(t, err)
		whole, err := v.ValidateResponse(req, &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": {"application/json"}},
			Body:       io.NopCloser(strings.NewReader(body)),
		})
		require.NoError(t, err)
		assert.Equal(t, returnedResult.Warnings, whole.Warnings)
		assert.True(t, sentResult.Valid && returnedResult.Valid, "a warning does not fail the message")
		return issueTexts(sentResult.Warnings), issueTexts(returnedResult.Warnings)
	}

	for _, version := range []string{"3.0.0", "3.0.4"} {
		t.Run(version, func(t *testing.T) {
			v := newTestValidator(t, readWriteSpec(version, userSchema))
			request, response := warnings(t, v, body)
			assert.Equal(t, []string{sent}, request)
			assert.Equal(t, []string{returned}, response)

			v.IncludeWarnings = false
			request, response = warnings(t, v, body)
			assert.Empty(t, request)
			assert.Empty(t, response)
		})
	}
	for _, version := range []string{"3.1.0", "3.2.0"} {
		t.Run(version, func(t *testing.T) {
			request, response := warnings(t, newTestValidator(t, readWriteSpec(version, userSchema)), body)
			assert.Empty(t, request)
			assert.Empty(t, response)
		})
	}

	t.Run("functional option", func(t *testing.T) {
		parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(readWriteSpec("3.0.3", userSchema))))
		require.NoError(t, err)
		for include, want := range map[bool][]string{true: {sent}, false: nil} {
			result, err := ValidateRequestWithOptions(jsonRequest(http.MethodPost, "/users", body),
				WithParsed(parsed), WithIncludeWarnings(include))
			require.NoError(t, err)
			assert.Equal(t, want, issueTexts(result.Warnings))

			// Leaving out a part of the validation takes a way of its own.
			result, err = ValidateRequestWithOptions(jsonRequest(http.MethodPost, "/users", body),
				WithParsed(parsed), WithIncludeWarnings(include), WithSkipQueryValidation(true))
			require.NoError(t, err)
			assert.Equal(t, want, issueTexts(result.Warnings))
		}
	})

	t.Run("in an allOf member and not in a oneOf member", func(t *testing.T) {
		v := newTestValidator(t, readWriteSpec("3.0.3", `{
  allOf: [{properties: {id: {readOnly: true}}}],
  oneOf: [{properties: {other: {readOnly: true}}}]
}`))
		request, _ := warnings(t, v, `{"id": 1, "other": 2}`)
		assert.Equal(t, []string{sent}, request)
	})

	t.Run("within the limits", func(t *testing.T) {
		v := newTestValidator(t, readWriteSpec("3.0.3", `{type: array, items: {properties: {id: {readOnly: true}}}}`))
		v.MaxIssues = 2
		body := "[" + strings.TrimSuffix(strings.Repeat(`{"id": 1},`, 12), ",") + "]"
		result, err := v.ValidateRequest(jsonRequest(http.MethodPost, "/users", body))
		require.NoError(t, err)
		assert.Equal(t, []string{"requestBody[0].id", "requestBody[1].id"}, paths(result.Warnings))
		assert.Equal(t, 10, result.OmittedWarnings)
		assert.True(t, result.Valid)
	})
}

// TestReadOnlyBesideARef: OAS 3.0 ignores what is written beside a $ref, so only
// the schema the $ref names can mark the property.
func TestReadOnlyBesideARef(t *testing.T) {
	const components = `
components:
  schemas:
    Plain: {type: string}
    Marked: {type: string, readOnly: true}
`
	const schema = `{
  type: object,
  required: [beside, named],
  properties: {
    beside: {$ref: '#/components/schemas/Plain', readOnly: true},
    named: {$ref: '#/components/schemas/Marked'}
  }
}`
	for _, resolve := range []bool{false, true} {
		t.Run(fmt.Sprintf("resolve=%t", resolve), func(t *testing.T) {
			parsed, err := parser.ParseWithOptions(
				parser.WithBytes([]byte(readWriteSpec("3.0.3", schema)+components)), parser.WithResolveRefs(resolve))
			require.NoError(t, err)
			v, err := New(parsed)
			require.NoError(t, err)
			errs := requestErrors(t, v, `{}`)
			assert.Contains(t, errs, `requestBody.beside: required property "beside" is missing`)
			if resolve {
				assert.Len(t, errs, 1)
			}
		})
	}
}

// TestReadOnlyInPropertiesBesideARef: properties written beside a $ref are
// ignored with the rest, so they mark nothing.
func TestReadOnlyInPropertiesBesideARef(t *testing.T) {
	for _, version := range []string{"2.0", "3.0.3"} {
		t.Run(version, func(t *testing.T) {
			ref, components := "'#/definitions/Plain'", "\ndefinitions:\n  Plain: {type: object}\n"
			if version != "2.0" {
				ref, components = "'#/components/schemas/Plain'", "\ncomponents:\n  schemas:\n    Plain: {type: object}\n"
			}
			beside := "{$ref: " + ref + ", properties: {id: {readOnly: true}}}"
			v := newTestValidator(t, readWriteSpec(version, "{allOf: ["+beside+", {required: [id]}]}")+components)
			assert.Equal(t, []string{"requestBody: allOf[1] validation failed", `requestBody.id: required property "id" is missing`},
				requestErrors(t, v, `{}`))

			result, err := v.ValidateRequest(jsonRequest(http.MethodPost, "/users", `{"id": 1}`))
			require.NoError(t, err)
			assert.Empty(t, result.Errors)
			assert.Empty(t, result.Warnings)
		})
	}
}

// TestRequiredReadOnlyLookupIsMadeOnce: the sender chooses how many objects lack
// a property, and one search answers for all of them.
func TestRequiredReadOnlyLookupIsMadeOnce(t *testing.T) {
	members := make([]*parser.Schema, 200)
	for i := range members {
		members[i] = &parser.Schema{}
	}
	members[199].Properties = map[string]*parser.Schema{"id": {ReadOnly: true}}
	wide := &parser.Schema{AllOf: members}
	var applied appliedSchemas
	search := markSearch{left: maxMarkSteps}
	require.True(t, applied.marked(search, wide, "id"))
	require.False(t, applied.marked(search, wide, "name"))
	assert.Equal(t, map[markedProperty]bool{{wide, "id"}: true, {wide, "name"}: false}, applied.marks)

	wide.AllOf = nil // which a second search would see
	assert.True(t, applied.marked(search, wide, "id"))

	require.True(t, applied.marked(search, members[199], "id"))
	assert.Len(t, applied.marks, 2, "a short search is not remembered")
}

// TestRequiredReadOnlyWherePropertyAndRequiredAreApart covers the schemas that
// apply to one value together: the property can be marked in one and required
// in another.
func TestRequiredReadOnlyWherePropertyAndRequiredAreApart(t *testing.T) {
	tests := []struct {
		name   string
		schema string
		body   string
		want   []string
	}{
		{
			name: "required in an allOf member, marked in another",
			schema: `{allOf: [
  {type: object, properties: {id: {type: string, readOnly: true}}},
  {type: object, required: [id, name]}
]}`,
			body: `{}`,
			want: []string{"requestBody: allOf[1] validation failed", `requestBody.name: required property "name" is missing`},
		},
		{
			name: "required beside the allOf that marks it",
			schema: `{
  type: object,
  required: [id],
  allOf: [{allOf: [{properties: {id: {readOnly: true}}}]}]
}`,
			body: `{}`,
		},
		{
			name: "required in a oneOf member, marked around it",
			schema: `{
  type: object,
  properties: {id: {type: string, readOnly: true}},
  oneOf: [{required: [id]}, {required: [id, name]}]
}`,
			body: `{"name": "ada"}`,
			want: []string{"requestBody: value matches 2 oneOf schemas, expected exactly 1"},
		},
		{
			name: "required in an allOf member, marked in another, below the body",
			schema: `{
  type: object,
  properties: {
    owner: {allOf: [{properties: {id: {readOnly: true}}}, {required: [id]}]},
    pets: {type: array, items: {allOf: [{properties: {id: {readOnly: true}}}, {required: [id]}]}}
  }
}`,
			body: `{"owner": {}, "pets": [{}, {}]}`,
		},
		{
			name:   "marked in an allOf member of the property",
			schema: `{type: object, required: [id], properties: {id: {allOf: [{type: string, readOnly: true}]}}}`,
			body:   `{}`,
		},
		{
			name: "below the body, in a property and in the items of a list",
			schema: `{type: object, properties: {
  owner: {type: object, required: [id], properties: {id: {type: string, readOnly: true}}},
  pets: {type: array, items: {type: object, required: [id, name], properties: {id: {readOnly: true}}}}
}}`,
			body: `{"owner": {}, "pets": [{"name": "rex"}, {}]}`,
			want: []string{`requestBody.pets[1].name: required property "name" is missing`},
		},
		{
			name: "a value of its own is not the value around it",
			schema: `{
  type: object,
  properties: {
    id: {type: string, readOnly: true},
    owner: {type: object, required: [id], properties: {id: {type: string}}}
  }
}`,
			body: `{"owner": {}}`,
			want: []string{`requestBody.owner.id: required property "id" is missing`},
		},
		{
			name: "marked in a oneOf member only, which may not be the one that applies",
			schema: `{
  type: object,
  required: [id],
  oneOf: [{properties: {id: {type: string, readOnly: true}}}]
}`,
			body: `{}`,
			want: []string{`requestBody.id: required property "id" is missing`},
		},
		{
			name: "marked and required apart within a oneOf member, and within one inside it",
			schema: `{
  oneOf: [
    {allOf: [{properties: {id: {readOnly: true}}}, {required: [id]}, {anyOf: [{required: [id]}]}]},
    {type: string}
  ]
}`,
			body: `{}`,
		},
		{
			name: "marked around three compositions, and within the second",
			schema: `{
  properties: {id: {readOnly: true}},
  oneOf: [{anyOf: [
    {properties: {code: {readOnly: true}}, oneOf: [{anyOf: [{required: [id, code, name]}]}]}
  ]}]
}`,
			body: `{"name": "ada"}`,
		},
		{
			name:   "readOnly false",
			schema: `{type: object, required: [id], properties: {id: {type: string, readOnly: false, writeOnly: true}}}`,
			body:   `{}`,
			want:   []string{`requestBody.id: required property "id" is missing`},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			v := newTestValidator(t, readWriteSpec("3.0.3", tt.schema))
			assert.Equal(t, tt.want, requestErrors(t, v, tt.body))
		})
	}
}

// TestRequiredReadOnlyInAFormBody: the rule is the schema's, whatever the media
// type the value arrives in.
func TestRequiredReadOnlyInAFormBody(t *testing.T) {
	v := newTestValidator(t, readWriteSpec("3.0.3", userSchema))
	req := httptest.NewRequest(http.MethodPost, "/users", strings.NewReader("name=ada"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	result, err := v.ValidateRequest(req)
	require.NoError(t, err)
	assert.Equal(t, []string{`requestBody.password: required property "password" is missing`}, issueTexts(result.Errors))
}

// TestRequiredReadOnlyInAHeader: headers are read by a validator of
// their own, which follows the same rule.
func TestRequiredReadOnlyInAHeader(t *testing.T) {
	v := newTestValidator(t, `
openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /users:
    post:
      parameters:
        - name: X-User
          in: header
          schema: {type: object, required: [id, name], properties: {id: {type: string, readOnly: true}, name: {type: string}}}
      responses:
        "200": {description: ok}
`)
	req := httptest.NewRequest(http.MethodPost, "/users", nil)
	req.Header.Set("X-User", "name,ada")
	result, err := v.ValidateRequest(req)
	require.NoError(t, err)
	assert.Empty(t, result.Errors)
}

// TestRequiredReadOnlyLookupCountsSchemas: the search reads maxMarkSteps schemas,
// the property's own among them, and a mark past that is not seen.
func TestRequiredReadOnlyLookupCountsSchemas(t *testing.T) {
	for members, want := range map[int][]string{
		maxMarkSteps - 2: nil,
		maxMarkSteps - 1: {`requestBody.id: required property "id" is missing`},
	} {
		schema := "{required: [id], allOf: [" + strings.Repeat("{}, ", members-1) + "{properties: {id: {readOnly: true}}}]}"
		v := newTestValidator(t, readWriteSpec("3.0.3", schema))
		assert.Equal(t, want, requestErrors(t, v, `{}`), "%d members", members)
	}
}

// TestRequiredReadOnlyFarBelowTheBody: the scopes of a value many levels down, and
// those around it once it is done, are as they are at the top.
func TestRequiredReadOnlyFarBelowTheBody(t *testing.T) {
	const level = `{
  properties: {id: {readOnly: true}, a: %s, b: {required: [id]}},
  oneOf: [{required: [id, name]}]
}`
	schema, body := "{}", `{"name": 1}`
	var want []string
	for range 12 {
		schema = fmt.Sprintf(level, schema)
		body = `{"name": 1, "a": ` + body + `, "b": {}}`
	}
	for depth := 11; depth >= 0; depth-- {
		want = append(want, "requestBody"+strings.Repeat(".a", depth)+`.b.id: required property "id" is missing`)
	}
	v := newTestValidator(t, readWriteSpec("3.0.3", schema))
	assert.ElementsMatch(t, want, requestErrors(t, v, body))
}

// TestRequiredReadOnlyLookupEnds: a schema built in Go can hold itself in an
// allOf no value reaches, and asking whether it marks a property has to end.
func TestRequiredReadOnlyLookupEnds(t *testing.T) {
	id := &parser.Schema{Type: "string"}
	id.AllOf = []*parser.Schema{id}
	schema := &parser.Schema{Type: "object", Required: []string{"id"}, Properties: map[string]*parser.Schema{"id": id}}
	media := map[string]*parser.MediaType{"application/json": {Schema: schema}}
	doc := &parser.OAS3Document{
		OpenAPI: "3.0.3",
		Info:    &parser.Info{Title: "t", Version: "1"},
		Paths: parser.Paths{"/users": &parser.PathItem{Post: &parser.Operation{
			RequestBody: &parser.RequestBody{Content: media},
			Responses:   &parser.Responses{Codes: map[string]*parser.Response{"200": {Description: "ok"}}},
		}}},
	}
	v, err := New(&parser.ParseResult{Document: doc, Version: "3.0.3", OASVersion: parser.OASVersion303})
	require.NoError(t, err)
	assert.Equal(t, []string{`requestBody.id: required property "id" is missing`}, requestErrors(t, v, `{}`))
}

// TestSchemaValidatorAloneKeepsRequired: a SchemaValidator used by itself knows
// neither a version nor whether the value is sent or returned, so required is
// what the schema says.
func TestSchemaValidatorAloneKeepsRequired(t *testing.T) {
	schema := &parser.Schema{
		Type:     "object",
		Required: []string{"id", "password"},
		Properties: map[string]*parser.Schema{
			"id":       {Type: "string", ReadOnly: true},
			"password": {Type: "string", WriteOnly: true},
		},
	}
	errs := NewSchemaValidator().Validate(map[string]any{}, schema, "body")
	assert.Equal(t, []string{
		`body.id: required property "id" is missing`,
		`body.password: required property "password" is missing`,
	}, issueTexts(errs))
}
