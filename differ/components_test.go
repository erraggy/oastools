package differ

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A reusable definition is compared where it is declared, as is a webhook
// present in both documents (#581).
func TestDiffReusableDefinitionsAndWebhooks(t *testing.T) {
	const oas3 = `
openapi: 3.1.0
info: {title: T, version: "1"}
`
	const oas2 = `
swagger: "2.0"
info: {title: T, version: "1"}
paths: {}
`
	tests := []struct {
		name           string
		source, target string
		want           []string
		breaking       bool
	}{
		{
			name: "component response",
			source: oas3 + `
components:
  responses:
    List: {description: ok, content: {application/json: {schema: {type: array}}}}
`,
			target: oas3 + `
components:
  responses:
    List: {description: ok, content: {application/json: {schema: {type: object}}}}
`,
			want:     []string{"modified document.components.responses.List.content.application/json.schema.type"},
			breaking: true,
		},
		{
			name: "component request body",
			source: oas3 + `
components:
  requestBodies:
    Item: {content: {application/json: {schema: {type: object}}}}
`,
			target: oas3 + `
components:
  requestBodies:
    Item: {required: true, content: {application/json: {schema: {type: object}}}}
`,
			want:     []string{"modified document.components.requestBodies.Item.required"},
			breaking: true,
		},
		{
			name: "component header",
			source: oas3 + `
components:
  headers:
    Rate: {schema: {type: integer}}
`,
			target: oas3 + `
components:
  headers:
    Rate: {schema: {type: string}}
`,
			want:     []string{"modified document.components.headers.Rate.schema.type"},
			breaking: true,
		},
		{
			name: "component link",
			source: oas3 + `
components:
  links:
    Self: {operationId: get}
`,
			target: oas3 + `
components:
  links:
    Self: {operationId: list}
`,
			want: []string{"modified document.components.links.Self.operationId"},
		},
		{
			name: "component parameter",
			source: oas3 + `
components:
  parameters:
    Q: {name: q, in: query, schema: {type: string}}
`,
			target: oas3 + `
components:
  parameters:
    Q: {name: q, in: query, schema: {type: integer}}
`,
			want:     []string{"modified document.components.parameters.Q.schema.type"},
			breaking: true,
		},
		{
			name: "component parameter renamed",
			source: oas3 + `
components:
  parameters:
    Q: {name: q, in: query, schema: {type: string}}
`,
			target: oas3 + `
components:
  parameters:
    Q: {name: query, in: query, schema: {type: string}}
`,
			want:     []string{"modified document.components.parameters.Q.name"},
			breaking: true,
		},
		{
			name: "component parameter moved",
			source: oas3 + `
components:
  parameters:
    Q: {name: q, in: query, schema: {type: string}}
`,
			target: oas3 + `
components:
  parameters:
    Q: {name: q, in: header, schema: {type: string}}
`,
			want:     []string{"modified document.components.parameters.Q.in"},
			breaking: true,
		},
		{
			name: "a header parameter's name ignores case",
			source: oas3 + `
components:
  parameters:
    Trace: {name: X-Trace, in: header, schema: {type: string}}
`,
			target: oas3 + `
components:
  parameters:
    Trace: {name: x-trace, in: header, schema: {type: string}}
`,
		},
		{
			name: "component path item",
			source: oas3 + `
components:
  pathItems:
    Ping: {get: {responses: {"200": {description: ok}}}}
`,
			target: oas3 + `
components:
  pathItems:
    Ping: {delete: {responses: {"200": {description: ok}}}}
`,
			want: []string{
				"added document.components.pathItems.Ping.delete",
				"removed document.components.pathItems.Ping.get",
			},
			breaking: true,
		},
		{
			name: "webhook",
			source: oas3 + `
webhooks:
  added:
    post:
      requestBody: {content: {application/json: {schema: {type: object}}}}
      responses: {"200": {description: ok}}
`,
			target: oas3 + `
webhooks:
  added:
    post:
      requestBody: {content: {application/json: {schema: {type: integer}}}}
      responses: {"200": {description: ok}}
`,
			want:     []string{"modified document.webhooks.added.post.requestBody.content.application/json.schema.type"},
			breaking: true,
		},
		{
			name: "OAS 2.0 parameter definition",
			source: oas2 + `
parameters:
  Q: {name: q, in: query, type: string}
`,
			target: oas2 + `
parameters:
  Q: {name: q, in: query, type: integer}
`,
			want:     []string{"modified document.parameters.Q.type"},
			breaking: true,
		},
		{
			name: "OAS 2.0 response definition",
			source: oas2 + `
responses:
  List: {description: ok, schema: {type: array}}
`,
			target: oas2 + `
responses:
  List: {description: ok, schema: {type: object}}
`,
			want:     []string{"modified document.responses.List.schema.type"},
			breaking: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := diffCaseSpecs(t, tt.source, tt.target)
			assert.ElementsMatch(t, tt.want, changeSummaries(result))
			assert.Equal(t, tt.breaking, result.HasBreakingChanges)
			assert.Empty(t, diffCaseSpecs(t, tt.source, tt.source).Changes)
		})
	}
}

