package converter

import (
	"fmt"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/erraggy/oastools/httpvalidator"
	"github.com/erraggy/oastools/internal/docpath"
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
			name:   "a writeOnly schema does not take a readOnly",
			source: `{writeOnly: true, anyOf: [{type: string, readOnly: true}, {type: "null"}]}`,
			want:   `{writeOnly: true, anyOf: [{type: string, readOnly: true, nullable: true}]}`,
			issues: []string{"info||Null member of 'anyOf' replaced by 'nullable: true' on anyOf[0]"},
		},
		{
			name:   "a readOnly schema does not take a writeOnly",
			source: `{readOnly: true, oneOf: [{type: string, writeOnly: true}, {type: "null"}]}`,
			want:   `{readOnly: true, oneOf: [{type: string, writeOnly: true, nullable: true}]}`,
			issues: []string{"info||Null member of 'oneOf' replaced by 'nullable: true' on oneOf[0]"},
		},
		{
			name:   "a readOnly schema",
			source: `{readOnly: true, anyOf: [{type: string}, {type: "null"}]}`,
			want:   `{readOnly: true, type: string, nullable: true}`,
			issues: []string{"info||'anyOf' of a schema and null replaced by that schema with 'nullable: true'"},
		},
		{
			name:   "a writeOnly schema",
			source: `{writeOnly: true, anyOf: [{type: string}, {type: "null"}]}`,
			want:   `{writeOnly: true, type: string, nullable: true}`,
			issues: []string{"info||'anyOf' of a schema and null replaced by that schema with 'nullable: true'"},
		},
		{
			name:   "both write deprecated",
			source: `{deprecated: true, anyOf: [{type: string, deprecated: true}, {type: "null"}]}`,
			want:   `{deprecated: true, anyOf: [{type: string, deprecated: true, nullable: true}]}`,
			issues: []string{"info||Null member of 'anyOf' replaced by 'nullable: true' on anyOf[0]"},
		},
		{
			name:   "both write a default",
			source: `{default: a, anyOf: [{type: string, default: b}, {type: "null"}]}`,
			want:   `{default: a, anyOf: [{type: string, default: b, nullable: true}]}`,
			issues: []string{"info||Null member of 'anyOf' replaced by 'nullable: true' on anyOf[0]"},
		},
		{
			name:   "annotations written on one of the two",
			source: `{description: d, xml: {name: n}, anyOf: [{type: string, title: T, default: a, example: b, externalDocs: {url: 'https://example.com'}}, {type: "null"}]}`,
			want:   `{description: d, xml: {name: n}, type: string, nullable: true, title: T, default: a, example: b, externalDocs: {url: 'https://example.com'}}`,
			issues: []string{"info||'anyOf' of a schema and null replaced by that schema with 'nullable: true'"},
		},
		{
			name:   "an xml of the member says nothing of the property",
			source: `{anyOf: [{type: string, xml: {name: n}}, {type: "null"}]}`,
			want:   `{anyOf: [{type: string, xml: {name: n}, nullable: true}]}`,
			issues: []string{"info||Null member of 'anyOf' replaced by 'nullable: true' on anyOf[0]"},
		},
		{
			name:   "a discriminator of the member says nothing of the component",
			source: `{anyOf: [{type: object, required: [id], discriminator: {propertyName: id}}, {type: "null"}]}`,
			want:   `{anyOf: [{type: object, required: [id], discriminator: {propertyName: id}, nullable: true}]}`,
			issues: []string{"info||Null member of 'anyOf' replaced by 'nullable: true' on anyOf[0]"},
		},
		{
			name:   "an array with no items among the types",
			source: `{type: [string, array, "null"], maxItems: 2}`,
			want:   `{anyOf: [{type: string, nullable: true}, {type: array, items: {}, maxItems: 2}]}`,
			issues: []string{"info||'type' list of string, array replaced by an 'anyOf' of one schema for each, with 'nullable: true' on the first"},
		},
		{
			name:   "two types beside an anyOf and an allOf",
			source: `{type: [string, integer], anyOf: [{minLength: 2}, {maximum: 5}], allOf: [{maxLength: 3}]}`,
			want:   `{anyOf: [{minLength: 2}, {maximum: 5}], allOf: [{maxLength: 3}, {anyOf: [{type: string}, {type: integer}]}]}`,
			issues: []string{"info||'type' list of string, integer replaced by an 'anyOf' of one schema for each, in an 'allOf' beside the 'anyOf' already there"},
		},
		{
			name:   "null alone beside an enum refusing it and an allOf",
			source: `{type: "null", enum: [a], allOf: [{maxLength: 3}]}`,
			want:   `{enum: [a], allOf: [{maxLength: 3}, {enum: [null]}]}`,
			issues: []string{"info||'type' of null replaced by an 'allOf' member of 'enum: [null]', beside an 'enum' that refuses null"},
		},
		{
			name:   "a oneOf of which another member admits null goes on refusing it",
			source: `{oneOf: [{type: string}, {type: [integer, "null"]}, {type: "null"}]}`,
			want:   `{oneOf: [{type: string, nullable: true}, {type: integer, nullable: true}]}`,
			issues: []string{
				"info||Null member of 'oneOf' replaced by 'nullable: true' on oneOf[0]",
				"info|.oneOf[1]|'null' in 'type' replaced by 'nullable: true'",
			},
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
				"info|.oneOf[1]|'nullable: true' dropped, since the schema admits null without it",
			},
		},
		{
			name:   "nullable beside a type that admits null",
			source: `{type: [string, "null"], nullable: true}`,
			want:   `{type: string, nullable: true}`,
			issues: []string{
				"info||'null' in 'type' replaced by 'nullable: true'",
				"info||'nullable: true' dropped, since the schema admits null without it",
			},
		},
		{
			name:   "nullable beside a type that admits null and an enum that does not",
			source: `{type: [string, "null"], enum: [a], nullable: true}`,
			want:   `{type: string, nullable: true, enum: [a]}`,
			issues: []string{
				"info||'null' in 'type' replaced by 'nullable: true'",
				"warning||'nullable: true' dropped, where it had no effect",
			},
		},
		{
			name:   "an x-nullable says nothing of null here",
			source: `{type: string, nullable: true, x-nullable: true}`,
			want:   `{type: string, x-nullable: true}`,
			issues: []string{"warning||'nullable: true' dropped, where it had no effect"},
		},
		{
			name:   "nullable beside no type",
			source: `{description: d, nullable: true}`,
			want:   `{description: d}`,
			issues: []string{"info||'nullable: true' dropped, since the schema admits null without it"},
		},
		{
			name:   "nullable beside an allOf that refuses null",
			source: `{nullable: true, allOf: [{type: string}]}`,
			want:   `{allOf: [{type: string}]}`,
			issues: []string{"warning||'nullable: true' dropped, where it had no effect"},
		},
		{
			name:   "nullable beside a oneOf that refuses null",
			source: `{nullable: true, oneOf: [{type: string}, {type: integer}]}`,
			want:   `{oneOf: [{type: string}, {type: integer}]}`,
			issues: []string{"warning||'nullable: true' dropped, where it had no effect"},
		},
		{
			name:   "nullable beside an anyOf with a null member",
			source: `{nullable: true, anyOf: [{type: string}, {type: "null"}]}`,
			want:   `{type: string, nullable: true}`,
			issues: []string{
				"info||'anyOf' of a schema and null replaced by that schema with 'nullable: true'",
				"info||'nullable: true' dropped, since the schema admits null without it",
			},
		},
		{
			name:   "an array with no items or null",
			source: `{type: [array, "null"]}`,
			want:   `{type: array, items: {}, nullable: true}`,
			issues: []string{"info||'null' in 'type' replaced by 'nullable: true'"},
		},
		{
			name:   "an array with no items alone in a list",
			source: `{type: [array]}`,
			want:   `{type: array, items: {}}`,
			issues: []string{"info||'type' list naming array alone replaced by that name"},
		},
		{
			name:   "anyOf of an array with no items and null",
			source: `{anyOf: [{type: array, maxItems: 2}, {type: "null"}]}`,
			want:   `{type: array, items: {}, maxItems: 2, nullable: true}`,
			issues: []string{"info||'anyOf' of a schema and null replaced by that schema with 'nullable: true'"},
		},
		{
			name:   "oneOf of an array with no items, another schema and null",
			source: `{oneOf: [{type: array}, {type: string}, {type: "null"}]}`,
			want:   `{oneOf: [{type: array, items: {}, nullable: true}, {type: string}]}`,
			issues: []string{"info||Null member of 'oneOf' replaced by 'nullable: true' on oneOf[0]"},
		},
		{
			name:   "an array written as one name keeps its spelling",
			source: `{anyOf: [{type: string}, {type: array}, {type: "null"}]}`,
			want:   `{anyOf: [{type: string, nullable: true}, {type: array}]}`,
			issues: []string{"info||Null member of 'anyOf' replaced by 'nullable: true' on anyOf[0]"},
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

// The empty name is no type, so a member that has it is left as written and does
// not take the null member. The document is invalid before and after.
func TestNullMemberBesideAnEmptyTypeName(t *testing.T) {
	for _, version := range []string{"3.1.0", "3.2.0"} {
		t.Run(version, func(t *testing.T) {
			result := convertSpecText(t, typesSpec(version, `{anyOf: [{type: ""}, {type: "null"}]}`), "3.0.3")
			doc, ok := result.Document.(*parser.OAS3Document)
			require.True(t, ok)
			members := doc.Components.Schemas["S"].AnyOf
			require.Len(t, members, 2)
			assert.Empty(t, members[0].Type)
			assert.False(t, members[0].Nullable)
			assert.Nil(t, members[1].Type)
			assert.Equal(t, []any{nil}, members[1].Enum)
			assert.Equal(t, []string{"info|.anyOf[1]|'type' of null replaced by 'enum: [null]'"},
				issuesBelow(result, "components.schemas.S"))
		})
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

// A null that a const refuses in the source is not written as admitted, and the
// const is written as an enum.
func TestNullThatAConstRefusesForOAS30(t *testing.T) {
	const (
		draft04 = "$schema: 'http://json-schema.org/draft-04/schema#', "
		unknown = "$schema: 'https://example.com/d', "
		removed = "info||'null' in 'type' removed, with no 'nullable: true' written, since 'const' is not null and refuses null"
		written = "info||'null' in 'type' replaced by 'nullable: true'"
		member  = "info||Null member of '%s' removed, since 'const' is not null and refuses null"
		// The null member of the oneOf stays.
		oneOfNull = "info|.oneOf[1]|'type' of null replaced by 'enum: [null]'"
		others    = `
    Alias: {$ref: '#/components/schemas/Owner'}
    Maybe: {type: [string, "null"]}
    Held: {type: [string, "null"], const: a}
    OnlyNull: {type: "null", const: a}
    Untyped: {const: a}
    Several: {anyOf: [{type: string}, {type: integer}]}
    Unknown: {$schema: 'https://example.com/d', type: [string, "null"], const: a}
    Draft4: {$schema: 'http://json-schema.org/draft-04/schema#', type: [string, "null"], const: a}`
	)
	tests := []struct {
		name, body, want string
		issues           []string
	}{
		{"one type", `{type: [string, "null"], const: a}`, `{type: string, enum: [a]}`, []string{removed}},
		{"several types", `{type: [string, integer, "null"], const: a}`, `{enum: [a], anyOf: [{type: string}, {type: integer}]}`,
			[]string{"info||'type' list of string, integer replaced by an 'anyOf' of one schema for each, with no 'nullable: true' written, since 'const' is not null and refuses null"}},
		{"several types without null", `{type: [string, integer], const: a}`, `{enum: [a], anyOf: [{type: string}, {type: integer}]}`,
			[]string{"info||'type' list of string, integer replaced by an 'anyOf' of one schema for each"}},
		{"beside an anyOf", `{const: a, anyOf: [{type: string}, {type: "null"}]}`, `{enum: [a], anyOf: [{type: string}]}`,
			[]string{fmt.Sprintf(member, "anyOf")}},
		{"beside a oneOf of a $ref", `{const: a, oneOf: [{$ref: '#/components/schemas/Owner'}, {type: "null"}]}`, `{enum: [a], oneOf: [{$ref: '#/components/schemas/Owner'}]}`,
			[]string{fmt.Sprintf(member, "oneOf")}},
		{"a type of null alone, which stays", `{type: "null", const: a}`, `{enum: [null], allOf: [{enum: [a]}]}`,
			[]string{"info||'type' of null replaced by 'enum: [null]'", "info||'const' replaced by an 'allOf' member with an 'enum' of its value, beside an 'enum' that does not allow it"}},
		{"beside an anyOf of null alone", `{const: a, anyOf: [{type: "null"}]}`, `{enum: [a], anyOf: [{enum: [null]}]}`,
			[]string{"info|.anyOf[0]|'type' of null replaced by 'enum: [null]'"}},
		{"on a member of a oneOf, which null then matches once", `{oneOf: [{type: [string, "null"], const: a}, {type: "null"}]}`,
			`{oneOf: [{type: string, enum: [a]}, {enum: [null]}]}`,
			[]string{strings.Replace(removed, "||", "|.oneOf[0]|", 1), "info|.oneOf[1]|'type' of null replaced by 'enum: [null]'"}},
		{"beside a oneOf of a schema that takes any value", `{const: 1, oneOf: [{}, {type: "null"}]}`, `{enum: [1], oneOf: [{}, {enum: [null]}]}`,
			[]string{oneOfNull}},
		{"beside a oneOf of a schema admitting null", `{const: a, oneOf: [{type: [string, "null"]}, {type: "null"}]}`,
			`{enum: [a], oneOf: [{type: string, nullable: true}, {enum: [null]}]}`,
			[]string{strings.Replace(written, "||", "|.oneOf[0]|", 1), oneOfNull}},
		{"beside a oneOf of a component admitting null", `{const: a, oneOf: [{$ref: '#/components/schemas/Maybe'}, {type: "null"}]}`,
			`{enum: [a], oneOf: [{$ref: '#/components/schemas/Maybe'}, {enum: [null]}]}`, []string{oneOfNull}},
		{"beside a oneOf of a component naming one that refuses null", `{const: a, oneOf: [{$ref: '#/components/schemas/Alias'}, {type: "null"}]}`,
			`{enum: [a], oneOf: [{$ref: '#/components/schemas/Alias'}]}`, []string{fmt.Sprintf(member, "oneOf")}},
		{"beside a oneOf of a reference that names nothing", `{const: a, oneOf: [{$ref: 'other.yaml#/X'}, {type: "null"}]}`,
			`{enum: [a], oneOf: [{$ref: 'other.yaml#/X'}, {enum: [null]}]}`, []string{oneOfNull}},
		{"beside a oneOf of several types", `{const: a, oneOf: [{type: [string, integer]}, {type: "null"}]}`,
			`{enum: [a], oneOf: [{anyOf: [{type: string}, {type: integer}]}]}`,
			[]string{"info|.oneOf[0]|'type' list of string, integer replaced by an 'anyOf' of one schema for each", fmt.Sprintf(member, "oneOf")}},
		{"beside a oneOf of several types and null", `{const: a, oneOf: [{type: [string, integer, "null"]}, {type: "null"}]}`,
			`{enum: [a], oneOf: [{anyOf: [{type: string, nullable: true}, {type: integer}]}, {enum: [null]}]}`,
			[]string{"info|.oneOf[0]|'type' list of string, integer replaced by an 'anyOf' of one schema for each, with 'nullable: true' on the first", oneOfNull}},
		{"beside a oneOf of a const alone", `{const: a, oneOf: [{const: a}, {type: "null"}]}`,
			`{enum: [a], oneOf: [{enum: [a]}, {enum: [null]}]}`, []string{oneOfNull}},
		{"beside a oneOf whose null a const refuses too", `{const: a, oneOf: [{type: [string, "null"], const: a}, {type: "null"}]}`,
			`{enum: [a], oneOf: [{type: string, enum: [a]}]}`,
			[]string{strings.Replace(removed, "||", "|.oneOf[0]|", 1), fmt.Sprintf(member, "oneOf")}},
		{"beside a oneOf of a component whose null a const refuses too", `{const: a, oneOf: [{$ref: '#/components/schemas/Held'}, {type: "null"}]}`,
			`{enum: [a], oneOf: [{$ref: '#/components/schemas/Held'}]}`, []string{fmt.Sprintf(member, "oneOf")}},
		{"beside a oneOf of a component whose dialect has no const", `{const: a, oneOf: [{$ref: '#/components/schemas/Draft4'}, {type: "null"}]}`,
			`{enum: [a], oneOf: [{$ref: '#/components/schemas/Draft4'}, {enum: [null]}]}`, []string{oneOfNull}},
		{"beside a oneOf of a component whose dialect is not known", `{const: a, oneOf: [{$ref: '#/components/schemas/Unknown'}, {type: "null"}]}`,
			`{enum: [a], oneOf: [{$ref: '#/components/schemas/Unknown'}, {enum: [null]}]}`, []string{oneOfNull}},
		{"beside a oneOf of a component of null alone", `{const: a, oneOf: [{$ref: '#/components/schemas/OnlyNull'}, {type: "null"}]}`,
			`{enum: [a], oneOf: [{$ref: '#/components/schemas/OnlyNull'}, {enum: [null]}]}`, []string{oneOfNull}},
		{"beside a oneOf of a component with a const and no type", `{const: a, oneOf: [{$ref: '#/components/schemas/Untyped'}, {type: "null"}]}`,
			`{enum: [a], oneOf: [{$ref: '#/components/schemas/Untyped'}, {enum: [null]}]}`, []string{oneOfNull}},
		{"beside a oneOf of a component of several schemas", `{const: a, oneOf: [{$ref: '#/components/schemas/Several'}, {type: "null"}]}`,
			`{enum: [a], oneOf: [{$ref: '#/components/schemas/Several'}]}`, []string{fmt.Sprintf(member, "oneOf")}},
		{"beside a oneOf of three, of which one admits null", `{const: a, oneOf: [{type: "null"}, {type: string}, {$ref: '#/components/schemas/Maybe'}]}`,
			`{enum: [a], oneOf: [{type: string, nullable: true}, {$ref: '#/components/schemas/Maybe'}]}`,
			[]string{"info||Null member of 'oneOf' replaced by 'nullable: true' on oneOf[1]"}},
		{"beside an anyOf of a schema admitting null", `{const: a, anyOf: [{type: [string, "null"]}, {type: "null"}]}`,
			`{enum: [a], anyOf: [{type: string, nullable: true}]}`,
			[]string{strings.Replace(written, "||", "|.anyOf[0]|", 1), fmt.Sprintf(member, "anyOf")}},
		{"a dialect without const", `{` + draft04 + `type: [string, "null"], const: a}`, `{` + draft04 + `type: string, nullable: true}`, []string{written, "info||'const' dropped, where it had no effect"}},
		{"a dialect that is not known", `{` + unknown + `type: [string, "null"], const: a}`, `{` + unknown + `type: string, nullable: true, enum: [a]}`, []string{written}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			want, err := parser.ParseWithOptions(parser.WithBytes([]byte(typesSpec("3.0.3", tt.want))))
			require.NoError(t, err)
			result := convertSpecText(t, typesSpec("3.1.0", tt.body+others), "3.0.3")
			if !strings.Contains(tt.body, "other.yaml") {
				requireValidOutput(t, result)
			}
			wantDoc, _ := want.OAS3Document()
			gotDoc, _ := result.Document.(*parser.OAS3Document)
			assert.Equal(t, documentText(t, wantDoc.Components.Schemas["S"]), documentText(t, gotDoc.Components.Schemas["S"]))
			assert.ElementsMatch(t, tt.issues, issuesBelow(result, "components.schemas.S"))
		})
	}
}

// A component that names no dialect is read by the document's, where a const may
// refuse nothing, whatever the schema that refers to it names.
func TestOneOfOfAComponentInTheDialectOfTheDocumentForOAS30(t *testing.T) {
	spec := strings.Replace(typesSpec("3.1.0", `{$schema: 'https://json-schema.org/draft/2020-12/schema', const: a, oneOf: [{$ref: '#/components/schemas/Held'}, {type: "null"}]}
    Held: {type: [string, "null"], const: a}`), "openapi: 3.1.0", "openapi: 3.1.0\njsonSchemaDialect: 'http://json-schema.org/draft-04/schema#'", 1)
	result := convertSpecText(t, spec, "3.0.3")
	doc, _ := result.Document.(*parser.OAS3Document)
	assert.True(t, doc.Components.Schemas["Held"].Nullable)
	members := doc.Components.Schemas["S"].OneOf
	require.Len(t, members, 2)
	assert.Equal(t, []any{nil}, members[1].Enum)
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

// A list entry or a component written with no value is a nil schema, which is
// left where it is and is not known to refuse null.
func TestBlankMemberBesideNullForOAS30(t *testing.T) {
	text := func() *parser.Schema { return &parser.Schema{Type: "string"} }
	onlyNull := func() *parser.Schema { return &parser.Schema{Enum: []any{nil}} }
	tests := []struct {
		name, body string
		want       *parser.Schema
	}{
		{"in an anyOf", `{anyOf: [null, {type: string}, {type: "null"}]}`,
			&parser.Schema{AnyOf: []*parser.Schema{nil, {Type: "string", Nullable: true}}}},
		{"in an anyOf with no member to take the null", `{anyOf: [null, {$ref: '#/components/schemas/Blank'}, {type: "null"}]}`,
			&parser.Schema{AnyOf: []*parser.Schema{nil, {Ref: "#/components/schemas/Blank"}, onlyNull()}}},
		{"in a oneOf with no member to take the null", `{oneOf: [null, {$ref: '#/components/schemas/Blank'}, {type: "null"}]}`,
			&parser.Schema{OneOf: []*parser.Schema{nil, {Ref: "#/components/schemas/Blank"}, onlyNull()}}},
		{"in a oneOf beside a const", `{const: a, oneOf: [null, {type: string}, {type: "null"}]}`,
			&parser.Schema{Enum: []any{"a"}, OneOf: []*parser.Schema{nil, {Type: "string", Nullable: true}}}},
		{"in an anyOf of a oneOf beside a const", `{const: a, oneOf: [{anyOf: [null, {type: string}]}, {type: "null"}]}`,
			&parser.Schema{Enum: []any{"a"}, OneOf: []*parser.Schema{{AnyOf: []*parser.Schema{nil, text()}}, onlyNull()}}},
		{"in the anyOf of a component", `{const: a, oneOf: [{$ref: '#/components/schemas/Holder'}, {type: "null"}]}`,
			&parser.Schema{Enum: []any{"a"}, OneOf: []*parser.Schema{{Ref: "#/components/schemas/Holder"}, onlyNull()}}},
		{"a component", `{const: a, oneOf: [{$ref: '#/components/schemas/Blank'}, {type: "null"}]}`,
			&parser.Schema{Enum: []any{"a"}, OneOf: []*parser.Schema{{Ref: "#/components/schemas/Blank"}, onlyNull()}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := convertSpecText(t, typesSpec("3.1.0", tt.body+`
    Blank:
    Holder: {anyOf: [null, {type: string}]}`), "3.0.3")
			doc, _ := result.Document.(*parser.OAS3Document)
			assert.Equal(t, tt.want, doc.Components.Schemas["S"])
		})
	}
}

// A blank member beside one of null is no schema for x-nullable to stand in for,
// whether or not a $ref names the null one.
func TestBlankMemberBesideNullForOAS2(t *testing.T) {
	for _, body := range []string{
		`{anyOf: [null, {type: "null"}]}`,
		`{anyOf: [{type: "null"}, null]}`,
		`{oneOf: [null, {type: "null"}]}`,
		`{oneOf: [{type: "null"}, null]}`,
	} {
		keyword := body[1:6]
		for _, position := range []string{"", "0", "1"} {
			t.Run(body+", $ref to "+position, func(t *testing.T) {
				spec := typesSpec("3.1.0", body)
				if position != "" {
					spec += "    Use: {$ref: '#/components/schemas/S/" + keyword + "/" + position + "'}\n"
				}
				doc, _ := convertSpecText(t, spec, "2.0").Document.(*parser.OAS2Document)
				source, err := parser.ParseWithOptions(parser.WithBytes([]byte(spec)))
				require.NoError(t, err)
				written, _ := source.Document.(*parser.OAS3Document)
				assert.Equal(t, written.Components.Schemas["S"], doc.Definitions["S"])
			})
		}
	}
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
		name string
		typ  any
		want string
	}{
		{"empty list", []any{}, "[], a list that names no type"},
		{"a list holding a number", []any{"string", 5}, `["string",5], a list in which 5 is not the name of a type`},
		{"a null written without quotes", []any{"string", nil}, `["string",null], a list in which null is not the name of a type`},
		{"a list in the list", []any{[]any{"string"}}, `[["string"]], a list in which ["string"] is not the name of a type`},
		{"a number", 5, "5, not the name of a type"},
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
			assert.Equal(t, []string{"warning||'type' is " + tt.want + "; left as written"},
				issuesBelow(result, "components.schemas.S"))
		})
	}
}

