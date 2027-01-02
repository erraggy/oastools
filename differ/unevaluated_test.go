package differ

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/erraggy/oastools/internal/docpath"
	"github.com/erraggy/oastools/internal/maputil"
	"github.com/erraggy/oastools/parser"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// oneSidedCase is a schema that defines something and one that does not.
type oneSidedCase struct {
	name          string
	with, without string
	path          string
	// The grade of removing the definition where it is sent and where it is
	// received, and of adding it where it is received and where it is sent.
	removedSent, removedReceived, addedReceived, addedSent string
}

// careful is the grade wanted where the differ reports an error because it cannot
// rule a break out, though no client breaks: the cases the deep dive lists as what
// the grade does not see. Such a cell is held to a grade that is not below error,
// so that it neither asks for the error nor lets the change go unreported.
const careful = "not below error"

// assertGrade compares a grade with the one wanted.
func assertGrade(t *testing.T, want, got string, msgAndArgs ...any) {
	t.Helper()
	if want != careful {
		assert.Equal(t, want, got, msgAndArgs...)
		return
	}
	assert.Contains(t, []string{SeverityError.String(), SeverityCritical.String()}, got, msgAndArgs...)
}

func (tt oneSidedCase) check(t *testing.T, doc func(schema, use string) string) {
	t.Helper()
	grade := func(source, target, use, how string) string {
		for _, summary := range gradedSummaries(diffCaseSpecs(t, doc(source, use), doc(target, use))) {
			if got, ok := strings.CutSuffix(summary, " "+how+" document.components.schemas."+tt.path); ok {
				return got
			}
		}
		return "nothing"
	}
	assertGrade(t, tt.removedSent, grade(tt.with, tt.without, "sent", "removed"), "removed, sent")
	assertGrade(t, tt.removedReceived, grade(tt.with, tt.without, "received", "removed"), "removed, received")
	assertGrade(t, tt.addedReceived, grade(tt.without, tt.with, "received", "added"), "added, received")
	assertGrade(t, tt.addedSent, grade(tt.without, tt.with, "sent", "added"), "added, sent")
}

// What a schema applied in place names is not left to an unevaluated keyword
// around it, so naming less there makes that keyword refuse more.
func TestDiffUnevaluatedAroundInlineSchemas(t *testing.T) {
	const info, warning, breaks = "info", "warning", "error"
	tests := []oneSidedCase{
		{"property of an allOf entry", `{allOf: [{properties: {a: {}, b: {type: string}}}], unevaluatedProperties: false}`,
			`{allOf: [{properties: {a: {}}}], unevaluatedProperties: false}`, "S.allOf[0].properties.b", breaks, warning, breaks, info},
		{"property of an anyOf entry", `{anyOf: [{properties: {a: {}, b: {type: string}}}], unevaluatedProperties: false}`,
			`{anyOf: [{properties: {a: {}}}], unevaluatedProperties: false}`, "S.anyOf[0].properties.b", breaks, warning, breaks, info},
		{"property of a then", `{if: {required: [a]}, then: {properties: {a: {}, b: {type: string}}}, unevaluatedProperties: false}`,
			`{if: {required: [a]}, then: {properties: {a: {}}}, unevaluatedProperties: false}`, "S.then.properties.b", breaks, warning, breaks, info},
		{"property of an if", `{if: {properties: {a: {}, b: {type: string}}}, unevaluatedProperties: false}`,
			`{if: {properties: {a: {}}}, unevaluatedProperties: false}`, "S.if.properties.b", breaks, breaks, breaks, breaks},
		{"property of an if that accepts anything", `{if: {properties: {a: {}, b: {}}}, unevaluatedProperties: false}`,
			`{if: {properties: {a: {}}}, unevaluatedProperties: false}`, "S.if.properties.b", breaks, breaks, breaks, breaks},
		{"property of an else", `{if: {required: [a]}, else: {properties: {a: {}, b: {type: string}}}, unevaluatedProperties: false}`,
			`{if: {required: [a]}, else: {properties: {a: {}}}, unevaluatedProperties: false}`, "S.else.properties.b", breaks, warning, breaks, info},
		{"property of a $defs entry", `{$defs: {D: {properties: {a: {}, b: {type: string}}}}, unevaluatedProperties: false}`,
			`{$defs: {D: {properties: {a: {}}}}, unevaluatedProperties: false}`, "S.$defs.D.properties.b", breaks, warning, breaks, info},
		{"then that goes with its if", `{if: {required: [a]}, then: {maxLength: 3}}`, `{title: t}`, "S.then", warning, breaks, warning, breaks},
		{"else that goes with its if", `{if: {required: [a]}, else: {maxLength: 3}}`, `{title: t}`, "S.else", warning, breaks, warning, breaks},
		{"if with a then that names a property", `{if: {required: [a]}, then: {properties: {a: {}}}, unevaluatedProperties: false}`,
			`{title: t, unevaluatedProperties: false}`, "S.if", breaks, breaks, breaks, breaks},
		{"if with an else that names a property", `{if: {required: [a]}, else: {properties: {a: {}}}, unevaluatedProperties: false}`,
			`{else: {properties: {a: {}}}, unevaluatedProperties: false}`, "S.if", breaks, breaks, breaks, breaks},
		{"if that names a property", `{if: {properties: {a: {}}}, then: {required: [a]}, unevaluatedProperties: false}`,
			`{title: t, unevaluatedProperties: false}`, "S.if", breaks, breaks, breaks, breaks},
		{"property of a dependentSchemas entry", `{dependentSchemas: {a: {properties: {b: {type: string}}}}, unevaluatedProperties: false}`,
			`{dependentSchemas: {a: {properties: {}}}, unevaluatedProperties: false}`, "S.dependentSchemas.a.properties.b", breaks, warning, breaks, info},
		{"property two entries down", `{allOf: [{allOf: [{properties: {b: {type: string}}}]}], unevaluatedProperties: false}`,
			`{allOf: [{allOf: [{title: t}]}], unevaluatedProperties: false}`, "S.allOf[0].allOf[0].properties.b", breaks, warning, breaks, info},
		{"property a pattern beside it names", `{allOf: [{properties: {b: {type: string}}, patternProperties: {b: {}}}], unevaluatedProperties: false}`,
			`{allOf: [{patternProperties: {b: {}}}], unevaluatedProperties: false}`, "S.allOf[0].properties.b", warning, breaks, info, breaks},
		{"property left to what takes it", `{allOf: [{properties: {b: {type: string}}}], unevaluatedProperties: {type: string}}`,
			`{allOf: [{title: t}], unevaluatedProperties: {type: string}}`, "S.allOf[0].properties.b", warning, warning, info, info},
		{"property left to what does not take it", `{allOf: [{properties: {b: {type: string}}}], unevaluatedProperties: {type: integer}}`,
			`{allOf: [{title: t}], unevaluatedProperties: {type: integer}}`, "S.allOf[0].properties.b", breaks, breaks, breaks, breaks},
		{"property that additionalProperties around it names", `{allOf: [{properties: {b: {type: string}}}], additionalProperties: true, unevaluatedProperties: false}`,
			`{allOf: [{title: t}], additionalProperties: true, unevaluatedProperties: false}`, "S.allOf[0].properties.b", warning, breaks, info, breaks},
		{"property that a nearer unevaluatedProperties takes", `{allOf: [{allOf: [{properties: {b: {type: string}}}], unevaluatedProperties: true}], unevaluatedProperties: false}`,
			`{allOf: [{allOf: [{title: t}], unevaluatedProperties: true}], unevaluatedProperties: false}`, "S.allOf[0].allOf[0].properties.b", warning, breaks, info, breaks},
		{"property that is false", `{allOf: [{properties: {b: false}}], unevaluatedProperties: false}`,
			`{allOf: [{title: t}], unevaluatedProperties: false}`, "S.allOf[0].properties.b", warning, warning, info, info},
		{"property of a property's own object", `{properties: {p: {allOf: [{properties: {b: {type: string}}}]}}, unevaluatedProperties: false}`,
			`{properties: {p: {allOf: [{title: t}]}}, unevaluatedProperties: false}`, "S.properties.p.allOf[0].properties.b", warning, warning, info, info},
		// The keyword around the not refuses every object with the property, which is
		// not read for a change under the not.
		{"property under a not", `{not: {properties: {b: {type: string}}}, unevaluatedProperties: false}`,
			`{not: {title: t}, unevaluatedProperties: false}`, "S.not.properties.b", careful, warning, careful, info},

		{"allOf entry that names a property", `{allOf: [{title: t}, {properties: {b: {}}}], unevaluatedProperties: false}`,
			`{allOf: [{title: t}], unevaluatedProperties: false}`, "S.allOf[1]", breaks, breaks, breaks, breaks},
		{"allOf entry that names none", `{allOf: [{title: t}, {required: [b]}], unevaluatedProperties: false}`,
			`{allOf: [{title: t}], unevaluatedProperties: false}`, "S.allOf[1]", info, breaks, info, breaks},
		{"allOf entry that names a property, open", `{allOf: [{title: t}, {properties: {b: {}}}]}`,
			`{allOf: [{title: t}]}`, "S.allOf[1]", info, breaks, info, breaks},
		{"allOf entry that names elements beside unevaluatedProperties", `{allOf: [{title: t}, {prefixItems: [{}]}], unevaluatedProperties: false}`,
			`{allOf: [{title: t}], unevaluatedProperties: false}`, "S.allOf[1]", info, breaks, info, breaks},
		{"allOf entry that names elements", `{allOf: [{title: t}, {prefixItems: [{}]}], unevaluatedItems: false}`,
			`{allOf: [{title: t}], unevaluatedItems: false}`, "S.allOf[1]", breaks, breaks, breaks, breaks},
		{"allOf entry naming a component with properties", `{allOf: [{title: t}, {$ref: "#/components/schemas/Named"}], unevaluatedProperties: false}`,
			`{allOf: [{title: t}], unevaluatedProperties: false}`, "S.allOf[1]", breaks, breaks, breaks, breaks},
		{"allOf entry naming a component without", `{allOf: [{title: t}, {$ref: "#/components/schemas/Unnamed"}], unevaluatedProperties: false}`,
			`{allOf: [{title: t}], unevaluatedProperties: false}`, "S.allOf[1]", info, breaks, info, breaks},
		{"only anyOf entry", `{anyOf: [{properties: {b: {}}}], unevaluatedProperties: false}`,
			`{title: t, unevaluatedProperties: false}`, "S.anyOf[0]", breaks, breaks, breaks, breaks},
		{"dependentSchemas entry", `{dependentSchemas: {a: {properties: {b: {}}}}, unevaluatedProperties: false}`,
			`{title: t, unevaluatedProperties: false}`, "S.dependentSchemas.a", breaks, breaks, breaks, breaks},
		{"contains", `{contains: {type: string}, unevaluatedItems: false}`,
			`{title: t, unevaluatedItems: false}`, "S.contains", breaks, breaks, breaks, breaks},

		{"tuple position of an allOf entry", `{allOf: [{prefixItems: [{}, {type: string}]}], unevaluatedItems: false}`,
			`{allOf: [{prefixItems: [{}]}], unevaluatedItems: false}`, "S.allOf[0].prefixItems[1]", breaks, warning, breaks, info},
		{"items of an allOf entry", `{allOf: [{items: {type: string}}], unevaluatedItems: false}`,
			`{allOf: [{title: t}], unevaluatedItems: false}`, "S.allOf[0].items", breaks, breaks, breaks, breaks},
		{"additionalProperties of an allOf entry", `{allOf: [{additionalProperties: true}], unevaluatedProperties: false}`,
			`{allOf: [{title: t}], unevaluatedProperties: false}`, "S.allOf[0].additionalProperties", breaks, info, breaks, info},
		{"unevaluatedProperties of an allOf entry", `{allOf: [{unevaluatedProperties: true}], unevaluatedProperties: false}`,
			`{allOf: [{title: t}], unevaluatedProperties: false}`, "S.allOf[0].unevaluatedProperties", breaks, info, breaks, info},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.check(t, func(schema, use string) string {
				return useDoc(schema, use) + `    Named: {properties: {b: {}}}
    Unnamed: {required: [b]}
`
			})
		})
	}
}

