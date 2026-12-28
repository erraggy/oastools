package differ

import (
	"strings"
	"testing"

	"github.com/erraggy/oastools/parser"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// schemasOf parses component schemas written as a YAML mapping.
func schemasOf(t *testing.T, version, schemas string) *refDoc {
	t.Helper()
	parsed, err := parser.New().ParseBytes([]byte(`
openapi: ` + version + `
info: {title: T, version: "1"}
paths: {}
components:
  schemas: ` + schemas))
	require.NoError(t, err)
	doc := newRefDoc(*parsed)
	return &doc
}

func TestDisjoint(t *testing.T) {
	for _, tt := range []struct {
		name string
		a, b string
		want bool
	}{
		{"two types", `{type: string}`, `{type: integer}`, true},
		{"one type", `{type: string}`, `{type: string}`, false},
		{"an integer is a number", `{type: integer}`, `{type: number}`, false},
		{"a boolean is not a number", `{type: boolean}`, `{type: number}`, true},
		{"an array is not an object", `{type: array}`, `{type: object}`, true},
		{"lists of types that share one", `{type: [string, "null"]}`, `{type: [integer, "null"]}`, false},
		{"lists of types", `{type: [string, "null"]}`, `{type: [integer, boolean]}`, true},
		{"null and an object", `{type: "null"}`, `{type: object}`, true},
		{"null and a nullable object", `{type: "null"}`, `{type: object, nullable: true}`, false},
		{"a type nobody knows", `{type: file}`, `{type: object}`, false},
		{"no type", `{}`, `{type: object}`, false},
		{"nothing", `false`, `{}`, true},
		{"anything", `true`, `{type: string}`, false},

		{"two enums", `{enum: [a, b]}`, `{enum: [c]}`, true},
		{"enums that share a value", `{enum: [a, 1]}`, `{enum: [1.0, c]}`, false},
		{"two consts", `{const: a}`, `{const: b}`, true},
		{"nullable enums", `{enum: [a], nullable: true}`, `{enum: [b], nullable: true}`, false},
		{"one nullable enum", `{enum: [a], nullable: true}`, `{enum: [b]}`, true},
		{"a const of another type", `{const: a}`, `{type: integer}`, true},
		{"a const of the type", `{const: 1}`, `{type: integer}`, false},
		{"a const list", `{const: [1]}`, `{type: object}`, true},
		{"a const object", `{const: {k: 1}}`, `{type: object}`, false},
		{"a const bool", `{const: true}`, `{type: string}`, true},
		{"a null in an enum", `{enum: [null, 1]}`, `{type: "null"}`, false},

		{"a property that tells them apart", `{type: object, required: [k], properties: {k: {const: a}}}`, `{type: object, required: [k], properties: {k: {const: b}}}`, true},
		{"one that only one requires", `{type: object, required: [k], properties: {k: {const: a}}}`, `{type: object, properties: {k: {const: b}}}`, true},
		{"one that neither requires", `{type: object, properties: {k: {const: a}}}`, `{type: object, properties: {k: {const: b}}}`, false},
		{"one that can be left out of responses", `{type: object, required: [k], properties: {k: {writeOnly: true, const: a}}}`, `{type: object, properties: {k: {const: b}}}`, false},
		{"one that an allOf entry says can be left out of responses", `{type: object, required: [k], allOf: [{properties: {k: {writeOnly: true, const: a}}}]}`, `{type: object, properties: {k: {const: b}}}`, false},
		{"one that only the first allOf entry says can be", `{type: object, required: [k], allOf: [{properties: {k: {writeOnly: true}}}, {properties: {k: {const: a}}}]}`, `{type: object, properties: {k: {const: b}}}`, false},
		{"one that a schema beside a $ref says can be", `{$ref: "#/components/schemas/WriteOnly", type: object, required: [k]}`, `{type: object, properties: {k: {const: b}}}`, false},
		{"one that an anyOf entry says can be", `{type: object, required: [k], properties: {k: {const: a}}, anyOf: [{properties: {k: {writeOnly: true}}}]}`, `{type: object, properties: {k: {const: b}}}`, false},
		{"one beside another that can be", `{type: object, required: [k, o], properties: {k: {const: a}, o: {writeOnly: true}}}`, `{type: object, properties: {k: {const: b}}}`, true},
		// From OAS 3.1 a readOnly property is required of a request as any other is.
		{"one that is readOnly", `{type: object, required: [k], properties: {k: {readOnly: true, const: a}}}`, `{type: object, properties: {k: {const: b}}}`, true},
		{"one that a schema that is not there may say so of", `{type: object, required: [k], properties: {k: {const: a}}, anyOf: [{$ref: "#/components/schemas/Gone"}]}`, `{type: object, properties: {k: {const: b}}}`, false},
		{"one only objects have to have", `{required: [k], properties: {k: {const: a}}}`, `{properties: {k: {const: b}}}`, false},
		{"one that one side has no type for", `{required: [k], properties: {k: {const: a}}}`, `{type: object, properties: {k: {const: b}}}`, true},
		{"one with overlapping values", `{type: object, required: [k], properties: {k: {type: string}}}`, `{type: object, required: [k], properties: {k: {const: b}}}`, false},
		{"one the other refuses", `{type: object, required: [k]}`, `{type: object, properties: {o: {}}, additionalProperties: false}`, true},
		{"one the other defines", `{type: object, required: [k]}`, `{type: object, properties: {k: {}}, additionalProperties: false}`, false},
		{"one a pattern of the other can take", `{type: object, required: [k]}`, `{type: object, patternProperties: {"^[k]": {}}, additionalProperties: false}`, false},
		{"one a pattern of the other takes", `{type: object, required: [k]}`, `{type: object, patternProperties: {k: {}}, additionalProperties: false}`, false},
		{"one no pattern of the other takes", `{type: object, required: [k]}`, `{type: object, patternProperties: {"^x-": {}}, additionalProperties: false}`, true},
		{"one the other takes as anything else", `{type: object, required: [k]}`, `{type: object, additionalProperties: {type: string}}`, false},
		{"a property of a property", `{type: object, required: [m], properties: {m: {type: object, required: [k], properties: {k: {const: a}}}}}`,
			`{type: object, required: [m], properties: {m: {type: object, required: [k], properties: {k: {const: b}}}}}`, true},

		{"a component", `{$ref: "#/components/schemas/Text"}`, `{type: integer}`, true},
		{"a component that is not there", `{$ref: "#/components/schemas/Gone"}`, `{type: integer}`, false},
		{"beside a $ref", `{$ref: "#/components/schemas/Any", type: string}`, `{type: integer}`, true},
		{"an allOf entry", `{allOf: [{}, {$ref: "#/components/schemas/Text"}]}`, `{type: integer}`, true},
		{"the parts of an allOf", `{allOf: [{type: object, required: [k]}, {properties: {k: {const: a}}}]}`, `{type: object, properties: {k: {const: b}}}`, true},
		{"schemas that contain themselves", `{$ref: "#/components/schemas/LoopA"}`, `{$ref: "#/components/schemas/LoopB"}`, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			doc := schemasOf(t, "3.1.0", `
    A: `+tt.a+`
    B: `+tt.b+`
    Text: {type: string}
    Any: {title: t}
    WriteOnly: {properties: {k: {writeOnly: true, const: a}}}
    LoopA: {type: object, required: [n], properties: {n: {$ref: "#/components/schemas/LoopA"}}, allOf: [{$ref: "#/components/schemas/LoopA"}]}
    LoopB: {type: object, required: [n], properties: {n: {$ref: "#/components/schemas/LoopB"}}}
`)
			work := maxEntryWork
			assert.Equal(t, tt.want, doc.disjoint(doc.schemas["A"], doc.schemas["B"], 0, &work))
			assert.Equal(t, tt.want, doc.disjoint(doc.schemas["B"], doc.schemas["A"], 0, &work), "the other way round")
		})
	}

	// Before OAS 3.1 what is written beside a $ref is ignored.
	doc := schemasOf(t, "3.0.3", `
    A: {$ref: "#/components/schemas/Any", type: string}
    B: {type: integer}
    Any: {title: t}
`)
	work := maxEntryWork
	assert.False(t, doc.disjoint(doc.schemas["A"], doc.schemas["B"], 0, &work))

	// Before OAS 3.1 a required readOnly property can be left out of a request.
	doc = schemasOf(t, "3.0.3", `
    A: {type: object, required: [k], properties: {k: {readOnly: true, const: a}}}
    B: {type: object, properties: {k: {const: b}}}
`)
	work = maxEntryWork
	assert.False(t, doc.disjoint(doc.schemas["A"], doc.schemas["B"], 0, &work))
}

