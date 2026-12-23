package converter

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/erraggy/oastools/httpvalidator"
	"github.com/erraggy/oastools/parser"
)

// typesSpec is an OAS document of version whose components hold what the cases
// refer to, and body, a schema in the YAML flow style, as S.
func typesSpec(version, body string) string {
	return `openapi: ` + version + `
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    Owner: {type: object, required: [id]}
    S: ` + body + `
`
}

// schemaS returns the schema S of a document, with each $ref to a component
// replaced by what it names, so that a value can be checked against it. A
// nullable is removed from OAS 3.1 on, which has none and whose version the check
// does not see.
func schemaS(t *testing.T, doc any) *parser.Schema {
	t.Helper()
	oas3, ok := doc.(*parser.OAS3Document)
	require.True(t, ok)
	s := oas3.Components.Schemas["S"].DeepCopy()
	walkSchemas(s, func(sub *parser.Schema) {
		if name, ok := strings.CutPrefix(sub.Ref, "#/components/schemas/"); ok {
			*sub = *oas3.Components.Schemas[name].DeepCopy()
		}
		sub.Nullable = sub.Nullable && oas3.OASVersion < parser.OASVersion310
	})
	return s
}

// typeSamples are values of every JSON type, some of which each keyword the
// cases use refuses.
var typeSamples = []any{
	nil, true, "a", "abcdef", 1.0, 7.0, 1.5,
	[]any{}, []any{"a"}, []any{1.0}, []any{"a", "b", "c"},
	map[string]any{}, map[string]any{"id": 1.0}, map[string]any{"id": "a"},
}

// accepted lists the samples s accepts.
func accepted(s *parser.Schema) []string {
	v := httpvalidator.NewSchemaValidator()
	var out []string
	for _, sample := range typeSamples {
		if len(v.Validate(sample, s, "")) == 0 {
			out = append(out, fmt.Sprintf("%T(%v)", sample, sample))
		}
	}
	return out
}

func issuesBelow(result *ConversionResult, prefix string) []string {
	var out []string
	for _, issue := range result.Issues {
		if rest, ok := strings.CutPrefix(issue.Path, prefix); ok {
			out = append(out, fmt.Sprintf("%s|%s|%s", issue.Severity, rest, issue.Message))
		}
	}
	return out
}

