// nullable_oas31_test.go covers the rewrite of OAS 3.0's `nullable` when a
// document is converted to OAS 3.1 or later.
package converter

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/erraggy/oastools/parser"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// messagesAt returns the messages of the issues reported at path, sorted.
func messagesAt(result *ConversionResult, path string) []string {
	var messages []string
	for _, issue := range result.Issues {
		if issue.Path == path {
			messages = append(messages, issue.Message)
		}
	}
	slices.Sort(messages)
	return messages
}

// nullableIssues returns the issues whose message names nullable or null.
func nullableIssues(result *ConversionResult) []ConversionIssue {
	var issues []ConversionIssue
	for _, issue := range result.Issues {
		if strings.Contains(issue.Message, "null") {
			issues = append(issues, issue)
		}
	}
	return issues
}

const (
	nullableRewritten = "'nullable: true' replaced by 'null' in 'type'"
	nullableDropped   = "'nullable: true' without 'type' dropped, where it had no effect"
	enumExcludesNull  = "'enum' has no null member, so null is still not accepted"
)

func TestNullableBecomesNullType(t *testing.T) {
	const source = `openapi: 3.0.3
info:
  title: t
  version: "1.0.0"
paths: {}
components:
  schemas:
    Plain:
      type: string
      nullable: true
    Enum:
      type: string
      enum: [red, blue]
      nullable: true
    EnumWithNull:
      type: string
      enum: [red, null]
      nullable: true
    Untyped:
      nullable: true
    Composed:
      allOf:
        - $ref: '#/components/schemas/Plain'
      nullable: true
    UntypedEnum:
      enum: [red]
      nullable: true
    AlreadyArray:
      type: [string, "null"]
      nullable: true
    ArrayWithoutNull:
      type: [string, integer]
      nullable: true
    OnlyNull:
      type: "null"
      nullable: true
    NotNullable:
      type: string
      nullable: false
`

	tests := []struct {
		name     string
		wantType any
		messages []string
	}{
		{name: "Plain", wantType: []any{"string", "null"}, messages: []string{nullableRewritten}},
		{name: "Enum", wantType: []any{"string", "null"}, messages: []string{enumExcludesNull, nullableRewritten}},
		{name: "EnumWithNull", wantType: []any{"string", "null"}, messages: []string{nullableRewritten}},
		{name: "Untyped", wantType: nil, messages: []string{nullableDropped}},
		{name: "Composed", wantType: nil, messages: []string{nullableDropped}},
		{name: "UntypedEnum", wantType: nil, messages: []string{nullableDropped}},
		{name: "AlreadyArray", wantType: []any{"string", "null"}, messages: []string{nullableRewritten}},
		{name: "ArrayWithoutNull", wantType: []any{"string", "integer", "null"}, messages: []string{nullableRewritten}},
		{name: "OnlyNull", wantType: "null", messages: []string{nullableRewritten}},
		{name: "NotNullable", wantType: "string", messages: nil},
	}

	for _, target := range []string{"3.1.0", "3.2.0"} {
		result, doc := convertOAS3(t, source, target)
		for _, tt := range tests {
			t.Run(target+"/"+tt.name, func(t *testing.T) {
				schema := doc.Components.Schemas[tt.name]
				require.NotNil(t, schema)
				assert.False(t, schema.Nullable)
				assert.Equal(t, tt.wantType, schema.Type)
				path := "components.schemas." + tt.name
				assert.Equal(t, tt.messages, messagesAt(result, path))
			})
		}
		for _, issue := range nullableIssues(result) {
			assert.Equal(t, SeverityInfo, issue.Severity, "%s: %s", issue.Path, issue.Message)
		}
		assert.Equal(t, []any{"red", "blue"}, doc.Components.Schemas["Enum"].Enum, "enum must not gain null")
	}
}

// TestNullableKeptOutsideA30To31Conversion pins the versions the rewrite is
// limited to. A 3.1 document has no `nullable` keyword, so one it carries
// constrains nothing, and acting on it would change what the schema accepts.
func TestNullableKeptOutsideA30To31Conversion(t *testing.T) {
	tests := []struct {
		source string
		target string
	}{
		{source: "3.0.0", target: "3.0.3"},
		{source: "3.1.0", target: "3.2.0"},
		{source: "3.2.0", target: "3.1.0"},
		{source: "3.1.0", target: "3.0.3"},
	}

	for _, tt := range tests {
		t.Run(tt.source+" to "+tt.target, func(t *testing.T) {
			source := `openapi: ` + tt.source + `
info:
  title: t
  version: "1.0.0"
paths: {}
components:
  schemas:
    Plain:
      type: string
      nullable: true
`
			result, doc := convertOAS3(t, source, tt.target)
			schema := doc.Components.Schemas["Plain"]
			assert.True(t, schema.Nullable)
			assert.Equal(t, "string", schema.Type)
			assert.Empty(t, messagesAt(result, "components.schemas.Plain"))
		})
	}
}