// A keyword for the properties or elements a schema does not name counts where it
// is written in any schema applied to the same value: the author said what is asked
// of them. What that is, is not worked out, so a value is taken to have been accepted.
func TestDiffOneSidedBesideKeywordForOthers(t *testing.T) {
	const info, warning, breaks = "info", "warning", "error"
	const with, without = `{properties: {b: {type: string}}}`, `{title: t}`
	in := func(schema, entry string) string { return strings.Replace(schema, "ENTRY", entry, 1) }
	for _, tt := range []struct {
		name, schema, path                                     string
		removedSent, removedReceived, addedReceived, addedSent string
	}{
		{"none written", `{allOf: [ENTRY]}`, "S.allOf[0].properties.b", warning, warning, info, info},
		{"unevaluatedProperties: true around", `{allOf: [ENTRY], unevaluatedProperties: true}`, "S.allOf[0].properties.b", warning, breaks, info, breaks},
		{"additionalProperties: true around", `{allOf: [ENTRY], additionalProperties: true}`, "S.allOf[0].properties.b", warning, breaks, info, breaks},
		{"a schema for additionalProperties around", `{allOf: [ENTRY], additionalProperties: {type: integer}}`, "S.allOf[0].properties.b", warning, breaks, info, breaks},
		{"two schemas out", `{allOf: [{allOf: [ENTRY]}], additionalProperties: true}`, "S.allOf[0].allOf[0].properties.b", warning, breaks, info, breaks},
		{"in the allOf entry beside", `{allOf: [ENTRY, {additionalProperties: {type: integer}}]}`, "S.allOf[0].properties.b", warning, breaks, info, breaks},
		{"in a component the entry beside names", `{allOf: [ENTRY, {$ref: "#/components/schemas/Counts"}]}`, "S.allOf[0].properties.b", warning, breaks, info, breaks},
		{"in an allOf entry of the schema", `{properties: {a: {}, b: {type: string}}, allOf: [{additionalProperties: {type: integer}}]}`, "S.properties.b", warning, breaks, info, breaks},
		{"in a oneOf entry of the schema", `{properties: {a: {}, b: {type: string}}, oneOf: [{additionalProperties: {type: integer}}]}`, "S.properties.b", warning, breaks, info, breaks},
		// An if without a then or an else asks nothing, which is not worked out.
		{"in the if of the schema", `{properties: {a: {}, b: {type: string}}, if: {additionalProperties: {type: integer}}}`, "S.properties.b", warning, careful, info, careful},
		{"a required entry around", `{allOf: [ENTRY], required: [b]}`, "S.allOf[0].properties.b", warning, breaks, info, breaks},
		{"a required entry beside", `{allOf: [ENTRY, {required: [b]}]}`, "S.allOf[0].properties.b", warning, breaks, info, breaks},
		{"a required entry for another name", `{allOf: [ENTRY], required: [a]}`, "S.allOf[0].properties.b", warning, warning, info, info},
		{"around a value of its own", `{properties: {p: {allOf: [ENTRY]}}, additionalProperties: true}`, "S.properties.p.allOf[0].properties.b", warning, warning, info, info},
		{"a pattern around that takes other values", `{allOf: [ENTRY], patternProperties: {"^b": {type: integer}}}`, "S.allOf[0].properties.b", warning, breaks, info, breaks},
		{"a pattern beside that takes other values", `{allOf: [ENTRY, {patternProperties: {"^b": {type: integer}}}]}`, "S.allOf[0].properties.b", warning, breaks, info, breaks},
		{"a pattern beside that asks the same", `{allOf: [ENTRY, {patternProperties: {"^b": {type: string}}}]}`, "S.allOf[0].properties.b", warning, warning, info, info},
		{"a pattern beside for other names", `{allOf: [ENTRY, {patternProperties: {"^x": {type: integer}}}]}`, "S.allOf[0].properties.b", warning, warning, info, info},
		{"a pattern beside whose match is not worked out", `{allOf: [ENTRY, {patternProperties: {"[b]": {type: integer}}}]}`, "S.allOf[0].properties.b", warning, breaks, info, breaks},
		// The property was refused before and after, which is not worked out.
		{"additionalProperties: false beside", `{allOf: [ENTRY, {additionalProperties: false}]}`, "S.allOf[0].properties.b", warning, careful, info, careful},
		// Every value was accepted before and after.
		{"in another anyOf entry", `{anyOf: [ENTRY, {additionalProperties: true}]}`, "S.anyOf[0].properties.b", warning, careful, info, careful},
	} {
		t.Run(tt.name, func(t *testing.T) {
			entry := with
			if !strings.Contains(tt.schema, "ENTRY") {
				entry = ""
			}
			withB, withoutB := in(tt.schema, entry), in(tt.schema, without)
			if entry == "" {
				withoutB = strings.Replace(tt.schema, `, b: {type: string}`, "", 1)
			}
			oneSidedCase{with: withB, without: withoutB, path: tt.path, removedSent: tt.removedSent, removedReceived: tt.removedReceived,
				addedReceived: tt.addedReceived, addedSent: tt.addedSent}.check(t, func(schema, use string) string {
				return useDoc(schema, use) + `    Counts: {additionalProperties: {type: integer}}
`
			})
		})
	}

	// A tuple position, by a keyword for the elements after the tuple.
	for _, tt := range []struct {
		name, schema                                           string
		removedSent, removedReceived, addedReceived, addedSent string
	}{
		{"none written", `{allOf: [ENTRY]}`, warning, warning, info, info},
		{"unevaluatedItems: true around", `{allOf: [ENTRY], unevaluatedItems: true}`, warning, breaks, info, breaks},
		{"items in the entry beside", `{allOf: [ENTRY, {items: {type: integer}}]}`, warning, breaks, info, breaks},
		// A reference that is not followed may write the keyword.
		{"a reference beside that is not followed", `{allOf: [ENTRY, {$ref: "other.yaml#/X"}]}`, warning, careful, info, careful},
		{"a $dynamicRef beside", `{allOf: [ENTRY, {$dynamicRef: "#x"}]}`, warning, careful, info, careful},
	} {
		t.Run("tuple position, "+tt.name, func(t *testing.T) {
			oneSidedCase{with: in(tt.schema, `{prefixItems: [{}, {type: string}]}`), without: in(tt.schema, `{prefixItems: [{}]}`), path: "S.allOf[0].prefixItems[1]",
				removedSent: tt.removedSent, removedReceived: tt.removedReceived, addedReceived: tt.addedReceived, addedSent: tt.addedSent}.check(t, func(schema, use string) string { return useDoc(schema, use) })
		})
	}
}