// Adding or removing a reusable definition changes nothing on the wire by
// itself, and one written with no value compares as an empty one.
func TestDiffReusableDefinitionAddedRemovedAndBlank(t *testing.T) {
	const head = `
openapi: 3.1.0
info: {title: T, version: "1"}
`
	const oas2 = `
swagger: "2.0"
info: {title: T, version: "1"}
paths: {}
`
	tests := []struct {
		name string
		// empty declares the map without the entry, and blank writes the entry
		// with no value.
		empty, blank, path string
		category           ChangeCategory
	}{
		{"response", head + `
components:
  responses: {}
`, head + `
components:
  responses:
    A:
`, "document.components.responses.A", CategoryResponse},
		{"request body", head + `
components:
  requestBodies: {}
`, head + `
components:
  requestBodies:
    A:
`, "document.components.requestBodies.A", CategoryRequestBody},
		{"header", head + `
components:
  headers: {}
`, head + `
components:
  headers:
    A:
`, "document.components.headers.A", CategoryResponse},
		{"link", head + `
components:
  links: {}
`, head + `
components:
  links:
    A:
`, "document.components.links.A", CategoryResponse},
		{"parameter", head + `
components:
  parameters: {}
`, head + `
components:
  parameters:
    A:
`, "document.components.parameters.A", CategoryParameter},
		{"path item", head + `
components:
  pathItems: {}
`, head + `
components:
  pathItems:
    A:
`, "document.components.pathItems.A", CategoryEndpoint},
		{"OAS 2.0 parameter", oas2, oas2 + `
parameters:
  A:
`, "document.parameters.A", CategoryParameter},
		{"OAS 2.0 response", oas2, oas2 + `
responses:
  A:
`, "document.responses.A", CategoryResponse},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			added := diffCaseSpecs(t, tt.empty, tt.blank)
			require.Equal(t, []string{"added " + tt.path}, changeSummaries(added))
			assert.Equal(t, SeverityInfo, added.Changes[0].Severity)
			assert.Equal(t, tt.category, added.Changes[0].Category)

			removed := diffCaseSpecs(t, tt.blank, tt.empty)
			require.Equal(t, []string{"removed " + tt.path}, changeSummaries(removed))
			assert.Equal(t, SeverityWarning, removed.Changes[0].Severity)
			assert.Equal(t, tt.category, removed.Changes[0].Category)

			assert.Empty(t, diffCaseSpecs(t, tt.blank, tt.blank).Changes)
		})
	}
}

// Moving a definition behind a $ref, with the same content, changes nothing a
// client sends or receives.
func TestDiffDefinitionMovedBehindRef(t *testing.T) {
	const oas3 = `
openapi: 3.1.0
info: {title: T, version: "1"}
components:
`
	const oas2 = `
swagger: "2.0"
info: {title: T, version: "1"}
paths: {}
`
	tests := []struct {
		name          string
		inline, moved string
	}{
		{"parameter", oas3 + `
  parameters:
    A: {name: q, in: query, required: true, schema: {type: string}}
    B: {name: q, in: query, required: true, schema: {type: string}}
`, oas3 + `
  parameters:
    A: {$ref: "#/components/parameters/B"}
    B: {name: q, in: query, required: true, schema: {type: string}}
`},
		{"request body", oas3 + `
  requestBodies:
    A: {required: true, content: {application/json: {schema: {type: object}}}}
    B: {required: true, content: {application/json: {schema: {type: object}}}}
`, oas3 + `
  requestBodies:
    A: {$ref: "#/components/requestBodies/B"}
    B: {required: true, content: {application/json: {schema: {type: object}}}}
`},
		{"response", oas3 + `
  responses:
    A: {description: ok, content: {application/json: {schema: {type: object}}}}
    B: {description: ok, content: {application/json: {schema: {type: object}}}}
`, oas3 + `
  responses:
    A: {$ref: "#/components/responses/B"}
    B: {description: ok, content: {application/json: {schema: {type: object}}}}
`},
		{"header", oas3 + `
  headers:
    A: {required: true, schema: {type: string}}
    B: {required: true, schema: {type: string}}
`, oas3 + `
  headers:
    A: {$ref: "#/components/headers/B"}
    B: {required: true, schema: {type: string}}
`},
		{"link", oas3 + `
  links:
    A: {operationId: get}
    B: {operationId: get}
`, oas3 + `
  links:
    A: {$ref: "#/components/links/B"}
    B: {operationId: get}
`},
		{"path item", oas3 + `
  pathItems:
    A: {get: {responses: {"200": {description: ok}}}}
    B: {get: {responses: {"200": {description: ok}}}}
`, oas3 + `
  pathItems:
    A: {$ref: "#/components/pathItems/B"}
    B: {get: {responses: {"200": {description: ok}}}}
`},
		{"media type", oas3 + `
  mediaTypes:
    A: {schema: {type: string}}
    B: {schema: {type: string}}
`, oas3 + `
  mediaTypes:
    A: {$ref: "#/components/mediaTypes/B"}
    B: {schema: {type: string}}
`},
		{"webhook", oas3 + `
  pathItems:
    B: {get: {responses: {"200": {description: ok}}}}
webhooks:
  A: {get: {responses: {"200": {description: ok}}}}
`, oas3 + `
  pathItems:
    B: {get: {responses: {"200": {description: ok}}}}
webhooks:
  A: {$ref: "#/components/pathItems/B"}
`},
		{"OAS 2.0 parameter", oas2 + `
parameters:
  A: {name: q, in: query, type: string}
  B: {name: q, in: query, type: string}
`, oas2 + `
parameters:
  A: {$ref: "#/parameters/B"}
  B: {name: q, in: query, type: string}
`},
		{"OAS 2.0 response", oas2 + `
responses:
  A: {description: ok, schema: {type: object}}
  B: {description: ok, schema: {type: object}}
`, oas2 + `
responses:
  A: {$ref: "#/responses/B"}
  B: {description: ok, schema: {type: object}}
`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Empty(t, diffCaseSpecs(t, tt.inline, tt.moved).Changes)
			assert.Empty(t, diffCaseSpecs(t, tt.moved, tt.inline).Changes)
		})
	}
}

