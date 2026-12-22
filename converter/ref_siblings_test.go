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
			},
		},
		{
			name:   "2.0 to 3.1 would apply them",
			spec:   from20,
			target: "3.1.0",
			want: map[string]*parser.Schema{
				"S": {Ref: ref.Ref, Description: "d"},
			},
			dropped: []string{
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
// against each conversion of it. httpvalidator ignores a keyword beside a $ref
// at every version, so the converted schemas are compared too.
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
			result := convertSpec(t, spec, target.name)
			assert.Equal(t, want, admits(t, documentText(t, result.Document)))

			doc, ok := result.Document.(*parser.OAS3Document)
			require.True(t, ok)
			body := func(path string) *parser.Schema {
				return doc.Paths[path].Post.RequestBody.Content["application/json"].Schema
			}
			minimum := &parser.Schema{Ref: "#/components/schemas/Str"}
			enum := &parser.Schema{Ref: "#/components/schemas/Str"}
			if target.version < parser.OASVersion310 {
				// OAS 3.0 ignores them beside a $ref, as OAS 2.0 does.
				minimum.MinLength, enum.Enum = new(3), []any{"zz"}
			}
			assert.Equal(t, minimum, body("/min"))
			assert.Equal(t, enum, body("/enum"))
		})
	}
}

// TestRefSiblingAnnotationsAreKept checks that what refuses no value, and what
// a $ref elsewhere may name, stays beside a $ref the output would apply it to,
// and that a dropped keyword's report names the source version.
func TestRefSiblingAnnotationsAreKept(t *testing.T) {
	tests := []struct {
		name    string
		spec    string
		want    *parser.Schema
		message string
	}{
		{
			name: "from OAS 2.0",
			spec: `swagger: "2.0"
info: {title: t, version: "1"}
paths: {}
definitions:
  Str: {type: string}
  S: {$ref: '#/definitions/Str', default: a, discriminator: kind, minLength: 3}
`,
			want: &parser.Schema{
				Ref: "#/components/schemas/Str", Default: "a",
				Discriminator: &parser.Discriminator{PropertyName: "kind"},
			},
			message: "'minLength' beside a $ref dropped: OAS 2.0 ignores it there, and OAS 3.1.0 would apply it",
		},
		{
			name: "from OAS 3.0",
			spec: `openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    Str: {type: string}
    S:
      $ref: '#/components/schemas/Str'
      nullable: true
      $id: 'https://example.com/s'
      $anchor: s
      $dynamicAnchor: d
      $vocabulary: {'https://example.com/v': true}
      $defs: {D: {type: integer}}
      contentSchema: {type: object}
      minLength: 3
`,
			want: &parser.Schema{
				Ref: "#/components/schemas/Str",
				ID:  "https://example.com/s", Anchor: "s", DynamicAnchor: "d",
				Vocabulary:    map[string]bool{"https://example.com/v": true},
				Defs:          map[string]*parser.Schema{"D": {Type: "integer"}},
				ContentSchema: &parser.Schema{Type: "object"},
			},
			message: "'minLength' beside a $ref dropped: OAS 3.0 ignores it there, and OAS 3.1.0 would apply it",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := convertSpec(t, tt.spec, "3.1.0")
			doc, ok := result.Document.(*parser.OAS3Document)
			require.True(t, ok)
			assert.Equal(t, tt.want, doc.Components.Schemas["S"])
			requireIssue(t, result, "components.schemas.S.minLength", SeverityWarning, tt.message)
			// nullable is left to the nullable rewrite, which drops it with no type
			// beside it, rather than reported here.
			assert.Empty(t, issuesAt(result, "components.schemas.S.nullable"))
		})
	}
}

