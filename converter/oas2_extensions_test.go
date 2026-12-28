package converter

import (
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/erraggy/oastools/builder"
	"github.com/erraggy/oastools/httpvalidator"
	"github.com/erraggy/oastools/internal/docpath"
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

// extensionsSpec uses the four extensions where a definition, a body schema, a
// query and a header parameter and a response header hold them. A form field is
// covered by TestOAS2FormFieldExtensionsBecomeKeywords, and the places whose
// extensions are left as written by TestOAS2ExtensionsWhereOAS3HasNoKeyword.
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
			name: "an enum and no type, so null is refused either way",
			spec: `swagger: "2.0"
info: {title: t, version: "1"}
paths: {}
definitions:
  S: {enum: [a, s], x-nullable: true}
`,
			want: map[parser.OASVersion]*parser.Schema{
				parser.OASVersion303: {Enum: []any{"a", "s"}},
				parser.OASVersion310: {Enum: []any{"a", "s"}},
			},
			message: "'x-nullable: true' dropped: the schema has no type, $ref or composition to widen, and 'enum' has no null member, so null is not accepted in either version",
		},
		{
			name: "an enum holding null",
			spec: `swagger: "2.0"
info: {title: t, version: "1"}
paths: {}
definitions:
  S: {type: string, enum: [a, null], x-nullable: true}
`,
			want: map[parser.OASVersion]*parser.Schema{
				parser.OASVersion300: {Type: "string", Enum: []any{"a", nil}, Nullable: true},
				parser.OASVersion310: {Type: []any{"string", "null"}, Enum: []any{"a", nil}},
			},
			message: "'x-nullable: true' replaced by ",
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
// into a keyword because of what they say: a value the keyword cannot take, and
// one that contradicts the keyword written beside it.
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
			warning: `'x-nullable' is "yes", not true or false; left as an extension`,
			check: func(t *testing.T, doc *parser.OAS3Document) {
				assert.Equal(t, &parser.Schema{Type: "string", Extra: map[string]any{"x-nullable": "yes"}}, doc.Components.Schemas["S"])
			},
		},
		{
			name: "x-write-only that is null",
			spec: `swagger: "2.0"
info: {title: t, version: "1"}
paths: {}
definitions:
  S: {type: string, x-write-only: null}
`,
			path:    "components.schemas.S",
			warning: "'x-write-only' is null, not true or false; left as an extension",
			check: func(t *testing.T, doc *parser.OAS3Document) {
				assert.Equal(t, &parser.Schema{Type: "string", Extra: map[string]any{"x-write-only": nil}}, doc.Components.Schemas["S"])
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

// TestReadOnlyBesideExtensionWriteOnly checks that readOnly and x-write-only,
// both true, do not become the pair of keywords OAS 3.0 forbids, and do become
// it from OAS 3.1, which allows it.
func TestReadOnlyBesideExtensionWriteOnly(t *testing.T) {
	const spec = `swagger: "2.0"
info: {title: t, version: "1"}
paths: {}
definitions:
  Str: {type: string}
  P:
    type: object
    properties:
      a: {type: string, readOnly: true, x-write-only: true}
      b: {allOf: [{$ref: '#/definitions/Str'}], readOnly: true, x-write-only: true, x-nullable: true}
      c: {$ref: '#/definitions/Str', readOnly: true, x-write-only: true}
`
	const (
		ref      = "#/components/schemas/Str"
		conflict = "'readOnly: true' and 'x-write-only: true' contradict each other in OAS 3.0.3; both left as written | The output says what 'readOnly' says: OAS 3.0 forbids both 'readOnly' and 'writeOnly' being true. Remove the one that is wrong"
	)
	extension := map[string]any{"x-write-only": true}
	tests := []struct {
		target    string
		want      map[string]*parser.Schema
		conflicts []string
	}{
		{
			target: "3.0.3",
			want: map[string]*parser.Schema{
				"a": {Type: "string", ReadOnly: true, Extra: extension},
				"b": {AnyOf: []*parser.Schema{{Ref: ref}, {Enum: []any{nil}}}, ReadOnly: true, Extra: extension},
				// Only the extension applies beside a $ref, and only with the option.
				"c": {AllOf: []*parser.Schema{{Ref: ref}}, WriteOnly: true},
			},
			conflicts: []string{"components.schemas.P.properties.a", "components.schemas.P.properties.b"},
		},
		{
			target: "3.1.0",
			want: map[string]*parser.Schema{
				"a": {Type: "string", ReadOnly: true, WriteOnly: true},
				"b": {AnyOf: []*parser.Schema{{Ref: ref}, {Type: "null"}}, ReadOnly: true, WriteOnly: true},
				"c": {Ref: ref, WriteOnly: true},
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.target, func(t *testing.T) {
			parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(spec)))
			require.NoError(t, err)
			result, err := ConvertWithOptions(WithParsed(*parsed), WithTargetVersion(tt.target), WithApplyExtensionsBesideRef(true))
			require.NoError(t, err)
			doc, ok := result.Document.(*parser.OAS3Document)
			require.True(t, ok)
			assert.Equal(t, tt.want, doc.Components.Schemas["P"].Properties)
			var conflicts []string
			for _, issue := range result.Issues {
				if strings.Contains(issue.Message, "contradict") {
					assert.Equal(t, SeverityWarning, issue.Severity)
					assert.Equal(t, conflict, issue.Message+" | "+issue.Context)
					conflicts = append(conflicts, issue.Path)
				}
			}
			assert.Equal(t, tt.conflicts, conflicts)
		})
	}
}

// TestReadOnlyAndWriteOnlyGoingDown checks that a schema holding both keywords
// as true, which OAS 3.1 and 3.2 allow, is reported where OAS 3.0 forbids the
// pair, and says the same at OAS 2.0 with nothing reported against it.
func TestReadOnlyAndWriteOnlyGoingDown(t *testing.T) {
	const (
		spec31 = `openapi: 3.1.0
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    Str: {type: string}
    A: {type: string, readOnly: true, writeOnly: true}
    B: {$ref: '#/components/schemas/Str', readOnly: true, writeOnly: true}
`
		spec32 = `openapi: 3.2.0
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    Str: {type: string}
    A: {type: string, readOnly: true, writeOnly: true}
    B: {$ref: '#/components/schemas/Str', readOnly: true, writeOnly: true}
`
	)
	for source, spec := range map[string]string{"3.1.0": spec31, "3.2.0": spec32} {
		t.Run(source, func(t *testing.T) {
			report := "'readOnly: true' and 'writeOnly: true' both left as written, which OAS 3.0.3 forbids together | OAS " + source + " allows the pair, so neither is dropped. Remove one of them for a valid OAS 3.0.3 document"
			down30 := convertSpec(t, spec, "3.0.3")
			doc30, ok := down30.Document.(*parser.OAS3Document)
			require.True(t, ok)
			assert.Equal(t, &parser.Schema{Type: "string", ReadOnly: true, WriteOnly: true}, doc30.Components.Schemas["A"])
			assert.Equal(t, &parser.Schema{AllOf: []*parser.Schema{{Ref: "#/components/schemas/Str"}}, ReadOnly: true, WriteOnly: true}, doc30.Components.Schemas["B"])
			assert.Equal(t, []string{report}, reportsAt(down30, "components.schemas.A"))
			assert.Contains(t, reportsAt(down30, "components.schemas.B"), report)
			assert.Equal(t, 2, down30.WarningCount)

			down20 := convertSpec(t, spec, "2.0")
			doc20, ok := down20.Document.(*parser.OAS2Document)
			require.True(t, ok)
			extension := map[string]any{"x-write-only": true}
			assert.Equal(t, &parser.Schema{Type: "string", ReadOnly: true, Extra: extension}, doc20.Definitions["A"])
			assert.Equal(t, &parser.Schema{AllOf: []*parser.Schema{{Ref: "#/definitions/Str"}}, ReadOnly: true, Extra: extension}, doc20.Definitions["B"])
			assert.Zero(t, down20.WarningCount)
		})
	}
}

// TestReadOnlyAndWriteOnlyAreReportedFromEveryVersion checks that a source which
// writes both keywords as true is told that OAS 3.0 forbids the pair, whether or
// not an x-write-only stands beside them, and not where the pair is beside a
// $ref, where OAS 3.0 ignores it.
func TestReadOnlyAndWriteOnlyAreReportedFromEveryVersion(t *testing.T) {
	const report = "'readOnly: true' and 'writeOnly: true' both left as written, which OAS 3.0.3 forbids together | Neither says which is meant, so neither is dropped. Remove one of them for a valid OAS 3.0.3 document"
	tests := []struct {
		name, spec string
		reported   []string
	}{
		{
			name: "from 2.0",
			spec: `swagger: "2.0"
info: {title: t, version: "1"}
paths: {}
definitions:
  Str: {type: string}
  A: {type: string, readOnly: true, writeOnly: true}
  B: {properties: {p: {type: string, readOnly: true, writeOnly: true, x-write-only: true}}}
  R: {$ref: '#/definitions/Str', readOnly: true, writeOnly: true}
`,
			reported: []string{"components.schemas.A", "components.schemas.B.properties.p"},
		},
		{
			name: "from 3.0",
			spec: `openapi: 3.0.0
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    Str: {type: string}
    A: {type: string, readOnly: true, writeOnly: true}
    R: {$ref: '#/components/schemas/Str', readOnly: true, writeOnly: true}
`,
			reported: []string{"components.schemas.A"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := convertSpec(t, tt.spec, "3.0.3")
			assert.Equal(t, &parser.Schema{Type: "string", ReadOnly: true, WriteOnly: true}, schemasOf(t, result)["A"])
			var reported []string
			for _, issue := range result.Issues {
				if issue.Severity == SeverityWarning {
					assert.Equal(t, report, issue.Message+" | "+issue.Context)
					reported = append(reported, issue.Path)
				}
			}
			assert.Equal(t, tt.reported, reported)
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

// TestOAS2FormItemsKeepTheirExtensions checks a formData array: its own
// extensions become keywords of its property, while those of the Items Objects
// below it stay as written with nothing reported, and converting back gives each
// of them where the source had it.
func TestOAS2FormItemsKeepTheirExtensions(t *testing.T) {
	const form = "application/x-www-form-urlencoded"
	const path = "paths./a.post.requestBody.properties.ids"
	kept := map[string]any{"x-nullable": true, "x-write-only": true, "x-deprecated": true, "x-example": 1}
	tests := []struct {
		name  string
		spec  string
		items *parser.Schema
	}{
		{
			name: "declared on the operation",
			spec: `swagger: "2.0"
info: {title: t, version: "1"}
paths:
  /a:
    post:
      consumes: [application/x-www-form-urlencoded]
      parameters:
        - {name: ids, in: formData, type: array, x-nullable: true, x-write-only: true, x-deprecated: true, x-example: [1], items: {type: integer, x-nullable: true, x-write-only: true, x-deprecated: true, x-example: 1}}
      responses: {"200": {description: ok}}
`,
			items: &parser.Schema{Type: "integer", Extra: kept},
		},
		{
			name: "items of items",
			spec: `swagger: "2.0"
info: {title: t, version: "1"}
paths:
  /a:
    post:
      consumes: [application/x-www-form-urlencoded]
      parameters:
        - {name: ids, in: formData, type: array, x-nullable: true, x-write-only: true, x-deprecated: true, x-example: [1], items: {type: array, x-nullable: true, x-write-only: true, x-deprecated: true, x-example: 1, items: {type: integer, x-nullable: true, x-write-only: true, x-deprecated: true, x-example: 1}}}
      responses: {"200": {description: ok}}
`,
			items: &parser.Schema{Type: "array", Extra: kept, Items: &parser.Schema{Type: "integer", Extra: kept}},
		},
		{
			name: "a $ref to a root parameter",
			spec: `swagger: "2.0"
info: {title: t, version: "1"}
parameters:
  Ids: {name: ids, in: formData, type: array, x-nullable: true, x-write-only: true, x-deprecated: true, x-example: [1], items: {type: integer, x-nullable: true, x-write-only: true, x-deprecated: true, x-example: 1}}
paths:
  /a:
    post:
      consumes: [application/x-www-form-urlencoded]
      parameters:
        - {$ref: '#/parameters/Ids'}
      responses: {"200": {description: ok}}
`,
			items: &parser.Schema{Type: "integer", Extra: kept},
		},
		{
			name: "declared on the path item",
			spec: `swagger: "2.0"
info: {title: t, version: "1"}
paths:
  /a:
    parameters:
      - {name: ids, in: formData, type: array, x-nullable: true, x-write-only: true, x-deprecated: true, x-example: [1], items: {type: integer, x-nullable: true, x-write-only: true, x-deprecated: true, x-example: 1}}
    post:
      consumes: [application/x-www-form-urlencoded]
      responses: {"200": {description: ok}}
`,
			items: &parser.Schema{Type: "integer", Extra: kept},
		},
	}
	for _, tt := range tests {
		for _, target := range []string{"3.0.3", "3.1.0", "3.2.0"} {
			t.Run(tt.name+" to "+target, func(t *testing.T) {
				result := convertSpec(t, tt.spec, target)
				requireValidOutput(t, result)
				doc, ok := result.Document.(*parser.OAS3Document)
				require.True(t, ok)
				want := &parser.Schema{Type: "array", WriteOnly: true, Deprecated: true, Example: []any{1}, Items: tt.items}
				if target == "3.0.3" {
					want.Nullable = true
				} else {
					want.Type = []any{"array", "null"}
				}
				assert.Equal(t, want, doc.Paths["/a"].Post.RequestBody.Content[form].Schema.Properties["ids"])
				var replaced []string
				for _, message := range messagesAt(result, path) {
					if strings.Contains(message, "' replaced by ") {
						replaced = append(replaced, message)
					}
				}
				assert.Len(t, replaced, 4)
				for _, issue := range result.Issues {
					assert.NotContains(t, issue.Path, ".items")
				}

				back, err := New().ConvertParsed(*result.ToParseResult(), "2.0")
				require.NoError(t, err)
				old, ok := back.Document.(*parser.OAS2Document)
				require.True(t, ok)
				params := old.Paths["/a"].Post.Parameters
				require.Len(t, params, 1)
				assert.Equal(t, &parser.Schema{
					Type: "array", Example: []any{1}, Items: tt.items,
					Extra: map[string]any{"x-nullable": true, "x-write-only": true, "x-deprecated": true},
				}, params[0].Schema.Properties["ids"])
			})
		}
	}
}

// TestOAS2FormItemsExtensionAloneReportsNothing checks a formData array whose
// only extension is on its Items Object.
func TestOAS2FormItemsExtensionAloneReportsNothing(t *testing.T) {
	for _, target := range []string{"3.0.3", "3.1.0", "3.2.0"} {
		t.Run(target, func(t *testing.T) {
			result := convertSpec(t, `swagger: "2.0"
info: {title: t, version: "1"}
paths:
  /a:
    post:
      consumes: [application/x-www-form-urlencoded]
      parameters:
        - {name: ids, in: formData, type: array, collectionFormat: multi, items: {type: integer, x-nullable: true}}
      responses: {"200": {description: ok}}
`, target)
			doc, ok := result.Document.(*parser.OAS3Document)
			require.True(t, ok)
			assert.Equal(t, &parser.Schema{
				Type:  "array",
				Items: &parser.Schema{Type: "integer", Extra: map[string]any{"x-nullable": true}},
			}, doc.Paths["/a"].Post.RequestBody.Content["application/x-www-form-urlencoded"].Schema.Properties["ids"])
			for _, issue := range result.Issues {
				assert.NotContains(t, issue.Path, "requestBody")
			}
		})
	}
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
		{"3.1 null in type beside a $ref", "3.1.0", `{$ref: '#/components/schemas/O', type: [object, "null"]}`,
			&parser.Schema{AllOf: []*parser.Schema{{Ref: "#/definitions/O"}}, Type: []any{"object", "null"}}},
		{"3.1 null in type beside an anyOf of two others", "3.1.0", `{type: [string, "null"], anyOf: [{minLength: 1}, {maxLength: 3}]}`,
			&parser.Schema{Type: []any{"string", "null"}, AnyOf: []*parser.Schema{{MinLength: new(1)}, {MaxLength: new(3)}}}},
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
			// null is not admitted there in OAS 3.1 either, so there is no null
			// to report.
			if tt.name == "3.1 anyOf of null beside a type without it" {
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

// TestOAS2PathParameterExtensionsBecomeKeywords checks x-deprecated and
// x-example on a path parameter, as on a query or header one.
func TestOAS2PathParameterExtensionsBecomeKeywords(t *testing.T) {
	result := convertSpec(t, `swagger: "2.0"
info: {title: t, version: "1"}
paths:
  /pets/{id}:
    get:
      parameters:
        - {name: id, in: path, required: true, type: string, x-deprecated: true, x-example: p1}
      responses: {"200": {description: ok}}
`, "3.0.3")
	doc, ok := result.Document.(*parser.OAS3Document)
	require.True(t, ok)
	assert.Equal(t, &parser.Parameter{
		Name: "id", In: "path", Required: true, Deprecated: true, Example: "p1",
		Schema: &parser.Schema{Type: "string"},
	}, doc.Paths["/pets/{id}"].Get.Parameters[0])
}

// TestOAS2ExtensionExampleIsACopy checks that the x-example a parameter and a
// header are given is the output's own, so changing it leaves the source as it
// was.
func TestOAS2ExtensionExampleIsACopy(t *testing.T) {
	parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(`openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /a:
    get:
      parameters:
        - {name: q, in: query, schema: {type: object}, example: {a: [1]}}
      responses:
        "200":
          description: ok
          headers:
            X-A: {schema: {type: object}, example: {b: [2]}}
`)))
	require.NoError(t, err)
	res, err := ConvertWithOptions(WithParsed(*parsed), WithTargetVersion("2.0"))
	require.NoError(t, err)
	out, ok := res.Document.(*parser.OAS2Document)
	require.True(t, ok)

	op := out.Paths["/a"].Get
	op.Parameters[0].Extra["x-example"].(map[string]any)["a"].([]any)[0] = "changed"
	op.Responses.Codes["200"].Headers["X-A"].Extra["x-example"].(map[string]any)["b"].([]any)[0] = "changed"

	src, ok := parsed.OAS3Document()
	require.True(t, ok)
	srcOp := src.Paths["/a"].Get
	assert.Equal(t, map[string]any{"a": []any{1}}, srcOp.Parameters[0].Example)
	assert.Equal(t, map[string]any{"b": []any{2}}, srcOp.Responses.Codes["200"].Headers["X-A"].Example)
}

// TestReferencedNullMemberKeepsTheAnyOf checks that an anyOf of a schema and
// null whose null member a $ref names is left as written going to OAS 2.0, so
// the $ref keeps its target, while one whose other member a $ref names is
// written with x-nullable and the $ref follows that member.
func TestReferencedNullMemberKeepsTheAnyOf(t *testing.T) {
	result := convertSpec(t, `openapi: 3.1.0
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    O: {type: object}
    S: {anyOf: [{$ref: '#/components/schemas/O'}, {type: "null"}]}
    N: {anyOf: [{$ref: '#/components/schemas/O'}, {type: "null"}]}
    T: {$ref: '#/components/schemas/S/anyOf/1'}
    U: {$ref: '#/components/schemas/N/anyOf/0'}
    Z: {anyOf: [{type: "null"}, {type: "null"}]}
    V: {$ref: '#/components/schemas/Z/anyOf/0'}
    W: {$ref: '#/components/schemas/Z/anyOf/1'}
`, "2.0")
	doc, ok := result.Document.(*parser.OAS2Document)
	require.True(t, ok)
	assert.Equal(t, &parser.Schema{AnyOf: []*parser.Schema{{Ref: "#/definitions/O"}, {Type: "null"}}}, doc.Definitions["S"])
	assert.Equal(t, &parser.Schema{Ref: "#/definitions/S/anyOf/1"}, doc.Definitions["T"])
	assert.Equal(t, &parser.Schema{
		AllOf: []*parser.Schema{{Ref: "#/definitions/O"}},
		Extra: map[string]any{"x-nullable": true},
	}, doc.Definitions["N"])
	assert.Equal(t, &parser.Schema{Ref: "#/definitions/N/allOf/0"}, doc.Definitions["U"])
	requireIssue(t, result, "components.schemas.S", SeverityWarning,
		"An 'anyOf' of a schema and null left as written, since a $ref points to its null member, which 'x-nullable: true' would leave nothing to point to")
	// Two null members are not a schema and null.
	for _, issue := range issuesAt(result, "components.schemas.Z") {
		assert.NotContains(t, issue.Message, "points to its null member")
	}
	for _, issue := range issuesAt(result, "components.schemas.N") {
		assert.Equal(t, SeverityInfo, issue.Severity, issue.Message)
	}
	for _, issue := range result.Issues {
		assert.NotEqual(t, SeverityCritical, issue.Severity, issue.Path+": "+issue.Message)
	}
}

// TestOAS3TypeListBuiltInGoBecomesOAS2Extension checks a type list held as
// []string, which only a document built in Go has.
func TestOAS3TypeListBuiltInGoBecomesOAS2Extension(t *testing.T) {
	doc := &parser.OAS3Document{
		OpenAPI:    "3.1.0",
		OASVersion: parser.OASVersion310,
		Info:       &parser.Info{Title: "t", Version: "1"},
		Paths:      parser.Paths{},
		Components: &parser.Components{Schemas: map[string]*parser.Schema{
			"S": {Type: []string{"string", "null"}},
		}},
	}
	res, err := ConvertWithOptions(WithParsed(parser.ParseResult{Document: doc, Version: "3.1.0", OASVersion: parser.OASVersion310}), WithTargetVersion("2.0"))
	require.NoError(t, err)
	out, ok := res.Document.(*parser.OAS2Document)
	require.True(t, ok)
	assert.Equal(t, &parser.Schema{Type: "string", Extra: map[string]any{"x-nullable": true}}, out.Definitions["S"])
}

// TestOAS3ExtensionsThatGainMeaningAreReported checks that an x- extension an
// OAS 3.x source writes, where OAS 3.x gives it no meaning, is left as written
// going to OAS 2.0, which reads it as a keyword, and reported there. One that
// says what the keywords say, or says false, is not.
func TestOAS3ExtensionsThatGainMeaningAreReported(t *testing.T) {
	result := convertSpec(t, `openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /p:
    get:
      parameters:
        - {name: q, in: query, schema: {type: string}, x-deprecated: true, x-example: a}
        - {name: r, in: query, schema: {type: string, x-example: b}}
      responses:
        "200":
          description: ok
          headers:
            X-A: {schema: {type: string}, x-deprecated: true, x-example: c}
components:
  schemas:
    S: {type: string, x-nullable: true, x-write-only: true, x-deprecated: true}
    T: {type: string, nullable: true, x-nullable: true}
    U: {type: string, x-nullable: false, x-write-only: false}
`, "2.0")
	doc, ok := result.Document.(*parser.OAS2Document)
	require.True(t, ok)
	assert.Equal(t, map[string]any{"x-nullable": true, "x-write-only": true, "x-deprecated": true}, doc.Definitions["S"].Extra)
	assert.Equal(t, map[string]any{"x-example": "b"}, doc.Paths["/p"].Get.Parameters[1].Extra)

	gained := func(path string) []string {
		var found []string
		for _, issue := range issuesAt(result, path) {
			if strings.Contains(issue.Message, "which OAS 2.0 reads as") {
				assert.Equal(t, SeverityWarning, issue.Severity)
				found = append(found, issue.Message)
			}
		}
		return found
	}
	assert.Equal(t, []string{
		"'x-deprecated: true' left as written, which OAS 2.0 reads as 'deprecated: true' though the source does not say so",
		"'x-nullable: true' left as written, which OAS 2.0 reads as admitting null though the source does not say so",
		"'x-write-only: true' left as written, which OAS 2.0 reads as 'writeOnly: true' though the source does not say so",
	}, gained("components.schemas.S"))
	assert.Len(t, gained("paths./p.get.parameters[0]"), 2)
	assert.Len(t, gained("paths./p.get.parameters[1]"), 1)
	assert.Len(t, gained("paths./p.get.responses.200.headers.X-A"), 2)
	assert.Empty(t, gained("components.schemas.T"))
	assert.Empty(t, gained("components.schemas.U"))
}

// TestInlineDeclarationKeepsExtensions checks that the extensions of a schema
// OAS 2.0 declares inline reach the parameter, header or Items Object
// declaring it, so x-nullable on an Items Object survives a conversion to OAS
// 3.x and back.
func TestInlineDeclarationKeepsExtensions(t *testing.T) {
	const spec = `swagger: "2.0"
info: {title: t, version: "1"}
host: api.example.com
paths:
  /a:
    get:
      parameters:
        - {name: tags, in: query, type: array, items: {type: string, x-nullable: true, x-a: 1}}
      responses:
        "200":
          description: ok
          headers:
            X-L: {type: array, items: {type: integer, x-nullable: true}}
`
	parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(spec)))
	require.NoError(t, err)
	source, ok := parsed.OAS2Document()
	require.True(t, ok)
	for _, target := range oas3Targets {
		t.Run(target.name, func(t *testing.T) {
			there := convertSpec(t, spec, target.name)
			back, err := ConvertWithOptions(WithParsed(*there.ToParseResult()), WithTargetVersion("2.0"))
			require.NoError(t, err)
			doc, ok := back.Document.(*parser.OAS2Document)
			require.True(t, ok)
			assert.Equal(t, source.Paths["/a"].Get.Parameters, doc.Paths["/a"].Get.Parameters)
			assert.Equal(t, source.Paths["/a"].Get.Responses.Codes["200"].Headers, doc.Paths["/a"].Get.Responses.Codes["200"].Headers)
		})
	}

	result := convertSpec(t, `openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /a:
    get:
      parameters:
        - {name: q, in: query, schema: {type: string, x-a: 1, x-b: 2, other: 4}, x-a: 3}
        - {name: l, in: query, schema: {type: array, items: {type: string, x-c: 5}}}
      responses:
        "200":
          description: ok
          headers:
            X-H: {schema: {type: string, x-d: 6}}
components:
  schemas:
    I: {$ref: '#/paths/~1a/get/parameters/1/schema/items'}
`, "2.0")
	doc, ok := result.Document.(*parser.OAS2Document)
	require.True(t, ok)
	op := doc.Paths["/a"].Get
	assert.Equal(t, map[string]any{"x-a": 3, "x-b": 2}, op.Parameters[0].Extra)
	// A mark a $ref left is not written, and the $ref is reported, since an
	// Items Object is not a schema a $ref can name.
	assert.Equal(t, map[string]any{"x-c": 5}, op.Parameters[1].Items.Extra)
	assert.NotContains(t, documentText(t, result.Document), refMarkPrefix)
	requireIssue(t, result, "components.schemas.I", SeverityCritical, "names something that is not in the converted document")
	assert.Equal(t, map[string]any{"x-d": 6}, op.Responses.Codes["200"].Headers["X-H"].Extra)
	requireIssue(t, result, "paths./a.get.parameters[0]", SeverityWarning, "Schema extension 'x-a' left out: the parameter holds another value for it")
}

// TestExamplesMapGoingToOAS2 checks the examples map of a parameter and a
// header, which OAS 2.0 has no field for: one named example holding a value is
// written as x-example and read back as example, and any other map is reported
// as dropped.
func TestExamplesMapGoingToOAS2(t *testing.T) {
	result := convertSpec(t, `openapi: 3.2.0
info: {title: t, version: "1"}
paths:
  /a:
    get:
      parameters:
        - name: two
          in: query
          schema: {type: string}
          examples:
            short: {value: ab}
            long: {value: abcdef}
        - name: one
          in: query
          schema: {type: object}
          examples:
            only: {summary: s, value: {a: [1]}}
        - name: data
          in: query
          schema: {type: string}
          examples:
            only: {dataValue: d}
        - name: byref
          in: query
          schema: {type: string}
          examples:
            only: {$ref: '#/components/examples/E', value: beside}
        - name: held
          in: query
          schema: {type: string}
          x-example: h
          examples:
            only: {value: v}
        - name: external
          in: query
          schema: {type: string}
          examples:
            only: {externalValue: 'https://example.com/e'}
        - name: serialized
          in: query
          schema: {type: string}
          examples:
            only: {serializedValue: s}
      responses:
        "200":
          description: ok
          headers:
            X-A:
              schema: {type: integer}
              examples:
                one: {value: 1}
components:
  examples:
    E: {value: e}
`, "2.0")
	doc, ok := result.Document.(*parser.OAS2Document)
	require.True(t, ok)
	params := doc.Paths["/a"].Get.Parameters
	header := doc.Paths["/a"].Get.Responses.Codes["200"].Headers["X-A"]
	assert.Nil(t, params[0].Extra)
	assert.Equal(t, map[string]any{"x-example": map[string]any{"a": []any{1}}}, params[1].Extra)
	assert.Equal(t, map[string]any{"x-example": "d"}, params[2].Extra)
	assert.Nil(t, params[3].Extra)
	assert.Equal(t, map[string]any{"x-example": "h"}, params[4].Extra)
	assert.Nil(t, params[5].Extra)
	assert.Nil(t, params[6].Extra)
	assert.Equal(t, map[string]any{"x-example": 1}, header.Extra)

	requireIssue(t, result, "paths./a.get.parameters[0]", SeverityWarning,
		"'examples' dropped, with 2 named example(s): an OAS 2.0 parameter has no field for them")
	requireIssue(t, result, "paths./a.get.parameters[1]", SeverityInfo,
		"The one named example 'only' written as 'x-example', without its summary and description")
	requireIssue(t, result, "paths./a.get.parameters[2]", SeverityInfo,
		"The one named example 'only' written as 'x-example'")
	requireIssue(t, result, "paths./a.get.parameters[3]", SeverityWarning,
		"'examples' dropped, with 1 named example(s): an OAS 2.0 parameter has no field for them")
	for i := 3; i <= 6; i++ {
		requireIssue(t, result, fmt.Sprintf("paths./a.get.parameters[%d]", i), SeverityWarning,
			"'examples' dropped, with 1 named example(s): an OAS 2.0 parameter has no field for them")
	}
	// A dataValue written as x-example, or reported with its map, is not
	// reported again as an OAS 3.2 field OAS 2.0 lacks.
	for _, issue := range result.Issues {
		assert.NotContains(t, issue.Message, "'dataValue' is OAS 3.2+ only", issue.Path)
		assert.NotContains(t, issue.Message, "'serializedValue' is OAS 3.2+ only", issue.Path)
	}
	requireIssue(t, result, "paths./a.get.responses.200.headers.X-A", SeverityInfo,
		"The one named example 'one' written as 'x-example'")

	// Converting back gives each value as the example.
	back, err := ConvertWithOptions(WithParsed(*result.ToParseResult()), WithTargetVersion("3.2.0"))
	require.NoError(t, err)
	out, ok := back.Document.(*parser.OAS3Document)
	require.True(t, ok)
	assert.Equal(t, map[string]any{"a": []any{1}}, out.Paths["/a"].Get.Parameters[1].Example)
	assert.Equal(t, 1, out.Paths["/a"].Get.Responses.Codes["200"].Headers["X-A"].Example)
}

// TestOneNamedExampleIsACopy checks that the x-example written from a named
// example is the output's own.
func TestOneNamedExampleIsACopy(t *testing.T) {
	parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(`openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /a:
    get:
      parameters:
        - name: one
          in: query
          schema: {type: object}
          examples:
            only: {value: {a: [1]}}
      responses: {"200": {description: ok}}
`)))
	require.NoError(t, err)
	res, err := ConvertWithOptions(WithParsed(*parsed), WithTargetVersion("2.0"))
	require.NoError(t, err)
	out, ok := res.Document.(*parser.OAS2Document)
	require.True(t, ok)
	out.Paths["/a"].Get.Parameters[0].Extra["x-example"].(map[string]any)["a"].([]any)[0] = "changed"
	src, ok := parsed.OAS3Document()
	require.True(t, ok)
	assert.Equal(t, map[string]any{"a": []any{1}}, src.Paths["/a"].Get.Parameters[0].Examples["only"].Value)
}

// TestRequestBodyExamplesAreReportedOnce checks that a request body's examples
// going to OAS 2.0, reported as dropped with their map, are not reported again
// by the OAS 3.2 pass for a dataValue or serializedValue in them.
func TestRequestBodyExamplesAreReportedOnce(t *testing.T) {
	result := convertSpec(t, `openapi: 3.2.0
info: {title: t, version: "1"}
paths:
  /a:
    post:
      requestBody:
        content:
          application/json:
            schema: {type: integer}
            examples: {d: {dataValue: 2}, s: {serializedValue: '3'}}
      responses: {"200": {description: ok}}
`, "2.0")
	assert.Equal(t, []string{"RequestBody examples are dropped | An OAS 2.0 body parameter carries no example"},
		reportsAt(result, "paths./a.post.requestBody.content.application/json.examples"))
	assert.Empty(t, issuesAt(result, "paths./a.post.requestBody.content.application/json.examples.d"))
	assert.Empty(t, issuesAt(result, "paths./a.post.requestBody.content.application/json.examples.s"))
}

// TestReusedConverterReportsDataValue checks that a Converter which has written
// a dataValue as x-example, converting a document to OAS 2.0, still reports the
// dataValue when it converts the same document to 3.0.
func TestReusedConverterReportsDataValue(t *testing.T) {
	parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(`openapi: 3.2.0
info: {title: t, version: "1"}
paths:
  /a:
    get:
      parameters:
        - {name: d, in: query, schema: {type: integer}, examples: {only: {dataValue: 7}}}
      responses: {"200": {description: ok}}
    post:
      requestBody:
        content:
          application/json: {schema: {type: integer}, examples: {only: {dataValue: 8}}}
      responses: {"200": {description: ok}}
`)))
	require.NoError(t, err)
	c := New()
	_, err = c.ConvertParsed(*parsed, "2.0")
	require.NoError(t, err)
	result, err := c.ConvertParsed(*parsed, "3.0.3")
	require.NoError(t, err)
	for _, path := range []string{
		"paths./a.get.parameters[0].examples.only",
		"paths./a.post.requestBody.content.application/json.examples.only",
	} {
		assert.Equal(t, []string{"'dataValue' is OAS 3.2+ only and has no equivalent in OAS 3.0.3 | The field is preserved in the output, which is no longer a valid OAS 3.0.3 document; remove it or keep the target at 3.2"},
			reportsAt(result, path))
	}
}