// typePositions is a document with a list in `type` at each position of a schema
// that TestTypesWrittenForOAS30AtEveryPosition names.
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
          application/json: {schema: {type: [string, "null"]}, itemSchema: {type: [string, "null"]}}
          multipart/form-data:
            schema: {type: object}
            encoding:
              f:
                headers: {X-E: {schema: {type: [string, "null"]}}}
                encoding: {g: {headers: {X-N: {schema: {type: [string, "null"]}}}}}
          multipart/mixed:
            schema: {type: array}
            prefixEncoding: [{headers: {X-P: {schema: {type: [string, "null"]}}}}]
            itemEncoding: {headers: {X-I: {schema: {type: [string, "null"]}}}}
      responses:
        default:
          description: d
          headers:
            X-H: {schema: {type: [string, "null"]}}
            X-C: {content: {text/plain: {schema: {type: [string, "null"]}}}}
          content:
            application/json: {schema: {type: [string, "null"]}}
      callbacks:
        cb:
          '{$request.query.a}':
            post:
              requestBody: {content: {application/json: {schema: {type: [string, "null"]}}}}
              responses: {"200": {description: ok}}
    query:
      requestBody: {content: {application/json: {schema: {type: [string, "null"]}}}}
      responses: {"200": {description: ok}}
    additionalOperations:
      PURGE:
        parameters: [{name: z, in: query, schema: {type: [string, "null"]}}]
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
  mediaTypes:
    M: {schema: {type: [string, "null"]}, itemSchema: {type: [string, "null"]}}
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
    U:
      type: array
      items: {type: string}
      additionalItems: {type: [string, "null"]}
