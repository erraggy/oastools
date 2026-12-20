package validator

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/erraggy/oastools/parser"
)

// undefinedSchemeErrors returns the path and value of each error reporting a
// security requirement that names an undefined scheme, in the order reported.
func undefinedSchemeErrors(t *testing.T, spec string) []string {
	t.Helper()
	result := validateSpec(t, spec)
	var found []string
	for _, e := range result.Errors {
		if strings.Contains(e.Message, "references undefined security scheme") {
			value, ok := e.Value.(string)
			require.True(t, ok, e.Path)
			found = append(found, e.Path+" "+value)
		}
	}
	return found
}

// TestUndefinedSchemeInOperationRequirement checks that an operation's security
// requirement naming an undefined scheme is reported at the operation, in OAS
// 2.0 as in OAS 3.x, and the document's own at the root (#778).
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

// TestReusedValidatorReadsEachDocumentsSchemes checks that a Validator reused
// for a second document reads security requirement names against that
// document's schemes alone, whichever version each document is.
func TestReusedValidatorReadsEachDocumentsSchemes(t *testing.T) {
	const declares2 = `swagger: "2.0"
info: {title: t, version: "1"}
paths: {}
securityDefinitions:
  key: {type: apiKey, name: k, in: header}
`
	const names2 = `swagger: "2.0"
info: {title: t, version: "1"}
security: [{key: []}]
paths: {}
`
	const declares3 = `openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  securitySchemes:
    key: {type: apiKey, name: k, in: header}
`
	const names3 = `openapi: 3.0.3
info: {title: t, version: "1"}
security: [{key: []}]
paths: {}
`
	tests := []struct {
		name          string
		first, second string
	}{
		{name: "2.0 then 3.x", first: declares2, second: names3},
		{name: "3.x then 2.0", first: declares3, second: names2},
		{name: "2.0 then 2.0", first: declares2, second: names2},
		{name: "3.x then 3.x", first: declares3, second: names3},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			v := New()
			for i, spec := range []string{tt.first, tt.second} {
				parsed, err := parser.New().ParseBytes([]byte(spec))
				require.NoError(t, err)
				result, err := v.ValidateParsed(*parsed)
				require.NoError(t, err)
				if i == 0 {
					assert.Empty(t, result.Errors)
					continue
				}
				require.Len(t, result.Errors, 1)
				assert.Equal(t, "security[0].key", result.Errors[0].Path)
			}
		})
	}
}

// TestSecuritySchemeURIRequirement checks the OAS 3.2 URI form of a security
// requirement name: a local URI naming a declared scheme, in either spelling a
// $ref may use, is defined, and one naming no declared scheme is not.
func TestSecuritySchemeURIRequirement(t *testing.T) {
	result := validateSpec(t, `openapi: 3.2.0
info: {title: t, version: "1"}
security:
  - '#/components/securitySchemes/key': []
  - '#/components/securitySchemes/a~1b': []
  - '#%2Fcomponents%2FsecuritySchemes%2Fkey': []
  - '#/components/securitySchemes/missing': []
  - 'https://example.com/schemes.yaml#/key': []
paths: {}
components:
  securitySchemes:
    key: {type: apiKey, name: k, in: header}
    a/b: {type: apiKey, name: k, in: query}
`)
	var undefined []string
	for _, e := range result.Errors {
		if strings.Contains(e.Message, "references undefined security scheme") {
			undefined = append(undefined, e.Path)
		}
	}
	assert.Equal(t, []string{"security[3].#/components/securitySchemes/missing"}, undefined)
}