// Every spelling OAS 3.0 lacks is written as one it has, reported once, and
// accepts the same values in the output and after converting back.
func TestTypesWrittenForOAS30(t *testing.T) {
	tests := []struct {
		name   string
		source string
		want   string
		issues []string
	}{
		{
			name:   "a type or null",
			source: `{type: [string, "null"], minLength: 2}`,
			want:   `{type: string, nullable: true, minLength: 2}`,
			issues: []string{"info||'null' in 'type' replaced by 'nullable: true'"},
		},
		{
			name:   "null first",
			source: `{type: ["null", array], items: {type: string}}`,
			want:   `{type: array, nullable: true, items: {type: string}}`,
			issues: []string{"info||'null' in 'type' replaced by 'nullable: true'"},
		},
		{
			name:   "an enum that refuses null goes on refusing it",
			source: `{type: [string, "null"], enum: [a]}`,
			want:   `{type: string, nullable: true, enum: [a]}`,
			issues: []string{"info||'null' in 'type' replaced by 'nullable: true'"},
		},
		{
			name:   "a list of one",
			source: `{type: [string]}`,
			want:   `{type: string}`,
			issues: []string{"info||'type' list naming string alone replaced by that name"},
		},
		{
			name:   "two types, the keywords of both beside them",
			source: `{type: [string, object], minLength: 2, required: [id], description: d}`,
			want:   `{anyOf: [{type: string}, {type: object}], minLength: 2, required: [id], description: d}`,
			issues: []string{"info||'type' list of string, object replaced by an 'anyOf' of one schema for each"},
		},
		{
			name:   "two types and null",
			source: `{type: [string, integer, "null"], enum: [a, 7, null]}`,
			want:   `{anyOf: [{type: string, nullable: true}, {type: integer}], enum: [a, 7, null]}`,
			issues: []string{"info||'type' list of string, integer replaced by an 'anyOf' of one schema for each, with 'nullable: true' on the first"},
		},
		{
			name:   "an array among the types takes the keywords of an array",
			source: `{type: [string, array], items: {type: string}, minItems: 1, maxItems: 2, uniqueItems: true, minLength: 2}`,
			want:   `{anyOf: [{type: string}, {type: array, items: {type: string}, minItems: 1, maxItems: 2, uniqueItems: true}], minLength: 2}`,
			issues: []string{"info||'type' list of string, array replaced by an 'anyOf' of one schema for each"},
		},
		{
			name:   "two types beside an anyOf",
			source: `{type: [string, integer], anyOf: [{minLength: 2}, {maximum: 5}]}`,
			want:   `{anyOf: [{minLength: 2}, {maximum: 5}], allOf: [{anyOf: [{type: string}, {type: integer}]}]}`,
			issues: []string{"info||'type' list of string, integer replaced by an 'anyOf' of one schema for each, in an 'allOf' beside the 'anyOf' already there"},
		},
		{
			name:   "a type named twice",
			source: `{type: [string, string]}`,
			want:   `{type: string}`,
			issues: []string{"info||'type' list naming string alone replaced by that name"},
		},
		{
			name:   "null alone",
			source: `{type: "null", description: d}`,
			want:   `{enum: [null], description: d}`,
			issues: []string{"info||'type' of null replaced by 'enum: [null]'"},
		},
		{
			name:   "null alone in a list",
			source: `{type: ["null"]}`,
			want:   `{enum: [null]}`,
			issues: []string{"info||'type' of null replaced by 'enum: [null]'"},
		},
		{
			name:   "null alone narrows an enum",
			source: `{type: "null", enum: [a, null]}`,
			want:   `{enum: [null]}`,
			issues: []string{"info||'type' of null replaced by 'enum: [null]'"},
		},
		{
			name:   "null alone beside an enum refusing it accepts nothing",
			source: `{type: "null", enum: [a]}`,
			want:   `{enum: [a], allOf: [{enum: [null]}]}`,
			issues: []string{"info||'type' of null replaced by an 'allOf' member of 'enum: [null]', beside an 'enum' that refuses null"},
		},
		{
			name:   "anyOf of a schema and null",
			source: `{title: T, deprecated: true, x-a: 1, anyOf: [{type: "null"}, {type: string, minLength: 2, x-b: 2}]}`,
			want:   `{title: T, deprecated: true, x-a: 1, x-b: 2, type: string, minLength: 2, nullable: true}`,
			issues: []string{"info||'anyOf' of a schema and null replaced by that schema with 'nullable: true'"},
		},
		{
			name:   "oneOf of a schema and null",
			source: `{oneOf: [{type: integer}, {type: "null"}]}`,
			want:   `{type: integer, nullable: true}`,
			issues: []string{"info||'oneOf' of a schema and null replaced by that schema with 'nullable: true'"},
		},
		{
			name:   "anyOf of an enum and null",
			source: `{anyOf: [{type: string, enum: [a]}, {type: "null"}]}`,
			want:   `{type: string, enum: [a, null], nullable: true}`,
			issues: []string{"info||'anyOf' of a schema and null replaced by that schema with 'nullable: true'"},
		},
		{
			name:   "an anyOf member whose enum refuses the null in its type",
			source: `{anyOf: [{type: [string, "null"], enum: [a]}, {type: "null"}]}`,
			want:   `{type: string, enum: [a, null], nullable: true}`,
			issues: []string{
				"info||'anyOf' of a schema and null replaced by that schema with 'nullable: true'",
				"info|.anyOf[0]|'null' in 'type' replaced by 'nullable: true'",
			},
		},
		{
			name:   "a oneOf member whose enum refuses the null in its type",
			source: `{oneOf: [{type: [string, "null"], enum: [a]}, {type: "null"}]}`,
			want:   `{type: string, enum: [a, null], nullable: true}`,
			issues: []string{
				"info||'oneOf' of a schema and null replaced by that schema with 'nullable: true'",
				"info|.oneOf[0]|'null' in 'type' replaced by 'nullable: true'",
			},
		},
		{
			name:   "an anyOf with no null member keeps refusing null",
			source: `{type: [string, "null"], anyOf: [{type: string}, {type: integer}]}`,
			want:   `{type: string, nullable: true, anyOf: [{type: string}, {type: integer}]}`,
			issues: []string{"info||'null' in 'type' replaced by 'nullable: true'"},
		},
		{
			name:   "both write a title",
			source: `{title: T, anyOf: [{type: string, title: U}, {type: "null"}]}`,
			want:   `{title: T, anyOf: [{type: string, title: U, nullable: true}]}`,
			issues: []string{"info||Null member of 'anyOf' replaced by 'nullable: true' on anyOf[0]"},
		},
		{
			name:   "both write an extension",
			source: `{x-a: 1, anyOf: [{type: string, x-a: 2}, {type: "null"}]}`,
			want:   `{x-a: 1, anyOf: [{type: string, x-a: 2, nullable: true}]}`,
			issues: []string{"info||Null member of 'anyOf' replaced by 'nullable: true' on anyOf[0]"},
		},
		{
			name:   "additionalProperties reads the properties beside it",
			source: `{additionalProperties: false, anyOf: [{type: object, properties: {id: {type: string}}}, {type: "null"}]}`,
			want:   `{additionalProperties: false, anyOf: [{type: object, nullable: true, properties: {id: {type: string}}}]}`,
			issues: []string{"info||Null member of 'anyOf' replaced by 'nullable: true' on anyOf[0]"},
		},
		{
			name:   "a named member keeps its place",
			source: `{anyOf: [{type: string, $anchor: here}, {type: "null"}]}`,
			want:   `{anyOf: [{type: string, $anchor: here, nullable: true}]}`,
			issues: []string{"info||Null member of 'anyOf' replaced by 'nullable: true' on anyOf[0]"},
		},
		{
			name:   "anyOf of a $ref and null",
			source: `{anyOf: [{$ref: '#/components/schemas/Owner'}, {type: "null"}]}`,
			want:   `{anyOf: [{$ref: '#/components/schemas/Owner'}, {enum: [null]}]}`,
			issues: []string{"info|.anyOf[1]|'type' of null replaced by 'enum: [null]'"},
		},
		{
			name:   "oneOf of a $ref and null",
			source: `{oneOf: [{$ref: '#/components/schemas/Owner'}, {type: "null"}]}`,
			want:   `{oneOf: [{$ref: '#/components/schemas/Owner'}, {enum: [null]}]}`,
			issues: []string{"info|.oneOf[1]|'type' of null replaced by 'enum: [null]'"},
		},
		{
			name:   "the first member with a type takes null",
			source: `{oneOf: [{$ref: '#/components/schemas/Owner'}, {type: string}, {type: integer}, {type: "null"}]}`,
			want:   `{oneOf: [{$ref: '#/components/schemas/Owner'}, {type: string, nullable: true}, {type: integer}]}`,
			issues: []string{"info||Null member of 'oneOf' replaced by 'nullable: true' on oneOf[1]"},
		},
		{
			name:   "an anyOf whose member admits null already",
			source: `{anyOf: [{type: integer}, {type: [string, "null"]}, {type: "null"}]}`,
			want:   `{anyOf: [{type: integer}, {type: string, nullable: true}]}`,
			issues: []string{
				"info||Null member of 'anyOf' removed, since anyOf[1] admits null",
				"info|.anyOf[1]|'null' in 'type' replaced by 'nullable: true'",
			},
		},
		{
			name:   "a oneOf whose member admits null refuses it",
			source: `{oneOf: [{type: [string, "null"]}, {type: "null"}]}`,
			want:   `{oneOf: [{type: string, nullable: true}, {enum: [null]}]}`,
			issues: []string{
				"info|.oneOf[0]|'null' in 'type' replaced by 'nullable: true'",
				"info|.oneOf[1]|'type' of null replaced by 'enum: [null]'",
			},
		},
		{
			name:   "a oneOf of two nulls refuses null",
			source: `{oneOf: [{type: string}, {type: "null"}, {type: ["null"]}]}`,
			want:   `{oneOf: [{type: string}, {enum: [null]}, {enum: [null]}]}`,
			issues: []string{
				"info|.oneOf[1]|'type' of null replaced by 'enum: [null]'",
				"info|.oneOf[2]|'type' of null replaced by 'enum: [null]'",
			},
		},
		{
			name:   "an anyOf of two nulls",
			source: `{anyOf: [{type: string}, {type: "null"}, {type: ["null"]}]}`,
			want:   `{type: string, nullable: true}`,
			issues: []string{"info||'anyOf' of a schema and null replaced by that schema with 'nullable: true'"},
		},
		{
			name:   "an anyOf of null alone",
			source: `{anyOf: [{type: "null"}]}`,
			want:   `{anyOf: [{enum: [null]}]}`,
			issues: []string{"info|.anyOf[0]|'type' of null replaced by 'enum: [null]'"},
		},
		{
			name:   "a member that says more than null is kept",
			source: `{anyOf: [{type: string}, {type: "null", description: unset}]}`,
			want:   `{anyOf: [{type: string}, {enum: [null], description: unset}]}`,
			issues: []string{"info|.anyOf[1]|'type' of null replaced by 'enum: [null]'"},
		},
		{
			name:   "a member whose allOf may refuse null",
			source: `{anyOf: [{type: object, allOf: [{$ref: '#/components/schemas/Owner'}]}, {type: "null"}]}`,
			want:   `{anyOf: [{type: object, allOf: [{$ref: '#/components/schemas/Owner'}]}, {enum: [null]}]}`,
			issues: []string{"info|.anyOf[1]|'type' of null replaced by 'enum: [null]'"},
		},
		{
			name:   "one inside another",
			source: `{anyOf: [{oneOf: [{type: string}, {type: "null"}]}, {type: "null"}]}`,
			want:   `{type: string, nullable: true}`,
			issues: []string{
				"info||'anyOf' of a schema and null replaced by that schema with 'nullable: true'",
				"info|.anyOf[0]|'oneOf' of a schema and null replaced by that schema with 'nullable: true'",
			},
		},
		{
			name:   "a type list beside an anyOf with null",
			source: `{type: [string, integer, "null"], anyOf: [{type: string}, {type: "null"}]}`,
			want:   `{anyOf: [{type: string, nullable: true}], allOf: [{anyOf: [{type: string, nullable: true}, {type: integer}]}]}`,
			issues: []string{
				"info||'type' list of string, integer replaced by an 'anyOf' of one schema for each, with 'nullable: true' on the first, in an 'allOf' beside the 'anyOf' already there",
				"info||Null member of 'anyOf' replaced by 'nullable: true' on anyOf[0]",
			},
		},
		{
			name:   "a member that OAS 3.0 can spell already",
			source: `{anyOf: [{$ref: '#/components/schemas/Owner'}, {enum: [null]}]}`,
			want:   `{anyOf: [{$ref: '#/components/schemas/Owner'}, {enum: [null]}]}`,
		},
		{
			name:   "nullable says nothing in the source",
			source: `{type: string, nullable: true}`,
			want:   `{type: string}`,
			issues: []string{"warning||'nullable: true' dropped, where it had no effect"},
		},
		{
			name:   "nullable is dropped before a null is looked for",
			source: `{oneOf: [{type: integer, nullable: true}, {type: "null", nullable: true}]}`,
			want:   `{type: integer, nullable: true}`,
			issues: []string{
				"info||'oneOf' of a schema and null replaced by that schema with 'nullable: true'",
				"warning|.oneOf[0]|'nullable: true' dropped, where it had no effect",
				"warning|.oneOf[1]|'nullable: true' dropped, where it had no effect",
			},
		},
		{
			name:   "nullable beside several types",
			source: `{type: [string, integer], nullable: true}`,
			want:   `{anyOf: [{type: string}, {type: integer}]}`,
			issues: []string{
				"info||'type' list of string, integer replaced by an 'anyOf' of one schema for each",
				"warning||'nullable: true' dropped, where it had no effect",
			},
		},
		{
			name:   "a schema with a $ref beside its type",
			source: `{$ref: '#/components/schemas/Owner', type: [object, "null"]}`,
			want:   `{type: object, nullable: true, allOf: [{$ref: '#/components/schemas/Owner'}]}`,
			issues: []string{
				"info||$ref #/components/schemas/Owner moved into 'allOf' with the keywords beside it, which OAS SOURCE applies and OAS 3.0.3 ignores beside a $ref",
				"info||'null' in 'type' replaced by 'nullable: true'",
			},
		},
		{
			name:   "one name is left alone",
			source: `{type: string}`,
			want:   `{type: string}`,
		},
	}
	for _, version := range []string{"3.1.0", "3.2.0"} {
		for _, tt := range tests {
			t.Run(version+" "+tt.name, func(t *testing.T) {
				spec := typesSpec(version, tt.source)
				source, err := parser.ParseWithOptions(parser.WithBytes([]byte(spec)))
				require.NoError(t, err)
				want, err := parser.ParseWithOptions(parser.WithBytes([]byte(typesSpec("3.0.3", tt.want))))
				require.NoError(t, err)

				result := convertSpecText(t, spec, "3.0.3")
				requireValidOutput(t, result)
				wantDoc, _ := want.OAS3Document()
				gotDoc, _ := result.Document.(*parser.OAS3Document)
				assert.Equal(t, documentText(t, wantDoc.Components.Schemas["S"]), documentText(t, gotDoc.Components.Schemas["S"]))
				var issues []string
				for _, issue := range tt.issues {
					issues = append(issues, strings.ReplaceAll(issue, "SOURCE", version))
				}
				assert.ElementsMatch(t, issues, issuesBelow(result, "components.schemas.S"))

				values := accepted(schemaS(t, source.Document))
				assert.Equal(t, values, accepted(schemaS(t, result.Document)), "values accepted at 3.0.3")
				back, err := ConvertWithOptions(WithParsed(*result.ToParseResult()), WithTargetVersion(version))
				require.NoError(t, err)
				requireValidOutput(t, back)
				assert.Equal(t, values, accepted(schemaS(t, back.Document)), "values accepted after converting back")
			})
		}
	}
}