// A component is graded where it is declared, with the unevaluated keywords that
// stand around the places that use it.
func TestDiffUnevaluatedAroundComponents(t *testing.T) {
	const info, warning, breaks = "info", "warning", "error"
	const with, without = `{properties: {a: {}, b: {type: string}}}`, `{properties: {a: {}}}`
	const base = `{$ref: "#/components/schemas/Base"}`
	const middle = `{$ref: "#/components/schemas/Middle"}`
	for _, tt := range []struct {
		name   string
		holder string // S, which operations use
		more   string
		// removing the property where it is sent, adding it where it is received
		removed, added string
		// stated says that a schema around the use writes a keyword that lets other
		// properties through.
		stated bool
		// unread says that a keyword is written there of which only that is read,
		// where the property was refused before and after.
		unread bool
	}{
		{"anyOf", `{anyOf: [` + base + `], unevaluatedProperties: false}`, "", breaks, breaks, false, false},
		{"an else", `{if: {}, else: ` + base + `, unevaluatedProperties: false}`, "", breaks, breaks, false, false},
		{"dependentSchemas", `{dependentSchemas: {a: ` + base + `}, unevaluatedProperties: false}`, "", breaks, breaks, false, false},
		{"patternProperties", `{patternProperties: {p: ` + base + `}, unevaluatedProperties: false}`, "", warning, info, false, false},
		{"a property of a closed component", `{allOf: [` + middle + `], unevaluatedProperties: false}`, `    Middle: {properties: {p: ` + base + `}}`, warning, info, false, false},
		{"items of a closed component", `{allOf: [` + middle + `], unevaluatedProperties: false}`, `    Middle: {items: ` + base + `}`, warning, info, false, false},
		// The keyword is written at a place that can hold Base, and refused the property
		// before and after: it does not see what a schema the discriminator names defines.
		{"a schema a discriminator names", `{properties: {p: {discriminator: {propertyName: k, mapping: {k: Base}}, unevaluatedProperties: false}}}`, "", warning, info, false, true},
		{"a schema the discriminator of a closed component names", `{properties: {p: {$ref: "#/components/schemas/Middle", unevaluatedProperties: false}}}`,
			`    Middle: {discriminator: {propertyName: k, mapping: {k: Base}}}`, warning, info, false, true},
		{"a sibling of the $ref in place", `{properties: {p: {$ref: "#/components/schemas/Base", unevaluatedProperties: false}}}`, "", breaks, breaks, false, false},
		{"allOf", `{allOf: [` + base + `], unevaluatedProperties: false}`, "", breaks, breaks, false, false},
		{"open", `{allOf: [` + base + `]}`, "", warning, info, false, false},
		{"unevaluatedProperties: true around it", `{allOf: [` + base + `], unevaluatedProperties: true}`, "", warning, info, true, false},
		{"additionalProperties in the entry beside it", `{allOf: [` + base + `, {additionalProperties: {type: integer}}]}`, "", warning, info, true, false},
		{"additionalProperties beside it, two components down", `{allOf: [{$ref: "#/components/schemas/Middle"}, {additionalProperties: true}]}`,
			`    Middle: {allOf: [` + base + `]}`, warning, info, true, false},
		{"additionalProperties around a property that holds it", `{properties: {p: ` + base + `}, additionalProperties: true}`, "", warning, info, false, false},
		{"a sibling of the $ref", `{$ref: "#/components/schemas/Base", unevaluatedProperties: false}`, "", breaks, breaks, false, false},
		{"additionalProperties around it", `{allOf: [` + base + `], additionalProperties: true, unevaluatedProperties: false}`, "", warning, info, true, false},
		{"unevaluatedItems around it", `{allOf: [` + base + `], unevaluatedItems: false}`, "", warning, info, false, false},
		{"a property", `{properties: {p: ` + base + `}, unevaluatedProperties: false}`, "", warning, info, false, false},
		// The keyword is for the values of the schema that has the not, which is not read
		// for a change under the not.
		{"a not", `{not: ` + base + `, unevaluatedProperties: false}`, "", careful, careful, false, false},
		{"two components down", `{allOf: [{$ref: "#/components/schemas/Middle"}], unevaluatedProperties: false}`,
			`    Middle: {allOf: [` + base + `]}`, breaks, breaks, false, false},
		{"a nearer keyword that takes it", `{allOf: [{$ref: "#/components/schemas/Middle"}], unevaluatedProperties: false}`,
			`    Middle: {allOf: [` + base + `], unevaluatedProperties: true}`, warning, info, true, false},
		{"one use of two", `{anyOf: [` + base + `, {allOf: [` + base + `], unevaluatedProperties: false}]}`, "", breaks, breaks, false, false},
		{"a use in $defs", `{$ref: "#/components/schemas/S/$defs/D", unevaluatedProperties: false, $defs: {D: {allOf: [` + base + `]}}}`, "", breaks, breaks, false, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			doc := func(schema, use string) string {
				spec := useDoc(tt.holder, use) + "    Base: " + schema + "\n"
				if tt.more != "" {
					spec += tt.more + "\n"
				}
				return spec
			}
			// Base writes nothing for the properties it does not name, so the other
			// two grades follow the keyword around its uses as well. Where that
			// keyword refuses the property, no longer receiving it and being let to
			// send it break nobody, and only that the keyword refuses something is
			// read.
			taken, refused := warning, info
			switch {
			case tt.removed == breaks, tt.unread:
				taken, refused = careful, careful
			case tt.stated:
				// Any value could travel under the name, and only a string can now.
				taken, refused = breaks, breaks
			}
			oneSidedCase{with: with, without: without, path: "Base.properties.b", removedSent: tt.removed, removedReceived: taken,
				addedReceived: tt.added, addedSent: refused}.check(t, doc)
		})
	}
}

// What a component does with its own schemas, and to them, under a keyword that
// only its uses have.
func TestDiffUnevaluatedInsideComponents(t *testing.T) {
	const info, warning, breaks = "info", "warning", "error"
	// The keyword around the use refuses b with and without the entry or the
	// property, so the careful cells are changes that take nothing from anyone.
	for _, tt := range []oneSidedCase{
		{"allOf entry", `{allOf: [{title: t}, {properties: {b: {}}}]}`, `{allOf: [{title: t}]}`, "Base.allOf[1]", breaks, careful, breaks, careful},
		{"allOf entry that names nothing", `{allOf: [{title: t}, {required: [b]}]}`, `{allOf: [{title: t}]}`, "Base.allOf[1]", info, breaks, info, breaks},
		{"property that is false", `{properties: {a: {}, b: false}}`, `{properties: {a: {}}}`, "Base.properties.b", warning, careful, info, careful},
		{"property where additionalProperties leaves none over", `{allOf: [{properties: {b: {type: string}}}], additionalProperties: true}`, `{allOf: [{title: t}], additionalProperties: true}`,
			"Base.allOf[0].properties.b", warning, breaks, info, breaks},
		{"additionalProperties", `{additionalProperties: true}`, `{title: t}`, "Base.additionalProperties", breaks, warning, breaks, info},
	} {
		t.Run(tt.name, func(t *testing.T) {
			tt.check(t, func(schema, use string) string {
				return useDoc(`{allOf: [{$ref: "#/components/schemas/Base"}], unevaluatedProperties: false}`, use) + `    Base: ` + schema + "\n"
			})
		})
	}

	// Under an if the effect can be either, for what is left over too.
	oneSidedCase{with: `{properties: {a: {}, b: {}}}`, without: `{properties: {a: {}}}`, path: "Base.properties.b",
		removedSent: breaks, removedReceived: breaks, addedReceived: breaks, addedSent: breaks}.check(t, func(schema, use string) string {
		return useDoc(`{if: {$ref: "#/components/schemas/Base"}, then: {}, unevaluatedProperties: false}`, use) + `    Base: ` + schema + "\n"
	})
	oneSidedCase{with: `{prefixItems: [{}, {}]}`, without: `{prefixItems: [{}]}`, path: "Base.prefixItems[1]",
		removedSent: breaks, removedReceived: breaks, addedReceived: breaks, addedSent: breaks}.check(t, func(schema, use string) string {
		return useDoc(`{if: {$ref: "#/components/schemas/Base"}, then: {}, unevaluatedItems: false}`, use) + `    Base: ` + schema + "\n"
	})

	// What an entry names is read in the document that has the entry.
	entry := useDoc(`{allOf: [{title: t}, {$ref: "#/components/schemas/New"}], unevaluatedProperties: false}`, "sent") + `    New: {required: [a]}
`
	without := useDoc(`{allOf: [{title: t}], unevaluatedProperties: false}`, "sent")
	assert.Contains(t, gradedSummaries(diffCaseSpecs(t, entry, without)), "info removed document.components.schemas.S.allOf[1]")
	entry, without = strings.ReplaceAll(entry, "/send", "/receive"), strings.ReplaceAll(without, "/send", "/receive")
	const post, get = `requestBody: {content: {application/json: {schema: {$ref: "#/components/schemas/S"}}}}
      responses: {"204": {description: ok}}`, `responses: {"200": {description: ok, content: {application/json: {schema: {$ref: "#/components/schemas/S"}}}}}`
	assert.Contains(t, gradedSummaries(diffCaseSpecs(t, strings.Replace(without, post, get, 1), strings.Replace(entry, post, get, 1))),
		"info added document.components.schemas.S.allOf[1]")
}

// Without severities to pick, how components are used is not worked out.
func TestDiffUnevaluatedUnasked(t *testing.T) {
	d := New()
	schemas := map[string]*parser.Schema{"S": {Type: "object"}}
	d.sourceRefs, d.targetRefs = refDoc{schemas: schemas}, refDoc{schemas: schemas}
	result := &DiffResult{}
	d.diffSchemasUnified(map[string]*parser.Schema{"S": {
		ReadOnly:   true,
		Properties: map[string]*parser.Schema{"a": {Type: "string"}},
		AllOf:      []*parser.Schema{{Properties: map[string]*parser.Schema{"a": {}}}},
	}}, map[string]*parser.Schema{"S": {}}, docpath.RouteOf("s"), result)
	assert.Len(t, result.Changes, 3)
	assert.Nil(t, d.uses)
}

// The keyword counts only in the direction it is used in, and only in the
// document that has to take the value.
func TestDiffUnevaluatedByUse(t *testing.T) {
	doc := func(base, sentRest, receivedRest string) string {
		return `
openapi: 3.1.0
info: {title: T, version: "1"}
paths:
  /a:
    post:
      requestBody: {content: {application/json: {schema: {$ref: "#/components/schemas/In"}}}}
      responses: {"200": {description: ok, content: {application/json: {schema: {$ref: "#/components/schemas/Out"}}}}}
components:
  schemas:
    In: {allOf: [{$ref: "#/components/schemas/Base"}], unevaluatedProperties: ` + sentRest + `}
    Out: {allOf: [{$ref: "#/components/schemas/Base"}], unevaluatedProperties: ` + receivedRest + `}
    Base: ` + base + "\n"
	}
	const with, without = `{properties: {a: {}, b: {}}}`, `{properties: {a: {}}}`
	at := func(source, target string) []string { return gradedSummaries(diffCaseSpecs(t, source, target)) }
	const removed, added = " removed document.components.schemas.Base.properties.b", " added document.components.schemas.Base.properties.b"

	assert.Contains(t, at(doc(with, "false", "true"), doc(without, "false", "true")), "error"+removed)
	assert.Contains(t, at(doc(with, "true", "false"), doc(without, "true", "false")), "warning"+removed)
	assert.Contains(t, at(doc(without, "true", "false"), doc(with, "true", "false")), "error"+added)
	assert.Contains(t, at(doc(without, "false", "true"), doc(with, "false", "true")), "info"+added)
	// A removal is refused by the target, and an addition was by the source.
	assert.Contains(t, at(doc(with, "true", "true"), doc(without, "false", "true")), "error"+removed)
	assert.Contains(t, at(doc(with, "false", "true"), doc(without, "true", "true")), "warning"+removed)
	assert.Contains(t, at(doc(without, "true", "false"), doc(with, "true", "true")), "error"+added)
	assert.Contains(t, at(doc(without, "true", "true"), doc(with, "true", "false")), "info"+added)
}

// A keyword of a component that is used by the operations of neither document counts,
// and one of a component that only the other document uses does not.
func TestDiffUnevaluatedInOneDocument(t *testing.T) {
	doc := func(use, base string) string {
		return useDoc(`{$ref: "#/components/schemas/Base"}`, use) + `    Base: ` + base + `
    Closed: {allOf: [{$ref: "#/components/schemas/Base"}], unevaluatedProperties: false}
`
	}
	const with, without = `{properties: {a: {}, b: {}}}`, `{properties: {a: {}}}`
	for use, want := range map[string]string{"sent": "warning", "": "error"} {
		assert.Contains(t, gradedSummaries(diffCaseSpecs(t, doc(use, with), doc("", without))),
			want+" removed document.components.schemas.Base.properties.b", use)
	}
}