`

func TestTypesWrittenForOAS30AtEveryPosition(t *testing.T) {
	want := []string{
		"components.callbacks.C.http://h/.post.responses.200.content.application/json.schema",
		"components.headers.H.schema",
		"components.mediaTypes.M.itemSchema",
		"components.mediaTypes.M.schema",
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
		"components.schemas.U.additionalItems",
		"paths./p.additionalOperations.PURGE.parameters[0].schema",
		"paths./p.get.callbacks.cb.{$request.query.a}.post.requestBody.content.application/json.schema",
		"paths./p.get.parameters[0].schema",
		"paths./p.get.parameters[1].content.application/json.schema",
		"paths./p.get.requestBody.content.application/json.itemSchema",
		"paths./p.get.requestBody.content.application/json.schema",
		"paths./p.get.requestBody.content.multipart/form-data.encoding.f.encoding.g.headers.X-N.schema",
		"paths./p.get.requestBody.content.multipart/form-data.encoding.f.headers.X-E.schema",
		"paths./p.get.requestBody.content.multipart/mixed.itemEncoding.headers.X-I.schema",
		"paths./p.get.requestBody.content.multipart/mixed.prefixEncoding[0].headers.X-P.schema",
		"paths./p.get.responses.default.content.application/json.schema",
		"paths./p.get.responses.default.headers.X-C.content.text/plain.schema",
		"paths./p.get.responses.default.headers.X-H.schema",
		"paths./p.parameters[0].schema",
		"paths./p.query.requestBody.content.application/json.schema",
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
		forEachOAS3Schema(result.Document.(*parser.OAS3Document), func(schema *parser.Schema, path docpath.Route) {
			walkSchemas(schema, func(s *parser.Schema) {
				if s.Type != nil {
					require.IsType(t, "", s.Type, path.String())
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
  Meaningless: {type: [number, string], nullable: true}
  MeaningfulToo: {type: [number, string], nullable: true, x-nullable: true}
  Array: {type: [array]}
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
	assert.Equal(t, &parser.Schema{AnyOf: []*parser.Schema{{Type: "number"}, {Type: "string"}}}, schemas["Meaningless"])
	assert.Equal(t, []string{
		"warning||'nullable: true' dropped, where it had no effect",
		"info||'type' list of number, string replaced by an 'anyOf' of one schema for each",
	}, issuesBelow(result, "components.schemas.Meaningless"))
	assert.Equal(t, &parser.Schema{AnyOf: []*parser.Schema{{Type: "number", Nullable: true}, {Type: "string"}}}, schemas["MeaningfulToo"])
	assert.Equal(t, []string{
		"info||'type' list of number, string replaced by an 'anyOf' of one schema for each, with 'nullable: true' on the first",
		"info||'x-nullable: true' replaced by 'nullable: true'",
	}, issuesBelow(result, "components.schemas.MeaningfulToo"))
	assert.Equal(t, &parser.Schema{Type: "array", Items: &parser.Schema{}}, schemas["Array"])
	// The path is where the source wrote it, though x-nullable moves it.
	assert.Equal(t, []string{"info||'null' in 'type' replaced by 'nullable: true'"},
		issuesBelow(result, "components.schemas.Nested.allOf[0]"))
}

// A type of null alone goes to OAS 3.0 as an enum, with no nullable beside it, so
// no issue says that the output holds one.
func TestOAS2NullTypeBesideNullExtensionsForOAS30(t *testing.T) {
	const (
		enum     = "info||'type' of null replaced by 'enum: [null]'"
		dropped  = "info||'x-nullable: true' dropped: 'type' is null alone, so it already admits null"
		nullable = "info||'nullable: true' dropped, since the schema admits null without it"
	)
	tests := []struct {
		name, body, want string
		issues           []string
	}{
		{"x-nullable", `{type: "null", x-nullable: true}`, `{"enum":[null]}`, []string{enum, dropped}},
		{"a list of null", `{type: ["null"], x-nullable: true}`, `{"enum":[null]}`, []string{enum, dropped}},
		{"a list of null twice", `{type: ["null", "null"], x-nullable: true}`, `{"enum":[null]}`, []string{enum, dropped}},
		{"x-nullable false", `{type: "null", x-nullable: false}`, `{"enum":[null]}`, []string{enum}},
		{"nullable and x-nullable", `{type: "null", nullable: true, x-nullable: true}`, `{"enum":[null]}`, []string{enum, nullable, dropped}},
		{"nullable and x-nullable false", `{type: "null", nullable: true, x-nullable: false}`, `{"enum":[null]}`, []string{enum, nullable}},
		{"an enum refusing null", `{type: "null", enum: [a], x-nullable: true}`, `{"enum":["a"],"allOf":[{"enum":[null]}]}`, []string{
			"info||'type' of null replaced by an 'allOf' member of 'enum: [null]', beside an 'enum' that refuses null",
			dropped, "info||'enum' has no null member, so null is still not accepted",
		}},
		{"an allOf", `{type: "null", allOf: [{minLength: 1}], x-nullable: true}`, `{"enum":[null],"anyOf":[{"minLength":1},{"enum":[null]}]}`,
			[]string{enum, "info||'x-nullable: true' replaced by an 'anyOf' of the schema and null"}},
		{"a list that names no type", `{type: [], nullable: true, x-nullable: false}`, `{"type":[],"nullable":true,"x-nullable":false}`, []string{
			"warning||'type' is [], a list that names no type; left as written",
			"warning||'nullable: true' and 'x-nullable: false' disagree; both left as written",
		}},
		{"null among types", `{type: [string, "null"], x-nullable: true}`, `{"type":"string","nullable":true}`,
			[]string{"info||'null' in 'type' replaced by 'nullable: true'", "info||'x-nullable: true' replaced by 'nullable: true'"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := convertSpecText(t, "swagger: \"2.0\"\ninfo: {title: t, version: \"1\"}\npaths: {}\ndefinitions:\n  S: "+tt.body+"\n", "3.0.3")
			doc, _ := result.Document.(*parser.OAS3Document)
			assert.JSONEq(t, tt.want, documentText(t, doc.Components.Schemas["S"]))
			assert.ElementsMatch(t, tt.issues, issuesBelow(result, "components.schemas.S"))
		})
	}
}

// OAS 3.1 has a type of null, so there an x-nullable beside it is in the type.
func TestOAS2NullTypeBesideNullExtensionForOAS31(t *testing.T) {
	result := convertSpecText(t, `swagger: "2.0"