// A keyword that OAS 3.0 lacks and that refuses null in the source keeps the
// null member as a member of its own.
func TestNullMemberBesideASchemaOAS31Refuses(t *testing.T) {
	tests := []struct{ name, member string }{
		{"const", `{type: string, const: a}`},
		{"if", `{type: string, if: {maxLength: 1}, then: {pattern: a}}`},
		{"$dynamicRef", `{type: string, $dynamicRef: '#node'}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := convertSpecText(t, typesSpec("3.1.0", `{anyOf: [`+tt.member+`, {type: "null"}]}`), "3.0.3")
			doc, _ := result.Document.(*parser.OAS3Document)
			members := doc.Components.Schemas["S"].AnyOf
			require.Len(t, members, 2)
			assert.False(t, members[0].Nullable)
			assert.Equal(t, []any{nil}, members[1].Enum)
		})
	}
}

// A schema does not become its one member where something may name the member,
// or where a discriminator reads the anyOf.
func TestMemberThatIsNotMovedOntoItsSchema(t *testing.T) {
	tests := []struct{ name, source string }{
		{"$schema", `{anyOf: [{type: object, $schema: 'https://json-schema.org/draft/2020-12/schema'}, {type: "null"}]}`},
		{"$id", `{anyOf: [{type: object, $id: 'https://example.com/m'}, {type: "null"}]}`},
		{"$dynamicAnchor", `{anyOf: [{type: object, $dynamicAnchor: m}, {type: "null"}]}`},
		{"discriminator", `{discriminator: {propertyName: k}, anyOf: [{type: object}, {type: "null"}]}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := convertSpecText(t, typesSpec("3.1.0", tt.source), "3.0.3")
			doc, _ := result.Document.(*parser.OAS3Document)
			s := doc.Components.Schemas["S"]
			require.Len(t, s.AnyOf, 1)
			assert.True(t, s.AnyOf[0].Nullable)
			assert.Nil(t, s.Type)
		})
	}
}

