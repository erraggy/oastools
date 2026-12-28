package converter

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/erraggy/oastools/internal/docpath"
	"github.com/erraggy/oastools/parser"
)

// The per-schema passes write a path out only for an issue, so walking schemas
// that report nothing costs no allocation per schema. Writing a path for every
// schema visited would cost at least one each.
func TestSchemaPassesWritePathsOnlyForIssues(t *testing.T) {
	tests := []struct {
		name string
		pass func(c *Converter, schema *parser.Schema, result *ConversionResult)
	}{
		{
			name: "exclusive bounds for 3.1",
			pass: func(c *Converter, schema *parser.Schema, result *ConversionResult) {
				fixSchemaExclusiveMinMaxForOAS31(c, schema, result, docpath.RouteOf("components.schemas.Clean"))
			},
		},
		{
			name: "features OAS 2.0 lacks",
			pass: func(c *Converter, schema *parser.Schema, result *ConversionResult) {
				walkSchemaFeatures(c, schema, result, docpath.RouteOf("definitions.Clean"), false)
			},
		},
		{
			name: "OAS 2.0 extensions to keywords",
			pass: func(c *Converter, schema *parser.Schema, result *ConversionResult) {
				result.SourceOASVersion, result.TargetOASVersion = parser.OASVersion20, parser.OASVersion303
				c.keywordsFromOAS2Extensions(schema, surveySchemas(schema, result, nil), result, docpath.RouteOf("definitions.Clean"))
			},
		},
		{
			name: "keywords to OAS 2.0 extensions",
			pass: func(c *Converter, schema *parser.Schema, result *ConversionResult) {
				result.TargetOASVersion = parser.OASVersion20
				c.extensionsFromOAS3Keywords(schema, surveySchemas(schema, result, nil), result, docpath.RouteOf("components.schemas.Clean"))
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			schema, schemas := cleanSchemaTree(200)
			c := New()

			var issues []ConversionIssue
			allocs := testing.AllocsPerRun(10, func() {
				result := &ConversionResult{SourceOASVersion: parser.OASVersion310}
				tt.pass(c, schema, result)
				issues = result.Issues
			})
			assert.Empty(t, issues)
			assert.Less(t, allocs, float64(schemas)/10, "%d schemas", schemas)
		})
	}
}

// The paths the per-schema passes report spell each keyword the way the rest
// of the converter does: a key after its keyword and a dot however it is
// spelled, a single schema-or-bool schema as the keyword alone, and a tuple
// element and a list element with their position.
func TestSchemaPassesSpellNestedPaths(t *testing.T) {
	tests := []struct {
		name    string
		spec    string
		target  string
		message string
		want    []string
	}{
		{
			name:    "exclusive bounds from OAS 2.0",
			target:  "3.1.0",
			message: "but no 'minimum' value",
			spec: `swagger: "2.0"
info:
  title: t
  version: "1"
paths: {}
definitions:
  a.b:
    type: object
    properties:
      "":
        type: number
        exclusiveMinimum: true
      c.d:
        type: array
        items:
          type: number
          exclusiveMinimum: true
      tuple:
        type: array
        items:
          - type: string
          - type: number
            exclusiveMinimum: true
        additionalItems:
          type: number
          exclusiveMinimum: true
      composed:
        allOf:
          - not:
              type: number
              exclusiveMinimum: true
`,
			want: []string{
				"components.schemas.a.b.properties.",
				"components.schemas.a.b.properties.c.d.items",
				"components.schemas.a.b.properties.composed.allOf[0].not",
				"components.schemas.a.b.properties.tuple.additionalItems",
				"components.schemas.a.b.properties.tuple.items[1]",
			},
		},
		{
			name:    "exclusive bounds from OAS 3.0",
			target:  "3.1.0",
			message: "but no 'maximum' value",
			spec: `openapi: 3.0.3
info:
  title: t
  version: "1"
paths: {}
components:
  schemas:
    a.b:
      type: object
      additionalProperties:
        type: number
        exclusiveMaximum: true
      properties:
        "":
          anyOf:
            - type: number
              exclusiveMaximum: true
`,
			want: []string{
				"components.schemas.a.b.additionalProperties",
				"components.schemas.a.b.properties..anyOf[0]",
			},
		},
		{
			name:    "keywords OAS 2.0 writes as extensions",
			target:  "2.0",
			message: "'writeOnly: true' written as 'x-write-only: true'",
			spec: `openapi: 3.1.0
info:
  title: t
  version: "1"
paths: {}
components:
  schemas:
    a.b:
      type: object
      properties:
        "":
          writeOnly: true
        c.d:
          type: array
          prefixItems:
            - writeOnly: true
          items:
            writeOnly: true
      dependentSchemas:
        e.f:
          if:
            writeOnly: true
      $defs:
        "":
          oneOf:
            - writeOnly: true
`,
			want: []string{
				"components.schemas.a.b.$defs..oneOf[0]",
				"components.schemas.a.b.dependentSchemas.e.f.if",
				"components.schemas.a.b.properties.",
				"components.schemas.a.b.properties.c.d.items",
				"components.schemas.a.b.properties.c.d.prefixItems[0]",
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(tt.spec)))
			require.NoError(t, err)
			result, err := New().ConvertParsed(*parsed, tt.target)
			require.NoError(t, err)

			var paths []string
			for _, issue := range result.Issues {
				if strings.Contains(issue.Message, tt.message) {
					paths = append(paths, issue.Path)
				}
			}
			slices.Sort(paths)
			assert.Equal(t, tt.want, paths)
		})
	}
}

