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

// schemaKeywordCase places one child schema under a single field of a root
// schema, and names the path that locates it below a root at "root".
type schemaKeywordCase struct {
	field string
	root  *parser.Schema
	child *parser.Schema
	want  string
}

// schemaKeywordCases reflects over parser.Schema and returns one case per
// field that can hold a schema, each holding a child made by newChild. A new
// field able to hold a subschema adds a case, so a walk with its own keyword
// list fails until it reaches that field.
func schemaKeywordCases(newChild func() *parser.Schema) []schemaKeywordCase {
	schemaType := reflect.TypeFor[*parser.Schema]()
	// Fields typed `any` that hold a schema; the others hold plain values.
	schemaOrBool := []string{"AdditionalItems", "AdditionalProperties", "Items", "UnevaluatedItems", "UnevaluatedProperties"}

	fields := reflect.VisibleFields(reflect.TypeFor[parser.Schema]())
	cases := make([]schemaKeywordCase, 0, len(fields))
	for _, field := range fields {
		child := newChild()
		root := &parser.Schema{}
		value := reflect.ValueOf(root).Elem().FieldByIndex(field.Index)
		keyword, _, _ := strings.Cut(field.Tag.Get("json"), ",")

		var want string
		switch {
		case field.Type == schemaType:
			value.Set(reflect.ValueOf(child))
			want = "root." + keyword
		case field.Type == reflect.TypeFor[[]*parser.Schema]():
			value.Set(reflect.ValueOf([]*parser.Schema{child}))
			want = "root." + keyword + "[0]"
		case field.Type == reflect.TypeFor[map[string]*parser.Schema]():
			value.Set(reflect.ValueOf(map[string]*parser.Schema{"a.b": child}))
			want = "root." + keyword + ".a.b"
		case slices.Contains(schemaOrBool, field.Name):
			value.Set(reflect.ValueOf(child))
			want = "root." + keyword
		default:
			continue
		}
		cases = append(cases, schemaKeywordCase{field: field.Name, root: root, child: child, want: want})
	}
	return cases
}

// issuePathsWith returns the paths of the issues whose message starts with
// prefix.
func issuePathsWith(issues []ConversionIssue, prefix string) []string {
	var paths []string
	for _, issue := range issues {
		if strings.HasPrefix(issue.Message, prefix) {
			paths = append(paths, issue.Path)
		}
	}
	return paths
}

// The exclusive bound pass keeps its own keyword list, so every field of
// parser.Schema that can hold a schema is checked against it.
func TestExclusiveBoundsRewrittenUnderEverySchemaKeyword(t *testing.T) {
	for _, tt := range schemaKeywordCases(func() *parser.Schema {
		return &parser.Schema{ExclusiveMaximum: true}
	}) {
		t.Run(tt.field, func(t *testing.T) {
			result := &ConversionResult{TargetVersion: "3.1.0"}
			fixSchemaExclusiveMinMaxForOAS31(New(), tt.root, result, docpath.RouteOf("root"))

			assert.Nil(t, tt.child.ExclusiveMaximum)
			assert.Equal(t, []string{tt.want},
				issuePathsWith(result.Issues, "Schema has 'exclusiveMaximum: true' but no 'maximum' value"))
		})
	}
}

// The OAS 2.0 feature walk keeps its own keyword list, so every field of
// parser.Schema that can hold a schema is checked against it.
func TestSchemaFeaturesReportedUnderEverySchemaKeyword(t *testing.T) {
	for _, tt := range schemaKeywordCases(func() *parser.Schema {
		return &parser.Schema{Type: "string", Nullable: true}
	}) {
		t.Run(tt.field, func(t *testing.T) {
			result := &ConversionResult{TargetVersion: "2.0", SourceOASVersion: parser.OASVersion303}
			walkSchemaFeatures(New(), tt.root, result, docpath.RouteOf("root"), true)

			assert.Equal(t, []string{tt.want},
				issuePathsWith(result.Issues, "Schema uses 'nullable' which is OAS 3.0+"))
		})
	}
}

// The 3.2 feature scan keeps its own keyword list for schemas, so every field
// of parser.Schema that can hold a schema is checked against it.
func TestOAS32SchemaFeaturesReportedUnderEverySchemaKeyword(t *testing.T) {
	for _, tt := range schemaKeywordCases(func() *parser.Schema {
		return &parser.Schema{XML: &parser.XML{NodeType: "element"}}
	}) {
		t.Run(tt.field, func(t *testing.T) {
			var got []string
			report := func(at *docpath.Path, field string, _ bool) {
				got = append(got, at.Under("root")+": "+field)
			}
			New().detectOAS32SchemaFeatures(tt.root, &docpath.Path{}, report, make(map[*parser.Schema]bool))

			require.Len(t, got, 1)
			assert.Equal(t, tt.want+".xml: nodeType", got[0])
		})
	}
}