// OAS 2.0 gives a body parameter's name no effect, so renaming one is no change
// and the body is still compared.
func TestDiffBodyParameterNameHasNoEffect(t *testing.T) {
	const head = `
swagger: "2.0"
info: {title: T, version: "1"}
`
	spec := func(name, schemaType string) string {
		return head + `
parameters:
  Pet: {name: ` + name + `, in: body, required: true, schema: {type: object}}
paths:
  /pets:
    post:
      parameters:
        - {name: ` + name + `, in: body, required: true, schema: {type: ` + schemaType + `}}
      responses: {"200": {description: ok}}
`
	}
	assert.Empty(t, diffCaseSpecs(t, spec("pet", "object"), spec("body", "object")).Changes)
	assert.Equal(t, []string{"modified document.paths./pets.post.parameters[pet:body].schema.type"},
		changeSummaries(diffCaseSpecs(t, spec("pet", "object"), spec("body", "string"))))
}

// Dropping or adding the whole Components Object is graded by what it held.
func TestDiffWholeComponentsObject(t *testing.T) {
	const bare = `
openapi: 3.0.3
info: {title: T, version: "1"}
paths: {}
`
	const parameters = bare + `
components:
  parameters:
    Q: {name: q, in: query, schema: {type: string}}
`
	const schemas = bare + `
components:
  schemas:
    A: {type: string}
`
	removed := diffCaseSpecs(t, parameters, bare)
	assert.Equal(t, []string{"removed document.components.parameters.Q"}, changeSummaries(removed))
	assert.False(t, removed.HasBreakingChanges)

	assert.Equal(t, []string{"added document.components.parameters.Q"}, changeSummaries(diffCaseSpecs(t, bare, parameters)))

	schemaRemoved := diffCaseSpecs(t, schemas, bare)
	assert.Equal(t, []string{"removed document.components.schemas.A"}, changeSummaries(schemaRemoved))
	assert.True(t, schemaRemoved.HasBreakingChanges)
}

// Where both documents write a $ref, what stands beside it is still compared.
func TestDiffBesideARefInBothDocuments(t *testing.T) {
	const head = `
openapi: 3.1.0
info: {title: T, version: "1"}
components:
  pathItems:
    B: {summary: b}
`
	source := head + `
    A:
      $ref: "#/components/pathItems/B"
      get: {responses: {"200": {description: ok}}}
`
	target := head + `
    A:
      $ref: "#/components/pathItems/B"
`
	assert.Equal(t, []string{"removed document.components.pathItems.A.get"},
		changeSummaries(diffCaseSpecs(t, source, target)))
}

// A definition that is a $ref names no parameter itself, so pointing it at an
// identical definition changes nothing.
func TestDiffRetargetedDefinitionAlias(t *testing.T) {
	const head = `
openapi: 3.0.3
info: {title: T, version: "1"}
components:
  parameters:
    V1: {name: limit, in: query, schema: {type: integer}}
    V2: {name: limit, in: query, schema: {type: integer}}
`
	v1 := head + `
    Limit: {$ref: "#/components/parameters/V1"}
`
	v2 := head + `
    Limit: {$ref: "#/components/parameters/V2"}
`
	assert.Empty(t, diffCaseSpecs(t, v1, v2).Changes)
	assert.Empty(t, diffCaseSpecs(t, v1, v1).Changes)
}