info: {title: t, version: "1"}
paths: {}
definitions:
  S: {type: "null", x-nullable: true}
`, "3.1.0")
	doc, _ := result.Document.(*parser.OAS3Document)
	assert.JSONEq(t, `{"type":"null"}`, documentText(t, doc.Components.Schemas["S"]))
	assert.Equal(t, []string{"info||'x-nullable: true' replaced by 'null' in 'type'"}, issuesBelow(result, "components.schemas.S"))
}

// An OAS 2.0 nullable says nothing, whether beside one name or a list, so the
// output does not gain a meaning from it.
func TestOAS2NullableDroppedForOAS30(t *testing.T) {
	const dropped = "warning||'nullable: true' dropped, where it had no effect"
	const admits = "info||'nullable: true' dropped, since the schema admits null without it"
	const disagree = "warning||'nullable: true' and 'x-nullable: false' disagree; both left as written"
	const replaced = "info||'x-nullable: true' replaced by 'nullable: true'"
	const listed = "info||'type' list naming string alone replaced by that name"
	tests := []struct {
		name, body, want string
		issues           []string
	}{
		{"one name", `{type: string, nullable: true}`, `{"type":"string"}`, []string{dropped}},
		{"a list", `{type: [string], nullable: true}`, `{"type":"string"}`, []string{dropped, listed}},
		{"no type", `{description: d, nullable: true}`, `{"description":"d"}`, []string{admits}},
		{"an x-nullable that is not a boolean", `{type: string, nullable: true, x-nullable: "yes"}`, `{"type":"string","x-nullable":"yes"}`,
			[]string{dropped, `warning||'x-nullable' is "yes", not true or false; left as an extension`}},
		{"an x-nullable saying the same, beside one name", `{type: string, nullable: true, x-nullable: true}`, `{"type":"string","nullable":true}`, []string{replaced}},
		{"an x-nullable saying the same, beside a list", `{type: [string], nullable: true, x-nullable: true}`, `{"type":"string","nullable":true}`, []string{replaced, listed}},
		{"an x-nullable saying the opposite, beside one name", `{type: string, nullable: true, x-nullable: false}`,
			`{"type":"string","nullable":true,"x-nullable":false}`, []string{disagree}},
		{"an x-nullable saying the opposite, beside a list", `{type: [string], nullable: true, x-nullable: false}`,
			`{"type":"string","nullable":true,"x-nullable":false}`, []string{disagree, listed}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := convertSpecText(t, "swagger: \"2.0\"\ninfo: {title: t, version: \"1\"}\npaths: {}\ndefinitions:\n  S: "+tt.body+"\n", "3.0.3")
			doc, _ := result.Document.(*parser.OAS3Document)
			assert.JSONEq(t, tt.want, documentText(t, doc.Components.Schemas["S"]))
			assert.ElementsMatch(t, tt.issues, issuesBelow(result, "components.schemas.S"))
		})
	}

	const positions = `swagger: "2.0"
info: {title: t, version: "1"}
paths:
  /p:
    post:
      parameters:
        - {name: b, in: body, schema: {type: string, nullable: true}}
      responses:
        "200": {description: ok, schema: {type: array, items: {type: string, nullable: true}}}
parameters:
  B: {name: b, in: body, schema: {type: string, nullable: true}}
responses:
  R: {description: d, schema: {type: string, nullable: true}}
definitions:
  S:
    type: object
    nullable: true
    properties: {p: {type: string, nullable: true}}
    additionalProperties: {type: string, nullable: true}
    allOf: [{type: object, nullable: true}]
  L: {type: array, items: {type: string, nullable: true}}
