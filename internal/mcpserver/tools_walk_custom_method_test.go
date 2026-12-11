package mcpserver

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// customMethodSpec holds one custom method, written in mixed case so that a
// tool changing its capitalization shows.
const customMethodSpec = `openapi: "3.2.0"
info:
  title: Cache
  version: "1.0"
paths:
  /cache:
    additionalOperations:
      Purge:
        operationId: purgeCache
        parameters:
          - name: scope
            in: query
            schema:
              type: string
        responses:
          "204":
            description: Purged
            headers:
              X-Purged:
                schema:
                  type: integer
`

func TestWalkToolsKeepACustomMethodsCapitalization(t *testing.T) {
	spec := specInput{Content: customMethodSpec}
	for _, detail := range []bool{false, true} {
		name := "summary"
		if detail {
			name = "detail"
		}
		t.Run(name, func(t *testing.T) {
			_, operations := callWalkOperations(t, walkOperationsInput{Spec: spec, Detail: detail})
			_, parameters := callWalkParameters(t, walkParametersInput{Spec: spec, Detail: detail})
			_, responses := callWalkResponses(t, walkResponsesInput{Spec: spec, Detail: detail})
			_, headers := callWalkHeaders(t, walkHeadersInput{Spec: spec, Detail: detail})

			outputs := map[string]any{
				"operations": operations,
				"parameters": parameters,
				"responses":  responses,
				"headers":    headers,
			}
			for tool, output := range outputs {
				data, err := json.Marshal(output)
				require.NoError(t, err)
				assert.Contains(t, string(data), `"method":"Purge"`, tool)
			}
		})
	}
}

func TestWalkToolsGroupByACustomMethodsCapitalization(t *testing.T) {
	spec := specInput{Content: customMethodSpec}

	_, operations := callWalkOperations(t, walkOperationsInput{Spec: spec, GroupBy: "method"})
	data, err := json.Marshal(operations)
	require.NoError(t, err)
	assert.Contains(t, string(data), `"Purge"`)

	_, responses := callWalkResponses(t, walkResponsesInput{Spec: spec, GroupBy: "method"})
	data, err = json.Marshal(responses)
	require.NoError(t, err)
	assert.Contains(t, string(data), `"Purge"`)
}
