package differ

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

const headerSchemaBase = `
openapi: 3.0.3
info: {title: T, version: "1"}
paths:
  /pets:
    get:
      responses:
        "200":
          description: OK
          headers:
            X-Rate:
              schema: {type: integer}
`

// A response header's schema says what the header carries, so a change to it is
// a change to the response.
func TestDiffResponseHeaderSchema(t *testing.T) {
	t.Run("schema type changed", func(t *testing.T) {
		result := diffCaseSpecs(t, headerSchemaBase, strings.Replace(headerSchemaBase, "type: integer", "type: string", 1))
		var found bool
		for _, c := range result.Changes {
			if containsAll(c.Path, "headers.X-Rate.schema") {
				found = true
			}
		}
		assert.True(t, found, "got: %v", result.Changes)
	})

	t.Run("schema removed", func(t *testing.T) {
		result := diffCaseSpecs(t, headerSchemaBase, strings.Replace(headerSchemaBase, "schema: {type: integer}", "description: rate", 1))
		var removed bool
		for _, c := range result.Changes {
			if containsAll(c.Path, "headers.X-Rate.schema") && c.Type == ChangeTypeRemoved {
				removed = true
			}
		}
		assert.True(t, removed, "got: %v", result.Changes)
	})

	t.Run("schema added", func(t *testing.T) {
		result := diffCaseSpecs(t, strings.Replace(headerSchemaBase, "schema: {type: integer}", "description: rate", 1), headerSchemaBase)
		var added bool
		for _, c := range result.Changes {
			if containsAll(c.Path, "headers.X-Rate.schema") && c.Type == ChangeTypeAdded {
				added = true
			}
		}
		assert.True(t, added, "got: %v", result.Changes)
	})

	t.Run("an unchanged schema reports nothing", func(t *testing.T) {
		assert.Empty(t, diffCaseSpecs(t, headerSchemaBase, headerSchemaBase).Changes)
	})
}