// Where a schema leaves nothing over, a keyword around a reference to it refuses
// nothing.
func TestDiffUnevaluatedAroundOpenPlace(t *testing.T) {
	doc := func(entry, rest string) string {
		return useDoc(`{$ref: "#/components/schemas/Holder/properties/p", unevaluatedProperties: false}`, "sent") +
			`    Holder: {properties: {p: {allOf: [` + entry + `]` + rest + `}}}
`
	}
	const with, without = `{properties: {a: {}, b: {}}}`, `{properties: {a: {}}}`
	for rest, want := range map[string]string{`, additionalProperties: true`: "warning", ``: "error"} {
		assert.Equal(t, []string{want + " removed document.components.schemas.Holder.properties.p.allOf[0].properties.b"},
			gradedSummaries(diffCaseSpecs(t, doc(with, rest), doc(without, rest))), rest)
	}
}

// A property that accepted anything is not missed where an allOf entry still names it.
func TestDiffUnevaluatedNamedTwice(t *testing.T) {
	const entry = `allOf: [{properties: {b: {}}}], unevaluatedProperties: false}`
	assert.Contains(t, gradedSummaries(diffCaseSpecs(t, useDoc(`{properties: {b: {}}, `+entry, "received"), useDoc(`{`+entry, "received"))),
		"warning removed document.components.schemas.S.properties.b")
}

// Components no operation uses can still be closed by each other.
func TestDiffUnevaluatedAroundUnusedComponents(t *testing.T) {
	doc := func(base, rest string) string {
		return `
openapi: 3.1.0
info: {title: T, version: "1"}
paths: {}
components:
  schemas:
    Closed: {allOf: [{$ref: "#/components/schemas/Base"}], unevaluatedProperties: ` + rest + `}
    Base: ` + base + "\n"
	}
	const with, without = `{properties: {a: {}, b: {}}}`, `{properties: {a: {}}}`
	for rest, want := range map[string]string{"false": "error", "true": "warning"} {
		assert.Equal(t, []string{want + " removed document.components.schemas.Base.properties.b"},
			gradedSummaries(diffCaseSpecs(t, doc(with, rest), doc(without, rest))), rest)
	}
}

// A $ref pointed elsewhere under an unevaluated keyword is compared apart from the
// same change made where there is none, and the same way on every run.
func TestDiffUnevaluatedAroundChangedRefs(t *testing.T) {
	doc := func(name string) string {
		return `
openapi: 3.1.0
info: {title: T, version: "1"}
paths:
  /a:
    post:
      requestBody: {content: {application/json: {schema: {allOf: [{$ref: "#/components/schemas/` + name + `"}]}}}}
      responses: {"204": {description: ok}}
  /b:
    post:
      requestBody: {content: {application/json: {schema: {allOf: [{$ref: "#/components/schemas/` + name + `"}], unevaluatedProperties: false}}}}
      responses: {"204": {description: ok}}
components:
  schemas:
    One: {properties: {a: {}, b: {type: string}}}
    Two: {properties: {a: {}}}
`
	}
	const a, b = "document.paths./a.post.requestBody.content.application/json.schema.allOf[0]", "document.paths./b.post.requestBody.content.application/json.schema.allOf[0]"
	source, target := parseCase(t, doc("One")), parseCase(t, doc("Two"))
	d := New()
	d.Mode = ModeBreaking
	for range 50 {
		result, err := d.DiffParsed(source, target)
		require.NoError(t, err)
		require.Equal(t, []string{
			"warning modified " + a + ".$ref", "warning removed " + a + ".properties.b",
			"error modified " + b + ".$ref", "error removed " + b + ".properties.b",
		}, gradedSummaries(result))
	}
}

// Two places that differ only in what the keyword around them says are compared
// once, so neither is read by the keyword of the other.
func TestDiffUnevaluatedAroundOneRefPair(t *testing.T) {
	doc := func(name string) string {
		return `
openapi: 3.1.0
info: {title: T, version: "1"}
paths:
  /a:
    post:
      requestBody: {content: {application/json: {schema: {allOf: [{$ref: "#/components/schemas/` + name + `"}], unevaluatedProperties: {type: string}}}}}
      responses: {"204": {description: ok}}
  /b:
    post:
      requestBody: {content: {application/json: {schema: {allOf: [{$ref: "#/components/schemas/` + name + `"}], unevaluatedProperties: {type: integer}}}}}
      responses: {"204": {description: ok}}
components:
  schemas:
    One: {properties: {a: {}, b: {type: string}}}
    Two: {properties: {a: {}}}
`
	}
	assert.Contains(t, gradedSummaries(diffCaseSpecs(t, doc("One"), doc("Two"))),
		"error modified document.paths./b.post.requestBody.content.application/json.schema.allOf[0].$ref")
}

// In a webhook the client receives the request body and sends the response.
func TestDiffUnevaluatedInWebhook(t *testing.T) {
	doc := func(properties string) string {
		const rest = `}], unevaluatedProperties: false}`
		return `
openapi: 3.1.0
info: {title: T, version: "1"}
webhooks:
  w:
    post:
      requestBody: {content: {application/json: {schema: {allOf: [{properties: ` + properties + rest + `}}}
      responses: {"200": {description: ok, content: {application/json: {schema: {allOf: [{properties: ` + properties + rest + `}}}}
`
	}
	const body = "document.webhooks.w.post.requestBody.content.application/json.schema.allOf[0].properties.b"
	const answer = "document.webhooks.w.post.responses[200].content.application/json.schema.allOf[0].properties.b"
	const with, without = `{a: {}, b: {type: string}}`, `{a: {}}`
	assert.Equal(t, []string{"warning removed " + body, "error removed " + answer}, gradedSummaries(diffCaseSpecs(t, doc(with), doc(without))))
	assert.Equal(t, []string{"error added " + body, "info added " + answer}, gradedSummaries(diffCaseSpecs(t, doc(without), doc(with))))
}

// A reference that cannot be followed may name anything, and one that leads back
// to itself names nothing more.
func TestSchemaNames(t *testing.T) {
	loop := &parser.Schema{Required: []string{"a"}}
	loop.AllOf = []*parser.Schema{loop, {Ref: "#/components/schemas/Loop"}}
	doc := refDoc{schemaPrefix: "#/components/schemas/", schemas: map[string]*parser.Schema{"Loop": loop}}
	for _, kind := range []leftoverKind{properties, items} {
		assert.False(t, doc.names(nil, kind))
		assert.False(t, doc.names(loop, kind))
		assert.False(t, doc.names(&parser.Schema{Not: &parser.Schema{Ref: "#/gone"}}, kind))
		assert.True(t, doc.names(&parser.Schema{Ref: "#/components/schemas/Gone"}, kind))
		assert.True(t, doc.names(&parser.Schema{DynamicRef: "#here"}, kind))
		assert.True(t, doc.names(&parser.Schema{If: &parser.Schema{Ref: "#/gone"}}, kind))
	}
	assert.True(t, doc.names(&parser.Schema{PatternProperties: map[string]*parser.Schema{"a": nil}}, properties))
	assert.True(t, doc.names(&parser.Schema{UnevaluatedProperties: false}, properties))
	assert.True(t, doc.names(&parser.Schema{AdditionalProperties: true}, properties))
	named := &parser.Schema{Properties: map[string]*parser.Schema{"a": nil}}
	assert.True(t, doc.names(&parser.Schema{AllOf: []*parser.Schema{{}, named}}, properties))
	assert.True(t, doc.names(&parser.Schema{AnyOf: []*parser.Schema{named}}, properties))
	assert.True(t, doc.names(&parser.Schema{OneOf: []*parser.Schema{named}}, properties))
	assert.False(t, doc.names(&parser.Schema{Properties: map[string]*parser.Schema{}, Contains: named}, properties))
	assert.True(t, doc.names(&parser.Schema{Items: []*parser.Schema{}}, items))
	assert.True(t, doc.names(&parser.Schema{Contains: loop}, items))
	assert.False(t, doc.names(&parser.Schema{Contains: loop}, properties))
}

// A $ref to a schema inside a component is followed to what that schema writes for
// the properties it does not name, as one to a whole component is.
func TestDiffOneSidedBehindReferenceIntoComponent(t *testing.T) {
	const info, warning, breaks = "info", "warning", "error"
	doc := func(version, use, inner string) string {
		operation := `post: {requestBody: {content: {a/b: {schema: ` + use + `}}}, responses: {"204": {description: ok}}}`
		return `
openapi: ` + version + `
info: {title: T, version: "1"}
paths:
  /sent: {` + operation + `}
  /received: {get: {responses: {"200": {description: ok, content: {a/b: {schema: {$ref: "#/components/schemas/Other"}}}}}}}
components:
  schemas:
    Other: {type: object}
    H:
      type: object
      properties:
        inner: ` + inner + `
`
	}
	const with, without = `{a: {type: string}, note: {type: string}}`, `{a: {type: string}}`
	for _, tt := range []struct {
		name, use, inner, path string
		added, removed         string
		from31                 bool
	}{
		{"nothing written", `{$ref: "#/components/schemas/H/properties/inner"}`, `{type: object, properties: PROPERTIES}`, "", info, warning, false},
		{"an entry of its allOf", `{$ref: "#/components/schemas/H/properties/inner/allOf/0"}`, `{allOf: [{type: object, properties: PROPERTIES}]}`, ".allOf[0]", info, warning, false},
		{"the place writes the keyword", `{$ref: "#/components/schemas/H/properties/inner"}`, `{additionalProperties: true, properties: PROPERTIES}`, "", breaks, warning, false},
		{"an entry beside the properties does", `{$ref: "#/components/schemas/H/properties/inner"}`, `{allOf: [{additionalProperties: true}], properties: PROPERTIES}`, "", breaks, warning, false},
		{"the keyword beside the $ref", `{$ref: "#/components/schemas/H/properties/inner", additionalProperties: true}`, `{type: object, properties: PROPERTIES}`, "", breaks, warning, true},
		// Where the reference leads is not worked out, so a keyword may be written there.
		{"a place that is not read", `{allOf: [{$ref: "#/components/schemas/H/properties/inner"}, {$ref: "#/components/schemas/H/x-kept/inner"}]}`,
			`{type: object, properties: PROPERTIES}`, "", careful, warning, false},
	} {
		for _, version := range []string{"3.0.3", "3.1.0"} {
			if tt.from31 && version == "3.0.3" {
				continue
			}
			t.Run(tt.name+" at "+version, func(t *testing.T) {
				grade := func(before, after, how string) string {
					source := doc(version, tt.use, strings.Replace(tt.inner, "PROPERTIES", before, 1))
					target := doc(version, tt.use, strings.Replace(tt.inner, "PROPERTIES", after, 1))
					for _, summary := range gradedSummaries(diffCaseSpecs(t, source, target)) {
						if got, ok := strings.CutSuffix(summary, " "+how+" document.components.schemas.H.properties.inner"+tt.path+".properties.note"); ok {
							return got
						}
					}
					return "nothing"
				}
				assertGrade(t, tt.added, grade(without, with, "added"), "added")
				assertGrade(t, tt.removed, grade(with, without, "removed"), "removed")
			})
		}
	}
}

