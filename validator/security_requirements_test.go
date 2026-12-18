package validator

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// undefinedSchemeErrors returns the path and value of each error reporting a
// security requirement that names an undefined scheme, in the order reported.
func undefinedSchemeErrors(t *testing.T, spec string) []string {
	t.Helper()
	result := validateSpec(t, spec)
	var found []string
	for _, e := range result.Errors {
		if strings.Contains(e.Message, "references undefined security scheme") {
			found = append(found, e.Path+" "+e.Value.(string))
		}
	}
	return found
}

// TestUndefinedSchemeInOperationRequirement checks that an operation's security
// requirement naming an undefined scheme is reported at the operation, in OAS
// 2.0 as in OAS 3.x, and that the root one still is (#778).
func TestUndefinedSchemeInOperationRequirement(t *testing.T) {
	tests := []struct {
		name string
		spec string
		want []string
	}{
		{
			name: "2.0 root and operations",
			spec: `swagger: "2.0"
info: {title: t, version: "1"}
security:
  - bearer: []
paths:
  /b:
    post:
      security:
        - key: []
        - bearer: []
          other: []
      responses:
        "200": {description: ok}
  /a:
    get:
      security:
        - bearer: []
      responses:
        "200": {description: ok}
    put:
      security:
        - key: []
      responses:
        "200": {description: ok}
securityDefinitions:
  key: {type: apiKey, name: k, in: header}
`,
			want: []string{
				"paths./a.get.security[0].bearer bearer",
				"paths./b.post.security[1].bearer bearer",
				"paths./b.post.security[1].other other",
				"security[0].bearer bearer",
			},
		},
		{
			name: "2.0 no securityDefinitions",
			spec: `swagger: "2.0"
info: {title: t, version: "1"}
paths:
  /a:
    get:
      security:
        - bearer: []
      responses:
        "200": {description: ok}
`,
			want: []string{"paths./a.get.security[0].bearer bearer"},
		},
		{
			name: "2.0 every name defined",
			spec: `swagger: "2.0"
info: {title: t, version: "1"}
security:
  - key: []
paths:
  /a:
    get:
      security:
        - key: []
        - {}
      responses:
        "200": {description: ok}
securityDefinitions:
  key: {type: apiKey, name: k, in: header}
`,
		},
		{
			name: "3.0 the same document",
			spec: `openapi: 3.0.3
info: {title: t, version: "1"}
security:
  - bearer: []
paths:
  /b:
    post:
      security:
        - key: []
        - bearer: []
          other: []
      responses:
        "200": {description: ok}
  /a:
    get:
      security:
        - bearer: []
      responses:
        "200": {description: ok}
    put:
      security:
        - key: []
      responses:
        "200": {description: ok}
components:
  securitySchemes:
    key: {type: apiKey, name: k, in: header}
`,
			want: []string{
				"paths./a.get.security[0].bearer bearer",
				"paths./b.post.security[1].bearer bearer",
				"paths./b.post.security[1].other other",
				"security[0].bearer bearer",
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, undefinedSchemeErrors(t, tt.spec))
		})
	}
}

// TestUndefinedSchemeSpecRefIsTheDocumentVersion checks that an OAS 2.0
// operation's report cites the 2.0 Security Requirement Object.
func TestUndefinedSchemeSpecRefIsTheDocumentVersion(t *testing.T) {
	result := validateSpec(t, `swagger: "2.0"
info: {title: t, version: "1"}
paths:
  /a:
    get:
      security:
        - bearer: []
      responses:
        "200": {description: ok}
`)
	require.Len(t, result.Errors, 1)
	assert.Equal(t, "https://spec.openapis.org/oas/v2.0.html#security-requirement-object", result.Errors[0].SpecRef)
}
