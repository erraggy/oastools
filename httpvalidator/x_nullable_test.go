package httpvalidator

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/erraggy/oastools/parser"
)

// OAS 2.0 has no keyword for null, and x-nullable is how its documents say a
// value may be null. Later versions have their own spelling and do not read it.
func TestXNullableAdmitsNullInOAS2Only(t *testing.T) {
	tests := []struct {
		name      string
		spec      string
		nullValid bool
	}{
		{
			name: "OAS 2.0 with x-nullable true",
			spec: `
swagger: "2.0"
info: {title: t, version: "1"}
paths:
  /a:
    post:
      consumes: [application/json]
      parameters:
        - name: body
          in: body
          schema:
            type: object
            properties:
              tag: {type: string, x-nullable: true}
              plain: {type: string}
      responses: {"200": {description: ok}}
`,
			nullValid: true,
		},
		{
			name: "OAS 2.0 with x-nullable true beside an allOf",
			spec: `
swagger: "2.0"
info: {title: t, version: "1"}
paths:
  /a:
    post:
      consumes: [application/json]
      parameters:
        - name: body
          in: body
          schema:
            type: object
            properties:
              tag:
                allOf: [{$ref: '#/definitions/Tag'}]
                x-nullable: true
              plain: {type: string}
      responses: {"200": {description: ok}}
definitions:
  Tag: {type: string}
`,
			nullValid: true,
		},
		{
			name: "OAS 2.0 with x-nullable true and an enum without null",
			spec: `
swagger: "2.0"
info: {title: t, version: "1"}
paths:
  /a:
    post:
      consumes: [application/json]
      parameters:
        - name: body
          in: body
          schema:
            type: object
            properties:
              tag: {type: string, enum: [a, b], x-nullable: true}
              plain: {type: string}
      responses: {"200": {description: ok}}
`,
		},
		{
			name: "OAS 2.0 with x-nullable true and an enum with null",
			spec: `
swagger: "2.0"
info: {title: t, version: "1"}
paths:
  /a:
    post:
      consumes: [application/json]
      parameters:
        - name: body
          in: body
          schema:
            type: object
            properties:
              tag: {type: string, enum: [a, null], x-nullable: true}
              plain: {type: string}
      responses: {"200": {description: ok}}
`,
			nullValid: true,
		},
		{
			name: "OAS 2.0 with x-nullable false",
			spec: `
swagger: "2.0"
info: {title: t, version: "1"}
paths:
  /a:
    post:
      consumes: [application/json]
      parameters:
        - name: body
          in: body
          schema:
            type: object
            properties:
              tag: {type: string, x-nullable: false}
              plain: {type: string}
      responses: {"200": {description: ok}}
`,
		},
		{
			name: "OAS 2.0 with x-nullable that is not a boolean",
			spec: `
swagger: "2.0"
info: {title: t, version: "1"}
paths:
  /a:
    post:
      consumes: [application/json]
      parameters:
        - name: body
          in: body
          schema:
            type: object
            properties:
              tag: {type: string, x-nullable: "true"}
              plain: {type: string}
      responses: {"200": {description: ok}}
`,
		},
		{
			name: "OAS 3.0 with x-nullable true",
			spec: `
openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /a:
    post:
      requestBody:
        content:
          application/json:
            schema:
              type: object
              properties:
                tag: {type: string, x-nullable: true}
                plain: {type: string}
      responses: {"200": {description: ok}}
`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(tt.spec)), parser.WithResolveRefs(true))
			require.NoError(t, err)
			v, err := New(parsed)
			require.NoError(t, err)

			valid := func(body string) bool {
				request := httptest.NewRequest(http.MethodPost, "/a", strings.NewReader(body))
				request.Header.Set("Content-Type", "application/json")
				result, err := v.ValidateRequest(request)
				require.NoError(t, err)
				return result.Valid
			}

			assert.True(t, valid(`{"tag": "a"}`))
			assert.Equal(t, tt.nullValid, valid(`{"tag": null}`))
			assert.False(t, valid(`{"plain": null}`))
			assert.False(t, valid(`{"tag": 5}`))
		})
	}
}
