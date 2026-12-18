package converter

import (
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/erraggy/oastools/builder"
	"github.com/erraggy/oastools/httpvalidator"
	"github.com/erraggy/oastools/internal/schemautil"
	"github.com/erraggy/oastools/parser"
)

// oas3Targets are the versions a conversion from OAS 2.0 is checked at.
var oas3Targets = []struct {
	name    string
	version parser.OASVersion
}{
	{"3.0.3", parser.OASVersion303},
	{"3.1.0", parser.OASVersion310},
	{"3.2.0", parser.OASVersion320},
}

// admitting returns s admitting null in the spelling of version.
func admitting(s *parser.Schema, version parser.OASVersion) *parser.Schema {
	if version >= parser.OASVersion310 {
		s.Type, _ = schemautil.WithNullType(s.Type)
	} else {
		s.Nullable = true
	}
	return s
}

// extensionsSpec uses each of the four extensions in each place OAS 2.0 can
// hold one. The places whose extensions are left as written are covered by
// TestOAS2ExtensionsLeftAsWritten.
const extensionsSpec = `swagger: "2.0"
info: {title: t, version: "1"}
host: api.example.com
schemes: [https]
consumes: [application/json]
produces: [application/json]
paths:
  /pets:
    post:
      parameters:
        - {name: q, in: query, type: string, x-deprecated: true, x-example: cats}
        - {name: X-Trace, in: header, type: string, x-example: abc}
        - {name: body, in: body, schema: {$ref: '#/definitions/Pet'}}
      responses:
        "200":
          description: ok
          schema: {$ref: '#/definitions/Pet'}
          headers:
            X-Rate: {type: integer, x-deprecated: true, x-example: 5}
definitions:
  Owner:
    type: object
    properties:
      name: {type: string}
  Pet:
    type: object
    properties:
      tag: {type: string, x-nullable: true}
      secret: {type: string, x-write-only: true}
      old: {type: string, x-deprecated: true}
      owner:
        allOf: [{$ref: '#/definitions/Owner'}]
        description: who
        x-nullable: true
      size: {type: string, enum: [S, M], x-nullable: true}
      list:
        type: array
        items: {type: integer, x-nullable: true}
      map:
        type: object
        additionalProperties: {type: number, x-nullable: true}
`

// TestOAS2ExtensionsBecomeKeywords checks the table of #806 in every place the
// extensions are turned into keywords, at each OAS 3.x version.
func TestOAS2ExtensionsBecomeKeywords(t *testing.T) {
	for _, target := range oas3Targets {
		t.Run(target.name, func(t *testing.T) {
			result := convertSpec(t, extensionsSpec, target.name)
			requireValidOutput(t, result)
			doc, ok := result.Document.(*parser.OAS3Document)
			require.True(t, ok)

			owner := &parser.Schema{Ref: "#/components/schemas/Owner"}
			want := map[string]*parser.Schema{
				"tag":    admitting(&parser.Schema{Type: "string"}, target.version),
				"secret": {Type: "string", WriteOnly: true},
				"old":    {Type: "string", Deprecated: true},
				"owner": {
					AnyOf:       []*parser.Schema{owner, schemautil.NullOnly(target.version)},
					Description: "who",
				},
				"size": admitting(&parser.Schema{Type: "string", Enum: []any{"S", "M"}}, target.version),
				"list": {Type: "array", Items: admitting(&parser.Schema{Type: "integer"}, target.version)},
				"map": {
					Type:                 "object",
					AdditionalProperties: admitting(&parser.Schema{Type: "number"}, target.version),
				},
			}
			assert.Equal(t, want, doc.Components.Schemas["Pet"].Properties)

			op := doc.Paths["/pets"].Post
			params := paramsByName(op.Parameters)
			assert.Equal(t, &parser.Parameter{
				Name: "q", In: "query", Deprecated: true, Example: "cats",
				Schema: &parser.Schema{Type: "string"},
			}, params["q"])
			assert.Equal(t, &parser.Parameter{
				Name: "X-Trace", In: "header", Example: "abc",
				Schema: &parser.Schema{Type: "string"},
			}, params["X-Trace"])
			assert.Equal(t, &parser.Header{
				Deprecated: true, Example: 5,
				Schema: &parser.Schema{Type: "integer"},
			}, op.Responses.Codes["200"].Headers["X-Rate"])

			for _, issue := range result.Issues {
				if strings.Contains(issue.Message, "x-") {
					assert.Equal(t, SeverityInfo, issue.Severity, issue.Path+": "+issue.Message)
				}
			}
			assert.Equal(t, []string{"'x-nullable: true' replaced by an 'anyOf' of the schema and null"},
				messagesAt(result, "components.schemas.Pet.properties.owner"))
			assert.Equal(t, []string{"'x-deprecated: true' replaced by 'deprecated: true'", "'x-example' replaced by 'example'"},
				messagesAt(result, "paths./pets.post.parameters[0]"))
			assert.Contains(t, messagesAt(result, "components.schemas.Pet.properties.size"),
				"'enum' has no null member, so null is still not accepted")
		})
	}
}

