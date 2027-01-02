package differ

import (
	"fmt"
	"math"
	"reflect"
	"strings"
	"testing"

	"github.com/erraggy/oastools/internal/docpath"
	"github.com/erraggy/oastools/parser"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// useDoc is a document whose component S is the given schema, used the ways named.
func useDoc(schema string, uses ...string) string {
	paths := map[string]string{
		"sent": `
  /send:
    post:
      requestBody: {content: {application/json: {schema: {$ref: "#/components/schemas/S"}}}}
      responses: {"204": {description: ok}}`,
		"received": `
  /receive:
    get:
      responses: {"200": {description: ok, content: {application/json: {schema: {$ref: "#/components/schemas/S"}}}}}`,
	}
	doc := `
openapi: 3.1.0
info: {title: T, version: "1"}
paths:
  /other: {get: {responses: {"204": {description: ok}}}}`
	for _, use := range uses {
		doc += paths[use]
	}
	return doc + `
components:
  schemas:
    S: ` + schema + "\n"
}

// Every schema rule, for a schema the client sends, one it receives, and one that
// is both or that nothing uses. deep_dive.md states this table.
func TestDiffGradesByDirection(t *testing.T) {
	const info, warning, breaks = "info", "warning", "error"
	tests := []struct {
		name                 string
		source, target       string
		change               string
		sent, received, both string
	}{
		{"type changed", `{type: string}`, `{type: integer}`, "modified .type", breaks, breaks, breaks},
		{"type widened", `{type: integer}`, `{type: number}`, "modified .type", warning, breaks, breaks},
		{"type narrowed", `{type: number}`, `{type: integer}`, "modified .type", breaks, warning, breaks},
		{"null added to type", `{type: string}`, `{type: [string, "null"]}`, "modified .type", warning, breaks, breaks},
		{"null removed from type", `{type: [string, "null"]}`, `{type: string}`, "modified .type", breaks, warning, breaks},
		{"type added", `{}`, `{type: string}`, "modified .type", breaks, warning, breaks},
		{"type removed", `{type: string}`, `{}`, "modified .type", warning, breaks, breaks},
		{"format changed", `{format: date}`, `{format: uuid}`, "modified .format", breaks, breaks, breaks},
		{"format added", `{type: string}`, `{type: string, format: uuid}`, "modified .format", breaks, warning, breaks},
		{"format removed", `{type: string, format: uuid}`, `{type: string}`, "modified .format", warning, breaks, breaks},
		{"format widened", `{format: int32}`, `{format: int64}`, "modified .format", warning, breaks, breaks},
		{"format narrowed", `{format: double}`, `{format: float}`, "modified .format", breaks, warning, breaks},
		{"format that asks nothing added", `{type: string}`, `{type: string, format: password}`, "modified .format", warning, warning, warning},
		{"format for one that asks nothing", `{format: uuid}`, `{format: password}`, "modified .format", warning, breaks, breaks},

		{"nullable added", `{nullable: false}`, `{nullable: true}`, "modified .nullable", warning, breaks, breaks},
		{"nullable removed", `{nullable: true}`, `{nullable: false}`, "modified .nullable", breaks, warning, breaks},

		{"required added", `{required: [a]}`, `{required: [a, b]}`, "added .required[b]", breaks, info, breaks},
		{"required removed", `{required: [a, b]}`, `{required: [a]}`, "removed .required[b]", info, breaks, breaks},

		{"optional property added", `{properties: {a: {}}}`, `{properties: {a: {}, b: {type: string}}}`, "added .properties.b", info, info, info},
		{"optional property added beside additionalProperties: true", `{additionalProperties: true, properties: {a: {}}}`, `{additionalProperties: true, properties: {a: {}, b: {type: string}}}`,
			"added .properties.b", breaks, info, breaks},
		{"property added to a closed object", `{additionalProperties: false, properties: {a: {}}}`, `{additionalProperties: false, properties: {a: {}, b: {type: string}}}`,
			"added .properties.b", info, breaks, breaks},
		{"property defined that was required", `{required: [b], properties: {a: {}}}`, `{required: [b], properties: {a: {}, b: {type: string}}}`,
			"added .properties.b", breaks, info, breaks},
		{"optional property removed", `{properties: {a: {}, b: {type: string}}}`, `{properties: {a: {}}}`, "removed .properties.b", warning, warning, warning},
		{"optional property removed beside additionalProperties: true", `{additionalProperties: true, properties: {a: {}, b: {type: string}}}`, `{additionalProperties: true, properties: {a: {}}}`,
			"removed .properties.b", warning, breaks, breaks},
		{"required property removed", `{required: [b], properties: {a: {}, b: {type: string}}}`, `{required: [b], properties: {a: {}}}`,
			"removed .properties.b", warning, breaks, breaks},
		{"property removed from a closed object", `{additionalProperties: false, properties: {a: {}, b: {type: string}}}`, `{additionalProperties: false, properties: {a: {}}}`,
			"removed .properties.b", breaks, warning, breaks},

		{"enum value added", `{enum: [a]}`, `{enum: [a, b]}`, "added .enum", info, breaks, breaks},
		{"enum value removed", `{enum: [a, b]}`, `{enum: [a]}`, "removed .enum", breaks, info, breaks},
		{"enum added", `{type: string}`, `{type: string, enum: [a]}`, "added .enum", breaks, info, breaks},
		{"enum removed", `{type: string, enum: [a]}`, `{type: string}`, "removed .enum", info, breaks, breaks},
		{"enum of no value added", `{type: string}`, `{type: string, enum: []}`, "added .enum", breaks, info, breaks},
		{"enum of no value removed", `{type: string, enum: []}`, `{type: string}`, "removed .enum", info, breaks, breaks},
		{"last enum value removed", `{enum: [a]}`, `{enum: []}`, "removed .enum", breaks, info, breaks},
		{"first enum value added", `{enum: []}`, `{enum: [a]}`, "added .enum", info, breaks, breaks},
		{"const added", `{type: string}`, `{type: string, const: a}`, "added .const", breaks, info, breaks},
		{"const removed", `{type: string, const: a}`, `{type: string}`, "removed .const", info, breaks, breaks},
		{"const changed", `{const: a}`, `{const: b}`, "modified .const", breaks, breaks, breaks},
		{"const widened to an enum", `{const: a}`, `{enum: [a, b]}`, "added .enum", info, breaks, breaks},
		{"enum narrowed to a const", `{enum: [a, b]}`, `{const: a}`, "removed .enum", breaks, info, breaks},

		{"maximum added", `{type: number}`, `{type: number, maximum: 5}`, "added .maximum", breaks, warning, breaks},
		{"maximum lowered", `{maximum: 9}`, `{maximum: 5}`, "modified .maximum", breaks, warning, breaks},
		{"maximum raised", `{maximum: 5}`, `{maximum: 9}`, "modified .maximum", warning, breaks, breaks},
		{"minimum lowered", `{minimum: 9}`, `{minimum: 5}`, "modified .minimum", warning, breaks, breaks},
		{"minimum raised", `{minimum: 5}`, `{minimum: 9}`, "modified .minimum", breaks, warning, breaks},
		{"maxLength raised", `{maxLength: 5}`, `{maxLength: 9}`, "modified .maxLength", warning, breaks, breaks},
		{"minLength raised", `{minLength: 5}`, `{minLength: 9}`, "modified .minLength", breaks, warning, breaks},
		{"maxItems raised", `{maxItems: 5}`, `{maxItems: 9}`, "modified .maxItems", warning, breaks, breaks},
		{"minItems added", `{type: array}`, `{type: array, minItems: 1}`, "added .minItems", breaks, warning, breaks},
		{"maxProperties lowered", `{maxProperties: 9}`, `{maxProperties: 5}`, "modified .maxProperties", breaks, warning, breaks},
		{"minProperties lowered", `{minProperties: 9}`, `{minProperties: 5}`, "modified .minProperties", warning, breaks, breaks},
		{"uniqueItems set", `{type: array}`, `{type: array, uniqueItems: true}`, "modified .uniqueItems", breaks, warning, breaks},
		{"uniqueItems unset", `{type: array, uniqueItems: true}`, `{type: array}`, "modified .uniqueItems", warning, breaks, breaks},
		{"maxLength removed", `{type: string, maxLength: 5}`, `{type: string}`, "removed .maxLength", warning, breaks, breaks},
		{"maximum removed", `{type: integer, maximum: 5}`, `{type: integer}`, "removed .maximum", warning, breaks, breaks},
		{"minimum removed", `{type: integer, minimum: 5}`, `{type: integer}`, "removed .minimum", warning, breaks, breaks},
		{"minLength removed", `{type: string, minLength: 5}`, `{type: string}`, "removed .minLength", warning, breaks, breaks},
		{"maxItems removed", `{type: array, maxItems: 5}`, `{type: array}`, "removed .maxItems", warning, breaks, breaks},
		{"minItems removed", `{type: array, minItems: 1}`, `{type: array}`, "removed .minItems", warning, breaks, breaks},
		{"maxProperties removed", `{type: object, maxProperties: 5}`, `{type: object}`, "removed .maxProperties", warning, breaks, breaks},
		{"minProperties removed", `{type: object, minProperties: 1}`, `{type: object}`, "removed .minProperties", warning, breaks, breaks},
		{"allOf entry that asks nothing added", `{allOf: [{type: string}]}`, `{allOf: [{type: string}, {description: d}]}`, "added .allOf[1]", info, info, info},
		{"allOf entry that asks nothing removed", `{allOf: [{type: string}, {description: d}]}`, `{allOf: [{type: string}]}`, "removed .allOf[1]", info, info, info},
		{"allOf entry that is readOnly added", `{allOf: [{type: string}]}`, `{allOf: [{type: string}, {readOnly: true}]}`, "added .allOf[1]", breaks, info, breaks},
		{"allOf entry that is readOnly removed", `{allOf: [{type: string}, {readOnly: true}]}`, `{allOf: [{type: string}]}`, "removed .allOf[1]", warning, info, warning},
		{"allOf entry that is writeOnly added", `{allOf: [{type: string}]}`, `{allOf: [{type: string}, {writeOnly: true}]}`, "added .allOf[1]", info, breaks, breaks},
		{"allOf entry that is writeOnly removed", `{allOf: [{type: string}, {writeOnly: true}]}`, `{allOf: [{type: string}]}`, "removed .allOf[1]", info, breaks, breaks},
		// An entry says so of the value through its own entries and its $ref too.
		{"allOf entry that holds a readOnly one removed", `{allOf: [{type: string}, {allOf: [{type: string, readOnly: true}]}]}`, `{allOf: [{type: string}]}`, "removed .allOf[1]", warning, breaks, breaks},
		{"allOf entry that holds a writeOnly one added", `{allOf: [{type: string}]}`, `{allOf: [{type: string}, {anyOf: [{type: string, writeOnly: true}]}]}`, "added .allOf[1]", breaks, breaks, breaks},
		{"anyOf of a readOnly entry removed", `{title: t, anyOf: [{type: string, readOnly: true}]}`, `{title: t}`, "removed .anyOf[0]", warning, breaks, breaks},
		{"anyOf of a writeOnly entry added", `{title: t}`, `{title: t, anyOf: [{type: string, writeOnly: true}]}`, "added .anyOf[0]", breaks, breaks, breaks},
		{"oneOf of a readOnly entry removed", `{title: t, oneOf: [{type: string, readOnly: true}]}`, `{title: t}`, "removed .oneOf[0]", warning, breaks, breaks},
		{"oneOf of a writeOnly entry added", `{title: t}`, `{title: t, oneOf: [{type: string, writeOnly: true}]}`, "added .oneOf[0]", breaks, breaks, breaks},
		{"anyOf entry that is writeOnly removed beside another", `{anyOf: [{type: string}, {type: boolean, writeOnly: true}]}`, `{anyOf: [{type: string}]}`, "removed .anyOf[1]", breaks, info, breaks},
		{"then that is writeOnly added", `{if: {type: string}}`, `{if: {type: string}, then: {writeOnly: true}}`, "added .then", warning, breaks, breaks},
		{"else that is readOnly removed", `{if: {type: string}, else: {readOnly: true}}`, `{if: {type: string}}`, "removed .else", warning, warning, warning},
		{"if added to a then that is writeOnly", `{then: {writeOnly: true}}`, `{if: {type: string}, then: {writeOnly: true}}`, "added .if", warning, breaks, breaks},
		{"if removed from an else that is readOnly", `{if: {type: string}, else: {readOnly: true}}`, `{else: {readOnly: true}}`, "removed .if", warning, warning, warning},
		{"then that is writeOnly without an if added", `{title: t}`, `{title: t, then: {writeOnly: true}}`, "added .then", warning, warning, warning},
		{"blank property that is readOnly now", `{properties: {a: }}`, `{properties: {a: {readOnly: true}}}`, "added .properties.a", breaks, info, breaks},
		{"readOnly property left blank", `{properties: {a: {readOnly: true}}}`, `{properties: {a: }}`, "removed .properties.a", warning, info, warning},
		{"blank property that is writeOnly now", `{properties: {a: }}`, `{properties: {a: {writeOnly: true}}}`, "added .properties.a", info, breaks, breaks},
		{"writeOnly property left blank", `{properties: {a: {writeOnly: true}}}`, `{properties: {a: }}`, "removed .properties.a", info, breaks, breaks},
		{"property that an entry says is writeOnly defined where it was required", `{required: [b], properties: {a: {}}}`, `{required: [b], properties: {a: {}, b: {allOf: [{type: string, writeOnly: true}]}}}`,
			"added .properties.b", breaks, breaks, breaks},
		{"property that an entry says is both defined where it was required", `{required: [b], properties: {a: {}}}`, `{required: [b], properties: {a: {}, b: {allOf: [{type: string, readOnly: true, writeOnly: true}]}}}`,
			"added .properties.b", breaks, info, breaks},
		{"allOf entry with writeOnly beside its $ref added", `{allOf: [{type: string}]}`, `{allOf: [{type: string}, {$ref: "#/components/schemas/None", writeOnly: true}]}`, "added .allOf[1]", breaks, breaks, breaks},
		{"property that an entry says is writeOnly removed from an open object", `{additionalProperties: true, properties: {a: {}, b: {anyOf: [{writeOnly: true}]}}}`, `{additionalProperties: true, properties: {a: {}}}`,
			"removed .properties.b", warning, breaks, breaks},
		{"allOf entry of a type that is writeOnly added", `{allOf: [{title: t}]}`, `{allOf: [{title: t}, {type: string, writeOnly: true}]}`, "added .allOf[1]", breaks, breaks, breaks},
		{"dependentSchemas entry that asks nothing added", `{type: object}`, `{type: object, dependentSchemas: {a: {title: t}}}`, "added .dependentSchemas.a", warning, warning, warning},
		{"dependentSchemas entry that asks nothing removed", `{type: object, dependentSchemas: {a: {title: t}}}`, `{type: object}`, "removed .dependentSchemas.a", warning, warning, warning},
		{"propertyNames that ask nothing added", `{type: object}`, `{type: object, propertyNames: {title: t}}`, "added .propertyNames", warning, warning, warning},
		{"propertyNames that ask nothing removed", `{type: object, propertyNames: {title: t}}`, `{type: object}`, "removed .propertyNames", warning, warning, warning},
		// A length or a count is never below 0, and a number can be.
		{"minLength of 0 removed", `{type: string, minLength: 0}`, `{type: string}`, "removed .minLength", warning, warning, warning},
		{"minLength of 0 added", `{type: string}`, `{type: string, minLength: 0}`, "added .minLength", warning, warning, warning},
		{"minItems of 0 removed", `{type: array, minItems: 0}`, `{type: array}`, "removed .minItems", warning, warning, warning},
		{"minItems of 0 added", `{type: array}`, `{type: array, minItems: 0}`, "added .minItems", warning, warning, warning},
		{"minProperties of 0 removed", `{type: object, minProperties: 0}`, `{type: object}`, "removed .minProperties", warning, warning, warning},
		{"minProperties of 0 added", `{type: object}`, `{type: object, minProperties: 0}`, "added .minProperties", warning, warning, warning},
		{"maxLength of 0 removed", `{type: string, maxLength: 0}`, `{type: string}`, "removed .maxLength", warning, breaks, breaks},
		{"maxItems of 0 added", `{type: array}`, `{type: array, maxItems: 0}`, "added .maxItems", breaks, warning, breaks},
		{"minimum of 0 removed", `{type: number, minimum: 0}`, `{type: number}`, "removed .minimum", warning, breaks, breaks},
		{"minimum of 0 added", `{type: number}`, `{type: number, minimum: 0}`, "added .minimum", breaks, warning, breaks},
		{"minItems lowered to 0", `{type: array, minItems: 1}`, `{type: array, minItems: 0}`, "modified .minItems", warning, breaks, breaks},
		{"minItems raised from 0", `{type: array, minItems: 0}`, `{type: array, minItems: 1}`, "modified .minItems", breaks, warning, breaks},
		{"maxLength removed under a not", `{not: {type: string, maxLength: 5}}`, `{not: {type: string}}`, "removed .not.maxLength", breaks, warning, breaks},
		{"maximum replaced by an exclusive bound", `{type: integer, maximum: 5}`, `{type: integer, exclusiveMaximum: 9}`, "removed .maximum", breaks, breaks, breaks},
		{"exclusive bound replaced by a minimum", `{type: integer, exclusiveMinimum: 1}`, `{type: integer, minimum: 5}`, "added .minimum", breaks, breaks, breaks},
		{"multipleOf added", `{type: number}`, `{type: number, multipleOf: 2}`, "added .multipleOf", breaks, warning, breaks},
		{"multipleOf removed", `{type: number, multipleOf: 2}`, `{type: number}`, "removed .multipleOf", warning, breaks, breaks},
		{"multipleOf narrowed", `{multipleOf: 0.1}`, `{multipleOf: 0.3}`, "modified .multipleOf", breaks, warning, breaks},
		{"multipleOf widened", `{multipleOf: 4}`, `{multipleOf: 2}`, "modified .multipleOf", warning, breaks, breaks},
		{"multipleOf changed", `{multipleOf: 2}`, `{multipleOf: 3}`, "modified .multipleOf", breaks, breaks, breaks},
		{"pattern added", `{type: string}`, `{type: string, pattern: a}`, "modified .pattern", breaks, warning, breaks},
		{"pattern removed", `{type: string, pattern: a}`, `{type: string}`, "modified .pattern", warning, breaks, breaks},
		{"pattern changed", `{pattern: a}`, `{pattern: b}`, "modified .pattern", breaks, breaks, breaks},

		{"additionalProperties closed", `{type: object}`, `{type: object, additionalProperties: false}`, "added .additionalProperties", breaks, info, breaks},
		{"additionalProperties opened", `{type: object, additionalProperties: false}`, `{type: object}`, "removed .additionalProperties", info, breaks, breaks},
		{"additionalProperties constrained", `{type: object}`, `{type: object, additionalProperties: {type: string}}`, "added .additionalProperties", breaks, info, breaks},
		{"additionalProperties true to false", `{additionalProperties: true}`, `{additionalProperties: false}`, "modified .additionalProperties", breaks, info, breaks},
		{"additionalProperties schema to false", `{additionalProperties: {type: string}}`, `{additionalProperties: false}`, "modified .additionalProperties", breaks, info, breaks},
		{"additionalProperties true to schema", `{additionalProperties: true}`, `{additionalProperties: {type: string}}`, "modified .additionalProperties", breaks, info, breaks},
		{"additionalItems true to schema", `{additionalItems: true}`, `{additionalItems: {type: string}}`, "modified .additionalItems", breaks, info, breaks},
		{"additionalItems false removed", `{type: array, additionalItems: false}`, `{type: array}`, "removed .additionalItems", info, breaks, breaks},
		{"unevaluatedProperties true to schema", `{unevaluatedProperties: true}`, `{unevaluatedProperties: {type: string}}`, "modified .unevaluatedProperties", breaks, info, breaks},
		{"unevaluatedItems schema to false", `{unevaluatedItems: {type: string}}`, `{unevaluatedItems: false}`, "modified .unevaluatedItems", breaks, info, breaks},
		{"unevaluatedItems false to schema", `{unevaluatedItems: false}`, `{unevaluatedItems: {type: string}}`, "modified .unevaluatedItems", warning, breaks, breaks},
		{"additionalProperties schema to true", `{additionalProperties: {type: string}}`, `{additionalProperties: true}`, "modified .additionalProperties", warning, breaks, breaks},
		{"additionalProperties true left out", `{type: object, additionalProperties: true}`, `{type: object}`, "removed .additionalProperties", warning, warning, warning},
		{"unevaluatedProperties closed", `{type: object}`, `{type: object, unevaluatedProperties: false}`, "added .unevaluatedProperties", breaks, info, breaks},
		{"unevaluatedProperties opened", `{type: object, unevaluatedProperties: false}`, `{type: object}`, "removed .unevaluatedProperties", warning, breaks, breaks},
		{"unevaluatedItems schema to true", `{unevaluatedItems: {type: string}}`, `{unevaluatedItems: true}`, "modified .unevaluatedItems", warning, breaks, breaks},
		{"unevaluatedItems false to true", `{unevaluatedItems: false}`, `{unevaluatedItems: true}`, "modified .unevaluatedItems", info, breaks, breaks},

		{"items added", `{type: array}`, `{type: array, items: {type: string}}`, "added .items", breaks, warning, breaks},
		{"items removed", `{type: array, items: {type: string}}`, `{type: array}`, "removed .items", warning, breaks, breaks},
		{"items schema to false", `{items: {type: string}}`, `{items: false}`, "modified .items", breaks, warning, breaks},
		{"items false to true", `{items: false}`, `{items: true}`, "modified .items", warning, breaks, breaks},
		{"prefixItems added", `{type: array}`, `{type: array, prefixItems: [{type: string}]}`, "added .prefixItems", breaks, info, breaks},
		{"prefixItems added, the second of them asking something", `{type: array}`, `{type: array, prefixItems: [{}, {type: string}]}`, "added .prefixItems", breaks, info, breaks},
		{"prefixItems that ask nothing added", `{type: array}`, `{type: array, prefixItems: [{}, {title: t}]}`, "added .prefixItems", info, info, info},
		{"prefixItems entry added", `{prefixItems: [{}]}`, `{prefixItems: [{}, {type: string}]}`, "added .prefixItems[1]", info, info, info},
		{"prefixItems entry added beside items: true", `{prefixItems: [{}], items: true}`, `{prefixItems: [{}, {type: string}], items: true}`, "added .prefixItems[1]", breaks, info, breaks},
		{"contains added", `{type: array}`, `{type: array, contains: {type: string}}`, "added .contains", breaks, info, breaks},
		{"contains removed", `{type: array, contains: {type: string}}`, `{type: array}`, "removed .contains", warning, breaks, breaks},
		{"contains removed beside maxContains", `{type: array, maxContains: 2, contains: {type: string}}`, `{type: array, maxContains: 2}`, "removed .contains", warning, breaks, breaks},
		{"title changed", `{title: a}`, `{title: b}`, "modified .title", "info", "info", "info"},
		{"propertyNames added", `{type: object}`, `{type: object, propertyNames: {maxLength: 3}}`, "added .propertyNames", breaks, warning, breaks},
		{"propertyNames removed", `{type: object, propertyNames: {maxLength: 3}}`, `{type: object}`, "removed .propertyNames", warning, breaks, breaks},
		{"patternProperties added", `{type: object}`, `{type: object, patternProperties: {a: {type: string}}}`, "added .patternProperties.a", breaks, warning, breaks},
		{"patternProperties removed", `{type: object, patternProperties: {a: {type: string}}}`, `{type: object}`, "removed .patternProperties.a", warning, breaks, breaks},
		{"dependentSchemas added", `{type: object}`, `{type: object, dependentSchemas: {a: {type: object}}}`, "added .dependentSchemas.a", breaks, warning, breaks},
		{"dependentSchemas removed", `{type: object, dependentSchemas: {a: {type: object}}}`, `{type: object}`, "removed .dependentSchemas.a", warning, breaks, breaks},

		{"allOf entry added", `{allOf: [{type: object}]}`, `{allOf: [{type: object}, {required: [a]}]}`, "added .allOf[1]", breaks, info, breaks},
		{"allOf entry removed", `{allOf: [{type: object}, {required: [a]}]}`, `{allOf: [{type: object}]}`, "removed .allOf[1]", info, breaks, breaks},
		{"anyOf entry added", `{anyOf: [{type: string}]}`, `{anyOf: [{type: string}, {type: boolean}]}`, "added .anyOf[1]", info, breaks, breaks},
		{"anyOf entry removed", `{anyOf: [{type: string}, {type: boolean}]}`, `{anyOf: [{type: string}]}`, "removed .anyOf[1]", breaks, info, breaks},
		{"anyOf added", `{title: t}`, `{title: t, anyOf: [{type: string}]}`, "added .anyOf[0]", breaks, info, breaks},
		{"anyOf removed", `{title: t, anyOf: [{type: string}]}`, `{title: t}`, "removed .anyOf[0]", info, breaks, breaks},
		{"oneOf entry added", `{oneOf: [{type: string}]}`, `{oneOf: [{type: string}, {type: boolean}]}`, "added .oneOf[1]", warning, breaks, breaks},
		{"oneOf entry removed", `{oneOf: [{type: string}, {type: boolean}]}`, `{oneOf: [{type: string}]}`, "removed .oneOf[1]", breaks, warning, breaks},
		{"oneOf added", `{title: t}`, `{title: t, oneOf: [{type: string}]}`, "added .oneOf[0]", breaks, warning, breaks},
		{"oneOf removed", `{title: t, oneOf: [{type: string}]}`, `{title: t}`, "removed .oneOf[0]", warning, breaks, breaks},
		{"not added", `{title: t}`, `{title: t, not: {type: string}}`, "added .not", breaks, warning, breaks},
		{"not removed", `{title: t, not: {type: string}}`, `{title: t}`, "removed .not", warning, breaks, breaks},
		{"enum value added under not", `{not: {enum: [a]}}`, `{not: {enum: [a, b]}}`, "added .not.enum", breaks, info, breaks},
		{"enum value removed under not", `{not: {enum: [a, b]}}`, `{not: {enum: [a]}}`, "removed .not.enum", info, breaks, breaks},
		{"enum value added under two nots", `{not: {not: {enum: [a]}}}`, `{not: {not: {enum: [a, b]}}}`, "added .not.not.enum", info, breaks, breaks},
		{"enum value added under if", `{if: {enum: [a]}, then: {maxLength: 1}}`, `{if: {enum: [a, b]}, then: {maxLength: 1}}`, "added .if.enum", breaks, breaks, breaks},
		{"enum value added under then", `{if: {type: string}, then: {enum: [a]}}`, `{if: {type: string}, then: {enum: [a, b]}}`, "added .then.enum", info, breaks, breaks},
		{"then removed", `{if: {type: string}, then: {enum: [a]}}`, `{if: {type: string}}`, "removed .then", warning, breaks, breaks},
		{"then added", `{if: {type: string}}`, `{if: {type: string}, then: {enum: [a]}}`, "added .then", breaks, warning, breaks},
		{"then that accepts anything added", `{if: {type: string}}`, `{if: {type: string}, then: {title: t}}`, "added .then", warning, warning, warning},
		{"then without an if added", `{title: t}`, `{title: t, then: {enum: [a]}}`, "added .then", warning, warning, warning},
		{"else added", `{if: {type: string}}`, `{if: {type: string}, else: {enum: [1]}}`, "added .else", breaks, warning, breaks},
		{"else removed", `{if: {type: string}, else: {enum: [1]}}`, `{if: {type: string}}`, "removed .else", warning, breaks, breaks},
		{"else without an if removed", `{title: t, else: {enum: [1]}}`, `{title: t}`, "removed .else", warning, warning, warning},
		{"if added to a then", `{then: {enum: [a]}}`, `{if: {type: string}, then: {enum: [a]}}`, "added .if", breaks, warning, breaks},
		{"if removed from an else", `{if: {type: string}, else: {enum: [1]}}`, `{else: {enum: [1]}}`, "removed .if", warning, breaks, breaks},
		{"if without branches added", `{title: t}`, `{title: t, if: {type: string}}`, "added .if", warning, warning, warning},

		{"property accepts nothing", `{properties: {a: true}}`, `{properties: {a: false}}`, "modified .properties.a", breaks, info, breaks},
		{"property accepts something", `{properties: {a: false}}`, `{properties: {a: true}}`, "modified .properties.a", info, breaks, breaks},

		{"readOnly set", `{readOnly: false}`, `{readOnly: true}`, "modified .readOnly", breaks, warning, breaks},
		{"readOnly unset", `{readOnly: true}`, `{readOnly: false}`, "modified .readOnly", warning, warning, warning},
		{"writeOnly set", `{writeOnly: false}`, `{writeOnly: true}`, "modified .writeOnly", warning, breaks, breaks},
		{"readOnly set under a not", `{not: {readOnly: false}}`, `{not: {readOnly: true}}`, "modified .not.readOnly", breaks, warning, breaks},
		{"readOnly unset under a not", `{not: {readOnly: true}}`, `{not: {readOnly: false}}`, "modified .not.readOnly", warning, warning, warning},
		{"writeOnly set under a not", `{not: {writeOnly: false}}`, `{not: {writeOnly: true}}`, "modified .not.writeOnly", warning, breaks, breaks},
		{"writeOnly unset", `{writeOnly: true}`, `{writeOnly: false}`, "modified .writeOnly", warning, breaks, breaks},

		{"$id changed", `{$id: "https://example.com/a"}`, `{$id: "https://example.com/b"}`, "modified .$id", breaks, breaks, breaks},
		{"$anchor added", `{title: t}`, `{title: t, $anchor: a}`, "modified .$anchor", warning, warning, warning},
		{"$anchor removed", `{title: t, $anchor: a}`, `{title: t}`, "modified .$anchor", breaks, breaks, breaks},
		{"$dynamicAnchor added", `{title: t}`, `{title: t, $dynamicAnchor: a}`, "modified .$dynamicAnchor", breaks, breaks, breaks},

		{"contentEncoding added", `{type: string}`, `{type: string, contentEncoding: base64}`, "added .contentEncoding", breaks, info, breaks},
		{"contentEncoding removed", `{type: string, contentEncoding: base64}`, `{type: string}`, "removed .contentEncoding", warning, breaks, breaks},
		{"contentEncoding changed", `{contentEncoding: base64}`, `{contentEncoding: base32}`, "modified .contentEncoding", breaks, breaks, breaks},
		{"contentMediaType added", `{type: string}`, `{type: string, contentMediaType: a/b}`, "added .contentMediaType", breaks, info, breaks},
		{"contentMediaType removed", `{type: string, contentMediaType: a/b}`, `{type: string}`, "removed .contentMediaType", warning, breaks, breaks},
		{"contentMediaType changed", `{contentMediaType: a/b}`, `{contentMediaType: a/c}`, "modified .contentMediaType", breaks, breaks, breaks},
		{"contentSchema added", `{type: string}`, `{type: string, contentSchema: {type: object}}`, "added .contentSchema", breaks, info, breaks},
		{"contentSchema removed", `{type: string, contentSchema: {type: object}}`, `{type: string}`, "removed .contentSchema", warning, breaks, breaks},
		{"deprecated set", `{deprecated: false}`, `{deprecated: true}`, "modified .deprecated", warning, warning, warning},
		{"description changed", `{description: a}`, `{description: b}`, "modified .description", info, info, info},

		// A writeOnly property is only sent. TestDiffReadOnlyByVersion holds the rows
		// for a readOnly one, which depend on the OAS version.
		{"enum value added to a writeOnly property", `{properties: {a: {writeOnly: true, enum: [a]}}}`, `{properties: {a: {writeOnly: true, enum: [a, b]}}}`,
			"added .properties.a.enum", info, info, info},
		{"writeOnly property required", `{properties: {a: {writeOnly: true}}}`, `{required: [a], properties: {a: {writeOnly: true}}}`,
			"added .required[a]", breaks, info, breaks},
		{"writeOnly property no longer required", `{required: [a], properties: {a: {writeOnly: true}}}`, `{properties: {a: {writeOnly: true}}}`,
			"removed .required[a]", info, info, info},
		{"required writeOnly property removed", `{required: [b], properties: {a: {}, b: {writeOnly: true}}}`, `{required: [b], properties: {a: {}}}`,
			"removed .properties.b", warning, breaks, breaks},
		{"writeOnly property added to a closed object", `{additionalProperties: false, properties: {a: {}}}`, `{additionalProperties: false, properties: {a: {}, b: {writeOnly: true}}}`,
			"added .properties.b", info, info, info},
		// Under that name an open object takes, or can hold, anything before a writeOnly
		// property is defined and after it is removed.
		{"writeOnly property added", `{properties: {a: {}}}`, `{properties: {a: {}, b: {writeOnly: true}}}`, "added .properties.b", info, info, info},
		{"writeOnly property removed", `{properties: {a: {}, b: {writeOnly: true}}}`, `{properties: {a: {}}}`, "removed .properties.b", warning, warning, warning},
		{"writeOnly property removed beside additionalProperties: true", `{additionalProperties: true, properties: {a: {}, b: {writeOnly: true}}}`, `{additionalProperties: true, properties: {a: {}}}`,
			"removed .properties.b", warning, breaks, breaks},
		{"writeOnly property removed from a closed object", `{additionalProperties: false, properties: {a: {}, b: {writeOnly: true}}}`, `{additionalProperties: false, properties: {a: {}}}`,
			"removed .properties.b", breaks, warning, breaks},
		// The required entry of a hidden property holds for nothing, so removing the
		// property puts it into effect and defining one takes it out of effect.
		{"writeOnly property defined that was required", `{required: [b], properties: {a: {}}}`, `{required: [b], properties: {a: {}, b: {writeOnly: true}}}`,
			"added .properties.b", info, breaks, breaks},
		{"writeOnly property defined that was not required", `{required: [a], properties: {a: {}}}`, `{required: [a], properties: {a: {}, b: {writeOnly: true}}}`,
			"added .properties.b", info, info, info},
		{"required writeOnly property removed under a not", `{not: {required: [b], properties: {a: {}, b: {writeOnly: true}}}}`, `{not: {required: [b], properties: {a: {}}}}`,
			"removed .not.properties.b", breaks, breaks, breaks},
		// No response holds a writeOnly property, so the schema under the not takes
		// fewer of them, and the whole lets through more.
		{"writeOnly property added under a not", `{not: {properties: {a: {}}}}`, `{not: {properties: {a: {}, b: {writeOnly: true}}}}`, "added .not.properties.b", info, breaks, breaks},
		{"writeOnly property added under a not, beside additionalProperties: true", `{not: {additionalProperties: true, properties: {a: {}}}}`,
			`{not: {additionalProperties: true, properties: {a: {}, b: {writeOnly: true}}}}`, "added .not.properties.b", info, breaks, breaks},
		{"property removed that a pattern asks the same of", `{properties: {a: {}, b: {type: integer}}, patternProperties: {b: {type: integer}}}`,
			`{properties: {a: {}}, patternProperties: {b: {type: integer}}}`, "removed .properties.b", warning, warning, warning},
		{"pattern that accepts anything added", `{title: t}`, `{title: t, patternProperties: {^x: {}}}`, "added .patternProperties.^x", warning, warning, warning},
		{"pattern that accepts anything removed", `{title: t, patternProperties: {^x: {}}}`, `{title: t}`, "removed .patternProperties.^x", warning, warning, warning},
		{"pattern added that additionalProperties asks the same of", `{additionalProperties: {type: string}}`, `{additionalProperties: {type: string}, patternProperties: {^x: {type: string}}}`,
			"added .patternProperties.^x", warning, warning, warning},
		// A name has to satisfy every schema that applies to it, so one that takes the
		// value does not make up for another that did not.
		{"pattern added that matches a property alike, beside additionalProperties: true", `{additionalProperties: true, properties: {ab: {type: string}}}`,
			`{additionalProperties: true, properties: {ab: {type: string}}, patternProperties: {^a: {type: string}}}`, "added .patternProperties.^a", breaks, warning, breaks},
		{"pattern added beside one alike and additionalProperties: true", `{additionalProperties: true, patternProperties: {^b: {type: string}}}`,
			`{additionalProperties: true, patternProperties: {^b: {type: string}, ^a: {type: string}}}`, "added .patternProperties.^a", breaks, warning, breaks},
		{"pattern removed that additionalProperties asks the same of", `{additionalProperties: {type: string}, patternProperties: {^x: {type: string}}}`, `{additionalProperties: {type: string}}`,
			"removed .patternProperties.^x", warning, warning, warning},
		{"items that accept anything added", `{title: t}`, `{title: t, items: true}`, "added .items", warning, warning, warning},
		{"items that accept anything removed", `{title: t, items: true}`, `{title: t}`, "removed .items", warning, warning, warning},
		{"enum value added inside a writeOnly property", `{properties: {p: {writeOnly: true, properties: {q: {enum: [a]}}}}}`, `{properties: {p: {writeOnly: true, properties: {q: {enum: [a, b]}}}}}`,
			"added .properties.p.properties.q.enum", info, info, info},
		{"blank property that accepts anything now", `{properties: {a: }}`, `{properties: {a: {}}}`, "added .properties.a", info, info, info},
		{"property that accepts anything left blank", `{properties: {a: {}}}`, `{properties: {a: }}`, "removed .properties.a", info, info, info},
		{"blank property that asks something now", `{properties: {a: }}`, `{properties: {a: {type: string}}}`, "added .properties.a", breaks, info, breaks},
		{"property that asks something left blank", `{properties: {a: {type: string}}}`, `{properties: {a: }}`, "removed .properties.a", info, breaks, breaks},
		{"contentSchema that accepts anything added", `{type: string}`, `{type: string, contentSchema: {}}`, "added .contentSchema", info, info, info},
		{"contentSchema that accepts anything removed", `{type: string, contentSchema: {}}`, `{type: string}`, "removed .contentSchema", warning, warning, warning},
		{"writeOnly property removed inside a writeOnly one", `{properties: {p: {writeOnly: true, properties: {a: {}, b: {writeOnly: true}}}}}`, `{properties: {p: {writeOnly: true, properties: {a: {}}}}}`,
			"removed .properties.p.properties.b", warning, warning, warning},

		{"required property that is both removed", `{required: [b], properties: {a: {}, b: {readOnly: true, writeOnly: true}}}`, `{required: [b], properties: {a: {}}}`,
			"removed .properties.b", warning, breaks, breaks},
		{"enum value added to a property that is both", `{properties: {a: {readOnly: true, writeOnly: true, enum: [a]}}}`, `{properties: {a: {readOnly: true, writeOnly: true, enum: [a, b]}}}`,
			"added .properties.a.enum", info, breaks, breaks},
		{"enum value removed from a property that is both", `{properties: {a: {readOnly: true, writeOnly: true, enum: [a, b]}}}`, `{properties: {a: {readOnly: true, writeOnly: true, enum: [a]}}}`,
			"removed .properties.a.enum", breaks, info, breaks},
		{"enum value added to a writeOnly property under not", `{not: {properties: {a: {writeOnly: true, enum: [a]}}}}`, `{not: {properties: {a: {writeOnly: true, enum: [a, b]}}}}`,
			"added .not.properties.a.enum", breaks, info, breaks},
		{"enum value removed from a writeOnly property under not", `{not: {properties: {a: {writeOnly: true, enum: [a, b]}}}}`, `{not: {properties: {a: {writeOnly: true, enum: [a]}}}}`,
			"removed .not.properties.a.enum", info, info, info},

		// Where a schema that accepts less makes the whole accept more, a property
		// defined beside nothing written for the others lets through what the whole
		// refused, and one removed refuses what it took.
		{"property added under a not", `{not: {type: object}}`, `{not: {type: object, properties: {b: {type: string}}}}`,
			"added .not.properties.b", info, breaks, breaks},
		{"property removed under a not", `{not: {type: object, properties: {b: {type: string}}}}`, `{not: {type: object}}`,
			"removed .not.properties.b", breaks, warning, breaks},
		{"property added under two nots", `{not: {not: {type: object}}}`, `{not: {not: {type: object, properties: {b: {type: string}}}}}`,
			"added .not.not.properties.b", info, info, info},
		{"property added under an if", `{if: {type: object}, then: {required: [a]}}`, `{if: {type: object, properties: {b: {type: string}}}, then: {required: [a]}}`,
			"added .if.properties.b", info, breaks, breaks},
		{"property removed under an if", `{if: {type: object, properties: {b: {type: string}}}, then: {required: [a]}}`, `{if: {type: object}, then: {required: [a]}}`,
			"removed .if.properties.b", breaks, warning, breaks},
		{"property added to a oneOf entry that shares values", `{oneOf: [{type: object, required: [a]}, {type: object}]}`,
			`{oneOf: [{type: object, required: [a]}, {type: object, properties: {b: {type: string}}}]}`, "added .oneOf[1].properties.b", info, breaks, breaks},
		{"property removed from a oneOf entry that shares values", `{oneOf: [{type: object, required: [a]}, {type: object, properties: {b: {type: string}}}]}`,
			`{oneOf: [{type: object, required: [a]}, {type: object}]}`, "removed .oneOf[1].properties.b", breaks, warning, breaks},
		{"property added to a oneOf entry that shares none", `{oneOf: [{type: string}, {type: object}]}`,
			`{oneOf: [{type: string}, {type: object, properties: {b: {type: string}}}]}`, "added .oneOf[1].properties.b", info, info, info},
		{"property added under a contains that maxContains counts", `{contains: {type: object}, maxContains: 1}`,
			`{contains: {type: object, properties: {b: {type: string}}}, maxContains: 1}`, "added .contains.properties.b", info, breaks, breaks},
		{"property removed under a contains that maxContains counts", `{contains: {type: object, properties: {b: {type: string}}}, maxContains: 1}`,
			`{contains: {type: object}, maxContains: 1}`, "removed .contains.properties.b", breaks, warning, breaks},
		{"tuple position added under a not", `{not: {prefixItems: [{}]}}`, `{not: {prefixItems: [{}, {type: string}]}}`,
			"added .not.prefixItems[1]", info, breaks, breaks},
		{"tuple position removed under a not", `{not: {prefixItems: [{}, {type: string}]}}`, `{not: {prefixItems: [{}]}}`,
			"removed .not.prefixItems[1]", breaks, warning, breaks},

		{"additionalProperties that accept anything added", `{type: object}`, `{type: object, additionalProperties: {description: any}}`,
			"added .additionalProperties", info, info, info},
		{"additionalProperties constrained by reference", `{type: object}`, `{type: object, additionalProperties: {$ref: "#/components/schemas/S"}}`,
			"added .additionalProperties", breaks, info, breaks},
		{"property added beside patternProperties", `{additionalProperties: false, patternProperties: {b: {}}, properties: {a: {}}}`,
			`{additionalProperties: false, patternProperties: {b: {}}, properties: {a: {}, b: {type: string}}}`, "added .properties.b", breaks, info, breaks},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for _, use := range []struct {
				uses []string
				want string
			}{
				{[]string{"sent"}, tt.sent}, {[]string{"received"}, tt.received},
				{[]string{"sent", "received"}, tt.both}, {nil, tt.both},
			} {
				how, suffix, _ := strings.Cut(tt.change, " ")
				result := diffCaseSpecs(t, useDoc(tt.source, use.uses...), useDoc(tt.target, use.uses...))
				assert.Equal(t, []string{use.want + " " + how + " document.components.schemas.S" + suffix},
					gradedSummaries(result), "used %v", use.uses)
				for _, change := range result.Changes {
					assert.Equal(t, CategorySchema, change.Category)
				}
			}
		})
	}
}