// A list entry written with no value is a nil member, which is left where it is.
func TestBlankMemberBesideNullForOAS30(t *testing.T) {
	result := convertSpecText(t, typesSpec("3.1.0", `{anyOf: [null, {type: string}, {type: "null"}]}`), "3.0.3")
	doc, _ := result.Document.(*parser.OAS3Document)
	assert.Equal(t, []*parser.Schema{nil, {Type: "string", Nullable: true}}, doc.Components.Schemas["S"].AnyOf)
}

// The tuple rewrite, which comes after, finds the positions and the length beside
// each other.
func TestTupleGoesWithTheArrayAmongTypes(t *testing.T) {
	result := convertSpecText(t, typesSpec("3.1.0", `{type: [string, array], prefixItems: [{type: string}, {type: string}], items: false}`), "3.0.3")
	doc, _ := result.Document.(*parser.OAS3Document)
	two := 2
	assert.Equal(t, &parser.Schema{AnyOf: []*parser.Schema{
		{Type: "string"},
		{Type: "array", Items: &parser.Schema{Type: "string"}, MaxItems: &two},
	}}, doc.Components.Schemas["S"])
}

// A value of type that names no type is reported, not guessed at.
func TestUnreadableTypeReportedForOAS30(t *testing.T) {
	tests := []struct {
		name  string
		typ   any
		value string
	}{
		{"empty list", []any{}, "[]"},
		{"a list holding a number", []any{"string", 5}, `["string",5]`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			parsed := parser.ParseResult{
				Version: "3.1.0", OASVersion: parser.OASVersion310,
				Document: &parser.OAS3Document{
					OpenAPI: "3.1.0", OASVersion: parser.OASVersion310,
					Info:       &parser.Info{Title: "t", Version: "1"},
					Components: &parser.Components{Schemas: map[string]*parser.Schema{"S": {Type: tt.typ}}},
				},
			}
			result, err := ConvertWithOptions(WithParsed(parsed), WithTargetVersion("3.0.3"))
			require.NoError(t, err)
			doc, _ := result.Document.(*parser.OAS3Document)
			assert.Equal(t, tt.typ, doc.Components.Schemas["S"].Type)
			assert.Equal(t, []string{"warning||'type' is " + tt.value + ", which names no type; left as written"},
				issuesBelow(result, "components.schemas.S"))
		})
	}
}