// TestOAS2ExtensionsMeetOtherKeywords covers an extension beside what decides
// how it is turned into a keyword, each case at 3.0 and 3.1.
func TestOAS2ExtensionsMeetOtherKeywords(t *testing.T) {
	tests := []struct {
		name string
		spec string
		want map[parser.OASVersion]*parser.Schema
		// message is reported at components.schemas.S.
		message string
	}{
		{
			name: "a bare $ref",
			spec: `swagger: "2.0"
info: {title: t, version: "1"}
paths: {}
definitions:
  O: {type: object}
  S: {$ref: '#/definitions/O', x-nullable: true}
`,
			want: map[parser.OASVersion]*parser.Schema{
				parser.OASVersion303: {AnyOf: []*parser.Schema{{Ref: "#/components/schemas/O"}, {Enum: []any{nil}}}},
				parser.OASVersion310: {AnyOf: []*parser.Schema{{Ref: "#/components/schemas/O"}, {Type: "null"}}},
			},
			message: "'x-nullable: true' replaced by an 'anyOf' of the schema and null",
		},
		{
			name: "a type and an allOf of two",
			spec: `swagger: "2.0"
info: {title: t, version: "1"}
paths: {}
definitions:
  O: {type: object}
  S:
    type: object
    allOf: [{$ref: '#/definitions/O'}, {required: [a]}]
    x-nullable: true
`,
			want: map[parser.OASVersion]*parser.Schema{
				parser.OASVersion303: {
					Type:     "object",
					Nullable: true,
					AnyOf: []*parser.Schema{
						{AllOf: []*parser.Schema{{Ref: "#/components/schemas/O"}, {Required: []string{"a"}}}},
						{Enum: []any{nil}},
					},
				},
				parser.OASVersion310: {
					Type: []any{"object", "null"},
					AnyOf: []*parser.Schema{
						{AllOf: []*parser.Schema{{Ref: "#/components/schemas/O"}, {Required: []string{"a"}}}},
						{Type: "null"},
					},
				},
			},
			message: "'x-nullable: true' replaced by an 'anyOf' of the schema and null",
		},
		{
			name: "no type, so null is already admitted",
			spec: `swagger: "2.0"
info: {title: t, version: "1"}
paths: {}
definitions:
  S: {description: d, x-nullable: true}
`,
			want: map[parser.OASVersion]*parser.Schema{
				parser.OASVersion303: {Description: "d"},
				parser.OASVersion310: {Description: "d"},
			},
			message: "'x-nullable: true' dropped: the schema has no type, $ref or composition, so it already admits null",
		},
		{
			name: "false says what no keyword says",
			spec: `swagger: "2.0"
info: {title: t, version: "1"}
paths: {}
definitions:
  S: {type: string, x-nullable: false, x-write-only: false, x-deprecated: false, x-other: 1}
`,
			want: map[parser.OASVersion]*parser.Schema{
				parser.OASVersion303: {Type: "string", Extra: map[string]any{"x-other": 1}},
				parser.OASVersion310: {Type: "string", Extra: map[string]any{"x-other": 1}},
			},
		},
		{
			name: "the keyword written beside its extension",
			spec: `swagger: "2.0"
info: {title: t, version: "1"}
paths: {}
definitions:
  S: {type: string, writeOnly: true, x-write-only: true, nullable: true, x-nullable: true}
`,
			want: map[parser.OASVersion]*parser.Schema{
				parser.OASVersion303: {Type: "string", WriteOnly: true, Nullable: true},
				parser.OASVersion310: {Type: []any{"string", "null"}, WriteOnly: true},
			},
			message: "'x-nullable: true' replaced by 'n",
		},
	}
	for _, tt := range tests {
		for version, want := range tt.want {
			t.Run(tt.name+" "+version.String(), func(t *testing.T) {
				result := convertSpec(t, tt.spec, version.String())
				doc, ok := result.Document.(*parser.OAS3Document)
				require.True(t, ok)
				assert.Equal(t, want, doc.Components.Schemas["S"])
				messages := messagesAt(result, "components.schemas.S")
				if tt.message == "" {
					assert.Empty(t, messages)
					return
				}
				require.Len(t, messages, 1)
				assert.True(t, strings.HasPrefix(messages[0], tt.message), messages[0])
			})
		}
	}
}