// A bound beside the number of another one, or not beside exclusive...: true, is another
// bound: 5 is within a maximum of 5 and not within an exclusiveMaximum of 5.
func TestDiffBoundReplacedByAnotherExclusiveOne(t *testing.T) {
	for _, tt := range []struct{ name, from, source, to, target, want string }{
		{"maximum to an exclusive one", "3.1.0", `{maximum: 5}`, "3.1.0", `{exclusiveMaximum: 5}`, "removed .maximum"},
		{"exclusive minimum to one", "3.1.0", `{exclusiveMinimum: 5}`, "3.1.0", `{minimum: 5}`, "added .minimum"},
		{"minimum to an exclusive one", "3.1.0", `{minimum: 5}`, "3.1.0", `{exclusiveMinimum: 5}`, "removed .minimum"},
		{"exclusiveMaximum: false", "3.0.3", `{maximum: 5, exclusiveMaximum: false}`, "3.1.0", `{exclusiveMaximum: 5}`, "removed .maximum"},
		{"another number", "3.0.3", `{maximum: 5, exclusiveMaximum: true}`, "3.1.0", `{exclusiveMaximum: 3}`, "removed .maximum"},
		{"another number, back", "3.1.0", `{exclusiveMinimum: 3}`, "3.0.3", `{minimum: 5, exclusiveMinimum: true}`, "added .minimum"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			for _, use := range []string{"sent", "received"} {
				how, path, _ := strings.Cut(tt.want, " ")
				assert.Equal(t, []string{"error " + how + " document.components.schemas.S" + path},
					gradedSummaries(diffCaseSpecs(t, versionDoc(tt.from, tt.source, "", use), versionDoc(tt.to, tt.target, "", use))), use)
			}
		})
	}
}