// typePositions is a document with a list in `type` at each position a schema
// can be in, and the paths of those schemas.
const typePositions = `openapi: 3.2.0
info: {title: t, version: "1"}
paths:
  /p:
    parameters:
      - {name: a, in: query, schema: {type: [string, "null"]}}
    get:
      parameters:
        - {name: b, in: header, schema: {type: [string, "null"]}}
        - {name: c, in: query, content: {application/json: {schema: {type: [string, "null"]}}}}
      requestBody:
        content:
          application/json: {schema: {type: [string, "null"]}}
          multipart/form-data:
            schema: {type: object}
            encoding: {f: {headers: {X-E: {schema: {type: [string, "null"]}}}}}
      responses:
        default:
          description: d
          headers: {X-H: {schema: {type: [string, "null"]}}}
          content:
            application/json: {schema: {type: [string, "null"]}}
      callbacks:
        cb:
          '{$request.query.a}':
            post:
              requestBody: {content: {application/json: {schema: {type: [string, "null"]}}}}
              responses: {"200": {description: ok}}
webhooks:
  hook:
    post:
      requestBody: {content: {application/json: {schema: {type: [string, "null"]}}}}
      responses: {"200": {description: ok}}
components:
  parameters:
    P: {name: p, in: query, schema: {type: [string, "null"]}}
  headers:
    H: {schema: {type: [string, "null"]}}
  requestBodies:
    B: {content: {application/json: {schema: {type: [string, "null"]}}}}
  responses:
    R: {description: d, content: {application/json: {schema: {type: [string, "null"]}}}}
  pathItems:
    I: {get: {responses: {"200": {description: ok, content: {application/json: {schema: {type: [string, "null"]}}}}}}}
  callbacks:
    C: {'http://h/': {post: {responses: {"200": {description: ok, content: {application/json: {schema: {type: [string, "null"]}}}}}}}}
  schemas:
    S:
      type: [object, "null"]
      properties: {p: {type: [string, "null"]}}
      patternProperties: {q: {type: [string, "null"]}}
      additionalProperties: {type: [string, "null"]}
      unevaluatedProperties: {type: [string, "null"]}
      propertyNames: {type: [string, "null"]}
      dependentSchemas: {d: {type: [string, "null"]}}
      allOf: [{type: [string, "null"]}]
      anyOf: [{type: [string, "null"]}]
      oneOf: [{type: [string, "null"]}]
      not: {type: [string, "null"]}
      if: {type: [string, "null"]}
      then: {type: [string, "null"]}
      else: {type: [string, "null"]}
      contentSchema: {type: [string, "null"]}
      $defs: {e: {type: [string, "null"]}}
    A:
      type: array
      items: {type: [string, "null"]}
      contains: {type: [string, "null"]}
      unevaluatedItems: {type: [string, "null"]}
    T:
      type: array
      prefixItems: [{type: [string, "null"]}, {type: [string, "null"]}]
      items: false
`