// siblingAndExtensionPasses are the passes that look for a keyword beside a
// $ref, or for one that OAS 2.0 spells as an extension, with the versions each
// runs between and a schema it changes.
var siblingAndExtensionPasses = []struct {
	name           string
	source, target parser.OASVersion
	pass           func(c *Converter, schema *parser.Schema, held schemaSurvey, result *ConversionResult, path docpath.Route)
	changes        func() *parser.Schema
	// below is where the change is reported, under the schema's path.
	below string
	// reportsOnly is set for a pass that leaves the schema as written.
	reportsOnly bool
}{
	{
		name:   "extensions from OAS 2.0",
		source: parser.OASVersion20, target: parser.OASVersion303,
		pass:    (*Converter).keywordsFromOAS2Extensions,
		changes: func() *parser.Schema { return &parser.Schema{Extra: map[string]any{"x-write-only": true}} },
	},
	{
		name:   "extensions to OAS 2.0",
		source: parser.OASVersion310, target: parser.OASVersion20,
		pass:    (*Converter).extensionsFromOAS3Keywords,
		changes: func() *parser.Schema { return &parser.Schema{WriteOnly: true} },
	},
	{
		name:   "keywords beside a $ref from OAS 3.0 to 3.1",
		source: parser.OASVersion303, target: parser.OASVersion310,
		pass: func(c *Converter, schema *parser.Schema, held schemaSurvey, result *ConversionResult, path docpath.Route) {
			c.dropIgnoredRefSiblings(schema, held, result, path, c.refSiblingsApplyAtTarget(held, result))
		},
		changes: func() *parser.Schema { return &parser.Schema{Ref: "#/components/schemas/A", MinLength: new(1)} },
		below:   ".minLength",
	},
	{
		name:   "keywords beside a $ref from OAS 2.0 to 3.1",
		source: parser.OASVersion20, target: parser.OASVersion310,
		pass: func(c *Converter, schema *parser.Schema, held schemaSurvey, result *ConversionResult, path docpath.Route) {
			c.dropIgnoredRefSiblings(schema, held, result, path, c.whyOAS2RefSiblingsApply(held, result))
		},
		changes: func() *parser.Schema { return &parser.Schema{Ref: "#/components/schemas/A", MinLength: new(1)} },
		below:   ".minLength",
	},
	{
		name:   "keywords beside a $ref from OAS 3.1 to 3.0",
		source: parser.OASVersion310, target: parser.OASVersion303,
		pass:    (*Converter).wrapRefsBesideKeywords,
		changes: func() *parser.Schema { return &parser.Schema{Ref: "#/components/schemas/A", MinLength: new(1)} },
	},
	{
		name:   "readOnly with writeOnly from OAS 3.1 to 3.0",
		source: parser.OASVersion310, target: parser.OASVersion303,
		pass: func(c *Converter, schema *parser.Schema, held schemaSurvey, result *ConversionResult, path docpath.Route) {
			c.reportReadOnlyAndWriteOnly(readAndWriteOnlySchemas(schema, held, path), result)
		},
		changes:     func() *parser.Schema { return &parser.Schema{ReadOnly: true, WriteOnly: true} },
		reportsOnly: true,
	},
}

// Each pass reaches a schema under every field of parser.Schema that can hold
// one, and reports it at its path.
func TestSiblingAndExtensionPassesReachEverySchemaKeyword(t *testing.T) {
	for _, tt := range siblingAndExtensionPasses {
		for _, kc := range schemaKeywordCases(tt.changes) {
			t.Run(tt.name+", "+kc.field, func(t *testing.T) {
				result := &ConversionResult{
					SourceVersion: tt.source.String(), SourceOASVersion: tt.source,
					TargetVersion: tt.target.String(), TargetOASVersion: tt.target,
				}
				tt.pass(New(), kc.root, surveySchemas(kc.root, result, nil), result, docpath.RouteOf("root"))
				require.Len(t, result.Issues, 1)
				assert.Equal(t, kc.want+tt.below, result.Issues[0].Path)
				assert.Equal(t, tt.reportsOnly, assert.ObjectsAreEqual(tt.changes(), kc.child))
			})
		}
	}
}