// A property or a tuple position on one side only, in a component that is used where
// accepting less makes the whole accept more, is graded as one written there is.
func TestDiffOneSidedInComponentUnderTurningKeyword(t *testing.T) {
	const component = `{$ref: "#/components/schemas/C"}`
	const property, without = `{type: object, properties: {a: {}, b: {type: string}}}`, `{type: object, properties: {a: {}}}`
	for _, tt := range []struct {
		name, holder, with, without, path string
		sent, received                    bool // whether taking away from C breaks a request, and adding to it a response
	}{
		{"not", `{not: ` + component + `}`, property, without, "properties.b", true, true},
		{"if", `{if: ` + component + `, then: {required: [a]}}`, property, without, "properties.b", true, true},
		{"oneOf entry that shares values", `{oneOf: [` + component + `, {type: object, required: [c]}]}`, property, without, "properties.b", true, true},
		{"contains that maxContains counts", `{contains: ` + component + `, maxContains: 1}`, property, without, "properties.b", true, true},
		{"position under a not", `{not: ` + component + `}`, `{prefixItems: [{}, {type: string}]}`, `{prefixItems: [{}]}`, "prefixItems[1]", true, true},
		{"two nots", `{not: {not: ` + component + `}}`, property, without, "properties.b", false, false},
		{"oneOf entry that shares none", `{oneOf: [` + component + `, {type: string}]}`, property, without, "properties.b", false, false},
		{"allOf", `{allOf: [` + component + `]}`, property, without, "properties.b", false, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			graded := func(from, to string, uses ...string) []string {
				doc := func(schema string) string { return useDoc(tt.holder, uses...) + "    C: " + schema + "\n" }
				return gradedSummaries(diffCaseSpecs(t, doc(from), doc(to)))
			}
			removed, added := map[bool]string{false: "warning", true: "error"}, map[bool]string{false: "info", true: "error"}
			at := "document.components.schemas.C." + tt.path
			assert.Equal(t, []string{removed[tt.sent] + " removed " + at}, graded(tt.with, tt.without, "sent"))
			assert.Equal(t, []string{"warning removed " + at}, graded(tt.with, tt.without, "received"))
			assert.Equal(t, []string{added[tt.received] + " added " + at}, graded(tt.without, tt.with, "received"))
			assert.Equal(t, []string{"info added " + at}, graded(tt.without, tt.with, "sent"))
			// Nothing uses S, so what it holds is graded for both ways.
			assert.Equal(t, []string{removed[tt.sent] + " removed " + at}, graded(tt.with, tt.without))
			assert.Equal(t, []string{added[tt.received] + " added " + at}, graded(tt.without, tt.with))
		})
	}
}

// A component no operation reaches is graded by the uses of it in both documents: one
// under a not in either of them turns the grades there.
func TestDiffComponentUnderNotInOneDocument(t *testing.T) {
	const before, after = `{type: object, properties: {a: {type: string}}}`, `{type: object, properties: {a: {type: string}, b: {type: string}}}`
	const under, apart = `{not: {$ref: "REF/C"}}`, `{type: object}`
	for _, tt := range []struct{ name, source, target, want string }{
		{"in the source", under, apart, "error"}, {"in the target", apart, under, "error"}, {"in neither", apart, apart, "info"},
	} {
		doc := func(holder, component string) string {
			return versionDoc("3.1.0", apart, "H: "+holder+"\nC: "+component)
		}
		assert.Contains(t, gradedSummaries(diffCaseSpecs(t, doc(tt.source, before), doc(tt.target, after))),
			tt.want+" added document.components.schemas.C.properties.b", tt.name)
	}
}

// An entry of an allOf that comes or goes is read in the document that has it, where
// alone the component it names can be found.
func TestDiffReadOnlyEntryNamingOneSidedComponent(t *testing.T) {
	for _, tt := range []struct{ keyword, use, removed string }{{"readOnly", "sent", "warning"}, {"writeOnly", "received", "error"}} {
		with := versionDoc("3.1.0", `{allOf: [{type: string}, {$ref: "REF/R"}]}`, "R: {"+tt.keyword+": true}", tt.use)
		without := versionDoc("3.1.0", `{allOf: [{type: string}]}`, "", tt.use)
		assert.Contains(t, gradedSummaries(diffCaseSpecs(t, with, without)), tt.removed+" removed document.components.schemas.S.allOf[1]", tt.keyword)
		assert.Contains(t, gradedSummaries(diffCaseSpecs(t, without, with)), "error added document.components.schemas.S.allOf[1]", tt.keyword)
	}
}

// A $ref changed alike under an if and in a component used by itself and under a not is
// compared once, and is an error at both places.
func TestDiffChangedRefUnderIfAndInComponentUnderNot(t *testing.T) {
	doc := func(name string) string {
		p := `{type: object, properties: {p: {$ref: "#/components/schemas/` + name + `"}}}`
		return useDoc(`{properties: {a: {$ref: "#/components/schemas/A"}}, allOf: [{not: {$ref: "#/components/schemas/A"}}, {if: `+p+`, then: {required: [q]}}]}`, "sent") +
			"    A: " + p + `
    X: {type: object, properties: {a: {}, b: {type: string}}}
    Y: {type: object, properties: {a: {}}}
`
	}
	for range 50 {
		require.Equal(t, []string{
			"error modified document.components.schemas.A.properties.p.$ref",
			"error removed document.components.schemas.A.properties.p.properties.b",
			"error modified document.components.schemas.S.allOf[1].if.properties.p.$ref",
		}, gradedSummaries(diffCaseSpecs(t, doc("X"), doc("Y"))))
	}
}

// A maximum beside exclusiveMaximum: true (OAS 3.0) and that number as the
// exclusiveMaximum (OAS 3.1) are one bound, so neither spelling is a bound removed.
func TestDiffBoundRespelledAsExclusive(t *testing.T) {
	for _, tt := range []struct{ older, newer string }{
		{`{type: integer, maximum: 5, exclusiveMaximum: true}`, `{type: integer, exclusiveMaximum: 5}`},
		{`{type: integer, minimum: 1, exclusiveMinimum: true}`, `{type: integer, exclusiveMinimum: 1.0}`},
	} {
		doc := func(version, schema string) string {
			return strings.Replace(useDoc(schema, "sent", "received"), "openapi: 3.1.0", "openapi: "+version, 1)
		}
		for _, summary := range gradedSummaries(diffCaseSpecs(t, doc("3.0.3", tt.older), doc("3.1.0", tt.newer))) {
			assert.NotContains(t, summary, "imum", tt.older)
		}
		for _, summary := range gradedSummaries(diffCaseSpecs(t, doc("3.1.0", tt.newer), doc("3.0.3", tt.older))) {
			assert.NotContains(t, summary, "imum", tt.newer)
		}
	}
}

// Whether a property or a tuple position defined on one side only breaks anyone
// depends on what the other side asks of a value there.
func TestDiffGradesOnlyWhatIsRefused(t *testing.T) {
	const info, warning, breaks = "info", "warning", "error"
	tests := []struct {
		name string
		// with and without the definition of b, or of the second position
		with, without string
		path          string
		// removing it where it is sent, and adding it where it is received
		removed, added string
		// removing it where it is received and adding it where it is sent, which
		// break where the schema without it takes values the definition refuses by
		// a keyword it writes for what it does not name. Empty where they do not.
		loose string
		// A cell is careful where the change breaks nobody and the differ cannot
		// tell: the definition and what governs the name without it are compared by
		// what they write and not by what they accept, and a sibling allOf entry
		// that names the property, or has a keyword of its own for it, is not read.
	}{
		{"nothing beside it", `{properties: {a: {}, b: {type: integer}}}`, `{properties: {a: {}}}`, ".properties.b", warning, info, ""},
		{"unevaluatedProperties false", `{properties: {a: {}, b: {type: integer}}, unevaluatedProperties: false}`,
			`{properties: {a: {}}, unevaluatedProperties: false}`, ".properties.b", breaks, breaks, ""},
		{"unevaluatedProperties false, defines nothing", `{properties: {b: {type: integer}}, unevaluatedProperties: false}`,
			`{unevaluatedProperties: false}`, ".properties.b", breaks, breaks, ""},
		{"unevaluatedProperties false after additionalProperties true", `{properties: {a: {}, b: {type: integer}}, additionalProperties: true, unevaluatedProperties: false}`,
			`{properties: {a: {}}, additionalProperties: true, unevaluatedProperties: false}`, ".properties.b", warning, info, breaks},
		{"additionalProperties false", `{properties: {a: {}, b: {type: integer}}, additionalProperties: false}`,
			`{properties: {a: {}}, additionalProperties: false}`, ".properties.b", breaks, breaks, ""},
		{"a property that accepts nothing", `{properties: {a: {}, b: false}, additionalProperties: false}`,
			`{properties: {a: {}}, additionalProperties: false}`, ".properties.b", warning, info, ""},
		{"additionalProperties of another type", `{properties: {a: {}, b: {type: integer}}, additionalProperties: {type: string}}`,
			`{properties: {a: {}}, additionalProperties: {type: string}}`, ".properties.b", breaks, breaks, breaks},
		{"additionalProperties alike but for a description", `{properties: {a: {}, b: {type: integer, description: d}}, additionalProperties: {type: integer}}`,
			`{properties: {a: {}}, additionalProperties: {type: integer}}`, ".properties.b", warning, info, ""},
		{"additionalProperties naming the same component", `{properties: {a: {}, b: {$ref: "#/components/schemas/S"}}, additionalProperties: {$ref: "#/components/schemas/S"}}`,
			`{properties: {a: {}}, additionalProperties: {$ref: "#/components/schemas/S"}}`, ".properties.b", warning, info, ""},
		{"additionalProperties alike but for an empty enum", `{properties: {a: {}, b: {type: integer}}, additionalProperties: {type: integer, enum: []}}`,
			`{properties: {a: {}}, additionalProperties: {type: integer, enum: []}}`, ".properties.b", breaks, breaks, careful},
		{"additionalProperties alike but for an extension", `{properties: {a: {}, b: {type: integer, x-nullable: true}}, additionalProperties: {type: integer}}`,
			`{properties: {a: {}}, additionalProperties: {type: integer}}`, ".properties.b", careful, careful, careful},
		{"a property of any type beside an additionalProperties schema", `{properties: {a: {}, b: {}}, additionalProperties: {type: integer}}`,
			`{properties: {a: {}}, additionalProperties: {type: integer}}`, ".properties.b", breaks, breaks, ""},

		{"a blank property beside an additionalProperties schema", `{properties: {a: {}, b: }, additionalProperties: {type: integer}}`,
			`{properties: {a: {}}, additionalProperties: {type: integer}}`, ".properties.b", breaks, breaks, ""},

		{"a pattern that does not match, closed", `{properties: {a: {}, b: {type: integer}}, patternProperties: {"^x-": {}}, additionalProperties: false}`,
			`{properties: {a: {}}, patternProperties: {"^x-": {}}, additionalProperties: false}`, ".properties.b", breaks, breaks, ""},
		{"a pattern that does not match, open", `{properties: {a: {}, b: {type: integer}}}`,
			`{properties: {a: {}}, patternProperties: {"^x-": {type: string}}}`, ".properties.b", warning, info, ""},
		{"a pattern that matches and refuses", `{properties: {a: {}, b: {type: integer}}}`,
			`{properties: {a: {}}, patternProperties: {"^b$": {type: string}}}`, ".properties.b", breaks, breaks, breaks},
		{"a pattern that matches and takes it, closed", `{properties: {a: {}, b: {type: integer}}, patternProperties: {"b$": {type: integer}}, additionalProperties: false}`,
			`{properties: {a: {}}, patternProperties: {"b$": {type: integer}}, additionalProperties: false}`, ".properties.b", warning, info, ""},
		{"a pattern that matches and was asked already", `{properties: {a: {}, b: {type: integer}}, patternProperties: {b: {maximum: 5}}, additionalProperties: false}`,
			`{properties: {a: {}}, patternProperties: {b: {maximum: 5}}, additionalProperties: false}`, ".properties.b", warning, info, breaks},
		{"a pattern that matches and was asked less already", `{properties: {a: {}, b: {type: integer}}, patternProperties: {b: {maxLength: 5}}, additionalProperties: false}`,
			`{properties: {a: {}}, patternProperties: {b: {maxLength: 3}}, additionalProperties: false}`, ".properties.b", careful, careful, breaks},
		{"a pattern that is not worked out, closed", `{properties: {a: {}, b: {type: integer}}, patternProperties: {"^[ab]$": {}}, additionalProperties: false}`,
			`{properties: {a: {}}, patternProperties: {"^[ab]$": {}}, additionalProperties: false}`, ".properties.b", breaks, breaks, breaks},
		{"a pattern that is not worked out and takes anything, open", `{properties: {a: {}, b: {type: integer}}, patternProperties: {"^[ab]$": {}}}`,
			`{properties: {a: {}}, patternProperties: {"^[ab]$": {}}}`, ".properties.b", warning, info, breaks},
		{"a pattern that is not worked out and was asked already, open", `{properties: {a: {}, b: {type: integer}}, patternProperties: {"^[ab]$": {maximum: 5}}}`,
			`{properties: {a: {}}, patternProperties: {"^[ab]$": {maximum: 5}}}`, ".properties.b", warning, info, breaks},
		{"a pattern that is not worked out, open", `{properties: {a: {}, b: {type: integer}}}`,
			`{properties: {a: {}}, patternProperties: {"^[ab]$": {maximum: 5}}}`, ".properties.b", breaks, breaks, breaks},

		{"an open array", `{prefixItems: [{}, {type: integer}]}`, `{prefixItems: [{}]}`, ".prefixItems[1]", warning, info, ""},
		{"items false", `{prefixItems: [{}, {type: integer}], items: false}`, `{prefixItems: [{}], items: false}`, ".prefixItems[1]", breaks, breaks, ""},
		{"items of another type", `{prefixItems: [{}, {type: integer}], items: {type: string}}`, `{prefixItems: [{}], items: {type: string}}`, ".prefixItems[1]", breaks, breaks, breaks},
		{"items alike", `{prefixItems: [{}, {type: integer}], items: {type: integer}}`, `{prefixItems: [{}], items: {type: integer}}`, ".prefixItems[1]", warning, info, ""},
		{"items true before unevaluatedItems false", `{prefixItems: [{}, {type: integer}], items: true, unevaluatedItems: false}`, `{prefixItems: [{}], items: true, unevaluatedItems: false}`, ".prefixItems[1]", warning, info, breaks},
		{"unevaluatedItems false", `{prefixItems: [{}, {type: integer}], unevaluatedItems: false}`, `{prefixItems: [{}], unevaluatedItems: false}`, ".prefixItems[1]", breaks, breaks, ""},
		{"additionalItems false without a tuple before it", `{prefixItems: [{}, {type: integer}], additionalItems: false}`, `{prefixItems: [{}], additionalItems: false}`, ".prefixItems[1]", warning, info, ""},
		{"every position, items false", `{prefixItems: [{type: integer}], items: false}`, `{items: false}`, ".prefixItems", breaks, breaks, ""},
		{"every position, open", `{prefixItems: [{type: integer}]}`, `{title: t}`, ".prefixItems", warning, info, ""},
		{"every position, open, where an allOf entry names them alike", `{prefixItems: [{type: integer}], allOf: [{prefixItems: [{type: integer}]}]}`,
			`{allOf: [{prefixItems: [{type: integer}]}]}`, ".prefixItems", warning, info, ""},
		{"an open tuple", `{items: [{}, {type: integer}]}`, `{items: [{}]}`, ".items[1]", warning, info, ""},
		{"additionalItems false", `{items: [{}, {type: integer}], additionalItems: false}`, `{items: [{}], additionalItems: false}`, ".items[1]", breaks, breaks, ""},
		{"additionalProperties alike", `{properties: {a: {}, b: {type: integer}}, additionalProperties: {type: integer}}`,
			`{properties: {a: {}}, additionalProperties: {type: integer}}`, ".properties.b", warning, info, ""},
		{"a property that accepts anything", `{properties: {a: {}, b: {}}}`, `{properties: {a: {}}}`, ".properties.b", warning, info, ""},
		{"a pattern alike in its place, closed", `{properties: {b: {type: integer}}, additionalProperties: false}`,
			`{patternProperties: {b: {type: integer}}, additionalProperties: false}`, ".properties.b", warning, info, ""},
		{"a property that accepts anything where a pattern is not worked out", `{properties: {a: {}, b: {}}}`,
			`{properties: {a: {}}, patternProperties: {"^[ab]$": {maximum: 5}}}`, ".properties.b", breaks, breaks, ""},
		{"unevaluatedProperties false, an allOf entry names it", `{properties: {b: {type: integer}}, allOf: [{properties: {b: {}}}], unevaluatedProperties: false}`,
			`{allOf: [{properties: {b: {}}}], unevaluatedProperties: false}`, ".properties.b", careful, careful, breaks},
		{"unevaluatedProperties false, an allOf entry may name it", `{properties: {b: {type: integer}}, allOf: [{patternProperties: {"[b]": {}}}], unevaluatedProperties: false}`,
			`{allOf: [{patternProperties: {"[b]": {}}}], unevaluatedProperties: false}`, ".properties.b", careful, careful, breaks},
		{"unevaluatedProperties false, a pattern of an allOf entry names it", `{properties: {b: {type: integer}}, allOf: [{patternProperties: {b: {}}}], unevaluatedProperties: false}`,
			`{allOf: [{patternProperties: {b: {}}}], unevaluatedProperties: false}`, ".properties.b", careful, careful, breaks},
		{"unevaluatedProperties false, an allOf entry names others", `{properties: {b: {type: integer}}, allOf: [{properties: {c: {}}, patternProperties: {"^x-": {}}}], unevaluatedProperties: false}`,
			`{allOf: [{properties: {c: {}}, patternProperties: {"^x-": {}}}], unevaluatedProperties: false}`, ".properties.b", breaks, breaks, ""},
		{"unevaluatedProperties false, an allOf entry has additionalProperties", `{properties: {b: {type: integer}}, allOf: [{additionalProperties: {type: string}}], unevaluatedProperties: false}`,
			`{allOf: [{additionalProperties: {type: string}}], unevaluatedProperties: false}`, ".properties.b", careful, careful, breaks},
		{"unevaluatedProperties false, an allOf entry has its own", `{properties: {b: {type: integer}}, allOf: [{unevaluatedProperties: {type: string}}], unevaluatedProperties: false}`,
			`{allOf: [{unevaluatedProperties: {type: string}}], unevaluatedProperties: false}`, ".properties.b", careful, careful, breaks},
		{"a pattern that is not worked out and asks the same, open", `{properties: {a: {}, b: {type: integer}}, patternProperties: {"^[ab]$": {type: integer}}}`,
			`{properties: {a: {}}, patternProperties: {"^[ab]$": {type: integer}}}`, ".properties.b", warning, info, ""},
		{"unevaluatedItems false, the older tuple names it", `{prefixItems: [{}, {type: integer}], items: [{}, {}, {}], unevaluatedItems: false}`,
			`{prefixItems: [{}], items: [{}, {}, {}], unevaluatedItems: false}`, ".prefixItems[1]", breaks, breaks, breaks},
		{"unevaluatedItems false, an allOf entry names it", `{prefixItems: [{}, {type: integer}], allOf: [{prefixItems: [{}, {}]}], unevaluatedItems: false}`,
			`{prefixItems: [{}], allOf: [{prefixItems: [{}, {}]}], unevaluatedItems: false}`, ".prefixItems[1]", careful, careful, breaks},
		{"unevaluatedItems false, an allOf entry names the one before it", `{prefixItems: [{}, {type: integer}], allOf: [{prefixItems: [{}]}], unevaluatedItems: false}`,
			`{prefixItems: [{}], allOf: [{prefixItems: [{}]}], unevaluatedItems: false}`, ".prefixItems[1]", breaks, breaks, ""},
		{"unevaluatedItems false, a contains of an allOf entry may name it", `{prefixItems: [{}, {type: integer}], allOf: [{contains: {type: string}}], unevaluatedItems: false}`,
			`{prefixItems: [{}], allOf: [{contains: {type: string}}], unevaluatedItems: false}`, ".prefixItems[1]", breaks, breaks, breaks},
		{"unevaluatedItems false, an allOf entry has its own", `{prefixItems: [{}, {type: integer}], allOf: [{unevaluatedItems: {type: string}}], unevaluatedItems: false}`,
			`{prefixItems: [{}], allOf: [{unevaluatedItems: {type: string}}], unevaluatedItems: false}`, ".prefixItems[1]", careful, careful, breaks},
		{"unevaluatedItems false, an allOf entry has items", `{prefixItems: [{}, {type: integer}], allOf: [{items: {type: string}}], unevaluatedItems: false}`,
			`{prefixItems: [{}], allOf: [{items: {type: string}}], unevaluatedItems: false}`, ".prefixItems[1]", careful, careful, breaks},
	}
	// Positions added where no schema applied to the array defined any are graded as a new
	// items is: a request that held any element there can be refused.
	newPositions := map[string]bool{"every position, open": true}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			grade := func(source, target, use, how string) string {
				for _, summary := range gradedSummaries(diffCaseSpecs(t, useDoc(source, use), useDoc(target, use))) {
					if got, ok := strings.CutSuffix(summary, " "+how+" document.components.schemas.S"+tt.path); ok {
						return got
					}
				}
				return "nothing"
			}
			assertGrade(t, tt.removed, grade(tt.with, tt.without, "sent", "removed"), "removed, sent")
			loosened, refused := warning, info
			if tt.loose != "" {
				loosened, refused = tt.loose, tt.loose
			}
			assertGrade(t, loosened, grade(tt.with, tt.without, "received", "removed"), "removed, received")
			assertGrade(t, tt.added, grade(tt.without, tt.with, "received", "added"), "added, received")
			if newPositions[tt.name] {
				refused = breaks
			}
			assertGrade(t, refused, grade(tt.without, tt.with, "sent", "added"), "added, sent")
		})
	}
}