// oas32FieldPaths returns the path of each issue reporting an OAS 3.2 field.
func oas32FieldPaths(result *ConversionResult) []string {
	var paths []string
	for _, issue := range result.Issues {
		if strings.Contains(issue.Message, "is OAS 3.2+ only") {
			paths = append(paths, issue.Path)
		}
	}
	return paths
}

// TestReferencedExampleIsReportedOnce checks that a dataValue of a header, a
// parameter or a request body reached through a $ref, which going to OAS 2.0
// is written as x-example or dropped with its map, is not also reported as a
// field the output keeps.
func TestReferencedExampleIsReportedOnce(t *testing.T) {
	const written = "The one named example 'one' written as 'x-example' | OAS 2.0 has no 'examples' here, and 'x-example' holds one value"
	const dropped = "RequestBody examples are dropped | An OAS 2.0 body parameter carries no example"
	tests := []struct {
		name   string
		spec   string
		path   string
		report string
	}{
		{
			name: "a header in components.headers",
			spec: `openapi: 3.2.0
info: {title: t, version: "1"}
paths:
  /a:
    get:
      responses:
        "200":
          description: ok
          headers:
            X-A: {$ref: '#/components/headers/H'}
components:
  headers:
    H: {schema: {type: string}, examples: {one: {dataValue: v}}}
`,
			path:   "paths./a.get.responses.200.headers.X-A",
			report: written,
		},
		{
			name: "a parameter in components.pathItems",
			spec: `openapi: 3.2.0
info: {title: t, version: "1"}
paths:
  /b: {$ref: '#/components/pathItems/PI'}
components:
  pathItems:
    PI:
      get:
        parameters: [{name: q, in: query, schema: {type: string}, examples: {one: {dataValue: w}}}]
        responses: {"200": {description: ok}}
`,
			path:   "paths./b.get.parameters[0]",
			report: written,
		},
		{
			name: "a request body in components.requestBodies",
			spec: `openapi: 3.2.0
info: {title: t, version: "1"}
paths:
  /c:
    post:
      requestBody: {$ref: '#/components/requestBodies/B'}
      responses: {"200": {description: ok}}
components:
  requestBodies:
    B: {content: {application/json: {schema: {type: string}, examples: {one: {dataValue: v}}}}}
`,
			path:   "components.requestBodies.B.content.application/json.examples",
			report: dropped,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := convertSpec(t, tt.spec, "2.0")
			assert.Contains(t, reportsAt(result, tt.path), tt.report)
			assert.Empty(t, oas32FieldPaths(result))
		})
	}
}