func TestTypesWrittenForOAS30AtEveryPosition(t *testing.T) {
	want := []string{
		"components.callbacks.C.http://h/.post.responses.200.content.application/json.schema",
		"components.headers.H.schema",
		"components.parameters.P.schema",
		"components.pathItems.I.get.responses.200.content.application/json.schema",
		"components.requestBodies.B.content.application/json.schema",
		"components.responses.R.content.application/json.schema",
		"components.schemas.A.contains",
		"components.schemas.A.items",
		"components.schemas.A.unevaluatedItems",
		"components.schemas.S",
		"components.schemas.S.$defs.e",
		"components.schemas.S.additionalProperties",
		"components.schemas.S.allOf[0]",
		"components.schemas.S.anyOf[0]",
		"components.schemas.S.contentSchema",
		"components.schemas.S.dependentSchemas.d",
		"components.schemas.S.else",
		"components.schemas.S.if",
		"components.schemas.S.not",
		"components.schemas.S.oneOf[0]",
		"components.schemas.S.patternProperties.q",
		"components.schemas.S.properties.p",
		"components.schemas.S.propertyNames",
		"components.schemas.S.then",
		"components.schemas.S.unevaluatedProperties",
		"components.schemas.T.prefixItems[0]",
		"components.schemas.T.prefixItems[1]",
		"paths./p.get.callbacks.cb.{$request.query.a}.post.requestBody.content.application/json.schema",
		"paths./p.get.parameters[0].schema",
		"paths./p.get.parameters[1].content.application/json.schema",
		"paths./p.get.requestBody.content.application/json.schema",
		"paths./p.get.requestBody.content.multipart/form-data.encoding.f.headers.X-E.schema",
		"paths./p.get.responses.default.content.application/json.schema",
		"paths./p.get.responses.default.headers.X-H.schema",
		"paths./p.parameters[0].schema",
		"webhooks.hook.post.requestBody.content.application/json.schema",
	}
	require.Equal(t, strings.Count(typePositions, `, "null"]`), len(want), "a path for each list in the document")

	outcomes := make(map[string]bool)
	for range 50 {
		result := convertSpecText(t, typePositions, "3.0.3")
		var paths []string
		for _, issue := range result.Issues {
			if issue.Message == "'null' in 'type' replaced by 'nullable: true'" {
				paths = append(paths, issue.Path)
			}
		}
		slices.Sort(paths)
		require.Equal(t, want, paths)
		forEachOAS3Schema(result.Document.(*parser.OAS3Document), func(schema *parser.Schema, path string) {
			walkSchemas(schema, func(s *parser.Schema) {
				if s.Type != nil {
					require.IsType(t, "", s.Type, path)
				}
			})
		})
		outcomes[issueText(result)+documentText(t, result.Document)] = true
	}
	assert.Len(t, outcomes, 1)
}