// A property or a tuple position that one side alone defines narrows or widens what
// the other side took under it only where that side writes a keyword for what it
// does not name. Where it writes none, its author has not said that such values are
// part of what the schema describes.
func TestDiffPropertyOnOneSideByWhatIsWritten(t *testing.T) {
	const info, warning, breaks = "info", "warning", "error"
	const b, second = ".properties.b", ".prefixItems[1]"
	for _, tt := range []struct {
		name          string
		with, without string
		path          string
		// adding it where it is sent and where it is received
		addedSent, addedReceived string
		// removing it where it is sent and where it is received
		removedSent, removedReceived string
	}{
		{"nothing written", `{type: object, properties: {b: {type: string}}}`, `{type: object}`, b, info, info, warning, warning},
		{"nothing written, beside another property", `{properties: {a: {}, b: {type: string}}}`, `{properties: {a: {}}}`, b, info, info, warning, warning},
		{"nothing written, a readOnly property", `{properties: {a: {}, b: {type: string, readOnly: true}}}`, `{properties: {a: {}}}`, b, info, info, warning, warning},
		{"nothing written, a property that accepts nothing", `{properties: {a: {}, b: false}}`, `{properties: {a: {}}}`, b, info, info, warning, warning},
		{"additionalProperties true", `{type: object, additionalProperties: true, properties: {b: {type: string}}}`, `{type: object, additionalProperties: true}`, b,
			breaks, info, warning, breaks},
		{"additionalProperties true, a readOnly property", `{additionalProperties: true, properties: {b: {type: string, readOnly: true}}}`, `{additionalProperties: true}`, b,
			breaks, info, warning, breaks},
		{"additionalProperties {}", `{additionalProperties: {}, properties: {b: {type: string}}}`, `{additionalProperties: {}}`, b, breaks, info, warning, breaks},
		{"an additionalProperties schema it satisfies", `{additionalProperties: {type: string}, properties: {b: {type: string}}}`, `{additionalProperties: {type: string}}`, b,
			info, info, warning, warning},
		{"an additionalProperties schema it does not satisfy", `{additionalProperties: {type: string}, properties: {b: {type: integer}}}`, `{additionalProperties: {type: string}}`, b,
			breaks, breaks, breaks, breaks},
		{"additionalProperties false", `{additionalProperties: false, properties: {b: {type: string}}}`, `{additionalProperties: false}`, b, info, breaks, breaks, warning},
		{"unevaluatedProperties true", `{unevaluatedProperties: true, properties: {b: {type: string}}}`, `{unevaluatedProperties: true}`, b, breaks, info, warning, breaks},
		{"unevaluatedProperties false", `{unevaluatedProperties: false, properties: {b: {type: string}}}`, `{unevaluatedProperties: false}`, b, info, breaks, breaks, warning},
		{"a pattern that does not match the name", `{properties: {b: {type: string}}, patternProperties: {"^x-": {type: integer}}}`,
			`{patternProperties: {"^x-": {type: integer}}}`, b, info, info, warning, warning},

		{"no items", `{prefixItems: [{}, {type: string}]}`, `{prefixItems: [{}]}`, second, info, info, warning, warning},
		{"items true", `{prefixItems: [{}, {type: string}], items: true}`, `{prefixItems: [{}], items: true}`, second, breaks, info, warning, breaks},
		{"an items schema it satisfies", `{prefixItems: [{}, {type: string}], items: {type: string}}`, `{prefixItems: [{}], items: {type: string}}`, second,
			info, info, warning, warning},
		{"items false", `{prefixItems: [{}, {type: string}], items: false}`, `{prefixItems: [{}], items: false}`, second, info, breaks, breaks, warning},
		{"unevaluatedItems true", `{prefixItems: [{}, {type: string}], unevaluatedItems: true}`, `{prefixItems: [{}], unevaluatedItems: true}`, second,
			breaks, info, warning, breaks},
		{"an older tuple, no additionalItems", `{items: [{}, {type: string}]}`, `{items: [{}]}`, ".items[1]", info, info, warning, warning},
		{"an older tuple, additionalItems true", `{items: [{}, {type: string}], additionalItems: true}`, `{items: [{}], additionalItems: true}`, ".items[1]",
			breaks, info, warning, breaks},
	} {
		t.Run(tt.name, func(t *testing.T) {
			const where = " document.components.schemas.S"
			for use, want := range map[string][2]string{"sent": {tt.addedSent, tt.removedSent}, "received": {tt.addedReceived, tt.removedReceived}} {
				assert.Equal(t, []string{want[0] + " added" + where + tt.path},
					gradedSummaries(diffCaseSpecs(t, useDoc(tt.without, use), useDoc(tt.with, use))), "added, %s", use)
				assert.Equal(t, []string{want[1] + " removed" + where + tt.path},
					gradedSummaries(diffCaseSpecs(t, useDoc(tt.with, use), useDoc(tt.without, use))), "removed, %s", use)
			}
		})
	}
}

// Every pattern that may match is asked, in any order.
func TestDiffAddedPropertyIsDeterministic(t *testing.T) {
	const rest = `patternProperties: {"^[ab]$": {type: string}, "^[bc]$": {type: integer}, "^[bd]$": {type: integer}}, additionalProperties: {type: integer}}`
	source, target := parseCase(t, useDoc(`{properties: {a: {}}, `+rest, "sent")), parseCase(t, useDoc(`{properties: {a: {}, b: {type: integer}}, `+rest, "sent"))
	d := New()
	d.Mode = ModeBreaking
	for range 50 {
		result, err := d.DiffParsed(source, target)
		require.NoError(t, err)
		require.Equal(t, []string{"error added document.components.schemas.S.properties.b"}, gradedSummaries(result))
	}
}

// What names a position beside the tuple is read in the document without it.
func TestDiffTuplePositionReadsItsDocument(t *testing.T) {
	const at = "document.components.schemas.S.prefixItems[1]"
	doc := func(tuple, entry, use string) string {
		return useDoc(`{prefixItems: `+tuple+`, allOf: [{$ref: "#/components/schemas/Entry"}], unevaluatedItems: false}`, use) + "    Entry: " + entry + "\n"
	}
	const long, short, names, none = `[{}, {type: integer}]`, `[{}]`, `{prefixItems: [{}, {}]}`, `{title: t}`
	assert.Contains(t, gradedSummaries(diffCaseSpecs(t, doc(long, none, "received"), doc(short, names, "received"))), "error removed "+at)
	assert.Contains(t, gradedSummaries(diffCaseSpecs(t, doc(long, names, "received"), doc(short, none, "received"))), "warning removed "+at)
	assert.Contains(t, gradedSummaries(diffCaseSpecs(t, doc(short, names, "sent"), doc(long, none, "sent"))), "error added "+at)
	assert.Contains(t, gradedSummaries(diffCaseSpecs(t, doc(short, none, "sent"), doc(long, names, "sent"))), "info added "+at)
}

func TestPlainPatternMatches(t *testing.T) {
	for _, tt := range []struct {
		pattern        string
		matches, fails []string
	}{
		{"", []string{"", "a"}, nil},
		{"x-", []string{"x-", "ax-b"}, []string{"x", "X-"}},
		{"^x-", []string{"x-", "x-a"}, []string{"ax-", "x"}},
		{"_id$", []string{"_id", "user_id"}, []string{"_id2", "id"}},
		{"^A1$", []string{"A1"}, []string{"A12", "0A1", "a1"}},
	} {
		for want, names := range map[bool][]string{true: tt.matches, false: tt.fails} {
			for _, name := range names {
				matches, known := plainPatternMatches(tt.pattern, name)
				assert.True(t, known, "%q", tt.pattern)
				assert.Equal(t, want, matches, "%q on %q", tt.pattern, name)
			}
		}
	}
	for _, pattern := range []string{"a.b", `\d`, "[ab]", "a|b", "a*", "^^a", "a$$", "(a)", "é", "a$b", "a b", "a/b", "@", "`", "{", ":", "["} {
		_, known := plainPatternMatches(pattern, "a")
		assert.False(t, known, "%q", pattern)
	}
}

// A document read from YAML holds the int 1 where one read from JSON holds a float64.
func TestDiffPropertyCoveredAcrossFormats(t *testing.T) {
	const yamlSpec = `
openapi: 3.1.0
info: {title: T, version: "1"}
paths:
  /a:
    post:
      requestBody: {content: {application/json: {schema: {properties: {b: {enum: [1]}}, additionalProperties: {enum: [1]}}}}}
      responses: {"204": {description: ok}}
`
	const jsonSpec = `{
  "openapi": "3.1.0",
  "info": {"title": "T", "version": "1"},
  "paths": {"/a": {"post": {
    "requestBody": {"content": {"application/json": {"schema": {"additionalProperties": {"enum": [1]}}}}},
    "responses": {"204": {"description": "ok"}}
  }}}
}`
	assert.Equal(t, []string{"warning removed document.paths./a.post.requestBody.content.application/json.schema.properties.b"},
		gradedSummaries(diffCaseSpecs(t, yamlSpec, jsonSpec)))
}

// An edit that also opens or closes the schema: a value stops being accepted by
// what the target asks, and starts being accepted by what the source asked.
func TestDiffDefinitionAndClosingInOneEdit(t *testing.T) {
	for _, tt := range []struct {
		name                 string
		openWith, closedWith string
		open, closed         string
		path                 string
	}{
		{"additionalProperties", `{properties: {b: {type: integer}}}`, `{properties: {b: {type: integer}}, additionalProperties: false}`,
			`{title: t}`, `{additionalProperties: false}`, ".properties.b"},
		{"unevaluatedProperties", `{properties: {b: {type: integer}}}`, `{properties: {b: {type: integer}}, unevaluatedProperties: false}`,
			`{title: t}`, `{unevaluatedProperties: false}`, ".properties.b"},
		{"patternProperties", `{properties: {b: {type: integer}}}`, `{properties: {b: {type: integer}}, patternProperties: {"^x-": {}}, additionalProperties: false}`,
			`{title: t}`, `{patternProperties: {"^x-": {}}, additionalProperties: false}`, ".properties.b"},
		{"items", `{prefixItems: [{type: integer}]}`, `{prefixItems: [{type: integer}], items: false}`, `{title: t}`, `{items: false}`, ".prefixItems"},
		{"unevaluatedItems", `{prefixItems: [{}, {type: integer}]}`, `{prefixItems: [{}, {type: integer}], unevaluatedItems: false}`,
			`{prefixItems: [{}]}`, `{prefixItems: [{}], unevaluatedItems: false}`, ".prefixItems[1]"},
		{"additionalItems", `{items: [{}, {type: integer}]}`, `{items: [{}, {type: integer}], additionalItems: false}`,
			`{items: [{}]}`, `{items: [{}], additionalItems: false}`, ".items[1]"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			at := func(source, target, use string) []string {
				return gradedSummaries(diffCaseSpecs(t, useDoc(source, use), useDoc(target, use)))
			}
			const where = " document.components.schemas.S"
			assert.Contains(t, at(tt.openWith, tt.closed, "sent"), "error removed"+where+tt.path, "removed while closing")
			assert.Contains(t, at(tt.closedWith, tt.open, "sent"), "warning removed"+where+tt.path, "removed while opening")
			assert.Contains(t, at(tt.closed, tt.openWith, "received"), "error added"+where+tt.path, "added while opening")
			assert.Contains(t, at(tt.open, tt.closedWith, "received"), "info added"+where+tt.path, "added while closing")
		})
	}
}

// additionalProperties and items take over from the unevaluated keyword beside
// them, so adding one can accept more and removing one less. Where the schema
// added asks what the unevaluated keyword asked already, the change takes nothing
// from anyone, and the two schemas are not compared for it.
func TestDiffAdditionalBesideUnevaluated(t *testing.T) {
	const info, warning, breaks = "info", "warning", "error"
	for _, tt := range []struct {
		name, without, with                                    string
		path                                                   string
		addedSent, addedReceived, removedSent, removedReceived string
	}{
		{"a schema for false", `{unevaluatedProperties: false}`, `{unevaluatedProperties: false, additionalProperties: {type: string}}`, ".additionalProperties",
			breaks, breaks, breaks, breaks},
		{"true for false", `{unevaluatedProperties: false}`, `{unevaluatedProperties: false, additionalProperties: true}`, ".additionalProperties",
			info, breaks, breaks, info},
		{"a schema for the same schema", `{unevaluatedProperties: {type: string}}`, `{unevaluatedProperties: {type: string}, additionalProperties: {type: string}}`, ".additionalProperties",
			careful, info, warning, careful},
		{"items for false", `{unevaluatedItems: false}`, `{unevaluatedItems: false, items: {type: string}}`, ".items",
			breaks, breaks, breaks, breaks},
		{"items true for false", `{unevaluatedItems: false}`, `{unevaluatedItems: false, items: true}`, ".items",
			warning, breaks, breaks, warning},
	} {
		t.Run(tt.name, func(t *testing.T) {
			const where = " document.components.schemas.S"
			grade := func(source, target, use, how string) string {
				summaries := gradedSummaries(diffCaseSpecs(t, useDoc(source, use), useDoc(target, use)))
				require.Len(t, summaries, 1, "%s, %s", how, use)
				got, ok := strings.CutSuffix(summaries[0], " "+how+where+tt.path)
				require.True(t, ok, summaries[0])
				return got
			}
			assertGrade(t, tt.addedSent, grade(tt.without, tt.with, "sent", "added"), "added, sent")
			assertGrade(t, tt.removedSent, grade(tt.with, tt.without, "sent", "removed"), "removed, sent")
			assertGrade(t, tt.addedReceived, grade(tt.without, tt.with, "received", "added"), "added, received")
			assertGrade(t, tt.removedReceived, grade(tt.with, tt.without, "received", "removed"), "removed, received")
		})
	}
}

// Every position a schema is reached from, with a type that lets one more value
// through (breaking where it is received) and one fewer (where it is sent).
func TestDiffDirectionOfEachPosition(t *testing.T) {
	const s = `{$ref: "#/components/schemas/S"}`
	const content = `{content: {application/json: {schema: ` + s + `}}}`
	const okResponse = `responses: {"204": {description: ok}}`
	response := func(rest string) string {
		return `{responses: {"200": {description: ok, ` + rest + `}}}`
	}
	webhook := func(op string) string { return "webhooks: {w: {post: " + op + "}}" }
	path := func(op string) string { return "paths: {/a: {post: " + op + "}}" }
	callback := func(op string) string {
		return path(`{` + okResponse + `, callbacks: {c: {"{$request.body#/url}": {post: ` + op + `}}}}`)
	}
	component := func(more string) string {
		return `
components:
  ` + more
	}

	tests := []struct {
		name string
		use  string // the document, up to what components.schemas adds
		want direction
	}{
		{"query parameter", path(`{parameters: [{name: p, in: query, schema: ` + s + `}], ` + okResponse + `}`), sent},
		{"path parameter", `paths: {"/a/{p}": {parameters: [{name: p, in: path, required: true, schema: ` + s + `}], get: {` + okResponse + `}}}`, sent},
		{"header parameter", path(`{parameters: [{name: P, in: header, schema: ` + s + `}], ` + okResponse + `}`), sent},
		{"cookie parameter", path(`{parameters: [{name: p, in: cookie, schema: ` + s + `}], ` + okResponse + `}`), sent},
		{"parameter content", path(`{parameters: [{name: p, in: query, content: {application/json: {schema: ` + s + `}}}], ` + okResponse + `}`), sent},
		{"request body", path(`{requestBody: ` + content + `, ` + okResponse + `}`), sent},
		{"request itemSchema", path(`{requestBody: {content: {application/jsonl: {itemSchema: ` + s + `}}}, ` + okResponse + `}`), sent},
		{"request encoding header", path(`{requestBody: {content: {multipart/form-data: {encoding: {f: {headers: {H: {schema: ` + s + `}}}}}}}, ` + okResponse + `}`), sent},
		{"nested encoding header", path(`{requestBody: {content: {multipart/form-data: {encoding: {f: {encoding: {g: {headers: {H: {schema: ` + s + `}}}}}}}}}, ` + okResponse + `}`), sent},
		{"nested itemEncoding header", path(`{requestBody: {content: {multipart/mixed: {itemEncoding: {prefixEncoding: [{headers: {H: {schema: ` + s + `}}}]}}}}, ` + okResponse + `}`), sent},
		{"custom method", `paths: {/a: {additionalOperations: {PURGE: {requestBody: ` + content + `, ` + okResponse + `}}}}`, sent},
		{"response body", path(response(content[1 : len(content)-1])), received},
		{"default response", path(`{responses: {default: {description: ok, ` + content[1:len(content)-1] + `}}}`), received},
		{"response header", path(response(`headers: {H: {schema: ` + s + `}}`)), received},
		{"response header content", path(response(`headers: {H: ` + content + `}`)), received},

		{"webhook request body", webhook(`{requestBody: ` + content + `, ` + okResponse + `}`), received},
		{"webhook parameter", webhook(`{parameters: [{name: p, in: query, schema: ` + s + `}], ` + okResponse + `}`), received},
		{"webhook response body", webhook(response(content[1 : len(content)-1])), sent},
		{"webhook response header", webhook(response(`headers: {H: {schema: ` + s + `}}`)), sent},
		{"callback request body", callback(`{requestBody: ` + content + `, ` + okResponse + `}`), received},
		{"callback response body", callback(response(content[1 : len(content)-1])), sent},
		{"callback of a webhook", webhook(`{` + okResponse + `, callbacks: {c: {"{$request.body#/url}": {post: {requestBody: ` + content + `, ` + okResponse + `}}}}}`), sent},

		{"shared parameter", path(`{parameters: [{$ref: "#/components/parameters/P"}], `+okResponse+`}`) +
			component(`parameters: {P: {name: p, in: query, schema: `+s+`}}`), sent},
		{"shared request body", path(`{requestBody: {$ref: "#/components/requestBodies/B"}, `+okResponse+`}`) +
			component(`requestBodies: {B: `+content+`}`), sent},
		{"shared request body of a webhook", webhook(`{requestBody: {$ref: "#/components/requestBodies/B"}, `+okResponse+`}`) +
			component(`requestBodies: {B: `+content+`}`), received},
		{"shared response", path(`{responses: {"200": {$ref: "#/components/responses/R"}}}`) +
			component(`responses: {R: {description: ok, `+content[1:]+`}`), received},
		{"shared response header", path(response(`headers: {H: {$ref: "#/components/headers/H"}}`)) +
			component(`headers: {H: {schema: `+s+`}}`), received},
		{"shared media type", path(`{requestBody: {content: {application/json: {$ref: "#/components/mediaTypes/M"}}}, `+okResponse+`}`) +
			component(`mediaTypes: {M: {schema: `+s+`}}`), sent},
		{"shared path item of a path", `paths: {/a: {$ref: "#/components/pathItems/I"}}` +
			component(`pathItems: {I: {post: {requestBody: `+content+`, `+okResponse+`}}}`), sent},
		{"shared path item of a webhook", `webhooks: {w: {$ref: "#/components/pathItems/I"}}` +
			component(`pathItems: {I: {post: {requestBody: `+content+`, `+okResponse+`}}}`), received},
		{"shared callback", path(`{`+okResponse+`, callbacks: {c: {$ref: "#/components/callbacks/C"}}}`) +
			component(`callbacks: {C: {"{$request.body#/url}": {post: {requestBody: `+content+`, `+okResponse+`}}}}`), received},
		{"shared callback under another name", path(`{`+okResponse+`, callbacks: {c: {$ref: "#/components/callbacks/D"}}}`) +
			component(`callbacks: {D: {$ref: "#/components/callbacks/C"}, C: {"{$request.body#/url}": {post: {requestBody: `+content+`, `+okResponse+`}}}}`), received},

		{"nothing", `paths: {}`, eitherWay},
		{"a shared response nothing uses", `paths: {}` + component(`responses: {R: {description: ok, `+content[1:]+`}`), eitherWay},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			doc := func(schema string) string {
				head := `
openapi: 3.2.0
info: {title: T, version: "1"}
` + tt.use
				if !strings.Contains(tt.use, "\ncomponents:\n") {
					head += "\ncomponents:"
				}
				return head + `
  schemas:
    S: ` + schema + "\n"
			}
			assertDirection(t, tt.want, doc)
		})
	}
}

// assertDirection checks which way S is used by the grade of a value added to its
// enum, which breaks who receives it, and of one removed, which breaks who sends it.
func assertDirection(t *testing.T, want direction, doc func(schema string) string) {
	t.Helper()
	one, two := doc(`{enum: [a]}`), doc(`{enum: [a, b]}`)
	added, removed := diffCaseSpecs(t, one, two), diffCaseSpecs(t, two, one)
	require.Len(t, added.Changes, 1)
	require.Len(t, removed.Changes, 1)
	var got direction
	if removed.HasBreakingChanges {
		got |= sent
	}
	if added.HasBreakingChanges {
		got |= received
	}
	assert.Equal(t, want, got)
}

