package converter

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/erraggy/oastools/internal/docpath"
	"github.com/erraggy/oastools/parser"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const inlineSource = `openapi: %s
info: {title: t, version: "1"}
paths:
  /a:
    get:
      parameters:
        - {name: ref, in: query, schema: {$ref: "#/components/schemas/Ids"}}
        - {name: chain, in: query, schema: {$ref: "#/components/schemas/Alias"}}
        - {name: items, in: query, schema: {type: array, items: {$ref: "#/components/schemas/Id"}}}
        - {name: nested, in: query, schema: {type: array, items: {type: array, items: {$ref: "#/components/schemas/Id"}}}}
        - {name: enum, in: query, schema: {$ref: "#/components/schemas/Color"}}
        - {name: wrapped, in: query, schema: {default: red, allOf: [{$ref: "#/components/schemas/Color"}]}}
        - {name: composed, in: query, schema: {allOf: [{type: array, items: {type: integer}}, {maxItems: 3}]}}
        - {name: nullable, in: query, schema: {anyOf: [{$ref: "#/components/schemas/Id"}, {type: "null"}]}}
        - {name: either, in: query, schema: {oneOf: [{type: integer, maximum: 5}, {type: string}]}}
        - {name: sibling, in: query, schema: {$ref: "#/components/schemas/Ids", maxItems: 2}}
        - {name: missing, in: query, schema: {$ref: "#/components/schemas/Absent"}}
        - {name: loop, in: query, schema: {$ref: "#/components/schemas/Loop"}}
        - {name: self, in: query, schema: {$ref: "#/components/schemas/Self"}}
        - {name: wide, in: query, schema: {$ref: "#/components/schemas/Wide"}}
        - {name: twice, in: query, schema: {allOf: [{$ref: "#/components/schemas/Ids"}, {$ref: "#/components/schemas/Ids"}]}}
        - {name: one, in: query, schema: {anyOf: [{$ref: "#/components/schemas/Id"}]}}
        - {name: agree, in: query, schema: {allOf: [{type: integer}, {type: [integer, "null"]}]}}
        - {name: typeClash, in: query, schema: {allOf: [{type: integer}, {type: string}]}}
        - {name: boundClash, in: query, schema: {allOf: [{type: string, maxLength: 5}, {maxLength: 3}]}}
        - {name: ownType, in: query, schema: {type: string, anyOf: [{type: integer}, {type: boolean}]}}
        - {name: arrays, in: query, schema: {oneOf: [{type: array, items: {type: integer}}, {type: array, items: {type: boolean}}]}}
        - {name: objectFirst, in: query, schema: {oneOf: [{type: object}, {type: integer}]}}
        - {name: prefix, in: query, schema: {type: array, prefixItems: [{$ref: "#/components/schemas/Id"}]}}
        - {name: tuple, in: query, schema: {type: array, items: [{$ref: "#/components/schemas/Id"}]}}
      responses:
        "200":
          description: ok
          headers:
            X-Ids: {schema: {$ref: "#/components/schemas/Ids"}}
components:
  schemas:
    Ids: {type: array, items: {$ref: "#/components/schemas/Id"}}
    Alias: {$ref: "#/components/schemas/Ids"}
    Id: {type: integer, minimum: 1}
    Color: {type: string, enum: [red, green]}
    Loop: {$ref: "#/components/schemas/Loop"}
    Self: {type: array, items: {$ref: "#/components/schemas/Self"}}
`

// diamondSchemas returns component schemas where each names the next twice, so
// a walk that does not bound itself takes 2^depth steps.
func diamondSchemas(depth int) string {
	var b strings.Builder
	b.WriteString("    Wide: {$ref: \"#/components/schemas/W0\"}\n")
	for i := range depth {
		next := fmt.Sprintf("{$ref: \"#/components/schemas/W%d\"}", i+1)
		fmt.Fprintf(&b, "    W%d: {allOf: [%s, %s]}\n", i, next, next)
	}
	fmt.Fprintf(&b, "    W%d: {type: string}\n", depth)
	return b.String()
}

func TestDowngradeReadsReferencedSchemaIntoInlineDeclaration(t *testing.T) {
	for _, source := range []string{"3.0.3", "3.1.0", "3.2.0"} {
		t.Run(source, func(t *testing.T) {
			result := convertSpec(t, fmt.Sprintf(inlineSource, source)+diamondSchemas(60), "2.0")
			doc, ok := result.Document.(*parser.OAS2Document)
			require.True(t, ok)
			op := doc.Paths["/a"].Get
			params := paramsByName(op.Parameters)
			reports := func(name string) []string {
				for i, p := range op.Parameters {
					if p.Name == name {
						return reportsAt(result, fmt.Sprintf("paths./a.get.parameters[%d]", i))
					}
				}
				require.Failf(t, "no parameter", "%s", name)
				return nil
			}

			for _, name := range []string{"ref", "chain", "items", "composed", "sibling"} {
				p := params[name]
				assert.Equal(t, "array", p.Type, name)
				assert.Equal(t, "multi", p.CollectionFormat, name)
				require.NotNil(t, p.Items, name)
				assert.Equal(t, "integer", p.Items.Type, name)
				assert.Empty(t, reports(name), name)
			}
			require.NotNil(t, params["ref"].Items.Minimum)
			require.NotNil(t, params["composed"].MaxItems)
			assert.Equal(t, 3, *params["composed"].MaxItems)

			// OAS 3.0 ignores what stands beside a $ref; 3.1 applies it.
			if source == "3.0.3" {
				assert.Nil(t, params["sibling"].MaxItems)
			} else {
				require.NotNil(t, params["sibling"].MaxItems)
				assert.Equal(t, 2, *params["sibling"].MaxItems)
			}

			require.NotNil(t, params["nested"].Items.Items)
			assert.Equal(t, "integer", params["nested"].Items.Items.Type)

			assert.Equal(t, "string", params["enum"].Type)
			assert.Equal(t, []any{"red", "green"}, params["enum"].Enum)
			assert.Nil(t, params["enum"].Default)
			assert.Equal(t, []any{"red", "green"}, params["wrapped"].Enum)
			assert.Equal(t, "red", params["wrapped"].Default)

			assert.Equal(t, "integer", params["nullable"].Type)
			require.NotNil(t, params["nullable"].Minimum, "a lone non-null alternative is read in full")
			require.Len(t, reports("nullable"), 1)
			assert.Contains(t, reports("nullable")[0], "anyOf")

			assert.Equal(t, "integer", params["either"].Type)
			assert.Nil(t, params["either"].Maximum, "one alternative's constraint would narrow the value")
			require.Len(t, reports("either"), 1)
			assert.Contains(t, reports("either")[0], "oneOf")

			assert.Equal(t, "string", params["missing"].Type)
			require.NotEmpty(t, reports("missing"))
			assert.Contains(t, strings.Join(reports("missing"), "\n"), "#/components/schemas/Absent")

			assert.Equal(t, "string", params["loop"].Type)
			assert.NotEmpty(t, reports("loop"))

			assert.Equal(t, "array", params["self"].Type)
			require.NotNil(t, params["self"].Items)
			assert.NotEmpty(t, reports("self"))
			assert.Nil(t, params["self"].Items.Items, "a cycle is read once, not until the budget runs out")

			for _, name := range []string{"twice", "one", "agree"} {
				assert.Empty(t, reports(name), name)
			}
			assert.Equal(t, "integer", params["twice"].Items.Type)
			assert.Equal(t, "integer", params["one"].Type)
			assert.Equal(t, "integer", params["agree"].Type)

			for _, name := range []string{"typeClash", "boundClash"} {
				require.Len(t, reports(name), 1, name)
				assert.Contains(t, reports(name)[0], "more than once", name)
			}
			assert.Equal(t, "integer", params["typeClash"].Type, "the first is kept")
			assert.Equal(t, 5, *params["boundClash"].MaxLength, "the first is kept")

			assert.Equal(t, "string", params["ownType"].Type, "the schema's own type stands")
			require.NotNil(t, params["arrays"].Items)
			assert.Equal(t, "integer", params["arrays"].Items.Type)
			assert.Equal(t, "integer", params["objectFirst"].Type, "a type OAS 2.0 can name is preferred")
			for _, name := range []string{"prefix", "tuple"} {
				require.NotNil(t, params[name].Items, name)
				assert.Equal(t, "integer", params[name].Items.Type, name)
			}

			assert.NotEmpty(t, reports("wide"), "a walk that gives up says so")

			header := op.Responses.Codes["200"].Headers["X-Ids"]
			assert.Equal(t, "array", header.Type)
			require.NotNil(t, header.Items)
			assert.Equal(t, "integer", header.Items.Type)
			assert.Empty(t, reportsAt(result, "paths./a.get.responses.200.headers.X-Ids"))

			assert.Equal(t, "#/definitions/Id", doc.Definitions["Ids"].Items.(*parser.Schema).Ref,
				"the definitions keep their references")
		})
	}
}