// OAS 2.0 takes type from JSON Schema draft 4, which has null and lists.
func TestOAS2TypesWrittenForOAS30(t *testing.T) {
	const source = `swagger: "2.0"
info: {title: t, version: "1"}
paths: {}
definitions:
  Nullable: {type: [string, "null"]}
  Several: {type: [string, integer]}
  SeveralOrNull: {type: [string, integer], x-nullable: true}
  OnlyNull: {type: "null"}
  One: {type: [string], x-nullable: true}
  Tuple: {type: [string, array], items: [{type: string}, {type: string}], additionalItems: false}
  Nested: {allOf: [{type: [string, "null"]}, {minLength: 1}], x-nullable: true}
`
	result := convertSpecText(t, source, "3.0.3")
	requireValidOutput(t, result)
	doc, _ := result.Document.(*parser.OAS3Document)
	schemas := doc.Components.Schemas
	assert.Equal(t, &parser.Schema{Type: "string", Nullable: true}, schemas["Nullable"])
	assert.Equal(t, &parser.Schema{AnyOf: []*parser.Schema{{Type: "string"}, {Type: "integer"}}}, schemas["Several"])
	assert.Equal(t, &parser.Schema{AnyOf: []*parser.Schema{{Type: "string", Nullable: true}, {Type: "integer"}}}, schemas["SeveralOrNull"])
	assert.Equal(t, &parser.Schema{Enum: []any{nil}}, schemas["OnlyNull"])
	assert.Equal(t, &parser.Schema{Type: "string", Nullable: true}, schemas["One"])
	assert.Equal(t, []string{
		"info||'type' list naming string alone replaced by that name",
		"info||'x-nullable: true' replaced by 'nullable: true'",
	}, issuesBelow(result, "components.schemas.One"))
	two := 2
	assert.Equal(t, &parser.Schema{AnyOf: []*parser.Schema{
		{Type: "string"},
		{Type: "array", Items: &parser.Schema{Type: "string"}, MaxItems: &two},
	}}, schemas["Tuple"])
	// The path is where the source wrote it, though x-nullable moves it.
	assert.Equal(t, []string{"info||'null' in 'type' replaced by 'nullable: true'"},
		issuesBelow(result, "components.schemas.Nested.allOf[0]"))
}

// A nullable means something in an OAS 3.0 source, and a member of null alone
// is spelled as OAS 3.0 spells it already.
func TestOAS30SourceKeepsItsNullableForOAS30(t *testing.T) {
	const body = `{type: string, anyOf: [{type: string, nullable: true}, {type: integer}, {enum: [null]}]}`
	result := convertSpecText(t, typesSpec("3.0.0", body), "3.0.3")
	want, err := parser.ParseWithOptions(parser.WithBytes([]byte(typesSpec("3.0.3", body))))
	require.NoError(t, err)
	assert.Equal(t, documentText(t, want.Document), documentText(t, result.Document))
	assert.Empty(t, issuesBelow(result, "components.schemas.S"))

	// Nor where the type beside it has to be written another way.
	result = convertSpecText(t, typesSpec("3.0.0", strings.Replace(body, "type: string", "type: [string]", 1)), "3.0.3")
	assert.Equal(t, documentText(t, want.Document), documentText(t, result.Document))
}