// How a component used by S's holder reaches S: through $refs, composition and
// what a discriminator names.
func TestDiffDirectionThroughComponents(t *testing.T) {
	const ops = `
openapi: 3.1.0
info: {title: T, version: "1"}
paths:
  /send:
    post:
      requestBody: {content: {application/json: {schema: {$ref: "#/components/schemas/In"}}}}
      responses: {"200": {description: ok, content: {application/json: {schema: {$ref: "#/components/schemas/Out"}}}}}
components:
  schemas:
`
	const s = `{$ref: "#/components/schemas/S"}`
	tests := []struct {
		name    string
		schemas string
		want    direction
	}{
		{"one hop", `
    In: {type: object}
    Out: {properties: {s: ` + s + `}}`, received},
		{"two hops", `
    In: {type: object}
    Out: {items: {$ref: "#/components/schemas/Middle"}}
    Middle: {properties: {s: ` + s + `}}`, received},
		{"aliases", `
    In: {$ref: "#/components/schemas/Middle"}
    Out: {type: object}
    Middle: ` + s, sent},
		{"allOf", `
    In: {allOf: [` + s + `, {type: object}]}
    Out: {type: object}`, sent},
		{"both sides", `
    In: {properties: {s: ` + s + `}}
    Out: {anyOf: [` + s + `]}`, eitherWay},
		{"both sides through one component", `
    In: {$ref: "#/components/schemas/Middle"}
    Out: {properties: {m: {$ref: "#/components/schemas/Middle"}}}
    Middle: {oneOf: [` + s + `]}`, eitherWay},
		{"a cycle", `
    In: {type: object}
    Out: {properties: {m: {$ref: "#/components/schemas/Middle"}}}
    Middle: {properties: {out: {$ref: "#/components/schemas/Out"}, s: ` + s + `}}`, received},
		{"only from a component nothing uses", `
    In: {type: object}
    Out: {type: object}
    Unused: {properties: {s: ` + s + `}}`, eitherWay},
		{"also from a component nothing uses", `
    In: {type: object}
    Out: {properties: {s: ` + s + `}}
    Unused: {properties: {s: ` + s + `}}`, received},
		{"a place inside it", `
    In: {$ref: "#/components/schemas/S/properties/x"}
    Out: {type: object}`, sent},
		{"a place inside it, percent-encoded", `
    In: {$ref: "#%2Fcomponents%2Fschemas%2FS%2Fproperties%2Fx"}
    Out: {type: object}`, sent},
		{"under not", `
    In: {not: ` + s + `}
    Out: {type: object}`, received},
		{"under not, received", `
    In: {type: object}
    Out: {not: {$ref: "#/components/schemas/Middle"}}
    Middle: {not: ` + s + `}`, received},
		{"under if", `
    In: {if: ` + s + `}
    Out: {type: object}`, eitherWay},
		// From OAS 3.1 a readOnly property is sent as any other is.
		{"a readOnly property of both, under not", `
    In: {not: {properties: {s: {readOnly: true, allOf: [` + s + `]}}}}
    Out: {not: {properties: {s: {readOnly: true, allOf: [` + s + `]}}}}`, eitherWay},
		{"a writeOnly property of both, under not", `
    In: {not: {properties: {s: {writeOnly: true, allOf: [` + s + `]}}}}
    Out: {not: {properties: {s: {writeOnly: true, allOf: [` + s + `]}}}}`, received},
		{"a property of both that is readOnly and writeOnly", `
    In: {properties: {s: {readOnly: true, writeOnly: true, allOf: [` + s + `]}}}
    Out: {properties: {s: {readOnly: true, writeOnly: true, allOf: [` + s + `]}}}`, eitherWay},
		{"a readOnly property of both", `
    In: {properties: {s: {readOnly: true, allOf: [` + s + `]}}}
    Out: {properties: {s: {readOnly: true, allOf: [` + s + `]}}}`, eitherWay},
		{"a writeOnly property of both", `
    In: {properties: {s: {writeOnly: true, allOf: [` + s + `]}}}
    Out: {properties: {s: {writeOnly: true, allOf: [` + s + `]}}}`, sent},
		{"a writeOnly property of both, beside a $ref", `
    In: {$ref: "#/components/schemas/Out"}
    Out: {properties: {s: {$ref: "#/components/schemas/S", writeOnly: true}}}`, sent},

		{"a mapping by default", `
    In: {type: object}
    Out: {discriminator: {propertyName: k, defaultMapping: S}}`, received},
		{"the mapping of a base is not what one subtype can be", `
    In: ` + s + `
    Out: {allOf: [{$ref: "#/components/schemas/Base"}, {properties: {p: {type: string}}}]}
    Base: {discriminator: {propertyName: k, mapping: {s: S}}}`, sent},
		{"an extension of an alias without a discriminator", `
    In: {$ref: "#/components/schemas/Sub"}
    Out: {$ref: "#/components/schemas/Alias"}
    Alias: {$ref: "#/components/schemas/Plain"}
    Plain: {type: object}
    Sub: {allOf: [{$ref: "#/components/schemas/Alias"}, {properties: {s: ` + s + `}}]}`, sent},
		{"a mapping by name", `
    In: {type: object}
    Out: {discriminator: {propertyName: k, mapping: {s: S}}}`, received},
		{"a mapping by reference, in place", `
    In: {items: {discriminator: {propertyName: k, mapping: {s: "#/components/schemas/S"}}}}
    Out: {type: object}`, sent},
		{"a subtype of what is received", `
    In: {type: object}
    Out: {discriminator: {propertyName: k}}
    Middle: {allOf: [{$ref: "#/components/schemas/Out"}, {properties: {s: ` + s + `}}]}`, received},
		{"a subtype beside a $ref", `
    In: {$ref: "#/components/schemas/Middle"}
    Out: {discriminator: {propertyName: k}}
    Middle: {$ref: "#/components/schemas/Out", properties: {s: ` + s + `}}`, eitherWay},
		{"a subtype of a subtype", `
    In: {type: object}
    Out: {$ref: "#/components/schemas/Base"}
    Base: {discriminator: {propertyName: k}}
    Sub: {allOf: [{$ref: "#/components/schemas/Base"}]}
    SubSub: {allOf: [{$ref: "#/components/schemas/Sub"}, {properties: {s: ` + s + `}}]}`, received},
		{"a sibling subtype is not what another subtype can be", `
    In: {$ref: "#/components/schemas/Other"}
    Out: {$ref: "#/components/schemas/Base"}
    Base: {discriminator: {propertyName: k}}
    Other: {allOf: [{$ref: "#/components/schemas/Base"}, {properties: {p: {type: string}}}]}
    Sub: {allOf: [{$ref: "#/components/schemas/Base"}, {properties: {s: ` + s + `}}]}`, received},
		{"an allOf without a discriminator above", `
    In: {$ref: "#/components/schemas/Base"}
    Out: {$ref: "#/components/schemas/Sub"}
    Base: {type: object}
    Sub: {allOf: [{$ref: "#/components/schemas/Base"}, {properties: {s: ` + s + `}}]}`, received},

		{"an anchor", `
    In: {$ref: "#here"}
    Out: {properties: {m: {$ref: "#/components/schemas/Middle"}}}
    Middle: {$anchor: here, properties: {s: ` + s + `}}`, eitherWay},
		{"an anchor elsewhere", `
    In: {$ref: "#here"}
    Out: ` + s + `
    Middle: {$anchor: here}`, received},
		{"an $id", `
    In: {$ref: "https://example.com/middle"}
    Out: {type: object}
    Middle: {$id: "https://example.com/middle", properties: {s: ` + s + `}}`, sent},
		{"a dynamic reference", `
    In: {$dynamicRef: "#here"}
    Out: {type: object}
    Middle: {items: {$dynamicAnchor: here}, properties: {s: ` + s + `}}`, sent},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assertDirection(t, tt.want, func(schema string) string { return ops + tt.schemas[1:] + "\n    S: " + schema + "\n" })
		})
	}
}

// A schema whose allOf names a base with a discriminator takes the subtypes of the
// base, unless it is a subtype itself: one that defines a property of its own. S
// belongs to Sub. Requests hold the schema and responses Sub, and then the reverse.
func TestDiffDirectionThroughDiscriminatedBase(t *testing.T) {
	const base, sub = `{$ref: "#/components/schemas/Base"}`, `{$ref: "#/components/schemas/Sub"}`
	const extends, own = `{allOf: [` + base + `, {properties: {s: {$ref: "#/components/schemas/S"}}}]}`, `{type: object, discriminator: {propertyName: k}}`
	const wrap = `{$ref: "#/components/schemas/Wrap"}`
	// A base that defines the property its discriminator names, and one more.
	const fields = `{type: object, required: [k], properties: {k: {type: string}, n: {type: string}}, discriminator: {propertyName: k}}`
	const mid = `{$ref: "#/components/schemas/Mid"}`
	const belowMid = `{allOf: [` + mid + `, {properties: {s: {$ref: "#/components/schemas/S"}}}]}`
	for _, tt := range []struct {
		name                string
		in, base, sub, wrap string
		want                direction
	}{
		{"the base", base, own, extends, `{}`, eitherWay},
		{"an allOf in place", `{allOf: [` + base + `], nullable: true, description: d}`, own, extends, `{}`, eitherWay},
		{"an allOf in place with more", `{allOf: [` + base + `, {required: [k]}]}`, own, extends, `{}`, eitherWay},
		{"an allOf of a property", `{properties: {p: {allOf: [` + base + `]}}}`, own, extends, `{}`, eitherWay},
		{"an allOf in an allOf", `{items: {allOf: [{allOf: [` + base + `]}]}}`, own, extends, `{}`, eitherWay},
		{"a component that adds nothing", wrap, own, extends, `{type: object, nullable: true, description: d, allOf: [` + base + `]}`, eitherWay},
		{"the same, with the annotation in the allOf", wrap, own, extends, `{allOf: [{description: d}, ` + base + `, {nullable: true}]}`, eitherWay},
		{"the same, one allOf down", wrap, own, extends, `{allOf: [{allOf: [` + base + `]}]}`, eitherWay},
		{"the same, over the base spelled another way", wrap, own, `{allOf: [` + wrap + `, {properties: {s: {$ref: "#/components/schemas/S"}}}]}`, base, eitherWay},
		{"a component that asks more of the base's properties", wrap, own, extends, `{allOf: [` + base + `, {required: [k]}]}`, eitherWay},
		{"the same, beside the allOf", wrap, own, extends, `{allOf: [` + base + `], required: [k]}`, eitherWay},
		{"a component that limits the number of properties", wrap, own, extends, `{allOf: [` + base + `], minProperties: 1}`, eitherWay},
		{"a component that says additionalProperties: true", wrap, own, extends, `{allOf: [` + base + `], additionalProperties: true}`, eitherWay},
		{"a component with a second $ref that defines no property", wrap, own, extends, `{allOf: [` + base + `, {$ref: "#/components/schemas/Named"}]}`, eitherWay},
		{"the same, through a third", wrap, own, extends, `{allOf: [` + base + `, {$ref: "#/components/schemas/NamedAgain"}]}`, eitherWay},
		{"a wrapper of a wrapper", wrap, own, extends, `{allOf: [{$ref: "#/components/schemas/Wrapped"}], maxProperties: 9}`, eitherWay},
		{"a component that says additionalProperties: {}", wrap, own, extends, `{allOf: [` + base + `], additionalProperties: {}}`, eitherWay},
		{"a component that adds nothing to a base with properties", wrap, fields, extends, `{allOf: [` + base + `], minProperties: 1}`, eitherWay},
		{"a wrapper of a subtype, for what extends that", wrap, own, belowMid, `{allOf: [` + mid + `], minProperties: 1}`, eitherWay},
		{"a component that limits a property of the base", wrap, fields, extends, `{allOf: [` + base + `, {properties: {n: {maxLength: 10}}}]}`, eitherWay},
		{"a component that lists the discriminator's values", wrap, fields, extends, `{allOf: [` + base + `], properties: {k: {enum: [Sub, Other]}}}`, eitherWay},
		{"a component that limits a property of the base's base", wrap, own, belowMid, `{allOf: [` + mid + `, {properties: {m: {maxLength: 10}}}]}`, eitherWay},
		{"a component that limits a property the base's base has", wrap, fields, belowMid, `{allOf: [` + mid + `, {properties: {n: {maxLength: 10}}}]}`, eitherWay},
		{"a component whose second $ref repeats a property of the base", wrap, fields, extends, `{allOf: [` + base + `, {$ref: "#/components/schemas/Repeats"}]}`, eitherWay},
		{"a subtype that limits a property of the base too", wrap, fields, extends, `{allOf: [` + base + `, {properties: {n: {maxLength: 10}, bark: {type: boolean}}}]}`, received},
		{"a subtype of a base with properties", wrap, fields, extends, `{allOf: [` + base + `, {properties: {bark: {type: boolean}}}]}`, received},
		{"a subtype", wrap, own, extends, `{allOf: [` + base + `, {type: object, properties: {bark: {type: boolean}}}]}`, received},
		{"a subtype with its property beside the allOf", wrap, own, extends, `{allOf: [` + base + `], properties: {bark: {type: boolean}}}`, received},
		{"a subtype with its property one allOf down", wrap, own, extends, `{allOf: [` + base + `, {allOf: [{properties: {bark: {type: boolean}}}]}]}`, received},
		{"a subtype by patternProperties", wrap, own, extends, `{allOf: [` + base + `, {patternProperties: {"^x-": {type: string}}}]}`, received},
		{"a subtype by a schema for additionalProperties", wrap, own, extends, `{allOf: [` + base + `], additionalProperties: {type: string}}`, received},
		{"a subtype whose property a second $ref defines", wrap, own, extends, `{allOf: [` + base + `, {$ref: "#/components/schemas/Fields"}]}`, received},
		{"a subtype whose second $ref holds patternProperties", wrap, own, extends, `{allOf: [{$ref: "#/components/schemas/Patterned"}, ` + base + `]}`, received},
		{"a subtype whose property a third defines", wrap, own, extends, `{allOf: [` + base + `, {$ref: "#/components/schemas/FieldsAgain"}]}`, received},
		{"a subtype of a wrapper", wrap, own, extends, `{allOf: [{$ref: "#/components/schemas/Wrapped"}, {properties: {bark: {type: boolean}}}]}`, received},
		{"a base without a discriminator", `{allOf: [` + base + `]}`, `{type: object}`, extends, `{}`, received},
		{"a base with its discriminator in an allOf", base, `{allOf: [{title: t}, ` + own + `]}`, extends, `{}`, eitherWay},
		{"a base with its mapping in an allOf", base, `{allOf: [{discriminator: {propertyName: k, mapping: {s: Sub}}}]}`, `{properties: {s: {$ref: "#/components/schemas/S"}}}`, `{}`, eitherWay},
		{"a subtype that names the base one allOf down", base, own, `{allOf: [` + extends + `]}`, `{}`, eitherWay},
	} {
		doc := func(request, response string) func(schema string) string {
			return func(schema string) string {
				return `
openapi: 3.0.3
info: {title: T, version: "1"}
paths:
  /a:
    post:
      requestBody: {content: {application/json: {schema: ` + request + `}}}
      responses: {"200": {description: ok, content: {application/json: {schema: ` + response + `}}}}
components:
  schemas:
    Base: ` + tt.base + `
    Sub: ` + tt.sub + `
    Wrap: ` + tt.wrap + `
    Wrapped: {allOf: [` + base + `], minProperties: 1}
    Mid: {allOf: [` + base + `, {properties: {m: {type: string}}}]}
    Repeats: {properties: {n: {minLength: 1}}}
    Named: {title: t}
    NamedAgain: {allOf: [{$ref: "#/components/schemas/Named"}], required: [k]}
    Fields: {properties: {bark: {type: boolean}}}
    Patterned: {patternProperties: {"^x-": {type: string}}}
    FieldsAgain: {allOf: [{$ref: "#/components/schemas/Fields"}]}
    S: ` + schema + "\n"
			}
		}
		t.Run(tt.name, func(t *testing.T) {
			assertDirection(t, tt.want, doc(tt.in, sub))
		})
		t.Run(tt.name+", received", func(t *testing.T) {
			want := tt.want
			if want == received {
				want = sent
			}
			assertDirection(t, want, doc(sub, tt.in))
		})
	}
}

// Which component is found first to define a property says nothing of the others.
func TestAddsPropertyWhateverTheOrderOfComponents(t *testing.T) {
	parsed := parseCase(t, versionDoc("3.0.3", `{$ref: "REF/Base"}`, `Base: {type: object, properties: {n: {type: string}}, discriminator: {propertyName: k}}
Limits: {allOf: [{$ref: "REF/Base"}, {properties: {n: {maxLength: 10}}}]}
Adds: {allOf: [{$ref: "REF/Base"}, {properties: {n: {maxLength: 10}, bark: {type: boolean}}}]}
Shares: {allOf: [{$ref: "REF/Base"}, {properties: {both: {type: string}}}]}
SharesToo: {allOf: [{$ref: "REF/Base"}, {properties: {both: {type: string}}}]}`))
	for range 50 {
		doc := newRefDoc(parsed)
		w := newUseWalk(&doc)
		assert.False(t, w.addsProperty("Limits"))
		assert.True(t, w.addsProperty("Adds"))
		assert.True(t, w.addsProperty("Shares"))
		assert.True(t, w.addsProperty("SharesToo"))
	}
}

// A keyword beside a $ref applies from OAS 3.1, so a property written there makes a
// subtype only from then on.
func TestDiffDirectionThroughRefWithPropertyBeside(t *testing.T) {
	for _, tt := range []struct {
		version string
		want    direction
	}{
		{"3.0.3", eitherWay},
		{"3.1.0", received},
	} {
		t.Run(tt.version, func(t *testing.T) {
			assertDirection(t, tt.want, func(schema string) string {
				return `
openapi: ` + tt.version + `
info: {title: T, version: "1"}
paths:
  /a:
    post:
      requestBody: {content: {application/json: {schema: {$ref: "#/components/schemas/Dog"}}}}
      responses: {"200": {description: ok, content: {application/json: {schema: {$ref: "#/components/schemas/Cat"}}}}}
components:
  schemas:
    Pet: {type: object, discriminator: {propertyName: k}}
    Cat: {allOf: [{$ref: "#/components/schemas/Pet"}, {properties: {s: {$ref: "#/components/schemas/S"}}}]}
    Dog: {$ref: "#/components/schemas/Pet", properties: {bark: {type: boolean}}}
    S: ` + schema + "\n"
			})
		})
	}
}

// A property written beside a $ref inside the extended schema is one that schema
// defines from OAS 3.1, so a limit on it makes a subtype only before that.
func TestDiffDirectionThroughLimitOnPropertyBesideRef(t *testing.T) {
	for _, tt := range []struct {
		version string
		want    direction
	}{
		{"3.0.3", received},
		{"3.1.0", eitherWay},
	} {
		t.Run(tt.version, func(t *testing.T) {
			assertDirection(t, tt.want, func(schema string) string {
				return `
openapi: ` + tt.version + `
info: {title: T, version: "1"}
paths:
  /a:
    post:
      requestBody: {content: {application/json: {schema: {$ref: "#/components/schemas/Known"}}}}
      responses: {"200": {description: ok, content: {application/json: {schema: {$ref: "#/components/schemas/Cat"}}}}}
components:
  schemas:
    Root: {type: object}
    Pet: {discriminator: {propertyName: k}, allOf: [{$ref: "#/components/schemas/Root", properties: {n: {type: string}}}]}
    Cat: {allOf: [{$ref: "#/components/schemas/Pet"}, {properties: {s: {$ref: "#/components/schemas/S"}}}]}
    Known: {allOf: [{$ref: "#/components/schemas/Pet"}, {properties: {n: {maxLength: 3}}}]}
    S: ` + schema + "\n"
			})
		})
	}
}

// What extends a schema in the middle of a hierarchy is a value of that schema, and
// what stands beside it is not. S belongs to Cat.
func TestDiffDirectionThroughMiddleOfHierarchy(t *testing.T) {
	const animal = `{type: object, discriminator: {propertyName: k}}`
	const extends = `{allOf: [{$ref: "#/components/schemas/BASE"}, {properties: {p: {}}}]}`
	of := func(base string) string { return strings.Replace(extends, "BASE", base, 1) }
	for _, tt := range []struct {
		name, in, out          string
		animal, pet, cat, more string
		want                   direction
	}{
		{"the middle in a request", "Pet", "Cat", animal, of("Animal"), of("Pet"), "", eitherWay},
		{"the middle in a response", "Cat", "Pet", animal, of("Animal"), of("Pet"), "", eitherWay},
		{"the top in a request", "Animal", "Cat", animal, of("Animal"), of("Pet"), "", eitherWay},
		{"one further down", "Pet", "Cat", animal, of("Animal"), of("Tabby"), "    Tabby: " + of("Pet"), eitherWay},
		{"through another name", "Pet", "Cat", animal, of("Alias"), of("Other"), `    Alias: {$ref: "#/components/schemas/Animal"}
    Other: {$ref: "#/components/schemas/Pet"}`, eitherWay},
		{"what stands beside it", "Pet", "Cat", animal, of("Animal"), of("Animal"), "", received},
		{"what it extends", "Dog", "Cat", animal, of("Animal"), of("Pet"), "    Dog: " + strings.Replace(of("Pet"), "p:", "bark:", 1), received},
		{"what it extends, limiting a property of that", "Dog", "Cat", animal, of("Animal"), of("Pet"), "    Dog: " + of("Pet"), eitherWay},
		{"without a discriminator", "Pet", "Cat", `{type: object}`, of("Animal"), of("Pet"), "", received},
		{"in place", "Holder", "Cat", animal, of("Animal"), of("Pet"), "    Holder: {items: " + of("Pet") + "}", eitherWay},
	} {
		t.Run(tt.name, func(t *testing.T) {
			assertDirection(t, tt.want, func(schema string) string {
				return `
openapi: 3.0.3
info: {title: T, version: "1"}
paths:
  /a:
    post:
      requestBody: {content: {a/b: {schema: {$ref: "#/components/schemas/` + tt.in + `"}}}}
      responses: {"200": {description: ok, content: {a/b: {schema: {$ref: "#/components/schemas/` + tt.out + `"}}}}}
components:
  schemas:
    Animal: ` + tt.animal + `
    Pet: ` + tt.pet + `
    Cat: ` + strings.Replace(tt.cat, "{}", `{$ref: "#/components/schemas/S"}`, 1) + `
    S: ` + schema + "\n" + tt.more + "\n"
			})
		})
	}
}

// Before OAS 3.1 a readOnly or writeOnly beside a $ref is ignored, and one on the
// schema the $ref names is read. From 3.1 both are read, and readOnly keeps a
// property out of no request.
func TestDiffReadOnlyBesideRef(t *testing.T) {
	doc := func(version, property, kind string) func(string) string {
		return func(schema string) string {
			return `
openapi: ` + version + `
info: {title: T, version: "1"}
paths:
  /a:
    post:
      requestBody: {content: {application/json: {schema: {$ref: "#/components/schemas/Both"}}}}
      responses: {"200": {description: ok, content: {application/json: {schema: {$ref: "#/components/schemas/Both"}}}}}
components:
  schemas:
    Both: {type: object, properties: {p: ` + property + `}}
    Kind: ` + kind + `
    S: ` + schema + "\n"
		}
	}
	const kind, readOnlyKind = `{items: {$ref: "#/components/schemas/S"}}`, `{readOnly: true, items: {$ref: "#/components/schemas/S"}}`
	const plain, beside = `{$ref: "#/components/schemas/Kind"}`, `{$ref: "#/components/schemas/Kind", readOnly: true}`
	assertDirection(t, eitherWay, doc("3.0.3", beside, kind))
	assertDirection(t, received, doc("3.0.3", plain, readOnlyKind))
	// From OAS 3.1 readOnly keeps a property out of no request, wherever it is written.
	assertDirection(t, eitherWay, doc("3.1.0", beside, kind))
	assertDirection(t, eitherWay, doc("3.1.0", plain, readOnlyKind))

	const writeOnlyKind, besideWriteOnly = `{writeOnly: true, items: {$ref: "#/components/schemas/S"}}`, `{$ref: "#/components/schemas/Kind", writeOnly: true}`
	assertDirection(t, eitherWay, doc("3.0.3", besideWriteOnly, kind))
	assertDirection(t, sent, doc("3.1.0", besideWriteOnly, kind))
	assertDirection(t, sent, doc("3.0.3", plain, writeOnlyKind))
}

// A component sent in one document and received in the other is used both ways by
// the clients of the two.
func TestDiffDirectionIsReadFromBothDocuments(t *testing.T) {
	result := diffCaseSpecs(t, useDoc(`{enum: [a, b]}`, "sent"), useDoc(`{enum: [b, c]}`, "sent", "received"))
	assert.Equal(t, []string{
		"info added document.paths./receive",
		"error added document.components.schemas.S.enum",
		"error removed document.components.schemas.S.enum",
	}, sortedSummaries(result))
	result = diffCaseSpecs(t, useDoc(`{enum: [a, b]}`, "sent", "received"), useDoc(`{enum: [b, c]}`, "sent"))
	assert.Equal(t, []string{
		"critical removed document.paths./receive",
		"error added document.components.schemas.S.enum",
		"error removed document.components.schemas.S.enum",
	}, sortedSummaries(result))
	result = diffCaseSpecs(t, useDoc(`{enum: [a, b]}`, "sent"), useDoc(`{enum: [b, c]}`, "sent"))
	assert.Equal(t, []string{
		"info added document.components.schemas.S.enum",
		"error removed document.components.schemas.S.enum",
	}, sortedSummaries(result))
}