// TestInlineSchemaWalkTerminatesOnCycles covers graphs only a document built in
// Go can hold.
func TestInlineSchemaWalkTerminatesOnCycles(t *testing.T) {
	cyclic := &parser.Schema{}
	cyclic.AllOf = []*parser.Schema{cyclic}
	first, second := &parser.Schema{}, &parser.Schema{}
	first.AnyOf, second.OneOf = []*parser.Schema{second}, []*parser.Schema{first}
	array := &parser.Schema{Type: "array"}
	array.Items = array

	for _, schema := range []*parser.Schema{cyclic, first, array} {
		c := newConverter()
		c.convertOAS3ParameterToOAS2(&parser.Parameter{Name: "p", In: "query", Schema: schema},
			&ConversionResult{}, docpath.RouteOf("p"))
	}
}

// TestInlineSchemaLeavesSourceUntouched pins that reading a declaration writes
// to copies, and that a body parameter keeps its references.
func TestInlineSchemaLeavesSourceUntouched(t *testing.T) {
	element := &parser.Schema{Ref: "#/components/schemas/Id"}
	array := &parser.Schema{Type: "array", Items: element}
	tuple := &parser.Schema{Type: "array", PrefixItems: []*parser.Schema{element}}
	composed := &parser.Schema{AllOf: []*parser.Schema{array}}

	c := newConverter()
	c.sourceSchemas = map[string]*parser.Schema{"Id": {Type: "integer"}}
	for _, schema := range []*parser.Schema{array, tuple, composed} {
		declared := c.inlineSchema(schema, "Parameter", &ConversionResult{}, docpath.RouteOf("p"))
		assert.Equal(t, "array", declared.Type)
	}
	assert.Same(t, element, array.Items)
	assert.Same(t, element, tuple.PrefixItems[0])
	assert.Len(t, composed.AllOf, 1)
	assert.Nil(t, composed.Type)

	body := c.convertOAS3ParameterToOAS2(&parser.Parameter{Name: "b", In: "body", Schema: element},
		&ConversionResult{}, docpath.RouteOf("p"))
	assert.NotEmpty(t, body.Schema.Ref)
}

// TestInlineSchemaKeepsPositionOfUnreadElement pins that an element that cannot
// be read holds its position in a tuple, so a later one does not take its place.
func TestInlineSchemaKeepsPositionOfUnreadElement(t *testing.T) {
	array := &parser.Schema{Type: "array"}
	array.PrefixItems = []*parser.Schema{array, {Type: "integer"}}

	declared := newConverter().inlineSchema(array, "Parameter", &ConversionResult{}, docpath.RouteOf("p"))
	require.Len(t, declared.PrefixItems, 2)
	require.NotNil(t, declared.PrefixItems[0])
	assert.Nil(t, declared.PrefixItems[0].Type)
}

const inlineKeywordSource = `openapi: %s
info: {title: t, version: "1"}
paths:
  /a:
    get:
      parameters:
        - {name: composed, in: query, schema: {allOf: [{type: string, writeOnly: true}]}}
        - {name: plain, in: query, schema: {type: string, writeOnly: true}}
        - {name: contains, in: query, schema: {oneOf: [{type: array, items: {type: string}, contains: {type: string}}, {type: string}]}}
        - {name: const, in: query, schema: {type: integer, const: 7}}
        - {name: constAllOf, in: query, schema: {allOf: [{type: integer}, {const: 7}]}}
        - {name: constRef, in: query, schema: {$ref: "#/components/schemas/Seven"}}
        - {name: constEnum, in: query, schema: {type: integer, enum: [7, 8], const: 7}}
        - {name: constItems, in: query, schema: {type: array, items: {type: integer, const: 7}}}
        - {name: constClash, in: query, schema: {allOf: [{type: integer, const: 7}, {const: 8}]}}
      responses:
        "200":
          description: ok
          headers:
            X-Const: {schema: {type: integer, const: 7}}
components:
  schemas:
    Seven: {type: integer, const: 7}
`

// TestInlineDeclarationReportsSourceKeywords pins that composing a schema does
// not silence what is reported about the keywords it uses, each once, where the
// source writes it.
func TestInlineDeclarationReportsSourceKeywords(t *testing.T) {
	result := convertSpec(t, fmt.Sprintf(inlineKeywordSource, "3.1.0"), "2.0")
	const prefix = "paths./a.get.parameters"

	for path, keyword := range map[string]string{
		prefix + "[0].schema.allOf[0]": "writeOnly",
		prefix + "[1].schema":          "writeOnly",
		prefix + "[2].schema.oneOf[0]": "contains",
	} {
		reports := reportsAt(result, path)
		require.Len(t, reports, 1, path)
		assert.Contains(t, reports[0], keyword, path)
	}
}