// A $ref into a member keeps naming a schema that says what it said.
func TestRefIntoAMemberBesideNullForOAS30(t *testing.T) {
	const use = `
    Use: {type: object, properties: {p: {$ref: '#/components/schemas/S/REF'}}}`
	tests := []struct{ name, body, ref, want, target string }{
		{"the other member", `{anyOf: [{type: string}, {type: "null"}]}`, "anyOf/0", "anyOf/0", `{"type":"string"}`},
		{"the null member", `{anyOf: [{type: string}, {type: "null"}]}`, "anyOf/1", "anyOf/1", ""},
		{"below a member that moves", `{anyOf: [{type: "null"}, {type: array, items: {type: string}}]}`, "anyOf/1/items", "items", `{"type":"string"}`},
		{"a member that moves up", `{anyOf: [{type: "null"}, {type: string}, {type: integer}]}`, "anyOf/2", "anyOf/1", `{"type":"integer"}`},
		{"the elements of an array among several types", `{type: [string, array], items: {type: string}}`, "items", "anyOf/1/items", `{"type":"string"}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, ref := convertMovedRef(t, typesSpec("3.1.0", tt.body+strings.Replace(use, "REF", tt.ref, 1)), "3.0.3")
			assert.Equal(t, "#/components/schemas/S/"+tt.want, ref)
			assertNoMarks(t, result.Document)
			requireValidOutput(t, result)
			if tt.target != "" {
				doc, _ := result.Document.(*parser.OAS3Document)
				reader := newDocReader(doc)
				assert.JSONEq(t, tt.target, documentText(t, reader.at(pointerTokens(strings.TrimPrefix(ref, "#")))))
			}
		})
	}
}

// OAS 2.0 has no oneOf, and x-nullable says what one of a schema and null says
// where that schema refuses null.
func TestOneOfWithNullWrittenForOAS2(t *testing.T) {
	const unsure = "warning||A 'oneOf' of a schema and null left as written, since that schema may admit null, which the 'oneOf' would then refuse"
	const written = "info||A 'oneOf' of a schema and null written as 'allOf' with 'x-nullable: true'"
	const kept = "warning||A 'oneOf' of a schema and null left as written, since the keywords beside it leave open whether null is admitted"
	tests := []struct {
		name, version, body, want string
		issues                    []string
	}{
		{"a type", "3.1.0", `{oneOf: [{type: "null"}, {type: string}]}`, `{"allOf":[{"type":"string"}],"x-nullable":true}`, []string{written}},
		{"a component", "3.1.0", `{oneOf: [{$ref: '#/components/schemas/Owner'}, {type: "null"}]}`,
			`{"allOf":[{"$ref":"#/definitions/Owner"}],"x-nullable":true}`, []string{written}},
		{"a component naming another", "3.1.0", `{oneOf: [{$ref: '#/components/schemas/Alias'}, {type: "null"}]}`,
			`{"allOf":[{"$ref":"#/definitions/Alias"}],"x-nullable":true}`, []string{written}},
		{"a 3.0 source", "3.0.3", `{oneOf: [{type: string}, {enum: [null]}]}`, `{"allOf":[{"type":"string"}],"x-nullable":true}`, []string{written}},
		{"a component admitting null", "3.1.0", `{oneOf: [{$ref: '#/components/schemas/Maybe'}, {type: "null"}]}`,
			`{"oneOf":[{"$ref":"#/definitions/Maybe"},{"type":"null"}]}`, []string{unsure}},
		{"a schema admitting null", "3.1.0", `{oneOf: [{type: [string, "null"]}, {type: "null"}]}`,
			`{"oneOf":[{"type":"string","x-nullable":true},{"type":"null"}]}`,
			[]string{unsure, "info|.oneOf[0]|'null' in 'type' written as 'x-nullable: true'"}},
		{"a component that leads back to itself", "3.1.0", `{oneOf: [{$ref: '#/components/schemas/Loop'}, {type: "null"}]}`,
			`{"oneOf":[{"$ref":"#/definitions/Loop"},{"type":"null"}]}`, []string{unsure}},
		{"a reference that names nothing", "3.1.0", `{oneOf: [{$ref: 'other.yaml#/X'}, {type: "null"}]}`,
			`{"oneOf":[{"$ref":"other.yaml#/X"},{"type":"null"}]}`, []string{unsure}},
		{"a reference that names nothing, beside a type its dialect may ignore", "3.1.0", `{oneOf: [{$ref: '#/components/schemas/Far'}, {type: "null"}]}`,
			`{"oneOf":[{"$ref":"#/definitions/Far"},{"type":"null"}]}`, []string{unsure}},
		{"beside an anyOf", "3.1.0", `{anyOf: [{minLength: 1}], oneOf: [{type: string}, {type: "null"}]}`,
			`{"anyOf":[{"minLength":1}],"oneOf":[{"type":"string"},{"type":"null"}]}`, []string{kept}},
		{"beside an anyOf of a schema and null", "3.1.0", `{anyOf: [{minLength: 1}, {type: "null"}], oneOf: [{type: string}, {type: "null"}]}`,
			`{"anyOf":[{"minLength":1},{"type":"null"}],"oneOf":[{"type":"string"},{"type":"null"}]}`,
			[]string{strings.Replace(kept, "A 'oneOf'", "An 'anyOf'", 1)}},
		{"a const, whose dialect may lack it", "3.1.0", `{oneOf: [{const: a}, {type: "null"}]}`,
			`{"oneOf":[{"const":"a"},{"type":"null"}]}`, []string{unsure}},
		{"beside an allOf", "3.1.0", `{allOf: [{minLength: 1}], oneOf: [{type: string}, {type: "null"}]}`,
			`{"allOf":[{"minLength":1}],"oneOf":[{"type":"string"},{"type":"null"}]}`, []string{kept}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			spec := typesSpec(tt.version, tt.body+`
    Alias: {$ref: '#/components/schemas/Owner'}
    Far: {$ref: 'other.yaml#/X', type: object}
    Loop: {$ref: '#/components/schemas/Loop'}
    Maybe: {type: string}`)
			if tt.version == "3.1.0" {
				spec = strings.Replace(spec, "Maybe: {type: string}", `Maybe: {type: [string, "null"]}`, 1)
			}
			result := convertSpecText(t, spec, "2.0")
			doc, _ := result.Document.(*parser.OAS2Document)
			assert.JSONEq(t, tt.want, documentText(t, doc.Definitions["S"]))
			assert.ElementsMatch(t, tt.issues, issuesBelow(result, "components.schemas.S"))
		})
	}
}