// Telling entries apart costs at most so much, whatever a document holds. Entries
// it stops at are taken to overlap.
func TestOverlapsIsBounded(t *testing.T) {
	entries := func(count, values int) []*parser.Schema {
		out := make([]*parser.Schema, count)
		for i := range out {
			enum := make([]any, values)
			for j := range enum {
				enum[j] = i*values + j
			}
			out[i] = &parser.Schema{Enum: enum}
		}
		return out
	}
	loop := &parser.Schema{Type: "object", Required: []string{"n"}}
	loop.Properties = map[string]*parser.Schema{"n": loop}
	doc, work := &refDoc{}, maxEntryWork
	assert.False(t, doc.disjoint(loop, loop, 0, &work))
	assert.Greater(t, work, maxEntryWork/2, "a schema that contains itself is not read until the work is used up")
	assert.False(t, doc.overlaps(entries(2, 200), 1))
	assert.True(t, doc.overlaps(entries(2, 300), 1), "many values")
	assert.False(t, doc.overlaps(entries(600, 1), 599))
	assert.True(t, doc.overlaps(entries(3000, 1), 2999), "many entries")

	nested := func(value int) *parser.Schema {
		schema := &parser.Schema{Type: "object", Properties: map[string]*parser.Schema{}}
		for range 4 {
			outer := &parser.Schema{Type: "object", Properties: map[string]*parser.Schema{}}
			for i := range 30 {
				name := string(rune('a' + i))
				outer.Properties[name] = schema
				outer.Required = append(outer.Required, name)
			}
			schema = outer
		}
		return &parser.Schema{AllOf: []*parser.Schema{schema, {Properties: map[string]*parser.Schema{"z": {Const: value}}}}}
	}
	assert.Less(t, testing.AllocsPerRun(1, func() { assert.True(t, doc.overlaps([]*parser.Schema{nested(1), nested(2)}, 0)) }), 2000.0)
}