// A place that a property hides from one direction does not hide what follows it.
func TestDiffDirectionIsRestored(t *testing.T) {
	compare := func(source, target string) []string {
		return gradedSummaries(diffCaseSpecs(t, useDoc(source, "sent", "received"), useDoc(target, "sent", "received")))
	}
	const at = " document.components.schemas.S"
	assert.ElementsMatch(t, []string{"info added" + at + ".properties.a.enum", "error added" + at + ".anyOf[1]"},
		compare(`{properties: {a: {writeOnly: true, enum: [a]}}, anyOf: [{type: string}]}`,
			`{properties: {a: {writeOnly: true, enum: [a, b]}}, anyOf: [{type: string}, {type: boolean}]}`))
	assert.ElementsMatch(t, []string{"info removed" + at + ".required[a]", "error modified" + at + ".nullable"},
		compare(`{required: [a], properties: {a: {writeOnly: true}}}`, `{nullable: true, properties: {a: {writeOnly: true}}}`))

	sentOnly := func(source, target string) []string {
		return gradedSummaries(diffCaseSpecs(t, useDoc(source, "sent"), useDoc(target, "sent")))
	}
	assert.ElementsMatch(t, []string{"error added" + at + ".not.enum", "warning removed" + at + ".contains"},
		sentOnly(`{not: {enum: [a]}, contains: {type: string}}`, `{not: {enum: [a, b]}}`))

	// A property hidden in one document alone is used both ways across the two.
	for _, tt := range []struct{ source, target, readOnly string }{
		{`{properties: {a: {readOnly: true, enum: [a, b]}}}`, `{properties: {a: {enum: [a]}}}`, "warning"},
		{`{properties: {a: {enum: [a, b]}}}`, `{properties: {a: {readOnly: true, enum: [a]}}}`, "error"},
	} {
		assert.ElementsMatch(t, []string{tt.readOnly + " modified" + at + ".properties.a.readOnly", "error removed" + at + ".properties.a.enum"},
			sentOnly(tt.source, tt.target))
	}
}

// A reusable parameter, request body, response or path item no operation uses is
// graded as an operation outside a callback would use it.
func TestDiffUnusedComponents(t *testing.T) {
	doc := func(values string) string {
		schema := `{schema: {enum: ` + values + `}}`
		return `
openapi: 3.1.0
info: {title: T, version: "1"}
paths: {}
components:
  parameters: {P: {name: p, in: query, schema: {enum: ` + values + `}}}
  requestBodies: {B: {content: {a/b: ` + schema + `}}}
  responses: {R: {description: ok, content: {a/b: ` + schema + `}}}
  headers: {H: ` + schema + `}
  pathItems: {I: {post: {requestBody: {content: {a/b: ` + schema + `}}, responses: {"200": {description: ok, content: {a/b: ` + schema + `}}}}}}
`
	}
	grades := func(source, target string) map[string]string {
		got := make(map[string]string)
		for _, summary := range gradedSummaries(diffCaseSpecs(t, doc(source), doc(target))) {
			grade, rest, _ := strings.Cut(summary, " ")
			_, path, _ := strings.Cut(rest, "document.components.")
			got[path] = grade
		}
		return got
	}
	const parameter, body, response, header = "parameters.P.schema.enum", "requestBodies.B.content.a/b.schema.enum", "responses.R.content.a/b.schema.enum", "headers.H.schema.enum"
	const itemBody, itemResponse = "pathItems.I.post.requestBody.content.a/b.schema.enum", "pathItems.I.post.responses[200].content.a/b.schema.enum"
	assert.Equal(t, map[string]string{parameter: "info", body: "info", response: "error", header: "error", itemBody: "info", itemResponse: "error"},
		grades(`[a]`, `[a, b]`))
	assert.Equal(t, map[string]string{parameter: "error", body: "error", response: "info", header: "error", itemBody: "error", itemResponse: "info"},
		grades(`[a, b]`, `[a]`))
}

// sortedSummaries is gradedSummaries with the endpoints first.
func sortedSummaries(result *DiffResult) []string {
	var endpoints, rest []string
	for _, summary := range gradedSummaries(result) {
		if strings.Contains(summary, "document.paths.") {
			endpoints = append(endpoints, summary)
		} else {
			rest = append(rest, summary)
		}
	}
	return append(endpoints, rest...)
}

func TestDiffDirectionOAS2(t *testing.T) {
	doc := func(operation, more string) func(string) string {
		return func(schema string) string {
			return `
swagger: "2.0"
info: {title: T, version: "1"}
paths:
  /a:
    post: ` + operation + more + `
definitions:
  S: ` + schema + "\n"
		}
	}
	const s = `{$ref: "#/definitions/S"}`
	const ok = `responses: {"204": {description: ok}}`
	for _, tt := range []struct {
		name            string
		operation, more string
		want            direction
	}{
		{"body parameter", `{parameters: [{name: b, in: body, schema: ` + s + `}], ` + ok + `}`, "", sent},
		{"response schema", `{responses: {"200": {description: ok, schema: ` + s + `}}}`, "", received},
		{"shared body parameter", `{parameters: [{$ref: "#/parameters/B"}], ` + ok + `}`, `
parameters: {B: {name: b, in: body, schema: ` + s + `}}`, sent},
		{"shared response", `{responses: {"200": {$ref: "#/responses/R"}}}`, `
responses: {R: {description: ok, schema: ` + s + `}}`, received},
	} {
		t.Run(tt.name, func(t *testing.T) { assertDirection(t, tt.want, doc(tt.operation, tt.more)) })
	}

	// A discriminator is a property name, and its values name definitions.
	assertDirection(t, received, func(schema string) string {
		return doc(`{responses: {"200": {description: ok, schema: {$ref: "#/definitions/Base"}}}}`, "")(schema) + `
  Base: {type: object, discriminator: kind, required: [kind], properties: {kind: {type: string}}}
  Sub: {allOf: [{$ref: "#/definitions/Base"}, {properties: {s: ` + s + `}}]}
`
	})

	const inline = `
swagger: "2.0"
info: {title: T, version: "1"}
paths:
  /a:
    post:
      parameters:
        - {name: f, in: formData, type: integer}
      responses:
        "200": {description: ok, headers: {H: {type: integer}}}
`
	wider := strings.ReplaceAll(inline, "type: integer", "type: number")
	assert.Equal(t, []string{
		"warning modified document.paths./a.post.parameters[f:formData].type",
		"error modified document.paths./a.post.responses[200].headers.H.type",
	}, gradedSummaries(diffCaseSpecs(t, inline, wider)))
	assert.Equal(t, []string{
		"error modified document.paths./a.post.parameters[f:formData].type",
		"warning modified document.paths./a.post.responses[200].headers.H.type",
	}, gradedSummaries(diffCaseSpecs(t, wider, inline)))

	// Formats are graded as a schema's are.
	formats := func(before, after string) []string {
		return gradedSummaries(diffCaseSpecs(t, strings.Replace(inline, "in: formData,", "in: formData, format: "+before+",", 1),
			strings.Replace(inline, "in: formData,", "in: formData, format: "+after+",", 1)))
	}
	assert.Equal(t, []string{"warning modified document.paths./a.post.parameters[f:formData].format"}, formats("int32", "int64"))
	assert.Equal(t, []string{"error modified document.paths./a.post.parameters[f:formData].format"}, formats("int64", "int32"))

	// A header has to have a type, so one without says nothing about its values.
	untyped := strings.Replace(inline, "H: {type: integer}", "H: {description: h}", 1)
	assert.Contains(t, gradedSummaries(diffCaseSpecs(t, inline, untyped)), "error modified document.paths./a.post.responses[200].headers.H.type")
}

// What an operation asks for and answers with, for a path and for a webhook,
// where the client is the one that answers.
func TestDiffRequirementsByDirection(t *testing.T) {
	doc := func(root, params, body, response string) string {
		return `
openapi: 3.1.0
info: {title: T, version: "1"}
` + root + `:
  /a:
    post:
      parameters: ` + params + `
      ` + body + `
      responses: {"200": {description: ok` + response + `}}
components:
  headers:
    Shared: {required: true, schema: {type: string}}
`
	}
	const optional, required = `[{name: P, in: header, schema: {type: string}}]`, `[{name: P, in: header, required: true, schema: {type: string}}]`
	const json = `requestBody: {content: {application/json: {schema: {type: string}}}}`
	tests := []struct {
		name          string
		source        [3]string
		target        [3]string
		change        string
		path, webhook string
	}{
		{"parameter made required", [3]string{optional}, [3]string{required}, "modified .parameters[P:header].required", "error", "info"},
		{"parameter made optional", [3]string{required}, [3]string{optional}, "modified .parameters[P:header].required", "info", "error"},
		{"required parameter added", [3]string{`[]`}, [3]string{required}, "added .parameters[P:header]", "error", "info"},
		{"optional parameter added", [3]string{`[]`}, [3]string{optional}, "added .parameters[P:header]", "info", "info"},
		{"required parameter removed", [3]string{required}, [3]string{`[]`}, "removed .parameters[P:header]", "error", "error"},
		{"optional parameter removed", [3]string{optional}, [3]string{`[]`}, "removed .parameters[P:header]", "error", "error"},

		{"body made required", [3]string{`[]`, json}, [3]string{`[]`, strings.Replace(json, "{", "{required: true, ", 1)}, "modified .requestBody.required", "error", "info"},
		{"required body added", [3]string{`[]`}, [3]string{`[]`, strings.Replace(json, "{", "{required: true, ", 1)}, "added .requestBody", "error", "info"},
		{"required body removed", [3]string{`[]`, strings.Replace(json, "{", "{required: true, ", 1)}, [3]string{`[]`}, "removed .requestBody", "error", "error"},
		{"optional body removed", [3]string{`[]`, json}, [3]string{`[]`}, "removed .requestBody", "error", "error"},
		{"body media type removed", [3]string{`[]`, strings.Replace(json, "}}}}", "}}, a/b: {}}}", 1)}, [3]string{`[]`, json}, "removed .requestBody.content.a/b", "error", "info"},
		{"body media type added", [3]string{`[]`, json}, [3]string{`[]`, strings.Replace(json, "}}}}", "}}, a/b: {}}}", 1)}, "added .requestBody.content.a/b", "info", "error"},
		{"body schema removed", [3]string{`[]`, json}, [3]string{`[]`, `requestBody: {content: {application/json: {}}}`}, "removed .requestBody.content.application/json.schema", "warning", "error"},
		{"body schema added", [3]string{`[]`, `requestBody: {content: {application/json: {}}}`}, [3]string{`[]`, json}, "added .requestBody.content.application/json.schema", "error", "warning"},

		{"header made required", [3]string{`[]`, "", `, headers: {H: {}}`}, [3]string{`[]`, "", `, headers: {H: {required: true}}`}, "modified .responses[200].headers.H.required", "info", "error"},
		{"header made optional", [3]string{`[]`, "", `, headers: {H: {required: true}}`}, [3]string{`[]`, "", `, headers: {H: {}}`}, "modified .responses[200].headers.H.required", "error", "info"},
		{"optional header added", [3]string{`[]`}, [3]string{`[]`, "", `, headers: {H: {}}`}, "added .responses[200].headers.H", "info", "info"},
		{"required header removed", [3]string{`[]`, "", `, headers: {H: {required: true}}`}, [3]string{`[]`}, "removed .responses[200].headers.H", "error", "error"},
		{"shared required header removed", [3]string{`[]`, "", `, headers: {H: {$ref: "#/components/headers/Shared"}}`}, [3]string{`[]`}, "removed .responses[200].headers.H", "error", "error"},
		{"optional header removed", [3]string{`[]`, "", `, headers: {H: {}}`}, [3]string{`[]`}, "removed .responses[200].headers.H", "error", "error"},
		{"required header added", [3]string{`[]`}, [3]string{`[]`, "", `, headers: {H: {required: true}}`}, "added .responses[200].headers.H", "info", "error"},
		{"error response removed", [3]string{`[]`, "", `}, "410": {description: gone`}, [3]string{`[]`}, "removed .responses[410]", "warning", "error"},
		{"success response removed", [3]string{`[]`, "", `}, "202": {description: later`}, [3]string{`[]`}, "removed .responses[202]", "error", "error"},
		{"response media type removed", [3]string{`[]`, "", `, content: {a/b: {}}`}, [3]string{`[]`}, "removed .responses[200].content.a/b", "error", "error"},
		{"body schema that accepts anything removed", [3]string{`[]`, `requestBody: {content: {a/b: {schema: {}}}}`}, [3]string{`[]`, `requestBody: {content: {a/b: {}}}`}, "removed .requestBody.content.a/b.schema", "warning", "warning"},
		{"body schema that accepts anything added", [3]string{`[]`, `requestBody: {content: {a/b: {}}}`}, [3]string{`[]`, `requestBody: {content: {a/b: {schema: {}}}}`}, "added .requestBody.content.a/b.schema", "warning", "warning"},
		{"response schema that accepts anything removed", [3]string{`[]`, "", `, content: {a/b: {schema: {}}}`}, [3]string{`[]`, "", `, content: {a/b: {}}`}, "removed .responses[200].content.a/b.schema", "warning", "warning"},
		{"response schema that accepts anything added", [3]string{`[]`, "", `, content: {a/b: {}}`}, [3]string{`[]`, "", `, content: {a/b: {schema: {}}}`}, "added .responses[200].content.a/b.schema", "info", "info"},
		{"response schema removed", [3]string{`[]`, "", `, content: {a/b: {schema: {type: string}}}`}, [3]string{`[]`, "", `, content: {a/b: {}}`}, "removed .responses[200].content.a/b.schema", "error", "warning"},
		{"response schema added", [3]string{`[]`, "", `, content: {a/b: {}}`}, [3]string{`[]`, "", `, content: {a/b: {schema: {type: string}}}`}, "added .responses[200].content.a/b.schema", "info", "error"},

		{"header schema added", [3]string{`[]`, "", `, headers: {H: {}}`}, [3]string{`[]`, "", `, headers: {H: {schema: {type: string}}}`}, "added .responses[200].headers.H.schema", "info", "error"},
		{"header schema removed", [3]string{`[]`, "", `, headers: {H: {schema: {type: string}}}`}, [3]string{`[]`, "", `, headers: {H: {}}`}, "removed .responses[200].headers.H.schema", "error", "warning"},
		{"header schema replaced by content", [3]string{`[]`, "", `, headers: {H: {schema: {type: string}}}`}, [3]string{`[]`, "", `, headers: {H: {content: {a/b: {}}}}`}, "removed .responses[200].headers.H.schema", "error", "error"},
		{"header content replaced by a schema", [3]string{`[]`, "", `, headers: {H: {content: {a/b: {}}}}`}, [3]string{`[]`, "", `, headers: {H: {schema: {type: string}}}`}, "added .responses[200].headers.H.schema", "error", "error"},
		{"parameter schema added", [3]string{`[{name: q, in: query}]`}, [3]string{`[{name: q, in: query, schema: {type: string}}]`}, "added .parameters[q:query].schema", "error", "info"},
		{"parameter schema removed", [3]string{`[{name: q, in: query, schema: {type: string}}]`}, [3]string{`[{name: q, in: query}]`}, "removed .parameters[q:query].schema", "warning", "error"},
		{"parameter schema replaced by content", [3]string{`[{name: q, in: query, schema: {type: string}}]`}, [3]string{`[{name: q, in: query, content: {a/b: {}}}]`}, "removed .parameters[q:query].schema", "error", "error"},
		{"parameter content replaced by a schema", [3]string{`[{name: q, in: query, content: {a/b: {}}}]`}, [3]string{`[{name: q, in: query, schema: {type: string}}]`}, "added .parameters[q:query].schema", "error", "error"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for root, want := range map[string]string{"paths": tt.path, "webhooks": tt.webhook} {
				how, suffix, _ := strings.Cut(tt.change, " ")
				assert.Equal(t, []string{want + " " + how + " document." + root + "./a.post" + suffix},
					gradedSummaries(diffCaseSpecs(t, doc(root, tt.source[0], tt.source[1], tt.source[2]), doc(root, tt.target[0], tt.target[1], tt.target[2]))))
			}
		})
	}
}

// Two $refs changed alike, one sent and one received, are graded each for its own
// place, and the same on every run.
func TestDiffRefPairIsGradedPerDirection(t *testing.T) {
	doc := func(name string) string {
		return `
openapi: 3.1.0
info: {title: T, version: "1"}
paths:
  /a:
    post:
      requestBody: {content: {application/json: {schema: {$ref: "#/components/schemas/` + name + `"}}}}
      responses: {"200": {description: ok, content: {application/json: {schema: {$ref: "#/components/schemas/` + name + `"}}}}}
  /b:
    get:
      responses: {"200": {description: ok, content: {application/json: {schema: {$ref: "#/components/schemas/` + name + `"}}}}}
components:
  schemas:
    One: {enum: [a]}
    Two: {enum: [a, b]}
`
	}
	const body = "document.paths./a.post.requestBody.content.application/json.schema"
	const answer = "document.paths./a.post.responses[200].content.application/json.schema"
	want := []string{
		"info modified " + body + ".$ref",
		"info added " + body + ".enum",
		"error modified " + answer + ".$ref",
		"error added " + answer + ".enum",
		"error modified document.paths./b.get.responses[200].content.application/json.schema.$ref",
	}
	for range 50 {
		require.Equal(t, want, gradedSummaries(diffCaseSpecs(t, doc("One"), doc("Two"))))
	}

	// Without severities there is one grade, and the pair is listed once.
	source, target := parseCase(t, doc("One")), parseCase(t, doc("Two"))
	result, err := New().DiffParsed(source, target)
	require.NoError(t, err)
	assert.Len(t, result.Changes, 4)
}

// componentUses returns the direction of each component a document's operations
// reach.
func componentUses(doc *refDoc) map[componentKey]direction { return walkOperations(doc).uses }

func parseCase(t *testing.T, spec string) parser.ParseResult {
	t.Helper()
	parsed, err := parser.New().ParseBytes([]byte(spec))
	require.NoError(t, err)
	require.Empty(t, parsed.Errors)
	return *parsed
}

// Which way a component is used does not depend on the order maps are read in.
func TestDiffDirectionIsDeterministic(t *testing.T) {
	source, target := graphPair(t, 12, 4)
	d := New()
	d.Mode = ModeBreaking
	first, err := d.DiffParsed(source, target)
	require.NoError(t, err)
	require.NotEmpty(t, first.Changes)
	for range 50 {
		again, err := d.DiffParsed(source, target)
		require.NoError(t, err)
		require.Equal(t, first.Changes, again.Changes)
	}
}

// graphPair returns two documents of many operations over schemas that each refer
// to several others, so that every operation reaches every schema. The first half
// of the operations receive and the second half send. Each schema's enum gains a
// value, which asks for the direction of every one.
func graphPair(tb testing.TB, schemas, operations int) (source, target parser.ParseResult) {
	tb.Helper()
	doc := func(values string) parser.ParseResult {
		var b strings.Builder
		b.WriteString("openapi: 3.0.3\ninfo: {title: T, version: \"1\"}\npaths:\n")
		for i := range operations {
			content := fmt.Sprintf(`content: {application/json: {schema: {$ref: "#/components/schemas/S%d"}}}`, i%schemas)
			if i < operations/2 {
				fmt.Fprintf(&b, "  /p%d: {get: {responses: {\"200\": {description: ok, %s}}}}\n", i, content)
			} else {
				fmt.Fprintf(&b, "  /p%d: {post: {requestBody: {%s}, responses: {\"204\": {description: ok}}}}\n", i, content)
			}
		}
		b.WriteString("components:\n  schemas:\n")
		for i := range schemas {
			fmt.Fprintf(&b, "    S%d:\n      type: object\n      properties:\n        v: {type: string, enum: [%s]}\n", i, values)
			for _, step := range []int{1, 2, 3, 5, 7} {
				fmt.Fprintf(&b, "        r%d: {$ref: \"#/components/schemas/S%d\"}\n", step, (i+step)%schemas)
			}
		}
		parsed, err := parser.New().ParseBytes([]byte(b.String()))
		require.NoError(tb, err)
		return *parsed
	}
	return doc("a"), doc("a, b")
}

// Reading the uses of components costs one pass over a document and not one for
// each operation or changed component.
func TestDiffDirectionCostIsLinear(t *testing.T) {
	allocs := func(schemas, operations int) float64 {
		source, _ := graphPair(t, schemas, operations)
		doc := newRefDoc(source)
		return testing.AllocsPerRun(1, func() { require.Len(t, componentUses(&doc), schemas) })
	}
	small, large := allocs(100, 100), allocs(400, 400)
	assert.Less(t, large, 6*small, "four times the document")
}

// A document without a graded change is not read for the uses of its components.
func TestDiffDirectionIsNotWorkedOutUnasked(t *testing.T) {
	source, target := graphPair(t, 20, 20)
	run := func(mode DiffMode, target parser.ParseResult) bool {
		d := New()
		d.Mode = mode
		// The run works on a copy of d, so its parts are driven here.
		d.sourceRefs, d.targetRefs = newRefDoc(source), newRefDoc(target)
		d.diffSchemasUnified(d.sourceRefs.schemas, d.targetRefs.schemas, docpath.RouteOf("s"), &DiffResult{})
		return d.uses != nil
	}
	assert.False(t, run(ModeBreaking, source))
	assert.False(t, run(ModeSimple, target))
	assert.True(t, run(ModeBreaking, target))
}

// Every field of a Schema that holds a schema is followed for its direction. A
// field added to the parser later fails here until eachSubschema reads it.
func TestEachSubschemaReachesEveryField(t *testing.T) {
	child := &parser.Schema{Type: "string"}
	eachSchemaField(child, func(field string, schema *parser.Schema) {
		reached := 0
		eachSubschema(schema, func(got *parser.Schema, _ keyword) {
			if got == child {
				reached++
			}
		})
		assert.Equal(t, 1, reached, field)
	})
}

// So is each for the component its $ref names, and the schema itself stays as it was.
func TestByNameReachesEveryField(t *testing.T) {
	doc := refDoc{schemas: map[string]*parser.Schema{"A": {}}, schemaPrefix: "#/definitions/"}
	child := &parser.Schema{Ref: "#/definitions/A"}
	eachSchemaField(child, func(field string, schema *parser.Schema) {
		refs := func(schema *parser.Schema) (found []string) {
			eachSubschema(schema, func(got *parser.Schema, _ keyword) {
				if got != nil {
					found = append(found, got.Ref)
				}
			})
			return found
		}
		assert.Equal(t, []string{"A"}, refs(doc.byName(schema)), field)
		assert.Equal(t, []string{"#/definitions/A"}, refs(schema), field)
	})
}

// A document built in Go can hold a schema that contains itself, or one in many places.
func TestByNameOfSharedObjects(t *testing.T) {
	doc := refDoc{}
	loop := &parser.Schema{Type: "object"}
	loop.Properties = map[string]*parser.Schema{"a": loop}
	view := doc.byName(loop)
	assert.Same(t, view, view.Properties["a"])

	shared := &parser.Schema{Type: "string"}
	for range 100 {
		shared = &parser.Schema{AllOf: []*parser.Schema{shared, shared}}
	}
	doc.byName(shared)
	assert.Len(t, doc.named, 102)
}

