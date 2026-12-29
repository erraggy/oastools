package joiner

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/erraggy/oastools/internal/pathcosttest"
	"github.com/erraggy/oastools/parser"
)

// The graph of what refers to a schema follows each $ref and asks of no place
// where it is, so an encoding under a long name costs none of the name for the
// encodings it holds.
func TestBuildingTheRefGraphCostsNoPathTextPerEncoding(t *testing.T) {
	const template = `openapi: 3.2.0
info: {title: t, version: "1"}
paths:
  /p:
    post:
      requestBody:
        content:
          multipart/form-data:
            encoding:
              LONG:
                encoding:
                  eEACH: {headers: {X-H: {schema: {$ref: '#/components/schemas/S'}}}}
      responses:
        "200": {description: ok}
components:
  schemas:
    S: {type: object}
`
	pathcosttest.Check(t, template, 0, func(doc []byte) func() {
		parsed, err := parser.ParseWithOptions(parser.WithBytes(doc))
		require.NoError(t, err)
		oas3, ok := parsed.OAS3Document()
		require.True(t, ok)
		return func() {
			graph := buildRefGraphOAS3(oas3, oas3.OASVersion)
			require.Len(t, graph.operationRefs["S"], pathcosttest.Count)
		}
	})
}