// TestSharedExampleIsReportedAtEverySite checks that an Example Object reached
// at several sites, as one built in Go may be, has its dataValue reported at
// each site no other issue speaks for, and not at a parameter, header or
// request body, whose examples are reported as written or dropped.
func TestSharedExampleIsReportedAtEverySite(t *testing.T) {
	shared := &parser.Example{DataValue: "v"}
	examples := func() map[string]*parser.Example { return map[string]*parser.Example{"one": shared} }
	schema := func() *parser.Schema { return &parser.Schema{Type: "string"} }
	doc := &parser.OAS3Document{
		OpenAPI: "3.2.0", OASVersion: parser.OASVersion320,
		Info: &parser.Info{Title: "t", Version: "1"},
		Paths: parser.Paths{"/p": &parser.PathItem{Post: &parser.Operation{
			Parameters: []*parser.Parameter{{Name: "q", In: "query", Schema: schema(), Examples: examples()}},
			RequestBody: &parser.RequestBody{Content: map[string]*parser.MediaType{
				"application/json": {Schema: schema(), Examples: examples()},
			}},
			Responses: &parser.Responses{Codes: map[string]*parser.Response{"200": {
				Description: "ok",
				Headers:     map[string]*parser.Header{"X-A": {Schema: schema(), Examples: examples()}},
				Content:     map[string]*parser.MediaType{"application/json": {Schema: schema(), Examples: examples()}},
			}}},
		}}},
		Components: &parser.Components{Examples: examples()},
	}
	source := parser.ParseResult{Document: doc, Version: "3.2.0", OASVersion: parser.OASVersion320}
	for range 50 {
		result, err := New().ConvertParsed(source, "2.0")
		require.NoError(t, err)
		require.Equal(t, []string{
			"components.examples.one",
			"paths./p.post.responses.200.content.application/json.examples.one",
		}, oas32FieldPaths(result))
	}
}