// TestOAS2ExtensionsLeftAsWritten covers the extensions that are not turned
// into a keyword: a value the keyword cannot take, an extension that
// contradicts the keyword written beside it, and a place OAS 3.x has no keyword
// for it.
func TestOAS2ExtensionsLeftAsWritten(t *testing.T) {
	tests := []struct {
		name    string
		spec    string
		path    string
		warning string
		check   func(t *testing.T, doc *parser.OAS3Document)
	}{
		{
			name: "x-nullable that is not a boolean",
			spec: `swagger: "2.0"
info: {title: t, version: "1"}
paths: {}
definitions:
  S: {type: string, x-nullable: "yes"}
`,
			path:    "components.schemas.S",
			warning: "'x-nullable' is yes, not true or false; left as an extension",
			check: func(t *testing.T, doc *parser.OAS3Document) {
				assert.Equal(t, &parser.Schema{Type: "string", Extra: map[string]any{"x-nullable": "yes"}}, doc.Components.Schemas["S"])
			},
		},
		{
			name: "x-deprecated on a parameter that is not a boolean",
			spec: `swagger: "2.0"
info: {title: t, version: "1"}
paths:
  /a:
    get:
      parameters:
        - {name: q, in: query, type: string, x-deprecated: 1}
      responses: {"200": {description: ok}}
`,
			path:    "paths./a.get.parameters[0]",
			warning: "'x-deprecated' is 1, not true or false; left as an extension",
			check: func(t *testing.T, doc *parser.OAS3Document) {
				p := doc.Paths["/a"].Get.Parameters[0]
				assert.False(t, p.Deprecated)
				assert.Equal(t, map[string]any{"x-deprecated": 1}, p.Extra)
			},
		},
		{
			name: "writeOnly and x-write-only disagree",
			spec: `swagger: "2.0"
info: {title: t, version: "1"}
paths: {}
definitions:
  S: {type: string, writeOnly: true, x-write-only: false}
`,
			path:    "components.schemas.S",
			warning: "'writeOnly: true' and 'x-write-only: false' disagree; both left as written",
			check: func(t *testing.T, doc *parser.OAS3Document) {
				assert.Equal(t, &parser.Schema{Type: "string", WriteOnly: true, Extra: map[string]any{"x-write-only": false}}, doc.Components.Schemas["S"])
			},
		},
		{
			name: "nullable and x-nullable disagree",
			spec: `swagger: "2.0"
info: {title: t, version: "1"}
paths: {}
definitions:
  S: {type: string, nullable: true, x-nullable: false}
`,
			path:    "components.schemas.S",
			warning: "'nullable: true' and 'x-nullable: false' disagree; both left as written",
			check: func(t *testing.T, doc *parser.OAS3Document) {
				assert.Equal(t, &parser.Schema{Type: "string", Nullable: true, Extra: map[string]any{"x-nullable": false}}, doc.Components.Schemas["S"])
			},
		},
		{
			name: "x-example of null",
			spec: `swagger: "2.0"
info: {title: t, version: "1"}
paths:
  /a:
    get:
      parameters:
        - {name: q, in: query, type: string, x-example: null}
      responses: {"200": {description: ok}}
`,
			path:    "paths./a.get.parameters[0]",
			warning: "'x-example: null' left as an extension",
			check: func(t *testing.T, doc *parser.OAS3Document) {
				p := doc.Paths["/a"].Get.Parameters[0]
				assert.Nil(t, p.Example)
				assert.Equal(t, map[string]any{"x-example": nil}, p.Extra)
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := convertSpec(t, tt.spec, "3.0.3")
			doc, ok := result.Document.(*parser.OAS3Document)
			require.True(t, ok)
			tt.check(t, doc)
			issues := issuesAt(result, tt.path)
			require.Len(t, issues, 1)
			assert.Equal(t, SeverityWarning, issues[0].Severity)
			assert.Equal(t, tt.warning, issues[0].Message)
		})
	}
}

