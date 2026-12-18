package converter

import (
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/erraggy/oastools/httpvalidator"
	"github.com/erraggy/oastools/parser"
)

// TestRefSiblingsStayIgnored checks that a keyword OAS 2.0 or 3.0 ignores
// beside a $ref is not made to apply: it is left where the output ignores it
// too, and dropped and reported at its path where the output would apply it.
// The annotations beside it are kept.
func TestRefSiblingsStayIgnored(t *testing.T) {
	const from20 = `swagger: "2.0"
info: {title: t, version: "1"}
paths: {}
definitions:
  Str: {type: string}
  S: {$ref: '#/definitions/Str', minLength: 3, enum: [zz], description: d}
  N: {$ref: '#/definitions/Str', minLength: 3, description: d, x-nullable: true}
  P:
    type: object
    properties:
      p: {$ref: '#/definitions/Str', pattern: '^a'}
`
	const from30 = `openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    Str: {type: string}
    S: {$ref: '#/components/schemas/Str', minLength: 3, enum: [zz], description: d}
`
	ref := &parser.Schema{Ref: "#/components/schemas/Str"}
	tests := []struct {
		name    string
		spec    string
		target  string
		want    map[string]*parser.Schema
		dropped []string
	}{
		{
			name:   "2.0 to 3.0 ignores them too",
			spec:   from20,
			target: "3.0.3",
			want: map[string]*parser.Schema{
				"S": {Ref: ref.Ref, MinLength: new(3), Enum: []any{"zz"}, Description: "d"},
				"N": {AnyOf: []*parser.Schema{ref, {Enum: []any{nil}}}, Description: "d"},
			},
			dropped: []string{"components.schemas.N.minLength"},
		},
		{
			name:   "2.0 to 3.1 would apply them",
			spec:   from20,
			target: "3.1.0",
			want: map[string]*parser.Schema{
				"S": {Ref: ref.Ref, Description: "d"},
				"N": {AnyOf: []*parser.Schema{ref, {Type: "null"}}, Description: "d"},
			},
			dropped: []string{
				"components.schemas.N.minLength",
				"components.schemas.P.properties.p.pattern",
				"components.schemas.S.enum",
				"components.schemas.S.minLength",
			},
		},
		{
			name:    "3.0 to 3.1 would apply them",
			spec:    from30,
			target:  "3.1.0",
			want:    map[string]*parser.Schema{"S": {Ref: ref.Ref, Description: "d"}},
			dropped: []string{"components.schemas.S.enum", "components.schemas.S.minLength"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := convertSpec(t, tt.spec, tt.target)
			doc, ok := result.Document.(*parser.OAS3Document)
			require.True(t, ok)
			for name, want := range tt.want {
				assert.Equal(t, want, doc.Components.Schemas[name], name)
			}
			var dropped []string
			for _, issue := range result.Issues {
				if strings.Contains(issue.Message, "beside a $ref dropped") {
					assert.Equal(t, SeverityWarning, issue.Severity)
					dropped = append(dropped, issue.Path)
				}
			}
			assert.Equal(t, tt.dropped, dropped)
		})
	}
}

// TestRefSiblingsAdmitWhatTheSourceDid sends the same request bodies to
// httpvalidator against an OAS 2.0 document with keywords beside a $ref and
// against each conversion of it.
func TestRefSiblingsAdmitWhatTheSourceDid(t *testing.T) {
	const spec = `swagger: "2.0"
info: {title: t, version: "1"}
host: api.example.com
consumes: [application/json]
paths:
  /min:
    post:
      parameters: [{name: body, in: body, schema: {$ref: '#/definitions/Str', minLength: 3}}]
      responses: {"200": {description: ok}}
  /enum:
    post:
      parameters: [{name: body, in: body, schema: {$ref: '#/definitions/Str', enum: [zz]}}]
      responses: {"200": {description: ok}}
  /wrapped:
    post:
      parameters: [{name: body, in: body, schema: {type: object, properties: {p: {allOf: [{$ref: '#/definitions/Str'}], x-nullable: true}}}}]
      responses: {"200": {description: ok}}
definitions:
  Str: {type: string}
`
	requests := []struct {
		path, body string
	}{
		{"/min", `"a"`}, {"/min", `"abc"`}, {"/min", `1`},
		{"/enum", `"a"`}, {"/enum", `"zz"`}, {"/enum", `null`},
		{"/wrapped", `{"p": null}`}, {"/wrapped", `{"p": "a"}`}, {"/wrapped", `{"p": 1}`},
	}
	admits := func(t *testing.T, text string) []bool {
		t.Helper()
		parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(text)), parser.WithResolveRefs(true))
		require.NoError(t, err)
		v, err := httpvalidator.New(parsed)
		require.NoError(t, err)
		got := make([]bool, 0, len(requests))
		for _, r := range requests {
			req, err := http.NewRequest(http.MethodPost, "https://api.example.com"+r.path, strings.NewReader(r.body))
			require.NoError(t, err)
			req.Header.Set("Content-Type", "application/json")
			res, err := v.ValidateRequest(req)
			require.NoError(t, err)
			got = append(got, res.Valid)
		}
		return got
	}
	want := admits(t, spec)
	assert.Equal(t, []bool{true, true, false, true, true, false, true, true, false}, want)
	for _, target := range oas3Targets {
		t.Run(target.name, func(t *testing.T) {
			assert.Equal(t, want, admits(t, documentText(t, convertSpec(t, spec, target.name).Document)))
		})
	}
}

// TestExtensionsBesideBareRef covers the reading of x-nullable, x-write-only
// and x-deprecated beside a bare $ref in which they are ignored, as OAS 2.0
// ignores every keyword there: each is left as written with a warning.
func TestExtensionsBesideBareRef(t *testing.T) {
	extensionsBesideRefApply = false
	t.Cleanup(func() { extensionsBesideRefApply = true })

	result := convertSpec(t, `swagger: "2.0"
info: {title: t, version: "1"}
paths: {}
definitions:
  O: {type: object}
  S: {$ref: '#/definitions/O', minLength: 3, x-nullable: true, x-deprecated: true}
  W: {allOf: [{$ref: '#/definitions/O'}], x-nullable: true}
`, "3.0.3")
	doc, ok := result.Document.(*parser.OAS3Document)
	require.True(t, ok)
	assert.Equal(t, &parser.Schema{
		Ref:       "#/components/schemas/O",
		MinLength: new(3),
		Extra:     map[string]any{"x-nullable": true, "x-deprecated": true},
	}, doc.Components.Schemas["S"])
	issues := issuesAt(result, "components.schemas.S")
	require.Len(t, issues, 1)
	assert.Equal(t, SeverityWarning, issues[0].Severity)
	assert.Equal(t, "Extension beside a $ref left as written", issues[0].Message)
	assert.Empty(t, issuesAt(result, "components.schemas.S.minLength"))

	// An allOf is read in every version, so what stands beside it applies.
	assert.Equal(t, &parser.Schema{
		AnyOf: []*parser.Schema{{Ref: "#/components/schemas/O"}, {Enum: []any{nil}}},
	}, doc.Components.Schemas["W"])
}