// TestConstRefusingNullGoingToOAS2 checks that a schema whose const is not null
// is not given x-nullable for the null its type or anyOf names, which the const
// refuses, and that OAS 2.0, which has no const, is not told null is accepted.
func TestConstRefusingNullGoingToOAS2(t *testing.T) {
	const (
		refused  = ", since 'const' is not null and refuses null | OAS 3.1.0 applies 'const' whatever the other keywords admit"
		fromType = "'null' in 'type' removed, with no 'x-nullable: true' written" + refused
		fromAny  = "An 'anyOf' of a schema and null written as 'allOf', with no 'x-nullable: true' written" + refused
	)
	tests := []struct {
		name    string
		spec    string
		want    *parser.Schema
		reports []string
	}{
		{
			name: "an anyOf of a schema and null",
			spec: `openapi: 3.1.0
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    S: {const: a, anyOf: [{type: string}, {type: "null"}]}
`,
			want:    &parser.Schema{Const: "a", AllOf: []*parser.Schema{{Type: "string"}}},
			reports: []string{fromAny},
		},
		{
			name: "null in type",
			spec: `openapi: 3.1.0
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    S: {const: a, type: [string, "null"]}
`,
			want:    &parser.Schema{Const: "a", Type: "string"},
			reports: []string{fromType},
		},
		{
			name: "null in type and an enum that lists it",
			spec: `openapi: 3.1.0
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    S: {const: a, enum: [a, null], type: [string, "null"]}
`,
			want:    &parser.Schema{Const: "a", Enum: []any{"a", nil}, Type: "string"},
			reports: []string{fromType},
		},
		{
			name: "null in type beside an allOf, which has nothing left to refuse",
			spec: `openapi: 3.1.0
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    S: {const: a, type: [string, "null"], allOf: [{minLength: 1}]}
`,
			want:    &parser.Schema{Const: "a", Type: "string", AllOf: []*parser.Schema{{MinLength: new(1)}}},
			reports: []string{fromType},
		},
		{
			name: "null in type beside an allOf and a oneOf of a schema and null, which stays",
			spec: `openapi: 3.1.0
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    S: {const: a, type: [string, "null"], allOf: [{minLength: 1}], oneOf: [{type: string}, {type: "null"}]}
`,
			want: &parser.Schema{Const: "a", Type: "string", AllOf: []*parser.Schema{{MinLength: new(1)}},
				OneOf: []*parser.Schema{{Type: "string"}, {Type: "null"}}},
			reports: []string{fromType},
		},
		{
			name: "null in type beside an allOf and an anyOf of a schema and null, which stays",
			spec: `openapi: 3.1.0
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    S: {const: a, type: [string, "null"], allOf: [{minLength: 1}], anyOf: [{type: string}, {type: "null"}]}
`,
			want: &parser.Schema{Const: "a", Type: "string", AllOf: []*parser.Schema{{MinLength: new(1)}},
				AnyOf: []*parser.Schema{{Type: "string"}, {Type: "null"}}},
			reports: []string{fromType},
		},
		{
			name: "a oneOf of a schema and null",
			spec: `openapi: 3.1.0
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    S: {const: a, oneOf: [{type: string}, {type: "null"}]}
`,
			want:    &parser.Schema{Const: "a", AllOf: []*parser.Schema{{Type: "string"}}},
			reports: []string{strings.Replace(fromAny, "An 'anyOf'", "A 'oneOf'", 1)},
		},
		{
			name: "a type of null alone, which stays",
			spec: `openapi: 3.1.0
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    S: {const: a, type: "null"}
`,
			want: &parser.Schema{Const: "a", Type: "null"},
		},
		{
			name: "an x-nullable of false, which agrees",
			spec: `openapi: 3.1.0
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    S: {const: a, type: [string, "null"], x-nullable: false}
`,
			want:    &parser.Schema{Const: "a", Type: "string", Extra: map[string]any{"x-nullable": false}},
			reports: []string{fromType},
		},
		{
			name: "a const of null",
			spec: `openapi: 3.1.0
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    S: {const: null, type: [string, "null"]}
`,
			want:    &parser.Schema{Type: "string", Extra: map[string]any{"x-nullable": true}},
			reports: []string{"'null' in 'type' written as 'x-nullable: true' | OAS 2.0 has no keyword for null"},
		},
		{
			name: "an enum, which OAS 2.0 has",
			spec: `openapi: 3.1.0
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    S: {enum: [a], type: [string, "null"]}
`,
			want:    &parser.Schema{Enum: []any{"a"}, Type: "string", Extra: map[string]any{"x-nullable": true}},
			reports: []string{"'null' in 'type' written as 'x-nullable: true' | OAS 2.0 has no keyword for null"},
		},
		{
			name: "an OAS 3.0 source, which has no const",
			spec: `openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    S: {const: a, type: string, nullable: true}
`,
			want:    &parser.Schema{Const: "a", Type: "string", Extra: map[string]any{"x-nullable": true}},
			reports: []string{"'nullable: true' written as 'x-nullable: true' | OAS 2.0 has no keyword for null"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := convertSpec(t, tt.spec, "2.0")
			doc, ok := result.Document.(*parser.OAS2Document)
			require.True(t, ok)
			assert.Equal(t, tt.want, doc.Definitions["S"])
			assert.ElementsMatch(t, tt.reports, reportsAt(result, "components.schemas.S"))
			for _, issue := range issuesAt(result, "components.schemas.S") {
				assert.Equal(t, SeverityInfo, issue.Severity)
			}
		})
	}
}

