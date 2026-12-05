package converter

import (
	"fmt"
	"strings"
	"testing"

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
			assert.Contains(t, reports("missing")[0], "#/components/schemas/Absent")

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
			&ConversionResult{}, "p")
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
		declared := c.inlineSchema(schema, "Parameter", &ConversionResult{}, "p")
		assert.Equal(t, "array", declared.Type)
	}
	assert.Same(t, element, array.Items)
	assert.Same(t, element, tuple.PrefixItems[0])
	assert.Len(t, composed.AllOf, 1)
	assert.Nil(t, composed.Type)

	body := c.convertOAS3ParameterToOAS2(&parser.Parameter{Name: "b", In: "body", Schema: element},
		&ConversionResult{}, "p")
	assert.NotEmpty(t, body.Schema.Ref)
}

// TestInlineSchemaKeepsPositionOfUnreadElement pins that an element that cannot
// be read holds its position in a tuple, so a later one does not take its place.
func TestInlineSchemaKeepsPositionOfUnreadElement(t *testing.T) {
	array := &parser.Schema{Type: "array"}
	array.PrefixItems = []*parser.Schema{array, {Type: "integer"}}

	declared := newConverter().inlineSchema(array, "Parameter", &ConversionResult{}, "p")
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

// TestInlineReportsKeywordsBesideRef pins that what OAS 3.1 applies beside a
// $ref is reported when OAS 2.0 cannot carry it, and what 3.0 ignores is not.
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
	for version, want := range map[string]int{"3.0.3": 0, "3.1.0": 1} {
		result := convertSpec(t, fmt.Sprintf(source, version), "2.0")
		assert.Len(t, reportsAt(result, "paths./a.get.parameters[0].schema"), want, version)
		assert.Len(t, reportsAt(result, "components.schemas.Holder.properties.ids"), want, version)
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