// eachSchemaField calls yield with a schema for each field of one that holds a schema,
// where only that field is set, and holds child.
func eachSchemaField(child *parser.Schema, yield func(field string, schema *parser.Schema)) {
	schemaType := reflect.TypeFor[parser.Schema]()
	for i := range schemaType.NumField() {
		field := schemaType.Field(i)
		var value any
		switch field.Type {
		case reflect.TypeFor[*parser.Schema]():
			value = child
		case reflect.TypeFor[[]*parser.Schema]():
			value = []*parser.Schema{child}
		case reflect.TypeFor[map[string]*parser.Schema]():
			value = map[string]*parser.Schema{"k": child}
		case reflect.TypeFor[any]():
			switch field.Name {
			case "Items", "AdditionalItems", "UnevaluatedItems", "AdditionalProperties", "UnevaluatedProperties":
				value = child
			default:
				continue
			}
		default:
			continue
		}
		schema := &parser.Schema{}
		reflect.ValueOf(schema).Elem().Field(i).Set(reflect.ValueOf(value))
		yield(field.Name, schema)
	}
}

// A document built in Go can hold a schema or a path item that contains itself.
func TestComponentUsesOfCyclicObjects(t *testing.T) {
	loop := &parser.Schema{Type: "object"}
	loop.Properties = map[string]*parser.Schema{"a": loop, "b": loop, "s": {Ref: "#/components/schemas/S"}}
	loop.Not = loop
	item := &parser.PathItem{}
	item.Post = &parser.Operation{
		RequestBody: &parser.RequestBody{Content: map[string]*parser.MediaType{"application/json": {Schema: loop}}},
		Callbacks:   map[string]*parser.Callback{"c": {"x": item}},
	}
	doc := refDoc{paths: parser.Paths{"/a": item}, schemas: map[string]*parser.Schema{"S": {Type: "string"}},
		schemaPrefix: "#/components/schemas/"}
	assert.Equal(t, map[componentKey]direction{
		{schemaComponent, "S"}: sent | received | sentNegated | receivedNegated,
	}, componentUses(&doc))
}

// One schema object can stand both in the allOf of a component and as a schema of its
// own, and a discriminator is followed for the second whichever is read first.
func TestComponentUsesOfSharedObject(t *testing.T) {
	ref := func(name string) *parser.Schema { return &parser.Schema{Ref: "#/components/schemas/" + name} }
	shared := &parser.Schema{AllOf: []*parser.Schema{ref("Base")}, Properties: map[string]*parser.Schema{"p": {Type: "string"}}}
	root := &parser.Schema{Properties: map[string]*parser.Schema{"part": ref("Part"), "whole": ref("Whole")}}
	item := &parser.PathItem{Post: &parser.Operation{
		RequestBody: &parser.RequestBody{Content: map[string]*parser.MediaType{"application/json": {Schema: root}}}}}
	doc := refDoc{paths: parser.Paths{"/a": item}, schemaPrefix: "#/components/schemas/", schemas: map[string]*parser.Schema{
		"S": {Type: "string"}, "Part": {AllOf: []*parser.Schema{shared}}, "Whole": {Items: shared},
		"Base": {Discriminator: &parser.Discriminator{PropertyName: "k", Mapping: map[string]string{"s": "S"}}}}}
	for range 50 {
		require.Equal(t, sent, componentUses(&doc)[componentKey{schemaComponent, "S"}])
	}
	delete(root.Properties, "whole")
	require.Zero(t, componentUses(&doc)[componentKey{schemaComponent, "S"}])
}

// An entry of patternProperties takes the names it matches from what governs the
// others, and adds to what properties and the other patterns ask of theirs.
func TestDiffPatternProperties(t *testing.T) {
	const warning, breaks = "warning", "error"
	for _, tt := range []oneSidedCase{
		{"open", `{patternProperties: {"^x-": {type: string}}}`, `{title: t}`, "", warning, breaks, warning, breaks},
		{"that accepts anything, open", `{patternProperties: {"^x-": {}}}`, `{title: t}`, "", warning, warning, warning, warning},
		{"closed", `{patternProperties: {"^x-": {type: string}}, additionalProperties: false}`, `{additionalProperties: false}`, "", breaks, warning, breaks, warning},
		{"that accepts nothing, closed", `{patternProperties: {"^x-": false}, additionalProperties: false}`, `{additionalProperties: false}`, "", warning, warning, warning, warning},
		{"over a schema alike", `{patternProperties: {"^x-": {type: string}}, additionalProperties: {type: string}}`, `{additionalProperties: {type: string}}`, "", warning, warning, warning, warning},
		{"over another schema", `{patternProperties: {"^x-": {type: string}}, additionalProperties: {type: integer}}`, `{additionalProperties: {type: integer}}`, "", breaks, breaks, breaks, breaks},
		{"closed, a property it does not match", `{properties: {a: {}}, patternProperties: {"^x-": {type: string}}, additionalProperties: false}`,
			`{properties: {a: {}}, additionalProperties: false}`, "", breaks, warning, breaks, warning},
		{"closed, a property it matches", `{properties: {x-a: {}}, patternProperties: {"^x-": {type: string}}, additionalProperties: false}`,
			`{properties: {x-a: {}}, additionalProperties: false}`, "", breaks, breaks, breaks, breaks},
		{"closed, a property it matches alike", `{properties: {x-a: {type: string}}, patternProperties: {"^x-": {type: string}}, additionalProperties: false}`,
			`{properties: {x-a: {type: string}}, additionalProperties: false}`, "", breaks, warning, breaks, warning},
		{"closed, a property it may match", `{properties: {a: {}}, patternProperties: {"[b]": {type: string}}, additionalProperties: false}`,
			`{properties: {a: {}}, additionalProperties: false}`, "[b]", breaks, breaks, breaks, breaks},
		{"closed, beside another pattern", `{patternProperties: {"^x-": {type: string}, b: {type: integer}}, additionalProperties: false}`,
			`{patternProperties: {b: {type: integer}}, additionalProperties: false}`, "", breaks, breaks, breaks, breaks},
		{"closed, beside another pattern alike", `{patternProperties: {"^x-": {type: string}, b: {type: string}}, additionalProperties: false}`,
			`{patternProperties: {b: {type: string}}, additionalProperties: false}`, "", breaks, warning, breaks, warning},
		{"unevaluatedProperties false", `{patternProperties: {"^x-": {type: string}}, unevaluatedProperties: false}`, `{unevaluatedProperties: false}`, "", breaks, warning, breaks, warning},
		{"unevaluatedProperties false, an allOf entry may name it", `{patternProperties: {"^x-": {type: string}}, allOf: [{properties: {x-a: {}}}], unevaluatedProperties: false}`,
			`{allOf: [{properties: {x-a: {}}}], unevaluatedProperties: false}`, "", breaks, breaks, breaks, breaks},
		{"unevaluatedProperties false, an allOf entry has its own", `{patternProperties: {"^x-": {type: string}}, allOf: [{unevaluatedProperties: {type: integer}}], unevaluatedProperties: false}`,
			`{allOf: [{unevaluatedProperties: {type: integer}}], unevaluatedProperties: false}`, "", careful, breaks, careful, breaks},
		{"unevaluatedProperties false, an allOf entry names nothing", `{patternProperties: {"^x-": {type: string}}, allOf: [{required: [x-a]}], unevaluatedProperties: false}`,
			`{allOf: [{required: [x-a]}], unevaluatedProperties: false}`, "", breaks, warning, breaks, warning},
	} {
		t.Run(tt.name, func(t *testing.T) {
			pattern := tt.path
			if pattern == "" {
				pattern = "^x-"
			}
			tt.path = "S.patternProperties." + pattern
			tt.check(t, func(schema, use string) string { return useDoc(schema, use) })
		})
	}

	oneSidedCase{with: `{patternProperties: {"^x-": {}}}`, without: `{title: t}`, path: "Base.patternProperties.^x-",
		removedSent: breaks, removedReceived: warning, addedReceived: breaks, addedSent: warning}.check(t, func(schema, use string) string {
		return useDoc(`{allOf: [{$ref: "#/components/schemas/Base"}], unevaluatedProperties: false}`, use) + "    Base: " + schema + "\n"
	})

	// Which names it can match is asked of every property and pattern, in any order.
	const doc = `{properties: {a: {}, b: {}, c: {type: string}, x-d: {}}, additionalProperties: false`
	source, target := parseCase(t, useDoc(doc+`}`, "sent")), parseCase(t, useDoc(doc+`, patternProperties: {"^x-": {type: string}}}`, "sent"))
	d := New()
	d.Mode = ModeBreaking
	for range 50 {
		result, err := d.DiffParsed(source, target)
		require.NoError(t, err)
		require.Equal(t, []string{"error added document.components.schemas.S.patternProperties.^x-"}, gradedSummaries(result))
	}
}

// A field built in Go with something that is no schema cannot be compared.
func TestDiffUnrecognizedValuesBreak(t *testing.T) {
	d := New()
	d.Mode = ModeBreaking
	odd, plain := 5, &parser.Schema{Type: "string"}
	for _, pair := range [][2]any{{odd, plain}, {plain, odd}} {
		result := &DiffResult{}
		d.diffSchemaUnified(
			&parser.Schema{Items: pair[0], AdditionalProperties: pair[0], AdditionalItems: pair[0], UnevaluatedItems: pair[0], UnevaluatedProperties: pair[0]},
			&parser.Schema{Items: pair[1], AdditionalProperties: pair[1], AdditionalItems: pair[1], UnevaluatedItems: pair[1], UnevaluatedProperties: pair[1]},
			docpath.RouteOf("s"), result)
		assert.Len(t, result.Changes, 5)
		for _, change := range result.Changes {
			assert.Equal(t, SeverityError, change.Severity, change.Path)
		}
	}
}

// A reference that is not followed can lead to anything.
func TestDiffUnreadableRefs(t *testing.T) {
	doc := func(file string) string {
		return strings.ReplaceAll(`
openapi: 3.2.0
info: {title: T, version: "1"}
paths:
  /item: {$ref: "FILE#/i"}
  /a:
    post:
      requestBody: {$ref: "FILE#/b"}
      responses:
        "200": {$ref: "FILE#/r"}
        "201": {description: ok, headers: {H: {$ref: "FILE#/h"}}, content: {a/b: {$ref: "FILE#/m"}}}
`, "FILE", file)
	}
	assert.ElementsMatch(t, []string{
		"error modified document.paths./item.$ref",
		"error modified document.paths./a.post.requestBody.$ref",
		"error modified document.paths./a.post.responses[200].$ref",
		"error modified document.paths./a.post.responses[201].headers.H.$ref",
		"error modified document.paths./a.post.responses[201].content.a/b.$ref",
	}, gradedSummaries(diffCaseSpecs(t, doc("a.yaml"), doc("b.yaml"))))
}

// A Link says nothing about what is sent or received.
func TestDiffUnreadableLinkRef(t *testing.T) {
	doc := func(ref string) string {
		return `
openapi: 3.1.0
info: {title: T, version: "1"}
paths:
  /a: {get: {responses: {"200": {description: ok, links: {l: {$ref: "` + ref + `"}}}}}}
`
	}
	assert.Equal(t, []string{"warning modified document.paths./a.get.responses[200].links.l.$ref"},
		gradedSummaries(diffCaseSpecs(t, doc("a.yaml#/l"), doc("b.yaml#/l"))))
}

// In a webhook the client receives the request body and sends the response.
func TestDiffKeywordsInWebhooks(t *testing.T) {
	const info, warning, breaks = "info", "warning", "error"
	doc := func(body, response string) string {
		return `
openapi: 3.1.0
info: {title: T, version: "1"}
webhooks:
  w:
    post:
      requestBody: {content: {a/b: {schema: ` + body + `}}}
      responses: {"200": {description: ok, content: {a/b: {schema: ` + response + `}}}}
`
	}
	for _, tt := range []struct{ name, source, target, change, body, response string }{
		{"pattern changed", `{pattern: a}`, `{pattern: b}`, "modified .pattern", breaks, breaks},
		{"format added", `{type: string}`, `{type: string, format: uuid}`, "modified .format", warning, breaks},
		{"patternProperties added", `{type: object}`, `{type: object, patternProperties: {a: {type: string}}}`, "added .patternProperties.a", warning, breaks},
		{"then removed", `{if: {type: string}, then: {enum: [a]}}`, `{if: {type: string}}`, "removed .then", breaks, warning},
		{"readOnly set", `{readOnly: false}`, `{readOnly: true}`, "modified .readOnly", warning, breaks},
		{"writeOnly set", `{writeOnly: false}`, `{writeOnly: true}`, "modified .writeOnly", breaks, warning},
		{"contentEncoding added", `{type: string}`, `{type: string, contentEncoding: base64}`, "added .contentEncoding", info, breaks},
		{"oneOf entry added", `{oneOf: [{type: string}]}`, `{oneOf: [{type: string}, {type: integer}]}`, "added .oneOf[1]", breaks, warning},
		{"optional property added", `{properties: {a: {}}}`, `{properties: {a: {}, b: {type: string}}}`, "added .properties.b", info, info},
		{"optional property added beside additionalProperties: true", `{additionalProperties: true, properties: {a: {}}}`, `{additionalProperties: true, properties: {a: {}, b: {type: string}}}`,
			"added .properties.b", info, breaks},
		{"optional property removed", `{properties: {a: {}, b: {type: string}}}`, `{properties: {a: {}}}`, "removed .properties.b", warning, warning},
		{"optional property removed beside additionalProperties: true", `{additionalProperties: true, properties: {a: {}, b: {type: string}}}`, `{additionalProperties: true, properties: {a: {}}}`,
			"removed .properties.b", breaks, warning},
	} {
		t.Run(tt.name, func(t *testing.T) {
			how, path, _ := strings.Cut(tt.change, " ")
			for in, want := range map[string]string{"requestBody": tt.body, "responses[200]": tt.response} {
				schemas := [2][2]string{{tt.source, `{}`}, {tt.target, `{}`}}
				if in != "requestBody" {
					schemas = [2][2]string{{`{}`, tt.source}, {`{}`, tt.target}}
				}
				assert.Equal(t, []string{want + " " + how + " document.webhooks.w.post." + in + ".content.a/b.schema" + path},
					gradedSummaries(diffCaseSpecs(t, doc(schemas[0][0], schemas[0][1]), doc(schemas[1][0], schemas[1][1]))))
			}
		})
	}
}

// An enum of no value has none to name.
func TestDiffEmptyEnumMessages(t *testing.T) {
	message := func(source, target string) string {
		result := diffCaseSpecs(t, useDoc(source), useDoc(target))
		require.Len(t, result.Changes, 1)
		return result.Changes[0].Message
	}
	assert.Equal(t, "enum that allows no value added", message(`{type: string}`, `{type: string, enum: []}`))
	assert.Equal(t, "enum that allows no value removed", message(`{type: string, enum: []}`, `{type: string}`))
	assert.Empty(t, diffCaseSpecs(t, useDoc(`{enum: []}`), useDoc(`{enum: []}`)).Changes)
}

// Enum changes follow the rules of the schema group, a parameter's enum included.
func TestDiffEnumRulesAreSchemaRules(t *testing.T) {
	doc := func(values string) parser.ParseResult {
		return parseCase(t, `
openapi: 3.1.0
info: {title: T, version: "1"}
paths:
  /a:
    get:
      parameters: [{name: q, in: query, schema: {enum: `+values+`}}]
      responses: {"204": {description: ok}}
`)
	}
	grade := func(rules *BreakingRulesConfig) []string {
		d := New()
		d.Mode, d.BreakingRules = ModeBreaking, rules
		result, err := d.DiffParsed(doc(`[a]`), doc(`[a, b]`))
		require.NoError(t, err)
		return gradedSummaries(result)
	}
	ignore := &BreakingChangeRule{Ignore: true}
	assert.Equal(t, []string{"info added document.paths./a.get.parameters[q:query].schema.enum"},
		grade(&BreakingRulesConfig{Parameter: &ParameterRules{Added: ignore}}))
	assert.Empty(t, grade(&BreakingRulesConfig{Schema: &SchemaRules{Added: ignore}}))
}

// A property that accepts anything breaks nothing, but the required entry added with
// it does where it is sent.
func TestDiffAddedPropertyThatIsRequired(t *testing.T) {
	for use, want := range map[string][]string{"sent": {"warning", "error"}, "received": {"info", "info"}, "": {"warning", "error"}} {
		assert.Equal(t, []string{want[0] + " added document.components.schemas.S.properties.n", want[1] + " added document.components.schemas.S.required[n]"},
			gradedSummaries(diffCaseSpecs(t, useDoc(`{type: object}`, use), useDoc(`{type: object, properties: {n: {}}, required: [n]}`, use))), use)
	}
}

// A property that leaves or enters together with its required entry is graded apart
// from the entry, which is a change of its own.
func TestDiffHiddenPropertyWithItsRequiredEntry(t *testing.T) {
	const plain, required = `{properties: {a: {}}}`, `{required: [b], properties: {a: {}}}`
	const at = " document.components.schemas.S"
	for _, tt := range []struct {
		source, target, use string
		want                []string
	}{
		{`{required: [b], properties: {a: {}, b: {readOnly: true}}}`, plain, "sent", []string{"warning removed" + at + ".properties.b", "info removed" + at + ".required[b]"}},
		{`{properties: {a: {}, b: {readOnly: true}}}`, required, "sent", []string{"warning removed" + at + ".properties.b", "error added" + at + ".required[b]"}},
		{plain, `{required: [b], properties: {a: {}, b: {writeOnly: true}}}`, "received", []string{"info added" + at + ".properties.b", "info added" + at + ".required[b]"}},
		{required, `{properties: {a: {}, b: {writeOnly: true}}}`, "received", []string{"info added" + at + ".properties.b", "error removed" + at + ".required[b]"}},
	} {
		assert.Equal(t, tt.want, gradedSummaries(diffCaseSpecs(t, useDoc(tt.source, tt.use), useDoc(tt.target, tt.use))))
	}
}

// A document built in Go can hold a type that names none.
func TestTypeEffectOfUnreadableType(t *testing.T) {
	assert.Equal(t, unknown, typeEffect(5, "string"))
	assert.Equal(t, unknown, typeEffect("string", 5))
}

func TestEffectsOfRelatedValues(t *testing.T) {
	assert.Equal(t, unknown, typeEffect("string", "number"))
	assert.Equal(t, unknown, typeEffect("string", []string{"string"}), "two spellings of one type")
	assert.Equal(t, narrowed, formatEffect("", "int32"))
	assert.Equal(t, widened, formatEffect("int32", ""))
	// A document built in Go can hold a multipleOf that is no positive number.
	assert.NotPanics(t, func() { multipleOfEffect(0, 2) })
	assert.Equal(t, unknown, multipleOfEffect(math.NaN(), 2))
	assert.Equal(t, unknown, multipleOfEffect(2, math.Inf(1)))
}

// sentDoc returns an OAS 3.1 document with the given component schemas and one request body
// for each schema of sent.
func sentDoc(components string, sent ...string) string {
	var b strings.Builder
	b.WriteString("openapi: 3.1.0\ninfo: {title: T, version: \"1\"}\npaths:\n")
	for i, schema := range sent {
		fmt.Fprintf(&b, "  /s%d: {post: {requestBody: {content: {application/json: {schema: %s}}}, responses: {\"204\": {description: ok}}}}\n", i, schema)
	}
	b.WriteString("components:\n  schemas:\n    " + components + "\n")
	return strings.ReplaceAll(b.String(), "REF/", "#/components/schemas/")
}

// A position added after those of an OAS 2.0 tuple is one more position, not the first that the
// array is given, whether the tuple stands in the schema or in one applied beside it.
func TestDiffPositionAddedAfterAnOlderTuple(t *testing.T) {
	own := gradedSummaries(diffCaseSpecs(t, versionDoc("2.0", `{type: array, items: [{}]}`, "", "sent"),
		versionDoc("3.1.0", `{type: array, prefixItems: [{}, {type: string}]}`, "", "sent")))
	assert.Contains(t, own, "info added document.definitions.S.prefixItems")
	beside := gradedSummaries(diffCaseSpecs(t, versionDoc("3.1.0", `{allOf: [{type: array}, {items: [{}]}]}`, "", "sent"),
		versionDoc("3.1.0", `{allOf: [{type: array, prefixItems: [{}, {type: string}]}, {items: [{}]}]}`, "", "sent")))
	assert.Equal(t, []string{"info added document.components.schemas.S.allOf[0].prefixItems"}, beside)
	inline := gradedSummaries(diffCaseSpecs(t, sentDoc("A: {}", `{type: array, items: [{}]}`),
		sentDoc("A: {}", `{type: array, items: [{}], prefixItems: [{}, {type: string}]}`)))
	assert.Equal(t, []string{"info added document.paths./s0.post.requestBody.content.application/json.schema.prefixItems"}, inline)
	entry := gradedSummaries(diffCaseSpecs(t, versionDoc("3.1.0", `{anyOf: [{type: array, items: [{}]}, {type: string}]}`, "", "sent"),
		versionDoc("3.1.0", `{anyOf: [{type: array, items: [{}], prefixItems: [{}, {type: string}]}, {type: string}]}`, "", "sent")))
	assert.Equal(t, []string{"info added document.components.schemas.S.anyOf[0].prefixItems"}, entry)
}

// Positions that another schema defines for some arrays only are new to the others: one entry
// of an anyOf, another use of the component, or a schema behind a reference that is not followed.
func TestDiffFirstPositionsWhereOnlySomeArraysHadThem(t *testing.T) {
	const positions = `{type: array, prefixItems: [{type: string}]}`
	alternative := gradedSummaries(diffCaseSpecs(t, versionDoc("3.1.0", `{anyOf: [`+positions+`, {type: array}]}`, "", "sent"),
		versionDoc("3.1.0", `{anyOf: [`+positions+`, `+positions+`]}`, "", "sent")))
	assert.Equal(t, []string{"error added document.components.schemas.S.anyOf[1].prefixItems"}, alternative)

	otherUse := `{type: object, properties: {x: {$ref: "REF/A"}, y: {allOf: [{$ref: "REF/A"}, ` + positions + `]}}}`
	component := gradedSummaries(diffCaseSpecs(t, sentDoc("A: {type: array}", otherUse),
		sentDoc("A: "+positions, otherUse)))
	assert.Equal(t, []string{"error added document.components.schemas.A.prefixItems"}, component)

	elsewhere := `, y: {allOf: [{$ref: "other.yaml#/X"}, ` + positions + `]}}}`
	unfollowed := gradedSummaries(diffCaseSpecs(t, sentDoc("A: {}", `{type: object, properties: {x: {type: array}`+elsewhere),
		sentDoc("A: {}", `{type: object, properties: {x: `+positions+elsewhere)))
	assert.Equal(t, []string{"error added document.paths./s0.post.requestBody.content.application/json.schema.properties.x.prefixItems"}, unfollowed)

	// Positions that a schema applied to every such array defines alike are not new.
	always := gradedSummaries(diffCaseSpecs(t, versionDoc("3.1.0", `{allOf: [{type: array}, `+positions+`]}`, "", "sent"),
		versionDoc("3.1.0", `{allOf: [`+positions+`, `+positions+`]}`, "", "sent")))
	assert.Equal(t, []string{"info added document.components.schemas.S.allOf[0].prefixItems"}, always)
}