// TestOAS2ExtensionsWhereOAS3HasNoKeyword checks that an extension on an
// object whose OAS 3.x counterpart has no keyword for it stays an extension,
// with nothing reported: null and write-only on a value sent as text, and a
// body parameter, which becomes a request body.
func TestOAS2ExtensionsWhereOAS3HasNoKeyword(t *testing.T) {
	result := convertSpec(t, `swagger: "2.0"
info: {title: t, version: "1"}
paths:
  /a:
    post:
      parameters:
        - name: tags
          in: query
          type: array
          items: {type: string, x-nullable: true}
          x-nullable: true
          x-write-only: true
        - {name: body, in: body, schema: {type: object}, x-deprecated: true, x-example: {a: 1}}
      responses: {"200": {description: ok}}
`, "3.1.0")
	doc, ok := result.Document.(*parser.OAS3Document)
	require.True(t, ok)
	op := doc.Paths["/a"].Post
	tags := op.Parameters[0]
	assert.Equal(t, map[string]any{"x-nullable": true, "x-write-only": true}, tags.Extra)
	assert.Equal(t, map[string]any{"x-nullable": true}, tags.Schema.Items.(*parser.Schema).Extra)
	assert.Equal(t, map[string]any{"x-deprecated": true, "x-example": map[string]any{"a": 1}}, op.RequestBody.Extra)
	for _, issue := range result.Issues {
		assert.NotContains(t, issue.Message, "x-", issue.Path)
	}
}

// TestOAS2FormFieldExtensionsBecomeKeywords checks that a formData parameter's
// extensions become keywords of the property it becomes.
func TestOAS2FormFieldExtensionsBecomeKeywords(t *testing.T) {
	result := convertSpec(t, `swagger: "2.0"
info: {title: t, version: "1"}
paths:
  /a:
    post:
      consumes: [application/x-www-form-urlencoded]
      parameters:
        - {name: f, in: formData, type: string, x-deprecated: true, x-example: v, x-nullable: true}
      responses: {"200": {description: ok}}
`, "3.0.3")
	requireValidOutput(t, result)
	doc, ok := result.Document.(*parser.OAS3Document)
	require.True(t, ok)
	schema := doc.Paths["/a"].Post.RequestBody.Content["application/x-www-form-urlencoded"].Schema
	assert.Equal(t, &parser.Schema{Type: "string", Deprecated: true, Example: "v", Nullable: true}, schema.Properties["f"])
	assert.Len(t, messagesAt(result, "paths./a.post.requestBody.properties.f"), 3)
}