`
	result := convertSpecText(t, positions, "3.0.3")
	assert.NotContains(t, documentText(t, result.Document), "nullable")
	count := 0
	for _, issue := range result.Issues {
		if issue.Message == "'nullable: true' dropped, where it had no effect" {
			count++
		}
	}
	assert.Equal(t, strings.Count(positions, "nullable: true"), count)
}

// An unevaluatedItems refuses nothing beside the items that OAS 3.0 requires of
// an array, which is reported at the schema that holds it.
func TestUnevaluatedItemsBesideTheItemsWrittenForOAS30(t *testing.T) {
	const widened = "'unevaluatedItems' refuses no element of an array beside the 'items: {}' written for OAS 3.0, so an array it refused may be accepted"
	tests := []struct {
		name, body string
		at         []string
	}{
		{"a list of types", `{type: [string, array], unevaluatedItems: false}`, []string{""}},
		{"a schema of elements", `{type: [string, array], unevaluatedItems: {type: string}}`, []string{""}},
		{"a schema of elements with a description", `{type: [string, array], unevaluatedItems: {description: d, minLength: 1}}`, []string{""}},
		{"a schema with a keyword the converter does not know, which may refuse", `{type: [string, array], unevaluatedItems: {x-a: 1, format-maximum: b}}`, []string{""}},
		{"a list of one", `{type: [array], unevaluatedItems: false}`, []string{""}},
		{"a list of one and null", `{type: [array, "null"], unevaluatedItems: false}`, []string{""}},
		{"a tuple in a list of types", `{type: [string, array], prefixItems: [{type: string}], unevaluatedItems: false}`, []string{""}},
		{"a tuple", `{type: array, prefixItems: [{type: string}], unevaluatedItems: false}`, []string{""}},
		{"a tuple with a longer maxItems", `{type: array, prefixItems: [{type: string}], maxItems: 2, unevaluatedItems: false}`, []string{""}},
		{"nested", `{properties: {p: {type: [string, array], unevaluatedItems: false}}}`, []string{".properties.p"}},
		{"the array in an allOf", `{unevaluatedItems: false, allOf: [{type: [string, array]}]}`, []string{""}},
		{"the array in a oneOf", `{unevaluatedItems: false, oneOf: [{type: [string, array]}]}`, []string{""}},
		{"the array in an if", `{unevaluatedItems: false, if: {type: [string, array]}}`, []string{""}},
		{"the array in a then", `{unevaluatedItems: false, if: {minItems: 1}, then: {type: [string, array]}}`, []string{""}},
		{"the array in an else", `{unevaluatedItems: false, if: {type: string}, else: {type: [array, "null"]}}`, []string{""}},
		{"a tuple in an allOf", `{type: array, unevaluatedItems: false, items: null, allOf: [{prefixItems: [{type: string}]}]}`, []string{""}},
		{"two arrays, one report", `{unevaluatedItems: false, anyOf: [{type: [array, string]}, {type: [array, integer]}]}`, []string{""}},
		{"an anyOf of an array and null", `{unevaluatedItems: false, anyOf: [{type: array}, {type: "null"}]}`, []string{""}},
		{"on a member its schema becomes", `{anyOf: [{type: "null"}, {type: array, prefixItems: [{type: string}], unevaluatedItems: false}]}`, []string{".anyOf[1]"}},
		{"the nearest one", `{unevaluatedItems: false, allOf: [{type: [string, array], unevaluatedItems: {type: string}}]}`, []string{".allOf[0]"}},
		{"an array below a member with a list in items", `{unevaluatedItems: false, allOf: [{items: [{type: string}], allOf: [{type: [string, array]}]}]}`, []string{""}},
		{"a tuple in a member its schema becomes", `{unevaluatedItems: false, allOf: [{anyOf: [{type: array, prefixItems: [{type: string}]}, {type: "null"}]}]}`, []string{""}},

		{"true refuses nothing", `{type: [string, array], unevaluatedItems: true}`, nil},
		{"nor does an empty schema", `{type: [string, array], unevaluatedItems: {}}`, nil},
		{"nor a schema that only describes", `{type: [array], unevaluatedItems: {description: Any value}}`, nil},
		{"nor one of every keyword that refuses nothing", `{type: [string, array], unevaluatedItems: {title: t, description: d, $comment: c, default: 1, example: 1, examples: [1], deprecated: true, readOnly: true, writeOnly: true, externalDocs: {url: 'https://example.com'}, xml: {name: n}, x-a: 1}}`, nil},
		{"an array in a member with a describing schema of its own", `{unevaluatedItems: false, allOf: [{type: [string, array], unevaluatedItems: {description: d}}]}`, nil},
		{"items in the source", `{type: [string, array], items: {type: string}, unevaluatedItems: false}`, nil},
		{"items after a tuple", `{type: array, prefixItems: [{type: string}], items: {type: integer}, unevaluatedItems: false}`, nil},
		{"no element past the tuple", `{type: [string, array], prefixItems: [{type: string}, {type: integer}], maxItems: 2, unevaluatedItems: false}`, nil},
		{"no element past the tuple of a member", `{unevaluatedItems: false, allOf: [{prefixItems: [{type: string}, {type: integer}], maxItems: 2}]}`, nil},
		{"items after the tuple of a member", `{unevaluatedItems: false, allOf: [{prefixItems: [{type: string}], items: {type: integer}}]}`, nil},
		{"items beside it, and an array in an allOf", `{unevaluatedItems: false, items: {type: string}, allOf: [{type: [string, array]}]}`, nil},
		{"no element past its own tuple, and an array in an allOf", `{unevaluatedItems: false, prefixItems: [{type: string}, {type: integer}], maxItems: 2, allOf: [{type: [string, array]}]}`, nil},
		{"an array in a member with a true of its own", `{unevaluatedItems: false, allOf: [{type: [string, array], unevaluatedItems: true}]}`, nil},
		{"an array in a member with an empty schema of its own", `{unevaluatedItems: false, allOf: [{type: [string, array], unevaluatedItems: {}}]}`, nil},
		{"an array below a member with a true of its own", `{unevaluatedItems: false, anyOf: [{unevaluatedItems: true, allOf: [{type: [string, array]}]}]}`, nil},
		{"an array below a member with items", `{unevaluatedItems: false, allOf: [{items: {type: string}, allOf: [{type: [string, array]}]}]}`, nil},
		{"a tuple in a member with a true of its own", `{unevaluatedItems: false, allOf: [{prefixItems: [{type: string}], unevaluatedItems: true}]}`, nil},
		{"a member with a true of its own that its schema becomes", `{unevaluatedItems: false, allOf: [{anyOf: [{type: array, prefixItems: [{type: string}], unevaluatedItems: true}, {type: "null"}]}]}`, nil},
		{"an array elsewhere", `{unevaluatedItems: false, properties: {p: {type: [string, array]}}, not: {type: [string, array]}}`, nil},
		{"an array in a then with no if, which applies to nothing", `{unevaluatedItems: false, then: {type: [array]}}`, nil},
		{"an array in an else with no if, which applies to nothing", `{unevaluatedItems: false, else: {type: [string, array]}}`, nil},
		{"an array in a dependentSchemas, which applies to objects alone", `{unevaluatedItems: false, dependentSchemas: {a: {type: [string, array]}}}`, nil},
		{"an array that keeps its spelling", `{type: array, unevaluatedItems: false}`, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			outcomes := make(map[string]bool)
			for range 50 {
				result := convertSpecText(t, typesSpec("3.1.0", tt.body), "3.0.3")
				var at []string
				for _, issue := range result.Issues {
					if issue.Message == widened {
						assert.Equal(t, SeverityWarning, issue.Severity)
						assert.Equal(t, "OAS 3.0 requires 'items' for an array and has no 'unevaluatedItems', which constrains only the elements no 'items' describes. Write the constraint as 'items', or keep the document at OAS 3.1 or later", issue.Context)
						at = append(at, strings.TrimPrefix(issue.Path, "components.schemas.S"))
					}
				}
				require.Equal(t, tt.at, at)
				outcomes[issueText(result)] = true
			}
			assert.Len(t, outcomes, 1)
		})
	}

	assert.False(t, unevaluatedItemsApply(&parser.Schema{UnevaluatedItems: (*parser.Schema)(nil)}), "a nil schema, which Go code can write")
	assert.False(t, describesEveryItem(&parser.Schema{UnevaluatedItems: (*parser.Schema)(nil)}), "a nil schema, which Go code can write")
	assert.False(t, describesEveryItem(&parser.Schema{Items: (*parser.Schema)(nil)}), "a nil schema, which Go code can write")

	// OAS 3.0 has no unevaluatedItems, so in a 3.0 source it refused nothing.
	result := convertSpecText(t, typesSpec("3.0.0", `{type: [string, array], unevaluatedItems: false}`), "3.0.3")
	assert.NotContains(t, issueText(result), "unevaluatedItems")
}

// Each name of a list is looked up, not searched for, and the first of each kept
// in the order written.
func TestLongTypeListForOAS30(t *testing.T) {
	const distinct = 60_000
	names := make([]any, 0, 2*distinct)
	for i := range 2 * distinct {
		names = append(names, fmt.Sprintf("t%d", i%distinct))
	}
	c, result := New(), &ConversionResult{TargetVersion: "3.0.3", TargetOASVersion: parser.OASVersion303}
	s := &parser.Schema{Type: names}
	c.typeForOAS30(s, false, nil, result, docpath.RouteOf("S"))
	require.Len(t, s.AnyOf, distinct)
	for i, branch := range s.AnyOf {
		require.Equal(t, names[i], branch.Type)
	}
	require.Len(t, result.Issues, 1)
	assert.Contains(t, result.Issues[0].Message, "'type' list of t0, t1, t2, ")
	assert.Contains(t, result.Issues[0].Message, "... (cut from a list of 60000) replaced by an 'anyOf' of one schema for each")
}

// A value a document repeats by alias is cut in the message about each use.
func TestLongValuesCutInMessages(t *testing.T) {
	long := strings.Repeat("a", 50_000)
	tests := []struct{ name, spec, target, want string }{
		{"a type list of one", typesSpec("3.1.0", `{type: [`+long+`]}`), "3.0.3",
			"'type' list naming " + long[:200] + "... (cut from 50000 bytes) alone replaced by that name"},
		{"a type list holding a number", typesSpec("3.1.0", `{type: [`+long+`, 5]}`), "3.0.3",
			`'type' is ["` + long[:198] + "... (cut from a list of 2), a list in which 5 is not the name of a type; left as written"},
		{"an x-nullable", "swagger: \"2.0\"\ninfo: {title: t, version: \"1\"}\npaths: {}\ndefinitions:\n  S: {type: string, x-nullable: " + long + "}\n", "3.0.3",
			`'x-nullable' is "` + long[:199] + "... (cut from a string of 50000 bytes), not true or false; left as an extension"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(tt.spec)))
			require.NoError(t, err)
			result, err := ConvertWithOptions(WithParsed(*parsed), WithTargetVersion(tt.target))
			require.NoError(t, err)
			assert.Equal(t, []string{tt.want}, messagesAt(result, "components.schemas.S"))
		})
	}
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

	result = convertSpecText(t, typesSpec("3.0.0", `{type: [string, integer], nullable: true}`), "3.0.3")
	several, _ := result.Document.(*parser.OAS3Document)
	assert.Equal(t, &parser.Schema{AnyOf: []*parser.Schema{{Type: "string", Nullable: true}, {Type: "integer"}}}, several.Components.Schemas["S"])
	assert.Equal(t, []string{"info||'type' list of string, integer replaced by an 'anyOf' of one schema for each, with 'nullable: true' on the first"},
		issuesBelow(result, "components.schemas.S"))

	result = convertSpecText(t, typesSpec("3.0.0", `{type: "null", nullable: true}`), "3.0.3")
	doc, _ := result.Document.(*parser.OAS3Document)
	assert.Equal(t, &parser.Schema{Enum: []any{nil}}, doc.Components.Schemas["S"], "no nullable with no type to apply it")

	// A null member is spelled where it stands, and stays beside the others.
	for _, keyword := range []string{"anyOf", "oneOf"} {
		result = convertSpecText(t, typesSpec("3.0.0", `{type: [string], `+keyword+`: [{type: string}, {type: "null"}]}`), "3.0.3")
		beside, _ := result.Document.(*parser.OAS3Document)
		assert.JSONEq(t, `{"type":"string","`+keyword+`":[{"type":"string"},{"enum":[null]}]}`, documentText(t, beside.Components.Schemas["S"]))
		assert.ElementsMatch(t, []string{
			"info||'type' list naming string alone replaced by that name",
			"info|." + keyword + "[1]|'type' of null replaced by 'enum: [null]'",
		}, issuesBelow(result, "components.schemas.S"))
	}
}