// TestNullableRewrittenAtEverySchemaPosition holds one nullable schema at each
// place an OAS 3.0 document can put a Schema Object.
func TestNullableRewrittenAtEverySchemaPosition(t *testing.T) {
	const source = `openapi: 3.0.3
info:
  title: t
  version: "1.0.0"
paths:
  /a/{id}:
    parameters:
      - name: id
        in: path
        required: true
        schema: {type: string, nullable: true}
    get:
      parameters:
        - name: q
          in: query
          content:
            application/json:
              schema: {type: string, nullable: true}
      requestBody:
        content:
          multipart/form-data:
            schema: {type: object}
            encoding:
              part:
                headers:
                  X-Part:
                    schema: {type: string, nullable: true}
      callbacks:
        done:
          '{$request.query.q}':
            post:
              requestBody:
                content:
                  application/json:
                    schema: {type: string, nullable: true}
              responses:
                "200": {description: ok}
      responses:
        "200":
          description: ok
          headers:
            X-H:
              schema: {type: string, nullable: true}
          content:
            application/json:
              schema: {type: string, nullable: true}
        default:
          description: no
          content:
            application/json:
              schema: {type: string, nullable: true}
components:
  schemas:
    S: {type: string, nullable: true}
  parameters:
    P:
      name: p
      in: query
      schema: {type: string, nullable: true}
  headers:
    H:
      schema: {type: string, nullable: true}
  requestBodies:
    B:
      content:
        application/json:
          schema: {type: string, nullable: true}
  responses:
    R:
      description: ok
      content:
        application/json:
          schema: {type: string, nullable: true}
  callbacks:
    C:
      '{$request.query.q}':
        post:
          requestBody:
            content:
              application/json:
                schema: {type: string, nullable: true}
          responses:
            "200": {description: ok}
`

	result, _ := convertOAS3(t, source, "3.1.0")

	paths := make([]string, 0, len(result.Issues))
	for _, issue := range result.Issues {
		if issue.Message == nullableRewritten {
			paths = append(paths, issue.Path)
		}
	}
	assert.Equal(t, []string{
		"components.callbacks.C.{$request.query.q}.post.requestBody.content.application/json.schema",
		"components.headers.H.schema",
		"components.parameters.P.schema",
		"components.requestBodies.B.content.application/json.schema",
		"components.responses.R.content.application/json.schema",
		"components.schemas.S",
		"paths./a/{id}.get.callbacks.done.{$request.query.q}.post.requestBody.content.application/json.schema",
		"paths./a/{id}.get.parameters[0].content.application/json.schema",
		"paths./a/{id}.get.requestBody.content.multipart/form-data.encoding.part.headers.X-Part.schema",
		"paths./a/{id}.get.responses.200.content.application/json.schema",
		"paths./a/{id}.get.responses.200.headers.X-H.schema",
		"paths./a/{id}.get.responses.default.content.application/json.schema",
		"paths./a/{id}.parameters[0].schema",
	}, paths, "paths are listed in sorted order")
}

// TestNullableRewrittenUnderEverySchemaKeyword reflects over parser.Schema so
// that a new field able to hold a subschema fails here until the walk reaches
// it. Each field gets one nullable child.
func TestNullableRewrittenUnderEverySchemaKeyword(t *testing.T) {
	schemaType := reflect.TypeFor[*parser.Schema]()
	// Fields typed `any` that hold a schema; the others hold plain values.
	schemaOrBool := []string{"AdditionalItems", "AdditionalProperties", "Items", "UnevaluatedItems", "UnevaluatedProperties"}

	for _, field := range reflect.VisibleFields(reflect.TypeFor[parser.Schema]()) {
		child := &parser.Schema{Type: "string", Nullable: true}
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

		t.Run(field.Name, func(t *testing.T) {
			result := &ConversionResult{TargetVersion: "3.1.0"}
			New().rewriteNullable(root, result, "root")

			assert.False(t, child.Nullable)
			assert.Equal(t, []any{"string", "null"}, child.Type)
			require.Len(t, result.Issues, 1)
			assert.Equal(t, want, result.Issues[0].Path)
		})
	}
}