// TestInlineDeclarationWritesConstAsEnum pins that const, which 3.1 gives
// meaning to and an inline OAS 2.0 declaration lacks, becomes a one member enum.
func TestInlineDeclarationWritesConstAsEnum(t *testing.T) {
	for _, source := range []string{"3.0.3", "3.1.0"} {
		t.Run(source, func(t *testing.T) {
			result := convertSpec(t, fmt.Sprintf(inlineKeywordSource, source), "2.0")
			doc, ok := result.Document.(*parser.OAS2Document)
			require.True(t, ok)
			op := doc.Paths["/a"].Get
			params := paramsByName(op.Parameters)
			header := op.Responses.Codes["200"].Headers["X-Const"]

			// OAS 3.0 does not define const, so rewriting it would narrow the value.
			if source == "3.0.3" {
				assert.Nil(t, params["const"].Enum)
				assert.Nil(t, params["constItems"].Items.Enum)
				assert.Nil(t, header.Enum)
				assert.Equal(t, []any{7, 8}, params["constEnum"].Enum)
				return
			}
			seven := []any{7}
			for _, name := range []string{"const", "constAllOf", "constRef", "constEnum", "constClash"} {
				assert.Equal(t, seven, params[name].Enum, name)
			}
			assert.Equal(t, seven, params["constItems"].Items.Enum)
			assert.Equal(t, seven, header.Enum)

			clash := reportsAt(result, "paths./a.get.parameters[8]")
			require.Len(t, clash, 1)
			assert.Contains(t, clash[0], "more than once")
		})
	}
}

// TestInlineAlternativesAreJudgedByWhatTheyName pins that a referenced "null"
// alternative leaves the other one lone, as an inline "null" does.
func TestInlineAlternativesAreJudgedByWhatTheyName(t *testing.T) {
	const source = `openapi: 3.1.0
info: {title: t, version: "1"}
paths:
  /a:
    get:
      parameters:
        - {name: referenced, in: query, schema: {anyOf: [{$ref: "#/components/schemas/Id"}, {$ref: "#/components/schemas/Nothing"}]}}
        - {name: composed, in: query, schema: {oneOf: [{allOf: [{type: "null"}]}, {$ref: "#/components/schemas/Id"}]}}
      responses: {"200": {description: ok}}
components:
  schemas:
    Id: {type: integer, minimum: 1}
    Nothing: {type: "null"}
`
	result := convertSpec(t, source, "2.0")
	doc, ok := result.Document.(*parser.OAS2Document)
	require.True(t, ok)
	for i, p := range doc.Paths["/a"].Get.Parameters {
		assert.Equal(t, "integer", p.Type, p.Name)
		require.NotNil(t, p.Minimum, p.Name)
		reports := reportsAt(result, fmt.Sprintf("paths./a.get.parameters[%d]", i))
		require.Len(t, reports, 1, p.Name)
		assert.Contains(t, reports[0], "alternatives", p.Name)
	}
}

// A 3.0 document says null alone with an enum, as this package writes it there,
// and an alternative beside that one is read in full too.
func TestInlineAlternativeBesideAnEnumOfNull(t *testing.T) {
	const source = `openapi: %[2]s
info: {title: t, version: "1"}
paths:
  /a:
    get:
      parameters:
        - {name: anyOf, in: query, schema: {anyOf: [{$ref: "#/components/schemas/Id"}, %[1]s]}}
        - {name: oneOf, in: query, schema: {oneOf: [%[1]s, {$ref: "#/components/schemas/Id"}]}}
        - {name: referenced, in: query, schema: {anyOf: [{$ref: "#/components/schemas/Id"}, {$ref: "#/components/schemas/Nothing"}]}}
        - {name: composed, in: query, schema: {oneOf: [{allOf: [%[1]s]}, {$ref: "#/components/schemas/Id"}]}}
        - {name: twice, in: query, schema: {anyOf: [%[1]s, {$ref: "#/components/schemas/Id"}, %[1]s]}}
      responses:
        "200":
          description: ok
          headers:
            H: {schema: {anyOf: [{$ref: "#/components/schemas/Id"}, %[1]s]}}
components:
  schemas:
    Id: {type: integer, format: int32, minimum: 1, enum: [1, 2]}
    Nothing: %[1]s
`

	check := func(t *testing.T, result *ConversionResult) {
		doc, ok := result.Document.(*parser.OAS2Document)
		require.True(t, ok)
		get := doc.Paths["/a"].Get
		require.Len(t, get.Parameters, 5)
		for i, p := range get.Parameters {
			assert.Equal(t, "integer", p.Type, p.Name)
			assert.Equal(t, "int32", p.Format, p.Name)
			assert.Len(t, p.Enum, 2, p.Name)
			if assert.NotNil(t, p.Minimum, p.Name) {
				assert.InDelta(t, 1, *p.Minimum, 0, p.Name)
			}
			reports := reportsAt(result, fmt.Sprintf("paths./a.get.parameters[%d]", i))
			require.Len(t, reports, 1, p.Name)
			assert.Contains(t, reports[0], "alternatives", p.Name)
		}
		header := get.Responses.Codes["200"].Headers["H"]
		require.NotNil(t, header)
		assert.Equal(t, "integer", header.Type)
		assert.Len(t, header.Enum, 2)
	}

	for name, null := range map[string]string{
		"an enum":              `{enum: [null]}`,
		"a repeated member":    `{enum: [null, null]}`,
		"an enum with a title": `{title: none, enum: [null]}`,
		"an enum with a type":  `{type: string, nullable: true, enum: [null]}`,
	} {
		t.Run(name, func(t *testing.T) {
			check(t, convertSpec(t, fmt.Sprintf(source, null, "3.0.3"), "2.0"))
		})
	}
	t.Run("converted from 3.1", func(t *testing.T) {
		older := convertSpec(t, fmt.Sprintf(source, `{type: "null"}`, "3.1.0"), "3.0.3")
		result, err := ConvertWithOptions(WithParsed(*older.ToParseResult()), WithTargetVersion("2.0"))
		require.NoError(t, err)
		check(t, result)
	})
}