// An issue about null, a type, or a readOnly beside a writeOnly names the place
// its schema has in the source, whatever moves the schema on the way to the
// output. The bound and tuple passes report under the component's own path.
func TestIssuesNameTheSourcePathForOAS30(t *testing.T) {
	const (
		pair   = `{type: object, properties: {p: {type: string, readOnly: true, writeOnly: true}}}`
		both   = "warning|%s.properties.p|'readOnly: true' and 'writeOnly: true' both left as written, which OAS 3.0.3 forbids together"
		moved  = "info||'anyOf' of a schema and null replaced by that schema with 'nullable: true'"
		listed = "info||'type' list of string, array replaced by an 'anyOf' of one schema for each"
	)
	tests := []struct {
		name, version, body string
		issues              []string
	}{
		{"a member its schema becomes", "3.1.0", `{anyOf: [{type: "null"}, ` + pair + `]}`,
			[]string{fmt.Sprintf(both, ".anyOf[1]"), moved}},
		{"the pair on that member", "3.1.0", `{anyOf: [{type: "null"}, {type: string, readOnly: true, writeOnly: true}]}`,
			[]string{strings.Replace(fmt.Sprintf(both, ".anyOf[1]"), ".properties.p", "", 1), moved}},
		{"a member after the null one", "3.1.0", `{anyOf: [{type: "null"}, ` + pair + `, {type: integer}]}`,
			[]string{fmt.Sprintf(both, ".anyOf[1]"), "info||Null member of 'anyOf' replaced by 'nullable: true' on anyOf[1]"}},
		{"the items of an array among types", "3.1.0", `{type: [string, array], items: ` + pair + `}`,
			[]string{fmt.Sprintf(both, ".items"), listed}},
		{"the items of an array among OAS 2.0 types", "2.0", `{type: [string, array], items: ` + pair + `}`,
			[]string{fmt.Sprintf(both, ".items"), listed}},
		{"an allOf that x-nullable moves", "2.0", `{x-nullable: true, allOf: [` + pair + `, {minLength: 1}]}`,
			[]string{fmt.Sprintf(both, ".allOf[0]"), "info||'x-nullable: true' replaced by an 'anyOf' of the schema and null"}},
		{"an x-write-only that x-nullable moves", "2.0", `{x-nullable: true, allOf: [{type: string, readOnly: true, x-write-only: true, writeOnly: true}, {minLength: 1}]}`,
			[]string{strings.Replace(fmt.Sprintf(both, ".allOf[0]"), ".properties.p", "", 1), "info||'x-nullable: true' replaced by an 'anyOf' of the schema and null"}},
		{"a readOnly beside an extension OAS 3.x gives no meaning", "3.1.0", `{type: string, readOnly: true, x-write-only: true}`, nil},
		{"a pair beside a $ref that stays", "3.0.0", `{$ref: '#/components/schemas/Owner', readOnly: true, writeOnly: true}`, nil},
		{"a boolean position of a tuple among types", "3.1.0", `{type: [string, array], prefixItems: [false, {type: string}]}`,
			[]string{
				"warning|.prefixItems[0]|Schema uses the boolean schema 'false' at a tuple position, which OAS 3.0 cannot express; position now accepts any value",
				"warning||Schema uses a 2 element tuple in 'prefixItems', which OAS 3.0 forbids; positional element schemas dropped",
				listed,
			}},
		{"a bound no float64 holds, on the member", "3.1.0", `{anyOf: [{type: "null"}, {type: integer, exclusiveMaximum: 9007199254740993}]}`,
			[]string{"warning||Bound 'exclusiveMaximum' is 9007199254740993, which the target's number model cannot hold exactly; recorded as 9007199254740992", moved}},
		{"a type list on the member", "3.1.0", `{anyOf: [{type: "null"}, {type: array, items: {type: [string, "null"]}}]}`,
			[]string{"info|.anyOf[1].items|'null' in 'type' replaced by 'nullable: true'", moved}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			spec := typesSpec(tt.version, tt.body)
			if tt.version == "2.0" {
				spec = "swagger: \"2.0\"\ninfo: {title: t, version: \"1\"}\npaths: {}\ndefinitions:\n  S: " + tt.body + "\n"
			}
			result := convertSpecText(t, spec, "3.0.3")
			assert.ElementsMatch(t, tt.issues, issuesBelow(result, "components.schemas.S"))
		})
	}
}

// A property dropped from beside a $ref is not in the output, so its type is
// not reported as rewritten.
func TestTypeOfADroppedKeywordNotReportedForOAS30(t *testing.T) {
	const source = `swagger: "2.0"
info: {title: t, version: "1"}
paths: {}
definitions:
  O: {type: object}
  S: {$ref: '#/definitions/O', x-nullable: true, properties: {q: {type: [string, "null"]}}}
`
	parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(source)))
	require.NoError(t, err)
	result, err := ConvertWithOptions(WithParsed(*parsed), WithTargetVersion("3.0.3"), WithApplyExtensionsBesideRef(true))
	require.NoError(t, err)
	assert.Empty(t, issuesBelow(result, "components.schemas.S.properties.q"))
	assert.NotEmpty(t, issuesBelow(result, "components.schemas.S.properties"))
}

