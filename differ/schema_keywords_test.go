package differ

import (
	"reflect"
	"strings"
	"testing"

	"github.com/erraggy/oastools/internal/docpath"
	"github.com/erraggy/oastools/parser"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// gradedSummaries is changeSummaries with each change's severity in front.
func gradedSummaries(result *DiffResult) []string {
	summaries := changeSummaries(result)
	for i, change := range result.Changes {
		summaries[i] = change.Severity.String() + " " + summaries[i]
	}
	return summaries
}

// The boolean schemas, const, patternProperties, $defs and the keywords that
// name a schema are each compared (#580). The schema is one a client sends.
func TestDiffSchemaKeywords(t *testing.T) {
	const head = `
openapi: 3.1.0
info: {title: T, version: "1"}
paths:
  /s:
    post:
      requestBody: {content: {application/json: {schema: {$ref: "#/components/schemas/S"}}}}
      responses: {"204": {description: ok}}
components:
  schemas:
    S: `
	const at = " document.components.schemas.S"

	tests := []struct {
		name           string
		source, target string
		want           []string
	}{
		{"property true to false", `{properties: {a: true}}`, `{properties: {a: false}}`,
			[]string{"error modified" + at + ".properties.a"}},
		{"property false to true", `{properties: {a: false}}`, `{properties: {a: true}}`,
			[]string{"info modified" + at + ".properties.a"}},
		{"empty schema to false", `{properties: {a: {}}}`, `{properties: {a: false}}`,
			[]string{"error modified" + at + ".properties.a"}},
		{"component false to a schema", `false`, `{type: string}`,
			[]string{"info modified" + at}},
		{"false unchanged", `{properties: {a: false}}`, `{properties: {a: false}}`, nil},
		{"true is the empty schema", `{properties: {a: true}}`, `{properties: {a: {}}}`, nil},
		{"the empty schema is true", `{properties: {a: {}}}`, `{properties: {a: true}}`, nil},
		{"true to a constrained schema", `{properties: {a: true}}`, `{properties: {a: {type: string}}}`,
			[]string{"error modified" + at + ".properties.a.type"}},
		{"additionalProperties true to empty", `{additionalProperties: true}`, `{additionalProperties: {}}`, nil},
		{"items empty to true", `{items: {}}`, `{items: true}`, nil},
		{"unevaluatedProperties true to empty", `{unevaluatedProperties: true}`, `{unevaluatedProperties: {}}`, nil},

		{"additionalProperties false to empty", `{additionalProperties: false}`, `{additionalProperties: {}}`,
			[]string{"warning modified" + at + ".additionalProperties"}},
		{"items true to an enum of nothing", `{items: true}`, `{items: {enum: []}}`,
			[]string{"error modified" + at + ".items"}},
		{"dependentSchemas added", `{type: object}`, `{type: object, dependentSchemas: {a: {type: object}}}`,
			[]string{"error added" + at + ".dependentSchemas.a"}},
		{"dependentSchemas removed", `{type: object, dependentSchemas: {a: {type: object}}}`, `{type: object}`,
			[]string{"warning removed" + at + ".dependentSchemas.a"}},

		{"const changed", `{const: a}`, `{const: b}`,
			[]string{"error modified" + at + ".const"}},
		{"const changes type", `{const: 1}`, `{const: "1"}`,
			[]string{"error modified" + at + ".const"}},
		{"const added", `{type: string}`, `{type: string, const: a}`,
			[]string{"error added" + at + ".const"}},
		{"const removed", `{type: string, const: a}`, `{type: string}`,
			[]string{"info removed" + at + ".const"}},
		{"const unchanged", `{const: {b: [1]}}`, `{const: {b: [1]}}`, nil},
		{"const written as an enum", `{const: a}`, `{enum: [a]}`, nil},
		{"enum written as a const", `{enum: [a]}`, `{const: a}`, nil},
		{"const widened to an enum", `{const: a}`, `{enum: [a, b]}`,
			[]string{"info added" + at + ".enum"}},
		{"enum narrowed to a const", `{enum: [a, b]}`, `{const: a}`,
			[]string{"error removed" + at + ".enum"}},

		// const and enum apply together, so a value has to satisfy both.
		{"enum beside a const stops allowing it", `{const: a, enum: [a]}`, `{const: a, enum: [b]}`,
			[]string{"error removed" + at + ".enum"}},
		{"enum beside a const narrows to nothing", `{const: a, enum: [a, b]}`, `{const: a, enum: [b]}`,
			[]string{"error removed" + at + ".enum"}},
		{"enum beside a const allows it again", `{const: a, enum: [b]}`, `{const: a, enum: [a]}`,
			[]string{"info added" + at + ".enum"}},
		{"enum added beside a const that it holds", `{const: a}`, `{const: a, enum: [a, b]}`, nil},
		{"const retyped into a wider enum", `{const: "1"}`, `{enum: [1, 2]}`,
			[]string{"error removed" + at + ".enum", "info added" + at + ".enum", "info added" + at + ".enum"}},
		{"a value listed twice is one value", `{const: a}`, `{enum: [a, b, b]}`,
			[]string{"info added" + at + ".enum"}},
		{"a value listed twice is removed once", `{enum: [a, b, b]}`, `{const: a}`,
			[]string{"error removed" + at + ".enum"}},
		// An enum of nothing allows nothing, with or without a const.
		{"a const added to an enum of nothing", `{enum: []}`, `{enum: [], const: a}`, nil},
		{"const replaced by an enum of nothing", `{const: a}`, `{enum: []}`,
			[]string{"error removed" + at + ".enum"}},
		{"const written as the same number", `{const: 1}`, `{const: 1.0}`, nil},

		{"patternProperties changed", `{patternProperties: {"^x": {type: string}}}`, `{patternProperties: {"^x": {type: integer}}}`,
			[]string{"error modified" + at + ".patternProperties.^x.type"}},
		{"patternProperties added", `{type: object}`, `{type: object, patternProperties: {"^x": {type: string}}}`,
			[]string{"error added" + at + ".patternProperties.^x"}},
		{"patternProperties removed", `{type: object, patternProperties: {"^x": {type: string}}}`, `{type: object}`,
			[]string{"warning removed" + at + ".patternProperties.^x"}},

		{"$defs changed", `{$defs: {C: {type: string}}}`, `{$defs: {C: {type: boolean}}}`,
			[]string{"error modified" + at + ".$defs.C.type"}},
		{"$defs added", `{type: object}`, `{type: object, $defs: {C: {type: string}}}`,
			[]string{"info added" + at + ".$defs.C"}},
		{"$defs removed", `{type: object, $defs: {C: {type: string}}}`, `{type: object}`,
			[]string{"warning removed" + at + ".$defs.C"}},

		{"$id changed", `{$id: "https://example.com/a"}`, `{$id: "https://example.com/b"}`,
			[]string{"error modified" + at + ".$id"}},
		{"$anchor added", `{type: object}`, `{type: object, $anchor: a}`,
			[]string{"warning modified" + at + ".$anchor"}},
		{"$dynamicAnchor removed", `{$dynamicAnchor: a}`, `{type: object}`,
			[]string{"error modified" + at + ".$dynamicAnchor", "error modified" + at + ".type"}},
		{"$dynamicRef changed", `{$dynamicRef: "#a"}`, `{$dynamicRef: "#b"}`,
			[]string{"error modified" + at + ".$dynamicRef"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			source, target := head+tt.source+"\n", head+tt.target+"\n"
			assert.ElementsMatch(t, tt.want, gradedSummaries(diffCaseSpecs(t, source, target)))
			assert.Empty(t, diffCaseSpecs(t, source, source).Changes)
			assert.Empty(t, diffCaseSpecs(t, target, target).Changes)
		})
	}
}

// Every field of a Schema that holds a schema is compared. A field added to the
// parser later fails here until the differ reads it.
func TestDiffComparesEverySubschemaField(t *testing.T) {
	// The fields typed any, by whether they can hold a schema.
	holdsSchema := map[string]bool{
		"Items": true, "AdditionalItems": true, "UnevaluatedItems": true,
		"AdditionalProperties": true, "UnevaluatedProperties": true,
		"Default": false, "Type": false, "Const": false, "Example": false,
		"ExclusiveMaximum": false, "ExclusiveMinimum": false,
	}

	schemaType := reflect.TypeFor[parser.Schema]()
	for i := range schemaType.NumField() {
		field := schemaType.Field(i)

		var wrap func(child *parser.Schema) any
		switch field.Type {
		case reflect.TypeFor[*parser.Schema]():
			wrap = func(child *parser.Schema) any { return child }
		case reflect.TypeFor[[]*parser.Schema]():
			wrap = func(child *parser.Schema) any { return []*parser.Schema{child} }
		case reflect.TypeFor[map[string]*parser.Schema]():
			wrap = func(child *parser.Schema) any { return map[string]*parser.Schema{"k": child} }
		case reflect.TypeFor[any]():
			holds, known := holdsSchema[field.Name]
			require.True(t, known, "say whether parser.Schema.%s can hold a schema", field.Name)
			if !holds {
				continue
			}
			wrap = func(child *parser.Schema) any { return child }
		default:
			continue
		}

		t.Run(field.Name, func(t *testing.T) {
			build := func(childType string) *parser.Schema {
				schema := &parser.Schema{}
				reflect.ValueOf(schema).Elem().Field(i).Set(reflect.ValueOf(wrap(&parser.Schema{Type: childType})))
				return schema
			}
			keyword, _, _ := strings.Cut(field.Tag.Get("json"), ",")
			result := &DiffResult{}
			d := New()
			d.Mode = ModeBreaking
			d.diffSchemaUnified(build("string"), build("integer"), docpath.RouteOf("s"), result)
			require.NotEmpty(t, result.Changes, "a change inside %s is not reported", keyword)
			for _, change := range result.Changes {
				assert.True(t, strings.HasPrefix(change.Path, "s."+keyword), "%s: reported at %s", keyword, change.Path)
			}
		})
	}
}

// A schema built in Go may hold the boolean schema true where a parsed document
// holds a bool.
func TestDiffBoolSchemaBuiltInGo(t *testing.T) {
	result := &DiffResult{}
	d := New()
	d.Mode = ModeBreaking
	d.diffSchemaUnified(&parser.Schema{Items: parser.NewBoolSchema(true)}, &parser.Schema{Items: true}, docpath.RouteOf("s"), result)
	assert.Empty(t, result.Changes)
}

// A const against a long enum costs one pass over the enum.
func TestDiffConstAgainstLongEnumIsLinear(t *testing.T) {
	values := make([]any, 4000)
	for i := range values {
		values[i] = i
	}
	one, many := &parser.Schema{Const: 0}, &parser.Schema{Enum: values}
	d := New()
	d.Mode = ModeBreaking
	for name, pair := range map[string][2]*parser.Schema{"widened": {one, many}, "narrowed": {many, one}} {
		allocs := testing.AllocsPerRun(1, func() {
			result := &DiffResult{}
			d.diffSchemaUnified(pair[0], pair[1], docpath.RouteOf("s"), result)
			require.Len(t, result.Changes, len(values)-1)
		})
		assert.Less(t, allocs, 200_000.0, name)
	}
}