// TestOAS3KeywordsBecomeOAS2Extensions checks the other direction: each keyword
// is written as the extension, except where OAS 2.0 declares the value inline.
func TestOAS3KeywordsBecomeOAS2Extensions(t *testing.T) {
	tests := []struct {
		name   string
		source string
		schema string
		want   *parser.Schema
	}{
		{"3.0 nullable", "3.0.3", `{type: string, nullable: true}`,
			&parser.Schema{Type: "string", Extra: map[string]any{"x-nullable": true}}},
		{"3.1 null in type", "3.1.0", `{type: [string, "null"]}`,
			&parser.Schema{Type: "string", Extra: map[string]any{"x-nullable": true}}},
		{"3.1 null in a type of three", "3.1.0", `{type: [string, integer, "null"]}`,
			&parser.Schema{Type: []any{"string", "integer"}, Extra: map[string]any{"x-nullable": true}}},
		{"3.0 anyOf of a $ref and null", "3.0.3", `{anyOf: [{$ref: '#/components/schemas/O'}, {enum: [null]}], description: d}`,
			&parser.Schema{AllOf: []*parser.Schema{{Ref: "#/definitions/O"}}, Description: "d", Extra: map[string]any{"x-nullable": true}}},
		{"3.1 anyOf of null and an allOf", "3.1.0", `{anyOf: [{type: "null"}, {allOf: [{$ref: '#/components/schemas/O'}, {required: [a]}]}]}`,
			&parser.Schema{AllOf: []*parser.Schema{{Ref: "#/definitions/O"}, {Required: []string{"a"}}}, Extra: map[string]any{"x-nullable": true}}},
		{"3.1 a type and an anyOf, both with null", "3.1.0", `{type: [object, "null"], anyOf: [{$ref: '#/components/schemas/O'}, {type: "null"}]}`,
			&parser.Schema{Type: "object", AllOf: []*parser.Schema{{Ref: "#/definitions/O"}}, Extra: map[string]any{"x-nullable": true}}},
		{"3.0 writeOnly and deprecated", "3.0.3", `{type: string, writeOnly: true, deprecated: true}`,
			&parser.Schema{Type: "string", Extra: map[string]any{"x-write-only": true, "x-deprecated": true}}},
		{"3.0 nullable with no type", "3.0.3", `{description: d, nullable: true}`,
			&parser.Schema{Description: "d"}},
		{"3.0 nullable with no type beside an anyOf", "3.0.3", `{nullable: true, anyOf: [{$ref: '#/components/schemas/O'}, {type: string}]}`,
			&parser.Schema{AnyOf: []*parser.Schema{{Ref: "#/definitions/O"}, {Type: "string"}}}},
		{"3.0 nullable beside an allOf", "3.0.3", `{type: object, nullable: true, allOf: [{$ref: '#/components/schemas/O'}]}`,
			&parser.Schema{Type: "object", Nullable: true, AllOf: []*parser.Schema{{Ref: "#/definitions/O"}}}},
		{"3.1 anyOf of null beside a type without it", "3.1.0", `{type: object, anyOf: [{$ref: '#/components/schemas/O'}, {type: "null"}]}`,
			&parser.Schema{Type: "object", AnyOf: []*parser.Schema{{Ref: "#/definitions/O"}, {Type: "null"}}}},
		{"x-nullable already false", "3.0.3", `{type: string, nullable: true, x-nullable: false}`,
			&parser.Schema{Type: "string", Nullable: true, Extra: map[string]any{"x-nullable": false}}},
		{"x-write-only already false", "3.0.3", `{type: string, writeOnly: true, x-write-only: false}`,
			&parser.Schema{Type: "string", WriteOnly: true, Extra: map[string]any{"x-write-only": false}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := convertSpec(t, `openapi: `+tt.source+`
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    O: {type: object}
    S: `+tt.schema+`
`, "2.0")
			doc, ok := result.Document.(*parser.OAS2Document)
			require.True(t, ok)
			assert.Equal(t, tt.want, doc.Definitions["S"])
			// null is not admitted there in OAS 3.1 either, so nothing changes.
			if tt.name == "3.1 anyOf of null beside a type without it" {
				assert.Empty(t, issuesAt(result, "components.schemas.S"))
				return
			}
			require.NotEmpty(t, issuesAt(result, "components.schemas.S"))
		})
	}
}