// Two alternatives that each admit a value other than null leave only a type,
// whether or not an enum of null stands with them.
func TestInlineSeveralAlternativesBesideAnEnumOfNull(t *testing.T) {
	result := convertSpec(t, `openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /a:
    get:
      parameters:
        - {name: noEnum, in: query, schema: {anyOf: [{type: integer, enum: [1]}, {type: integer, minimum: 5}]}}
        - {name: noEnumFirst, in: query, schema: {anyOf: [{type: integer, minimum: 5}, {type: integer, enum: [1]}]}}
        - {name: nullInEnum, in: query, schema: {anyOf: [{type: integer, minimum: 5}, {type: integer, nullable: true, enum: [1, null]}]}}
        - {name: withNull, in: query, schema: {anyOf: [{enum: [null]}, {type: integer, enum: [1]}, {type: integer, minimum: 5}]}}
        - {name: withTypedNull, in: query, schema: {anyOf: [{type: string, nullable: true, enum: [null]}, {type: integer, enum: [1]}, {type: integer, minimum: 5}]}}
      responses: {"200": {description: ok}}
`, "2.0")
	doc, ok := result.Document.(*parser.OAS2Document)
	require.True(t, ok)
	for i, p := range doc.Paths["/a"].Get.Parameters {
		assert.Equal(t, "integer", p.Type, p.Name)
		assert.Empty(t, p.Enum, p.Name)
		assert.Nil(t, p.Minimum, p.Name)
		reports := reportsAt(result, fmt.Sprintf("paths./a.get.parameters[%d]", i))
		require.Len(t, reports, 1, p.Name)
		assert.Contains(t, reports[0], "alternatives", p.Name)
	}
}

// An enum of null with no other alternative beside it is what the declaration
// says.
func TestInlineAlternativeOfOnlyAnEnumOfNull(t *testing.T) {
	result := convertSpec(t, `openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /a:
    get:
      parameters:
        - {name: a, in: query, schema: {anyOf: [{enum: [null]}]}}
        - {name: b, in: query, schema: {enum: [null]}}
      responses: {"200": {description: ok}}
`, "2.0")
	doc, ok := result.Document.(*parser.OAS2Document)
	require.True(t, ok)
	for _, p := range doc.Paths["/a"].Get.Parameters {
		assert.Equal(t, []any{nil}, p.Enum, p.Name)
	}
}

// TestInlineReportsKeywordsBesideRef pins that what OAS 3.1 applies beside a
// $ref is reported when OAS 2.0 cannot carry it, and what 3.0 ignores is
// reported only where it is removed.
func TestInlineReportsKeywordsBesideRef(t *testing.T) {
	const source = `openapi: %s
info: {title: t, version: "1"}
paths:
  /a:
    get:
      parameters:
        - {name: p, in: query, schema: {$ref: "#/components/schemas/Ids", contains: {type: string}}}
      responses: {"200": {description: ok}}
components:
  schemas:
    Ids: {type: array, items: {type: string}}
    Holder:
      type: object
      properties:
        ids: {$ref: "#/components/schemas/Ids", writeOnly: true}
`
	for version, want := range map[string]struct{ contains, writeOnly int }{"3.0.3": {0, 1}, "3.1.0": {1, 2}} {
		result := convertSpec(t, fmt.Sprintf(source, version), "2.0")
		assert.Len(t, reportsAt(result, "paths./a.get.parameters[0].schema"), want.contains, version)
		// 3.0 ignores the writeOnly, and it is dropped with Info. At 3.1 the
		// $ref moves into an allOf, so it keeps applying as x-write-only.
		assert.Len(t, reportsAt(result, "components.schemas.Holder.properties.ids"), want.writeOnly, version)
	}
}

// TestInlineMergeKeepsExclusiveWithItsBound pins that the OAS 3.0 exclusive
// flag travels with the bound written beside it.
func TestInlineMergeKeepsExclusiveWithItsBound(t *testing.T) {
	const source = `openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /a:
    get:
      parameters:
        - {name: other, in: query, schema: {allOf: [{type: integer, maximum: 10, minimum: 1}, {maximum: 5, exclusiveMaximum: true, minimum: 2, exclusiveMinimum: true}]}}
        - {name: same, in: query, schema: {allOf: [{type: integer, maximum: 10, minimum: 1}, {maximum: 10, exclusiveMaximum: true, minimum: 1, exclusiveMinimum: true}]}}
        - {name: only, in: query, schema: {allOf: [{type: integer}, {maximum: 5, exclusiveMaximum: true, minimum: 2, exclusiveMinimum: true}]}}
      responses: {"200": {description: ok}}
`
	result := convertSpec(t, source, "2.0")
	doc, ok := result.Document.(*parser.OAS2Document)
	require.True(t, ok)
	params := paramsByName(doc.Paths["/a"].Get.Parameters)

	other := params["other"]
	assert.InDelta(t, 10, *other.Maximum, 0)
	assert.False(t, other.ExclusiveMaximum)
	assert.InDelta(t, 1, *other.Minimum, 0)
	assert.False(t, other.ExclusiveMinimum)
	assert.Len(t, reportsAt(result, "paths./a.get.parameters[0]"), 1)

	same := params["same"]
	assert.True(t, same.ExclusiveMaximum)
	assert.True(t, same.ExclusiveMinimum)
	assert.Empty(t, reportsAt(result, "paths./a.get.parameters[1]"))

	only := params["only"]
	assert.InDelta(t, 5, *only.Maximum, 0)
	assert.True(t, only.ExclusiveMaximum)
	assert.InDelta(t, 2, *only.Minimum, 0)
	assert.True(t, only.ExclusiveMinimum)
}

// TestInlineReportsConstraintsADeclarationCannotSay pins that a constraint with
// no inline OAS 2.0 spelling is reported wherever it contributes from, and once.
func TestInlineReportsConstraintsADeclarationCannotSay(t *testing.T) {
	const source = `openapi: 3.1.0
info: {title: t, version: "1"}
paths:
  /a:
    get:
      parameters:
        - {name: plain, in: query, schema: {type: string, not: {enum: [admin]}}}
        - {name: composed, in: query, schema: {allOf: [{type: string}, {not: {enum: [admin]}}]}}
        - {name: referenced, in: query, schema: {$ref: "#/components/schemas/NotAdmin"}}
        - {name: element, in: query, schema: {type: array, items: {type: string, not: {enum: [admin]}}}}
        - {name: types, in: query, schema: {type: [string, integer]}}
        - {name: closed, in: query, schema: {type: array, items: {type: string}, additionalItems: false}}
        - {name: unevaluated, in: query, schema: {type: array, items: {type: string}, unevaluatedItems: false}}
        - {name: dynamic, in: query, schema: {type: string, $dynamicRef: "#x"}}
        - {name: fine, in: query, schema: {allOf: [{type: [string, "null"]}, {maxLength: 3}]}}
        - {name: open, in: query, schema: {type: array, items: {type: string}, unevaluatedItems: true}}
      responses: {"200": {description: ok}}
components:
  schemas:
    NotAdmin: {type: string, not: {enum: [admin]}}
`
	result := convertSpec(t, source, "2.0")
	for i, keyword := range []string{"'not'", "'not'", "'not'", "'not'", "'type'", "'additionalItems'", "'unevaluatedItems'", "'$dynamicRef'", "", ""} {
		reports := reportsAt(result, fmt.Sprintf("paths./a.get.parameters[%d]", i))
		if keyword == "" {
			assert.Empty(t, reports, i)
			continue
		}
		require.Len(t, reports, 1, i)
		assert.Contains(t, reports[0], keyword, i)
	}
}