// TestExtensionNullableIsReportedByWhatTheSourceAdmits checks x-nullable, which
// an OAS 3.x source gives no meaning, going to OAS 2.0: it is reported as
// gaining a meaning where the source refuses null, not reported where the
// source admits it or an enum refuses it in OAS 2.0 too, and reported without
// saying which where the answer lies in a composition.
func TestExtensionNullableIsReportedByWhatTheSourceAdmits(t *testing.T) {
	const advice = " | OAS 3.x gives the extension no meaning. Remove it if that is not meant"
	const gained = "'x-nullable: true' left as written, which OAS 2.0 reads as admitting null though the source does not say so" + advice
	const unsettled = "'x-nullable: true' left as written, which OAS 2.0 reads as admitting null whatever the schema's other keywords refuse" + advice
	result := convertSpec(t, `openapi: 3.1.0
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    O: {type: object}
    AdmitsUntyped: {description: d, x-nullable: true}
    AdmitsNullOnly: {type: ["null"], x-nullable: true}
    AdmitsNullString: {type: "null", x-nullable: true}
    AdmitsEnum: {enum: [a, null], x-nullable: true}
    AdmitsConst: {const: null, x-nullable: true}
    AdmitsWritten: {type: [string, "null"], x-nullable: true}
    AdmitsAnyOf: {anyOf: [{$ref: '#/components/schemas/O'}, {type: "null"}], x-nullable: true}
    RefusesType: {type: string, x-nullable: true}
    RefusesTypeBesideAnyOf: {type: object, anyOf: [{$ref: '#/components/schemas/O'}, {type: "null"}], x-nullable: true}
    BothRefuseEnum: {enum: [a], x-nullable: true}
    BothRefuseEnumBesideNull: {enum: [a], type: [string, "null"], x-nullable: true}
    RefusesConst: {const: a, x-nullable: true}
    RefusesConstBesideNull: {const: a, type: [string, "null"], x-nullable: true}
    AskAllOf: {allOf: [{$ref: '#/components/schemas/O'}], x-nullable: true}
    AskAnyOf: {anyOf: [{minLength: 1}, {maxLength: 3}], x-nullable: true}
    AskOneOf: {type: [string, "null"], oneOf: [{minLength: 1}], x-nullable: true}
    AskNot: {not: {type: string}, x-nullable: true}
    AskIf: {if: {type: string}, then: {minLength: 1}, else: {type: integer}, x-nullable: true}
`, "2.0")
	doc, ok := result.Document.(*parser.OAS2Document)
	require.True(t, ok)
	checked := 0
	for name, schema := range doc.Definitions {
		var want []string
		switch {
		case strings.HasPrefix(name, "Refuses"):
			want = []string{gained}
		case strings.HasPrefix(name, "Ask"):
			want = []string{unsettled}
		case !strings.HasPrefix(name, "Admits") && !strings.HasPrefix(name, "BothRefuse"):
			continue
		}
		var got []string
		for _, report := range reportsAt(result, "components.schemas."+name) {
			if strings.Contains(report, "left as written, which OAS 2.0 reads as") {
				got = append(got, report)
			}
		}
		assert.Equal(t, want, got, name)
		assert.Equal(t, map[string]any{"x-nullable": true}, schema.Extra, name)
		checked++
	}
	assert.Equal(t, 18, checked)
}