// A value two entries of a oneOf accept is refused. Where they may share one, a
// change that accepts more of an entry can refuse a request, and one that accepts
// less can let through a response.
func TestDiffOneOfEntriesThatOverlap(t *testing.T) {
	const info, warning, breaks = "info", "warning", "error"
	for _, tt := range []struct {
		name           string
		source, target string
		change         string
		sent, received string
	}{
		{"overlapping entry added", `{oneOf: [{type: integer}]}`, `{oneOf: [{type: integer}, {type: number}]}`, "added S.oneOf[1]", breaks, breaks},
		{"overlapping entry removed", `{oneOf: [{type: integer}, {type: number}]}`, `{oneOf: [{type: integer}]}`, "removed S.oneOf[1]", breaks, breaks},
		{"exclusive entry added", `{oneOf: [{type: integer}]}`, `{oneOf: [{type: integer}, {type: string}]}`, "added S.oneOf[1]", warning, breaks},
		{"exclusive entry removed", `{oneOf: [{type: integer}, {type: string}]}`, `{oneOf: [{type: integer}]}`, "removed S.oneOf[1]", breaks, warning},
		{"objects told apart by a const", `{oneOf: [{$ref: "#/components/schemas/Card"}]}`, `{oneOf: [{$ref: "#/components/schemas/Card"}, {$ref: "#/components/schemas/Bank"}]}`,
			"added S.oneOf[1]", warning, breaks},
		{"objects that are not told apart", `{oneOf: [{$ref: "#/components/schemas/Card"}]}`, `{oneOf: [{$ref: "#/components/schemas/Card"}, {$ref: "#/components/schemas/Open"}]}`,
			"added S.oneOf[1]", breaks, breaks},
		{"the first entries, overlapping", `{title: t}`, `{title: t, oneOf: [{type: number}]}`, "added S.oneOf[0]", breaks, warning},
		{"the last entries, overlapping", `{title: t, oneOf: [{type: number}]}`, `{title: t}`, "removed S.oneOf[0]", warning, breaks},
		{"anyOf", `{anyOf: [{type: integer}]}`, `{anyOf: [{type: integer}, {type: number}]}`, "added S.anyOf[1]", info, breaks},

		{"entry widened into another", `{oneOf: [{type: integer}, {title: t}]}`, `{oneOf: [{type: number}, {title: t}]}`, "modified S.oneOf[0].type", breaks, breaks},
		{"entry narrowed out of another", `{oneOf: [{enum: [a, b]}, {enum: [b, c]}]}`, `{oneOf: [{enum: [a]}, {enum: [b, c]}]}`, "removed S.oneOf[0].enum", breaks, breaks},
		{"entry widened onto another", `{oneOf: [{enum: [a]}, {enum: [b, c]}]}`, `{oneOf: [{enum: [a, b]}, {enum: [b, c]}]}`, "added S.oneOf[0].enum", breaks, breaks},
		{"entry widened apart from the others", `{oneOf: [{enum: [a]}, {enum: [c]}]}`, `{oneOf: [{enum: [a, b]}, {enum: [c]}]}`, "added S.oneOf[0].enum", info, breaks},
		{"the only entry widened", `{oneOf: [{enum: [a]}]}`, `{oneOf: [{enum: [a, b]}]}`, "added S.oneOf[0].enum", info, breaks},
		{"anyOf entry widened", `{anyOf: [{enum: [a]}, {type: string}]}`, `{anyOf: [{enum: [a, b]}, {type: string}]}`, "added S.anyOf[0].enum", info, breaks},
		{"the last entries, overlapping each other", `{title: t, oneOf: [{type: integer}, {type: number}]}`, `{title: t}`, "removed S.oneOf[1]", warning, breaks},
		{"the first entries, overlapping each other", `{title: t}`, `{title: t, oneOf: [{type: integer}, {type: number}]}`, "added S.oneOf[1]", breaks, warning},
		{"beside one $ref, enum removed", `{oneOf: [{$ref: "#/components/schemas/Plain", enum: [a]}, {title: t}]}`, `{oneOf: [{$ref: "#/components/schemas/Plain"}, {title: t}]}`,
			"removed S.oneOf[0].enum", breaks, breaks},
		{"beside one $ref, enum added", `{oneOf: [{$ref: "#/components/schemas/Plain"}, {title: t}]}`, `{oneOf: [{$ref: "#/components/schemas/Plain", enum: [a]}, {title: t}]}`,
			"added S.oneOf[0].enum", breaks, breaks},
		{"exclusive entry widened under an if", `{if: {oneOf: [{enum: [a]}, {type: integer}]}}`, `{if: {oneOf: [{enum: [a, b]}, {type: integer}]}}`, "added S.if.oneOf[0].enum", breaks, breaks},
		{"inside a $ref that is alike but for what is beside it", `{oneOf: [{$ref: "#/components/schemas/Plain", enum: [a]}, {title: t}]}`, `{oneOf: [{$ref: "#/components/schemas/Plain", enum: [a, b]}, {title: t}]}`,
			"added S.oneOf[0].enum", breaks, breaks},

		{"contains widened under maxContains", `{contains: {enum: [a]}, maxContains: 1}`, `{contains: {enum: [a, b]}, maxContains: 1}`, "added S.contains.enum", breaks, breaks},
		{"contains narrowed under maxContains", `{contains: {enum: [a, b]}, maxContains: 1}`, `{contains: {enum: [a]}, maxContains: 1}`, "removed S.contains.enum", breaks, breaks},
		{"contains widened", `{contains: {enum: [a]}}`, `{contains: {enum: [a, b]}}`, "added S.contains.enum", info, breaks},
		{"contains widened as maxContains is added", `{contains: {enum: [a]}}`, `{contains: {enum: [a, b]}, maxContains: 1}`, "added S.contains.enum", breaks, breaks},
		{"contains widened as maxContains is removed", `{contains: {enum: [a]}, maxContains: 1}`, `{contains: {enum: [a, b]}}`, "added S.contains.enum", breaks, breaks},
		{"contains and maxContains added", `{type: array}`, `{type: array, contains: {type: string}, maxContains: 1}`, "added S.contains", breaks, info},
		{"property names after contains", `{contains: {}, maxContains: 1, dependentSchemas: {k: {enum: [a]}}}`, `{contains: {}, maxContains: 1, dependentSchemas: {k: {enum: [a, b]}}}`, "added S.dependentSchemas.k.enum", info, breaks},

		{"component widened, in an overlapping entry", `{enum: [a]}`, `{enum: [a, b]}`, "added One.enum", breaks, breaks},
		{"component narrowed, in an overlapping entry", `{enum: [a, b]}`, `{enum: [a]}`, "removed One.enum", breaks, breaks},
		{"component widened, in an exclusive entry", `{enum: [a]}`, `{enum: [a, b]}`, "added Two.enum", info, breaks},
		{"component widened, under a counted contains", `{enum: [a]}`, `{enum: [a, b]}`, "added Three.enum", breaks, breaks},
		{"component widened, under a contains", `{enum: [a]}`, `{enum: [a, b]}`, "added Four.enum", info, breaks},
	} {
		t.Run(tt.name, func(t *testing.T) {
			doc := func(schema, use string) string {
				const kinds = `
    Card: {type: object, required: [kind], properties: {kind: {const: card}, number: {type: string}}}
    Bank: {type: object, required: [kind], properties: {kind: {const: bank}, iban: {type: string}}}
    Open: {type: object}
    Plain: {title: t}
`
				changed, _, _ := cutChange(tt.change)
				if changed == "S" {
					return useDoc(schema, use) + kinds[1:]
				}
				entry := func(name string) string {
					if name == changed {
						return schema
					}
					return `{title: ` + name + `}`
				}
				return useDoc(`{properties: {a: {oneOf: [{$ref: "#/components/schemas/One"}, {type: string}]}, b: {oneOf: [{$ref: "#/components/schemas/Two"}, {type: integer}]},
      c: {contains: {$ref: "#/components/schemas/Three"}, maxContains: 1}, d: {contains: {$ref: "#/components/schemas/Four"}}}}`, use) + `    One: ` + entry("One") + `
    Two: ` + entry("Two") + `
    Three: ` + entry("Three") + `
    Four: ` + entry("Four") + "\n"
			}
			_, how, path := cutChange(tt.change)
			for use, want := range map[string]string{"sent": tt.sent, "received": tt.received} {
				assert.Contains(t, gradedSummaries(diffCaseSpecs(t, doc(tt.source, use), doc(tt.target, use))),
					want+" "+how+" document.components.schemas."+path, use)
			}
		})
	}
}

