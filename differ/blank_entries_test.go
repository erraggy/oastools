package differ

import (
	"strings"
	"testing"

	"github.com/erraggy/oastools/internal/docpath"
	"github.com/erraggy/oastools/parser"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// changeSummaries renders each change as "type path", which is what a caller
// acts on, in the order the result holds them.
func changeSummaries(result *DiffResult) []string {
	out := make([]string, 0, len(result.Changes))
	for _, c := range result.Changes {
		out = append(out, string(c.Type)+" "+c.Path)
	}
	return out
}

// A map entry written with no value is an entry with nothing written, so it
// compares as an empty object rather than ending the process (#727).
func TestDiffBlankMapEntries(t *testing.T) {
	const head = `
openapi: 3.2.0
info: {title: T, version: "1"}
`
	tests := []struct {
		name string
		// full and blank are the two documents: the same entry written out and
		// written with no value.
		full, blank string
		// removed and added are what comparing full to blank, and blank to full,
		// report.
		removed, added []string
	}{
		{
			name: "path item",
			full: head + `
paths:
  /items:
    get:
      responses: {"200": {description: ok}}
`,
			blank: head + `
paths:
  /items:
`,
			removed: []string{"removed document.paths./items.get"},
			added:   []string{"added document.paths./items.get"},
		},
		{
			name: "request body media type",
			full: head + `
paths:
  /items:
    post:
      requestBody:
        content:
          application/json:
            schema: {type: string}
      responses: {"200": {description: ok}}
`,
			blank: head + `
paths:
  /items:
    post:
      requestBody:
        content:
          application/json:
      responses: {"200": {description: ok}}
`,
			removed: []string{"removed document.paths./items.post.requestBody.content.application/json.schema"},
			added:   []string{"added document.paths./items.post.requestBody.content.application/json.schema"},
		},
		{
			name: "response media type",
			full: head + `
paths:
  /items:
    get:
      responses:
        "200":
          description: ok
          content:
            application/json:
              schema: {type: string}
`,
			blank: head + `
paths:
  /items:
    get:
      responses:
        "200":
          description: ok
          content:
            application/json:
`,
			removed: []string{"removed document.paths./items.get.responses[200].content.application/json.schema"},
			added:   []string{"added document.paths./items.get.responses[200].content.application/json.schema"},
		},
		{
			name: "response header",
			full: head + `
paths:
  /items:
    get:
      responses:
        "200":
          description: ok
          headers:
            X-Rate-Limit:
              schema: {type: integer}
`,
			blank: head + `
paths:
  /items:
    get:
      responses:
        "200":
          description: ok
          headers:
            X-Rate-Limit:
`,
			removed: []string{"removed document.paths./items.get.responses[200].headers.X-Rate-Limit.schema"},
			added:   []string{"added document.paths./items.get.responses[200].headers.X-Rate-Limit.schema"},
		},
		{
			name: "response link",
			full: head + `
paths:
  /items:
    get:
      responses:
        "200":
          description: ok
          links:
            next:
              operationId: list
`,
			blank: head + `
paths:
  /items:
    get:
      responses:
        "200":
          description: ok
          links:
            next:
`,
			removed: []string{"modified document.paths./items.get.responses[200].links.next.operationId"},
			added:   []string{"modified document.paths./items.get.responses[200].links.next.operationId"},
		},
		{
			name: "security scheme",
			full: head + `
components:
  securitySchemes:
    Key:
      type: apiKey
`,
			blank: head + `
components:
  securitySchemes:
    Key:
`,
			removed: []string{"modified document.components.securitySchemes.Key.type"},
			added:   []string{"modified document.components.securitySchemes.Key.type"},
		},
		{
			name: "component media type",
			full: head + `
components:
  mediaTypes:
    Json:
      schema: {type: string}
`,
			blank: head + `
components:
  mediaTypes:
    Json:
`,
			removed: []string{"removed document.components.mediaTypes.Json.schema"},
			added:   []string{"added document.components.mediaTypes.Json.schema"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.removed, changeSummaries(diffCaseSpecs(t, tt.full, tt.blank)))
			assert.Equal(t, tt.added, changeSummaries(diffCaseSpecs(t, tt.blank, tt.full)))
			assert.Empty(t, diffCaseSpecs(t, tt.blank, tt.blank).Changes)
		})
	}
}