// A place that holds a schema with a discriminator, or a component that is another
// name for it, holds every subtype, so a keyword for other properties written around
// or beside that place is one written for the subtype's values too.
func TestDiffKeywordForOthersReachesSubtypes(t *testing.T) {
	const info, warning, breaks = "info", "warning", "error"
	const pet = `{$ref: "#/components/schemas/Pet"}`
	doc := func(version, operation, wrap, cat string) string {
		return `
openapi: ` + version + `
info: {title: T, version: "1"}
paths:
  /pets: {` + operation + `}
components:
  schemas:
    Pet: {type: object, required: [petType], properties: {petType: {type: string}}, discriminator: {propertyName: petType}}
    Cat: {allOf: [` + pet + `, {type: object, properties: ` + cat + `}]}
    Dog: {allOf: [` + pet + `, {type: object, properties: {bark: {type: boolean}}, additionalProperties: true}]}
    Wrap: ` + wrap + `
`
	}
	const with, without = `{mood: {type: string}, note: {type: string}}`, `{mood: {type: string}}`
	for _, tt := range []struct {
		name, use, wrap string
		// adding the property where it is sent, removing it where it is received
		added, removed string
	}{
		{"the parent alone", pet, `{}`, info, warning},
		{"the keyword beside the parent", `{allOf: [` + pet + `, {additionalProperties: true}]}`, `{}`, breaks, breaks},
		{"the keyword in another name for the parent", `{$ref: "#/components/schemas/Wrap"}`, `{allOf: [` + pet + `], additionalProperties: true}`, breaks, breaks},
		{"the keyword beside another name for the parent", `{allOf: [{$ref: "#/components/schemas/Wrap"}, {additionalProperties: true}]}`, `{allOf: [` + pet + `], minProperties: 1}`, breaks, breaks},
		{"another name for the parent without it", `{$ref: "#/components/schemas/Wrap"}`, `{allOf: [` + pet + `], minProperties: 1}`, info, warning},
		{"the keyword in another subtype", `{$ref: "#/components/schemas/Dog"}`, `{}`, info, warning},
		{"the keyword around a property that holds the parent", `{properties: {p: ` + pet + `}, additionalProperties: true}`, `{}`, info, warning},
	} {
		for _, version := range []string{"3.0.3", "3.1.0"} {
			t.Run(tt.name+" at "+version, func(t *testing.T) {
				grade := func(operation, before, after, how string) string {
					source, target := doc(version, operation, tt.wrap, before), doc(version, operation, tt.wrap, after)
					for _, summary := range gradedSummaries(diffCaseSpecs(t, source, target)) {
						if got, ok := strings.CutSuffix(summary, " "+how+" document.components.schemas.Cat.allOf[1].properties.note"); ok {
							return got
						}
					}
					return "nothing"
				}
				request := `post: {requestBody: {content: {a/b: {schema: ` + tt.use + `}}}, responses: {"204": {description: ok}}}`
				response := `get: {responses: {"200": {description: ok, content: {a/b: {schema: ` + tt.use + `}}}}}`
				assert.Equal(t, tt.added, grade(request, without, with, "added"), "added, sent")
				assert.Equal(t, tt.removed, grade(response, with, without, "removed"), "removed, received")
			})
		}
	}
}

// A required entry for the name, or a patternProperties entry that may match it,
// says that the property is part of what a schema describes. It counts where it is
// written around or beside a use of the component that gains or loses the property,
// as it does around or beside the schema itself.
func TestDiffOneSidedNamedBesideUses(t *testing.T) {
	const info, warning, breaks = "info", "warning", "error"
	const with, without = `{properties: {a: {}, b: {type: string}}}`, `{properties: {a: {}}}`
	const base, middle = `{$ref: "#/components/schemas/Base"}`, `{$ref: "#/components/schemas/Middle"}`
	for _, tt := range []struct {
		name   string
		holder string // S, which operations use
		more   string
		// said says that a schema applied with Base says something of the property.
		said bool
		// bothWays says that S holds a reference that is not followed, so that Base
		// counts as sent and received wherever S is used.
		bothWays bool
	}{
		{"nothing said", `{allOf: [` + base + `]}`, "", false, false},
		{"a required entry beside the use", `{allOf: [` + base + `, {required: [b]}]}`, "", true, false},
		{"a required entry around the use", `{allOf: [` + base + `], required: [b]}`, "", true, false},
		{"a required entry beside a schema whose discriminator maps to it", `{allOf: [{$ref: "#/components/schemas/Kinds"}, {required: [b]}]}`,
			`    Kinds: {discriminator: {propertyName: k, mapping: {x: "#/components/schemas/Base"}}, properties: {k: {type: string}}}`, true, false},
		{"a required entry beside one of two uses of such a schema", `{properties: {x: {$ref: "#/components/schemas/Kinds"}, y: {allOf: [{$ref: "#/components/schemas/Kinds"}, {required: [b]}]}}}`,
			`    Kinds: {discriminator: {propertyName: k, mapping: {x: "#/components/schemas/Base"}}, properties: {k: {type: string}}}`, true, false},
		{"a required entry in a component between", `{allOf: [` + middle + `]}`, `    Middle: {allOf: [` + base + `], required: [b]}`, true, false},
		{"a required entry beside a use two components out", `{allOf: [` + middle + `, {required: [b]}]}`, `    Middle: {allOf: [` + base + `]}`, true, false},
		{"a required entry in another anyOf entry", `{anyOf: [` + base + `, {required: [b]}]}`, "", true, false},
		{"a required entry for another name", `{allOf: [` + base + `, {required: [a]}]}`, "", false, false},
		{"a required entry around a property that holds it", `{properties: {p: ` + base + `}, required: [b]}`, "", false, false},
		{"a required entry in a component that does not use it", `{allOf: [` + base + `]}`, `    Middle: {required: [b]}`, false, false},
		{"a pattern beside the use that takes other values", `{allOf: [` + base + `], patternProperties: {"^b": {type: integer}}}`, "", true, false},
		{"a pattern in the entry beside the use", `{allOf: [` + base + `, {patternProperties: {"^b": {type: integer}}}]}`, "", true, false},
		{"a pattern in a component between", `{allOf: [` + middle + `]}`, `    Middle: {allOf: [` + base + `], patternProperties: {b: {type: integer}}}`, true, false},
		{"a pattern whose match is not worked out", `{allOf: [` + base + `], patternProperties: {"[b]": {type: integer}}}`, "", true, false},
		{"a pattern that asks the same", `{allOf: [` + base + `], patternProperties: {"^b": {type: string}}}`, "", false, false},
		{"a pattern for other names", `{allOf: [` + base + `], patternProperties: {"^x": {type: integer}}}`, "", false, false},
		{"a properties entry beside the use that takes other values", `{allOf: [` + base + `, {properties: {b: {type: integer}}}]}`, "", true, false},
		{"a properties entry around the use", `{allOf: [` + base + `], properties: {b: {type: integer}}}`, "", true, false},
		{"a properties entry in a component between", `{allOf: [` + middle + `]}`, `    Middle: {allOf: [` + base + `, {properties: {b: {}}}]}`, true, false},
		{"a properties entry that asks the same", `{allOf: [` + base + `, {properties: {b: {type: string}}}]}`, "", false, false},
		{"a properties entry for another name", `{allOf: [` + base + `, {properties: {c: {type: integer}}}]}`, "", false, false},
		{"a dependentRequired entry that lists the name", `{allOf: [` + base + `], dependentRequired: {a: [b]}}`, "", true, false},
		{"a dependentRequired entry for the name", `{allOf: [` + base + `, {dependentRequired: {b: [a]}}]}`, "", true, false},
		{"a dependentRequired entry of other names", `{allOf: [` + base + `], dependentRequired: {a: [c]}}`, "", false, false},
		{"a dependentSchemas entry for the name", `{allOf: [` + base + `], dependentSchemas: {b: {required: [a]}}}`, "", true, false},
		{"a dependentSchemas entry for another name", `{allOf: [` + base + `], dependentSchemas: {a: {maxProperties: 3}}}`, "", false, false},
		{"a propertyNames enum that lists the name", `{allOf: [` + base + `], propertyNames: {enum: [a, b]}}`, "", true, false},
		{"a propertyNames const of the name", `{allOf: [` + base + `, {propertyNames: {const: b}}]}`, "", true, false},
		{"a propertyNames whose $ref names an enum that lists the name", `{allOf: [` + base + `], propertyNames: {$ref: "#/components/schemas/Names"}}`, `    Names: {enum: [a, b]}`, true, false},
		{"a propertyNames whose $ref names an enum of other names", `{allOf: [` + base + `], propertyNames: {$ref: "#/components/schemas/Names"}}`, `    Names: {enum: [a, c]}`, false, false},
		{"a propertyNames whose anyOf leads to the name", `{allOf: [` + base + `], propertyNames: {anyOf: [{const: a}, {$ref: "#/components/schemas/Names"}]}}`, `    Names: {const: b}`, true, false},
		{"a propertyNames whose not lists the name", `{allOf: [` + base + `], propertyNames: {not: {enum: [b]}}}`, "", false, false},
		{"a propertyNames whose $ref is not followed", `{allOf: [` + base + `], propertyNames: {$ref: "other.yaml#/Names"}}`, "", true, false},
		{"a propertyNames const of another name", `{allOf: [` + base + `, {propertyNames: {const: c}}]}`, "", false, false},
		{"a propertyNames enum of other names", `{allOf: [` + base + `], propertyNames: {enum: [a, c]}}`, "", false, false},
		{"a required entry beside a schema whose discriminator names it", `{allOf: [` + middle + `, {required: [b]}]}`,
			`    Middle: {discriminator: {propertyName: k, mapping: {k: Base}}}`, true, false},
		{"a required entry at a place whose discriminator names it", `{properties: {p: {discriminator: {propertyName: k, mapping: {k: Base}}, required: [b]}}}`, "", true, false},
		{"a required entry beside the schema it extends", `{allOf: [` + middle + `, {required: [b]}]}`,
			`    Middle: {discriminator: {propertyName: k}}
    Sub: {allOf: [` + middle + `, ` + base + `]}`, true, false},
		{"a required entry beside a place inside it", `{allOf: [{$ref: "#/components/schemas/Base/properties/a"}, {required: [b]}], properties: {own: {}}}`, "", true, false},
		// The reference may lead to Base, so what is written beside it counts.
		{"a required entry beside a reference that is not followed", `{allOf: [{$ref: "other.yaml#/X"}, {required: [b]}]}`, "", true, true},
		{"a required entry in a component beside a reference that is not followed", `{allOf: [{$ref: "other.yaml#/X"}, ` + middle + `]}`, `    Middle: {required: [b]}`, true, true},
		{"a required entry inside a component beside a reference that is not followed", `{allOf: [{$ref: "other.yaml#/X"}, {$ref: "#/components/schemas/Middle/allOf/0"}]}`,
			`    Middle: {allOf: [{required: [b]}]}`, true, true},
		// Nothing uses User, so Base counts as sent and received.
		{"a required entry beside its use by a component nothing uses", `{type: object}`, `    User: {allOf: [` + base + `, {required: [b]}]}`, true, true},
		{"a reference that is not followed alone", `{properties: {p: {allOf: [{$ref: "other.yaml#/X"}]}}}`, `    User: {allOf: [` + base + `]}`, false, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			doc := func(schema, use string) string {
				spec := useDoc(tt.holder, use) + "    Base: " + schema + "\n"
				if tt.more != "" {
					spec += tt.more + "\n"
				}
				return spec
			}
			// A value could travel under the name, and only a string can now, or the
			// reverse where the property is removed.
			taken, refused := warning, info
			if tt.said {
				taken, refused = breaks, breaks
			}
			removedSent, addedReceived := warning, info
			if tt.bothWays {
				removedSent, addedReceived = taken, refused
			}
			oneSidedCase{with: with, without: without, path: "Base.properties.b", removedSent: removedSent, removedReceived: taken,
				addedReceived: addedReceived, addedSent: refused}.check(t, doc)
		})
	}
}