// The context says what OAS 3.0 lacks of what the list holds.
func TestTypeContextNamesNullOnlyWhereItIsListed(t *testing.T) {
	for typ, want := range map[string]string{
		`[string, integer]`: "OAS 3.0.3 takes the name of one type in 'type'",
		`[string, "null"]`:  "OAS 3.0.3 takes the name of one type in 'type', and has no type of null",
		`"null"`:            "OAS 3.0.3 takes the name of one type in 'type', and has no type of null",
	} {
		result := convertSpecText(t, typesSpec("3.1.0", `{type: `+typ+`}`), "3.0.3")
		require.Equal(t, "components.schemas.S", result.Issues[0].Path)
		assert.Equal(t, want, result.Issues[0].Context, typ)
	}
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
		{"a boolean items of an array among several types", `{type: [string, array], items: true}`, "items", "anyOf/1/items", `true`},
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

// Each boolean schema a $ref names is found where it went, and no other $ref is
// taken along: not one to a boolean that stays, or to one of another schema.
func TestRefsToBooleansOfATypeListForOAS30(t *testing.T) {
	const spec = `
    Other: {type: array, items: true}
    Use:
      type: object
      properties:
        items: {$ref: '#/components/schemas/S/items'}
        encoded: {$ref: '#/components/schemas/S/%69tems'}
        stays: {$ref: '#/components/schemas/S/additionalProperties'}
        other: {$ref: '#/components/schemas/Other/items'}`
	result := convertSpecText(t, typesSpec("3.1.0", `{type: [object, array], items: true, additionalProperties: true}`+spec), "3.0.3")
	doc, _ := result.Document.(*parser.OAS3Document)
	refs := make(map[string]string)
	for name, s := range doc.Components.Schemas["Use"].Properties {
		refs[name] = s.Ref
	}
	assert.Equal(t, map[string]string{
		"items":   "#/components/schemas/S/anyOf/1/items",
		"encoded": "#/components/schemas/S/anyOf/1/items",
		"stays":   "#/components/schemas/S/additionalProperties",
		"other":   "#/components/schemas/Other/items",
	}, refs)
	assertNoMarks(t, result.Document)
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
		{"a type beside an x-nullable of false", "3.1.0", `{oneOf: [{type: string, x-nullable: false}, {type: "null"}]}`,
			`{"allOf":[{"type":"string","x-nullable":false}],"x-nullable":true}`, []string{written}},
		{"a type beside an x-nullable that is no boolean", "3.1.0", `{oneOf: [{type: string, x-nullable: "true"}, {type: "null"}]}`,
			`{"allOf":[{"type":"string","x-nullable":"true"}],"x-nullable":true}`, []string{written}},
		{"a component with an x-nullable of false", "3.1.0", `{oneOf: [{$ref: '#/components/schemas/NotNull'}, {type: "null"}]}`,
			`{"allOf":[{"$ref":"#/definitions/NotNull"}],"x-nullable":true}`, []string{written}},
		{"null in type beside an x-nullable of false", "3.1.0", `{oneOf: [{type: [string, "null"], x-nullable: false}, {type: "null"}]}`,
			`{"oneOf":[{"type":["string","null"],"x-nullable":false},{"type":"null"}]}`,
			[]string{unsure, "warning|.oneOf[0]|Schema admits null, which cannot be written as 'x-nullable', which already holds false; left as written"}},
		{"null in type beside an enum refusing it", "3.1.0", `{oneOf: [{type: [string, "null"], enum: [a]}, {type: "null"}]}`,
			`{"allOf":[{"type":"string","enum":["a"],"x-nullable":true}],"x-nullable":true}`,
			[]string{written, "info|.oneOf[0]|'null' in 'type' written as 'x-nullable: true'"}},
		{"a type OAS 2.0 reads as admitting null by an x-nullable", "3.1.0", `{oneOf: [{type: string, x-nullable: true}, {type: "null"}]}`,
			`{"oneOf":[{"type":"string","x-nullable":true},{"type":"null"}]}`,
			[]string{unsure, "warning|.oneOf[0]|'x-nullable: true' left as written, which OAS 2.0 reads as admitting null though the source does not say so"}},
		{"beside an x-nullable of true", "3.1.0", `{x-nullable: true, oneOf: [{type: string}, {type: "null"}]}`,
			`{"allOf":[{"type":"string"}],"x-nullable":true}`, []string{written}},
		{"beside an x-nullable of false", "3.1.0", `{x-nullable: false, oneOf: [{type: string}, {type: "null"}]}`,
			`{"x-nullable":false,"oneOf":[{"type":"string"},{"type":"null"}]}`,
			[]string{"warning||Schema admits null, which cannot be written as 'x-nullable', which already holds false; left as written"}},
		{"beside an x-nullable of false and an enum refusing null", "3.1.0", `{x-nullable: false, enum: [a], oneOf: [{type: string}, {type: "null"}]}`,
			`{"x-nullable":false,"enum":["a"],"oneOf":[{"type":"string"},{"type":"null"}]}`,
			[]string{"warning||Null, which 'enum' refuses, cannot be written as 'x-nullable', which already holds false; left as written"}},
		{"beside an x-nullable of false and a type refusing null", "3.1.0", `{x-nullable: false, type: string, oneOf: [{type: string}, {type: "null"}]}`,
			`{"x-nullable":false,"type":"string","oneOf":[{"type":"string"},{"type":"null"}]}`, nil},
		{"beside an x-nullable of false and a const refusing null", "3.1.0", `{x-nullable: false, const: a, oneOf: [{type: string}, {type: "null"}]}`,
			`{"x-nullable":false,"const":"a","allOf":[{"type":"string"}]}`,
			[]string{"info||A 'oneOf' of a schema and null written as 'allOf', with no 'x-nullable: true' written, since 'const' is not null and refuses null"}},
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
		{"beside null in type", "3.1.0", `{type: [string, "null"], oneOf: [{type: string}, {type: "null"}]}`,
			`{"type":"string","allOf":[{"type":"string"}],"x-nullable":true}`, []string{written}},
		{"beside a nullable", "3.0.3", `{type: string, nullable: true, oneOf: [{type: string}, {enum: [null]}]}`,
			`{"type":"string","allOf":[{"type":"string"}],"x-nullable":true}`, []string{written}},
		{"a schema admitting null, beside null in type", "3.1.0", `{type: [string, "null"], oneOf: [{$ref: '#/components/schemas/Maybe'}, {type: "null"}]}`,
			`{"type":["string","null"],"oneOf":[{"$ref":"#/definitions/Maybe"},{"type":"null"}]}`,
			[]string{unsure, "warning||Schema admits null only where its other keywords do; left as written"}},
		{"beside an anyOf", "3.1.0", `{anyOf: [{minLength: 1}], oneOf: [{type: string}, {type: "null"}]}`,
			`{"anyOf":[{"minLength":1}],"oneOf":[{"type":"string"},{"type":"null"}]}`, []string{kept}},
		{"beside an anyOf of a schema and null", "3.1.0", `{anyOf: [{minLength: 1}, {type: "null"}], oneOf: [{type: string}, {type: "null"}]}`,
			`{"anyOf":[{"minLength":1},{"type":"null"}],"oneOf":[{"type":"string"},{"type":"null"}]}`,
			[]string{strings.Replace(kept, "A 'oneOf'", "An 'anyOf'", 1)}},
		{"a const, whose dialect may lack it", "3.1.0", `{oneOf: [{const: a}, {type: "null"}]}`,
			`{"oneOf":[{"const":"a"},{"type":"null"}]}`, []string{unsure}},
		{"an allOf whose component admits null", "3.1.0", `{oneOf: [{allOf: [{$ref: '#/components/schemas/Maybe'}]}, {type: "null"}]}`,
			`{"oneOf":[{"allOf":[{"$ref":"#/definitions/Maybe"}]},{"type":"null"}]}`, []string{unsure}},
		{"beside a longer anyOf that admits null", "3.1.0", `{oneOf: [{type: string}, {type: "null"}], anyOf: [{minLength: 2}, {type: integer}, {type: "null"}]}`,
			`{"allOf":[{"type":"string"}],"anyOf":[{"minLength":2},{"type":"integer"},{"type":"null"}],"x-nullable":true}`, []string{written}},
		{"a schema refusing null, beside a type refusing it", "3.1.0", `{type: string, oneOf: [{type: string}, {type: "null"}]}`,
			`{"type":"string","oneOf":[{"type":"string"},{"type":"null"}]}`, nil},
		{"a component admitting null, beside a type refusing it", "3.1.0", `{type: object, oneOf: [{$ref: '#/components/schemas/Maybe'}, {type: "null"}]}`,
			`{"type":"object","oneOf":[{"$ref":"#/definitions/Maybe"},{"type":"null"}]}`, nil},
		{"a component admitting null, beside an enum refusing it", "3.1.0", `{enum: [a], oneOf: [{$ref: '#/components/schemas/Maybe'}, {type: "null"}]}`,
			`{"enum":["a"],"oneOf":[{"$ref":"#/definitions/Maybe"},{"type":"null"}]}`, nil},
		{"a component admitting null, beside a const refusing it", "3.1.0", `{const: a, oneOf: [{$ref: '#/components/schemas/Maybe'}, {type: "null"}]}`,
			`{"const":"a","oneOf":[{"$ref":"#/definitions/Maybe"},{"type":"null"}]}`, nil},
		{"a component admitting null, beside a type refusing it at 3.0", "3.0.3", `{type: object, oneOf: [{allOf: [{$ref: '#/components/schemas/Maybe'}]}, {enum: [null]}]}`,
			`{"type":"object","oneOf":[{"allOf":[{"$ref":"#/definitions/Maybe"}]},{"enum":[null]}]}`, nil},
		{"a component admitting null, beside an allOf", "3.1.0", `{allOf: [{minLength: 1}], oneOf: [{$ref: '#/components/schemas/Maybe'}, {type: "null"}]}`,
			`{"allOf":[{"minLength":1}],"oneOf":[{"$ref":"#/definitions/Maybe"},{"type":"null"}]}`, []string{kept}},
		{"a component admitting null, in a dialect that is not known", "3.1.0", `{$schema: 'https://example.com/d', oneOf: [{$ref: '#/components/schemas/Maybe'}, {type: "null"}]}`,
			`{"$schema":"https://example.com/d","oneOf":[{"$ref":"#/definitions/Maybe"},{"type":"null"}]}`,
			[]string{"warning||Keywords for null left as written: the converter does not know the dialect 'https://example.com/d', so it cannot tell whether null is admitted"}},
		{"beside an allOf", "3.1.0", `{allOf: [{minLength: 1}], oneOf: [{type: string}, {type: "null"}]}`,
			`{"allOf":[{"minLength":1}],"oneOf":[{"type":"string"},{"type":"null"}]}`, []string{kept}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			spec := typesSpec(tt.version, tt.body+`
    Alias: {$ref: '#/components/schemas/Owner'}
    Far: {$ref: 'other.yaml#/X', type: object}
    Loop: {$ref: '#/components/schemas/Loop'}
    NotNull: {type: string, x-nullable: false}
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

// A type that names null more than once and nothing else is a type of null alone,
// which stays going to OAS 2.0.
func TestNullNamedTwiceStaysForOAS2(t *testing.T) {
	for _, tt := range []struct{ body, want string }{
		{`{type: ["null", "null"]}`, `{"type":["null","null"]}`},
		{`{type: ["null", "null"], const: a}`, `{"type":["null","null"],"const":"a"}`},
		{`{type: ["null", "null"], const: a, oneOf: [{type: string}, {type: "null"}]}`,
			`{"type":["null","null"],"const":"a","oneOf":[{"type":"string"},{"type":"null"}]}`},
		{`{type: ["null", "null"], anyOf: [{type: string}, {type: "null"}]}`,
			`{"type":["null","null"],"anyOf":[{"type":"string"},{"type":"null"}]}`},
	} {
		t.Run(tt.body, func(t *testing.T) {
			result := convertSpecText(t, typesSpec("3.1.0", tt.body), "2.0")
			doc, _ := result.Document.(*parser.OAS2Document)
			assert.JSONEq(t, tt.want, documentText(t, doc.Definitions["S"]))

			// Named once, null is written and reported in the same way.
			once := convertSpecText(t, typesSpec("3.1.0", strings.Replace(tt.body, `["null", "null"]`, `["null"]`, 1)), "2.0")
			assert.ElementsMatch(t, issuesBelow(once, "components.schemas.S"), issuesBelow(result, "components.schemas.S"))
		})
	}
}

// Each component on a chain of references is followed once, however many oneOf
// lead into it, so a conversion does not cost the one times the other.
func TestOneOfWithNullFollowsEachRefOnce(t *testing.T) {
	const count = 300
	// Reading a $ref with an escape in it allocates, so following one is counted.
	ref := func(i int) *parser.Schema { return &parser.Schema{Ref: "#/components/schemas/C~1" + strconv.Itoa(i)} }
	// Going to OAS 3.0 the members are read only beside a const.
	allocs := func(target string, last *parser.Schema, start int) float64 {
		schemas := map[string]*parser.Schema{"C/" + strconv.Itoa(count): last}
		for i := range count {
			schemas["C/"+strconv.Itoa(i)] = ref(i + 1)
			schemas["O"+strconv.Itoa(i)] = &parser.Schema{OneOf: []*parser.Schema{ref(start), {Type: "null"}}}
			if target != "2.0" {
				schemas["O"+strconv.Itoa(i)].Const = "a"
			}
		}
		parsed := parser.ParseResult{Version: "3.1.0", OASVersion: parser.OASVersion310, Document: &parser.OAS3Document{
			OpenAPI: "3.1.0", OASVersion: parser.OASVersion310,
			Info: &parser.Info{Title: "t", Version: "1"}, Components: &parser.Components{Schemas: schemas},
		}}
		return testing.AllocsPerRun(5, func() {
			_, err := ConvertWithOptions(WithParsed(parsed), WithTargetVersion(target))
			require.NoError(t, err)
		})
	}
	typed := &parser.Schema{Type: "string"}
	for _, target := range []string{"2.0", "3.0.3"} {
		short := allocs(target, typed, count)
		for name, last := range map[string]*parser.Schema{"a chain": typed, "a cycle": ref(0)} {
			t.Run(target+", "+name, func(t *testing.T) {
				// Following every link for every oneOf takes count*count allocations.
				assert.Less(t, allocs(target, last, 0)-short, float64(10*count))
			})
		}
	}
}

// What a component says about null is worked out once, however many oneOf name
// it, so a conversion does not cost the one's length times the other.
func TestOneOfWithNullReadsEachComponentOnce(t *testing.T) {
	const length, count = 20_000, 200
	list := make([]any, length)
	// Four names each, since the few bytes a shorter list takes are not allocated.
	members := make([]*parser.Schema, length)
	for i := range length {
		list[i], members[i] = "string", &parser.Schema{Type: list[:4:4]}
	}
	allocated := func(target string, long *parser.Schema, count int) uint64 {
		schemas := map[string]*parser.Schema{"Long": long}
		for i := range count {
			schemas["O"+strconv.Itoa(i)] = &parser.Schema{Const: "a", OneOf: []*parser.Schema{{Ref: "#/components/schemas/Long"}, {Type: "null"}}}
		}
		parsed := parser.ParseResult{Version: "3.1.0", OASVersion: parser.OASVersion310, Document: &parser.OAS3Document{
			OpenAPI: "3.1.0", OASVersion: parser.OASVersion310,
			Info: &parser.Info{Title: "t", Version: "1"}, Components: &parser.Components{Schemas: schemas},
		}}
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		_, err := ConvertWithOptions(WithParsed(parsed), WithTargetVersion(target))
		runtime.ReadMemStats(&after)
		require.NoError(t, err)
		return after.TotalAlloc - before.TotalAlloc
	}
	tests := []struct {
		name, target string
		long         *parser.Schema
	}{
		{"a type list to 2.0", "2.0", &parser.Schema{Type: list}},
		{"a type list to 3.0", "3.0.3", &parser.Schema{Type: list}},
		{"an anyOf to 3.0", "3.0.3", &parser.Schema{AnyOf: members}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			one, all := allocated(tt.target, tt.long, 1), allocated(tt.target, tt.long, count)
			// Reading Long for every oneOf allocates at least 16 bytes for each of
			// its entries every time, 64 MB in all.
			assert.Less(t, all, one+16*length*count/4)
		})
	}
}

// A null member that a $ref points to stays, and is reported under oneOf as it
// is under anyOf.
func TestNamedNullMemberReportedForOAS2(t *testing.T) {
	for keyword, article := range map[string]string{"anyOf": "An", "oneOf": "A"} {
		t.Run(keyword, func(t *testing.T) {
			result, ref := convertMovedRef(t, typesSpec("3.1.0", `{`+keyword+`: [{type: string}, {type: "null"}]}
    Use: {type: object, properties: {p: {$ref: '#/components/schemas/S/`+keyword+`/1'}}}`), "2.0")
			assert.Equal(t, "#/definitions/S/"+keyword+"/1", ref)
			doc, _ := result.Document.(*parser.OAS2Document)
			assert.JSONEq(t, `{"`+keyword+`":[{"type":"string"},{"type":"null"}]}`, documentText(t, doc.Definitions["S"]))
			assert.Equal(t, []string{"warning||" + article + " '" + keyword + "' of a schema and null left as written, since a $ref points to its null member, which 'x-nullable: true' would leave nothing to point to"},
				issuesBelow(result, "components.schemas.S"))
			for _, issue := range result.Issues {
				if issue.Path == "components.schemas.S" {
					assert.Contains(t, issue.Context, "to let the '"+keyword+"' become 'x-nullable'")
				}
			}

			// Beside a type that refuses null the null member admits nothing.
			result, _ = convertMovedRef(t, typesSpec("3.1.0", `{type: string, `+keyword+`: [{minLength: 1}, {type: "null"}]}
    Use: {type: object, properties: {p: {$ref: '#/components/schemas/S/`+keyword+`/1'}}}`), "2.0")
			assert.Empty(t, issuesBelow(result, "components.schemas.S"))

			// Whether the dialect admits null is not known, and is all that is said.
			result, _ = convertMovedRef(t, typesSpec("3.1.0", `{$schema: 'https://example.com/d', `+keyword+`: [{type: string}, {type: "null"}]}
    Use: {type: object, properties: {p: {$ref: '#/components/schemas/S/`+keyword+`/1'}}}`), "2.0")
			assert.Equal(t, []string{"warning||Keywords for null left as written: the converter does not know the dialect 'https://example.com/d', so it cannot tell whether null is admitted"},
				issuesBelow(result, "components.schemas.S"))
		})
	}
}

// Each schema of a nested chain is recorded for one holder, so finding them takes
// a visit for each schema and not one for each pair of them.
func TestUnevaluatedItemsHolderLeavesNestedHoldersOut(t *testing.T) {
	for _, tt := range []struct {
		name string
		hold func(sub *parser.Schema) *parser.Schema
	}{
		{"allOf", func(sub *parser.Schema) *parser.Schema { return &parser.Schema{AllOf: []*parser.Schema{sub}} }},
		{"if", func(sub *parser.Schema) *parser.Schema { return &parser.Schema{If: sub} }},
	} {
		t.Run(tt.name, func(t *testing.T) {
			plain := &parser.Schema{Type: schemaTypeArray}
			inner := tt.hold(plain)
			inner.UnevaluatedItems = false
			between := tt.hold(inner)
			outer := tt.hold(between)
			outer.UnevaluatedItems = false

			holders, holder := make(unevaluatedHolders), &unevaluatedHolder{}
			holders.add(outer, holder)
			assert.Equal(t, unevaluatedHolders{outer: holder, between: holder}, holders)

			own := &unevaluatedHolder{}
			holders = make(unevaluatedHolders)
			holders.add(inner, own)
			assert.Equal(t, unevaluatedHolders{inner: own, plain: own}, holders)
		})
	}
}