// TestInlineIgnoresWhatOAS30IgnoresBesideRef pins that a keyword beside a 3.0
// $ref is not reported as lost, since it never applied.
func TestInlineIgnoresWhatOAS30IgnoresBesideRef(t *testing.T) {
	const source = `openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /a:
    get:
      parameters:
        - {name: p, in: query, schema: {$ref: "#/components/schemas/Id", not: {enum: [1]}}}
      responses: {"200": {description: ok}}
components:
  schemas:
    Id: {type: integer}
`
	result := convertSpec(t, source, "2.0")
	assert.Empty(t, reportsAt(result, "paths./a.get.parameters[0]"))
}

// inlineParams converts one query parameter per schema, each named p<index>,
// and returns them with the reports at each.
func inlineParams(t *testing.T, components string, schemas ...string) ([]*parser.Parameter, [][]string) {
	t.Helper()
	var b strings.Builder
	b.WriteString(`openapi: 3.1.0
info: {title: t, version: "1"}
paths:
  /a:
    get:
      parameters:
`)
	for i, schema := range schemas {
		fmt.Fprintf(&b, "        - {name: p%d, in: query, schema: %s}\n", i, schema)
	}
	b.WriteString("      responses: {\"200\": {description: ok}}\n" + components)

	result := convertSpec(t, b.String(), "2.0")
	doc, ok := result.Document.(*parser.OAS2Document)
	require.True(t, ok)
	params := doc.Paths["/a"].Get.Parameters
	require.Len(t, params, len(schemas))
	reports := make([][]string, len(params))
	for i := range params {
		reports[i] = reportsAt(result, fmt.Sprintf("paths./a.get.parameters[%d]", i))
	}
	return params, reports
}

// TestInlineAlternativeArraysKeepOnlyTypes pins that no element constraint of
// one array alternative narrows what another allows.
func TestInlineAlternativeArraysKeepOnlyTypes(t *testing.T) {
	params, reports := inlineParams(t, "",
		`{anyOf: [{type: array, items: {type: string, enum: [a], maxLength: 1}}, {type: array, items: {type: string, enum: [b]}}]}`,
		`{oneOf: [{type: array, items: {type: array, items: {type: integer, maximum: 1}}}, {type: array, items: {type: array}}]}`,
		`{anyOf: [{type: array, items: {const: 7}}, {type: array, items: {const: 8}}]}`,
		`{anyOf: [{type: array, prefixItems: [{type: integer, minimum: 3}]}, {type: string}]}`,
		`{anyOf: [{type: array, items: [{type: integer, minimum: 3}]}, {type: string}]}`,
	)
	for i, p := range params {
		require.NotNil(t, p.Items, i)
		assert.Nil(t, p.Items.Enum, i)
		assert.Nil(t, p.Items.MaxLength, i)
		assert.Nil(t, p.Items.Minimum, i)
		require.Len(t, reports[i], 1, i)
		assert.Contains(t, reports[i][0], "alternatives", i)
	}
	assert.Equal(t, "string", params[0].Items.Type)
	require.NotNil(t, params[1].Items.Items)
	assert.Equal(t, "integer", params[1].Items.Items.Type)
	assert.Nil(t, params[1].Items.Items.Maximum)
	assert.Equal(t, "integer", params[2].Items.Type)
	assert.Equal(t, "integer", params[3].Items.Type)
	assert.Equal(t, "integer", params[4].Items.Type)
}

// TestInlineTypeComesFromValues pins that a schema naming values and no type is
// given the type of those values, so the declaration can admit them.
func TestInlineTypeComesFromValues(t *testing.T) {
	params, reports := inlineParams(t, "",
		`{const: 7}`,
		`{const: 1.5}`,
		`{const: true}`,
		`{const: abc}`,
		`{enum: [1, 2]}`,
		`{enum: [1, 2.5]}`,
		`{enum: [1, null]}`,
		`{type: array, items: {const: 7}}`,
		`{enum: [2.5, 1]}`,
		`{enum: [1.0, 2.0]}`,
	)
	for i, want := range []string{"integer", "number", "boolean", "string", "integer", "number", "integer"} {
		assert.Equal(t, want, params[i].Type, i)
		assert.Empty(t, reports[i], i)
	}
	assert.Equal(t, "integer", params[7].Items.Type)
	assert.Empty(t, reports[7])
	assert.Equal(t, "number", params[8].Type, "an integer after a fraction is still a number")
	assert.Equal(t, "integer", params[9].Type, "a whole number written with a point is an integer")

	// Values with no one type are still reported.
	mixed, reports := inlineParams(t, "", `{enum: [1, a]}`, `{enum: [{a: 1}]}`, `{enum: [null]}`)
	for i, p := range mixed {
		assert.Equal(t, "string", p.Type, i)
		require.Len(t, reports[i], 1, i)
		assert.Contains(t, reports[i][0], "Could not infer", i)
	}
}

// TestInlineReportsConstOutsideEnum pins that a const its enum does not allow
// is reported, comparing numbers by value.
func TestInlineReportsConstOutsideEnum(t *testing.T) {
	params, reports := inlineParams(t, "",
		`{type: integer, const: 7, enum: [8]}`,
		`{type: array, items: {type: integer, const: 7, enum: [8]}}`,
		`{allOf: [{type: integer, const: 7}, {enum: [8]}]}`,
		`{type: integer, const: 7, enum: [7, 8]}`,
		`{type: number, const: 7, enum: [7.0]}`,
		`{type: number, const: -0.0, enum: [0]}`,
		`{type: array, items: {type: array, items: {type: number}, const: [7], enum: [[7.0]]}}`,
	)
	for i := range 3 {
		require.Len(t, reports[i], 1, i)
		assert.Contains(t, reports[i][0], "const", i)
	}
	assert.Equal(t, []any{7}, params[0].Enum)
	assert.Empty(t, reports[3])
	assert.Empty(t, reports[4])
	assert.Empty(t, reports[5], "negative zero is zero")
	assert.NotContains(t, strings.Join(reports[6], "\n"), "const that its enum does not allow")
}