// The same holds in one schema, where no component is used: an entry beside the one
// that gains or loses the property names it.
func TestDiffOneSidedNamedBesideInOneSchema(t *testing.T) {
	const info, warning, breaks = "info", "warning", "error"
	for _, tt := range []struct {
		name, beside   string
		taken, refused string
	}{
		{"nothing said", `{type: object}`, warning, info},
		{"a properties entry that takes other values", `{properties: {b: {type: integer}}}`, breaks, breaks},
		{"a properties entry that asks the same", `{properties: {b: {type: string}}}`, warning, info},
		{"a dependentRequired entry", `{dependentRequired: {a: [b]}}`, breaks, breaks},
		{"a dependentSchemas entry", `{dependentSchemas: {b: {required: [a]}}}`, breaks, breaks},
		{"a propertyNames enum", `{propertyNames: {enum: [a, b]}}`, breaks, breaks},
	} {
		t.Run(tt.name, func(t *testing.T) {
			doc := func(schema, use string) string {
				return useDoc(`{allOf: [`+schema+`, `+tt.beside+`]}`, use)
			}
			oneSidedCase{with: `{properties: {a: {}, b: {type: string}}}`, without: `{properties: {a: {}}}`, path: "S.allOf[0].properties.b",
				removedSent: warning, removedReceived: tt.taken, addedReceived: info, addedSent: tt.refused}.check(t, doc)
		})
	}
}

// A tuple position that an entry beside the schema defines is one the document
// describes: a value could stand there that the position added refuses.
func TestDiffTuplePositionNamedBeside(t *testing.T) {
	const info, warning, breaks = "info", "warning", "error"
	for _, tt := range []struct {
		name, beside   string
		taken, refused string
	}{
		{"nothing said", `{type: array}`, warning, info},
		{"a position that takes other values", `{prefixItems: [{}, {type: string}]}`, breaks, breaks},
		{"a position that asks the same", `{prefixItems: [{}, {type: integer}]}`, warning, info},
		{"a shorter tuple", `{prefixItems: [{}]}`, warning, info},
	} {
		t.Run(tt.name, func(t *testing.T) {
			doc := func(schema, use string) string {
				return useDoc(`{allOf: [`+schema+`, `+tt.beside+`]}`, use)
			}
			oneSidedCase{with: `{prefixItems: [{type: string}, {type: integer}]}`, without: `{prefixItems: [{type: string}]}`, path: "S.allOf[0].prefixItems[1]",
				removedSent: warning, removedReceived: tt.taken, addedReceived: info, addedSent: tt.refused}.check(t, doc)
		})
	}
}

// Each tuple position on one side only is compared with what an entry beside the schema
// defines at that same position, however many are added or removed.
func TestDiffTuplePositionsNamedBesideEachAtItsOwn(t *testing.T) {
	const info, warning, breaks = "info", "warning", "error"
	const one, three, beside = `[{type: string}]`, `[{type: string}, {type: string}, {type: string}]`, `[{type: string}, {type: string}, {type: integer}]`
	for _, tt := range []struct {
		name, version, keyword string
		short, long, more      string
		// grades holds, by the path of the change, those of the positions added in a
		// request and removed in a response.
		added, removed map[string]string
	}{
		{"prefixItems", "3.1.0", "prefixItems", one, three, `{prefixItems: ` + beside + `}`,
			map[string]string{"[1]": info, "[2]": breaks}, map[string]string{"[1]": warning, "[2]": breaks}},
		{"tuple of OAS 2.0", "2.0", "items", one, three, `{items: ` + beside + `}`,
			map[string]string{"[1]": info, "[2]": breaks}, map[string]string{"[1]": warning, "[2]": breaks}},
		{"one position of OAS 2.0", "2.0", "items", one, `[{type: string}, {type: string}]`, `{items: [{type: string}, {type: integer}]}`,
			map[string]string{"[1]": breaks}, map[string]string{"[1]": breaks}},
		{"whole prefixItems, the last position otherwise", "3.1.0", "prefixItems", "", three, `{prefixItems: ` + beside + `}`,
			map[string]string{"": breaks}, map[string]string{"": breaks}},
		{"whole prefixItems, each position alike", "3.1.0", "prefixItems", "", three, `{prefixItems: ` + three + `}`,
			map[string]string{"": info}, map[string]string{"": warning}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			doc := func(tuple, use string) string {
				schema := `{type: array}`
				if tuple != "" {
					schema = `{type: array, ` + tt.keyword + `: ` + tuple + `}`
				}
				return versionDoc(tt.version, `{allOf: [`+schema+`, `+tt.more+`]}`, "", use)
			}
			want := func(how string, grades map[string]string) []string {
				summaries := make([]string, 0, len(grades))
				for _, position := range maputil.SortedKeys(grades) {
					summaries = append(summaries, grades[position]+" "+how+" "+schemasPath(tt.version)+"S.allOf[0]."+tt.keyword+position)
				}
				return summaries
			}
			assert.Equal(t, want("added", tt.added), gradedSummaries(diffCaseSpecs(t, doc(tt.short, "sent"), doc(tt.long, "sent"))))
			assert.Equal(t, want("removed", tt.removed), gradedSummaries(diffCaseSpecs(t, doc(tt.long, "received"), doc(tt.short, "received"))))
		})
	}
}

// An unevaluatedItems asks for the positions past every tuple, so one added there is
// compared with it, though a tuple beside it is longer than the one that grows.
func TestDiffTuplePositionPastTheTuplesBeside(t *testing.T) {
	doc := func(tuple string) string {
		return useDoc(`{allOf: [{prefixItems: `+tuple+`}, {prefixItems: [{}, {}]}], unevaluatedItems: {type: integer}}`, "sent")
	}
	assert.Contains(t, gradedSummaries(diffCaseSpecs(t, doc(`[{}]`), doc(`[{}, {}, {type: integer}]`))), "info added document.components.schemas.S.allOf[0].prefixItems[2]")
}

// A $ref changed alike in two components is compared for each where a use of one of
// them stands beside an entry that defines a property, whichever comes first.
func TestDiffChangedRefIsComparedWhereAUseOfItsComponentDefinesAProperty(t *testing.T) {
	for _, said := range []string{"C1", "C2"} {
		t.Run(said, func(t *testing.T) {
			plain := map[string]string{"C1": "C2", "C2": "C1"}[said]
			doc := func(name string) string {
				return `
openapi: 3.0.3
info: {title: T, version: "1"}
paths:
  /plain: {post: {requestBody: {content: {a/b: {schema: {$ref: "#/components/schemas/` + plain + `"}}}}, responses: {"204": {description: ok}}}}
  /said: {post: {requestBody: {content: {a/b: {schema: {allOf: [{$ref: "#/components/schemas/` + said + `"}, {properties: {note: {type: integer}}}]}}}}, responses: {"204": {description: ok}}}}
components:
  schemas:
    C1: {$ref: "#/components/schemas/` + name + `"}
    C2: {$ref: "#/components/schemas/` + name + `"}
    Old: {type: object, properties: {a: {type: string}}}
    New: {type: object, properties: {a: {type: string}, note: {type: string}}}
`
			}
			const at = "document.components.schemas."
			assert.ElementsMatch(t, []string{
				"info modified " + at + plain + ".$ref", "info added " + at + plain + ".properties.note",
				"error modified " + at + said + ".$ref", "error added " + at + said + ".properties.note",
			}, gradedSummaries(diffCaseSpecs(t, doc("Old"), doc("New"))))
		})
	}
}