// TestNullableIssuePathsNameTheSchema checks the paths of siblings and of a
// tuple position, so one subschema's path does not carry into the next.
func TestNullableIssuePathsNameTheSchema(t *testing.T) {
	nullable := func() *parser.Schema { return &parser.Schema{Type: "string", Nullable: true} }
	root := &parser.Schema{
		Properties: map[string]*parser.Schema{
			"outer": {
				Properties: map[string]*parser.Schema{"inner": nullable()},
				Items:      []*parser.Schema{nullable(), nullable()},
			},
		},
		Not: nullable(),
	}

	result := &ConversionResult{TargetVersion: "3.1.0"}
	New().rewriteNullable(root, result, "root")

	paths := make([]string, 0, len(result.Issues))
	for _, issue := range result.Issues {
		paths = append(paths, issue.Path)
	}
	assert.ElementsMatch(t, []string{
		"root.properties.outer.properties.inner",
		"root.properties.outer.items[0]",
		"root.properties.outer.items[1]",
		"root.not",
	}, paths)
}

// TestNullableRewriteOnABuiltDocument converts a document built in Go, whose
// type arrays are []string, and checks that the source is left as it was.
func TestNullableRewriteOnABuiltDocument(t *testing.T) {
	types := make([]string, 1, 4)
	types[0] = "string"
	source := &parser.OAS3Document{
		OpenAPI:    "3.0.3",
		OASVersion: parser.OASVersion303,
		Info:       &parser.Info{Title: "t", Version: "1"},
		Components: &parser.Components{Schemas: map[string]*parser.Schema{
			"Typed":   {Type: types, Nullable: true},
			"Scalar":  {Type: "string", Nullable: true},
			"Empty":   {Type: []any{}, Nullable: true},
			"Blank":   {Type: "", Nullable: true},
			"NoTypes": {Type: []string{}, Nullable: true},
			"HasNull": {Type: []string{"null", "string"}, Nullable: true},
		}},
	}
	parsed := parser.ParseResult{Document: source, Version: "3.0.3", OASVersion: parser.OASVersion303}

	result, err := New().ConvertParsed(parsed, "3.1.0")
	require.NoError(t, err)
	doc, ok := result.Document.(*parser.OAS3Document)
	require.True(t, ok)

	assert.Equal(t, []string{"string", "null"}, doc.Components.Schemas["Typed"].Type)
	assert.Equal(t, []any{}, doc.Components.Schemas["Empty"].Type)
	assert.Equal(t, []string{nullableDropped}, messagesAt(result, "components.schemas.Empty"))
	assert.Equal(t, "", doc.Components.Schemas["Blank"].Type)
	assert.Equal(t, []string{nullableDropped}, messagesAt(result, "components.schemas.Blank"))

	assert.Equal(t, []string{}, doc.Components.Schemas["NoTypes"].Type)
	assert.Equal(t, []string{nullableDropped}, messagesAt(result, "components.schemas.NoTypes"))
	assert.Equal(t, []string{"null", "string"}, doc.Components.Schemas["HasNull"].Type)
	assert.Equal(t, []string{nullableRewritten}, messagesAt(result, "components.schemas.HasNull"))

	assert.Equal(t, []string{"string"}, source.Components.Schemas["Typed"].Type)
	assert.Equal(t, []string{"string", ""}, types[:2], "the source's backing array was written to")
	assert.True(t, source.Components.Schemas["Scalar"].Nullable)
	assert.Equal(t, "string", source.Components.Schemas["Scalar"].Type)
}

// TestSchemaPassIssuesAreOrdered pins that the issues the per-schema passes
// report do not follow Go's map order.
func TestSchemaPassIssuesAreOrdered(t *testing.T) {
	const source = `openapi: 3.0.3
info:
  title: t
  version: "1.0.0"
paths: {}
components:
  schemas:
    A: {type: string, nullable: true}
    B: {type: string, nullable: true}
    C: {type: string, nullable: true}
    D: {type: string, nullable: true}
    E: {type: string, nullable: true}
    F: {type: string, nullable: true}
`

	for range 5 {
		result, _ := convertOAS3(t, source, "3.1.0")
		paths := make([]string, 0, len(result.Issues))
		for _, issue := range nullableIssues(result) {
			paths = append(paths, issue.Path)
		}
		require.Len(t, paths, 6)
		require.True(t, slices.IsSorted(paths), "issues out of order: %v", paths)
	}
}