// TestNullReportsSayWhatTheSourceAdmits checks each report on x-nullable,
// nullable and x-example against what the schema says at its own version. The
// whole list of reports at one path is compared, so a report that is not true
// there fails as an extra one.
func TestNullReportsSayWhatTheSourceAdmits(t *testing.T) {
	tests := []struct {
		name   string
		spec   string
		target string
		path   string
		want   []string
	}{
		{
			name: "an enum with no null member refuses null at OAS 2.0 too",
			spec: `openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    O: {type: object}
    S: {type: string, enum: [a], x-nullable: true}
`,
			target: "2.0",
			path:   "components.schemas.S",
		},
		{
			name: "an enum with a null member beside a type that refuses it",
			spec: `openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    O: {type: object}
    S: {type: string, enum: [a, null], x-nullable: true}
`,
			target: "2.0",
			path:   "components.schemas.S",
			want: []string{
				"warning|'x-nullable: true' left as written, which OAS 2.0 reads as admitting null though the source does not say so|OAS 3.x gives the extension no meaning. Remove it if that is not meant",
			},
		},
		{
			name: "a $dynamicRef may refuse null",
			spec: `openapi: 3.1.0
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    O: {type: object}
    S: {$dynamicRef: '#x', x-nullable: true}
`,
			target: "2.0",
			path:   "components.schemas.S",
			want: []string{
				"warning|'x-nullable: true' left as written, which OAS 2.0 reads as admitting null whatever the schema's other keywords refuse|OAS 3.x gives the extension no meaning. Remove it if that is not meant",
			},
		},
		{
			name: "null in type beside an if that may refuse it",
			spec: `openapi: 3.1.0
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    O: {type: object}
    S: {type: [string, "null"], if: {type: "null"}, then: false}
`,
			target: "2.0",
			path:   "components.schemas.S",
			want: []string{
				"warning|Schema admits null only where its other keywords do; left as written|'x-nullable' would admit null whatever the schema's $ref, $dynamicRef, allOf, anyOf, oneOf, not or if say, so it cannot stand in here",
				"warning|Schema uses 'if' which is OAS 3.1+ (JSON Schema 2020-12)|Conditional schema composition has no OAS 2.0 equivalent",
				"warning|Schema uses 'then' which is OAS 3.1+ (JSON Schema 2020-12)|Conditional schema composition has no OAS 2.0 equivalent",
			},
		},
		{
			name: "null in type beside a $dynamicRef",
			spec: `openapi: 3.1.0
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    O: {type: object}
    S: {type: [object, "null"], $dynamicRef: '#node'}
`,
			target: "2.0",
			path:   "components.schemas.S",
			want: []string{
				"warning|Schema admits null only where its other keywords do; left as written|'x-nullable' would admit null whatever the schema's $ref, $dynamicRef, allOf, anyOf, oneOf, not or if say, so it cannot stand in here",
			},
		},
		{
			name: "an anyOf of a schema and null beside an if",
			spec: `openapi: 3.1.0
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    O: {type: object}
    S: {anyOf: [{type: string}, {type: "null"}], if: {type: "null"}, then: false}
`,
			target: "2.0",
			path:   "components.schemas.S",
			want: []string{
				"warning|An 'anyOf' of a schema and null left as written, since the keywords beside it leave open whether null is admitted|OAS 2.0 defines no 'anyOf', and 'x-nullable' would admit null whatever the $dynamicRef, allOf, oneOf, not or if beside it say, so it cannot stand in here",
				"warning|Schema uses 'if' which is OAS 3.1+ (JSON Schema 2020-12)|Conditional schema composition has no OAS 2.0 equivalent",
				"warning|Schema uses 'then' which is OAS 3.1+ (JSON Schema 2020-12)|Conditional schema composition has no OAS 2.0 equivalent",
			},
		},
		{
			name: "an anyOf of a schema and null beside a $dynamicRef",
			spec: `openapi: 3.1.0
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    O: {type: object}
    S: {anyOf: [{$ref: '#/components/schemas/O'}, {type: "null"}], $dynamicRef: '#n'}
`,
			target: "2.0",
			path:   "components.schemas.S",
			want: []string{
				"warning|An 'anyOf' of a schema and null left as written, since the keywords beside it leave open whether null is admitted|OAS 2.0 defines no 'anyOf', and 'x-nullable' would admit null whatever the $dynamicRef, allOf, oneOf, not or if beside it say, so it cannot stand in here",
			},
		},
		{
			name: "an anyOf of a schema and null beside an allOf",
			spec: `openapi: 3.1.0
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    O: {type: object}
    S: {anyOf: [{$ref: '#/components/schemas/O'}, {type: "null"}], allOf: [{type: object}]}
`,
			target: "2.0",
			path:   "components.schemas.S",
			want: []string{
				"warning|An 'anyOf' of a schema and null left as written, since the keywords beside it leave open whether null is admitted|OAS 2.0 defines no 'anyOf', and 'x-nullable' would admit null whatever the $dynamicRef, allOf, oneOf, not or if beside it say, so it cannot stand in here",
			},
		},
		{
			name: "an anyOf of a schema and null beside a type that refuses null",
			spec: `openapi: 3.1.0
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    O: {type: object}
    S: {type: object, anyOf: [{$ref: '#/components/schemas/O'}, {type: "null"}]}
`,
			target: "2.0",
			path:   "components.schemas.S",
		},
		{
			name: "an anyOf of a schema and null beside an allOf and an enum that refuses null",
			spec: `openapi: 3.1.0
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    O: {type: object}
    S: {enum: [a], anyOf: [{$ref: '#/components/schemas/O'}, {type: "null"}], allOf: [{type: object}]}
`,
			target: "2.0",
			path:   "components.schemas.S",
		},
		{
			name: "an anyOf of a schema and null beside an allOf and a const that refuses null",
			spec: `openapi: 3.1.0
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    O: {type: object}
    S: {const: a, anyOf: [{$ref: '#/components/schemas/O'}, {type: "null"}], allOf: [{type: object}]}
`,
			target: "2.0",
			path:   "components.schemas.S",
		},
		{
			name: "null in type and in an anyOf of three",
			spec: `openapi: 3.1.0
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    O: {type: object}
    S: {type: [string, "null"], anyOf: [{minLength: 1}, {maxLength: 3}, {type: "null"}]}
`,
			target: "2.0",
			path:   "components.schemas.S",
			want: []string{
				"info|'null' in 'type' written as 'x-nullable: true'|OAS 2.0 has no keyword for null",
			},
		},
		{
			name: "a nullable an x-nullable of false contradicts, to a version without nullable",
			spec: `swagger: "2.0"
info: {title: t, version: "1"}
paths: {}
definitions:
  O: {type: object}
  S: {type: string, nullable: true, x-nullable: false}
`,
			target: "3.1.0",
			path:   "components.schemas.S",
			want: []string{
				"warning|'nullable: true' and 'x-nullable: false' disagree; both left as written|OAS 3.1.0 has no 'nullable' keyword, so 'nullable: true' says nothing in the output. Remove the one that is wrong",
			},
		},
		{
			name: "a nullable an x-nullable of false contradicts, to OAS 3.0",
			spec: `swagger: "2.0"
info: {title: t, version: "1"}
paths: {}
definitions:
  O: {type: object}
  S: {type: string, nullable: true, x-nullable: false}
`,
			target: "3.0.3",
			path:   "components.schemas.S",
			want: []string{
				"warning|'nullable: true' and 'x-nullable: false' disagree; both left as written|The output says what 'nullable' says. Remove the one that is wrong",
			},
		},
		{
			name: "a type and nullable beside a $ref",
			spec: `openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    O: {type: object}
    S: {$ref: '#/components/schemas/O', type: string, nullable: true}
`,
			target: "2.0",
			path:   "components.schemas.S",
			want: []string{
				"info|'nullable: true' beside a $ref dropped, where it had no effect|OAS 3.0.3 ignores a keyword beside a $ref, and OAS 2.0 has no 'nullable'",
			},
		},
		{
			name: "a composition beside a type",
			spec: `swagger: "2.0"
info: {title: t, version: "1"}
paths: {}
definitions:
  O: {type: object}
  S: {type: object, allOf: [{description: q}], x-nullable: true}
`,
			target: "3.1.0",
			path:   "components.schemas.S",
			want: []string{
				"info|'x-nullable: true' replaced by an 'anyOf' of the schema and null|OAS 3.1.0 has no 'x-nullable'. A $ref or composition has no type to widen, and may refuse null",
			},
		},
		{
			name: "a declaration in a version without nullable",
			spec: `openapi: 3.2.0
info: {title: t, version: "1"}
paths:
  /a:
    get:
      parameters:
        - {name: q, in: query, schema: {type: string, nullable: true}}
      responses: {"200": {description: ok}}
components:
  schemas:
    O: {type: object}
`,
			target: "2.0",
			path:   "paths./a.get.parameters[0].schema",
			want: []string{
				`info|'nullable: true' dropped, where it had no effect|OAS 3.2.0 has no 'nullable' keyword, and admits null with "null" in 'type'`,
			},
		},
		{
			name: "a declaration whose nullable has no type",
			spec: `openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /a:
    get:
      parameters:
        - {name: q, in: query, schema: {allOf: [{type: string}], nullable: true}}
      responses: {"200": {description: ok}}
components:
  schemas:
    O: {type: object}
`,
			target: "2.0",
			path:   "paths./a.get.parameters[0].schema",
			want: []string{
				"info|'nullable: true' without 'type' dropped, where it had no effect|OAS 3.0 applies 'nullable' only beside 'type' in the same Schema Object",
			},
		},
		{
			name: "a declaration whose enum refuses null",
			spec: `openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /a:
    get:
      parameters:
        - {name: q, in: query, schema: {type: string, nullable: true, enum: [a]}}
      responses: {"200": {description: ok}}
components:
  schemas:
    O: {type: object}
`,
			target: "2.0",
			path:   "paths./a.get.parameters[0].schema",
			want: []string{
				"info|'nullable: true' dropped, where 'enum' has no null member and refuses null|The enum refuses null in the source whatever 'nullable' says, so dropping 'nullable' loses nothing",
			},
		},
		{
			name: "an alternative the declaration does not take, whose enum refuses null",
			spec: `openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /a:
    get:
      parameters:
        - {name: q, in: query, schema: {oneOf: [{type: integer}, {type: string, nullable: true, enum: [a]}]}}
      responses: {"200": {description: ok}}
components:
  schemas:
    O: {type: object}
`,
			target: "2.0",
			path:   "paths./a.get.parameters[0].schema.oneOf[1]",
			want: []string{
				"info|'nullable: true' dropped, where 'enum' has no null member and refuses null|The enum refuses null in the source whatever 'nullable' says, so dropping 'nullable' loses nothing",
			},
		},
		{
			name: "a property the declaration does not hold, whose enum refuses null",
			spec: `openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /a:
    get:
      parameters:
        - {name: q, in: query, schema: {type: object, properties: {k: {type: string, nullable: true, enum: [a]}}}}
      responses: {"200": {description: ok}}
components:
  schemas:
    O: {type: object}
`,
			target: "2.0",
			path:   "paths./a.get.parameters[0].schema.properties.k",
			want: []string{
				"info|'nullable: true' dropped, where 'enum' has no null member and refuses null|The enum refuses null in the source whatever 'nullable' says, so dropping 'nullable' loses nothing",
			},
		},
		{
			name: "an allOf member whose enum gives way to the outer one",
			spec: `openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /a:
    get:
      parameters:
        - {name: q, in: query, schema: {type: string, enum: [b], allOf: [{type: string, nullable: true, enum: [a]}]}}
      responses: {"200": {description: ok}}
components:
  schemas:
    O: {type: object}
`,
			target: "2.0",
			path:   "paths./a.get.parameters[0].schema.allOf[0]",
			want: []string{
				"info|'nullable: true' dropped, where 'enum' has no null member and refuses null|The enum refuses null in the source whatever 'nullable' says, so dropping 'nullable' loses nothing",
			},
		},
		{
			name: "a property the declaration does not hold, which admits null",
			spec: `openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /a:
    get:
      parameters:
        - {name: q, in: query, schema: {type: object, properties: {k: {type: string, nullable: true}}}}
      responses: {"200": {description: ok}}
components:
  schemas:
    O: {type: object}
`,
			target: "2.0",
			path:   "paths./a.get.parameters[0].schema.properties.k",
			want: []string{
				"warning|Schema uses 'nullable' which is OAS 3.0+; dropped|OAS 2.0 declares the parameter or header without a schema, and x-nullable, x-write-only and x-deprecated do not describe the value there. Say it in the description if clients need it",
			},
		},
		{
			name: "a declaration whose enum admits null",
			spec: `openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /a:
    get:
      parameters:
        - {name: q, in: query, schema: {type: string, nullable: true, enum: [a, null]}}
      responses: {"200": {description: ok}}
components:
  schemas:
    O: {type: object}
`,
			target: "2.0",
			path:   "paths./a.get.parameters[0].schema",
			want: []string{
				"warning|Schema uses 'nullable' which is OAS 3.0+; dropped|OAS 2.0 declares the parameter or header without a schema, and x-nullable, x-write-only and x-deprecated do not describe the value there. Say it in the description if clients need it",
			},
		},
		{
			name: "a declaration that admits null where its allOf does",
			spec: `openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /a:
    get:
      parameters:
        - {name: q, in: query, schema: {type: string, nullable: true, allOf: [{minLength: 1}]}}
      responses: {"200": {description: ok}}
components:
  schemas:
    O: {type: object}
`,
			target: "2.0",
			path:   "paths./a.get.parameters[0].schema",
			want: []string{
				"warning|Schema uses 'nullable' which is OAS 3.0+; dropped|OAS 2.0 declares the parameter or header without a schema, and x-nullable, x-write-only and x-deprecated do not describe the value there. Say it in the description if clients need it",
			},
		},
		{
			name: "a declaration read through a $ref in a version without nullable",
			spec: `openapi: 3.1.0
info: {title: t, version: "1"}
paths:
  /a:
    get:
      parameters:
        - {name: q, in: query, schema: {$ref: '#/components/schemas/N'}}
      responses: {"200": {description: ok}}
components:
  schemas:
    O: {type: object}
    N: {type: string, nullable: true}
`,
			target: "2.0",
			path:   "paths./a.get.parameters[0].schema",
			want: []string{
				`info|'nullable: true' dropped, where it had no effect|OAS 3.1.0 has no 'nullable' keyword, and admits null with "null" in 'type'`,
			},
		},
		{
			name: "an x-example that the one named example says",
			spec: `openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /a:
    get:
      parameters:
        - {name: q, in: query, schema: {type: integer}, x-example: 5, examples: {a: {value: 5}}}
      responses: {"200": {description: ok}}
components:
  schemas:
    O: {type: object}
`,
			target: "2.0",
			path:   "paths./a.get.parameters[0]",
			want: []string{
				"warning|'examples' dropped, with 1 named example(s): an OAS 2.0 parameter has no field for them|'x-example' holds one value, and one is already there",
			},
		},
		{
			name: "an x-example that one of several named examples says",
			spec: `openapi: 3.2.0
info: {title: t, version: "1"}
paths:
  /a:
    get:
      parameters:
        - {name: q, in: query, schema: {type: integer}, x-example: 5, examples: {a: {value: 4}, b: {dataValue: 5}}}
      responses: {"200": {description: ok}}
components:
  schemas:
    O: {type: object}
`,
			target: "2.0",
			path:   "paths./a.get.parameters[0]",
			want: []string{
				"warning|'examples' dropped, with 2 named example(s): an OAS 2.0 parameter has no field for them|'x-example' holds one value, and one is already there",
			},
		},
		{
			name: "an x-example that no named example says",
			spec: `openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /a:
    get:
      parameters:
        - {name: q, in: query, schema: {type: integer}, x-example: 6, examples: {a: {value: 5}}}
      responses: {"200": {description: ok}}
components:
  schemas:
    O: {type: object}
`,
			target: "2.0",
			path:   "paths./a.get.parameters[0]",
			want: []string{
				"warning|'examples' dropped, with 1 named example(s): an OAS 2.0 parameter has no field for them|'x-example' holds one value, and one is already there",
				"warning|'x-example' left as written, which OAS 2.0 reads as the example though the source does not say so|OAS 3.x gives the extension no meaning. Remove it if that is not meant",
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got []string
			for _, issue := range issuesAt(convertSpec(t, tt.spec, tt.target), tt.path) {
				got = append(got, issue.Severity.String()+"|"+issue.Message+"|"+issue.Context)
			}
			assert.Equal(t, tt.want, got)
		})
	}
}