// A document holds many small schemas, and each pass runs over each of them, so
// one that a pass has nothing to change in costs that pass no allocation. Each
// case is one shape alone, so a trail, a path or a message built for it costs at
// least one for each schema.
func TestSiblingAndExtensionPassesCostNothingWithNothingToChange(t *testing.T) {
	const schemas = 100
	shapes := []struct {
		name  string
		build func() *parser.Schema
	}{
		{"typed", func() *parser.Schema { return &parser.Schema{Type: "string"} }},
		{"a type list", func() *parser.Schema { return &parser.Schema{Type: []any{"string", "integer"}} }},
		{"a $ref alone", func() *parser.Schema { return &parser.Schema{Ref: "#/components/schemas/A"} }},
		{"a $ref beside a description", func() *parser.Schema {
			return &parser.Schema{Ref: "#/components/schemas/A", Description: "d"}
		}},
		{"another extension", func() *parser.Schema {
			return &parser.Schema{Type: "string", Extra: map[string]any{"x-a": 1}}
		}},
		{"an anyOf of two", func() *parser.Schema {
			return &parser.Schema{AnyOf: []*parser.Schema{{Type: "string"}, {Ref: "#/components/schemas/A"}}}
		}},
		{"an anyOf of two enums", func() *parser.Schema {
			return &parser.Schema{AnyOf: []*parser.Schema{{Enum: []any{"a"}}, {Type: "string", Enum: []any{"a", nil}}}}
		}},
		{"a tuple", func() *parser.Schema {
			return &parser.Schema{Type: "array", Items: []*parser.Schema{{Type: "string"}}}
		}},
		{"a not", func() *parser.Schema { return &parser.Schema{Not: &parser.Schema{Type: "string"}} }},
	}
	for _, tt := range siblingAndExtensionPasses {
		for _, shape := range shapes {
			t.Run(tt.name+", "+shape.name, func(t *testing.T) {
				roots := make([]*parser.Schema, schemas)
				for i := range roots {
					roots[i] = &parser.Schema{Type: "object", Properties: map[string]*parser.Schema{"p": shape.build()}}
				}
				c := New()
				result := &ConversionResult{
					SourceVersion: tt.source.String(), SourceOASVersion: tt.source,
					TargetVersion: tt.target.String(), TargetOASVersion: tt.target,
				}
				path := docpath.RouteOf("root")
				allocs := testing.AllocsPerRun(10, func() {
					for _, root := range roots {
						tt.pass(c, root, surveySchemas(root, result, nil), result, path)
					}
				})
				require.Empty(t, result.Issues)
				assert.Less(t, allocs, float64(schemas)/10)
			})
		}
	}
}

// A walk that records where it is allocates nothing for a schema with nothing
// nested in it, whatever keywords it could have held one under.
func TestWalkSchemasTrailCostsNothingForALeaf(t *testing.T) {
	leaf := &parser.Schema{Type: "string"}
	visited := 0
	allocs := testing.AllocsPerRun(100, func() {
		var trail docpath.Path
		walkSchemasTrail(leaf, &trail, func(*parser.Schema) { visited++ })
	})
	assert.Positive(t, visited)
	assert.Zero(t, allocs)
}

// hasAppliedRefSibling names the fields that appliedRefSiblings finds by
// reflection, so each field of parser.Schema is set alone and the two compared.
// A slice or map is set to an empty one, which is written and so counts.
func TestHasAppliedRefSiblingNamesEveryField(t *testing.T) {
	applied := make(map[int]bool)
	for _, k := range appliedRefSiblings() {
		applied[k.index] = true
	}
	require.NotEmpty(t, applied)
	schemaType := reflect.TypeFor[parser.Schema]()
	for i := range schemaType.NumField() {
		t.Run(schemaType.Field(i).Name, func(t *testing.T) {
			var s parser.Schema
			field := reflect.ValueOf(&s).Elem().Field(i)
			switch field.Kind() {
			case reflect.String:
				field.SetString("a")
			case reflect.Bool:
				field.SetBool(true)
			case reflect.Interface:
				field.Set(reflect.ValueOf(false))
			case reflect.Pointer:
				field.Set(reflect.New(field.Type().Elem()))
			case reflect.Slice:
				field.Set(reflect.MakeSlice(field.Type(), 0, 0))
			case reflect.Map:
				field.Set(reflect.MakeMap(field.Type()))
			default:
				require.Fail(t, "no value to set", "field kind %s", field.Kind())
			}
			assert.Equal(t, applied[i], hasAppliedRefSibling(&s))
		})
	}
}