// TestRefSiblingAPointerNamesIsKept checks that a keyword beside a $ref that
// holds what another $ref points to is kept, with a warning that the output
// applies it, so that $ref still lands.
func TestRefSiblingAPointerNamesIsKept(t *testing.T) {
	result := convertSpec(t, `swagger: "2.0"
info: {title: t, version: "1"}
paths: {}
definitions:
  X: {type: array}
  A:
    type: object
    properties:
      p: {$ref: '#/definitions/X', items: {type: integer, minimum: 3}, maxItems: 2}
  B: {$ref: '#/definitions/A/properties/p/items'}
`, "3.1.0")
	doc, ok := result.Document.(*parser.OAS3Document)
	require.True(t, ok)
	assert.Equal(t, &parser.Schema{
		Ref:   "#/components/schemas/X",
		Items: &parser.Schema{Type: "integer", Minimum: new(3.0)},
	}, doc.Components.Schemas["A"].Properties["p"])
	assert.Equal(t, &parser.Schema{Ref: "#/components/schemas/A/properties/p/items"}, doc.Components.Schemas["B"])
	requireIssue(t, result, "components.schemas.A.properties.p.items", SeverityWarning,
		"'items' beside a $ref kept, since a $ref points into it, so OAS 3.1.0 applies what OAS 2.0 ignored")
	requireIssue(t, result, "components.schemas.A.properties.p.maxItems", SeverityWarning,
		"'maxItems' beside a $ref dropped")
	for _, issue := range result.Issues {
		assert.NotEqual(t, SeverityCritical, issue.Severity, issue.Path+": "+issue.Message)
	}
}

