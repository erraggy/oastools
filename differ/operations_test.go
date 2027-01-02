package differ

import (
	"testing"

	"github.com/erraggy/oastools/internal/docpath"
	"github.com/erraggy/oastools/parser"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// OAS 3.2 gives a Path Item a query operation and additionalOperations, wherever
// the Path Item stands.
func TestDiffComparesQueryAndAdditionalOperations(t *testing.T) {
	const head = `
openapi: 3.2.0
info: {title: T, version: "1"}
`
	const full = `
      get: {responses: {"200": {description: ok}}}
      query: {responses: {"200": {description: ok}}}
      additionalOperations:
        PURGE: {responses: {"204": {description: ok}}}
`
	const getOnly = `
      get: {responses: {"200": {description: ok}}}
`
	tests := []struct {
		name, under, path string
	}{
		{"path", head + "paths:\n    /items:", "document.paths./items"},
		{"webhook", head + "webhooks:\n    hook:", "document.webhooks.hook"},
		{"reusable path item", head + "components:\n  pathItems:\n    Item:", "document.components.pathItems.Item"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			removed := diffCaseSpecs(t, tt.under+full, tt.under+getOnly)
			assert.ElementsMatch(t, []string{
				"removed " + tt.path + ".additionalOperations.PURGE",
				"removed " + tt.path + ".query",
			}, changeSummaries(removed))
			assert.Equal(t, 2, removed.BreakingCount)

			assert.ElementsMatch(t, []string{
				"added " + tt.path + ".additionalOperations.PURGE",
				"added " + tt.path + ".query",
			}, changeSummaries(diffCaseSpecs(t, tt.under+getOnly, tt.under+full)))

			assert.Empty(t, diffCaseSpecs(t, tt.under+full, tt.under+full).Changes)
		})
	}
}

func TestDiffInsideAnAdditionalOperation(t *testing.T) {
	spec := func(code string) string {
		return `
openapi: 3.2.0
info: {title: T, version: "1"}
paths:
  /items:
    additionalOperations:
      PURGE: {responses: {"` + code + `": {description: ok}}}
`
	}
	assert.ElementsMatch(t, []string{
		"removed document.paths./items.additionalOperations.PURGE.responses[200]",
		"added document.paths./items.additionalOperations.PURGE.responses[204]",
	}, changeSummaries(diffCaseSpecs(t, spec("200"), spec("204"))))
}

// A document built in Go may name no version, and every operation it holds is
// then compared.
func TestDiffOperationsWithoutAVersion(t *testing.T) {
	d := New()
	result := &DiffResult{}
	d.diffPathItemUnified(
		&parser.PathItem{Trace: &parser.Operation{}, Query: &parser.Operation{}},
		&parser.PathItem{}, docpath.RouteOf("p"), result)
	assert.ElementsMatch(t, []string{"removed p.query", "removed p.trace"}, changeSummaries(result))
}

// OldValue and NewValue hold what was removed and what was added.
func TestDiffAdditionsAndRemovalsCarryTheirValue(t *testing.T) {
	const bare3 = `
openapi: 3.1.0
info: {title: T, version: "1"}
paths:
  /items:
    post:
      requestBody:
        content:
          application/json:
      responses:
        "200":
          description: ok
          content:
            application/json:
components:
  schemas:
    Kept: {type: string}
`
	const full3 = `
openapi: 3.1.0
info: {title: T, version: "1"}
tags: [{name: extra}]
webhooks:
  hook: {summary: s}
paths:
  /items:
    post:
      requestBody:
        content:
          application/json:
            schema: {type: object, required: [id], enum: [a]}
          text/plain: {}
      responses:
        "200":
          description: ok
          content:
            application/json:
              schema: {type: object}
            text/plain: {}
          headers:
            X-Rate: {schema: {type: integer}}
          links:
            next: {operationId: list}
components:
  schemas:
    Kept: {type: string, enum: [a], required: [id]}
    Extra: {type: string}
  securitySchemes:
    Key: {type: apiKey}
`
	const bare2 = `
swagger: "2.0"
info: {title: T, version: "1"}
paths:
  /items:
    get:
      responses:
        "200": {description: ok}
`
	const full2 = `
swagger: "2.0"
info: {title: T, version: "1"}
paths:
  /items:
    get:
      responses:
        "200":
          description: ok
          schema: {type: string}
          examples:
            application/json: a
`
	for name, pair := range map[string]struct {
		bare, full string
		count      int
	}{
		"OAS 3.1": {bare3, full3, 12},
		"OAS 2.0": {bare2, full2, 2},
	} {
		t.Run(name, func(t *testing.T) {
			removed := diffCaseSpecs(t, pair.full, pair.bare)
			require.Len(t, removed.Changes, pair.count, "%v", changeSummaries(removed))
			for _, c := range removed.Changes {
				assert.Equal(t, ChangeTypeRemoved, c.Type, c.Path)
				assert.NotNil(t, c.OldValue, c.Path+" "+c.Message)
				assert.Nil(t, c.NewValue, c.Path)
			}

			added := diffCaseSpecs(t, pair.bare, pair.full)
			require.Len(t, added.Changes, pair.count, "%v", changeSummaries(added))
			for _, c := range added.Changes {
				assert.Equal(t, ChangeTypeAdded, c.Type, c.Path)
				assert.NotNil(t, c.NewValue, c.Path+" "+c.Message)
				assert.Nil(t, c.OldValue, c.Path)
			}
		})
	}
}

// Each document's operations are read by its own version.
func TestDiffOperationsAcrossVersions(t *testing.T) {
	const older = `
openapi: 3.1.0
info: {title: T, version: "1"}
paths:
  /items:
    get: {responses: {"200": {description: ok}}}
`
	const newer = `
openapi: 3.2.0
info: {title: T, version: "1"}
paths:
  /items:
    get: {responses: {"200": {description: ok}}}
    query: {responses: {"200": {description: ok}}}
`
	assert.Contains(t, changeSummaries(diffCaseSpecs(t, older, newer)), "added document.paths./items.query")
	assert.Contains(t, changeSummaries(diffCaseSpecs(t, newer, older)), "removed document.paths./items.query")
}