// What an entry of an anyOf applies to every array it takes counts for a schema in that entry,
// though the entry is not for every value of the whole schema. An empty tuple defines no position.
func TestDiffFirstPositionsInsideAnEntry(t *testing.T) {
	const positions = `{type: array, prefixItems: [{type: string}]}`
	path := "document.paths./s0.post.requestBody.content.application/json.schema"
	unwrapped := gradedSummaries(diffCaseSpecs(t, sentDoc("Pair: "+positions, `{anyOf: [{type: array, allOf: [{$ref: "REF/Pair"}]}, {type: "null"}]}`),
		sentDoc("Pair: "+positions, `{anyOf: [`+positions+`, {type: "null"}]}`)))
	assert.Contains(t, unwrapped, "info added "+path+".anyOf[0].prefixItems")
	restated := gradedSummaries(diffCaseSpecs(t, sentDoc("Pair: "+positions, `{anyOf: [{$ref: "REF/Pair"}, {type: "null"}]}`),
		sentDoc("Pair: "+positions, `{anyOf: [{$ref: "REF/Pair", prefixItems: [{type: string}]}, {type: "null"}]}`)))
	assert.Equal(t, []string{"info added " + path + ".anyOf[0].prefixItems"}, restated)

	empty := gradedSummaries(diffCaseSpecs(t, sentDoc("A: {}", `{type: array, items: []}`),
		sentDoc("A: {}", `{type: array, items: [], prefixItems: [{type: string}]}`)))
	assert.Equal(t, []string{"error added " + path + ".prefixItems"}, empty)
}

// A parameter of a path item counts as sent though every operation replaces it: a reference
// into the path item can still lead to it.
func TestDiffPathParameterThatAReferenceLeadsTo(t *testing.T) {
	doc := func(enum string) string {
		return `openapi: 3.1.0
info: {title: T, version: "1"}
paths:
  /a:
    parameters: [{name: q, in: query, schema: {$ref: "#/components/schemas/B"}}]
    get:
      parameters: [{name: q, in: query, schema: {type: integer}}]
      responses: {"204": {description: ok}}
  /b:
    get:
      parameters: [{$ref: "#/paths/~1a/parameters/0"}]
      responses: {"204": {description: ok}}
  /recv:
    get:
      responses: {"200": {description: ok, content: {application/json: {schema: {$ref: "#/components/schemas/B"}}}}}
components:
  schemas:
    B: {type: string, enum: ` + enum + `}
`
	}
	assert.Equal(t, []string{"error removed document.components.schemas.B.enum"}, gradedSummaries(diffCaseSpecs(t, doc("[a, b]"), doc("[a]"))))
}

// A reference that is not followed may lead to any component, also where no operation refers
// to a component of the document.
func TestDiffUnfollowedReferenceWhereNoComponentIsUsed(t *testing.T) {
	doc := func(note string) string {
		return `openapi: 3.1.0
info: {title: T, version: "1"}
paths:
  /a:
    post:
      requestBody: {content: {application/json: {schema: {allOf: [{$ref: "other.yaml#/Base"}], required: [note]}}}}
      responses: {"204": {description: ok}}
components:
  schemas:
    C: {type: object, properties: {id: {type: string}` + note + `}}
`
	}
	assert.Equal(t, []string{"error added document.components.schemas.C.properties.note"},
		gradedSummaries(diffCaseSpecs(t, doc(""), doc(", note: {type: string}"))))
}

// usedDoc is a document of the given OAS 3 version with one operation, whose request body and
// response have the schemas given, where one is. REF/ stands for the start of a reference to a
// component schema.
func usedDoc(version, sent, received, components string) string {
	doc := "openapi: " + version + "\ninfo: {title: T, version: \"1\"}\npaths:\n  /a:\n    post:\n"
	if sent != "" {
		doc += "      requestBody: {content: {application/json: {schema: " + sent + "}}}\n"
	}
	doc += "      responses: {\"200\": {description: ok"
	if received != "" {
		doc += ", content: {application/json: {schema: " + received + "}}"
	}
	doc += "}}\ncomponents:\n  schemas:\n"
	for line := range strings.SplitSeq(strings.Trim(components, "\n"), "\n") {
		doc += "    " + line + "\n"
	}
	return strings.ReplaceAll(doc, "REF/", "#/components/schemas/")
}

// The entry of an anyOf that says a property is writeOnly, and requires it, can give way to
// another entry that says so for other values.
func TestDiffAnnotationMovedToAnotherEntry(t *testing.T) {
	components := func(entries string) string {
		return `
S:
  required: [b]
  properties: {b: {type: string}}
  anyOf: [` + entries + `]
`
	}
	const used = `{$ref: "REF/S"}`
	const y, w = `{required: [kind], properties: {kind: {enum: [y]}}}`, `{required: [kind], properties: {kind: {enum: [w]}}}`
	const x = `{required: [kind], properties: {kind: {enum: [x]}, b: {type: string, writeOnly: true}}}`
	const annotated = `{required: [kind, b], properties: {kind: {enum: [y]}, b: {type: string, writeOnly: true}}}`
	got := gradedSummaries(diffCaseSpecs(t, usedDoc("3.1.0", "", used, components(y+", "+w+", "+x)), usedDoc("3.1.0", "", used, components(annotated+", "+w))))
	assert.Contains(t, got, "error modified document.components.schemas.S.required[b]")
}

// An annotation that one entry writes twice is written once.
func TestDiffAnnotationWrittenTwiceInOneEntry(t *testing.T) {
	components := func(again string) string {
		return `
S:
  required: [b]
  properties: {b: {type: string}}
  anyOf:
    - allOf: [{required: [kind], properties: {kind: {enum: [x]}, b: {readOnly: true}}}` + again + `]
    - {required: [kind], properties: {kind: {enum: [w]}}}
`
	}
	const used = `{$ref: "REF/S"}`
	got := gradedSummaries(diffCaseSpecs(t, usedDoc("3.0.3", used, "", components(`, {properties: {b: {readOnly: true}}}`)), usedDoc("3.0.3", used, "", components(""))))
	assert.Equal(t, []string{"info removed document.components.schemas.S.anyOf[0].allOf[1]"}, got)
}

// Before OAS 3.1 what stands beside a $ref is ignored, so a schema written there uses no
// component.
func TestDiffUseWrittenBesideAnIgnoredReference(t *testing.T) {
	components := func(values string) string {
		return "Plain: {type: object}\nS: {type: string, enum: [" + values + "]}"
	}
	const sent, received = `{$ref: "REF/S"}`, `{$ref: "REF/Plain", properties: {p: {$ref: "REF/S"}}}`
	for version, want := range map[string]string{"3.0.3": "info", "3.1.0": "error"} {
		got := gradedSummaries(diffCaseSpecs(t, usedDoc(version, sent, received, components("a")), usedDoc(version, sent, received, components("a, b"))))
		assert.Equal(t, []string{want + " added document.components.schemas.S.enum"}, got, version)
	}
}

// A contains beside minContains: 0 and no maxContains refuses no array.
func TestDiffContainsThatAsksForNoElement(t *testing.T) {
	const used, plain, at = `{$ref: "REF/S"}`, `S: {type: array}`, " document.components.schemas.S.contains"
	for _, tt := range []struct {
		name, contains                                         string
		sentAdded, sentRemoved, receivedAdded, receivedRemoved string
	}{
		{"one element at least", `contains: {type: string}`, "error", "warning", "info", "error"},
		{"no element", `contains: {type: string}, minContains: 0`, "info", "info", "info", "info"},
		{"no element, and so many at most", `contains: {type: string}, minContains: 0, maxContains: 2`, "error", "warning", "info", "error"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			with := `S: {type: array, ` + tt.contains + `}`
			for uses, want := range map[[2]string][2]string{{used, ""}: {tt.sentAdded, tt.sentRemoved}, {"", used}: {tt.receivedAdded, tt.receivedRemoved}} {
				before, after := usedDoc("3.1.0", uses[0], uses[1], plain), usedDoc("3.1.0", uses[0], uses[1], with)
				assert.Contains(t, gradedSummaries(diffCaseSpecs(t, before, after)), want[0]+" added"+at)
				assert.Contains(t, gradedSummaries(diffCaseSpecs(t, after, before)), want[1]+" removed"+at)
			}
		})
	}
}

// A contains that asks for no element still names the elements it matches, so one added under
// an unevaluatedItems lets through what that refused.
func TestDiffContainsThatAsksForNoElementUnderUnevaluatedItems(t *testing.T) {
	const used = `{$ref: "REF/S"}`
	before := usedDoc("3.1.0", "", used, `S: {type: array, unevaluatedItems: false}`)
	after := usedDoc("3.1.0", "", used, `S: {type: array, unevaluatedItems: false, contains: {type: string}, minContains: 0}`)
	assert.Contains(t, gradedSummaries(diffCaseSpecs(t, before, after)), "error added document.components.schemas.S.contains")
}

// A property whose reference is not followed may be writeOnly, so an entry of a oneOf that
// requires it is not known to refuse the objects another entry takes.
func TestDiffOneOfEntryRequiringAPropertyThatIsNotFollowed(t *testing.T) {
	components := func(property, values string) string {
		return `
K: {type: string}
S:
  oneOf:
    - type: object
      required: [k]
      properties:
        k: {$ref: "` + property + `"}
        z: {type: string` + values + `}
    - type: object
      properties: {o: {}}
      additionalProperties: false
`
	}
	const used, at = `{$ref: "REF/S"}`, " added document.components.schemas.S.oneOf[0].properties.z.enum"
	for property, want := range map[string]string{"REF/K": "info", "./other.yaml#/K": "error"} {
		got := gradedSummaries(diffCaseSpecs(t, usedDoc("3.1.0", "", used, components(property, "")), usedDoc("3.1.0", "", used, components(property, ", enum: [a]"))))
		assert.Equal(t, []string{want + at}, got, property)
	}
}

// A reference to a schema inside a component is read alike with its slashes percent-encoded.
func TestDiffEncodedReferenceIntoAComponent(t *testing.T) {
	components := func(ref, required string) string {
		return `
H: {properties: {p: {type: string, readOnly: true}}}
S:
  type: object` + required + `
  properties:
    q: {$ref: "` + ref + `"}
`
	}
	const used = `{$ref: "REF/S"}`
	for _, ref := range []string{"#/components/schemas/H/properties/p", "#%2Fcomponents%2Fschemas%2FH%2Fproperties%2Fp"} {
		got := gradedSummaries(diffCaseSpecs(t, usedDoc("3.0.3", used, "", components(ref, "")), usedDoc("3.0.3", used, "", components(ref, "\n  required: [q]"))))
		assert.Equal(t, []string{"info added document.components.schemas.S.required[q]"}, got, ref)
	}
}

// An enum with no values allows nothing, wherever in a schema it is written, so a schema that
// holds one is not taken to accept what another written alike does.
func TestDiffPropertyAddedWithAnEmptyEnumInside(t *testing.T) {
	components := func(more string) string {
		return `
S:
  type: object` + more + `
  additionalProperties: {type: object, properties: {x: {}}}
`
	}
	const used, at = `{$ref: "REF/S"}`, " added document.components.schemas.S.properties.b"
	for inside, want := range map[string]string{"{}": "info", "{enum: []}": "error"} {
		after := components("\n  properties:\n    b: {type: object, properties: {x: " + inside + "}}")
		got := gradedSummaries(diffCaseSpecs(t, usedDoc("3.1.0", used, "", components("")), usedDoc("3.1.0", used, "", after)))
		assert.Equal(t, []string{want + at}, got, inside)
	}

	// The other way round the property takes what the rest refused, which a response can hold now.
	rest := func(more string) string {
		return "S:\n  type: object" + more + "\n  additionalProperties: {type: object, properties: {x: {enum: []}}}"
	}
	got := gradedSummaries(diffCaseSpecs(t, usedDoc("3.1.0", "", used, rest("")),
		usedDoc("3.1.0", "", used, rest("\n  properties:\n    b: {type: object, properties: {x: {}}}"))))
	assert.Equal(t, []string{"error" + at}, got)
}

// Two schemas may each leave a property writeOnly for some values, and not for the same ones. An
// entry that requires the property and says so is one more for which the required entry of
// the schema around it does not hold.
func TestDiffAnnotationSaidByOneMoreEntry(t *testing.T) {
	const first = `{type: object, required: [a], properties: {k: {enum: [x, y]}, a: {type: string}}, anyOf: [{properties: {k: {const: x}, a: {writeOnly: true}}}, {properties: {k: {const: y}}}]`
	const second = `, oneOf: [{required: [a], properties: {k: {const: y}, a: {writeOnly: true}}}, {properties: {k: {const: x}}}]`
	const entry = "document.paths./a.post.responses[200].content.application/json.schema.required[a]"
	added := diffCaseSpecs(t, usedDoc("3.1.0", "", first+"}", "X: {}"), usedDoc("3.1.0", "", first+second+"}", "X: {}"))
	require.Contains(t, gradedSummaries(added), "error modified "+entry)
	for _, change := range added.Changes {
		if change.Path == entry {
			assert.Equal(t, `required field "a" may no longer hold for a response: the property is writeOnly now, and whether it was before is not worked out`, change.Message)
		}
	}

	// An entry that says the other annotation is not one more that says this one.
	const other = `, oneOf: [{required: [a], properties: {k: {const: y}, a: {readOnly: true}}}, {properties: {k: {const: x}}}]`
	assert.NotContains(t, gradedSummaries(diffCaseSpecs(t, usedDoc("3.1.0", "", first+"}", "X: {}"), usedDoc("3.1.0", "", first+other+"}", "X: {}"))), "error modified "+entry)

	// Taken away again the entry may hold for more responses, which breaks no client that reads them.
	removed := diffCaseSpecs(t, usedDoc("3.1.0", "", first+second+"}", "X: {}"), usedDoc("3.1.0", "", first+"}", "X: {}"))
	assert.NotContains(t, changePaths(removed), entry+" modified")
}

// Before OAS 3.1 a readOnly property is left out of a request, so there the entry that may hold
// only now is the one that breaks a client.
func TestDiffAnnotationSaidByOneEntryFewer(t *testing.T) {
	const first = `{type: object, required: [a], properties: {k: {enum: [x, y]}, a: {type: string}}, anyOf: [{properties: {k: {enum: [x]}, a: {readOnly: true}}}, {properties: {k: {enum: [y]}}}]`
	const second = `, oneOf: [{required: [a], properties: {k: {enum: [y]}, a: {readOnly: true}}}, {properties: {k: {enum: [x]}}}]`
	const entry = "document.paths./a.post.requestBody.content.application/json.schema.required[a]"
	removed := diffCaseSpecs(t, usedDoc("3.0.3", first+second+"}", "", "X: {}"), usedDoc("3.0.3", first+"}", "", "X: {}"))
	require.Contains(t, gradedSummaries(removed), "error modified "+entry)
	for _, change := range removed.Changes {
		if change.Path == entry {
			assert.Equal(t, `required field "a" may hold for a request now: the property is no longer known to be readOnly`, change.Message)
		}
	}
	added := diffCaseSpecs(t, usedDoc("3.0.3", first+"}", "", "X: {}"), usedDoc("3.0.3", first+second+"}", "", "X: {}"))
	assert.NotContains(t, changePaths(added), entry+" modified")
}

// An annotation can stand on a schema applied to a property, so an entry of a oneOf that
// requires such a property is not known to refuse the objects another entry takes.
func TestDiffOneOfEntryRequiringAPropertyAnnotatedByAnAppliedSchema(t *testing.T) {
	components := func(property, values string) string {
		return `
Both: {readOnly: true, writeOnly: true}
Z: {enum: [` + values + `]}
S:
  oneOf:
    - type: object
      required: [k]
      properties:
        k: ` + property + `
        z: {$ref: "REF/Z"}
    - type: object
      properties: {z: {enum: [a]}}
      additionalProperties: false
`
	}
	const used = `{$ref: "REF/S"}`
	for _, tt := range []struct {
		name, version, property, want string
	}{
		{"no annotation", "3.1.0", `{allOf: [{type: string}]}`, "info"},
		{"writeOnly on the property", "3.1.0", `{writeOnly: true}`, "error"},
		{"writeOnly in an allOf", "3.1.0", `{allOf: [{writeOnly: true}]}`, "error"},
		{"writeOnly in an anyOf", "3.1.0", `{anyOf: [{writeOnly: true}, {type: string}]}`, "error"},
		{"writeOnly in a then", "3.1.0", `{if: {type: string}, then: {writeOnly: true}}`, "error"},
		{"readOnly in an allOf, an annotation alone", "3.1.0", `{allOf: [{readOnly: true}]}`, "info"},
		{"both on the property, which is asked for either way", "3.1.0", `{readOnly: true, writeOnly: true}`, "info"},
		{"a property written with no value", "3.1.0", ``, "info"},
		{"both, one of them in an allOf", "3.1.0", `{readOnly: true, allOf: [{writeOnly: true}]}`, "info"},
		{"either one in an anyOf", "3.1.0", `{anyOf: [{readOnly: true}, {writeOnly: true}]}`, "error"},
		{"both on the component the property names", "3.1.0", `{$ref: "REF/Both"}`, "info"},
		{"both on the component, and writeOnly in an anyOf", "3.1.0", `{$ref: "REF/Both", anyOf: [{writeOnly: true}, {type: string}]}`, "info"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			before := usedDoc(tt.version, "", used, components(tt.property, "a, b"))
			after := usedDoc(tt.version, "", used, components(tt.property, "b"))
			assert.Contains(t, gradedSummaries(diffCaseSpecs(t, before, after)), tt.want+" removed document.components.schemas.Z.enum")
		})
	}
	// Before OAS 3.1 a readOnly property is left out of a request, where the entry that
	// requires it then takes what the other one does once the enum has the value.
	for property, want := range map[string]string{`{allOf: [{type: string}]}`: "info", `{allOf: [{readOnly: true}]}`: "error", `{readOnly: true}`: "error"} {
		before := usedDoc("3.0.3", used, "", components(property, "b"))
		after := usedDoc("3.0.3", used, "", components(property, "a, b"))
		assert.Contains(t, gradedSummaries(diffCaseSpecs(t, before, after)), want+" added document.components.schemas.Z.enum", property)
	}
}

// Before OAS 3.1 what stands beside a $ref is ignored, so a required written there names no
// property, and one added under that name was not described before.
func TestDiffPropertyAddedUnderANameWrittenBesideAnIgnoredReference(t *testing.T) {
	components := func(added, beside string) string {
		return `
Plain: {type: object}
S:
  type: object
  properties: {a: {type: string}` + added + `}
  allOf: [{$ref: "REF/Plain"` + beside + `}]
`
	}
	const used, at = `{$ref: "REF/S"}`, " added document.components.schemas.S.properties.b"
	for _, tt := range []struct{ version, beside, want string }{
		{"3.0.3", "", "info"},
		{"3.0.3", ", required: [b]", "info"},
		{"3.1.0", "", "info"},
		{"3.1.0", ", required: [b]", "error"},
	} {
		before := usedDoc(tt.version, used, "", components("", tt.beside))
		after := usedDoc(tt.version, used, "", components(", b: {type: string}", tt.beside))
		assert.Contains(t, gradedSummaries(diffCaseSpecs(t, before, after)), tt.want+at, tt.version+tt.beside)
	}
}

// A Reference Object ignores what is written beside its $ref, so a schema written there is
// no use of the component it names.
func TestDiffUseWrittenBesideTheRefOfAReferenceObject(t *testing.T) {
	doc := func(version, response, values string) string {
		return `
openapi: ` + version + `
info: {title: T, version: "1"}
paths:
  /a:
    post:
      parameters:
        - {$ref: "#/components/parameters/P"}
      requestBody: {content: {application/json: {schema: {$ref: "#/components/schemas/S"}}}}
      responses:
        "200": ` + response + `
components:
  parameters:
    P: {name: p, in: query, schema: {type: string}}
  headers:
    H: {schema: {type: string}}
  requestBodies:
    B: {content: {application/json: {schema: {type: string}}}}
  responses:
    R: {description: ok}
  schemas:
    S: {enum: [` + values + `]}
`
	}
	const used = `{schema: {$ref: "#/components/schemas/S"}}`
	const at = " added document.components.schemas.S.enum"
	for name, tt := range map[string]struct{ response, want string }{
		"a response that is no reference":      {`{description: ok, content: {application/json: ` + used + `}}`, "error"},
		"content beside a response reference":  {`{$ref: "#/components/responses/R", content: {application/json: ` + used + `}}`, "info"},
		"a header beside a response reference": {`{$ref: "#/components/responses/R", headers: {X: ` + used + `}}`, "info"},
		"a schema beside a header reference":   {`{description: ok, headers: {X: {$ref: "#/components/headers/H", schema: {$ref: "#/components/schemas/S"}}}}`, "info"},
	} {
		for _, version := range []string{"3.0.3", "3.1.0"} {
			got := gradedSummaries(diffCaseSpecs(t, doc(version, tt.response, "a"), doc(version, tt.response, "a, b")))
			assert.Contains(t, got, tt.want+at, name+" at "+version)
		}
	}
}

// The same for a parameter and a request body, where the component is one a response uses.
func TestDiffUseWrittenBesideTheRefOfASentReferenceObject(t *testing.T) {
	doc := func(version, parameter, body, values string) string {
		return `
openapi: ` + version + `
info: {title: T, version: "1"}
paths:
  /a:
    post:
      parameters:
        - ` + parameter + `
      requestBody: ` + body + `
      responses:
        "200": {description: ok, content: {application/json: {schema: {$ref: "#/components/schemas/S"}}}}
components:
  parameters:
    P: {name: p, in: query, schema: {type: string}}
  requestBodies:
    B: {content: {application/json: {schema: {type: string}}}}
  schemas:
    S: {enum: [` + values + `]}
`
	}
	const used = `{$ref: "#/components/schemas/S"}`
	const plainParameter, plainBody = `{$ref: "#/components/parameters/P"}`, `{$ref: "#/components/requestBodies/B"}`
	const at = " removed document.components.schemas.S.enum"
	for name, tt := range map[string]struct{ parameter, body, want string }{
		"a parameter that is no reference":        {`{name: q, in: query, schema: ` + used + `}`, plainBody, "error"},
		"a schema beside a parameter reference":   {`{$ref: "#/components/parameters/P", schema: ` + used + `}`, plainBody, "info"},
		"a body that is no reference":             {plainParameter, `{content: {application/json: {schema: ` + used + `}}}`, "error"},
		"content beside a request body reference": {plainParameter, `{$ref: "#/components/requestBodies/B", content: {application/json: {schema: ` + used + `}}}`, "info"},
	} {
		for _, version := range []string{"3.0.3", "3.1.0"} {
			got := gradedSummaries(diffCaseSpecs(t, doc(version, tt.parameter, tt.body, "a, b"), doc(version, tt.parameter, tt.body, "b")))
			assert.Contains(t, got, tt.want+at, name+" at "+version)
		}
	}
}