// TestBooleanRefSiblingAPointerNamesIsKept checks that a keyword beside a $ref
// whose boolean another $ref names is kept, as one holding a schema a $ref
// names is, and that $ref still lands on it. An additionalItems is kept with
// the tuple that gives it meaning.
func TestBooleanRefSiblingAPointerNamesIsKept(t *testing.T) {
	tests := []struct {
		name string
		spec string
		want *parser.Schema
		// ref is the keyword of S that U names in the output.
		ref     string
		reports []string
	}{
		{
			name: "items from OAS 2.0",
			spec: `swagger: "2.0"
info: {title: t, version: "1"}
paths: {}
definitions:
  X: {type: object}
  S: {$ref: '#/definitions/X', items: false}
  U: {$ref: '#/definitions/S/items'}
`,
			want: &parser.Schema{Ref: "#/components/schemas/X", Items: false},
			ref:  "items",
			reports: []string{
				"components.schemas.S.items|'items' beside a $ref kept, since a $ref points into it, so OAS 3.1.0 applies what OAS 2.0 ignored | Move what the $ref points to out of the schema, and the keyword into an 'allOf' with the $ref if it is meant to apply",
			},
		},
		{
			name: "items from OAS 3.0",
			spec: `openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    X: {type: object}
    S: {$ref: '#/components/schemas/X', items: false}
    U: {$ref: '#/components/schemas/S/items'}
`,
			want: &parser.Schema{Ref: "#/components/schemas/X", Items: false},
			ref:  "items",
			reports: []string{
				"components.schemas.S.items|'items' beside a $ref kept, since a $ref points into it, so OAS 3.1.0 applies what OAS 3.0 ignored | Move what the $ref points to out of the schema, and the keyword into an 'allOf' with the $ref if it is meant to apply",
			},
		},
		{
			name: "additionalProperties from OAS 2.0",
			spec: `swagger: "2.0"
info: {title: t, version: "1"}
paths: {}
definitions:
  X: {type: object}
  S: {$ref: '#/definitions/X', additionalProperties: false}
  U: {$ref: '#/definitions/S/additionalProperties'}
`,
			want: &parser.Schema{Ref: "#/components/schemas/X", AdditionalProperties: false},
			ref:  "additionalProperties",
			reports: []string{
				"components.schemas.S.additionalProperties|'additionalProperties' beside a $ref kept, since a $ref points into it, so OAS 3.1.0 applies what OAS 2.0 ignored | Move what the $ref points to out of the schema, and the keyword into an 'allOf' with the $ref if it is meant to apply",
			},
		},
		{
			name: "additionalProperties from OAS 3.0",
			spec: `openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    X: {type: object}
    S: {$ref: '#/components/schemas/X', additionalProperties: false}
    U: {$ref: '#/components/schemas/S/additionalProperties'}
`,
			want: &parser.Schema{Ref: "#/components/schemas/X", AdditionalProperties: false},
			ref:  "additionalProperties",
			reports: []string{
				"components.schemas.S.additionalProperties|'additionalProperties' beside a $ref kept, since a $ref points into it, so OAS 3.1.0 applies what OAS 3.0 ignored | Move what the $ref points to out of the schema, and the keyword into an 'allOf' with the $ref if it is meant to apply",
			},
		},
		{
			name: "unevaluatedItems from OAS 2.0",
			spec: `swagger: "2.0"
info: {title: t, version: "1"}
paths: {}
definitions:
  X: {type: object}
  S: {$ref: '#/definitions/X', unevaluatedItems: false}
  U: {$ref: '#/definitions/S/unevaluatedItems'}
`,
			want: &parser.Schema{Ref: "#/components/schemas/X", UnevaluatedItems: false},
			ref:  "unevaluatedItems",
			reports: []string{
				"components.schemas.S.unevaluatedItems|'unevaluatedItems' beside a $ref kept, since a $ref points into it, so OAS 3.1.0 applies what OAS 2.0 ignored | Move what the $ref points to out of the schema, and the keyword into an 'allOf' with the $ref if it is meant to apply",
			},
		},
		{
			name: "unevaluatedItems from OAS 3.0",
			spec: `openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    X: {type: object}
    S: {$ref: '#/components/schemas/X', unevaluatedItems: false}
    U: {$ref: '#/components/schemas/S/unevaluatedItems'}
`,
			want: &parser.Schema{Ref: "#/components/schemas/X", UnevaluatedItems: false},
			ref:  "unevaluatedItems",
			reports: []string{
				"components.schemas.S.unevaluatedItems|'unevaluatedItems' beside a $ref kept, since a $ref points into it, so OAS 3.1.0 applies what OAS 3.0 ignored | Move what the $ref points to out of the schema, and the keyword into an 'allOf' with the $ref if it is meant to apply",
			},
		},
		{
			name: "unevaluatedProperties from OAS 2.0",
			spec: `swagger: "2.0"
info: {title: t, version: "1"}
paths: {}
definitions:
  X: {type: object}
  S: {$ref: '#/definitions/X', unevaluatedProperties: true}
  U: {$ref: '#/definitions/S/unevaluatedProperties'}
`,
			want: &parser.Schema{Ref: "#/components/schemas/X", UnevaluatedProperties: true},
			ref:  "unevaluatedProperties",
			reports: []string{
				"components.schemas.S.unevaluatedProperties|'unevaluatedProperties' beside a $ref kept, since a $ref points into it, so OAS 3.1.0 applies what OAS 2.0 ignored | Move what the $ref points to out of the schema, and the keyword into an 'allOf' with the $ref if it is meant to apply",
			},
		},
		{
			name: "unevaluatedProperties from OAS 3.0",
			spec: `openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    X: {type: object}
    S: {$ref: '#/components/schemas/X', unevaluatedProperties: true}
    U: {$ref: '#/components/schemas/S/unevaluatedProperties'}
`,
			want: &parser.Schema{Ref: "#/components/schemas/X", UnevaluatedProperties: true},
			ref:  "unevaluatedProperties",
			reports: []string{
				"components.schemas.S.unevaluatedProperties|'unevaluatedProperties' beside a $ref kept, since a $ref points into it, so OAS 3.1.0 applies what OAS 3.0 ignored | Move what the $ref points to out of the schema, and the keyword into an 'allOf' with the $ref if it is meant to apply",
			},
		},
		{
			name: "additionalItems, which moves to items with the tuple beside it from OAS 2.0",
			spec: `swagger: "2.0"
info: {title: t, version: "1"}
paths: {}
definitions:
  X: {type: object}
  S: {$ref: '#/definitions/X', items: [{type: string}], additionalItems: false}
  U: {$ref: '#/definitions/S/additionalItems'}
`,
			want: &parser.Schema{Ref: "#/components/schemas/X", PrefixItems: []*parser.Schema{{Type: "string"}}, Items: false},
			ref:  "items",
			reports: []string{
				"components.schemas.S.additionalItems|'additionalItems' beside a $ref kept, since a $ref points into it, so OAS 3.1.0 applies what OAS 2.0 ignored | Move what the $ref points to out of the schema, and the keyword into an 'allOf' with the $ref if it is meant to apply",
				"components.schemas.S.items|'items' beside a $ref kept with 'additionalItems', which a $ref points into and which says nothing without it, so OAS 3.1.0 applies what OAS 2.0 ignored | Move what the $ref points to out of the schema, and the keyword into an 'allOf' with the $ref if it is meant to apply",
			},
		},
		{
			name: "additionalItems, which moves to items with the tuple beside it from OAS 3.0",
			spec: `openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    X: {type: object}
    S: {$ref: '#/components/schemas/X', items: [{type: string}], additionalItems: false}
    U: {$ref: '#/components/schemas/S/additionalItems'}
`,
			want: &parser.Schema{Ref: "#/components/schemas/X", PrefixItems: []*parser.Schema{{Type: "string"}}, Items: false},
			ref:  "items",
			reports: []string{
				"components.schemas.S.additionalItems|'additionalItems' beside a $ref kept, since a $ref points into it, so OAS 3.1.0 applies what OAS 3.0 ignored | Move what the $ref points to out of the schema, and the keyword into an 'allOf' with the $ref if it is meant to apply",
				"components.schemas.S.items|'items' beside a $ref kept with 'additionalItems', which a $ref points into and which says nothing without it, so OAS 3.1.0 applies what OAS 3.0 ignored | Move what the $ref points to out of the schema, and the keyword into an 'allOf' with the $ref if it is meant to apply",
			},
		},
		{
			name: "additionalItems holding a schema, with the tuple beside it from OAS 2.0",
			spec: `swagger: "2.0"
info: {title: t, version: "1"}
paths: {}
definitions:
  X: {type: object}
  S: {$ref: '#/definitions/X', items: [{type: string}], additionalItems: {type: integer}}
  U: {$ref: '#/definitions/S/additionalItems'}
`,
			want: &parser.Schema{Ref: "#/components/schemas/X", PrefixItems: []*parser.Schema{{Type: "string"}}, Items: &parser.Schema{Type: "integer"}},
			ref:  "items",
			reports: []string{
				"components.schemas.S.additionalItems|'additionalItems' beside a $ref kept, since a $ref points into it, so OAS 3.1.0 applies what OAS 2.0 ignored | Move what the $ref points to out of the schema, and the keyword into an 'allOf' with the $ref if it is meant to apply",
				"components.schemas.S.items|'items' beside a $ref kept with 'additionalItems', which a $ref points into and which says nothing without it, so OAS 3.1.0 applies what OAS 2.0 ignored | Move what the $ref points to out of the schema, and the keyword into an 'allOf' with the $ref if it is meant to apply",
			},
		},
		{
			name: "additionalItems holding a schema, with the tuple beside it from OAS 3.0",
			spec: `openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    X: {type: object}
    S: {$ref: '#/components/schemas/X', items: [{type: string}], additionalItems: {type: integer}}
    U: {$ref: '#/components/schemas/S/additionalItems'}
`,
			want: &parser.Schema{Ref: "#/components/schemas/X", PrefixItems: []*parser.Schema{{Type: "string"}}, Items: &parser.Schema{Type: "integer"}},
			ref:  "items",
			reports: []string{
				"components.schemas.S.additionalItems|'additionalItems' beside a $ref kept, since a $ref points into it, so OAS 3.1.0 applies what OAS 3.0 ignored | Move what the $ref points to out of the schema, and the keyword into an 'allOf' with the $ref if it is meant to apply",
				"components.schemas.S.items|'items' beside a $ref kept with 'additionalItems', which a $ref points into and which says nothing without it, so OAS 3.1.0 applies what OAS 3.0 ignored | Move what the $ref points to out of the schema, and the keyword into an 'allOf' with the $ref if it is meant to apply",
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := convertSpec(t, tt.spec, "3.1.0")
			doc, ok := result.Document.(*parser.OAS3Document)
			require.True(t, ok)
			assert.Equal(t, tt.want, doc.Components.Schemas["S"])
			assert.Equal(t, &parser.Schema{Ref: "#/components/schemas/S/" + tt.ref}, doc.Components.Schemas["U"])
			var reports []string
			for _, issue := range result.Issues {
				if issue.Severity != SeverityInfo {
					assert.Equal(t, SeverityWarning, issue.Severity)
					reports = append(reports, issue.Path+"|"+issue.Message+" | "+issue.Context)
				}
			}
			assert.Equal(t, tt.reports, reports)
		})
	}
}