// An OAS 2.0 response carries its body schema itself (#726).
func TestDiffOAS2ResponseSchema(t *testing.T) {
	const head = `
swagger: "2.0"
info: {title: T, version: "1"}
paths:
  /items:
    get:
      responses:
        "200":
          description: ok
`
	const object = head + `
          schema:
            type: object
            properties:
              id: {type: string}
`
	const array = head + `
          schema:
            type: array
            items: {type: integer}
`

	t.Run("a changed schema is compared inside", func(t *testing.T) {
		result := diffCaseSpecs(t, object, array)
		assert.Contains(t, changeSummaries(result), "modified document.paths./items.get.responses[200].schema.type")
		assert.True(t, result.HasBreakingChanges)
	})

	t.Run("added", func(t *testing.T) {
		result := diffCaseSpecs(t, head, object)
		require.Equal(t, []string{"added document.paths./items.get.responses[200].schema"}, changeSummaries(result))
		assert.Equal(t, SeverityInfo, result.Changes[0].Severity)
	})

	t.Run("removed", func(t *testing.T) {
		result := diffCaseSpecs(t, object, head)
		require.Equal(t, []string{"removed document.paths./items.get.responses[200].schema"}, changeSummaries(result))
		assert.Equal(t, SeverityError, result.Changes[0].Severity)
	})

	t.Run("default response", func(t *testing.T) {
		asDefault := func(spec string) string { return strings.Replace(spec, `"200":`, "default:", 1) }
		assert.Contains(t, changeSummaries(diffCaseSpecs(t, asDefault(object), asDefault(array))),
			"modified document.paths./items.get.responses[default].schema.type")
	})

	t.Run("unchanged", func(t *testing.T) {
		assert.Empty(t, diffCaseSpecs(t, object, object).Changes)
	})

	// Across versions the schema has moved under content, so its absence from
	// the response itself is not a removal.
	t.Run("not compared against OAS 3.x", func(t *testing.T) {
		const converted = `
openapi: 3.0.3
info: {title: T, version: "1"}
paths:
  /items:
    get:
      responses:
        "200":
          description: ok
          content:
            application/json:
              schema:
                type: object
                properties:
                  id: {type: string}
`
		for _, pair := range [][2]string{{object, converted}, {converted, object}} {
			result := diffCaseSpecs(t, pair[0], pair[1])
			require.NotEmpty(t, result.Changes)
			for _, c := range result.Changes {
				assert.NotContains(t, c.Path, "responses[200].schema")
			}
		}
	})
}

// No decoder yields a nil response, but a document built in Go can hold one.
func TestDiffNilResponseInABuiltDocument(t *testing.T) {
	d := New()
	result := &DiffResult{}
	d.diffResponsesUnified(
		&parser.Responses{Codes: map[string]*parser.Response{"200": nil}},
		&parser.Responses{Codes: map[string]*parser.Response{"200": {Description: "ok"}}},
		docpath.RouteOf("r"), result)
	assert.Equal(t, []string{"modified r[200].description"}, changeSummaries(result))
}

func TestDiffBlankAndRemovedWebhooks(t *testing.T) {
	const none = `
openapi: 3.1.0
info: {title: T, version: "1"}
webhooks: {}
`
	const full = `
openapi: 3.1.0
info: {title: T, version: "1"}
webhooks:
  added:
    post: {responses: {"200": {description: ok}}}
`
	const blank = `
openapi: 3.1.0
info: {title: T, version: "1"}
webhooks:
  added:
`
	assert.Equal(t, []string{"removed document.webhooks.added.post"}, changeSummaries(diffCaseSpecs(t, full, blank)))
	assert.Equal(t, []string{"added document.webhooks.added.post"}, changeSummaries(diffCaseSpecs(t, blank, full)))
	assert.Empty(t, diffCaseSpecs(t, blank, blank).Changes)
	assert.Equal(t, []string{"removed document.webhooks.added"}, changeSummaries(diffCaseSpecs(t, full, none)))
}