// TestOAS3ParameterKeywordsBecomeOAS2Extensions covers deprecated and example on
// a parameter and a header, and the keywords of a schema OAS 2.0 declares
// inline, which have nowhere to go.
func TestOAS3ParameterKeywordsBecomeOAS2Extensions(t *testing.T) {
	result := convertSpec(t, `openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /a:
    get:
      parameters:
        - {name: q, in: query, deprecated: true, example: cats, schema: {type: string}}
        - {name: n, in: query, schema: {type: string, nullable: true}}
        - {name: e, in: query, example: 1, x-example: 2, schema: {type: integer}}
      responses:
        "200":
          description: ok
          headers:
            X-Rate: {deprecated: true, example: 5, schema: {type: integer}}
`, "2.0")
	doc, ok := result.Document.(*parser.OAS2Document)
	require.True(t, ok)
	op := doc.Paths["/a"].Get
	params := paramsByName(op.Parameters)
	assert.Equal(t, &parser.Parameter{
		Name: "q", In: "query", Type: "string",
		Extra: map[string]any{"x-deprecated": true, "x-example": "cats"},
	}, params["q"])
	assert.Equal(t, &parser.Parameter{Name: "n", In: "query", Type: "string"}, params["n"])
	assert.Equal(t, &parser.Parameter{
		Name: "e", In: "query", Type: "integer", Example: 1,
		Extra: map[string]any{"x-example": 2},
	}, params["e"])
	assert.Equal(t, &parser.Header{
		Type:  "integer",
		Extra: map[string]any{"x-deprecated": true, "x-example": 5},
	}, op.Responses.Codes["200"].Headers["X-Rate"])

	requireIssue(t, result, "paths./a.get.parameters[0]", SeverityInfo, "'deprecated: true' written as 'x-deprecated: true'")
	requireIssue(t, result, "paths./a.get.parameters[0]", SeverityInfo, "'example' written as 'x-example'")
	requireIssue(t, result, "paths./a.get.parameters[1].schema", SeverityWarning, "Schema uses 'nullable' which is OAS 3.0+; dropped")
	requireIssue(t, result, "paths./a.get.parameters[2]", SeverityWarning, "'example' cannot be written as 'x-example'")
	requireIssue(t, result, "paths./a.get.responses.200.headers.X-Rate", SeverityInfo, "'deprecated: true' written as 'x-deprecated: true'")
}

// TestOAS2ExtensionsSurviveTheRoundTrip converts an OAS 2.0 document to each
// OAS 3.x version and back, which gives the document that was written.
func TestOAS2ExtensionsSurviveTheRoundTrip(t *testing.T) {
	parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(extensionsSpec)))
	require.NoError(t, err)
	source, ok := parsed.OAS2Document()
	require.True(t, ok)

	for _, target := range oas3Targets {
		t.Run(target.name, func(t *testing.T) {
			there := convertSpec(t, extensionsSpec, target.name)
			back, err := ConvertWithOptions(WithParsed(*there.ToParseResult()), WithTargetVersion("2.0"))
			require.NoError(t, err)
			requireValidOutput(t, back)
			doc, ok := back.Document.(*parser.OAS2Document)
			require.True(t, ok)

			assert.Equal(t, source.Definitions, doc.Definitions)
			op, srcOp := doc.Paths["/pets"].Post, source.Paths["/pets"].Post
			assert.Equal(t, srcOp.Parameters, op.Parameters)
			assert.Equal(t, srcOp.Responses.Codes["200"].Headers, op.Responses.Codes["200"].Headers)
		})
	}
}

// rtOwner and rtPet are built at OAS 2.0 and at OAS 3.x for
// TestBuilderDocumentSurvivesTheRoundTrip.
type rtOwner struct {
	Name string `json:"name"`
}

type rtPet struct {
	Tag    *string  `json:"tag"`
	Count  *int     `json:"count"`
	Secret string   `json:"secret" oas:"writeOnly=true"`
	Old    string   `json:"old" oas:"deprecated=true"`
	Owner  *rtOwner `json:"owner" oas:"nullable=true"`
}

// buildPets builds the same document at version.
func buildPets(t *testing.T, version parser.OASVersion) *parser.ParseResult {
	t.Helper()
	b := builder.New(version).SetTitle("t").SetVersion("1")
	b.AddOperation(http.MethodGet, "/pets",
		builder.WithOperationID("pets"),
		builder.WithQueryParam("q", "", builder.WithParamDeprecated(true), builder.WithParamExample("hi")),
		builder.WithResponse(http.StatusOK, rtPet{}),
	)
	result, err := b.BuildResult()
	require.NoError(t, err)
	return result
}

