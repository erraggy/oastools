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
			name: "component parameter renamed and moved",
			source: oas3 + `
components:
  parameters:
    Q: {name: q, in: query, schema: {type: string}}
`,
			target: oas3 + `
components:
  parameters:
    Q: {name: query, in: header, schema: {type: string}}
`,
			want: []string{
				"modified document.components.parameters.Q.in",
				"modified document.components.parameters.Q.name",
			},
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
	}{
		{"response", head + "components:\n  responses: {}\n", head + "components:\n  responses:\n    A:\n", "document.components.responses.A"},
		{"request body", head + "components:\n  requestBodies: {}\n", head + "components:\n  requestBodies:\n    A:\n", "document.components.requestBodies.A"},
		{"header", head + "components:\n  headers: {}\n", head + "components:\n  headers:\n    A:\n", "document.components.headers.A"},
		{"link", head + "components:\n  links: {}\n", head + "components:\n  links:\n    A:\n", "document.components.links.A"},
		{"parameter", head + "components:\n  parameters: {}\n", head + "components:\n  parameters:\n    A:\n", "document.components.parameters.A"},
		{"path item", head + "components:\n  pathItems: {}\n", head + "components:\n  pathItems:\n    A:\n", "document.components.pathItems.A"},
		{"OAS 2.0 parameter", oas2, oas2 + "parameters:\n  A:\n", "document.parameters.A"},
		{"OAS 2.0 response", oas2, oas2 + "responses:\n  A:\n", "document.responses.A"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			added := diffCaseSpecs(t, tt.empty, tt.blank)
			assert.Equal(t, []string{"added " + tt.path}, changeSummaries(added))
			assert.False(t, added.HasBreakingChanges)

			removed := diffCaseSpecs(t, tt.blank, tt.empty)
			require.Equal(t, []string{"removed " + tt.path}, changeSummaries(removed))
			assert.Equal(t, SeverityWarning, removed.Changes[0].Severity)

			assert.Empty(t, diffCaseSpecs(t, tt.blank, tt.blank).Changes)
		})
	}
}

// A parameter definition that is itself a $ref declares no name or location, so
// neither has changed.
func TestDiffParameterDefinitionAliasHasNoNameOfItsOwn(t *testing.T) {
	const head = `
openapi: 3.0.3
info: {title: T, version: "1"}
components:
  parameters:
    Q: {name: q, in: query, schema: {type: string}}
`
	result := diffCaseSpecs(t, head+`
    Alias: {name: q, in: query, schema: {type: string}}
`, head+`
    Alias: {$ref: "#/components/parameters/Q"}
`)
	for _, summary := range changeSummaries(result) {
		assert.NotContains(t, []string{
			"modified document.components.parameters.Alias.in",
			"modified document.components.parameters.Alias.name",
		}, summary)
	}
}