// A $ref changed alike in two components is compared for each where a use of one stands,
// in either document, beside a keyword that names a property or a position, and once
// where nothing beside a use does.
func TestDiffChangedRefIsComparedByWhatStandsBesideAUseOfItsComponent(t *testing.T) {
	const object, note = `{type: object, properties: {a: {type: string}}}`, `{type: object, properties: {a: {type: string}, note: {type: string}}}`
	const one, two = `[{type: string}]`, `[{type: string}, {type: string}]`
	for _, tt := range []struct {
		name, version    string
		beside           string
		short, long, end string
		named            bool
	}{
		{"required", "3.1.0", `{required: [note]}`, object, note, ".properties.note", true},
		{"properties", "3.1.0", `{properties: {note: {type: integer}}}`, object, note, ".properties.note", true},
		{"patternProperties", "3.1.0", `{patternProperties: {"^note$": {type: integer}}}`, object, note, ".properties.note", true},
		{"dependentRequired", "3.1.0", `{dependentRequired: {note: [a]}}`, object, note, ".properties.note", true},
		{"dependentSchemas", "3.1.0", `{dependentSchemas: {note: {type: object}}}`, object, note, ".properties.note", true},
		{"propertyNames", "3.1.0", `{propertyNames: {enum: [a, note]}}`, object, note, ".properties.note", true},
		{"prefixItems", "3.1.0", `{prefixItems: [{type: string}, {type: integer}]}`, `{prefixItems: ` + one + `}`, `{prefixItems: ` + two + `}`, ".prefixItems[1]", true},
		{"items of OAS 2.0", "2.0", `{items: [{type: string}, {type: integer}]}`, `{items: ` + one + `}`, `{items: ` + two + `}`, ".items[1]", true},
		{"no name", "3.1.0", `{type: object}`, object, note, ".properties.note", false},
		{"no name in OAS 2.0", "2.0", `{maxProperties: 9}`, object, note, ".properties.note", false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			doc := func(name, beside, use string) string {
				return versionDoc(tt.version, `{properties: {plain: {$ref: "REF/C1"}, said: {allOf: [{$ref: "REF/C2"}, `+beside+`]}}}`,
					`C1: {$ref: "REF/`+name+`"}
C2: {$ref: "REF/`+name+`"}
Short: `+tt.short+`
Long: `+tt.long, use)
			}
			want := func(how, harmless string) []string {
				at := schemasPath(tt.version)
				summaries := []string{harmless + " modified " + at + "C1.$ref", harmless + " " + how + " " + at + "C1" + tt.end}
				if !tt.named {
					return append(summaries, harmless+" modified "+at+"C2.$ref")
				}
				return append(summaries, "error modified "+at+"C2.$ref", "error "+how+" "+at+"C2"+tt.end)
			}
			// Of the changes, those at the two components.
			graded := func(source, target string) []string {
				return slices.DeleteFunc(gradedSummaries(diffCaseSpecs(t, source, target)), func(summary string) bool {
					return strings.Contains(summary, schemasPath(tt.version)+"S.")
				})
			}
			// What an addition is compared with stands in the source, and what a removal is
			// in the target.
			const nothing = `{title: t}`
			for _, besideTarget := range []string{tt.beside, nothing} {
				assert.Equal(t, want("added", "info"), graded(doc("Short", tt.beside, "sent"), doc("Long", besideTarget, "sent")))
			}
			for _, besideSource := range []string{tt.beside, nothing} {
				assert.Equal(t, want("removed", "warning"), graded(doc("Long", besideSource, "received"), doc("Short", tt.beside, "received")))
			}
		})
	}
}

// An if applies its schema to the value the schema around it describes, so what
// stands around the if is said of a component the if uses.
func TestDiffOneSidedNamedAroundAnIf(t *testing.T) {
	doc := func(around, properties string) string {
		return useDoc(`{if: {$ref: "#/components/schemas/Base"}, then: {maxProperties: 9}`+around+`}`, "sent") + `    Base: {properties: ` + properties + `}
`
	}
	for around, want := range map[string]string{``: "info", `, required: [b]`: "error"} {
		result := diffCaseSpecs(t, doc(around, `{a: {}}`), doc(around, `{a: {}, b: {type: string}}`))
		assert.Equal(t, []string{want + " added document.components.schemas.Base.properties.b"}, gradedSummaries(result), around)
	}
}

// What is said beside a use of a component schema is not said of a reusable
// parameter of the same name.
func TestDiffOneSidedNamedBesideUsesOfOneKind(t *testing.T) {
	doc := func(properties string) string {
		return `
openapi: 3.1.0
info: {title: T, version: "1"}
paths:
  /a:
    post:
      parameters: [{$ref: "#/components/parameters/Base"}]
      requestBody: {content: {a/b: {schema: {$ref: "#/components/schemas/User"}}}}
      responses: {"204": {description: ok}}
components:
  parameters:
    Base: {name: q, in: query, schema: {type: object, properties: ` + properties + `}}
  schemas:
    Base: {type: object, properties: {a: {type: object}}}
    User: {allOf: [{$ref: "#/components/schemas/Base"}, {$ref: "#/components/schemas/Base/properties/a"}, {required: [b]}]}
`
	}
	result := diffCaseSpecs(t, doc(`{a: {}}`), doc(`{a: {}, b: {type: string}}`))
	assert.Equal(t, []string{"info added document.components.parameters.Base.schema.properties.b"}, gradedSummaries(result))
}

// A reference into a component written with no value leads to no schema.
func TestDiffReferenceIntoBlankComponent(t *testing.T) {
	doc := func(properties string) string {
		return useDoc(`{allOf: [{$ref: "#/components/schemas/Blank/properties/p"}, {properties: `+properties+`}]}`, "sent") + `    Blank:
`
	}
	var result *DiffResult
	require.NotPanics(t, func() { result = diffCaseSpecs(t, doc(`{a: {}}`), doc(`{a: {}, b: {type: string}}`)) })
	assertGrade(t, careful, strings.TrimSuffix(strings.Join(gradedSummaries(result), "|"), " added document.components.schemas.S.allOf[1].properties.b"))
}

// What is said beside a use of a component is said of the value the component
// applies to, and not of a value inside it.
func TestDiffOneSidedNamedBesideUsesOfAnotherValue(t *testing.T) {
	doc := func(inner string) string {
		return useDoc(`{allOf: [{$ref: "#/components/schemas/Base"}, {required: [b]}]}`, "sent") + `    Base: {properties: {p: {properties: ` + inner + `}}}
`
	}
	result := diffCaseSpecs(t, doc(`{a: {}}`), doc(`{a: {}, b: {type: string}}`))
	assert.Equal(t, []string{"info added document.components.schemas.Base.properties.p.properties.b"}, gradedSummaries(result))
}

// A property added to a component and one added to a value inside it, in one
// comparison, are each asked of their own place.
func TestDiffOneSidedNamedBesideUsesAtTwoDepths(t *testing.T) {
	doc := func(properties string) string {
		return useDoc(`{allOf: [{$ref: "#/components/schemas/Base"}, {required: [b]}]}`, "sent") + `    Base: {properties: {a0: {properties: ` + properties + `}, a: {}, z: {properties: ` + properties + `}` + strings.TrimPrefix(properties, "{a: {}") + `}
`
	}
	const at = "document.components.schemas.Base.properties."
	source, target := parseCase(t, doc(`{a: {}}`)), parseCase(t, doc(`{a: {}, b: {type: string}}`))
	d := New()
	d.Mode = ModeBreaking
	for range 50 {
		result, err := d.DiffParsed(source, target)
		require.NoError(t, err)
		require.ElementsMatch(t, []string{"info added " + at + "a0.properties.b", "error added " + at + "b", "info added " + at + "z.properties.b"}, gradedSummaries(result))
	}
}

// A use of a schema with a discriminator says something of a subtype's property only
// where a value there can be of the subtype: not where another subtype includes it.
func TestDiffOneSidedNamedBesideUsesOfParent(t *testing.T) {
	const pet = `{$ref: "#/components/schemas/Pet"}`
	doc := func(use, cat string) string {
		return `
openapi: 3.0.3
info: {title: T, version: "1"}
paths:
  /pets: {post: {requestBody: {content: {a/b: {schema: ` + use + `}}}, responses: {"204": {description: ok}}}}
  /dogs: {post: {requestBody: {content: {a/b: {schema: {$ref: "#/components/schemas/Dog"}}}}, responses: {"204": {description: ok}}}}
components:
  schemas:
    Pet: {type: object, required: [petType], properties: {petType: {type: string}}, discriminator: {propertyName: petType}}
    Cat: {allOf: [` + pet + `, {type: object, properties: ` + cat + `}]}
    Dog: {allOf: [` + pet + `, {type: object, required: [note], properties: {bark: {type: boolean}}}]}
    Wrap: {allOf: [` + pet + `], required: [note]}
`
	}
	for _, tt := range []struct{ name, use, want string }{
		// Dog requires the name, and no value of Dog is a Cat.
		{"the parent", pet, "info"},
		{"a required entry beside the parent", `{allOf: [` + pet + `, {required: [note]}]}`, "error"},
		{"a required entry in another name for the parent", `{$ref: "#/components/schemas/Wrap"}`, "error"},
		{"a required entry in another subtype", `{$ref: "#/components/schemas/Dog"}`, "info"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			result := diffCaseSpecs(t, doc(tt.use, `{mood: {type: string}}`), doc(tt.use, `{mood: {type: string}, note: {type: string}}`))
			assert.Equal(t, []string{tt.want + " added document.components.schemas.Cat.allOf[1].properties.note"}, gradedSummaries(result))
		})
	}
}

// A $ref changed alike in two places is compared in each where the schemas around it
// differ in what they say of a property by its name.
func TestDiffChangedRefIsComparedWhereARequiredEntryStandsBeside(t *testing.T) {
	doc := func(name string) string {
		return `
openapi: 3.1.0
info: {title: T, version: "1"}
paths:
  /a: {post: {requestBody: {content: {a/b: {schema: {allOf: [{$ref: "#/components/schemas/` + name + `"}]}}}}, responses: {"204": {description: ok}}}}
  /b: {post: {requestBody: {content: {a/b: {schema: {allOf: [{$ref: "#/components/schemas/` + name + `"}, {required: [note]}]}}}}, responses: {"204": {description: ok}}}}
  /c: {post: {requestBody: {content: {a/b: {schema: {$ref: "#/components/schemas/` + name + `"}}}}, responses: {"204": {description: ok}}}}
  /d: {post: {requestBody: {content: {a/b: {schema: {$ref: "#/components/schemas/` + name + `", required: [note]}}}}, responses: {"204": {description: ok}}}}
components:
  schemas:
    Old: {type: object, properties: {a: {type: string}}}
    New: {type: object, properties: {a: {type: string}, note: {type: string}}}
`
	}
	source, target := parseCase(t, doc("Old")), parseCase(t, doc("New"))
	d := New()
	d.Mode = ModeBreaking
	first, err := d.DiffParsed(source, target)
	require.NoError(t, err)
	const a, b = "document.paths./a.post.requestBody.content.a/b.schema.allOf[0]", "document.paths./b.post.requestBody.content.a/b.schema.allOf[0]"
	// The entry beside the $ref itself applies from OAS 3.1.
	const c, e = "document.paths./c.post.requestBody.content.a/b.schema", "document.paths./d.post.requestBody.content.a/b.schema"
	assert.ElementsMatch(t, []string{
		"info modified " + a + ".$ref", "info added " + a + ".properties.note",
		"error modified " + b + ".$ref", "error added " + b + ".properties.note",
		"info modified " + c + ".$ref", "info added " + c + ".properties.note",
		"error modified " + e + ".$ref", "error added " + e + ".properties.note",
	}, gradedSummaries(first))
	for range 50 {
		again, err := d.DiffParsed(source, target)
		require.NoError(t, err)
		require.Equal(t, first.Changes, again.Changes)
	}
}