// TestInlineBooleanSchemas pins that a schema admitting nothing is reported
// where it constrains the declaration, and is no alternative where it is one.
func TestInlineBooleanSchemas(t *testing.T) {
	const components = `components:
  schemas:
    "No": false
`
	params, reports := inlineParams(t, components,
		`{allOf: [{type: integer}, false]}`,
		`false`,
		`{type: array, items: false}`,
		`{type: array, prefixItems: [{type: integer}], items: false}`,
		`{$ref: "#/components/schemas/No"}`,
		`{type: integer, anyOf: [false, false]}`,
		`{anyOf: [false, {type: integer, minimum: 1}]}`,
		`{oneOf: [{$ref: "#/components/schemas/No"}, {type: integer, minimum: 1}]}`,
		`{allOf: [{type: integer}, true]}`,
	)
	for i := range 6 {
		require.NotEmpty(t, reports[i], i)
		assert.Contains(t, strings.Join(reports[i], "\n"), "which an OAS 2.0 inline declaration cannot say", i)
	}
	for i := 6; i < 9; i++ {
		assert.Empty(t, reports[i], i)
		assert.Equal(t, "integer", params[i].Type, i)
	}
	require.NotNil(t, params[6].Minimum)
	require.NotNil(t, params[7].Minimum)
}

// TestInlineKeepsTheTighterBound pins that where OAS 3.1 gives both an
// inclusive and an exclusive bound, the one that admits less is written.
func TestInlineKeepsTheTighterBound(t *testing.T) {
	params, _ := inlineParams(t, "",
		`{type: integer, maximum: 5, exclusiveMaximum: 10, minimum: 5, exclusiveMinimum: 1}`,
		`{type: integer, maximum: 10, exclusiveMaximum: 5, minimum: 1, exclusiveMinimum: 5}`,
		`{type: integer, maximum: 5, exclusiveMaximum: 5, minimum: 5, exclusiveMinimum: 5}`,
		`{type: array, items: {type: integer, maximum: 5, exclusiveMaximum: 10}}`,
	)
	for i, want := range []struct {
		max, min                   float64
		exclusiveMax, exclusiveMin bool
	}{{5, 5, false, false}, {5, 5, true, true}, {5, 5, true, true}} {
		assert.InDelta(t, want.max, *params[i].Maximum, 0, i)
		assert.InDelta(t, want.min, *params[i].Minimum, 0, i)
		assert.Equal(t, want.exclusiveMax, params[i].ExclusiveMaximum, i)
		assert.Equal(t, want.exclusiveMin, params[i].ExclusiveMinimum, i)
	}
	assert.InDelta(t, 5, *params[3].Items.Maximum, 0)
	assert.False(t, params[3].Items.ExclusiveMaximum)
}

// TestInlineMergeComparesValuesNotSpelling pins that members saying the same
// thing differently are no conflict, and members that differ still are.
func TestInlineMergeComparesValuesNotSpelling(t *testing.T) {
	params, reports := inlineParams(t, `components:
  schemas:
    Limited: {type: string, maxLength: 3}
`,
		`{allOf: [{type: integer, const: 7}, {const: 7.0}]}`,
		`{allOf: [{type: string, enum: [red, green]}, {enum: [green, red]}]}`,
		`{allOf: [{type: integer, enum: [1, 2]}, {enum: [2.0, 1.0]}]}`,
		`{allOf: [{type: integer, exclusiveMaximum: 5}, {exclusiveMaximum: 5.0}]}`,
		`{allOf: [{type: number, const: -0.0, enum: [0, -0.0]}, {const: 0, enum: [-0.0, 0]}]}`,
		// These do differ.
		`{allOf: [{type: integer, const: 7}, {const: 8}]}`,
		`{allOf: [{type: string, enum: [red, green]}, {enum: [red]}]}`,
		`{allOf: [{type: string, enum: [red]}, {enum: [red, green]}]}`,
		`{allOf: [{type: array, items: {type: string}}, {items: {type: integer}}]}`,
		// Element and tuple schemas that differ are never silently combined.
		`{allOf: [{type: array, items: {type: string}}, {items: {$ref: "#/components/schemas/Limited"}}]}`,
		`{allOf: [{type: array, prefixItems: [{type: string}], items: {type: string, maxLength: 3}}, {prefixItems: [{type: string}, {type: string}], items: {type: string, minLength: 1}}]}`,
	)
	for i := range 5 {
		assert.Empty(t, reports[i], i)
	}
	assert.Equal(t, []any{"red", "green"}, params[1].Enum, "the first spelling is kept")
	for i := 5; i < len(reports); i++ {
		require.Len(t, reports[i], 1, i)
		assert.Contains(t, reports[i][0], "more than once", i)
	}
}

// TestSameMembersIsLinear pins that two enums are not compared pair by pair,
// whether written alike, as two references to one component give, or not.
func TestSameMembersIsLinear(t *testing.T) {
	enum := make([]any, 2000)
	for i := range enum {
		enum[i] = i
	}
	reversed := slices.Clone(enum)
	slices.Reverse(reversed)

	for _, tc := range []struct {
		name  string
		other []any
		// perMember bounds the allocations. Comparing every pair takes
		// thousands, and building the two sets twice what one pass does.
		perMember int
	}{
		{"same order", enum, 6},
		{"reversed", reversed, 12},
	} {
		allocs := testing.AllocsPerRun(1, func() { assert.True(t, sameMembers(enum, tc.other), tc.name) })
		assert.Less(t, allocs, float64(tc.perMember*len(enum)), tc.name)
	}
	assert.False(t, sameMembers([]any{1, 2}, []any{3, 4}), "as many members, none shared")

	// Values with no key, which only a document built in Go holds.
	type pair struct{ A, B string }
	assert.False(t, sameMembers([]any{pair{"a b", "c"}}, []any{pair{"a", "b c"}}))
	first, second := 1, 2
	same, other := 1, 2
	assert.True(t, sameMembers([]any{&first, &second}, []any{&other, &same}), "equal values, reordered")
	assert.False(t, sameMembers([]any{&first}, []any{&second}))
	assert.False(t, sameMembers([]any{&first, &second}, []any{&other}))
	assert.False(t, sameMembers([]any{&other}, []any{&first, &second}))
	assert.False(t, sameMembers(enum, reversed[1:]))
	assert.False(t, sameMembers(enum[1:], reversed))
	assert.True(t, sameMembers([]any{1, 1.0, "a"}, []any{"a", 1}), "a repeated member adds nothing")
}

