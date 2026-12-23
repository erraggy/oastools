package validator

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/erraggy/oastools/parser"
)

// A schema named only from an extension that carries an OAS 3.2 field is used by
// the operation holding the extension.
func TestOperationContextFollowsCarriedFields(t *testing.T) {
	parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(`
openapi: 3.1.0
info: {title: t, version: "1"}
paths:
  /a:
    get:
      operationId: getA
      responses:
        "200":
          description: ok
          content:
            multipart/mixed:
              x-item-schema: {type: object, properties: {p: {$ref: '#/components/schemas/Item'}}}
              x-item-encoding:
                headers:
                  X-H: {schema: {$ref: '#/components/schemas/Head'}}
components:
  schemas:
    Item: {type: string, minLength: 2, maxLength: 1}
    Head: {type: string, minLength: 2, maxLength: 1}
    Unused: {type: string, minLength: 2, maxLength: 1}
`)))
	require.NoError(t, err)
	result, err := ValidateWithOptions(WithParsed(*parsed))
	require.NoError(t, err)
	got := map[string]string{}
	for _, issue := range result.Warnings {
		if name, ok := strings.CutPrefix(issue.Path, "components.schemas."); ok {
			require.NotNil(t, issue.OperationContext)
			got[name] = issue.OperationContext.String()
		}
	}
	assert.Equal(t, map[string]string{
		"Item": "(operationId: getA)", "Head": "(operationId: getA)", "Unused": "(unused component)",
	}, got)
}