// A $ref changed alike in two places is compared in each where one of them writes a
// keyword beside the $ref that names a property a level down, whichever of the two
// places comes first.
func TestDiffChangedRefIsComparedWhereAnEntryBesideItNamesAProperty(t *testing.T) {
	for _, beside := range []string{
		`allOf: [{required: [note]}]`,
		`anyOf: [{required: [note]}]`,
		`if: {}, then: {required: [note]}`,
		`dependentSchemas: {a: {required: [note]}}`,
		`allOf: [{patternProperties: {"^n": {type: integer}}}]`,
		`patternProperties: {"^n": {type: integer}}`,
	} {
		for _, saidAt := range []string{"/a", "/b"} {
			t.Run(beside+" at "+saidAt, func(t *testing.T) {
				plainAt := map[string]string{"/a": "/b", "/b": "/a"}[saidAt]
				doc := func(name string) string {
					return `
openapi: 3.1.0
info: {title: T, version: "1"}
paths:
  ` + plainAt + `: {post: {requestBody: {content: {a/b: {schema: {$ref: "#/components/schemas/` + name + `"}}}}, responses: {"204": {description: ok}}}}
  ` + saidAt + `: {post: {requestBody: {content: {a/b: {schema: {$ref: "#/components/schemas/` + name + `", ` + beside + `}}}}, responses: {"204": {description: ok}}}}
components:
  schemas:
    Old: {type: object, properties: {a: {type: string}}}
    New: {type: object, properties: {a: {type: string}, note: {type: string}}}
`
				}
				source, target := parseCase(t, doc("Old")), parseCase(t, doc("New"))
				d := New()
				d.Mode = ModeBreaking
				first, err := d.DiffParsed(source, target)
				require.NoError(t, err)
				plain, said := "document.paths."+plainAt+".post.requestBody.content.a/b.schema", "document.paths."+saidAt+".post.requestBody.content.a/b.schema"
				assert.ElementsMatch(t, []string{
					"info modified " + plain + ".$ref", "info added " + plain + ".properties.note",
					"error modified " + said + ".$ref", "error added " + said + ".properties.note",
				}, gradedSummaries(first))
				for range 50 {
					again, err := d.DiffParsed(source, target)
					require.NoError(t, err)
					require.Equal(t, first.Changes, again.Changes)
				}
			})
		}
	}
}

// A $ref changed alike in two components is compared for each where a use of one of
// them stands beside a required entry for a property, whichever component comes
// first.
func TestDiffChangedRefIsComparedWhereAUseOfItsComponentNamesAProperty(t *testing.T) {
	for _, version := range []string{"3.0.3", "3.1.0"} {
		for _, said := range []string{"C1", "C2"} {
			t.Run(version+" "+said, func(t *testing.T) {
				plain := map[string]string{"C1": "C2", "C2": "C1"}[said]
				doc := func(name string) string {
					return `
openapi: ` + version + `
info: {title: T, version: "1"}
paths:
  /plain: {post: {requestBody: {content: {a/b: {schema: {$ref: "#/components/schemas/` + plain + `"}}}}, responses: {"204": {description: ok}}}}
  /said: {post: {requestBody: {content: {a/b: {schema: {allOf: [{$ref: "#/components/schemas/` + said + `"}, {required: [note]}]}}}}, responses: {"204": {description: ok}}}}
components:
  schemas:
    C1: {$ref: "#/components/schemas/` + name + `"}
    C2: {$ref: "#/components/schemas/` + name + `"}
    Old: {type: object, properties: {a: {type: string}}}
    New: {type: object, properties: {a: {type: string}, note: {type: string}}}
`
				}
				source, target := parseCase(t, doc("Old")), parseCase(t, doc("New"))
				d := New()
				d.Mode = ModeBreaking
				first, err := d.DiffParsed(source, target)
				require.NoError(t, err)
				const at = "document.components.schemas."
				assert.ElementsMatch(t, []string{
					"info modified " + at + plain + ".$ref", "info added " + at + plain + ".properties.note",
					"error modified " + at + said + ".$ref", "error added " + at + said + ".properties.note",
				}, gradedSummaries(first))
				for range 50 {
					again, err := d.DiffParsed(source, target)
					require.NoError(t, err)
					require.Equal(t, first.Changes, again.Changes)
				}
			})
		}
	}
}

// A component no operation reaches is graded by how the components that use it are
// used, with the keyword one of them writes beside its use.
func TestDiffKeywordForOthersBesideUseByUnusedComponent(t *testing.T) {
	doc := func(beside, properties string) string {
		return `
openapi: 3.1.0
info: {title: T, version: "1"}
paths:
  /a: {get: {responses: {"204": {description: ok}}}}
components:
  schemas:
    Base: {type: object, properties: ` + properties + `}
    User: {allOf: [{$ref: "#/components/schemas/Base"}` + beside + `]}
`
	}
	const with, without = `{a: {type: string}, note: {type: string}}`, `{a: {type: string}}`
	const at = " document.components.schemas.Base.properties.note"
	for beside, want := range map[string][2]string{``: {"info", "warning"}, `, {additionalProperties: {type: integer}}`: {"error", "error"}} {
		assert.Equal(t, []string{want[0] + " added" + at}, gradedSummaries(diffCaseSpecs(t, doc(beside, without), doc(beside, with))), beside)
		assert.Equal(t, []string{want[1] + " removed" + at}, gradedSummaries(diffCaseSpecs(t, doc(beside, with), doc(beside, without))), beside)
	}
}

// A $ref changed alike in two components is compared for each where only one of
// them is used beside a keyword for other properties.
func TestDiffChangedRefIsComparedWhereAKeywordForOthersStandsBeside(t *testing.T) {
	doc := func(name string) string {
		return `
openapi: 3.0.3
info: {title: T, version: "1"}
paths:
  /plain: {post: {requestBody: {content: {a/b: {schema: {$ref: "#/components/schemas/Plain"}}}}, responses: {"204": {description: ok}}}}
  /said: {post: {requestBody: {content: {a/b: {schema: {allOf: [{$ref: "#/components/schemas/Said"}, {additionalProperties: true}]}}}}, responses: {"204": {description: ok}}}}
components:
  schemas:
    Plain: {$ref: "#/components/schemas/` + name + `"}
    Said: {$ref: "#/components/schemas/` + name + `"}
    Old: {type: object, properties: {a: {type: string}}}
    New: {type: object, properties: {a: {type: string}, note: {type: string}}}
`
	}
	graded := gradedSummaries(diffCaseSpecs(t, doc("Old"), doc("New")))
	assert.Contains(t, graded, "info added document.components.schemas.Plain.properties.note")
	assert.Contains(t, graded, "error added document.components.schemas.Said.properties.note")
}

// What a schema writes for other properties is the same for each property it gains,
// whichever is graded first.
func TestDiffKeywordForOthersHoldsForEachProperty(t *testing.T) {
	doc := func(properties string) string {
		return useDoc(`{allOf: [{properties: `+properties+`}], additionalProperties: true}`, "sent")
	}
	result := diffCaseSpecs(t, doc(`{a: {}}`), doc(`{a: {}, b: {type: string}, c: {type: string}}`))
	assert.ElementsMatch(t, []string{
		"error added document.components.schemas.S.allOf[0].properties.b",
		"error added document.components.schemas.S.allOf[0].properties.c",
	}, gradedSummaries(result))
}

// The index of the names the schemas beside a use write finds every schema
// namesProperty holds for.
func TestUsesSchemasNamingFindsWhatNamesProperty(t *testing.T) {
	texts := []string{
		`{required: [b], not: {enum: [b, d]}}`, `{required: [a, b, b]}`, `{properties: {b: {type: string}}}`, `{properties: {a: {}}}`,
		`{patternProperties: {"^b": {type: string}}}`, `{patternProperties: {"[b-c]": {type: string}}}`, `{patternProperties: {"^a$": {}}}`,
		`{dependentRequired: {b: [a]}}`, `{dependentRequired: {a: [c, b]}}`, `{dependentSchemas: {b: {}}}`,
		`{propertyNames: {enum: [a, b]}}`, `{propertyNames: {const: b}}`, `{propertyNames: {const: a}}`, `{title: t}`,
		`{propertyNames: {$ref: "#/components/schemas/S0/not"}}`, `{propertyNames: {anyOf: [{const: c}, {enum: [b]}]}}`,
		`{required: [b], properties: {b: {type: string}}, dependentSchemas: {b: {}}}`,
	}
	spec := `
openapi: 3.1.0
info: {title: T, version: "1"}
paths: {}
components:
  schemas:
`
	for i, text := range texts {
		spec += fmt.Sprintf("    S%d: %s\n", i, text)
	}
	parsed := parseCase(t, spec)
	document, ok := parsed.OAS3Document()
	require.True(t, ok)
	d := New()
	d.sourceRefs = newRefDoc(parsed)
	schemas := make([]*parser.Schema, 0, len(texts))
	for _, name := range maputil.SortedKeys(document.Components.Schemas) {
		schemas = append(schemas, document.Components.Schemas[name])
	}
	require.Len(t, schemas, len(texts))
	for _, name := range []string{"a", "b", "c", "d"} {
		test := func(schema *parser.Schema) bool {
			return d.namesProperty(inSource, schema, name, &parser.Schema{Type: "integer"})
		}
		var want, got []*parser.Schema
		for _, schema := range schemas {
			if test(schema) {
				want = append(want, schema)
			}
		}
		uses := &usesSchemas{schemas: schemas}
		for _, schema := range uses.naming(name) {
			if test(schema) {
				got = append(got, schema)
			}
		}
		for _, schema := range uses.anyName {
			if test(schema) && !slices.Contains(got, schema) {
				got = append(got, schema)
			}
		}
		assert.ElementsMatch(t, want, got, name)
		assert.NotEmpty(t, want, name+" is named by no schema, so the case checks nothing")
	}
}