// TestInlineDeclarationReportsFlagsReadThroughARef checks that a nullable,
// writeOnly or deprecated of a component a parameter's or header's schema
// refers to, which the OAS 2.0 declaration read from it cannot hold, is
// reported once, at the place in the declaration the component stands for.
func TestInlineDeclarationReportsFlagsReadThroughARef(t *testing.T) {
	const (
		q = "paths./a.get.parameters[0].schema"
		h = "paths./a.get.responses.200.headers.X-A.schema"
	)
	tests := []struct {
		name string
		spec string
		want []string
	}{
		{
			name: "a parameter and a header, from OAS 3.0",
			spec: `openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /a:
    get:
      parameters: [{name: q, in: query, schema: {$ref: '#/components/schemas/Id'}}]
      responses:
        "200":
          description: ok
          headers: {X-A: {schema: {$ref: '#/components/schemas/Id'}}}
components:
  schemas:
    Id: {type: string, nullable: true, writeOnly: true, deprecated: true}
`,
			want: []string{
				q + " deprecated", q + " nullable", q + " writeOnly",
				h + " deprecated", h + " nullable", h + " writeOnly",
			},
		},
		{
			name: "a chain of two $refs, from OAS 3.0, which ignores what stands beside one",
			spec: `openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /a:
    get:
      parameters: [{name: q, in: query, schema: {$ref: '#/components/schemas/Alias'}}]
      responses: {"200": {description: ok}}
components:
  schemas:
    Alias: {$ref: '#/components/schemas/Id', deprecated: true}
    Id: {type: string, nullable: true, writeOnly: true}
`,
			want: []string{q + " nullable", q + " writeOnly"},
		},
		{
			name: "a chain of two $refs saying the same thing twice, from OAS 3.1",
			spec: `openapi: 3.1.0
info: {title: t, version: "1"}
paths:
  /a:
    get:
      parameters: [{name: q, in: query, schema: {$ref: '#/components/schemas/Alias', deprecated: true}}]
      responses:
        "200":
          description: ok
          headers: {X-A: {schema: {$ref: '#/components/schemas/Alias'}}}
components:
  schemas:
    Alias: {$ref: '#/components/schemas/Id', deprecated: true, writeOnly: true}
    Id: {type: string, writeOnly: true, deprecated: true}
`,
			want: []string{
				q + " deprecated", q + " writeOnly",
				h + " deprecated", h + " writeOnly",
			},
		},
		{
			name: "the items of an array component",
			spec: `openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /a:
    get:
      parameters: [{name: q, in: query, schema: {$ref: '#/components/schemas/Ids'}}]
      responses:
        "200":
          description: ok
          headers: {X-A: {schema: {$ref: '#/components/schemas/Refs'}}}
components:
  schemas:
    Ids: {type: array, items: {type: string, nullable: true}}
    Refs: {type: array, items: {$ref: '#/components/schemas/Id'}}
    Id: {type: string, writeOnly: true}
`,
			want: []string{q + ".items nullable", h + ".items writeOnly"},
		},
		{
			name: "elements that are references",
			spec: `openapi: 3.1.0
info: {title: t, version: "1"}
paths:
  /a:
    get:
      parameters: [{name: q, in: query, schema: {type: array, items: {$ref: '#/components/schemas/Id'}}}]
      responses:
        "200":
          description: ok
          headers: {X-A: {schema: {type: array, prefixItems: [{type: string}, {$ref: '#/components/schemas/Id'}]}}}
components:
  schemas:
    Id: {type: string, writeOnly: true}
`,
			want: []string{q + ".items writeOnly", h + ".prefixItems[1] writeOnly"},
		},
		{
			name: "members of a composition, whose elements are merged into the declaration",
			spec: `openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /a:
    get:
      parameters: [{name: q, in: query, schema: {allOf: [{$ref: '#/components/schemas/Ids'}]}}]
      responses:
        "200":
          description: ok
          headers: {X-A: {schema: {$ref: '#/components/schemas/Wrapped'}}}
components:
  schemas:
    Ids: {type: array, deprecated: true, items: {type: string, nullable: true}}
    Wrapped: {allOf: [{$ref: '#/components/schemas/Ids'}]}
`,
			want: []string{
				q + ".allOf[0] deprecated", q + ".allOf[0].items nullable",
				h + ".allOf[0] deprecated", h + ".allOf[0].items nullable",
			},
		},
		{
			name: "alternatives",
			spec: `openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /a:
    get:
      parameters: [{name: q, in: query, schema: {anyOf: [{$ref: '#/components/schemas/Id'}, {type: string, deprecated: true}]}}]
      responses: {"200": {description: ok}}
components:
  schemas:
    Id: {type: string, writeOnly: true}
`,
			want: []string{q + ".anyOf[0] writeOnly", q + ".anyOf[1] deprecated"},
		},
		{
			name: "array alternatives, of which the first is taken",
			spec: `openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /a:
    get:
      parameters: [{name: q, in: query, schema: {anyOf: [{type: array, items: {$ref: '#/components/schemas/Id'}}, {type: array, items: {type: integer}}]}}]
      responses: {"200": {description: ok}}
components:
  schemas:
    Id: {type: string, writeOnly: true}
`,
			want: []string{q + ".anyOf[0].items writeOnly"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var want []string
			for _, lost := range tt.want {
				path, keyword, _ := strings.Cut(lost, " ")
				want = append(want, path+"|warning|Schema uses '"+keyword+"' which is OAS 3.0+; dropped|OAS 2.0 declares the parameter or header without a schema, and x-nullable, x-write-only and x-deprecated do not describe the value there. Say it in the description if clients need it")
			}
			var got []string
			for _, issue := range convertSpec(t, tt.spec, "2.0").Issues {
				if strings.HasPrefix(issue.Path, "paths.") && strings.HasPrefix(issue.Message, "Schema uses") {
					got = append(got, fmt.Sprintf("%s|%s|%s|%s", issue.Path, strings.ToLower(fmt.Sprint(issue.Severity)), issue.Message, issue.Context))
				}
			}
			assert.Equal(t, want, got)
		})
	}
}