// TestUnsettledNullMemberKeepsItsAnyOf checks that an anyOf of a schema and null
// beside a keyword that may refuse null is not turned into x-nullable, which
// would admit null whatever that keyword says.
func TestUnsettledNullMemberKeepsItsAnyOf(t *testing.T) {
	tests := []struct {
		name string
		spec string
		want *parser.Schema
	}{
		{
			name: "$dynamicRef",
			spec: `openapi: 3.1.0
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    O: {type: object}
    S: {anyOf: [{$ref: '#/components/schemas/O'}, {type: "null"}], $dynamicRef: '#n'}
`,
			want: &parser.Schema{AnyOf: []*parser.Schema{{Ref: "#/definitions/O"}, {Type: "null"}}, DynamicRef: "#n"},
		},
		{
			name: "allOf",
			spec: `openapi: 3.1.0
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    O: {type: object}
    S: {anyOf: [{$ref: '#/components/schemas/O'}, {type: "null"}], allOf: [{type: object}]}
`,
			want: &parser.Schema{AnyOf: []*parser.Schema{{Ref: "#/definitions/O"}, {Type: "null"}}, AllOf: []*parser.Schema{{Type: "object"}}},
		},
		{
			name: "if",
			spec: `openapi: 3.1.0
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    O: {type: object}
    S: {anyOf: [{$ref: '#/components/schemas/O'}, {type: "null"}], if: {type: object}}
`,
			want: &parser.Schema{AnyOf: []*parser.Schema{{Ref: "#/definitions/O"}, {Type: "null"}}, If: &parser.Schema{Type: "object"}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			doc, ok := convertSpec(t, tt.spec, "2.0").Document.(*parser.OAS2Document)
			require.True(t, ok)
			assert.Equal(t, tt.want, doc.Definitions["S"])
		})
	}
}

// TestNullBesideAnExtensionOfFalse checks a schema with a keyword for null and
// an x-nullable of false going to OAS 2.0: it is left as written, and is said to
// admit null only where it does.
func TestNullBesideAnExtensionOfFalse(t *testing.T) {
	const (
		admits         = "Schema admits null, which cannot be written as 'x-nullable', which already holds false; left as written | OAS 2.0 has no keyword for null. Remove the one that is wrong"
		enumRefuses    = "Null, which 'enum' refuses, cannot be written as 'x-nullable', which already holds false; left as written | The enum refuses null whatever 'x-nullable' says. Remove 'x-nullable' to let the keywords for null be converted"
		anyOfUnsettled = "An 'anyOf' of a schema and null left as written, since the keywords beside it leave open whether null is admitted | OAS 2.0 defines no 'anyOf', and 'x-nullable' would admit null whatever the $dynamicRef, allOf, oneOf, not or if beside it say, so it cannot stand in here"
		typeUnsettled  = "Schema admits null only where its other keywords do; left as written | 'x-nullable' would admit null whatever the schema's $ref, $dynamicRef, allOf, anyOf, oneOf, not or if say, so it cannot stand in here"
		ifUsed         = "Schema uses 'if' which is OAS 3.1+ (JSON Schema 2020-12) | Conditional schema composition has no OAS 2.0 equivalent"
	)
	tests := []struct {
		name    string
		spec    string
		want    *parser.Schema
		reports []string
	}{
		{
			name: "an anyOf beside a type that refuses null",
			spec: `openapi: 3.1.0
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    O: {type: object}
    S: {type: string, anyOf: [{$ref: '#/components/schemas/O'}, {type: "null"}], x-nullable: false}
`,
			want: &parser.Schema{Type: "string", AnyOf: []*parser.Schema{{Ref: "#/definitions/O"}, {Type: "null"}}, Extra: map[string]any{"x-nullable": false}},
		},
		{
			name: "an anyOf that admits null",
			spec: `openapi: 3.1.0
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    O: {type: object}
    S: {anyOf: [{$ref: '#/components/schemas/O'}, {type: "null"}], x-nullable: false}
`,
			want:    &parser.Schema{AnyOf: []*parser.Schema{{Ref: "#/definitions/O"}, {Type: "null"}}, Extra: map[string]any{"x-nullable": false}},
			reports: []string{admits},
		},
		{
			name: "an anyOf beside an if",
			spec: `openapi: 3.1.0
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    O: {type: object}
    S: {anyOf: [{$ref: '#/components/schemas/O'}, {type: "null"}], if: {type: string}, x-nullable: false}
`,
			want:    &parser.Schema{AnyOf: []*parser.Schema{{Ref: "#/definitions/O"}, {Type: "null"}}, If: &parser.Schema{Type: "string"}, Extra: map[string]any{"x-nullable": false}},
			reports: []string{anyOfUnsettled, ifUsed},
		},
		{
			name: "an anyOf beside an enum that refuses null",
			spec: `openapi: 3.1.0
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    O: {type: object}
    S: {enum: [a], anyOf: [{$ref: '#/components/schemas/O'}, {type: "null"}], x-nullable: false}
`,
			want:    &parser.Schema{Enum: []any{"a"}, AnyOf: []*parser.Schema{{Ref: "#/definitions/O"}, {Type: "null"}}, Extra: map[string]any{"x-nullable": false}},
			reports: []string{enumRefuses},
		},
		{
			name: "null in type",
			spec: `openapi: 3.1.0
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    O: {type: object}
    S: {type: [string, "null"], x-nullable: false}
`,
			want:    &parser.Schema{Type: []any{"string", "null"}, Extra: map[string]any{"x-nullable": false}},
			reports: []string{admits},
		},
		{
			name: "null in type beside an enum that refuses null",
			spec: `openapi: 3.1.0
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    O: {type: object}
    S: {type: [string, "null"], enum: [a], x-nullable: false}
`,
			want:    &parser.Schema{Type: []any{"string", "null"}, Enum: []any{"a"}, Extra: map[string]any{"x-nullable": false}},
			reports: []string{enumRefuses},
		},
		{
			name: "null in type beside an if",
			spec: `openapi: 3.1.0
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    O: {type: object}
    S: {type: [string, "null"], if: {type: string}, x-nullable: false}
`,
			want:    &parser.Schema{Type: []any{"string", "null"}, If: &parser.Schema{Type: "string"}, Extra: map[string]any{"x-nullable": false}},
			reports: []string{typeUnsettled, ifUsed},
		},
		{
			name: "nullable",
			spec: `openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    O: {type: object}
    S: {type: string, nullable: true, x-nullable: false}
`,
			want:    &parser.Schema{Type: "string", Nullable: true, Extra: map[string]any{"x-nullable": false}},
			reports: []string{admits},
		},
		{
			name: "nullable beside an enum that refuses null",
			spec: `openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    O: {type: object}
    S: {type: string, nullable: true, enum: [a], x-nullable: false}
`,
			want:    &parser.Schema{Type: "string", Nullable: true, Enum: []any{"a"}, Extra: map[string]any{"x-nullable": false}},
			reports: []string{enumRefuses},
		},
		{
			name: "nullable beside an allOf",
			spec: `openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    O: {type: object}
    S: {type: string, nullable: true, allOf: [{minLength: 1}], x-nullable: false}
`,
			want:    &parser.Schema{Type: "string", Nullable: true, AllOf: []*parser.Schema{{MinLength: new(1)}}, Extra: map[string]any{"x-nullable": false}},
			reports: []string{typeUnsettled},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := convertSpec(t, tt.spec, "2.0")
			doc, ok := result.Document.(*parser.OAS2Document)
			require.True(t, ok)
			assert.Equal(t, tt.want, doc.Definitions["S"])
			assert.ElementsMatch(t, tt.reports, reportsAt(result, "components.schemas.S"))
		})
	}
}