// TestBuilderDocumentSurvivesTheRoundTrip checks that what the builder writes
// at OAS 2.0 converts to what it writes at each OAS 3.x version, and back to
// what it wrote.
func TestBuilderDocumentSurvivesTheRoundTrip(t *testing.T) {
	built := buildPets(t, parser.OASVersion20)
	source, ok := built.OAS2Document()
	require.True(t, ok)

	for _, target := range oas3Targets {
		t.Run(target.name, func(t *testing.T) {
			there, err := ConvertWithOptions(WithParsed(*built), WithTargetVersion(target.name))
			require.NoError(t, err)
			requireValidOutput(t, there)
			converted, ok := there.Document.(*parser.OAS3Document)
			require.True(t, ok)

			direct, ok := buildPets(t, target.version).OAS3Document()
			require.True(t, ok)
			assert.Equal(t, direct.Components.Schemas, converted.Components.Schemas)
			assert.Equal(t, direct.Paths["/pets"].Get.Parameters, converted.Paths["/pets"].Get.Parameters)

			back, err := ConvertWithOptions(WithParsed(*there.ToParseResult()), WithTargetVersion("2.0"))
			require.NoError(t, err)
			doc, ok := back.Document.(*parser.OAS2Document)
			require.True(t, ok)
			assert.Equal(t, source.Definitions, doc.Definitions)
			assert.Equal(t, source.Paths["/pets"].Get.Parameters, doc.Paths["/pets"].Get.Parameters)
		})
	}
}

// TestConvertedDocumentAdmitsWhatTheSourceDid sends the same requests to
// httpvalidator against an OAS 2.0 document and against each conversion of it.
func TestConvertedDocumentAdmitsWhatTheSourceDid(t *testing.T) {
	requests := []struct {
		body  string
		valid bool
	}{
		{`{"tag": null}`, true},
		{`{"tag": 5}`, false},
		{`{"owner": null}`, true},
		{`{"owner": {"name": "x"}}`, true},
		{`{"owner": {"name": 1}}`, false},
		{`{"size": null}`, false},
		{`{"size": "S"}`, true},
		{`{"list": [1, null]}`, true},
		{`{"list": ["a"]}`, false},
		{`{"map": {"a": null, "b": 1.5}}`, true},
	}
	send := func(t *testing.T, result *parser.ParseResult, body string) bool {
		t.Helper()
		v, err := httpvalidator.New(result)
		require.NoError(t, err)
		req, err := http.NewRequest(http.MethodPost, "https://api.example.com/pets?q=x", strings.NewReader(body))
		require.NoError(t, err)
		req.Header.Set("Content-Type", "application/json")
		res, err := v.ValidateRequest(req)
		require.NoError(t, err)
		return res.Valid
	}

	// httpvalidator follows a schema $ref only in a document parsed with its
	// references resolved.
	resolved := func(t *testing.T, text string) *parser.ParseResult {
		t.Helper()
		parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(text)), parser.WithResolveRefs(true))
		require.NoError(t, err)
		return parsed
	}
	source := resolved(t, extensionsSpec)
	for _, r := range requests {
		require.Equal(t, r.valid, send(t, source, r.body), "2.0: %s", r.body)
	}
	for _, target := range oas3Targets {
		t.Run(target.name, func(t *testing.T) {
			converted := resolved(t, documentText(t, convertSpec(t, extensionsSpec, target.name).Document))
			for _, r := range requests {
				assert.Equal(t, r.valid, send(t, converted, r.body), r.body)
			}
		})
	}
}

// TestOAS2InlineBodySchemaIsReportedAtItsOperation checks that what happens in
// the schema of a body parameter written inline is reported under the
// operation holding it.
func TestOAS2InlineBodySchemaIsReportedAtItsOperation(t *testing.T) {
	result := convertSpec(t, `swagger: "2.0"
info: {title: t, version: "1"}
paths:
  /a:
    post:
      parameters:
        - name: body
          in: body
          schema:
            type: object
            properties:
              p: {type: string, x-nullable: true}
      responses: {"200": {description: ok}}
`, "3.0.3")
	assert.Equal(t, []string{"'x-nullable: true' replaced by 'nullable: true'"},
		messagesAt(result, "paths./a.post.requestBody.properties.p"))
}