// TestBooleanRefSiblingNoPointerNamesIsDropped checks that a $ref naming one
// boolean beside a $ref, or the schema holding it, keeps no other keyword.
func TestBooleanRefSiblingNoPointerNamesIsDropped(t *testing.T) {
	result := convertSpec(t, `swagger: "2.0"
info: {title: t, version: "1"}
paths: {}
definitions:
  X: {type: object}
  S:
    properties:
      a: {$ref: '#/definitions/X', additionalProperties: false, unevaluatedProperties: false}
      b: {$ref: '#/definitions/X', additionalProperties: false}
  U: {$ref: '#/definitions/S/properties/a/additionalProperties'}
  V: {$ref: '#/definitions/S/properties/b'}
`, "3.1.0")
	doc, ok := result.Document.(*parser.OAS3Document)
	require.True(t, ok)
	assert.Equal(t, map[string]*parser.Schema{
		"a": {Ref: "#/components/schemas/X", AdditionalProperties: false},
		"b": {Ref: "#/components/schemas/X"},
	}, doc.Components.Schemas["S"].Properties)
	for path, keyword := range map[string]string{
		"components.schemas.S.properties.a.unevaluatedProperties": "unevaluatedProperties",
		"components.schemas.S.properties.b.additionalProperties":  "additionalProperties",
	} {
		assert.Equal(t, []string{"'" + keyword + "' beside a $ref dropped: OAS 2.0 ignores it there, and OAS 3.1.0 would apply it | Move it into an 'allOf' with the $ref if it is meant to apply"},
			reportsAt(result, path))
	}
}