// TestInlineDeclarationReportsFlagsWhereItReadThem builds a declaration of a
// string, an array or an array of arrays whose innermost schema is deprecated,
// for each number of $refs in front of each part and each place its type can
// stand, and checks that the flag is reported once, at the schema that holds it.
func TestInlineDeclarationReportsFlagsWhereItReadThem(t *testing.T) {
	// part is a schema without its type, and where the innermost schema stands
	// under it.
	type part struct {
		schema *parser.Schema
		leaf   string
	}
	// Each way of giving a part its type. follow puts the $refs in front of a
	// schema.
	type typing struct {
		name string
		give func(p part, typ string, follow func(*parser.Schema) *parser.Schema) part
	}
	all := func(schemas ...*parser.Schema) *parser.Schema { return &parser.Schema{AllOf: schemas} }
	typings := []typing{
		{"on the part", func(p part, typ string, follow func(*parser.Schema) *parser.Schema) part {
			p.schema.Type = typ
			return part{follow(p.schema), p.leaf}
		}},
		{"on a later member of an allOf", func(p part, typ string, follow func(*parser.Schema) *parser.Schema) part {
			return part{all(follow(p.schema), &parser.Schema{Type: typ}), ".allOf[0]" + p.leaf}
		}},
		{"on an earlier member of an allOf, behind the same $refs", func(p part, typ string, follow func(*parser.Schema) *parser.Schema) part {
			return part{all(follow(&parser.Schema{Type: typ}), follow(p.schema)), ".allOf[1]" + p.leaf}
		}},
		{"on the schema holding the allOf", func(p part, typ string, follow func(*parser.Schema) *parser.Schema) part {
			return part{&parser.Schema{Type: typ, AllOf: []*parser.Schema{follow(p.schema)}}, ".allOf[0]" + p.leaf}
		}},
		{"above two nested allOfs", func(p part, typ string, follow func(*parser.Schema) *parser.Schema) part {
			return part{&parser.Schema{Type: typ, AllOf: []*parser.Schema{all(follow(p.schema))}}, ".allOf[0].allOf[0]" + p.leaf}
		}},
		{"on the schema holding an anyOf of one", func(p part, typ string, follow func(*parser.Schema) *parser.Schema) part {
			return part{&parser.Schema{Type: typ, AnyOf: []*parser.Schema{follow(p.schema)}}, ".anyOf[0]" + p.leaf}
		}},
		{"beside the $ref", func(p part, typ string, follow func(*parser.Schema) *parser.Schema) part {
			target := follow(p.schema)
			if target.Ref == "" {
				p.schema.Type = typ
				return p
			}
			return part{&parser.Schema{Ref: target.Ref, Type: typ}, p.leaf}
		}},
	}
	// Each keyword an array holds its elements under.
	holdings := []struct {
		at   string
		hold func(*parser.Schema) *parser.Schema
		held func(*parser.Schema) any
	}{
		{
			".items",
			func(s *parser.Schema) *parser.Schema { return &parser.Schema{Items: s} },
			func(s *parser.Schema) any { return s.Items },
		},
		{
			".items[1]",
			func(s *parser.Schema) *parser.Schema {
				return &parser.Schema{Items: []*parser.Schema{{Type: "integer"}, s}}
			},
			func(s *parser.Schema) any { return s.Items.([]*parser.Schema)[1] },
		},
		{
			".prefixItems[1]",
			func(s *parser.Schema) *parser.Schema {
				return &parser.Schema{PrefixItems: []*parser.Schema{{Type: "integer"}, s}}
			},
			func(s *parser.Schema) any { return s.PrefixItems[1] },
		},
	}
	type combination struct{ typing, holding, refs, depth int }
	combinations := make([]combination, 0, 9*len(typings)*len(holdings))
	for typing := range typings {
		for holding := range holdings {
			for refs := range 3 {
				for depth := range 3 {
					combinations = append(combinations, combination{typing, holding, refs, depth})
				}
			}
		}
	}
	for _, tt := range combinations {
		typing, holding, refs, depth := typings[tt.typing], holdings[tt.holding], tt.refs, tt.depth
		t.Run(fmt.Sprintf("type %s, %d $refs, flag under %d of %s", typing.name, refs, depth, holding.at), func(t *testing.T) {
			schemas := map[string]*parser.Schema{}
			follow := func(s *parser.Schema) *parser.Schema {
				for range refs {
					name := fmt.Sprintf("S%d", len(schemas))
					schemas[name] = s
					s = &parser.Schema{Ref: "#/components/schemas/" + name}
				}
				return s
			}
			p := typing.give(part{&parser.Schema{Deprecated: true}, ""}, "string", follow)
			for range depth {
				p = typing.give(part{holding.hold(p.schema), holding.at + p.leaf}, "array", follow)
			}

			c := newConverter()
			c.sourceSchemas = schemas
			result := &ConversionResult{SourceVersion: "3.1.0", SourceOASVersion: parser.OASVersion310}
			declared := c.inlineSchema(p.schema, "Parameter", result, docpath.RouteOf("p"))

			for range depth {
				require.Equal(t, "array", declared.Type)
				declared, _ = holding.held(declared).(*parser.Schema)
				require.NotNil(t, declared)
			}
			assert.Equal(t, "string", declared.Type)
			assert.Equal(t, []string{"p.schema" + p.leaf}, issuePathsWith(result.Issues, "Schema uses 'deprecated'"))
		})
	}
}

// TestInlineDeclarationReadsElementsOnce checks that the elements of a merged
// array are not read again by the schema it is merged into, which would spend
// the steps one declaration may take on arrays nested this deep.
func TestInlineDeclarationReadsElementsOnce(t *testing.T) {
	for name, hold := range map[string]func(*parser.Schema) *parser.Schema{
		"items": func(s *parser.Schema) *parser.Schema { return &parser.Schema{Type: "array", Items: s} },
		"prefixItems": func(s *parser.Schema) *parser.Schema {
			return &parser.Schema{Type: "array", PrefixItems: []*parser.Schema{s}}
		},
	} {
		t.Run(name, func(t *testing.T) {
			schema := &parser.Schema{Type: "string"}
			for range 100 {
				schema = &parser.Schema{AllOf: []*parser.Schema{hold(schema)}}
			}
			result := &ConversionResult{}
			newConverter().inlineSchema(schema, "Parameter", result, docpath.RouteOf("p"))
			assert.Empty(t, result.Issues)
		})
	}
}

// TestInlineDeclarationReportsNoFlagItDidNotRead checks that a flag of a
// component is not reported where the declaration took no value from it.
func TestInlineDeclarationReportsNoFlagItDidNotRead(t *testing.T) {
	result := convertSpec(t, `openapi: 3.1.0
info: {title: t, version: "1"}
paths:
  /a:
    get:
      parameters:
        - {name: alternative, in: query, schema: {anyOf: [{type: integer}, {$ref: '#/components/schemas/F'}]}}
        - {name: typed, in: query, schema: {type: integer, anyOf: [{$ref: '#/components/schemas/F'}, {type: integer}]}}
        - {name: nothing, in: query, schema: {anyOf: [{type: string}, {$ref: '#/components/schemas/Null'}]}}
        - {name: unused, in: query, schema: {$ref: '#/components/schemas/NotAnArray'}}
        - {name: conflicttype, in: query, schema: {allOf: [{type: string}, {$ref: '#/components/schemas/Fs'}]}}
        - {name: conflict, in: query, schema: {allOf: [{type: array, items: {type: integer}}, {$ref: '#/components/schemas/Fs'}]}}
      responses: {"200": {description: ok}}
components:
  schemas:
    F: {type: string, deprecated: true}
    "Null": {type: "null", deprecated: true}
    NotAnArray: {type: string, items: {$ref: '#/components/schemas/F'}}
    Fs: {type: array, items: {$ref: '#/components/schemas/F'}}
`, "2.0")
	assert.Empty(t, issuePathsWith(result.Issues, "Schema uses"))
}