// cutChange splits "added S.enum" into the component, the change and the path.
func cutChange(change string) (component, how, path string) {
	how, path, _ = strings.Cut(change, " ")
	component, _, _ = strings.Cut(path, ".")
	return component, how, path
}

func TestNamedTypes(t *testing.T) {
	assert.Equal(t, anyType, namedTypes(nil))
	assert.Equal(t, anyType, namedTypes([]any{}))
	assert.Equal(t, anyType, namedTypes([]any{"string", "other"}))
	assert.Equal(t, stringType|nullType, namedTypes([]any{"string", "null"}))
	assert.Equal(t, integerType|fractionType, namedTypes("number"))
}

func TestDiffOneOfInWebhook(t *testing.T) {
	doc := func(entries string) string {
		return `
openapi: 3.1.0
info: {title: T, version: "1"}
webhooks:
  w:
    post:
      requestBody: {content: {a/b: {schema: {oneOf: ` + entries + `}}}}
      responses: {"200": {description: ok, content: {a/b: {schema: {oneOf: ` + entries + `}}}}}
`
	}
	const body, answer = "document.webhooks.w.post.requestBody.content.a/b.schema.oneOf[1]", "document.webhooks.w.post.responses[200].content.a/b.schema.oneOf[1]"
	assert.Equal(t, []string{"warning removed " + body, "error removed " + answer},
		gradedSummaries(diffCaseSpecs(t, doc(`[{type: integer}, {type: string}]`), doc(`[{type: integer}]`))))
	assert.Equal(t, []string{"error removed " + body, "error removed " + answer},
		gradedSummaries(diffCaseSpecs(t, doc(`[{type: integer}, {type: number}]`), doc(`[{type: integer}]`))))
}

// Which entries overlap does not depend on the order of the maps read for it.
func TestDiffOneOfIsDeterministic(t *testing.T) {
	doc := func(values string) parser.ParseResult {
		return parseCase(t, useDoc(`{oneOf: [{$ref: "#/components/schemas/A"}, {$ref: "#/components/schemas/B"}, {$ref: "#/components/schemas/C"}]}`, "sent")+`
    A: {type: object, required: [k, l, m], properties: {k: {const: a}, l: {enum: [`+values+`]}, m: {}}}
    B: {type: object, required: [m, k, l], properties: {k: {const: b}, l: {enum: [`+values+`]}, m: {}}}
    C: {type: object, required: [l, m], properties: {k: {const: b}, l: {enum: [`+values+`]}, m: {}}}
`)
	}
	d := New()
	d.Mode = ModeBreaking
	for range 50 {
		result, err := d.DiffParsed(doc("x"), doc("x, y"))
		require.NoError(t, err)
		require.Equal(t, []string{
			"info added document.components.schemas.A.properties.l.enum",
			"error added document.components.schemas.B.properties.l.enum",
			"error added document.components.schemas.C.properties.l.enum",
		}, gradedSummaries(result))
	}
}
