package validator

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

// TestARefToAnotherOperationsParameterIsFollowedInEveryOrder checks that a
// $ref into another path's inline parameters, written directly or reached
// through reusable parameters, gives each rule the same verdict whatever order
// the paths are visited in. The rules share one resolver that learns inline
// parameters as they are read, and Go ranges the paths map in a different
// order each run, so each document is validated 50 times.
func TestARefToAnotherOperationsParameterIsFollowedInEveryOrder(t *testing.T) {
	tests := []struct {
		name   string
		spec   string
		marker string
		want   []string
	}{
		{
			name: "duplicate rule, OAS 3.x, direct",
			spec: `
openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /p:
    get:
      description: d
      parameters:
        - {name: id, in: query, schema: {type: string}}
      responses: {"200": {description: ok}}
  /q:
    get:
      description: d
      parameters:
        - $ref: '#/paths/~1p/get/parameters/0'
        - {name: id, in: query, schema: {type: string}}
      responses: {"200": {description: ok}}
  /r:
    get:
      description: d
      parameters:
        - $ref: '#/paths/~1p/get/parameters/0'
        - {name: z, in: query, schema: {type: string}}
      responses: {"200": {description: ok}}
`,
			marker: "Duplicate parameter",
			want: []string{
				"paths./q.get.parameters[1]: Duplicate parameter 'id' in 'query' (first at parameters[0])",
			},
		},
		{
			name: "duplicate rule, OAS 3.x, through a reusable parameter",
			spec: `
openapi: 3.0.3
info: {title: t, version: "1"}
components:
  parameters:
    X: {$ref: '#/paths/~1p/get/parameters/0'}
paths:
  /p:
    get:
      description: d
      parameters:
        - {name: id, in: query, schema: {type: string}}
      responses: {"200": {description: ok}}
  /q:
    get:
      description: d
      parameters:
        - $ref: '#/components/parameters/X'
        - {name: id, in: query, schema: {type: string}}
      responses: {"200": {description: ok}}
  /r:
    get:
      description: d
      parameters:
        - $ref: '#/paths/~1p/get/parameters/0'
        - {name: z, in: query, schema: {type: string}}
      responses: {"200": {description: ok}}
`,
			marker: "Duplicate parameter",
			want: []string{
				"paths./q.get.parameters[1]: Duplicate parameter 'id' in 'query' (first at parameters[0])",
			},
		},
		{
			name: "duplicate rule, OAS 3.x, through two reusable parameters",
			spec: `
openapi: 3.0.3
info: {title: t, version: "1"}
components:
  parameters:
    X: {$ref: '#/components/parameters/Y'}
    Y: {$ref: '#/paths/~1p/get/parameters/0'}
paths:
  /p:
    get:
      description: d
      parameters:
        - {name: id, in: query, schema: {type: string}}
      responses: {"200": {description: ok}}
  /q:
    get:
      description: d
      parameters:
        - $ref: '#/components/parameters/X'
        - {name: id, in: query, schema: {type: string}}
      responses: {"200": {description: ok}}
  /r:
    get:
      description: d
      parameters:
        - $ref: '#/paths/~1p/get/parameters/0'
        - {name: z, in: query, schema: {type: string}}
      responses: {"200": {description: ok}}
`,
			marker: "Duplicate parameter",
			want: []string{
				"paths./q.get.parameters[1]: Duplicate parameter 'id' in 'query' (first at parameters[0])",
			},
		},
		{
			name: "duplicate rule, OAS 3.x, into a path item's own list",
			spec: `
openapi: 3.0.3
info: {title: t, version: "1"}
components:
  parameters:
    X: {$ref: '#/paths/~1p/parameters/0'}
paths:
  /p:
    parameters:
      - {name: id, in: query, schema: {type: string}}
    get:
      description: d
      responses: {"200": {description: ok}}
  /q:
    get:
      description: d
      parameters:
        - $ref: '#/components/parameters/X'
        - {name: id, in: query, schema: {type: string}}
      responses: {"200": {description: ok}}
  /r:
    get:
      description: d
      parameters:
        - $ref: '#/paths/~1p/parameters/0'
        - {name: z, in: query, schema: {type: string}}
      responses: {"200": {description: ok}}
`,
			marker: "Duplicate parameter",
			want: []string{
				"paths./q.get.parameters[1]: Duplicate parameter 'id' in 'query' (first at parameters[0])",
			},
		},
		{
			name: "duplicate rule, OAS 2.0, direct",
			spec: `
swagger: "2.0"
info: {title: t, version: "1"}
paths:
  /p:
    get:
      description: d
      parameters:
        - {name: id, in: query, type: string}
      responses: {"200": {description: ok}}
  /q:
    get:
      description: d
      parameters:
        - $ref: '#/paths/~1p/get/parameters/0'
        - {name: id, in: query, type: string}
      responses: {"200": {description: ok}}
  /r:
    get:
      description: d
      parameters:
        - $ref: '#/paths/~1p/get/parameters/0'
        - {name: z, in: query, type: string}
      responses: {"200": {description: ok}}
`,
			marker: "Duplicate parameter",
			want: []string{
				"paths./q.get.parameters[1]: Duplicate parameter 'id' in 'query' (first at parameters[0])",
			},
		},
		{
			name: "duplicate rule, OAS 2.0, through a reusable parameter",
			spec: `
swagger: "2.0"
info: {title: t, version: "1"}
parameters:
  X: {$ref: '#/paths/~1p/get/parameters/0'}
paths:
  /p:
    get:
      description: d
      parameters:
        - {name: id, in: query, type: string}
      responses: {"200": {description: ok}}
  /q:
    get:
      description: d
      parameters:
        - $ref: '#/parameters/X'
        - {name: id, in: query, type: string}
      responses: {"200": {description: ok}}
  /r:
    get:
      description: d
      parameters:
        - $ref: '#/paths/~1p/get/parameters/0'
        - {name: z, in: query, type: string}
      responses: {"200": {description: ok}}
`,
			marker: "Duplicate parameter",
			want: []string{
				"paths./q.get.parameters[1]: Duplicate parameter 'id' in 'query' (first at parameters[0])",
			},
		},
		{
			name: "duplicate rule, OAS 2.0, through two reusable parameters",
			spec: `
swagger: "2.0"
info: {title: t, version: "1"}
parameters:
  X: {$ref: '#/parameters/Y'}
  Y: {$ref: '#/paths/~1p/get/parameters/0'}
paths:
  /p:
    get:
      description: d
      parameters:
        - {name: id, in: query, type: string}
      responses: {"200": {description: ok}}
  /q:
    get:
      description: d
      parameters:
        - $ref: '#/parameters/X'
        - {name: id, in: query, type: string}
      responses: {"200": {description: ok}}
  /r:
    get:
      description: d
      parameters:
        - $ref: '#/paths/~1p/get/parameters/0'
        - {name: z, in: query, type: string}
      responses: {"200": {description: ok}}
`,
			marker: "Duplicate parameter",
			want: []string{
				"paths./q.get.parameters[1]: Duplicate parameter 'id' in 'query' (first at parameters[0])",
			},
		},
		{
			name: "runtime expression, two paths",
			spec: `
openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /p:
    get:
      operationId: pget
      parameters:
        - {name: X, in: header, schema: {type: string}}
      responses:
        "200": {description: ok}
  /q:
    parameters:
      - $ref: '#/paths/~1p/get/parameters/0'
    get:
      responses:
        "200":
          description: ok
          links:
            L:
              operationId: pget
              parameters:
                X: '$request.header.Y'
`,
			marker: "does not declare",
			want: []string{
				"paths./q.get.responses.200.links.L.parameters.X: Runtime expression names the header parameter \"Y\", which the operation does not declare (request parameters MUST be declared in the parameters of the parent operation)",
			},
		},
		{
			name: "runtime expression, three paths",
			spec: `
openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /p:
    get:
      operationId: pget
      parameters:
        - {name: X, in: header, schema: {type: string}}
      responses:
        "200": {description: ok}
  /q:
    parameters:
      - $ref: '#/paths/~1p/get/parameters/0'
    get:
      responses:
        "200":
          description: ok
          links:
            L:
              operationId: pget
              parameters:
                X: '$request.header.Y'
  /r:
    parameters:
      - $ref: '#/paths/~1p/get/parameters/0'
      - {name: z, in: query, schema: {type: string}}
    get:
      responses:
        "200": {description: ok}
`,
			marker: "does not declare",
			want: []string{
				"paths./q.get.responses.200.links.L.parameters.X: Runtime expression names the header parameter \"Y\", which the operation does not declare (request parameters MUST be declared in the parameters of the parent operation)",
			},
		},
		{
			name: "runtime expression, through a reusable parameter",
			spec: `
openapi: 3.0.3
info: {title: t, version: "1"}
components:
  parameters:
    X: {$ref: '#/paths/~1p/get/parameters/0'}
paths:
  /p:
    get:
      operationId: pget
      parameters:
        - {name: X, in: header, schema: {type: string}}
      responses:
        "200": {description: ok}
  /q:
    parameters:
      - $ref: '#/components/parameters/X'
    get:
      responses:
        "200":
          description: ok
          links:
            L:
              operationId: pget
              parameters:
                X: '$request.header.Y'
  /r:
    parameters:
      - $ref: '#/paths/~1p/get/parameters/0'
      - {name: z, in: query, schema: {type: string}}
    get:
      responses:
        "200": {description: ok}
`,
			marker: "does not declare",
			want: []string{
				"paths./q.get.responses.200.links.L.parameters.X: Runtime expression names the header parameter \"Y\", which the operation does not declare (request parameters MUST be declared in the parameters of the parent operation)",
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for range 50 {
				var got []string
				for _, e := range validationErrors(t, tt.spec) {
					if strings.Contains(e, tt.marker) {
						got = append(got, e)
					}
				}
				if !assert.Equal(t, tt.want, got) {
					return
				}
			}
		})
	}
}