// TestAdditionalItemsWithoutATupleIsNotReportedAsKept checks that an
// additionalItems beside a $ref with no tuple to follow, which the output does
// not hold, is reported as dropped though another $ref names it.
func TestAdditionalItemsWithoutATupleIsNotReportedAsKept(t *testing.T) {
	result := convertSpec(t, `swagger: "2.0"
info: {title: t, version: "1"}
paths: {}
definitions:
  X: {type: object}
  B: {$ref: '#/definitions/X', additionalItems: false}
  S: {$ref: '#/definitions/X', additionalItems: {type: integer}}
  U: {$ref: '#/definitions/B/additionalItems'}
  V: {$ref: '#/definitions/S/additionalItems'}
`, "3.1.0")
	for _, name := range []string{"B", "S"} {
		assert.Equal(t, []string{"'additionalItems' beside a $ref dropped: OAS 2.0 ignores it there, and OAS 3.1.0 would apply it | Move it into an 'allOf' with the $ref if it is meant to apply"},
			reportsAt(result, "components.schemas."+name+".additionalItems"))
	}
}

// TestRefSiblingsKeepApplyingBelowOAS31 checks that a keyword an OAS 3.1 or
// later source applies beside a $ref keeps applying in an OAS 3.0 or 2.0
// output, which ignore it there, by moving the $ref into an allOf, and that
// what refuses nothing stays beside the $ref.
func TestRefSiblingsKeepApplyingBelowOAS31(t *testing.T) {
	const spec = `openapi: 3.1.0
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    Str: {type: string}
    S: {$ref: '#/components/schemas/Str', minLength: 3, description: d}
    D: {$ref: '#/components/schemas/Str', description: d}
    M:
      $ref: '#/components/schemas/Str'
      allOf: [{maxLength: 5}]
      minLength: 1
    T: {$ref: '#/components/schemas/M/allOf/0'}
    P:
      type: object
      properties:
        p: {$ref: '#/components/schemas/Str', enum: [a]}
`
	for _, target := range []struct{ version, prefix string }{
		{"3.0.3", "#/components/schemas/"},
		{"2.0", "#/definitions/"},
	} {
		t.Run(target.version, func(t *testing.T) {
			result := convertSpec(t, spec, target.version)
			var schemas map[string]*parser.Schema
			if doc, ok := result.Document.(*parser.OAS3Document); ok {
				schemas = doc.Components.Schemas
			} else {
				doc, ok := result.Document.(*parser.OAS2Document)
				require.True(t, ok)
				schemas = doc.Definitions
			}
			str := &parser.Schema{Ref: target.prefix + "Str"}
			assert.Equal(t, &parser.Schema{AllOf: []*parser.Schema{str}, MinLength: new(3), Description: "d"}, schemas["S"])
			assert.Equal(t, &parser.Schema{Ref: str.Ref, Description: "d"}, schemas["D"])
			assert.Equal(t, &parser.Schema{AllOf: []*parser.Schema{{MaxLength: new(5)}, str}, MinLength: new(1)}, schemas["M"])
			assert.Equal(t, &parser.Schema{Ref: target.prefix + "M/allOf/0"}, schemas["T"])
			assert.Equal(t, &parser.Schema{AllOf: []*parser.Schema{str}, Enum: []any{"a"}}, schemas["P"].Properties["p"])

			var moved []string
			for _, issue := range result.Issues {
				if strings.Contains(issue.Message, "moved into 'allOf'") {
					assert.Equal(t, SeverityInfo, issue.Severity)
					moved = append(moved, issue.Path)
				}
			}
			assert.Equal(t, []string{"components.schemas.M", "components.schemas.P.properties.p", "components.schemas.S"}, moved)
			requireIssue(t, result, "components.schemas.S", SeverityInfo,
				"$ref "+str.Ref+" moved into 'allOf' with the keywords beside it, which OAS 3.1.0 applies and OAS "+target.version+" ignores beside a $ref")
		})
	}
}