// TestNullOnlyTypeKeepsItsAnyOf checks that an anyOf of a schema and null beside
// a type of null alone, which admits null and nothing else, is not turned into
// x-nullable, which would say nothing the type does not.
func TestNullOnlyTypeKeepsItsAnyOf(t *testing.T) {
	result := convertSpec(t, `openapi: 3.1.0
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    S: {type: ["null"], anyOf: [{type: string}, {type: "null"}]}
`, "2.0")
	doc, ok := result.Document.(*parser.OAS2Document)
	require.True(t, ok)
	assert.Equal(t, &parser.Schema{Type: []any{"null"}, AnyOf: []*parser.Schema{{Type: "string"}, {Type: "null"}}}, doc.Definitions["S"])
}

// TestDroppedExamplesAdviceFitsTheParameter checks what the report of a dropped
// examples map advises: an example where none is written, and nothing to add
// where x-example already holds a value, the example's or its own.
func TestDroppedExamplesAdviceFitsTheParameter(t *testing.T) {
	result := convertSpec(t, `openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /a:
    get:
      parameters:
        - {name: beside, in: query, schema: {type: string}, example: e1, examples: {only: {value: e3}}}
        - {name: held, in: query, schema: {type: string}, x-example: h, examples: {a: {value: b}, c: {value: d}}}
        - {name: none, in: query, schema: {type: string}, examples: {a: {value: b}, c: {value: d}}}
      responses: {"200": {description: ok}}
`, "2.0")
	doc, ok := result.Document.(*parser.OAS2Document)
	require.True(t, ok)
	assert.Equal(t, map[string]any{"x-example": "e1"}, doc.Paths["/a"].Get.Parameters[0].Extra)
	assert.Equal(t, []string{
		"'example' written as 'x-example' | OAS 2.0 has no 'example' here",
		"'examples' dropped, with 1 named example(s): an OAS 2.0 parameter has no field for them | 'x-example' holds one value, and one is already there",
	}, reportsAt(result, "paths./a.get.parameters[0]"))
	assert.Equal(t, []string{
		"'examples' dropped, with 2 named example(s): an OAS 2.0 parameter has no field for them | 'x-example' holds one value, and one is already there",
		"'x-example' left as written, which OAS 2.0 reads as the example though the source does not say so | OAS 3.x gives the extension no meaning. Remove it if that is not meant",
	}, reportsAt(result, "paths./a.get.parameters[1]"))
	assert.Equal(t, []string{
		"'examples' dropped, with 2 named example(s): an OAS 2.0 parameter has no field for them | Give it an 'example' to keep one value, which is written as 'x-example'",
	}, reportsAt(result, "paths./a.get.parameters[2]"))
}

// TestNullMemberWithAnIdleNullable checks an anyOf of a schema and null whose
// null member also holds a nullable the source version gives no effect: the
// nullable is dropped at the member, and the anyOf becomes x-nullable as if the
// member had never held it.
func TestNullMemberWithAnIdleNullable(t *testing.T) {
	const converted = "components.schemas.A|info|An 'anyOf' of a schema and null written as 'allOf' with 'x-nullable: true'|OAS 2.0 has no keyword for null"
	tests := []struct {
		name string
		spec string
		want []string
	}{
		{
			name: "OAS 3.0, where the member has no type",
			spec: `openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    O: {type: object}
    A: {anyOf: [{$ref: '#/components/schemas/O'}, {nullable: true, enum: [null]}]}
`,
			want: []string{
				converted,
				"components.schemas.A.anyOf[1]|info|'nullable: true' without 'type' dropped, where it had no effect|OAS 3.0 applies 'nullable' only beside 'type' in the same Schema Object",
			},
		},
		{
			name: "OAS 3.1, which has no nullable",
			spec: `openapi: 3.1.0
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    O: {type: object}
    A: {anyOf: [{$ref: '#/components/schemas/O'}, {type: "null", nullable: true}]}
`,
			want: []string{
				converted,
				"components.schemas.A.anyOf[1]|info|'nullable: true' dropped, where it had no effect|OAS 3.1.0 has no 'nullable' keyword, and admits null with \"null\" in 'type'",
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := convertSpec(t, tt.spec, "2.0")
			doc, ok := result.Document.(*parser.OAS2Document)
			require.True(t, ok)
			assert.Equal(t, &parser.Schema{
				AllOf: []*parser.Schema{{Ref: "#/definitions/O"}},
				Extra: map[string]any{"x-nullable": true},
			}, doc.Definitions["A"])
			var got []string
			for _, issue := range result.Issues {
				if strings.HasPrefix(issue.Path, "components.schemas.") {
					got = append(got, issue.Path+"|"+issue.Severity.String()+"|"+issue.Message+"|"+issue.Context)
				}
			}
			assert.Equal(t, tt.want, got)
		})
	}
}

// TestExtensionPassSkipsOnlySchemasItLeavesAlone compares the pass that writes
// OAS 3.x keywords as extensions, as the conversion to OAS 2.0 runs it after
// moving each $ref that has keywords beside it, with the same work done on every schema, over
// every pair of members an anyOf can hold from a small set, so a schema the pass
// does not collect is one the work would have left alone and not reported.
func TestExtensionPassSkipsOnlySchemasItLeavesAlone(t *testing.T) {
	members := map[string]func() *parser.Schema{
		"null type":                func() *parser.Schema { return &parser.Schema{Type: "null"} },
		"null type list":           func() *parser.Schema { return &parser.Schema{Type: []any{"null"}} },
		"null enum":                func() *parser.Schema { return &parser.Schema{Enum: []any{nil}} },
		"null type and nullable":   func() *parser.Schema { return &parser.Schema{Type: "null", Nullable: true} },
		"null enum and nullable":   func() *parser.Schema { return &parser.Schema{Enum: []any{nil}, Nullable: true} },
		"null const":               func() *parser.Schema { return &parser.Schema{Const: nil} },
		"null type and writeOnly":  func() *parser.Schema { return &parser.Schema{Type: "null", WriteOnly: true} },
		"null type and x-nullable": func() *parser.Schema { return &parser.Schema{Type: "null", Extra: map[string]any{"x-nullable": true}} },
		"string":                   func() *parser.Schema { return &parser.Schema{Type: "string"} },
		"string and nullable":      func() *parser.Schema { return &parser.Schema{Type: "string", Nullable: true} },
		"string or null":           func() *parser.Schema { return &parser.Schema{Type: []any{"string", "null"}} },
		"$ref":                     func() *parser.Schema { return &parser.Schema{Ref: "#/components/schemas/O"} },
		"$ref and nullable":        func() *parser.Schema { return &parser.Schema{Ref: "#/components/schemas/O", Nullable: true} },
		"$ref and a null type list": func() *parser.Schema {
			return &parser.Schema{Ref: "#/components/schemas/O", Type: []any{"object", "null"}}
		},
		"$ref and an anyOf of a string and null": func() *parser.Schema {
			return &parser.Schema{Ref: "#/components/schemas/O", AnyOf: []*parser.Schema{{Type: "string"}, {Type: "null"}}}
		},
		"anyOf of a string and null": func() *parser.Schema {
			return &parser.Schema{AnyOf: []*parser.Schema{{Type: "string"}, {Type: "null"}}}
		},
		"marked null type": func() *parser.Schema {
			return &parser.Schema{Type: "null", Extra: map[string]any{refMarkPrefix + "0": true}}
		},
		"marked null enum and nullable": func() *parser.Schema {
			return &parser.Schema{Enum: []any{nil}, Nullable: true, Extra: map[string]any{refMarkPrefix + "0": true}}
		},
	}
	parents := map[string]func() *parser.Schema{
		"alone":           func() *parser.Schema { return &parser.Schema{} },
		"beside a type":   func() *parser.Schema { return &parser.Schema{Type: "string"} },
		"beside a const":  func() *parser.Schema { return &parser.Schema{Const: "a"} },
		"beside a $ref":   func() *parser.Schema { return &parser.Schema{Ref: "#/components/schemas/O"} },
		"beside an allOf": func() *parser.Schema { return &parser.Schema{AllOf: []*parser.Schema{{Type: "string"}}} },
	}
	for _, source := range []parser.OASVersion{parser.OASVersion303, parser.OASVersion310} {
		for parentName, parent := range parents {
			for firstName, first := range members {
				for secondName, second := range members {
					build := func() (*parser.Schema, *ConversionResult) {
						s := parent()
						s.AnyOf = []*parser.Schema{first(), second()}
						return s, &ConversionResult{SourceVersion: source.String(), SourceOASVersion: source, TargetVersion: "2.0", TargetOASVersion: parser.OASVersion20}
					}
					c := New()
					got, gotResult := build()
					held := surveySchemas(got, gotResult, nil)
					c.wrapRefsBesideKeywords(got, held, gotResult, docpath.RouteOf("S"))
					c.extensionsFromOAS3Keywords(got, held, gotResult, docpath.RouteOf("S"))
					want, wantResult := build()
					c.wrapRefsBesideKeywords(want, schemaSurvey{refSibling: true}, wantResult, docpath.RouteOf("S"))
					c.writeAsExtensions(schemasHolding(want, docpath.RouteOf("S"), func(*parser.Schema) bool { return true }), schemaSurvey{}, wantResult)
					slices.SortFunc(gotResult.Issues, compareIssues)
					slices.SortFunc(wantResult.Issues, compareIssues)
					name := fmt.Sprintf("OAS %s, %s: %s, %s", source, parentName, firstName, secondName)
					assert.Equal(t, want, got, name)
					assert.Equal(t, wantResult.Issues, gotResult.Issues, name)
				}
			}
		}
	}
}