// TestRefSiblingsStayIgnoredBelowOAS31 checks that an OAS 3.0 source going to
// OAS 2.0, both of which ignore a keyword beside a $ref, leaves it there.
func TestRefSiblingsStayIgnoredBelowOAS31(t *testing.T) {
	result := convertSpec(t, `openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    Str: {type: string}
    S: {$ref: '#/components/schemas/Str', minLength: 3}
`, "2.0")
	doc, ok := result.Document.(*parser.OAS2Document)
	require.True(t, ok)
	assert.Equal(t, &parser.Schema{Ref: "#/definitions/Str", MinLength: new(3)}, doc.Definitions["S"])
	assert.Empty(t, issuesAt(result, "components.schemas.S"))
}

// TestRefSiblingsAcceptWhatTheOAS31SourceDid sends the same request bodies to
// httpvalidator against each conversion of an OAS 3.1 document with keywords
// beside a $ref, and back to 3.1, comparing with what the source accepts.
// httpvalidator itself ignores a keyword beside a $ref at 3.1, so what the
// source accepts is written out.
func TestRefSiblingsAcceptWhatTheOAS31SourceDid(t *testing.T) {
	const spec = `openapi: 3.1.0
info: {title: t, version: "1"}
servers: [{url: 'https://api.example.com'}]
paths:
  /min:
    post:
      requestBody:
        content:
          application/json:
            schema: {$ref: '#/components/schemas/Str', minLength: 3}
      responses: {"200": {description: ok}}
  /enum:
    post:
      requestBody:
        content:
          application/json:
            schema: {type: object, properties: {p: {$ref: '#/components/schemas/Str', enum: [zz]}}}
      responses: {"200": {description: ok}}
components:
  schemas:
    Str: {type: string}
`
	requests := []struct {
		path, body string
		valid      bool
	}{
		{"/min", `"a"`, false}, {"/min", `"abc"`, true}, {"/min", `1`, false},
		{"/enum", `{"p": "a"}`, false}, {"/enum", `{"p": "zz"}`, true}, {"/enum", `{"p": 1}`, false},
	}
	want := make([]bool, 0, len(requests))
	for _, r := range requests {
		want = append(want, r.valid)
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
	for _, target := range []string{"3.0.3", "2.0"} {
		t.Run(target, func(t *testing.T) {
			converted := convertSpec(t, spec, target)
			assert.Equal(t, want, admits(t, documentText(t, converted.Document)))
			back, err := ConvertWithOptions(WithParsed(*converted.ToParseResult()), WithTargetVersion("3.1.0"))
			require.NoError(t, err)
			assert.Equal(t, want, admits(t, documentText(t, back.Document)))
		})
	}
}
