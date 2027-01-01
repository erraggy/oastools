package differ

import (
	"fmt"
	"math"
	"math/rand/v2"
	"runtime"
	"runtime/debug"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/erraggy/oastools/internal/equalutil"
	"github.com/erraggy/oastools/parser"
)

// versionDoc is a document of the given OAS version whose schema S is the given one,
// used the ways named ("sent", "received"). REF stands for the start of a reference
// to a schema, and more holds further schemas, each on a line of its own.
func versionDoc(version, schema, more string, uses ...string) string {
	sent, received := slices.Contains(uses, "sent"), slices.Contains(uses, "received")
	var doc, prefix string
	if version == "2.0" {
		prefix = "#/definitions"
		doc = `
swagger: "2.0"
info: {title: T, version: "1"}
paths:
  /other: {get: {responses: {"204": {description: ok}}}}`
		if sent {
			doc += `
  /send:
    post:
      parameters: [{name: body, in: body, schema: {$ref: "#/definitions/S"}}]
      responses: {"204": {description: ok}}`
		}
		if received {
			doc += `
  /receive:
    get:
      responses: {"200": {description: ok, schema: {$ref: "#/definitions/S"}}}`
		}
		doc += `
definitions:
  S: ` + schema + "\n"
		for line := range strings.SplitSeq(more, "\n") {
			if line != "" {
				doc += "  " + line + "\n"
			}
		}
	} else {
		prefix = "#/components/schemas"
		doc = `
openapi: ` + version + `
info: {title: T, version: "1"}
paths:
  /other: {get: {responses: {"204": {description: ok}}}}`
		if sent {
			doc += `
  /send:
    post:
      requestBody: {content: {application/json: {schema: {$ref: "#/components/schemas/S"}}}}
      responses: {"204": {description: ok}}`
		}
		if received {
			doc += `
  /receive:
    get:
      responses: {"200": {description: ok, content: {application/json: {schema: {$ref: "#/components/schemas/S"}}}}}`
		}
		doc += `
components:
  schemas:
    S: ` + schema + "\n"
		for line := range strings.SplitSeq(more, "\n") {
			if line != "" {
				doc += "    " + line + "\n"
			}
		}
	}
	return strings.ReplaceAll(doc, "REF", prefix)
}

// schemasPath returns where a document of the given version holds its schemas.
func schemasPath(version string) string {
	if version == "2.0" {
		return "document.definitions."
	}
	return "document.components.schemas."
}

// In OAS 2.0 and 3.0 a readOnly property is no part of a request, and its required
// entry holds for a response only. From OAS 3.1 readOnly is an annotation: a request
// can hold the property, and a required entry asks for it there too. So a change that
// refuses a value of such a property, or asks for it, breaks a client that sends the
// schema from 3.1 and nobody before.
func TestDiffReadOnlyByVersion(t *testing.T) {
	const info, warning, breaks = "info", "warning", "error"
	type grades struct{ sent, received, both string }
	for _, tt := range []struct {
		name           string
		source, target string
		more           string
		change         string
		// unsent holds the grades in OAS 2.0 and 3.0, and annotation those from 3.1.
		unsent, annotation grades
	}{
		{"a readOnly property becomes required", `{type: object, properties: {id: {type: string, readOnly: true}}}`,
			`{type: object, required: [id], properties: {id: {type: string, readOnly: true}}}`, "",
			"added S.required[id]", grades{info, info, info}, grades{breaks, info, breaks}},
		{"an enum value removed from a readOnly property", `{type: object, properties: {id: {type: string, readOnly: true, enum: [a, b]}}}`,
			`{type: object, properties: {id: {type: string, readOnly: true, enum: [a]}}}`, "",
			"removed S.properties.id.enum", grades{info, info, info}, grades{breaks, info, breaks}},
		{"an enum value added to a readOnly property", `{type: object, properties: {id: {type: string, readOnly: true, enum: [a]}}}`,
			`{type: object, properties: {id: {type: string, readOnly: true, enum: [a, b]}}}`, "",
			"added S.properties.id.enum", grades{info, breaks, breaks}, grades{info, breaks, breaks}},
		{"a readOnly property no longer required", `{required: [a], properties: {a: {readOnly: true}}}`, `{properties: {a: {readOnly: true}}}`, "",
			"removed S.required[a]", grades{info, breaks, breaks}, grades{info, breaks, breaks}},
		{"readOnly on the schema a $ref names, which becomes required", `{type: object, properties: {id: {$ref: "REF/Id"}}}`,
			`{type: object, required: [id], properties: {id: {$ref: "REF/Id"}}}`, `Id: {type: string, readOnly: true}`,
			"added S.required[id]", grades{info, info, info}, grades{breaks, info, breaks}},
		// A readOnly that comes can have a request refused for holding the property, at
		// every version. One that goes can have one refused only where the required entry
		// of a readOnly property holds for no request.
		{"readOnly added", `{properties: {id: {type: string}}}`, `{properties: {id: {type: string, readOnly: true}}}`, "",
			"modified S.properties.id.readOnly", grades{breaks, warning, breaks}, grades{breaks, warning, breaks}},
		{"readOnly removed", `{properties: {id: {type: string, readOnly: true}}}`, `{properties: {id: {type: string}}}`, "",
			"modified S.properties.id.readOnly", grades{breaks, warning, breaks}, grades{warning, warning, warning}},
		{"readOnly added to a required property", `{required: [id], properties: {id: {type: string}}}`, `{required: [id], properties: {id: {type: string, readOnly: true}}}`, "",
			"modified S.properties.id.readOnly", grades{breaks, warning, breaks}, grades{breaks, warning, breaks}},
		{"readOnly removed from a required property", `{required: [id], properties: {id: {type: string, readOnly: true}}}`, `{required: [id], properties: {id: {type: string}}}`, "",
			"modified S.properties.id.readOnly", grades{breaks, warning, breaks}, grades{warning, warning, warning}},
		{"a readOnly allOf entry of a property removed", `{properties: {id: {allOf: [{type: string}, {readOnly: true}]}}}`, `{properties: {id: {allOf: [{type: string}]}}}`, "",
			"removed S.properties.id.allOf[1]", grades{breaks, info, breaks}, grades{warning, info, warning}},
		// Before OAS 3.1 a keyword beside a $ref is ignored, so the property is an
		// ordinary one there.
		{"readOnly beside a $ref, which becomes required", `{type: object, properties: {id: {$ref: "REF/Id", readOnly: true}}}`,
			`{type: object, required: [id], properties: {id: {$ref: "REF/Id", readOnly: true}}}`, `Id: {type: string}`,
			"added S.required[id]", grades{breaks, info, breaks}, grades{breaks, info, breaks}},
		{"readOnly and an enum beside a $ref, which loses a value", `{type: object, properties: {id: {$ref: "REF/Id", readOnly: true, enum: [a, b]}}}`,
			`{type: object, properties: {id: {$ref: "REF/Id", readOnly: true, enum: [a]}}}`, `Id: {type: string}`,
			"removed S.properties.id.enum", grades{info, info, info}, grades{breaks, info, breaks}},

		// Under that name an open object takes, or can hold, anything before the
		// property is defined and after it is removed.
		{"a readOnly property added", `{properties: {a: {}}}`, `{properties: {a: {}, b: {readOnly: true}}}`, "",
			"added S.properties.b", grades{info, info, info}, grades{info, info, info}},
		{"a readOnly property added beside additionalProperties: true", `{additionalProperties: true, properties: {a: {}}}`,
			`{additionalProperties: true, properties: {a: {}, b: {readOnly: true}}}`, "",
			"added S.properties.b", grades{breaks, info, breaks}, grades{breaks, info, breaks}},
		{"a property that an entry says is readOnly added beside additionalProperties: true", `{additionalProperties: true, properties: {a: {}}}`,
			`{additionalProperties: true, properties: {a: {}, b: {allOf: [{readOnly: true}]}}}`, "",
			"added S.properties.b", grades{breaks, info, breaks}, grades{breaks, info, breaks}},
		{"a readOnly property defined that was required", `{required: [b], properties: {a: {}}}`, `{required: [b], properties: {a: {}, b: {readOnly: true}}}`, "",
			"added S.properties.b", grades{breaks, info, breaks}, grades{breaks, info, breaks}},
		{"a readOnly property removed", `{properties: {a: {}, b: {readOnly: true}}}`, `{properties: {a: {}}}`, "",
			"removed S.properties.b", grades{warning, warning, warning}, grades{warning, warning, warning}},
		{"a readOnly property added to a closed object", `{additionalProperties: false, properties: {a: {}}}`,
			`{additionalProperties: false, properties: {a: {}, b: {readOnly: true}}}`, "",
			"added S.properties.b", grades{info, breaks, breaks}, grades{info, breaks, breaks}},
		// Where a readOnly property is not sent its required entry holds for nothing
		// sent, so removing the property puts the entry into effect and defining one
		// takes it out of effect.
		{"a required readOnly property removed", `{required: [b], properties: {a: {}, b: {readOnly: true}}}`, `{required: [b], properties: {a: {}}}`, "",
			"removed S.properties.b", grades{breaks, breaks, breaks}, grades{warning, breaks, breaks}},
		{"a readOnly property removed that was not required", `{required: [a], properties: {a: {}, b: {readOnly: true}}}`, `{required: [a], properties: {a: {}}}`, "",
			"removed S.properties.b", grades{warning, warning, warning}, grades{warning, warning, warning}},
		{"a readOnly property defined that was required of a closed object", `{required: [b], additionalProperties: false, properties: {a: {}}}`,
			`{required: [b], additionalProperties: false, properties: {a: {}, b: {readOnly: true}}}`, "",
			"added S.properties.b", grades{info, breaks, breaks}, grades{info, breaks, breaks}},
		{"a readOnly property defined that was required under a not", `{not: {required: [b], properties: {a: {}}}}`,
			`{not: {required: [b], properties: {a: {}, b: {readOnly: true}}}}`, "",
			"added S.not.properties.b", grades{breaks, info, breaks}, grades{info, info, info}},
		// A property that is both is used both ways at every version.
		{"an enum value removed from a property that is both", `{properties: {id: {readOnly: true, writeOnly: true, enum: [a, b]}}}`, `{properties: {id: {readOnly: true, writeOnly: true, enum: [a]}}}`, "",
			"removed S.properties.id.enum", grades{breaks, info, breaks}, grades{breaks, info, breaks}},
		{"a property that is both becomes required", `{properties: {id: {readOnly: true, writeOnly: true}}}`, `{required: [id], properties: {id: {readOnly: true, writeOnly: true}}}`, "",
			"added S.required[id]", grades{breaks, info, breaks}, grades{breaks, info, breaks}},
		{"a readOnly property added under a not", `{not: {properties: {a: {}}}}`, `{not: {properties: {a: {}, b: {readOnly: true}}}}`, "",
			"added S.not.properties.b", grades{info, info, info}, grades{info, info, info}},
		{"an enum value removed inside a readOnly property", `{properties: {p: {readOnly: true, properties: {q: {enum: [a, b]}}}}}`,
			`{properties: {p: {readOnly: true, properties: {q: {enum: [a]}}}}}`, "",
			"removed S.properties.p.properties.q.enum", grades{info, info, info}, grades{breaks, info, breaks}},
		{"a readOnly property added inside a readOnly one", `{properties: {p: {readOnly: true, properties: {a: {}}}}}`,
			`{properties: {p: {readOnly: true, properties: {a: {}, b: {readOnly: true}}}}}`, "",
			"added S.properties.p.properties.b", grades{info, info, info}, grades{info, info, info}},
		{"a writeOnly property removed inside a closed readOnly one", `{properties: {p: {readOnly: true, additionalProperties: false, properties: {a: {}, b: {writeOnly: true}}}}}`,
			`{properties: {p: {readOnly: true, additionalProperties: false, properties: {a: {}}}}}`, "",
			"removed S.properties.p.properties.b", grades{warning, warning, warning}, grades{breaks, warning, breaks}},
		{"an enum value added to a readOnly property under not", `{not: {properties: {a: {readOnly: true, enum: [a]}}}}`,
			`{not: {properties: {a: {readOnly: true, enum: [a, b]}}}}`, "",
			"added S.not.properties.a.enum", grades{info, info, info}, grades{breaks, info, breaks}},
		{"an enum value removed from a readOnly property under not", `{not: {properties: {a: {readOnly: true, enum: [a, b]}}}}`,
			`{not: {properties: {a: {readOnly: true, enum: [a]}}}}`, "",
			"removed S.not.properties.a.enum", grades{info, breaks, breaks}, grades{info, breaks, breaks}},
	} {
		for _, version := range []string{"2.0", "3.0.3", "3.1.0", "3.2.0"} {
			if version == "2.0" && strings.Contains(tt.source, "not:") {
				continue // OAS 2.0 has no `not`
			}
			t.Run(tt.name+" at "+version, func(t *testing.T) {
				want := tt.annotation
				if version == "2.0" || version == "3.0.3" {
					want = tt.unsent
				}
				how, suffix, _ := strings.Cut(tt.change, " ")
				for _, use := range []struct {
					uses []string
					want string
				}{
					{[]string{"sent"}, want.sent}, {[]string{"received"}, want.received},
					{[]string{"sent", "received"}, want.both}, {nil, want.both},
				} {
					result := diffCaseSpecs(t, versionDoc(version, tt.source, tt.more, use.uses...), versionDoc(version, tt.target, tt.more, use.uses...))
					assert.Equal(t, []string{use.want + " " + how + " " + schemasPath(version) + suffix}, gradedSummaries(result), "used %v", use.uses)
				}
			})
		}
	}
}

// Each document goes by its own version: a required entry added for a readOnly
// property is graded by what the target says of the property.
func TestDiffReadOnlyAcrossVersions(t *testing.T) {
	const optional, required = `{type: object, properties: {id: {type: string, readOnly: true}}}`, `{type: object, required: [id], properties: {id: {type: string, readOnly: true}}}`
	grade := func(from, to string) string {
		result := diffCaseSpecs(t, versionDoc(from, optional, "", "sent"), versionDoc(to, required, "", "sent"))
		for _, summary := range gradedSummaries(result) {
			if got, ok := strings.CutSuffix(summary, " added document.components.schemas.S.required[id]"); ok {
				return got
			}
		}
		return "nothing"
	}
	assert.Equal(t, "error", grade("3.0.3", "3.1.0"))
	assert.Equal(t, "info", grade("3.1.0", "3.0.3"))
}

// What becomes of a readOnly property is graded by the version of each document: the
// source says what a client may do before, and the target what it may do after.
func TestDiffReadOnlyBetweenEveryTwoVersions(t *testing.T) {
	const plain, readOnly = `{type: object, properties: {id: {type: string}}}`, `{type: object, properties: {id: {type: string, readOnly: true}}}`
	const required, gone = `{type: object, required: [id], properties: {id: {type: string, readOnly: true}}}`, `{type: object, required: [id], properties: {a: {}}}`
	const requiredBesideA = `{type: object, required: [id], properties: {a: {}, id: {type: string, readOnly: true}}}`
	// Where OAS 2.0 and 3.0 are the old versions, and 3.1 and later the new ones, the grades
	// go from an old to an old one, from an old to a new, from a new to a new and from a
	// new to an old.
	for _, tt := range []struct {
		name, source, target string
		sent, received       [4]string
	}{
		{"readOnly added", plain, readOnly, [4]string{"error", "error", "error", "error"}, [4]string{"warning", "warning", "warning", "warning"}},
		{"readOnly removed", readOnly, plain, [4]string{"error", "error", "warning", "warning"}, [4]string{"warning", "warning", "warning", "warning"}},
		{"optional and unchanged", readOnly, readOnly, [4]string{"", "", "", "error"}, [4]string{}},
		{"required and unchanged", required, required, [4]string{"", "error", "", "error"}, [4]string{}},
		{"required and gone from properties", requiredBesideA, gone, [4]string{"error", "error", "warning", "warning"}, [4]string{"error", "error", "error", "error"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			gravest := func(from, to, use string) string {
				parsed := func(version, schema string) parser.ParseResult {
					uses := map[string][]string{"sent": {"sent"}, "received": {"received"}, "both": {"sent", "received"}}[use]
					if version != "unknown" {
						return parseCase(t, versionDoc(version, schema, "", uses...))
					}
					result := parseCase(t, versionDoc("3.2.0", schema, "", uses...))
					result.OASVersion = parser.Unknown
					return result
				}
				d := New()
				d.Mode = ModeBreaking
				result, err := d.DiffParsed(parsed(from, tt.source), parsed(to, tt.target))
				require.NoError(t, err)
				worst := ""
				for _, change := range result.Changes {
					if !strings.HasPrefix(change.Path, "document.definitions.") && !strings.HasPrefix(change.Path, "document.components.") {
						continue
					}
					if worst == "" || worst == "info" || worst == "warning" && change.Severity == SeverityError {
						worst = change.Severity.String()
					}
				}
				return worst
			}
			for _, from := range []string{"2.0", "3.0.3", "3.1.0", "3.2.0", "unknown"} {
				for _, to := range []string{"2.0", "3.0.3", "3.1.0", "3.2.0", "unknown"} {
					fromOld, toOld := from < "3.1", to < "3.1"
					kind := 2
					switch {
					case fromOld && toOld:
						kind = 0
					case fromOld:
						kind = 1
					case toOld:
						kind = 3
					}
					both := tt.sent[kind]
					if tt.received[kind] == "error" || both == "" {
						both = tt.received[kind]
					}
					for use, want := range map[string]string{"sent": tt.sent[kind], "received": tt.received[kind], "both": both} {
						assert.Equal(t, want, gravest(from, to, use), "%s to %s, %s", from, to, use)
					}
				}
			}
		})
	}
}

// A required entry both documents have for a readOnly property holds for a request in
// the one that is OAS 3.1 or later alone, so a request without the property is refused
// after the version is raised.
func TestDiffReadOnlyRequiredInBothAcrossVersions(t *testing.T) {
	const info, breaks = "info", "error"
	const id = `{type: string, readOnly: true}`
	const own = `{type: object, required: [id], properties: {id: ` + id + `}}`
	for _, tt := range []struct {
		name, schema, more string
		raised, lowered    string // the grades in a request, and nothing where no change is reported
	}{
		{"in the schema", own, "", breaks, info},
		{"by the schema a $ref names", `{type: object, required: [id], properties: {id: {$ref: "REF/Id"}}}`, `Id: ` + id, breaks, info},
		{"in an entry beside the required one", `{allOf: [{required: [id]}, {$ref: "REF/Base"}]}`, `Base: {type: object, properties: {id: ` + id + `}}`, breaks, info},
		{"under a not", `{not: ` + own + `}`, "", info, breaks},
		// The readOnly can stand in another schema that applies to the same object than
		// the one that defines the property too.
		{"in an entry of the schema that defines the property", `{type: object, required: [id], properties: {id: {type: string}}, allOf: [{properties: {id: {readOnly: true}}}]}`, "", breaks, info},
		{"in a base whose property is described again", `{allOf: [{$ref: "REF/Base"}, {type: object, required: [id], properties: {id: {type: string}}}]}`, `Base: {type: object, properties: {id: ` + id + `}}`, breaks, info},
		{"by the schema a $ref in an allOf of the property names", `{type: object, required: [id], properties: {id: {description: d, allOf: [{$ref: "REF/Id"}]}}}`, `Id: ` + id, breaks, info},
		{"in an entry of an allOf of the property", `{type: object, required: [id], properties: {id: {allOf: [{$ref: "REF/Id"}, {readOnly: true}]}}}`, `Id: {type: string}`, breaks, info},
		{"in an entry of an anyOf of the property", `{type: object, required: [id], properties: {id: {anyOf: [{type: integer}, ` + id + `]}}}`, "", breaks, info},
		{"in an entry of a oneOf of the property", `{type: object, required: [id], properties: {id: {oneOf: [{type: integer}, ` + id + `]}}}`, "", breaks, info},
		{"in the oneOf beside the anyOf that requires it", `{anyOf: [{required: [id]}], oneOf: [{properties: {id: ` + id + `}}]}`, "", breaks, info},
		{"in another schema of one property", `{allOf: [{properties: {o: {required: [id]}}}, {properties: {o: {properties: {id: ` + id + `}}}}]}`, "", breaks, info},
		{"in another schema of one element", `{allOf: [{items: {required: [id]}}, {items: {properties: {id: ` + id + `}}}]}`, "", breaks, info},
		{"in the schema for other properties, of a property", `{allOf: [{additionalProperties: {required: [id]}}, {properties: {o: {properties: {id: ` + id + `}}}}]}`, "", breaks, info},
		{"in a property, of the schema for other properties", `{allOf: [{properties: {o: {required: [id]}}}, {additionalProperties: {properties: {id: ` + id + `}}}]}`, "", breaks, info},
		{"in another schema for other properties", `{allOf: [{additionalProperties: {required: [id]}}, {additionalProperties: {properties: {id: ` + id + `}}}]}`, "", breaks, info},
		{"in a recursive component used beside", `{allOf: [{$ref: "REF/Node"}, {properties: {next: {properties: {next: {required: [id]}}}}}]}`, `Node: {type: object, properties: {id: ` + id + `, next: {$ref: "REF/Node"}}}`, breaks, info},
		{"beside a schema whose discriminator names the required one", `{properties: {o: {allOf: [{$ref: "REF/Base"}, {properties: {id: ` + id + `}}]}}}`, `Base: {type: object, discriminator: {propertyName: kind}, properties: {kind: {type: string}}}
Sub: {allOf: [{$ref: "REF/Base"}, {required: [id]}]}`, breaks, info},
		{"beside a schema whose discriminator names the required one through another", `{properties: {o: {allOf: [{$ref: "REF/Base"}, {properties: {id: ` + id + `}}]}}}`, `Base: {type: object, discriminator: {propertyName: kind}, properties: {kind: {type: string}}}
Mid: {allOf: [{$ref: "REF/Base"}, {properties: {m: {}}}]}
Sub: {allOf: [{$ref: "REF/Mid"}, {required: [id], properties: {z: {}}}]}`, breaks, info},
		// OAS 3.0 has neither keyword, so the entry holds for nothing there.
		{"in a then", `{then: ` + own + `}`, "", breaks, info},
		{"around a dependentSchemas entry", `{properties: {id: ` + id + `}, dependentSchemas: {z: {required: [id]}}}`, "", breaks, info},
		{"around a then", `{properties: {id: ` + id + `}, if: {type: object}, then: {required: [id]}}`, "", breaks, info},
		{"around an else", `{properties: {id: ` + id + `}, if: {type: string}, else: {required: [id]}}`, "", breaks, info},
		// Another value of the property can lead to another branch, whichever way the version goes.
		{"around an if", `{properties: {id: ` + id + `}, if: {required: [id]}, then: {maxProperties: 1}}`, "", breaks, breaks},
		// One of the schemas applies to another value than the one with the entry.
		{"in another property", `{allOf: [{properties: {o: {required: [id]}}}, {properties: {p: {properties: {id: ` + id + `}}}}]}`, "", "", ""},
		{"in a property the schema for others is not for", `{allOf: [{properties: {o: {}}, additionalProperties: {required: [id]}}, {properties: {o: {properties: {id: ` + id + `}}}}]}`, "", "", ""},
		{"in the object around", `{properties: {id: ` + id + `, o: {required: [id], properties: {id: {type: string}}}}}`, "", "", ""},
		// A value of Cat has to match Cat alone, whatever Dog says of its own.
		{"in another entry of a oneOf", `{oneOf: [{$ref: "REF/Cat"}, {$ref: "REF/Dog"}]}`, `Cat: {type: object, required: [id], properties: {id: {type: string}}}
Dog: {type: object, properties: {id: ` + id + `}}`, "", ""},
		{"in another entry of an anyOf", `{anyOf: [{required: [id]}, {properties: {id: ` + id + `}}]}`, "", "", ""},
		{"in another subtype of one base", `{$ref: "REF/Base"}`, `Base: {type: object, discriminator: {propertyName: kind}, properties: {kind: {type: string}}}
Cat: {allOf: [{$ref: "REF/Base"}, {required: [id], properties: {id: {type: string}}}]}
Dog: {allOf: [{$ref: "REF/Base"}, {properties: {id: ` + id + `}}]}`, "", ""},
		// The mapping leads to a property of R, which is not R itself.
		{"around the place a discriminator maps to", `{allOf: [{$ref: "REF/Base"}, {required: [id]}]}`, `Base: {type: object, discriminator: {propertyName: kind, mapping: {r: "REF/R/properties/x"}}, properties: {kind: {type: string}}}
R: {properties: {id: ` + id + `, x: {type: object}}}`, "", ""},
		// OAS 3.0 ignores what stands beside a $ref.
		{"in an entry beside its $ref", `{allOf: [{required: [id]}, {$ref: "REF/Base", properties: {id: ` + id + `}}]}`, `Base: {type: object}`, "", ""},
		{"in an entry beside its $ref, of one property", `{allOf: [{properties: {o: {required: [id]}}}, {$ref: "REF/Base", properties: {o: {properties: {id: ` + id + `}}}}]}`, `Base: {type: object}`, "", ""},
		{"beside the $ref of the entry before, of one property", `{allOf: [{$ref: "REF/Base", properties: {o: {properties: {id: ` + id + `}}}}, {properties: {o: {required: [id]}}}]}`, `Base: {type: object}`, "", ""},
		{"with writeOnly", `{type: object, required: [id], properties: {id: {readOnly: true, writeOnly: true}}}`, "", "", ""},
		// OAS 3.0 ignores readOnly beside a $ref, so the entry holds in both.
		{"beside a $ref", `{type: object, required: [id], properties: {id: {$ref: "REF/Id", readOnly: true}}}`, `Id: {type: string}`, "", ""},
		{"another property", `{type: object, required: [a], properties: {a: {}, id: ` + id + `}}`, "", "", ""},
		{"a property nothing defines", `{type: object, required: [a]}`, "", "", ""},
		{"writeOnly", `{type: object, required: [id], properties: {id: {type: string, writeOnly: true}}}`, "", "", ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			graded := func(from, to string, uses ...string) string {
				var found []string
				for _, change := range diffCaseSpecs(t, versionDoc(from, tt.schema, tt.more, uses...), versionDoc(to, tt.schema, tt.more, uses...)).Changes {
					if strings.Contains(change.Path, ".required[") {
						assert.Equal(t, ChangeTypeModified, change.Type)
						found = append(found, change.Severity.String())
					}
				}
				return strings.Join(found, " ")
			}
			for _, newer := range []string{"3.1.0", "3.2.0"} {
				for _, uses := range [][]string{{"sent"}, {"sent", "received"}} {
					assert.Equal(t, tt.raised, graded("3.0.3", newer, uses...), "3.0.3 to %s, used %v", newer, uses)
					assert.Equal(t, tt.lowered, graded(newer, "3.0.3", uses...), "%s to 3.0.3, used %v", newer, uses)
				}
				if !slices.ContainsFunc([]string{"not:", "oneOf:", "anyOf:", "then:", "else:", "dependentSchemas:"}, func(keyword string) bool { return strings.Contains(tt.schema, keyword) }) { // OAS 2.0 has none
					assert.Equal(t, tt.raised, graded("2.0", newer, "sent"), "2.0 to %s", newer)
					assert.Equal(t, tt.lowered, graded(newer, "2.0", "sent"), "%s to 2.0", newer)
				}
				assert.Empty(t, graded("3.0.3", newer, "received"), "3.0.3 to %s in a response", newer)
			}
			assert.Empty(t, graded("2.0", "3.0.3", "sent"))
			assert.Empty(t, graded("3.1.0", "3.2.0", "sent"))
		})
	}
}

// A request of OAS 3.1 or later can hold a readOnly property, and before that one should
// not. So lowering the version tells a client to stop sending each such property, required
// or not, which is graded as adding the keyword within one version is.
func TestDiffReadOnlyPropertyWhereTheVersionIsLowered(t *testing.T) {
	const id = `{type: string, readOnly: true}`
	const no = "should not be sent in a request now: before OAS 3.1 a readOnly property is no part of one"
	const unclear = "may be one that should not be sent in a request now: before OAS 3.1 a readOnly property is no part of one, and whether this one is readOnly is not worked out"
	for _, tt := range []struct {
		name, schema, more string
		// at is where the property stands, and nothing where none is reported.
		at, message string
	}{
		{"optional", `{type: object, properties: {id: ` + id + `}}`, "", "S.properties.id", no},
		{"required", `{type: object, required: [id], properties: {id: ` + id + `}}`, "", "S.properties.id", no},
		{"by the schema a $ref names", `{type: object, properties: {id: {$ref: "REF/Id"}}}`, `Id: ` + id, "S.properties.id", no},
		{"by an allOf entry of the property", `{properties: {id: {allOf: [{$ref: "REF/Id"}, {readOnly: true}]}}}`, `Id: {type: string}`, "S.properties.id", no},
		{"by an anyOf entry of the property", `{properties: {id: {anyOf: [{type: integer}, ` + id + `]}}}`, "", "S.properties.id", no},
		{"in an allOf entry", `{allOf: [{$ref: "REF/Base"}, {properties: {id: {type: string}}}]}`, `Base: {properties: {id: ` + id + `}}`, "Base.properties.id", no},
		{"in a property", `{properties: {o: {properties: {id: ` + id + `}}}}`, "", "S.properties.o.properties.id", no},
		{"of an element", `{type: array, items: {properties: {id: ` + id + `}}}`, "", "S.items.properties.id", no},
		{"under a not", `{not: {properties: {id: ` + id + `}}}`, "", "S.not.properties.id", no},
		{"by a $ref that is not followed", `{properties: {id: {$ref: "other.yaml#/Id"}}}`, "", "S.properties.id", unclear},
		{"beside a $ref that is not followed", `{allOf: [{$ref: "other.yaml#/Base"}, {properties: {id: {type: string}}}]}`, "", "S.allOf[1].properties.id", unclear},

		{"in another property than the $ref that is not followed", `{properties: {id: {type: string}, o: {type: array, items: {$ref: "other.yaml#/Base"}}}}`, "", "", ""},
		{"writeOnly", `{properties: {id: {type: string, writeOnly: true}}}`, "", "", ""},
		{"with writeOnly", `{properties: {id: {readOnly: true, writeOnly: true}}}`, "", "", ""},
		{"with writeOnly beside a $ref that is not followed", `{properties: {id: {allOf: [{$ref: "other.yaml#/Id"}, {writeOnly: true}]}}}`, "", "", ""},
		{"neither", `{properties: {id: {type: string}}}`, "", "", ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			reported := func(from, to string, uses ...string) []string {
				var found []string
				for _, change := range diffCaseSpecs(t, versionDoc(from, tt.schema, tt.more, uses...), versionDoc(to, tt.schema, tt.more, uses...)).Changes {
					if !strings.Contains(change.Path, ".required[") {
						found = append(found, change.Severity.String()+" "+string(change.Type)+" "+change.Path+" "+change.Message)
					}
				}
				return found
			}
			for _, newer := range []string{"3.1.0", "3.2.0"} {
				for _, older := range []string{"2.0", "3.0.3"} {
					if older == "2.0" && (strings.Contains(tt.schema, "anyOf:") || strings.Contains(tt.schema, "not:")) {
						continue // OAS 2.0 has neither
					}
					var want []string
					if tt.at != "" {
						want = []string{`error modified ` + schemasPath(newer) + tt.at + ` property "id" ` + tt.message}
					}
					for _, uses := range [][]string{{"sent"}, {"sent", "received"}, {}} {
						got := reported(newer, older, uses...)
						assert.ElementsMatch(t, want, slices.DeleteFunc(got, func(line string) bool { return !strings.Contains(line, "readOnly property") }), "%s to %s, used %v", newer, older, uses)
					}
					for _, line := range reported(newer, older, "received") {
						assert.NotContains(t, line, "readOnly", "%s to %s in a response", newer, older)
					}
					for _, line := range reported(older, newer, "sent") {
						assert.NotContains(t, line, "readOnly property", "%s to %s", older, newer)
					}
				}
				assert.Empty(t, reported(newer, newer, "sent"))
			}
			assert.Empty(t, reported("3.2.0", "3.1.0", "sent"))
			assert.Empty(t, reported("3.0.3", "3.0.3", "sent"))
		})
	}
}

// Where both documents ignore what is written beside a $ref, changing it breaks no client
// (#907).
func TestDiffKeywordsBesideRefThatBothIgnore(t *testing.T) {
	const more = "Id: {type: string}\nOther: {type: integer}\nX: {type: object}"
	const note = "; before OAS 3.1 what is written beside a $ref is ignored"
	property := func(schema string) string { return `{properties: {id: ` + schema + `}}` }
	for _, tt := range []struct{ name, source, target, at string }{
		{"a limit added", property(`{$ref: "REF/Id"}`), property(`{$ref: "REF/Id", maxLength: 3}`), "properties.id.maxLength"},
		{"a limit changed", property(`{$ref: "REF/Id", maxLength: 3}`), property(`{$ref: "REF/Id", maxLength: 2}`), "properties.id.maxLength"},
		{"a limit removed", property(`{$ref: "REF/Id", maxLength: 3}`), property(`{$ref: "REF/Id"}`), "properties.id.maxLength"},
		{"another type", property(`{$ref: "REF/Id", type: string}`), property(`{$ref: "REF/Id", type: integer}`), "properties.id.type"},
		{"nullable removed", property(`{$ref: "REF/Id", nullable: true}`), property(`{$ref: "REF/Id"}`), "properties.id.nullable"},
		{"readOnly added", property(`{$ref: "REF/Id"}`), property(`{$ref: "REF/Id", readOnly: true}`), "properties.id.readOnly"},
		{"writeOnly added", property(`{$ref: "REF/Id"}`), property(`{$ref: "REF/Id", writeOnly: true}`), "properties.id.writeOnly"},
		{"writeOnly removed", property(`{$ref: "REF/Id", writeOnly: true}`), property(`{$ref: "REF/Id"}`), "properties.id.writeOnly"},
		{"a required entry of the component", `{$ref: "REF/X"}`, `{$ref: "REF/X", required: [id]}`, "required[id]"},
		{"a keyword inside", `{$ref: "REF/X", properties: {a: {type: string}}}`, `{$ref: "REF/X", properties: {a: {type: string, maxLength: 3}}}`, "properties.a.maxLength"},
		{"another $ref inside", `{$ref: "REF/X", properties: {a: {$ref: "REF/Id"}}}`, `{$ref: "REF/X", properties: {a: {$ref: "REF/Other"}}}`, "properties.a.$ref"},
	} {
		for _, versions := range [][2]string{{"2.0", "2.0"}, {"2.0", "3.0.3"}, {"3.0.3", "2.0"}, {"3.0.3", "3.0.3"}, {"3.1.0", "3.1.0"}} {
			result := diffCaseSpecs(t, versionDoc(versions[0], tt.source, more, "sent", "received"), versionDoc(versions[1], tt.target, more, "sent", "received"))
			var found []Change
			for _, change := range result.Changes {
				if strings.HasSuffix(change.Path, ".S."+tt.at) {
					found = append(found, change)
				}
			}
			name := tt.name + ", " + versions[0] + " to " + versions[1]
			if !assert.Len(t, found, 1, name) {
				continue
			}
			if versions[0] == "3.1.0" {
				assert.NotContains(t, found[0].Message, note, name)
				continue
			}
			assert.Equal(t, SeverityInfo, found[0].Severity, name)
			assert.Contains(t, found[0].Message, note, name)
			if versions[0] == versions[1] {
				assert.Len(t, result.Changes, 1, name)
				assert.False(t, result.HasBreakingChanges, name)
			}
		}
	}

	// The $ref itself is read, and what it now names is compared.
	result := diffCaseSpecs(t, versionDoc("3.0.3", property(`{$ref: "REF/Id", maxLength: 3}`), more, "sent"),
		versionDoc("3.0.3", property(`{$ref: "REF/Other"}`), more, "sent"))
	assert.ElementsMatch(t, []string{
		"info removed document.components.schemas.S.properties.id.maxLength",
		"error modified document.components.schemas.S.properties.id.type",
		"error modified document.components.schemas.S.properties.id.$ref",
	}, gradedSummaries(result))
	// A description says something to a reader at every version.
	for _, change := range diffCaseSpecs(t, versionDoc("3.0.3", property(`{$ref: "REF/Id"}`), more, "sent"),
		versionDoc("3.0.3", property(`{$ref: "REF/Id", description: d, x-a: 1}`), more, "sent")).Changes {
		assert.NotContains(t, change.Message, note)
	}
}

// A $ref inside what another one makes both documents ignore adds no second note.
func TestDiffRefInsideWhatAnotherRefIgnores(t *testing.T) {
	const more = "X: {type: object}\nY: {$ref: \"REF/X\"}\nZ: {type: string}"
	const note = "; before OAS 3.1 what is written beside a $ref is ignored"
	nested := func(inner string, depth int) string {
		for range depth {
			inner = `{$ref: "REF/X", properties: {a: ` + inner + `}}`
		}
		return inner
	}
	for _, depth := range []int{1, 2, 40} {
		at := "document.components.schemas.S" + strings.Repeat(".properties.a", depth)
		for _, tt := range []struct{ name, source, target, want string }{
			{"a keyword", `{$ref: "REF/X", maxLength: 3}`, `{$ref: "REF/X", maxLength: 2}`, "info modified " + at + ".maxLength"},
			{"another $ref", `{$ref: "REF/X"}`, `{$ref: "REF/Z"}`, "info modified " + at + ".$ref"},
			{"a title", `{$ref: "REF/X"}`, `{$ref: "REF/X", title: t}`, "info modified " + at + ".title"},
			{"a $ref to the same component", `{$ref: "REF/X"}`, `{$ref: "REF/Y"}`, ""},
		} {
			name := fmt.Sprintf("%s, %d deep", tt.name, depth)
			result := diffCaseSpecs(t, versionDoc("3.0.3", nested(tt.source, depth), more, "sent"), versionDoc("3.0.3", nested(tt.target, depth), more, "sent"))
			if tt.want == "" {
				assert.Empty(t, result.Changes, name)
				continue
			}
			if assert.Equal(t, []string{tt.want}, gradedSummaries(result), name) {
				assert.Equal(t, 1, strings.Count(result.Changes[0].Message, note), name)
			}
		}
	}

	// What comes after such a place is graded as anywhere else.
	result := diffCaseSpecs(t,
		versionDoc("3.0.3", `{properties: {a: {$ref: "REF/X", maxLength: 3}, b: {type: string, maxLength: 3}}}`, more, "sent"),
		versionDoc("3.0.3", `{properties: {a: {$ref: "REF/X", maxLength: 2}, b: {type: string, maxLength: 2}}}`, more, "sent"))
	assert.ElementsMatch(t, []string{
		"info modified document.components.schemas.S.properties.a.maxLength",
		"error modified document.components.schemas.S.properties.b.maxLength",
	}, gradedSummaries(result))
}

// A rule of the caller has the last word on what is ignored too.
func TestDiffRuleForAKeywordBesideARefThatBothIgnore(t *testing.T) {
	const more = "X: {type: string}"
	source := versionDoc("3.0.3", `{$ref: "REF/X", enum: [a, b]}`, more, "sent")
	target := versionDoc("3.0.3", `{$ref: "REF/X", enum: [a]}`, more, "sent")
	diff := func(rule *BreakingChangeRule) []string {
		t.Helper()
		before, err := parser.New().ParseBytes([]byte(source))
		require.NoError(t, err)
		after, err := parser.New().ParseBytes([]byte(target))
		require.NoError(t, err)
		d := New()
		d.Mode = ModeBreaking
		d.BreakingRules = &BreakingRulesConfig{Schema: &SchemaRules{Removed: rule}}
		result, err := d.DiffParsed(*before, *after)
		require.NoError(t, err)
		return gradedSummaries(result)
	}
	const change = "removed document.components.schemas.S.enum"
	critical := SeverityCritical
	assert.Equal(t, []string{"info " + change}, diff(nil))
	assert.Equal(t, []string{"critical " + change}, diff(&BreakingChangeRule{Severity: &critical}))
	assert.Empty(t, diff(&BreakingChangeRule{Ignore: true}))
}

// OAS 2.0 and 3.0 ignore what is written beside a $ref, and from OAS 3.1 it applies. So
// raising the version does what adding it does within one version, and lowering the version
// what removing it does.
func TestDiffKeywordsBesideRefByVersion(t *testing.T) {
	const more = "Id: {type: string}\nRead: {type: string, readOnly: true}\nWrite: {type: string, writeOnly: true}\nX: {type: object}"
	property := func(schema string) string { return `{properties: {id: ` + schema + `}}` }
	for _, tt := range []struct {
		name, schema string
		// at is where it is reported. raised and lowered hold the grade in a request and in a
		// response, with nothing where no change is reported.
		at              string
		raised, lowered [2]string
	}{
		{"readOnly", property(`{$ref: "REF/Id", readOnly: true}`), "properties.id.readOnly", [2]string{"error", "warning"}, [2]string{"warning", "warning"}},
		{"readOnly of a required property", `{required: [id], properties: {id: {$ref: "REF/Id", readOnly: true}}}`, "properties.id.readOnly", [2]string{"error", "warning"}, [2]string{"warning", "warning"}},
		{"readOnly in an entry of the property", property(`{allOf: [{$ref: "REF/Id", readOnly: true}]}`), "properties.id.allOf[0].readOnly", [2]string{"error", "warning"}, [2]string{"warning", "warning"}},
		{"readOnly of items", `{type: array, items: {$ref: "REF/Id", readOnly: true}}`, "items.readOnly", [2]string{"error", "warning"}, [2]string{"warning", "warning"}},
		{"readOnly of the schema", `{$ref: "REF/X", readOnly: true}`, "readOnly", [2]string{"error", "warning"}, [2]string{"warning", "warning"}},
		{"writeOnly", property(`{$ref: "REF/Id", writeOnly: true}`), "properties.id.writeOnly", [2]string{"warning", "error"}, [2]string{"warning", "error"}},
		{"writeOnly of a required property", `{required: [id], properties: {id: {$ref: "REF/Id", writeOnly: true}}}`, "properties.id.writeOnly", [2]string{"warning", "error"}, [2]string{"warning", "error"}},
		{"a limit", property(`{$ref: "REF/Id", maxLength: 3}`), "properties.id.maxLength", [2]string{"error", "warning"}, [2]string{"warning", "error"}},
		{"a required entry", `{$ref: "REF/X", required: [id]}`, "required[id]", [2]string{"error", "info"}, [2]string{"info", "error"}},
		{"readOnly that the $ref says too", property(`{$ref: "REF/Read", readOnly: true}`), "properties.id.readOnly", [2]string{}, [2]string{}},
		{"writeOnly that the $ref says too", property(`{$ref: "REF/Write", writeOnly: true}`), "properties.id.writeOnly", [2]string{}, [2]string{}},
	} {
		for _, older := range []string{"2.0", "3.0.3"} {
			for _, newer := range []string{"3.1.0", "3.2.0"} {
				for _, pair := range []struct {
					from, to string
					want     [2]string
				}{{older, newer, tt.raised}, {newer, older, tt.lowered}} {
					graded := func(uses ...string) string {
						var found []string
						for _, change := range diffCaseSpecs(t, versionDoc(pair.from, tt.schema, more, uses...), versionDoc(pair.to, tt.schema, more, uses...)).Changes {
							if change.Path == schemasPath(pair.from)+"S."+tt.at {
								assert.Contains(t, change.Message, "; before OAS 3.1 what is written beside a $ref is ignored")
								found = append(found, change.Severity.String())
							}
							// A required entry is reported apart from the property only for another reason.
							if tt.at != "required[id]" {
								assert.NotContains(t, change.Path, ".required[", "%s, %s to %s", tt.name, pair.from, pair.to)
							}
						}
						return strings.Join(found, " ")
					}
					assert.Equal(t, pair.want[0], graded("sent"), "%s, %s to %s", tt.name, pair.from, pair.to)
					assert.Equal(t, pair.want[1], graded("received"), "%s, %s to %s in a response", tt.name, pair.from, pair.to)
					both := ""
					if pair.want[0] != "" {
						both = graver(severityNamed(t, pair.want[0]), severityNamed(t, pair.want[1])).String()
					}
					assert.Equal(t, both, graded("sent", "received"), "%s, %s to %s, used both ways", tt.name, pair.from, pair.to)
				}
			}
		}
		assert.Empty(t, schemaChanges(t, "2.0", "3.0.3", tt.schema, tt.schema, more, "sent", "received"), tt.name)
		assert.Empty(t, schemaChanges(t, "3.1.0", "3.2.0", tt.schema, tt.schema, more, "sent", "received"), tt.name)
	}

	// What says nothing of the values does nothing when it starts to apply, and nullable is no
	// keyword of the versions where it would.
	for _, schema := range []string{`{$ref: "REF/Id", description: d, title: t, deprecated: true, x-a: 1}`, `{$ref: "REF/Id", nullable: true, maxLength: 3, title: t, description: d, deprecated: true, x-a: 1}`} {
		for _, pair := range [][2]string{{"3.0.3", "3.1.0"}, {"3.1.0", "3.0.3"}} {
			for _, change := range schemaChanges(t, pair[0], pair[1], property(schema), property(schema), more, "sent", "received") {
				assert.Contains(t, change, "S.properties.id.maxLength")
			}
		}
	}

	// A $ref that is not followed takes the same beside it.
	const unfollowed = `{$ref: "other.yaml#/Id", readOnly: true, required: [id]}`
	assert.ElementsMatch(t, []string{"error modified S.properties.id.readOnly", "error added S.properties.id.required[id]"},
		schemaChanges(t, "3.0.3", "3.1.0", property(unfollowed), property(unfollowed), "", "sent"))

	// What only a $ref loses while the version changes was ignored before, and what replaces a
	// $ref is compared with what that names alone.
	assert.Empty(t, schemaChanges(t, "3.0.3", "3.1.0", property(`{$ref: "REF/Id", readOnly: true}`), property(`{$ref: "REF/Id"}`), more, "sent", "received"))
	assert.ElementsMatch(t, []string{"error removed S.properties.id.$ref", "error modified S.properties.id.writeOnly"},
		schemaChanges(t, "3.0.3", "3.1.0", `{required: [id], properties: {id: {$ref: "REF/Id", writeOnly: true}}}`, `{required: [id], properties: {id: {type: string, writeOnly: true}}}`, more, "received"))
}

// A keyword beside a $ref that what the $ref names asks as well holds at every version, so
// changing the version alone changes nothing by it.
func TestDiffKeywordRepeatedBesideRefByVersion(t *testing.T) {
	property := func(schema string) string { return `{properties: {a: ` + schema + `}}` }
	pairs := [][2]string{{"2.0", "3.1.0"}, {"3.0.3", "3.1.0"}, {"3.0.3", "3.2.0"}, {"3.1.0", "3.0.3"}, {"3.2.0", "2.0"}}
	for keyword, other := range map[string]string{
		"type: object": "type: string", "format: date": "format: uuid", "enum: [a, b]": "enum: [a]", "pattern: ^a": "pattern: ^b",
		"multipleOf: 2": "multipleOf: 3", "maximum: 5": "maximum: 4", "minimum: 5": "minimum: 6", "maximum: 5, exclusiveMaximum: true": "maximum: 4",
		"minimum: 5, exclusiveMinimum: true": "minimum: 6", "maxLength: 5": "maxLength: 4", "minLength: 5": "minLength: 6", "maxItems: 5": "maxItems: 4",
		"minItems: 5": "minItems: 6", "uniqueItems: true": "minItems: 6", "maxProperties: 5": "maxProperties: 4", "minProperties: 5": "minProperties: 6",
		"required: [b, a]": "required: [c]",
	} {
		beside := property(`{$ref: "REF/V", ` + keyword + `, description: d}`)
		for _, pair := range pairs {
			for name, more := range map[string]string{
				"in the component":          "V: {" + keyword + "}",
				"through a further $ref":    "V: {$ref: \"REF/W\"}\nW: {" + keyword + "}",
				"in an entry of its allOf":  "V: {allOf: [{$ref: \"REF/W\"}, {}]}\nW: {allOf: [{" + keyword + "}, {$ref: \"REF/V\"}]}",
				"beside a further entry":    "V: {allOf: [{" + keyword + "}]}",
				"beside a further property": "V: {" + keyword + ", properties: {z: {}}}",
				"in each entry of an anyOf": "V: {anyOf: [{$ref: \"REF/W\"}, {" + keyword + "}]}\nW: {allOf: [{" + keyword + "}]}",
				"in each entry of a oneOf":  "V: {oneOf: [{" + keyword + "}, {anyOf: [{" + keyword + "}, {" + keyword + "}]}]}",
			} {
				if pair[0] == "2.0" || pair[1] == "2.0" {
					if strings.Contains(more, "anyOf") {
						continue // OAS 2.0 has neither anyOf nor oneOf
					}
				}
				assert.Empty(t, schemaChanges(t, pair[0], pair[1], beside, beside, more, "sent", "received"), "%s %s, %v", keyword, name, pair)
			}
			for _, more := range []string{"V: {" + other + "}", "V: {}", "V: {anyOf: [{" + keyword + "}, {}]}", "V: {oneOf: [{}, {" + keyword + "}]}", "V: {anyOf: [{$ref: \"REF/V\"}, {" + keyword + "}]}"} {
				changes := schemaChanges(t, pair[0], pair[1], beside, beside, more, "sent", "received")
				require.NotEmpty(t, changes, "%s, %s, %v", keyword, more, pair)
				for _, change := range changes {
					assert.True(t, strings.HasPrefix(change, "error "), "%s, %s, %v: %s", keyword, more, pair, change)
				}
			}
		}
	}

	// A nullable type accepts what the same type beside the $ref refuses.
	assert.Equal(t, []string{"error modified S.properties.a.type"},
		schemaChanges(t, "3.0.3", "3.1.0", property(`{$ref: "REF/V", type: string}`), property(`{$ref: "REF/V", type: string}`), "V: {type: string, nullable: true}", "sent"),
		"a null is accepted before and refused then")
	assert.Equal(t, []string{"error modified S.properties.a.type"},
		schemaChanges(t, "2.0", "3.1.0", property(`{$ref: "REF/V", type: string}`), property(`{$ref: "REF/V", type: string}`), "V: {type: string, x-nullable: true}", "sent"))
	// OAS 2.0 has neither anyOf nor oneOf, so what their entries ask there is not repeated.
	object := property(`{$ref: "REF/V", type: object}`)
	for _, entries := range []string{"anyOf", "oneOf"} {
		older := versionDoc("2.0", object, "V: {"+entries+": [{type: object, maxProperties: 3}, {type: object}]}", "sent", "received")
		newer := versionDoc("3.1.0", object, "V: {}", "sent", "received")
		assert.Contains(t, gradedSummaries(diffCaseSpecs(t, older, newer)), "error modified "+schemasPath("2.0")+"S.properties.a.type", entries)
		assert.Contains(t, gradedSummaries(diffCaseSpecs(t, newer, older)), "error modified "+schemasPath("3.1.0")+"S.properties.a.type", entries)
	}
	// What stands beside a further $ref is ignored there too.
	assert.ElementsMatch(t, []string{"error modified S.properties.a.type", "error modified V.type"},
		schemaChanges(t, "3.0.3", "3.1.0", property(`{$ref: "REF/V", type: string}`), property(`{$ref: "REF/V", type: string}`), "V: {$ref: \"REF/W\", type: string}\nW: {}", "sent"))

	// One keyword that is repeated does not hide another that is not, nor one name another.
	some := property(`{$ref: "REF/V", type: object, maxProperties: 3, required: [b, c]}`)
	assert.ElementsMatch(t, []string{"error added S.properties.a.maxProperties", "error added S.properties.a.required[c]"},
		schemaChanges(t, "3.0.3", "3.1.0", some, some, "V: {type: object, required: [b]}", "sent"))
	// What the property says of itself elsewhere counts for an entry that is repeated.
	secret := property(`{$ref: "REF/V", maxProperties: 3, required: [b]}`)
	assert.Equal(t, []string{"warning added S.properties.a.maxProperties"},
		schemaChanges(t, "3.0.3", "3.1.0", secret, secret, "V: {required: [b], properties: {b: {type: string, writeOnly: true}}}", "received"))

	// A bound is the same one where its exclusive keyword is, in the spelling of each version.
	for _, bound := range []string{"maximum", "minimum"} {
		exclusive := "exclusive" + strings.ToUpper(bound[:1]) + bound[1:]
		old := bound + ": 5, " + exclusive + ": true"
		assert.Equal(t, []string{"error added S.properties.a." + bound},
			schemaChanges(t, "3.0.3", "3.1.0", property(`{$ref: "REF/V", `+old+`}`), property(`{$ref: "REF/V", `+old+`}`), "V: {"+bound+": 5}", "sent"))
		older := versionDoc("3.0.3", property(`{$ref: "REF/V", maxLength: 3, `+old+`}`), "V: {"+old+"}", "sent", "received")
		newer := versionDoc("3.1.0", property(`{$ref: "REF/V", `+exclusive+`: 5, maxLength: 3}`), "V: {"+exclusive+": 5}", "sent", "received")
		for _, change := range slices.Concat(gradedSummaries(diffCaseSpecs(t, older, newer)), gradedSummaries(diffCaseSpecs(t, newer, older))) {
			assert.NotContains(t, change, bound)
		}
	}

	// A message says that a keyword was ignored only where one was.
	for _, beside := range []string{"", ", type: string"} {
		text := func(description string) string {
			return property(`{$ref: "REF/V", description: ` + description + beside + `}`)
		}
		var messages []string
		for _, change := range diffCaseSpecs(t, versionDoc("3.0.3", text("x"), "V: {type: string}", "sent"), versionDoc("3.1.0", text("y"), "V: {type: string}", "sent")).Changes {
			if strings.HasSuffix(change.Path, ".description") {
				messages = append(messages, change.Message)
			}
		}
		assert.Equal(t, []string{"schema description changed"}, messages, beside)
	}
}

// A keyword beside a $ref that repeats what the $ref names asks nothing of its own, so its
// being in one of the documents alone is no change. Beside one that both documents write, it is
// compared.
func TestDiffKeywordRepeatedBesideRefInOneDocument(t *testing.T) {
	property := func(schema string) string { return `{properties: {a: ` + schema + `}}` }
	const alone = `{$ref: "REF/V"}`
	for _, keyword := range []string{"type: object", "format: date", "enum: [a, b]", "pattern: ^a", "multipleOf: 2", "maximum: 5", "minimum: 5",
		"maximum: 5, exclusiveMaximum: true", "maxLength: 5", "minLength: 5", "maxItems: 5", "minItems: 5", "uniqueItems: true", "maxProperties: 5",
		"minProperties: 5", "required: [b, a]"} {
		beside := `{$ref: "REF/V", ` + keyword + `}`
		for _, older := range []string{"2.0", "3.0.3"} {
			for _, more := range []string{"V: {" + keyword + "}", "V: {allOf: [{" + keyword + "}]}"} {
				assert.Empty(t, schemaChanges(t, older, "3.1.0", property(beside), property(alone), more, "sent", "received"), "%s goes from %s", keyword, older)
				assert.Empty(t, schemaChanges(t, "3.1.0", older, property(alone), property(beside), more, "sent", "received"), "%s comes in %s", keyword, older)
				assert.Empty(t, schemaChanges(t, "3.1.0", older, property(beside), property(alone), more, "sent", "received"), "%s goes from 3.1.0 to %s", keyword, older)
				assert.Empty(t, schemaChanges(t, older, "3.1.0", property(alone), property(beside), more, "sent", "received"), "%s comes in 3.1.0 from %s", keyword, older)
			}
		}
	}

	// One that OAS 3.0 ignored is not compared with one that repeats what the $ref names, and
	// one that OAS 3.1 has alone is reported where it repeats nothing.
	for _, tt := range []struct{ other, repeated string }{{"maxLength: 3", "maxLength: 5"}, {"required: [b]", "required: [a]"}} {
		older, newer, more := property(`{$ref: "REF/V", `+tt.other+`}`), property(`{$ref: "REF/V", `+tt.repeated+`}`), "V: {"+tt.repeated+"}"
		assert.Empty(t, schemaChanges(t, "3.0.3", "3.1.0", older, newer, more, "sent", "received"), tt.repeated)
		assert.Empty(t, schemaChanges(t, "3.1.0", "3.0.3", newer, older, more, "sent", "received"), tt.repeated)
	}
	assert.Equal(t, []string{"error added S.properties.a.required[c]"},
		schemaChanges(t, "3.0.3", "3.1.0", property(alone), property(`{$ref: "REF/V", required: [a, c]}`), "V: {required: [a]}", "sent"))
	assert.Equal(t, []string{"error removed S.properties.a.maxLength"},
		schemaChanges(t, "3.1.0", "3.0.3", property(`{$ref: "REF/V", maxLength: 3, required: [a]}`), property(alone), "V: {required: [a], maxLength: 5}", "received"))

	// A readOnly that goes from beside a $ref to a readOnly schema leaves the property readOnly,
	// and lowering the version is reported for the property alone.
	const readOnly = `{$ref: "REF/V", readOnly: true}`
	for _, older := range []string{"2.0", "3.0.3"} {
		assert.Empty(t, schemaChanges(t, older, "3.1.0", property(readOnly), property(alone), "V: {readOnly: true}", "sent", "received"), older)
		assert.Equal(t, []string{"error modified S.properties.a"}, schemaChanges(t, "3.1.0", older, property(alone), property(readOnly), "V: {readOnly: true}", "sent", "received"), older)
	}

	// Neither the order of an enum nor a member written twice says anything.
	for _, repeated := range []string{"enum: [b, 1, a]", "enum: [a, b, 1, a]"} {
		for _, older := range []string{"2.0", "3.0.3"} {
			assert.Empty(t, schemaChanges(t, older, "3.1.0", property(alone), property(`{$ref: "REF/V", `+repeated+`}`), "V: {enum: [a, 1, b]}", "sent", "received"), repeated)
			assert.Empty(t, schemaChanges(t, "3.1.0", older, property(`{$ref: "REF/V", `+repeated+`}`), property(alone), "V: {enum: [a, 1, b]}", "sent", "received"), repeated)
		}
	}
	for _, other := range []string{"enum: [a, 1]", `enum: [a, "1", b]`} {
		assert.Contains(t, strings.Join(schemaChanges(t, "3.0.3", "3.1.0", property(alone), property(`{$ref: "REF/V", `+other+`}`), "V: {enum: [a, 1, b]}", "sent"), " "), "error added S.properties.a.enum", other)
	}

	// Where both write it with another value, or the other names, the difference is reported.
	assert.Equal(t, []string{"error modified S.properties.a.maxLength"},
		schemaChanges(t, "3.0.3", "3.1.0", property(`{$ref: "REF/V", maxLength: 3}`), property(`{$ref: "REF/V", maxLength: 2}`), "V: {maxLength: 3}", "sent"))
	assert.Equal(t, []string{"error added S.properties.a.required[c]"},
		schemaChanges(t, "3.0.3", "3.1.0", property(`{$ref: "REF/V", required: [a, b]}`), property(`{$ref: "REF/V", required: [b, c]}`), "V: {required: [a, b]}", "sent"))
}

// OAS 2.0 and 3.0 ignore a nullable beside a $ref and OAS 3.1 does not define the keyword, so
// one that goes or comes with the version changes no value. What else changes is reported.
func TestDiffNullableBesideRefByVersion(t *testing.T) {
	uses := [][]string{{"sent"}, {"received"}, {"sent", "received"}}
	for _, older := range []string{"2.0", "3.0.3"} {
		for _, newer := range []string{"3.1.0", "3.2.0"} {
			for _, use := range uses {
				for _, at := range []string{"%s", "{properties: {a: %s}}", "{type: array, items: %s}", "{additionalProperties: %s}", "{allOf: [%s]}"} {
					with, without := fmt.Sprintf(at, `{$ref: "REF/V", nullable: true}`), fmt.Sprintf(at, `{$ref: "REF/V"}`)
					assert.Empty(t, schemaChanges(t, older, newer, with, without, "V: {type: string}", use...), "%s dropped, %s to %s, %v", with, older, newer, use)
					assert.Empty(t, schemaChanges(t, newer, older, without, with, "V: {type: string}", use...), "%s added, %s to %s, %v", with, newer, older, use)
					assert.Empty(t, schemaChanges(t, older, newer, with, with, "V: {type: string}", use...), "%s kept, %s to %s, %v", with, older, newer, use)
					assert.Empty(t, schemaChanges(t, newer, older, with, with, "V: {type: string}", use...), "%s kept, %s to %s, %v", with, newer, older, use)
				}
				// Nor is it reported where the $ref is not followed.
				assert.Empty(t, schemaChanges(t, older, newer, `{properties: {a: {$ref: "other.yaml#/V", nullable: true}}}`, `{properties: {a: {$ref: "other.yaml#/V"}}}`, "", use...), "%s to %s, %v", older, newer, use)
			}
			with, without := `{properties: {a: {$ref: "REF/V", maxLength: 3, nullable: true}}}`, `{properties: {a: {$ref: "REF/V", maxLength: 3}}}`
			assert.Equal(t, []string{"error added S.properties.a.maxLength"}, schemaChanges(t, older, newer, with, without, "V: {type: string}", "sent"))
			assert.Equal(t, []string{"error removed S.properties.a.maxLength"}, schemaChanges(t, newer, older, without, with, "V: {type: string}", "received"))
		}
	}
	// A nullable of the named schema itself is not beside a $ref.
	const ref = `{properties: {a: {$ref: "REF/V"}}}`
	assert.Equal(t, []string{"error modified document.components.schemas.V.nullable"},
		gradedSummaries(diffCaseSpecs(t, versionDoc("3.0.3", ref, "V: {type: string, nullable: true}", "sent"), versionDoc("3.1.0", ref, "V: {type: string}", "sent"))))
}

// Only a change to a keyword that a $ref leaves out before OAS 3.1 is said to come from that.
// What the schema says by itself, and a writeOnly the $ref names too, is compared as written.
func TestDiffMessageOfChangesBesideRefByVersion(t *testing.T) {
	const more = "V: {type: string}\nW: {type: string, writeOnly: true}"
	for _, tt := range []struct{ old, new, keyword string }{
		{`{$ref: "REF/V", maxLength: 3, title: a, description: a, x-k: 1, deprecated: true}`, `{$ref: "REF/V", maxLength: 3, title: b, description: b, x-k: 2}`, "maxLength"},
		{`{$ref: "REF/V", maxLength: 3, x-k: 1}`, `{$ref: "REF/V", maxLength: 3, x-l: 1}`, "maxLength"},
		{`{$ref: "REF/V", maxLength: 3}`, `{$ref: "other.yaml#/V", maxLength: 3}`, "maxLength"},
		{`{$ref: "REF/V", maxLength: 3}`, `{$ref: "REF/V", maxLength: 3, nullable: true}`, "maxLength"},
		{`{$ref: "REF/V", required: [a], title: a}`, `{$ref: "REF/V", required: [a], title: b}`, "required[a]"},
		{`{$ref: "REF/W", maxLength: 3, writeOnly: true}`, `{$ref: "REF/W", maxLength: 3}`, "maxLength"},
		{`{$ref: "REF/V", maxLength: 3}`, `{$ref: "REF/V", maxLength: 3, readOnly: true}`, "maxLength"},
		{`{$ref: "REF/V", title: a, readOnly: true}`, `{$ref: "REF/V", title: b, readOnly: true}`, "readOnly"},
		{`{$ref: "REF/V", title: a, writeOnly: true}`, `{$ref: "REF/V", title: b, writeOnly: true}`, "writeOnly"},
	} {
		older, newer := versionDoc("3.0.3", tt.old, more, "sent", "received"), versionDoc("3.1.0", tt.new, more, "sent", "received")
		for _, pair := range [][2]string{{older, newer}, {newer, older}} {
			var said []string
			others := 0
			for _, change := range diffCaseSpecs(t, pair[0], pair[1]).Changes {
				if strings.Contains(change.Message, "before OAS 3.1") {
					said = append(said, change.Path)
				} else {
					others++
				}
			}
			assert.Equal(t, []string{"document.components.schemas.S." + tt.keyword}, said, tt.old)
			assert.NotZero(t, others, tt.old)
		}
	}
}

// A $ref with a keyword beside it is not compared with a schema written in place, whether or
// not the keyword repeats what the $ref names.
func TestDiffKeywordRepeatedBesideRefAgainstASchemaInPlace(t *testing.T) {
	assert.Equal(t, []string{"error added S.properties.p.$ref"}, schemaChanges(t, "3.0.3", "3.1.0",
		`{properties: {p: {type: string}}}`, `{properties: {p: {$ref: "REF/T", maxLength: 3}}}`, "T: {type: string, maxLength: 3}", "received"))
}

// A schema that is compared with two others is read for each: what it repeats beside its
// $ref stays only where the other writes it.
func TestRefAloneForEachOther(t *testing.T) {
	doc := newRefDoc(parseCase(t, versionDoc("3.0.3", `{$ref: "REF/V", maxLength: 3}`, "V: {maxLength: 3}", "sent")))
	schema, limit := doc.schemas["S"], 5
	assert.Same(t, schema, doc.refAlone(schema, &parser.Schema{MaxLength: &limit}))
	assert.Nil(t, doc.refAlone(schema, &parser.Schema{}).MaxLength)
	assert.Same(t, doc.refAlone(schema, schema), schema)
}

// What a $ref names is read once for all the schemas with a keyword beside a $ref to it, and
// once for each keyword and value, however many of them lead to it.
func TestDiffKeywordRepeatedBesideRefCostGrowsWithTheDocument(t *testing.T) {
	each := func(count int, line func(i int) string) []string {
		lines := make([]string, count)
		for i := range lines {
			lines[i] = line(i)
		}
		return lines
	}
	for name, shape := range map[string]func(count int) (schema, more string){
		"one component with many entries": func(count int) (string, string) {
			return `{properties: {` + strings.Join(each(count, func(i int) string { return fmt.Sprintf(`p%d: {$ref: "REF/V", maxLength: 3}`, i) }), ", ") + `}}`,
				`V: {allOf: [` + strings.Join(each(count, func(int) string { return "{type: string}" }), ", ") + `]}`
		},
		"a value of its own in each": func(count int) (string, string) {
			return `{properties: {` + strings.Join(each(count, func(i int) string { return fmt.Sprintf(`p%d: {$ref: "REF/V", maxLength: %d}`, i, i+1) }), ", ") + `}}`,
				`V: {allOf: [` + strings.Join(each(count, func(i int) string { return fmt.Sprintf("{maxLength: %d}", i+1) }), ", ") + `]}`
		},
		"alternatives with a value of their own": func(count int) (string, string) {
			return `{properties: {` + strings.Join(each(count, func(i int) string { return fmt.Sprintf(`p%d: {$ref: "REF/V", maxLength: %d}`, i, i+1) }), ", ") + `}}`,
				`V: {anyOf: [` + strings.Join(each(count, func(i int) string { return fmt.Sprintf("{maxLength: %d}", i+1) }), ", ") + `]}`
		},
		"a chain with each step named": func(count int) (string, string) {
			return `{properties: {` + strings.Join(each(count, func(i int) string { return fmt.Sprintf(`p%d: {$ref: "REF/C%d", maxLength: 3}`, i, i) }), ", ") + `}}`,
				strings.Join(append(each(count, func(i int) string { return fmt.Sprintf(`C%d: {allOf: [{$ref: "REF/C%d"}]}`, i, i+1) }), fmt.Sprintf("C%d: {maxLength: 3}", count)), "\n")
		},
	} {
		cost := func(count int) float64 {
			schema, more := shape(count)
			doc := newRefDoc(parseCase(t, versionDoc("3.0.3", schema, more, "sent")))
			properties := doc.schemas["S"].Properties
			var before, after runtime.MemStats
			runtime.ReadMemStats(&before)
			for _, property := range properties {
				doc.refAlone(property, property)
			}
			runtime.ReadMemStats(&after)
			return float64(after.TotalAlloc - before.TotalAlloc)
		}
		assert.Less(t, cost(1600)/cost(400), 8.0, name)
	}
}

// The names of a required list are looked for together, so a long one does not have the schemas
// that a $ref leads to read once for each name.
func TestDiffRequiredRepeatedBesideRefCostOfEachName(t *testing.T) {
	const steps = 1000
	cost := func(names int) float64 {
		listed := make([]string, names)
		for i := range listed {
			listed[i] = fmt.Sprintf("n%d", i)
		}
		required := "required: [" + strings.Join(listed, ", ") + "]"
		var more strings.Builder
		for i := range steps {
			fmt.Fprintf(&more, "C%d: {allOf: [{$ref: \"REF/C%d\"}]}\n", i, i+1)
		}
		fmt.Fprintf(&more, "C%d: {%s}", steps, required)
		doc := newRefDoc(parseCase(t, versionDoc("3.0.3", `{$ref: "REF/C0", `+required+`}`, more.String(), "sent")))
		schema := doc.schemas["S"]
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		require.Same(t, schema, doc.refAlone(schema, schema))
		runtime.ReadMemStats(&after)
		return float64(after.TotalAlloc - before.TotalAlloc)
	}
	assert.Less(t, cost(64)/cost(1), 4.0)
}

// Each name of a required list beside a $ref is looked for in the list of the other schema
// without reading that list for each. Reading it allocates nothing, so what is compared is the
// time, with that of a step that grows with the names alone.
func TestDiffLongRequiredRepeatedBesideRefIsReadOnce(t *testing.T) {
	names := make([]string, 40_000)
	for i := range names {
		names[i] = fmt.Sprintf("n%05d", i)
	}
	const ref = "#/components/schemas/A"
	schema := &parser.Schema{Ref: ref, Required: names}
	other := &parser.Schema{Ref: ref, Required: slices.Clone(names)}
	doc := &refDoc{schemas: map[string]*parser.Schema{"A": {Required: names}}, schemaPrefix: "#/components/schemas/"}
	fastest := func(step func()) time.Duration {
		least := time.Duration(math.MaxInt64)
		for range 3 {
			start := time.Now()
			step()
			least = min(least, time.Since(start))
		}
		return least
	}
	took := fastest(func() {
		var repeated parser.Schema
		rest := doc.repeatRef(&repeated, schema, other, true)
		require.Empty(t, rest.Required)
		require.Len(t, repeated.Required, len(names))
	})
	lookup := fastest(func() {
		listed := make(map[string]bool)
		for _, name := range names {
			listed[name] = true
		}
		require.Len(t, listed, len(names))
	})
	t.Logf("%v, and %v to list the names in a map", took, lookup)
	assert.Less(t, took, 50*lookup)
}

// A repeated keyword is found through $refs and entries that lead back to each other,
// whichever schema is asked about first.
func TestAsksInGraphs(t *testing.T) {
	spelled, ok := equalutil.AppendJSONKey(nil, true)
	require.True(t, ok)
	random := rand.New(rand.NewPCG(3, 4))
	for range 300 {
		const count = 8
		schemas := make(map[string]*parser.Schema)
		nodes := make([]*parser.Schema, 0, count)
		for i := range count {
			node := &parser.Schema{UniqueItems: random.IntN(5) == 0}
			for _, name := range []string{"a", "b", "c"} {
				if random.IntN(3) == 0 {
					node.Required = append(node.Required, name)
				}
			}
			nodes = append(nodes, node)
			schemas[string(rune('A'+i))] = node
		}
		for _, node := range nodes {
			ref := func() string { return "#/components/schemas/" + string(rune('A'+random.IntN(count))) }
			switch random.IntN(5) {
			case 0:
				node.Ref = ref()
			case 2:
				node.AnyOf = []*parser.Schema{{Ref: ref()}, {Ref: ref(), UniqueItems: true}, {Required: []string{"a", "b"}, AllOf: []*parser.Schema{{Ref: ref()}}}}
			case 3:
				node.OneOf = []*parser.Schema{{UniqueItems: true}, {AnyOf: []*parser.Schema{{Ref: ref()}, {Ref: ref()}}}}
			case 1:
				node.AllOf = []*parser.Schema{{Ref: ref(), UniqueItems: true}, nil, {AllOf: []*parser.Schema{{Ref: ref()}}}}
			}
		}
		doc := &refDoc{schemas: schemas, schemaPrefix: "#/components/schemas/"}
		asks := map[asked]func(schema *parser.Schema) bool{
			{"uniqueItems", string(spelled)}: func(schema *parser.Schema) bool { return schema.UniqueItems },
		}
		for _, name := range []string{"a", "b", "c"} {
			asks[asked{"required", name}] = func(schema *parser.Schema) bool { return slices.Contains(schema.Required, name) }
		}
		order := random.Perm(count)
		for what, itself := range asks {
			// asking holds the components found to ask it so far, until no more are.
			asking := make(map[*parser.Schema]bool)
			var read func(schema *parser.Schema) bool
			read = func(schema *parser.Schema) bool {
				if schema == nil {
					return false
				}
				if schema.Ref != "" {
					target, _ := doc.schemaAt(schema.Ref)
					return asking[target]
				}
				every := func(entries []*parser.Schema) bool {
					return len(entries) > 0 && !slices.ContainsFunc(entries, func(entry *parser.Schema) bool { return !read(entry) })
				}
				return itself(schema) || slices.ContainsFunc(schema.AllOf, read) || every(schema.AnyOf) || every(schema.OneOf)
			}
			for range nodes {
				for _, node := range nodes {
					asking[node] = asking[node] || read(node)
				}
			}
			for _, i := range order {
				require.Equal(t, asking[nodes[i]], doc.asks(nodes[i], what))
			}
		}
	}
}

// The things asked are looked for in sets, and what is found of one says nothing of another.
func TestAsksEachOfManyNames(t *testing.T) {
	const count = 200
	ref := func(name string) *parser.Schema { return &parser.Schema{Ref: "#/components/schemas/" + name} }
	inBoth, inOne, all := &parser.Schema{}, &parser.Schema{}, &parser.Schema{}
	for i := range count {
		name := fmt.Sprint(i)
		all.Required = append(all.Required, name)
		if i%2 == 0 {
			inBoth.Required = append(inBoth.Required, name)
		}
		if i%3 == 0 {
			inOne.Required = append(inOne.Required, name)
		}
	}
	doc := &refDoc{schemaPrefix: "#/components/schemas/", schemas: map[string]*parser.Schema{
		"All": all, "Both": inBoth, "One": inOne,
		"Any":  {AnyOf: []*parser.Schema{ref("All"), ref("Both")}},
		"Loop": {AllOf: []*parser.Schema{ref("Any"), {AnyOf: []*parser.Schema{ref("Loop"), ref("One")}}}},
		"Top":  {OneOf: []*parser.Schema{ref("Loop"), {AllOf: []*parser.Schema{ref("Both"), ref("One")}}}},
	}}
	for i := range count {
		what := asked{"required", fmt.Sprint(i)}
		assert.Equal(t, i%2 == 0, doc.asks(doc.schemas["Any"], what), i)
		assert.Equal(t, i%2 == 0, doc.asks(doc.schemas["Loop"], what), i)
		assert.Equal(t, i%2 == 0, doc.asks(doc.schemas["Top"], what), i)
		assert.Equal(t, i%3 == 0, doc.asks(doc.schemas["One"], what), i)
	}
	assert.False(t, doc.asks(doc.schemas["Top"], asked{"required", "other"}))
}

// Beside a $ref that repeats a required entry, OAS 3.0 ignores the readOnly of the property
// and the entry holds for a request, as from OAS 3.1.
func TestDiffRepeatedRequiredBesideAnIgnoredReadOnly(t *testing.T) {
	const schema = `{properties: {a: {$ref: "REF/V", required: [b], properties: {b: {type: string, readOnly: true}}}}}`
	const more = `V: {type: object, required: [b], properties: {b: {type: string}}}`
	for _, older := range []string{"2.0", "3.0.3"} {
		assert.Equal(t, []string{"error added S.properties.a.properties.b"}, schemaChanges(t, older, "3.1.0", schema, schema, more, "sent"))
		assert.Equal(t, []string{"warning removed S.properties.a.properties.b"}, schemaChanges(t, "3.1.0", older, schema, schema, more, "sent"))
	}
}

// OAS 2.0 and 3.0 ignore a required entry beside a $ref, whatever becomes of the property in
// the schema that the $ref names. An entry of that schema is reported there.
func TestDiffIgnoredRequiredOfPropertyThatIsNotAnnotatedAnyMore(t *testing.T) {
	const annotated = `{$ref: "REF/B", required: [c], properties: {c: {type: string, %s: true}}}`
	older := []string{"2.0", "3.0.3"}
	for _, annotation := range []string{"readOnly", "writeOnly"} {
		property := fmt.Sprintf(`properties: {c: {type: string, %s: true}}`, annotation)
		for _, schema := range []string{fmt.Sprintf(annotated, annotation), `{$ref: "REF/B", required: [c]}`} {
			for _, needs := range []string{"", "required: [c], "} {
				for _, after := range []string{"", "properties: {c: {type: string}}"} {
					for _, from := range older {
						for _, to := range older {
							before, after := "B: {type: object, "+needs+property+"}", "B: {type: object, "+needs+after+"}"
							name := fmt.Sprintf("%s to %s, S: %s, %s to %s", from, to, schema, before, after)
							result := diffCaseSpecs(t, versionDoc(from, schema, before, "sent", "received"), versionDoc(to, schema, after, "sent", "received"))
							assert.NotEmpty(t, result.Changes, name)
							for _, change := range result.Changes {
								assert.NotContains(t, change.Path, "S.required[c]", name)
							}
						}
					}
				}
			}
		}
	}
}

// What other schemas say of a property counts for a required entry repeated beside a $ref
// though other keywords there are ignored.
func TestDiffRepeatedRequiredBesideAnIgnoredKeyword(t *testing.T) {
	const schema = `{properties: {a: {$ref: "REF/V", required: [b], maxProperties: 3}}}`
	changes := func(before, after string) []Change {
		return diffCaseSpecs(t, versionDoc("3.1.0", schema, before, "received"), versionDoc("3.0.3", schema, after, "received")).Changes
	}
	var messages []string
	for _, change := range changes(`V: {required: [b], properties: {b: {type: string, writeOnly: true}}}`, `V: {required: [b], properties: {b: {type: string, writeOnly: true, readOnly: true}}}`) {
		if strings.HasSuffix(change.Path, "S.properties.a.required[b]") {
			messages = append(messages, change.Message)
		}
	}
	require.Len(t, messages, 1)
	assert.Contains(t, messages[0], "the property is readOnly too")

	for _, change := range changes(`V: {required: [b], properties: {b: {type: string, readOnly: true}}}`,
		`V: {required: [b], properties: {b: {type: string, readOnly: true}}, allOf: [{$ref: "other.yaml#/X"}]}`) {
		assert.NotContains(t, change.Path, "S.properties.a.required[b]")
	}
}

// A required entry that repeats one of the schema a $ref names held for no response before where
// that schema calls the property writeOnly, so saying so beside the $ref takes nothing away.
func TestDiffWriteOnlyDefinedBesideRepeatedRequired(t *testing.T) {
	const newer = `{properties: {a: {$ref: "REF/V", required: [b], properties: {b: {type: string, writeOnly: true}}}}}`
	for _, older := range []string{"2.0", "3.0.3"} {
		for _, before := range []string{newer, `{properties: {a: {$ref: "REF/V", required: [b]}}}`} {
			for _, more := range []string{
				`V: {type: object, required: [b], properties: {b: {type: string, writeOnly: true}}}`,
				`V: {type: object, required: [b], allOf: [{properties: {b: {type: string, writeOnly: true}}}]}`,
			} {
				assert.Equal(t, []string{"info added S.properties.a.properties.b"},
					schemaChanges(t, older, "3.1.0", before, newer, more, "received"), "%s: %s, %s", older, before, more)
			}
			assert.Contains(t, schemaChanges(t, older, "3.1.0", before, newer, `V: {type: object, required: [b], properties: {b: {type: string}}}`, "received"),
				"error added S.properties.a.properties.b", "%s: %s", older, before)
		}
	}
}

// Whether a property is readOnly by a schema of another document is asked of the entry that the
// $ref names, and not of one beside the $ref that repeats it, where that schema defines the
// property.
func TestDiffRepeatedRequiredWhereAnotherDocumentMayAnnotate(t *testing.T) {
	const (
		schema = `{properties: {p: {$ref: "REF/V", required: [a]}}}`
		loose  = "\n" + `W: {type: object, properties: {a: {type: string, readOnly: true}}, allOf: [{$ref: "other.yaml#/X"}]}`
	)
	for _, older := range []string{"2.0", "3.0.3"} {
		for _, defines := range []string{
			`V: {type: object, required: [a], properties: {a: {type: string}}}`,
			`V: {type: object, allOf: [{required: [a], properties: {a: {type: string}}}]}`,
		} {
			assert.Empty(t, inSchemaS(schemaChanges(t, older, "3.1.0", schema, schema, defines+loose, "sent")), "%s: %s", older, defines)
			assert.Empty(t, inSchemaS(schemaChanges(t, "3.1.0", older, schema, schema, defines+loose, "sent")), "%s: %s", older, defines)
		}
		assert.Equal(t, []string{"error modified S.properties.p.required[a]"},
			inSchemaS(schemaChanges(t, older, "3.1.0", schema, schema, `V: {type: object, required: [a]}`+loose, "sent")), older)
	}
}

// Nor is it asked where another schema that the component applies to the same object defines the
// property. One of another entry of an anyOf is not applied with the entry, and what another
// component adds says nothing of the entry where that component is not used.
func TestDiffRequiredOfPropertyDefinedBesideWhereAnotherDocumentMayAnnotate(t *testing.T) {
	const more = `V: {type: object, properties: {id: {type: string}}}
Audit: {type: object, properties: {id: {type: string, readOnly: true}}, allOf: [{$ref: "other.yaml#/X"}]}`
	for _, tt := range []struct{ schema, more, at string }{
		{schema: `{allOf: [{$ref: "REF/V"}, {type: object, required: [id]}]}`},
		{schema: `{type: object, allOf: [{$ref: "REF/V"}], required: [id]}`},
		{schema: `{type: object, properties: {id: {type: string}}, allOf: [{required: [id]}]}`},
		{schema: `{properties: {p: {allOf: [{$ref: "REF/V"}, {required: [id]}]}}}`},
		{schema: `{anyOf: [{type: string}, {allOf: [{$ref: "REF/V"}, {required: [id]}]}]}`},
		{`{anyOf: [{$ref: "REF/V"}, {type: object, required: [id]}]}`, "", "anyOf[1].required[id]"},
		{`{type: object, required: [id], properties: {o: {$ref: "REF/V"}}}`, "", "required[id]"},
		{`{type: object, required: [id]}`, "\n" + `User: {allOf: [{$ref: "REF/S"}, {$ref: "REF/V"}]}`, "required[id]"},
	} {
		for _, older := range []string{"2.0", "3.0.3"} {
			if older == "2.0" && strings.Contains(tt.schema, "Of: [") && !strings.Contains(tt.schema, "allOf: [") {
				continue // OAS 2.0 has neither anyOf nor oneOf
			}
			var raised, lowered []string
			if tt.at != "" {
				raised, lowered = []string{"error modified S." + tt.at}, []string{"info modified S." + tt.at}
			}
			assert.ElementsMatch(t, raised, inSchemaS(schemaChanges(t, older, "3.1.0", tt.schema, tt.schema, more+tt.more, "sent")), "%s: %s", older, tt.schema)
			assert.ElementsMatch(t, lowered, inSchemaS(schemaChanges(t, "3.1.0", older, tt.schema, tt.schema, more+tt.more, "sent")), "%s: %s", older, tt.schema)
			assert.Empty(t, inSchemaS(schemaChanges(t, older, "3.1.0", tt.schema, tt.schema, more+tt.more, "received")), "%s: %s", older, tt.schema)
		}
	}
}

// inSchemaS returns the changes reported in the component S.
func inSchemaS(changes []string) []string {
	return slices.DeleteFunc(changes, func(change string) bool { return !strings.Contains(change, " S.") })
}

// An allOf entry beside a $ref is ignored in OAS 3.0, so a readOnly in it takes no required
// entry of what the $ref names out of effect.
func TestDiffRequiredBesideAnIgnoredEntry(t *testing.T) {
	const with, without = `{$ref: "REF/X", allOf: [{type: object, properties: {id: {readOnly: true}}}]}`, `{$ref: "REF/X"}`
	const more = `X: {type: object, required: [id], properties: {id: {type: string}}}`
	for _, change := range slices.Concat(schemaChanges(t, "3.0.3", "3.0.3", with, without, more, "sent"),
		schemaChanges(t, "3.0.3", "3.0.3", without, with, more, "sent"), schemaChanges(t, "3.0.3", "3.1.0", with, with, more, "sent")) {
		assert.NotContains(t, change, "X.required[id]")
	}
}

// A schema that a component writes beside its $ref to itself is read once.
func TestDiffKeywordsBesideRefInACycle(t *testing.T) {
	const node = `{type: object, properties: {next: {$ref: "REF/S", properties: {next: {$ref: "REF/S", maxProperties: 2}}}}}`
	assert.Equal(t, []string{"error added S.properties.next.properties.next"}, schemaChanges(t, "3.0.3", "3.1.0", node, node, "", "sent"))
}

// A schema for the properties or the elements that no name is given for can call them
// readOnly from OAS 3.1, and a request that held one can be refused for it then. OAS 2.0
// and 3.0 give readOnly a meaning in properties alone.
func TestDiffReadOnlyRuleAdded(t *testing.T) {
	const info, warning, breaks = "info", "warning", "error"
	for _, tt := range []struct {
		name, source, target, change string
		// sent and received are the grades from OAS 3.1, and older the one in a request before.
		sent, received, older string
	}{
		{"additionalProperties", `{type: object}`, `{type: object, additionalProperties: {readOnly: true}}`, "added .additionalProperties", breaks, info, info},
		{"additionalProperties for true", `{additionalProperties: true}`, `{additionalProperties: {readOnly: true}}`, "modified .additionalProperties", breaks, warning, warning},
		{"additionalProperties for false", `{additionalProperties: false}`, `{additionalProperties: {readOnly: true}}`, "modified .additionalProperties", warning, breaks, warning},
		{"unevaluatedProperties", `{type: object}`, `{type: object, unevaluatedProperties: {readOnly: true}}`, "added .unevaluatedProperties", breaks, info, ""},
		{"unevaluatedProperties for true", `{unevaluatedProperties: true}`, `{unevaluatedProperties: {readOnly: true}}`, "modified .unevaluatedProperties", breaks, warning, ""},
		{"items", `{type: array}`, `{type: array, items: {readOnly: true}}`, "added .items", breaks, warning, warning},
		{"items for true", `{items: true}`, `{items: {readOnly: true}}`, "modified .items", breaks, warning, ""},
		{"patternProperties", `{type: object}`, `{type: object, patternProperties: {"^b": {readOnly: true}}}`, "added .patternProperties.^b", breaks, warning, ""},
		{"patternProperties where such a name was refused", `{additionalProperties: false}`, `{additionalProperties: false, patternProperties: {"^b": {readOnly: true}}}`, "added .patternProperties.^b", warning, breaks, ""},
		{"prefixItems", `{type: array}`, `{type: array, prefixItems: [{readOnly: true}]}`, "added .prefixItems", breaks, info, ""},
		{"prefixItems beside items: true", `{items: true}`, `{items: true, prefixItems: [{readOnly: true}]}`, "added .prefixItems", breaks, info, ""},
		{"a prefixItems entry beside items: true", `{items: true, prefixItems: [{}]}`, `{items: true, prefixItems: [{}, {readOnly: true}]}`, "added .prefixItems[1]", breaks, info, ""},
		{"a prefixItems entry beside items: false", `{items: false, prefixItems: [{}]}`, `{items: false, prefixItems: [{}, {readOnly: true}]}`, "added .prefixItems[1]", info, breaks, ""},
	} {
		grade := func(version, use string) string {
			how, path, _ := strings.Cut(tt.change, " ")
			summaries := gradedSummaries(diffCaseSpecs(t, versionDoc(version, tt.source, "", use), versionDoc(version, tt.target, "", use)))
			require.Len(t, summaries, 1, tt.name)
			got, ok := strings.CutSuffix(summaries[0], " "+how+" "+schemasPath(version)+"S"+path)
			require.True(t, ok, summaries[0])
			return got
		}
		for _, version := range []string{"3.1.0", "3.2.0"} {
			assert.Equal(t, tt.sent, grade(version, "sent"), "%s at %s", tt.name, version)
			assert.Equal(t, tt.received, grade(version, "received"), "%s at %s in a response", tt.name, version)
		}
		if tt.older != "" {
			assert.Equal(t, tt.older, grade("3.0.3", "sent"), "%s at 3.0.3", tt.name)
		}
	}
}

// A server could refuse a value before that the source calls readOnly by the keyword which
// governed it, so one that the target calls readOnly by another keyword is graded as any
// other. That goes by the rule of OAS 3.1 in both documents: before it, readOnly has a
// meaning in properties alone.
func TestDiffReadOnlyThatTheSourceSaidByAnotherKeyword(t *testing.T) {
	const said, plain, both = `{type: string, readOnly: true}`, `{type: string}`, `, additionalProperties: {type: string, readOnly: true}}`
	const info, warning, breaks = "info", "warning", "error"
	for _, tt := range []struct {
		name, source, target, change string
		want                         string
	}{
		{"additionalProperties to a property", `{additionalProperties: ` + said + `}`, `{properties: {id: ` + said + `}` + both, "added .properties.id", info},
		{"a pattern to a property", `{patternProperties: {"^a": ` + said + `}}`, `{patternProperties: {"^a": ` + said + `}, properties: {ab: ` + said + `}}`, "added .properties.ab", info},
		{"one of two patterns to a property", `{patternProperties: {"^a": ` + said + `, "b$": ` + plain + `}}`, `{patternProperties: {"^a": ` + said + `, "b$": ` + plain + `}, properties: {ab: ` + said + `}}`, "added .properties.ab", info},
		{"additionalProperties to a property another pattern matches", `{patternProperties: {"^a": ` + plain + `}` + both, `{patternProperties: {"^a": ` + plain + `}, properties: {ab: ` + said + `}` + both, "added .properties.ab", breaks},
		{"additionalProperties to a property a pattern may match", `{patternProperties: {"^a.": ` + plain + `}` + both, `{patternProperties: {"^a.": ` + plain + `}, properties: {ab: ` + said + `}` + both, "added .properties.ab", breaks},
		{"a pattern that does not match to a property", `{patternProperties: {"^x": ` + said + `}, additionalProperties: ` + plain + `}`, `{patternProperties: {"^x": ` + said + `}, additionalProperties: ` + plain + `, properties: {id: ` + said + `}}`, "added .properties.id", breaks},
		{"unevaluatedProperties to a property", `{unevaluatedProperties: ` + said + `}`, `{unevaluatedProperties: ` + said + `, properties: {id: ` + said + `}}`, "added .properties.id", info},
		{"unevaluatedProperties that accept anything to a property", `{unevaluatedProperties: {readOnly: true}}`, `{unevaluatedProperties: {readOnly: true}, properties: {id: ` + `{readOnly: true}` + `}}`, "added .properties.id", info},
		{"unevaluatedProperties to a property an entry names", `{unevaluatedProperties: {readOnly: true}, allOf: [{properties: {id: {}}}]}`, `{unevaluatedProperties: {readOnly: true}, allOf: [{properties: {id: {}}}], properties: {id: {readOnly: true}}}`, "added .properties.id", breaks},
		{"items to prefixItems", `{items: ` + said + `}`, `{items: ` + said + `, prefixItems: [` + said + `]}`, "added .prefixItems", info},
		{"items to an entry of prefixItems", `{items: ` + said + `, prefixItems: [{}]}`, `{items: ` + said + `, prefixItems: [{}, ` + said + `]}`, "added .prefixItems[1]", info},
		{"unevaluatedItems to prefixItems", `{unevaluatedItems: {readOnly: true}}`, `{unevaluatedItems: {readOnly: true}, prefixItems: [{readOnly: true}]}`, "added .prefixItems", info},
		{"unevaluatedItems to the second of two entries, where an entry of allOf names the first", `{unevaluatedItems: {readOnly: true}, allOf: [{prefixItems: [{}]}]}`, `{unevaluatedItems: {readOnly: true}, allOf: [{prefixItems: [{}]}], prefixItems: [{}, {readOnly: true}]}`, "added .prefixItems", info},
		{"additionalProperties to a pattern", `{additionalProperties: ` + said + `}`, `{patternProperties: {"^a": ` + said + `}` + both, "added .patternProperties.^a", warning},
		{"a pattern beside a readOnly property", `{properties: {ab: ` + said + `, b: ` + plain + `}` + both, `{properties: {ab: ` + said + `, b: ` + plain + `}, patternProperties: {"^a": ` + said + `}` + both, "added .patternProperties.^a", warning},
		{"a pattern beside a property that is not", `{properties: {ab: ` + plain + `}` + both, `{properties: {ab: ` + plain + `}, patternProperties: {"^a": ` + said + `}` + both, "added .patternProperties.^a", breaks},
		{"a pattern that may match a property that is not", `{properties: {ab: ` + plain + `}` + both, `{properties: {ab: ` + plain + `}, patternProperties: {"^a.": ` + said + `}` + both, "added .patternProperties.^a.", breaks},
		{"a pattern beside another that is not", `{patternProperties: {"b$": ` + plain + `}` + both, `{patternProperties: {"b$": ` + plain + `, "^a": ` + said + `}` + both, "added .patternProperties.^a", breaks},
		{"unevaluatedProperties to additionalProperties", `{properties: {b: {}}, unevaluatedProperties: {readOnly: true}}`, `{properties: {b: {}}, unevaluatedProperties: {readOnly: true}, additionalProperties: {readOnly: true}}`, "added .additionalProperties", info},
		{"the same beside an entry that names a property", `{allOf: [{properties: {b: {}}}], unevaluatedProperties: {readOnly: true}}`, `{allOf: [{properties: {b: {}}}], unevaluatedProperties: {readOnly: true}, additionalProperties: {readOnly: true}}`, "added .additionalProperties", breaks},
		{"unevaluatedItems to items", `{prefixItems: [{}], unevaluatedItems: {readOnly: true}}`, `{prefixItems: [{}], unevaluatedItems: {readOnly: true}, items: {readOnly: true}}`, "added .items", warning},
		{"the same beside a contains, which names elements", `{contains: {type: string}, unevaluatedItems: {readOnly: true}}`, `{contains: {type: string}, unevaluatedItems: {readOnly: true}, items: {readOnly: true}}`, "added .items", breaks},
		{"additionalProperties that say nothing of it to a property", `{additionalProperties: ` + plain + `}`, `{additionalProperties: ` + plain + `, properties: {id: ` + said + `}}`, "added .properties.id", breaks},
	} {
		how, path, _ := strings.Cut(tt.change, " ")
		change := " " + how + " S" + path
		for _, version := range []string{"3.1.0", "3.2.0"} {
			assert.Equal(t, []string{tt.want + change}, schemaChanges(t, version, version, tt.source, tt.target, "", "sent"), "%s at %s", tt.name, version)
			assert.Equal(t, []string{tt.want + change}, schemaChanges(t, version, version, tt.source, tt.target, "", "sent", "received"), "%s at %s, used both ways", tt.name, version)
			assert.NotContains(t, schemaChanges(t, version, version, tt.source, tt.target, "", "received"), breaks+change, "%s at %s in a response", tt.name, version)
		}
	}
	const source, target = `{additionalProperties: ` + said + `}`, `{properties: {id: ` + said + `}` + both
	for _, pair := range [][2]string{{"2.0", "2.0"}, {"3.0.3", "3.0.3"}, {"2.0", "3.1.0"}, {"3.0.3", "3.2.0"}, {"3.1.0", "3.0.3"}, {"3.2.0", "2.0"}} {
		assert.Contains(t, schemaChanges(t, pair[0], pair[1], source, target, "", "sent"), "error added S.properties.id", "%s to %s", pair[0], pair[1])
		byEntry := func(schema string) string {
			return strings.ReplaceAll(schema, said, `{type: string, allOf: [{readOnly: true}]}`)
		}
		assert.Contains(t, schemaChanges(t, pair[0], pair[1], byEntry(source), byEntry(target), "", "sent"), "error added S.properties.id", "%s to %s, said by an entry", pair[0], pair[1])
	}

	// Whether any of several patterns matches the name does not depend on the order they are
	// read in.
	const patterns = `additionalProperties: ` + said + `, patternProperties: {"^a": ` + plain + `, "^x": ` + plain + `, "^y": ` + plain + `}`
	for range 50 {
		require.Equal(t, []string{"error added S.properties.ab"},
			schemaChanges(t, "3.1.0", "3.1.0", `{`+patterns+`}`, `{`+patterns+`, properties: {ab: `+said+`}}`, "", "sent"))
	}

	// Each document says it by its own schema of a name.
	const holder, defined = `{additionalProperties: {$ref: "REF/Id"}}`, `{additionalProperties: {$ref: "REF/Id"}, properties: {id: {$ref: "REF/Id"}}}`
	result := diffCaseSpecs(t, versionDoc("3.1.0", holder, "Id: "+plain, "sent"), versionDoc("3.1.0", defined, "Id: "+said, "sent"))
	assert.ElementsMatch(t, []string{"error added document.components.schemas.S.properties.id", "error modified document.components.schemas.Id.readOnly"}, gradedSummaries(result))
}

// A property is writeOnly by an entry of its own too, so one that goes from a schema that
// lets anything through is one a response can hold from then on.
func TestDiffRemovedPropertyThatIsWriteOnlyByAnEntry(t *testing.T) {
	const holder, defined = `{additionalProperties: {$ref: "REF/Id"}}`, `{additionalProperties: {$ref: "REF/Id"}, properties: {id: {$ref: "REF/Id"}}}`
	result := diffCaseSpecs(t, versionDoc("3.1.0", defined, `Id: {type: string, allOf: [{writeOnly: true}]}`, "received"), versionDoc("3.1.0", holder, `Id: {type: string}`, "received"))
	assert.Contains(t, gradedSummaries(result), "error removed document.components.schemas.S.properties.id")
}

// The schema of a whole body, parameter or header stands outside properties, where OAS 3.0
// gives readOnly no meaning and OAS 3.1 does. A component is reported where it is used so.
func TestDiffReadOnlyValueWhereTheVersionIsRaised(t *testing.T) {
	doc := func(version, schema string) string {
		return `
openapi: ` + version + `
info: {title: T, version: "1"}
paths:
  /a:
    post:
      parameters:
        - {name: q, in: query, schema: ` + schema + `}
        - {name: c, in: query, content: {application/json: {schema: ` + schema + `}}}
        - {name: Accept, in: header, schema: ` + schema + `}
      requestBody: {content: {application/json: {schema: ` + schema + `}}}
      responses: {"200": {description: ok, headers: {H: {schema: ` + schema + `}}, content: {application/json: {schema: ` + schema + `}}}}
      callbacks:
        done:
          "{$request.query.q}":
            post:
              responses: {"200": {$ref: "#/components/responses/Answer"}}
components:
  responses:
    Answer: {description: ok, headers: {H: {schema: ` + schema + `}}, content: {application/json: {schema: ` + schema + `}}}
  schemas:
    Id: {type: string, readOnly: true}
    Plain: {type: string}
    Holder: {type: object, properties: {id: {$ref: "#/components/schemas/Id"}}}
`
	}
	// The client sends the answer to a callback.
	const at, answer = " modified document.paths./a.post.", " modified document.components.responses.Answer."
	want := []string{"error" + at + "parameters[q:query].schema", "error" + at + "parameters[c:query].content.application/json.schema", "info" + at + "parameters[Accept:header].schema",
		"error" + at + "requestBody.content.application/json.schema", "error" + answer + "headers.H.schema", "error" + answer + "content.application/json.schema"}
	for _, schema := range []string{`{type: string, readOnly: true}`, `{$ref: "#/components/schemas/Id"}`, `{allOf: [{$ref: "#/components/schemas/Id"}]}`} {
		for _, newer := range []string{"3.1.0", "3.2.0"} {
			assert.ElementsMatch(t, want, gradedSummaries(diffCaseSpecs(t, doc("3.0.3", schema), doc(newer, schema))), "%s to %s", schema, newer)
			// In properties readOnly has a meaning before 3.1 too, so lowering the version is what changes that one.
			assert.Equal(t, []string{"error modified document.components.schemas.Holder.properties.id"}, gradedSummaries(diffCaseSpecs(t, doc(newer, schema), doc("3.0.3", schema))), "%s from %s", schema, newer)
		}
		assert.Empty(t, gradedSummaries(diffCaseSpecs(t, doc("3.1.0", schema), doc("3.2.0", schema))), schema)
	}
	assert.Empty(t, gradedSummaries(diffCaseSpecs(t, doc("3.0.3", `{type: string}`), doc("3.1.0", `{type: string}`))))
	const beside = `{$ref: "#/components/schemas/Plain", readOnly: true}`
	assert.ElementsMatch(t, []string{"error" + at + "parameters[q:query].schema.readOnly", "error" + at + "parameters[c:query].content.application/json.schema.readOnly", "warning" + at + "parameters[Accept:header].schema.readOnly",
		"error" + at + "requestBody.content.application/json.schema.readOnly", "error" + answer + "headers.H.schema.readOnly", "error" + answer + "content.application/json.schema.readOnly",
		"warning" + at + "responses[200].headers.H.schema.readOnly", "warning" + at + "responses[200].content.application/json.schema.readOnly"},
		gradedSummaries(diffCaseSpecs(t, doc("3.0.3", beside), doc("3.1.0", beside))))
}

// The value counts as readOnly in both documents only where that is known, and not where a $ref
// that is not followed may say so.
func TestDiffReadOnlyValueBesideUnfollowedRefWhereTheVersionIsRaised(t *testing.T) {
	doc := func(version, schema string) string {
		return `
openapi: ` + version + `
info: {title: T, version: "1"}
paths:
  /a:
    post:
      requestBody: {content: {application/json: {schema: ` + schema + `}}}
      responses: {"204": {description: ok}}
`
	}
	const unknown, known = `{allOf: [{$ref: "other.yaml#/X"}]}`, `{allOf: [{$ref: "other.yaml#/X"}], readOnly: true}`
	const at = " modified document.paths./a.post.requestBody.content.application/json.schema"
	assert.Equal(t, []string{"error" + at + ".readOnly"}, gradedSummaries(diffCaseSpecs(t, doc("3.0.3", unknown), doc("3.1.0", known))))
	assert.Equal(t, []string{"error" + at + ".readOnly"}, gradedSummaries(diffCaseSpecs(t, doc("3.0.3", known), doc("3.1.0", unknown))))
	assert.Equal(t, []string{"error" + at}, gradedSummaries(diffCaseSpecs(t, doc("3.0.3", known), doc("3.1.0", known))))
}

// A $ref that is not followed may name the component another one stands in, so an entry
// whose property is, or may be, readOnly there may hold for a request only from OAS 3.1.
func TestDiffRequiredNamedBesideAnUnfollowedRef(t *testing.T) {
	const more = `L: {properties: {id: {$ref: "other.yaml#/X"}}, allOf: [{$ref: "other.yaml#/Y"}]}`
	assert.Equal(t, []string{"error modified S.required[id]"}, schemaChanges(t, "3.0.3", "3.1.0", `{required: [id]}`, `{required: [id]}`, more, "sent"))
	assert.Empty(t, schemaChanges(t, "3.0.3", "3.1.0", `{required: [other]}`, `{required: [other]}`, more, "sent"))
}

// A value of a base can be any schema that extends it by a discriminator, also where the
// base is one of several entries of a component nothing uses.
func TestDiffRequiredBesideABaseInAnEntry(t *testing.T) {
	const more = `Pet: {discriminator: {propertyName: k}, properties: {k: {type: string}}}
Dog: {allOf: [{$ref: "REF/Pet"}], properties: {x: {type: string, readOnly: true}}}`
	for _, entry := range []string{`anyOf: [PET]`, `oneOf: [PET]`, `if: PET`, `if: {}, then: PET`, `if: {}, else: PET`, `dependentSchemas: {k: PET}`} {
		schema := `{required: [x], ` + strings.ReplaceAll(entry, "PET", `{$ref: "REF/Pet"}`) + `}`
		assert.Equal(t, []string{"error modified S.required[x]"}, schemaChanges(t, "3.0.3", "3.1.0", schema, schema, more), entry)
	}
}

// A readOnly that one of the two documents alone says is reported where it is written, and
// one property is reported once.
func TestDiffReadOnlyThatComesWhereTheVersionIsLowered(t *testing.T) {
	const plain, readOnly, both = `{properties: {id: {type: string}}}`, `{properties: {id: {type: string, readOnly: true}}}`, `{properties: {id: {type: string, readOnly: true, writeOnly: true}}}`
	graded := func(source, target string) []string {
		return gradedSummaries(diffCaseSpecs(t, versionDoc("3.1.0", source, "", "sent"), versionDoc("3.0.3", target, "", "sent")))
	}
	const id = " document.components.schemas.S.properties.id"
	assert.Equal(t, []string{"error modified" + id + ".readOnly"}, graded(plain, readOnly))
	assert.ElementsMatch(t, []string{"error modified" + id, "warning modified" + id + ".writeOnly"}, graded(both, readOnly))
	assert.ElementsMatch(t, []string{"error modified" + id, "info added document.components.schemas.S.properties.n"},
		graded(readOnly, `{properties: {id: {type: string, readOnly: true}, n: {type: string}}}`))
}

// The bound on the pairs of schemas read leaves it open which properties a reference that
// is not followed stands beside.
func TestBesideUnfollowedPastTheBound(t *testing.T) {
	doc := newRefDoc(parseCase(t, versionDoc("3.0.3", `{properties: {id: {type: string}}}`, `T: {allOf: [{$ref: "other.yaml#/X"}]}`)))
	unsent := doc.unsentRequired()
	assert.False(t, unsent.besideUnfollowed(doc.schemas["S"]))
	assert.True(t, unsent.besideUnfollowed(doc.schemas["T"]))
	doc.pairs = &appliedWalk{stopped: true}
	assert.True(t, unsent.besideUnfollowed(doc.schemas["S"]))
	unsent.unfollowed = false
	assert.False(t, unsent.besideUnfollowed(doc.schemas["S"]), "every reference is followed")
}

// A header OAS 3 says is ignored refuses no request, whatever its schema requires.
func TestDiffReadOnlyRequiredInBothInHeader(t *testing.T) {
	for name, want := range map[string]string{"Accept": "info", "X-Filter": "error"} {
		doc := func(version string) string {
			return `
openapi: ` + version + `
info: {title: T, version: "1"}
paths:
  /a:
    get:
      parameters: [{name: ` + name + `, in: header, schema: {type: object, required: [id], properties: {id: {type: string, readOnly: true}}}}]
      responses: {"204": {description: ok}}
`
		}
		var graded []string
		for _, change := range diffCaseSpecs(t, doc("3.0.3"), doc("3.1.0")).Changes {
			if strings.HasSuffix(change.Path, ".required[id]") {
				graded = append(graded, change.Severity.String())
			}
		}
		assert.Equal(t, []string{want}, graded, name)
		lowered := diffCaseSpecs(t, doc("3.1.0"), doc("3.0.3"))
		require.Len(t, lowered.Changes, 2, name)
		assert.Equal(t, "document.paths./a.get.parameters["+name+":header].schema.properties.id", lowered.Changes[0].Path)
		assert.Equal(t, want, lowered.Changes[0].Severity.String(), name)
	}
}

// A required entry whose property one document defines and the other does not is graded
// with that property, once.
func TestDiffReadOnlyRequiredInBothOfOneSidedProperty(t *testing.T) {
	const with, without = `{type: object, required: [id], properties: {id: {type: string, readOnly: true}}}`, `{type: object, required: [id]}`
	assert.Equal(t, []string{"error removed document.components.schemas.S.properties.id"},
		gradedSummaries(diffCaseSpecs(t, versionDoc("3.0.3", with, "", "sent"), versionDoc("3.1.0", without, "", "sent"))))
}

// An entry both documents have is graded where it stands whatever other entries come or
// go, and one that goes is reported once.
func TestDiffReadOnlyRequiredInBothBesideOneSidedEntry(t *testing.T) {
	const properties = `properties: {id: {type: string, readOnly: true}, x: {type: string, readOnly: true}}}`
	doc := func(version, required string) string {
		return versionDoc(version, `{type: object, required: [`+required+`], `+properties, "", "sent")
	}
	for range 50 {
		assert.ElementsMatch(t, []string{"error modified document.components.schemas.S.required[id]", "info removed document.components.schemas.S.required[x]"},
			gradedSummaries(diffCaseSpecs(t, doc("3.0.3", "id, x"), doc("3.1.0", "id"))))
		assert.ElementsMatch(t, []string{"error modified document.components.schemas.S.required[id]", "error added document.components.schemas.S.required[x]"},
			gradedSummaries(diffCaseSpecs(t, doc("3.0.3", "id"), doc("3.1.0", "id, x"))))
	}
	assert.Equal(t, []string{"info removed document.components.schemas.S.required[id]"},
		gradedSummaries(diffCaseSpecs(t, doc("3.0.3", "id"), doc("3.1.0", ""))))
}

// The simple mode reports what is written differently, and an entry both documents have
// is not.
func TestDiffReadOnlyRequiredInBothIsNotReportedInSimpleMode(t *testing.T) {
	const schema = `{type: object, required: [id], properties: {id: {type: string, readOnly: true}}}`
	d := New()
	require.Equal(t, ModeSimple, d.Mode)
	result, err := d.DiffParsed(parseCase(t, versionDoc("3.0.3", schema, "", "sent")), parseCase(t, versionDoc("3.1.0", schema, "", "sent")))
	require.NoError(t, err)
	for _, change := range result.Changes {
		assert.NotContains(t, change.Path, ".required[")
	}
}

// A reference that is not followed may say that a property is readOnly. An entry for one
// is an error where the version is raised, and the message says that it is not known.
func TestDiffReadOnlyRequiredInBothBesideUnfollowedRef(t *testing.T) {
	const holds, mayHold = "holds for a request now: before OAS 3.1 that of a readOnly property does not", "may hold for a request only now: before OAS 3.1 that of a readOnly property does not, and whether this one was readOnly is not worked out"
	const notHold = "no longer holds for a request: before OAS 3.1 a readOnly property is not sent"
	const mayNotHold = "may no longer hold for a request: before OAS 3.1 a readOnly property is not sent, and whether this one is readOnly is not worked out"
	for _, tt := range []struct {
		name, schema, more string
		raised             string
	}{
		{"of another document", `{type: object, required: [id], allOf: [{$ref: "other.yaml#/X"}]}`, "", mayHold},
		{"to a component there is not", `{type: object, required: [id], allOf: [{$ref: "REF/Missing"}]}`, "", mayHold},
		{"beside a definition that does not say so", `{allOf: [{$ref: "other.yaml#/X"}, {$ref: "REF/B"}, {type: object, required: [id]}]}`, `B: {properties: {id: {type: string}}}`, mayHold},
		{"beside the definition in the schema", `{allOf: [{$ref: "REF/B"}, {type: object, required: [id], properties: {id: {type: string}}}]}`, `B: {$ref: "other.yaml#/X"}`, mayHold},
		{"in the property", `{type: object, required: [id], properties: {id: {$ref: "other.yaml#/Id"}}}`, "", mayHold},
		{"in an entry of the property", `{type: object, required: [id], properties: {id: {allOf: [{$ref: "other.yaml#/Id"}]}}}`, "", mayHold},
		{"beside a definition that says so", `{type: object, required: [id], properties: {id: {readOnly: true}}, allOf: [{$ref: "other.yaml#/X"}]}`, "", holds},
		{"in the definition beside one that says so", `{required: [id], properties: {id: {readOnly: true}}, allOf: [{properties: {id: {$ref: "other.yaml#/X"}}}]}`, "", holds},
		{"in another entry of a oneOf", `{oneOf: [{$ref: "other.yaml#/X"}, {type: object, required: [id], properties: {id: {type: string}}}]}`, "", ""},
		{"in another property", `{type: object, required: [id], properties: {id: {type: string}, o: {$ref: "other.yaml#/X"}}}`, "", ""},
		// The reference may lead to R.
		{"beside a definition of another schema that says so", `{properties: {r: {$ref: "REF/R"}}}`, `R: {type: object, required: [id]}
H: {allOf: [{$ref: "other.yaml#/X"}, {properties: {id: {readOnly: true}}}]}`, mayHold},
		{"beside a definition of another schema than the one that defines the property", `{properties: {r: {$ref: "REF/R"}}}`, `R: {type: object, required: [id], properties: {id: {type: string}}}
H: {allOf: [{$ref: "other.yaml#/X"}, {properties: {id: {readOnly: true}}}]}`, ""},
		{"beside a definition of another schema that does not say so", `{properties: {r: {$ref: "REF/R"}}}`, `R: {type: object, required: [id]}
H: {allOf: [{$ref: "other.yaml#/X"}, {properties: {id: {type: string}}}]}
I: {properties: {id: {readOnly: false}}}`, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			// The property is graded apart from the entry.
			reported := func(from, to string) (severities, messages []string) {
				for _, change := range diffCaseSpecs(t, versionDoc(from, tt.schema, tt.more, "sent"), versionDoc(to, tt.schema, tt.more, "sent")).Changes {
					if !strings.Contains(change.Path, ".required[") {
						continue
					}
					severities, messages = append(severities, change.Severity.String()), append(messages, change.Message)
				}
				return severities, messages
			}
			severities, messages := reported("3.0.3", "3.1.0")
			if tt.raised == "" {
				assert.Empty(t, messages)
				return
			}
			assert.Equal(t, []string{"error"}, severities)
			assert.Equal(t, []string{`required field "id" ` + tt.raised}, messages)
			severities, messages = reported("3.1.0", "3.0.3")
			assert.Equal(t, []string{"info"}, severities)
			lowered := notHold
			if tt.raised == mayHold {
				lowered = mayNotHold
			}
			assert.Equal(t, []string{`required field "id" ` + lowered}, messages)
			_, messages = reported("3.0.3", "3.0.3")
			assert.Empty(t, messages)
		})
	}
}

// In one version an entry comes into effect for a request where the readOnly beside it
// goes, and out of effect where one comes.
func TestDiffReadOnlyRequiredInBothAtOneVersion(t *testing.T) {
	const entry = `{type: object, required: [id], properties: {id: {type: string}}, allOf: [{$ref: "REF/B"}]}`
	const wrapped = `{type: object, required: [id], properties: {id: {allOf: [{$ref: "REF/Id"}]}}}`
	const wrappedTwice, blank = `{type: object, required: [id], properties: {id: {allOf: [{allOf: [{$ref: "REF/Id"}]}]}}}`, `{type: object, required: [id], properties: {id: {}}}`
	const id = `Id: {type: string, readOnly: true}`
	for _, tt := range []struct {
		name                          string
		with, moreWith, without, more string
		// change is where what comes or goes is reported.
		change string
	}{
		{"the property beside it", entry, `B: {properties: {id: {readOnly: true}}}`, entry, `B: {properties: {a: {}}}`, "B.properties.id"},
		{"the property itself", wrapped, id, `{type: object, required: [id]}`, id, "S.properties.id"},
		{"an entry of an entry of the property", wrappedTwice, id, blank, id, "S.properties.id.allOf[0]"},
		{"every entry of an anyOf of the property", `{type: object, required: [id], properties: {id: {anyOf: [{type: integer, readOnly: true}, {type: string, readOnly: true}]}}}`, "", blank, "",
			"S.properties.id.anyOf[1]"},
		{"one entry of an anyOf of the property", `{type: object, required: [id], properties: {id: {anyOf: [{type: integer}, {type: string, readOnly: true}]}}}`, "", `{type: object, required: [id], properties: {id: {anyOf: [{type: integer}]}}}`, "",
			"S.properties.id.anyOf[1]"},
		{"the oneOf of the property", `{type: object, required: [id], properties: {id: {oneOf: [{$ref: "REF/Id"}]}}}`, id, blank, id, "S.properties.id.oneOf[0]"},
	} {
		for _, version := range []string{"2.0", "3.0.3"} {
			if version == "2.0" && (strings.Contains(tt.with, "anyOf:") || strings.Contains(tt.with, "oneOf:")) {
				continue // OAS 2.0 has neither
			}
			t.Run(tt.name+" at "+version, func(t *testing.T) {
				at := schemasPath(version)
				with, without := versionDoc(version, tt.with, tt.moreWith, "sent"), versionDoc(version, tt.without, tt.more, "sent")
				messages := func(result *DiffResult) []string {
					var found []string
					for _, change := range result.Changes {
						if strings.HasSuffix(change.Path, ".required[id]") {
							found = append(found, change.Message)
						}
					}
					return found
				}
				removed, added := diffCaseSpecs(t, with, without), diffCaseSpecs(t, without, with)
				for _, result := range []*DiffResult{removed, added} {
					assert.True(t, slices.ContainsFunc(result.Changes, func(change Change) bool { return change.Path == at+tt.change }), tt.change)
				}
				assert.Contains(t, gradedSummaries(removed), "error modified "+at+"S.required[id]")
				assert.Equal(t, []string{`required field "id" holds for a request now: the property is no longer readOnly`}, messages(removed))
				assert.Contains(t, gradedSummaries(added), "info modified "+at+"S.required[id]")
				assert.Equal(t, []string{`required field "id" no longer holds for a request: the property is readOnly now`}, messages(added))
			})
		}
		// From OAS 3.1 the entry holds for a request whatever is readOnly.
		for _, summary := range gradedSummaries(diffCaseSpecs(t, versionDoc("3.1.0", tt.with, tt.moreWith, "sent"), versionDoc("3.1.0", tt.without, tt.more, "sent"))) {
			assert.NotContains(t, summary, ".required[")
		}
	}

	// A readOnly that changes in the property is reported there alone.
	const readOnly, plain = `{type: object, required: [id], properties: {id: {type: string, readOnly: true}}}`, `{type: object, required: [id], properties: {id: {type: string}}}`
	assert.Equal(t, []string{"error modified document.components.schemas.S.properties.id.readOnly"},
		gradedSummaries(diffCaseSpecs(t, versionDoc("3.0.3", readOnly, "", "sent"), versionDoc("3.0.3", plain, "", "sent"))))
	assert.Equal(t, []string{"error removed document.components.schemas.S.properties.id"},
		gradedSummaries(diffCaseSpecs(t, versionDoc("3.0.3", readOnly, "", "sent"), versionDoc("3.0.3", `{type: object, required: [id], properties: {id: }}`, "", "sent"))))
	// One that is writeOnly too is sent.
	both := diffCaseSpecs(t, versionDoc("3.0.3", readOnly, "", "sent"), versionDoc("3.0.3", `{type: object, required: [id], properties: {id: {type: string, readOnly: true, writeOnly: true}}}`, "", "sent"))
	assert.ElementsMatch(t, []string{"error modified document.components.schemas.S.required[id]", "warning modified document.components.schemas.S.properties.id.writeOnly"}, gradedSummaries(both))
	assert.True(t, slices.ContainsFunc(both.Changes, func(change Change) bool {
		return change.Message == `required field "id" holds for a request now: the property is writeOnly too`
	}))
}

// The schema of a property can lead back to itself.
func TestDiffReadOnlyRequiredInBothOfRecursiveProperty(t *testing.T) {
	if !alone(t) {
		return
	}
	const schema, loop = `{type: object, required: [id], properties: {id: {$ref: "REF/L"}}}`, `L: {allOf: [{$ref: "REF/L"}`
	graded := func(more string) []string {
		return gradedSummaries(diffCaseSpecs(t, versionDoc("3.0.3", schema, more, "sent"), versionDoc("3.1.0", schema, more, "sent")))
	}
	assert.Empty(t, graded(loop+`]}`))
	assert.Equal(t, []string{"error modified document.components.schemas.S.required[id]"}, graded(loop+`, {readOnly: true}]}`))
}

// What a schema that comes or goes says of who sends the value is read in the document
// that holds it, where the component its $ref names can say another thing.
func TestDiffReadOnlyOfOneSidedSchemaBehindRef(t *testing.T) {
	const ref, plain = `{$ref: "REF/Id"}`, `Id: {type: string}`
	for _, tt := range []struct{ name, with, without, path string }{
		{"a blank property", `{properties: {a: ` + ref + `}}`, `{properties: {a: }}`, ".properties.a"},
		{"allOf", `{title: t, allOf: [` + ref + `]}`, `{title: t}`, ".allOf[0]"},
		{"anyOf", `{title: t, anyOf: [` + ref + `]}`, `{title: t}`, ".anyOf[0]"},
		{"oneOf", `{title: t, oneOf: [` + ref + `]}`, `{title: t}`, ".oneOf[0]"},
		{"dependentSchemas", `{title: t, dependentSchemas: {a: ` + ref + `}}`, `{title: t}`, ".dependentSchemas.a"},
		{"then", `{if: {type: string}, then: ` + ref + `}`, `{if: {type: string}}`, ".then"},
		{"else", `{if: {type: string}, else: ` + ref + `}`, `{if: {type: string}}`, ".else"},
		{"the if of a then", `{if: {type: string}, then: ` + ref + `}`, `{then: ` + ref + `}`, ".if"},
		{"the if of an else", `{if: {type: string}, else: ` + ref + `}`, `{else: ` + ref + `}`, ".if"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			added := diffCaseSpecs(t, versionDoc("3.1.0", tt.without, plain, "received"), versionDoc("3.1.0", tt.with, `Id: {type: string, writeOnly: true}`, "received"))
			assert.Contains(t, gradedSummaries(added), "error added document.components.schemas.S"+tt.path)
			// Before OAS 3.1 one that goes puts a required entry into effect for a request.
			for version, want := range map[string]string{"3.0.3": "error", "3.1.0": "warning"} {
				if version == "3.0.3" && (tt.name == "dependentSchemas" || strings.Contains(tt.with, "if:")) {
					continue // OAS 3.0 has neither
				}
				removed := diffCaseSpecs(t, versionDoc(version, tt.with, `Id: {type: string, readOnly: true}`, "sent"), versionDoc(version, tt.without, plain, "sent"))
				assert.Contains(t, gradedSummaries(removed), want+" removed document.components.schemas.S"+tt.path, version)
			}
		})
	}
}

// Past the bound on the pairs of schemas read, a property whose name is readOnly
// anywhere may be readOnly everywhere, and no other is.
func TestUnsentEntriesPastTheBound(t *testing.T) {
	source := parseCase(t, versionDoc("3.0.3", `{allOf: [{required: [id, a]}, {properties: {id: {readOnly: true}, a: {}}}]}`, `T: {required: [id, a]}
U: {required: [id], properties: {id: {readOnly: true}}}`))
	of := func(schema func(doc *refDoc) *parser.Schema, name string, maxPairs int) unsentness {
		doc := newRefDoc(source)
		return doc.unsentRequired().of(schema(&doc), name, maxPairs)
	}
	entry := func(doc *refDoc) *parser.Schema { return doc.schemas["S"].AllOf[0] }
	other := func(doc *refDoc) *parser.Schema { return doc.schemas["T"] }
	for _, tt := range []struct {
		maxPairs           int
		id, a, idElsewhere unsentness
	}{{maxAppliedPairs, isUnsent, isSent, isSent}, {2, mayBeUnsent, isSent, mayBeUnsent}} {
		assert.Equal(t, tt.id, of(entry, "id", tt.maxPairs))
		assert.Equal(t, tt.a, of(entry, "a", tt.maxPairs))
		assert.Equal(t, tt.idElsewhere, of(other, "id", tt.maxPairs))
		assert.Equal(t, isUnsent, of(func(doc *refDoc) *parser.Schema { return doc.schemas["U"] }, "id", tt.maxPairs), "the schema says so itself")
	}
}

// Whether a document has more pairs than the bound does not depend on the order they are
// read in, and past it nothing that was found is kept, since that does.
func TestAppliedPairsBoundIsDeterministic(t *testing.T) {
	doc := newRefDoc(parseCase(t, versionDoc("3.0.3", `{allOf: [{$ref: "REF/A"}, {$ref: "REF/B"}, {required: [id], properties: {o: {required: [id]}}}]}`,
		`A: {allOf: [{$ref: "REF/C"}, {properties: {o: {$ref: "REF/B"}}}]}
B: {anyOf: [{$ref: "REF/C"}, {properties: {id: {readOnly: true}}}]}
C: {properties: {id: {readOnly: true}, o: {$ref: "REF/A"}}}`)))
	uses := doc.unsentRequired().uses
	most := 0
	for maxPairs, stopped := 1, true; stopped; maxPairs++ {
		require.Less(t, maxPairs, 1000)
		stopped = readApplied(uses, maxPairs).stopped
		for range 50 {
			walk := readApplied(uses, maxPairs)
			require.Equal(t, stopped, walk.stopped, "with at most %d pairs", maxPairs)
			if stopped {
				require.Empty(t, walk.found)
				require.Empty(t, walk.beside)
			}
		}
		most = maxPairs
	}
	assert.Greater(t, most, 100, "too few pairs to tell orders apart")
}

// The tuple form of items is OAS 2.0's, and each position is held to what the other
// schema asks there.
func TestUnsentEntriesOfTuplePositions(t *testing.T) {
	const entry, readOnly = `{required: [id]}`, `{properties: {id: {readOnly: true}}}`
	for _, tt := range []struct {
		name, one, other string
		want             unsentness
	}{
		{"one position", `{items: [{}, ` + entry + `]}`, `{items: [{}, ` + readOnly + `]}`, isUnsent},
		{"another position", `{items: [{}, ` + entry + `]}`, `{items: [` + readOnly + `, {}]}`, isSent},
		{"every element", `{items: [{}, ` + entry + `]}`, `{items: ` + readOnly + `}`, isUnsent},
		{"past the tuple", `{items: [{}, ` + entry + `]}`, `{items: [{}], additionalItems: ` + readOnly + `}`, isUnsent},
		{"past a longer tuple", `{items: [{}, ` + entry + `]}`, `{items: [{}, {}], additionalItems: ` + readOnly + `}`, isSent},
	} {
		doc := newRefDoc(parseCase(t, versionDoc("2.0", `{allOf: [`+tt.one+`, `+tt.other+`]}`, "")))
		at := doc.schemas["S"].AllOf[0].Items.([]*parser.Schema)[1]
		assert.Equal(t, tt.want, doc.unsentRequired().of(at, "id", maxAppliedPairs), tt.name)
		// Neither schema comes first.
		doc = newRefDoc(parseCase(t, versionDoc("2.0", `{allOf: [`+tt.other+`, `+tt.one+`]}`, "")))
		at = doc.schemas["S"].AllOf[1].Items.([]*parser.Schema)[1]
		assert.Equal(t, tt.want, doc.unsentRequired().of(at, "id", maxAppliedPairs), "%s, the other way round", tt.name)
	}
}

// Every place that can hold a schema is read for the entries a readOnly property takes
// out of effect, whether an operation uses it or not.
func TestDiffReadOnlyRequiredInBothOfUnusedComponents(t *testing.T) {
	const schema = `{type: object, required: [id], properties: {id: {type: string}}, allOf: [{properties: {id: {readOnly: true}}}]}`
	doc := func(version string) string {
		return `
openapi: ` + version + `
info: {title: T, version: "1"}
paths:
  /a/{p}:
    parameters: [{name: p, in: path, required: true, schema: ` + schema + `}]
    get: {responses: {"204": {description: ok}}}
components:
  parameters:
    P: {name: p, in: query, schema: ` + schema + `}
  requestBodies:
    B: {content: {application/json: {schema: ` + schema + `}}}
  headers:
    H: {schema: ` + schema + `}
  responses:
    R: {description: ok, content: {application/json: {schema: ` + schema + `}}}
  schemas:
    S: ` + schema + `
`
	}
	want := []string{"error modified document.components.headers.H.schema.required[id]", "error modified document.components.parameters.P.schema.required[id]",
		"error modified document.components.requestBodies.B.content.application/json.schema.required[id]", "error modified document.components.schemas.S.required[id]",
		"error modified document.paths./a/{p}.get.parameters[p:path].schema.required[id]"}
	assert.ElementsMatch(t, want, gradedSummaries(diffCaseSpecs(t, doc("3.0.3"), doc("3.1.0"))))
}

// A component that only a readOnly property holds is received wherever its holder is
// sent and received in OAS 3.0, and sent too from 3.1.
func TestDiffReadOnlyComponentByVersion(t *testing.T) {
	for version, want := range map[string]direction{"2.0": received, "3.0.3": received, "3.1.0": eitherWay, "3.2.0": eitherWay} {
		assertDirection(t, want, func(schema string) string {
			return versionDoc(version, `{type: object, properties: {id: {$ref: "REF/Id"}}}`, `Id: {readOnly: true, allOf: [{$ref: "REF/Kind"}]}
Kind: `+schema, "sent", "received")
		})
	}
}

// The values of a property are graded the same way where a $ref leads to them, with
// readOnly on the schema the $ref names or beside the $ref, which OAS 2.0 and 3.0
// ignore there.
func TestDiffReadOnlyValuesBehindRef(t *testing.T) {
	for _, tt := range []struct {
		name, holder, id string
		// unsent reports that OAS 2.0 and 3.0 read the property as readOnly.
		unsent bool
	}{
		{"on the schema it names", `{type: object, properties: {id: {$ref: "REF/Id"}}}`, `{type: string, readOnly: true, `, true},
		{"beside it", `{type: object, properties: {id: {$ref: "REF/Id", readOnly: true}}}`, `{type: string, `, false},
	} {
		for _, version := range []string{"2.0", "3.0.3", "3.1.0", "3.2.0"} {
			t.Run(tt.name+" at "+version, func(t *testing.T) {
				used := func(uses ...string) func(string) string {
					return func(enum string) string {
						return versionDoc(version, tt.holder, "Id: "+tt.id+strings.TrimPrefix(enum, "{"), uses...)
					}
				}
				assertDirection(t, received, used("received"))
				if tt.unsent && (version == "2.0" || version == "3.0.3") {
					// A request alone does not hold the property, so Id counts as used by
					// nothing there.
					assertDirection(t, eitherWay, used("sent"))
					assertDirection(t, received, used("sent", "received"))
					return
				}
				assertDirection(t, sent, used("sent"))
				assertDirection(t, eitherWay, used("sent", "received"))
			})
		}
	}
}

// A document built in Go may name no version, and is read as OAS 3.1 or later.
func TestDiffReadOnlyOfUnknownVersion(t *testing.T) {
	doc := func(use string, required []string, enum ...any) parser.ParseResult {
		content := map[string]*parser.MediaType{"application/json": {Schema: &parser.Schema{Type: "object", Required: required,
			Properties: map[string]*parser.Schema{"id": {Type: "string", ReadOnly: true, Enum: enum}}}}}
		response := &parser.Response{Description: "ok"}
		operation := &parser.Operation{Responses: &parser.Responses{Codes: map[string]*parser.Response{"200": response}}}
		if use == "sent" {
			operation.RequestBody = &parser.RequestBody{Content: content}
		} else {
			response.Content = content
		}
		return parser.ParseResult{Document: &parser.OAS3Document{Paths: parser.Paths{"/s": {Post: operation}}}}
	}
	for use, want := range map[string]Severity{"sent": SeverityError, "received": SeverityInfo} {
		source := doc(use, nil, "a", "b")
		require.Equal(t, parser.Unknown, source.OASVersion)
		for change, target := range map[string]parser.ParseResult{
			"required added": doc(use, []string{"id"}, "a", "b"), "enum value removed": doc(use, nil, "a"),
		} {
			d := New()
			d.Mode = ModeBreaking
			result, err := d.DiffParsed(source, target)
			require.NoError(t, err)
			require.Len(t, result.Changes, 1, "%s, %s", use, change)
			assert.Equal(t, want, result.Changes[0].Severity, "%s, %s", use, change)
		}
	}
}

// schemaChanges returns the graded summaries of the changes under the schemas of a pair
// of documents of the given versions, whatever else the versions change.
func schemaChanges(t *testing.T, from, to, source, target, more string, uses ...string) []string {
	t.Helper()
	return schemaChangesOf(t, schemasPath(from), versionDoc(from, source, more, uses...), versionDoc(to, target, more, uses...))
}

// schemaChangesOf returns the graded changes below the path that holds the schemas.
func schemaChangesOf(t *testing.T, under, source, target string) []string {
	t.Helper()
	var found []string
	for _, summary := range gradedSummaries(diffCaseSpecs(t, source, target)) {
		severity, rest, _ := strings.Cut(summary, " ")
		how, path, _ := strings.Cut(rest, " ")
		if path, ok := strings.CutPrefix(path, under); ok {
			found = append(found, severity+" "+how+" "+path)
		}
	}
	return found
}

// A schema that is written under another keyword while the version changes is not the
// same rule there: a required readOnly property in it holds for a request from OAS 3.1
// alone, and one that is only readOnly should not be sent before.
func TestDiffReadOnlyUnderAnotherKeywordAcrossVersions(t *testing.T) {
	const q = `{type: object, required: [b], properties: {b: {type: integer, readOnly: true}}}`
	const o = `{type: object, properties: {b: {type: integer, readOnly: true}}}`
	old, newer := []string{"3.0.3"}, []string{"3.1.0", "3.2.0"}
	for _, tt := range []struct {
		name, source, target string
		from, to             []string
		change               string
		// within is the grade in a request where the version stays the target's.
		within string
	}{
		{"items to prefixItems", `{type: array, items: ` + q + `}`, `{type: array, prefixItems: [` + q + `]}`, old, newer, "added S.prefixItems", "info"},
		{"a tuple to prefixItems", `{type: array, items: [` + q + `]}`, `{type: array, prefixItems: [` + q + `]}`, []string{"2.0"}, newer, "added S.prefixItems", ""},
		{"additionalProperties to patternProperties", `{type: object, additionalProperties: ` + q + `}`, `{type: object, patternProperties: {"": ` + q + `}}`, old, newer, "added S.patternProperties.", "warning"},
		{"a property to additionalProperties", `{type: object, properties: {p: ` + q + `}}`, `{type: object, additionalProperties: ` + q + `}`, []string{"2.0", "3.0.3"}, newer, "removed S.properties.p", "warning"},
		{"a property to patternProperties", `{type: object, properties: {p: ` + q + `}}`, `{type: object, patternProperties: {"^p$": ` + q + `}}`, old, newer, "removed S.properties.p", "warning"},
		{"additionalProperties to a property", `{type: object, additionalProperties: ` + q + `}`, `{type: object, additionalProperties: ` + q + `, properties: {p: ` + q + `}}`, old, newer, "added S.properties.p", "info"},
		{"a property of an allOf entry to the schema", `{allOf: [{properties: {p: ` + q + `}}]}`, `{properties: {p: ` + q + `}}`, []string{"2.0", "3.0.3"}, newer, "added S.properties.p", "info"},
		{"a pattern to a property, lowered", `{type: object, patternProperties: {"^p$": ` + o + `}}`, `{type: object, properties: {p: ` + o + `}}`, newer, []string{"2.0", "3.0.3"}, "added S.properties.p", "info"},
		{"a pattern of an allOf entry to a property, lowered", `{allOf: [{patternProperties: {"^p$": ` + o + `}}]}`, `{properties: {p: ` + o + `}}`, newer, []string{"2.0", "3.0.3"}, "added S.properties.p", "info"},
		{"a property to additionalProperties, lowered", `{type: object, properties: {p: ` + o + `}}`, `{type: object, additionalProperties: ` + o + `}`, newer, []string{"2.0", "3.0.3"}, "removed S.properties.p", "warning"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			for _, from := range tt.from {
				for _, to := range tt.to {
					for _, uses := range [][]string{{"sent"}, {"sent", "received"}} {
						assert.Contains(t, schemaChanges(t, from, to, tt.source, tt.target, "", uses...), "error "+tt.change, "%s to %s, used %v", from, to, uses)
					}
					// Nothing it asks of a response changes with the version.
					assert.NotContains(t, schemaChanges(t, from, to, tt.source, tt.target, "", "received"), "error "+tt.change, "%s to %s in a response", from, to)
				}
			}
			if tt.within != "" {
				assert.Contains(t, schemaChanges(t, tt.to[0], tt.to[0], tt.source, tt.target, "", "sent"), tt.within+" "+tt.change)
			}
		})
	}

	// The other annotations of the two schemas are no part of what they ask.
	assert.Contains(t, schemaChanges(t, "3.0.3", "3.1.0", `{additionalProperties: {type: string, writeOnly: true}}`,
		`{additionalProperties: {type: string, writeOnly: true}, properties: {p: {type: string}}}`, "", "received"), "info added S.properties.p")
	assert.Contains(t, schemaChanges(t, "3.0.3", "3.1.0", `{additionalProperties: {type: string, readOnly: true}}`,
		`{additionalProperties: {type: string, readOnly: true}, properties: {p: {type: string}}}`, "", "sent"), "info added S.properties.p")

	// A false schema accepts nothing in any version.
	const closed, open = `{additionalProperties: false}`, `{additionalProperties: false, properties: {b: {type: string}}}`
	assert.Equal(t, []string{"info added S.properties.b"}, schemaChanges(t, "3.0.3", "3.1.0", closed, open, "", "sent"))
	assert.Equal(t, []string{"error removed S.properties.b"}, schemaChanges(t, "3.0.3", "3.1.0", open, closed, "", "sent"))

	// What a schema is called is no part of what it asks either.
	assert.Contains(t, schemaChanges(t, "3.0.3", "3.1.0", `{additionalProperties: {type: string, description: a}}`,
		`{additionalProperties: {type: string, description: a}, properties: {p: {type: string, description: b}}}`, "", "sent"), "info added S.properties.p")

	// Under a not, what the older version asks less of is what the schema refuses less of,
	// whichever document says it.
	const w, more = `{required: [id], allOf: [{$ref: "REF/K"}]}`, `K: {properties: {id: {type: string, readOnly: true}}}`
	const plain, named = `{not: {additionalProperties: ` + w + `}}`, `{not: {additionalProperties: ` + w + `, properties: {p: ` + w + `}}}`
	assert.Contains(t, schemaChanges(t, "3.1.0", "3.0.3", plain, named, more, "sent"), "error added S.not.properties.p")
	assert.Contains(t, schemaChanges(t, "3.1.0", "3.0.3", named, plain, more, "sent"), "error removed S.not.properties.p")
}

// A media type a request body starts to list was covered by a range before, whose schema
// asked less in OAS 3.0.
func TestDiffReadOnlyOfCoveredMediaTypeAcrossVersions(t *testing.T) {
	doc := func(version, content string) string {
		const body = `{schema: {type: object, required: [b], properties: {b: {readOnly: true}}}}`
		return `
openapi: ` + version + `
info: {title: T, version: "1"}
paths:
  /a:
    post:
      requestBody: {content: {` + strings.ReplaceAll(content, "BODY", body) + `}}
      responses: {"204": {description: ok}}
`
	}
	const change = " added document.paths./a.post.requestBody.content.application/json"
	for from, want := range map[string]string{"3.0.3": "error", "3.1.0": "info"} {
		assert.Contains(t, gradedSummaries(diffCaseSpecs(t, doc(from, `"application/*": BODY`), doc("3.1.0", `"application/*": BODY, application/json: BODY`))), want+change, from)
	}
}

// OAS 2.0 and 3.0 give readOnly a meaning in properties alone, and from OAS 3.1 it
// applies wherever it stands. So raising the version makes the other properties or the
// elements of a schema readOnly, as adding the keyword to them does.
func TestDiffReadOnlyRuleWhereTheVersionIsRaised(t *testing.T) {
	const all = "2.0 3.0.3"
	for _, tt := range []struct {
		name, schema, more, versions string
		// at is where it is reported, and nothing where it is not.
		at string
	}{
		{"additionalProperties", `{additionalProperties: {readOnly: true}}`, "", all, "S.additionalProperties"},
		{"items", `{type: array, items: {type: string, readOnly: true}}`, "", all, "S.items"},
		{"items by a $ref", `{type: array, items: {$ref: "REF/Id"}}`, `Id: {type: string, readOnly: true}`, all, "S.items"},
		{"items by an entry", `{type: array, items: {allOf: [{type: string}, {readOnly: true}]}}`, "", all, "S.items"},
		{"a tuple position", `{type: array, items: [{type: string}, {readOnly: true}]}`, "", "2.0", "S.items[1]"},
		{"additionalItems", `{type: array, items: [{type: string}], additionalItems: {readOnly: true}}`, "", "2.0", "S.additionalItems"},
		{"in a property", `{properties: {p: {type: array, items: {readOnly: true}}}}`, "", all, "S.properties.p.items"},
		{"items without it", `{type: array, items: {type: string}}`, "", all, ""},
		{"writeOnly items", `{type: array, items: {writeOnly: true}}`, "", all, ""},
		{"a property", `{properties: {id: {type: string, readOnly: true}}}`, "", all, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			for older := range strings.FieldsSeq(tt.versions) {
				for _, newer := range []string{"3.1.0", "3.2.0"} {
					var want []string
					if tt.at != "" {
						want = []string{"error modified " + tt.at}
					}
					assert.ElementsMatch(t, want, schemaChanges(t, older, newer, tt.schema, tt.schema, tt.more, "sent"), "%s to %s", older, newer)
					assert.ElementsMatch(t, want, schemaChanges(t, older, newer, tt.schema, tt.schema, tt.more, "sent", "received"), "%s to %s, used both ways", older, newer)
					assert.Empty(t, schemaChanges(t, older, newer, tt.schema, tt.schema, tt.more, "received"), "%s to %s in a response", older, newer)
					if tt.at != "" && tt.at != "S.properties.p.items" {
						assert.Empty(t, schemaChanges(t, newer, older, tt.schema, tt.schema, tt.more, "sent"), "%s to %s", newer, older)
					}
				}
				assert.Empty(t, schemaChanges(t, older, older, tt.schema, tt.schema, tt.more, "sent"))
			}
			assert.Empty(t, schemaChanges(t, "3.1.0", "3.2.0", tt.schema, tt.schema, tt.more, "sent"))
		})
	}

	// One document alone says it: that is reported at the keyword.
	assert.Equal(t, []string{"error modified S.items.readOnly"}, schemaChanges(t, "3.0.3", "3.1.0", `{items: {type: string}}`, `{items: {type: string, readOnly: true}}`, "", "sent"))
	assert.Equal(t, []string{"error modified S.items.readOnly"}, schemaChanges(t, "3.0.3", "3.1.0", `{items: {type: string, readOnly: true}}`, `{items: {type: string}}`, "", "sent"))

	header := func(version, name string) string {
		return `
openapi: ` + version + `
info: {title: T, version: "1"}
paths:
  /a:
    get:
      parameters: [{name: ` + name + `, in: header, schema: {type: array, items: {type: string, readOnly: true}}}]
      responses: {"204": {description: ok}}
`
	}
	for name, want := range map[string]string{"Accept": "info", "X-Filter": "error"} {
		assert.Equal(t, []string{want + " modified document.paths./a.get.parameters[" + name + ":header].schema.items"},
			gradedSummaries(diffCaseSpecs(t, header("3.0.3", name), header("3.1.0", name))))
	}
}

// The simple mode reports what is written differently, and a version that changes what
// readOnly means writes nothing differently in a schema.
func TestDiffReadOnlyByVersionIsNotReportedInSimpleMode(t *testing.T) {
	for _, tt := range []struct{ from, to, schema, more string }{
		{"3.1.0", "3.0.3", `{properties: {id: {type: string, readOnly: true}}}`, ""},
		{"3.0.3", "3.1.0", `{properties: {id: {$ref: "REF/Id", readOnly: true}}}`, "Id: {type: string}"},
		{"3.0.3", "3.1.0", `{type: array, items: {readOnly: true}}`, ""},
	} {
		result, err := New().DiffParsed(parseCase(t, versionDoc(tt.from, tt.schema, tt.more, "sent")), parseCase(t, versionDoc(tt.to, tt.schema, tt.more, "sent")))
		require.NoError(t, err)
		for _, change := range result.Changes {
			assert.NotContains(t, change.Path, "components", tt.schema)
		}
	}
}

// What one property is not used for says nothing of the next one compared, whichever
// that is.
func TestDiffReadOnlyBesideRemovedReadOnlyWhereTheVersionIsRaised(t *testing.T) {
	const p = `P: {type: string}`
	for range 50 {
		assert.ElementsMatch(t, []string{"error modified S.properties.id.readOnly", "warning removed S.properties.r"},
			schemaChanges(t, "3.0.3", "3.1.0", `{properties: {r: {type: string, readOnly: true}, id: {$ref: "REF/P", readOnly: true}}}`,
				`{properties: {id: {$ref: "REF/P", readOnly: true}}}`, p, "sent"))
	}
}

// OAS 2.0 defines the positions of an array in items, and OAS 3.1 in prefixItems, so what
// one asks of a position is compared with what the other does, wherever the array stands.
func TestDiffTupleRewrittenAsPrefixItems(t *testing.T) {
	const str, integer = `{type: string}`, `{type: integer}`
	const required = `{type: object, required: [id], properties: {id: {type: string, readOnly: true}}}`
	const enumAB, enumA = `{type: string, enum: [a, b]}`, `{type: string, enum: [a]}`
	const named, inside = `{$ref: "REF/P"}`, `{$ref: "REF/O/properties/s"}`
	const components = "P: {type: string}\nQ: {type: string}\nO: {type: object, properties: {s: {type: string}, i: {type: integer}}}"
	// after marks a last entry that items holds, for the elements after the positions.
	const after = "#after"
	harmless, narrower, wider := [2]string{"warning", "warning"}, [2]string{"error", "warning"}, [2]string{"warning", "error"}
	for _, place := range []struct{ schema, path string }{
		{`%s`, ""},
		{`{properties: {w: %s}}`, ".properties.w"},
		{`{additionalProperties: %s}`, ".additionalProperties"},
		{`{items: %s}`, ".items"},
		{`{allOf: [%s]}`, ".allOf[0]"},
	} {
		tuple := func(more string, positions ...string) string {
			return fmt.Sprintf(place.schema, `{type: array, items: [`+strings.Join(positions, ", ")+`]`+more+`}`)
		}
		prefix := func(positions ...string) string {
			more, last := "", len(positions)-1
			if rest, isAfter := strings.CutSuffix(positions[last], after); isAfter || rest == "false" {
				more, positions = ", items: "+rest, positions[:last]
			}
			return fmt.Sprintf(place.schema, `{type: array, prefixItems: [`+strings.Join(positions, ", ")+`]`+more+`}`)
		}
		for _, tt := range []struct {
			name, older, newer string
			// The grades of prefixItems where the version is raised in a request and in a
			// response, and where it is lowered in a response.
			raised, received, lowered string
			// The grades of items where the version is raised and where it is lowered, each in a
			// request and in a response.
			raisedItems, loweredItems [2]string
		}{
			{"alike", tuple("", str), prefix(str), "info", "info", "warning", harmless, harmless},
			{"another type", tuple("", str), prefix(integer), "error", "error", "error", harmless, harmless},
			{"fewer values", tuple("", enumAB), prefix(enumA), "error", "error", "error", harmless, harmless},
			{"a required readOnly property", tuple("", required), prefix(required), "error", "info", "warning", harmless, harmless},
			{"readOnly", tuple("", `{type: string, readOnly: true}`), prefix(`{type: string, readOnly: true}`), "error", "info", "warning", harmless, harmless},
			{"another type in the second position", tuple("", str, str), prefix(str, integer), "error", "error", "error", harmless, harmless},
			{"another type, which additionalItems takes", tuple(`, additionalItems: `+integer, str), prefix(integer), "error", "error", "error", wider, narrower},
			{"one position fewer", tuple("", str, integer), prefix(str), "info", "info", "warning", harmless, harmless},
			{"a position more, which additionalItems takes", tuple(`, additionalItems: `+integer, str), prefix(str, integer), "info", "info", "warning", wider, narrower},
			{"a position more, which additionalItems refuses", tuple(`, additionalItems: false`, str), prefix(str, integer), "info", "error", "warning", wider, narrower},
			{"a $ref to one component", tuple("", named), prefix(named), "info", "info", "warning", harmless, harmless},
			{"a $ref to another component", tuple("", named), prefix(`{$ref: "REF/Q"}`), "error", "error", "error", harmless, harmless},
			{"a $ref to one component in items", tuple("", `{type: array, items: `+named+`}`), prefix(`{type: array, items: ` + named + `}`), "info", "info", "warning", harmless, harmless},
			{"a $ref to one component further down", tuple("", `{allOf: [{properties: {p: `+named+`}}]}`), prefix(`{allOf: [{properties: {p: ` + named + `}}]}`), "info", "info", "warning", harmless, harmless},
			{"a $ref to one place inside a component", tuple("", inside), prefix(inside), "info", "info", "warning", harmless, harmless},
			{"a $ref to another place inside a component", tuple("", inside), prefix(`{$ref: "REF/O/properties/i"}`), "error", "error", "error", harmless, harmless},
			{"a $ref to one place inside a component in items", tuple("", `{type: array, items: `+inside+`}`), prefix(`{type: array, items: ` + inside + `}`), "info", "info", "warning", harmless, harmless},
			{"a $ref to another component in items", tuple("", `{type: array, items: `+named+`}`), prefix(`{type: array, items: {$ref: "REF/Q"}}`), "error", "error", "error", harmless, harmless},
			{"a required readOnly property beside a $ref", tuple("", `{required: [id], properties: {id: {type: string, readOnly: true}, p: `+named+`}}`), prefix(`{required: [id], properties: {id: {type: string, readOnly: true}, p: ` + named + `}}`), "error", "info", "warning", harmless, harmless},
			{"no element after, alike", tuple(`, additionalItems: false`, str), prefix(str, "false"), "info", "info", "warning", harmless, harmless},
			{"the elements after, alike", tuple(`, additionalItems: `+integer, str), prefix(str, integer+after), "info", "info", "warning", harmless, harmless},
			{"no element after from now on", tuple("", str), prefix(str, "false"), "info", "info", "warning", narrower, wider},
			{"the elements after otherwise", tuple(`, additionalItems: `+integer, str), prefix(str, str+after), "info", "info", "warning", [2]string{"error", "error"}, [2]string{"error", "error"}},
			{"one position fewer, which items refuses", tuple(`, additionalItems: false`, str, integer), prefix(str, "false"), "info", "info", "warning", narrower, wider},
			{"one position fewer, which items takes", tuple(`, additionalItems: `+integer, str, integer), prefix(str, integer+after), "info", "info", "warning", harmless, harmless},
		} {
			for _, version := range []string{"3.1.0", "3.2.0"} {
				at := " S" + place.path + ".prefixItems"
				for _, uses := range [][]string{{"sent"}, {"sent", "received"}} {
					want := tt.raised
					if len(uses) == 2 {
						want = graver(severityNamed(t, tt.raised), severityNamed(t, tt.received)).String()
					}
					assert.Contains(t, schemaChanges(t, "2.0", version, tt.older, tt.newer, components, uses...), want+" added"+at, "%s, used %v", tt.name, uses)
				}
				assert.Contains(t, schemaChanges(t, "2.0", version, tt.older, tt.newer, components, "received"), tt.received+" added"+at, tt.name)
				assert.Contains(t, schemaChanges(t, version, "2.0", tt.newer, tt.older, components, "received"), tt.lowered+" removed"+at, "%s, lowered", tt.name)

				// What becomes of items, and of additionalItems, is graded by what they ask that
				// the two forms do not say alike.
				rest := func(from, to, source, target string, uses ...string) string {
					gravest := SeverityInfo
					for _, change := range schemaChanges(t, from, to, source, target, components, uses...) {
						severity, where, _ := strings.Cut(change, " ")
						if strings.HasSuffix(where, " S"+place.path+".items") || strings.HasSuffix(where, " S"+place.path+".additionalItems") {
							gravest = graver(gravest, severityNamed(t, severity))
						}
					}
					return gravest.String()
				}
				for i, use := range []string{"sent", "received"} {
					assert.Equal(t, tt.raisedItems[i], rest("2.0", version, tt.older, tt.newer, use), "items, %s, %s", tt.name, use)
					assert.Equal(t, tt.loweredItems[i], rest(version, "2.0", tt.newer, tt.older, use), "items, %s, %s, lowered", tt.name, use)
				}
				for _, grades := range []struct {
					want             [2]string
					from, to, before string
					after            string
				}{{tt.raisedItems, "2.0", version, tt.older, tt.newer}, {tt.loweredItems, version, "2.0", tt.newer, tt.older}} {
					want := graver(severityNamed(t, grades.want[0]), severityNamed(t, grades.want[1])).String()
					assert.Equal(t, want, rest(grades.from, grades.to, grades.before, grades.after, "sent", "received"), "items, %s, used both ways", tt.name)
				}
			}
		}
	}
}

// OAS 2.0 and 3.x spell a $ref to one component otherwise, at any depth of a schema.
func TestDiffPropertyWithNestedRefToAdditionalPropertiesAcrossVersions(t *testing.T) {
	const list, other, more = `{type: array, items: {$ref: "REF/A"}}`, `{type: array, items: {$ref: "REF/B"}}`, "A: {type: string}\nB: {type: string}"
	const source = `{properties: {o: ` + list + `}}`
	for _, pair := range [][2]string{{"2.0", "3.0.3"}, {"3.0.3", "2.0"}, {"2.0", "3.1.0"}, {"3.1.0", "2.0"}, {"3.0.3", "3.0.3"}} {
		assert.Contains(t, schemaChanges(t, pair[0], pair[1], source, `{additionalProperties: `+list+`}`, more, "sent", "received"), "warning removed S.properties.o", pair)
		assert.Contains(t, schemaChanges(t, pair[0], pair[1], source, `{additionalProperties: `+other+`}`, more, "sent"), "error removed S.properties.o", pair)
		// So is one to a place inside a component.
		const inside = `{$ref: "REF/O/properties/s"}`
		assert.Contains(t, schemaChanges(t, pair[0], pair[1], `{properties: {o: `+inside+`}}`, `{additionalProperties: `+inside+`}`, "O: {properties: {s: {type: string}}}", "sent", "received"),
			"warning removed S.properties.o", pair)
	}
}

// What a $ref names is told from what another document or place that is spelled alike does.
func TestRefName(t *testing.T) {
	name := func(ref, prefix string) string {
		return refName(&parser.Schema{Ref: ref}, map[string]*parser.Schema{"A": {}}, prefix)
	}
	const v2, v3 = "#/definitions/", "#/components/schemas/"
	assert.Equal(t, "A", name(v2+"A", v2))
	assert.Equal(t, name(v2+"A/properties/s", v2), name(v3+"A/properties/s", v3))
	names := make(map[string]string)
	for _, ref := range []string{v3 + "A", v3 + "A/properties/s", v3 + "A/properties/t", "A/properties/s", "#/A/properties/s", "other.yaml" + v3 + "A/properties/s", v2 + "A/properties/s"} {
		found := name(ref, v3)
		assert.Empty(t, names[found], ref)
		names[found] = ref
	}
}

// What governs the elements after the positions can be an unevaluatedItems, which does not
// apply to what a contains matches, or can stand around the schema.
func TestDiffTupleRewrittenAsPrefixItemsBesideUnevaluatedItems(t *testing.T) {
	const prefix, tuple = `{contains: {type: integer}, prefixItems: [{type: string}], unevaluatedItems: false}`, `{contains: {type: integer}, items: [{type: string}], additionalItems: false}`
	assert.Contains(t, schemaChanges(t, "3.1.0", "2.0", prefix, tuple, "", "sent"), "error added S.additionalItems")
	assert.Contains(t, schemaChanges(t, "2.0", "3.1.0", tuple, prefix, "", "received"), "error removed S.additionalItems")

	const closed, row = `{allOf: [{$ref: "REF/R"}], unevaluatedItems: false}`, `R: {prefixItems: [{type: string}]}`
	lowered := func(more string) []string {
		return gradedSummaries(diffCaseSpecs(t, versionDoc("3.1.0", closed, row, "received"), versionDoc("2.0", closed, more, "received")))
	}
	assert.Contains(t, lowered(`R: {items: [{type: string}], additionalItems: {type: integer}}`), "error added document.components.schemas.R.additionalItems")
	assert.Contains(t, lowered(`R: {items: [{type: string}]}`), "warning added document.components.schemas.R.items")

	// A schema that holds both forms defines its positions in prefixItems, as the other does.
	assert.Contains(t, schemaChanges(t, "3.1.0", "3.1.0", `{prefixItems: [{type: string}], items: [{type: integer}]}`, `{prefixItems: [{type: string}]}`, "", "received"), "error removed S.items")
}

// A malformed document can hold a tuple from OAS 3.1 too, where what it asks of a position
// can be readOnly already.
func TestDiffReadOnlyTupleRewrittenAsPrefixItemsWithinAVersion(t *testing.T) {
	const said, plain = `{type: string, readOnly: true}`, `{type: string}`
	for _, version := range []string{"3.1.0", "3.2.0"} {
		assert.Contains(t, schemaChanges(t, version, version, `{items: [`+said+`]}`, `{prefixItems: [`+said+`]}`, "", "sent"), "info added S.prefixItems", version)
		assert.Contains(t, schemaChanges(t, version, version, `{items: [`+plain+`], additionalItems: `+said+`}`, `{prefixItems: [`+said+`]}`, "", "sent"), "error added S.prefixItems", version)
	}
}

func severityNamed(t *testing.T, name string) Severity {
	t.Helper()
	for _, severity := range []Severity{SeverityInfo, SeverityWarning, SeverityError} {
		if severity.String() == name {
			return severity
		}
	}
	require.Fail(t, "no such severity", name)
	return 0
}

// The required entry of a property that is readOnly holds for nothing sent in OAS 2.0 and
// 3.0, and that of a writeOnly one for nothing received, however the property's schema says
// so. One entry of an anyOf does not say it of every value.
func TestDiffRequiredOfPropertyAnnotatedByAnotherSchema(t *testing.T) {
	const more = `Id: {type: string, %[1]s: true}
H: {properties: {x: {type: string, %[1]s: true}}}
Chain: {$ref: "REF/H/properties/x"}`
	const plain, needs = `{properties: {id: %s}}`, `{required: [id], properties: {id: %s}}`
	for _, tt := range []struct {
		id  string
		all bool // whether it says so of every value
	}{
		{`{type: string, %s: true}`, true},
		{`{$ref: "REF/Id"}`, true},
		{`{$ref: "REF/H/properties/x"}`, true},
		{`{$ref: "REF/Chain"}`, true},
		{`{type: string, allOf: [{type: string, %s: true}]}`, true},
		{`{allOf: [{allOf: [{$ref: "REF/H/properties/x"}]}]}`, true},
		{`{allOf: [{readOnly: true}, {writeOnly: true}]}`, false},
		{`{readOnly: true, allOf: [{writeOnly: true}]}`, false},
		{`{writeOnly: true, allOf: [{readOnly: true}]}`, false},
		{`{$ref: "REF/Both"}`, false},
		{`{type: string, allOf: [{type: string}]}`, false},
		{`{$ref: "REF/Loop"}`, false},
	} {
		in := func(schema, annotation string) string {
			return fmt.Sprintf(schema, strings.ReplaceAll(tt.id, "%s", annotation))
		}
		for _, version := range []string{"2.0", "3.0.3", "3.1.0", "3.2.0"} {
			unused := tt.all && (version == "2.0" || version == "3.0.3")
			want := "error"
			if unused {
				want = "info"
			}
			const others = `
Loop: {allOf: [{$ref: "REF/Loop"}]}
Both: {readOnly: true, allOf: [{writeOnly: true}]}`
			beside := fmt.Sprintf(more, "readOnly") + others
			without, with := in(plain, "readOnly"), in(needs, "readOnly")
			assert.Equal(t, []string{want + " added S.required[id]"}, schemaChanges(t, version, version, without, with, beside, "sent"), "%s at %s", tt.id, version)
			assert.Equal(t, []string{"info added S.required[id]"}, schemaChanges(t, version, version, without, with, beside, "received"), "%s at %s in a response", tt.id, version)
			assert.Equal(t, []string{want + " added S.required[id]"}, schemaChanges(t, version, version, without, with, beside, "sent", "received"), "%s at %s, used both ways", tt.id, version)

			beside = fmt.Sprintf(more, "writeOnly") + others
			without, with = in(plain, "writeOnly"), in(needs, "writeOnly")
			want = "error"
			if tt.all {
				want = "info"
			}
			assert.Equal(t, []string{want + " removed S.required[id]"}, schemaChanges(t, version, version, with, without, beside, "received"), "%s at %s, writeOnly", tt.id, version)
			assert.Equal(t, []string{"info removed S.required[id]"}, schemaChanges(t, version, version, with, without, beside, "sent"), "%s at %s, writeOnly in a request", tt.id, version)
		}
	}
	for _, id := range []string{`{anyOf: [{type: string, readOnly: true}, {type: integer}]}`, `{allOf: [{readOnly: true}, {$ref: "other.yaml#/X"}]}`} {
		assert.Contains(t, schemaChanges(t, "3.0.3", "3.0.3", fmt.Sprintf(plain, id), fmt.Sprintf(needs, id), "", "sent"), "error added S.required[id]", id)
	}
}

// The answer for the schema of a property is kept, so the required entries of many
// properties that name one schema cost what the document's size does.
func TestRequiredUnusedCostGrowsWithTheDocument(t *testing.T) {
	cost := func(count int) float64 {
		schemas := make(map[string]*parser.Schema, count+1)
		for i := range count {
			schemas[fmt.Sprintf("C%d", i)] = &parser.Schema{AllOf: []*parser.Schema{{Ref: fmt.Sprintf("#/components/schemas/C%d", i+1)}}}
		}
		schemas[fmt.Sprintf("C%d", count)] = &parser.Schema{ReadOnly: true}
		doc := &refDoc{schemas: schemas, schemaPrefix: "#/components/schemas/", readOnlyUnsent: true}
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		for range count {
			require.Equal(t, sent|sentNegated, doc.requiredUnused(&parser.Schema{Ref: "#/components/schemas/C0"}))
		}
		runtime.ReadMemStats(&after)
		return float64(after.TotalAlloc - before.TotalAlloc)
	}
	assert.Less(t, cost(1600)/cost(400), 8.0)
}

// The required entry of a writeOnly property holds for nothing received, at every version,
// whichever schema applied to the object says so. So a client can miss what it was promised
// where another schema starts to say it.
func TestDiffRequiredOfPropertyThatAnotherSchemaCallsWriteOnly(t *testing.T) {
	const writeOnly = `{type: string, writeOnly: true}`
	every, newer := []string{"2.0", "3.0.3", "3.1.0", "3.2.0"}, []string{"3.1.0", "3.2.0"}
	for _, tt := range []struct {
		name, without, with, more string
		versions                  []string
		path                      string
	}{
		{"an allOf entry", `{required: [a], properties: {a: {type: string}}}`,
			`{required: [a], properties: {a: {type: string}}, allOf: [{properties: {a: ` + writeOnly + `}}]}`, "", every, ""},
		{"a property of an allOf entry", `{required: [a], allOf: [{properties: {b: {}}}]}`,
			`{required: [a], allOf: [{properties: {b: {}, a: ` + writeOnly + `}}]}`, "", every, ""},
		{"a component", `{required: [a], allOf: [{$ref: "REF/B"}]}`, `{required: [a], allOf: [{$ref: "REF/B"}, {$ref: "REF/W"}]}`,
			"B: {type: object}\nW: {properties: {a: {allOf: [" + writeOnly + "]}}}", every, ""},
		{"the elements of a tuple", `{items: [{}, {required: [a]}]}`, `{items: [{}, {required: [a]}], allOf: [{items: [{}, {properties: {a: ` + writeOnly + `}}]}]}`,
			"", []string{"2.0"}, ".items[1]"},
		{"the elements of prefixItems", `{prefixItems: [{}, {required: [a]}]}`, `{prefixItems: [{}, {required: [a]}], allOf: [{prefixItems: [{}, {properties: {a: ` + writeOnly + `}}]}]}`,
			"", newer, ".prefixItems[1]"},
		{"an allOf entry beside a $ref", `{required: [a], $ref: "REF/B"}`, `{required: [a], $ref: "REF/B", allOf: [{properties: {a: ` + writeOnly + `}}]}`,
			"B: {type: object}", newer, ""},
		{"a property beside the $ref of an allOf entry", `{required: [a], allOf: [{$ref: "REF/B"}]}`, `{required: [a], allOf: [{$ref: "REF/B", properties: {a: ` + writeOnly + `}}]}`,
			"B: {type: object}", newer, ""},
		{"a property beside a $ref, whose value another entry names", `{properties: {o: {required: [a]}}, allOf: [{$ref: "REF/B"}]}`,
			`{properties: {o: {required: [a]}}, allOf: [{$ref: "REF/B", properties: {o: {properties: {a: ` + writeOnly + `}}}}]}`, "B: {type: object}", newer, ".properties.o"},
	} {
		for _, from := range tt.versions {
			for _, to := range tt.versions {
				at, name := " modified S"+tt.path+".required[a]", fmt.Sprintf("%s, %s to %s", tt.name, from, to)
				for _, uses := range [][]string{{"received"}, {"sent", "received"}} {
					assert.Contains(t, schemaChanges(t, from, to, tt.without, tt.with, tt.more, uses...), "error"+at, "%s, used %v", name, uses)
					assert.Contains(t, schemaChanges(t, from, to, tt.with, tt.without, tt.more, uses...), "info"+at, "%s, used %v", name, uses)
				}
				for _, change := range append(schemaChanges(t, from, to, tt.without, tt.with, tt.more, "sent"), schemaChanges(t, from, to, tt.with, tt.without, tt.more, "sent")...) {
					assert.NotContains(t, change, ".required[a]", name)
				}
			}
		}
	}
}

// A reference that is not followed may say either of a property. So a readOnly that goes from
// beside one may put the entry into effect for a request, and a writeOnly that comes there may
// take it out of effect for a response.
func TestDiffRequiredBesideUnfollowedRefThatStays(t *testing.T) {
	for _, tt := range []struct{ with, without string }{
		{`{required: [a], allOf: [{$ref: "other.yaml#/X"}, {properties: {b: {}, a: {%s: true}}}]}`, `{required: [a], allOf: [{$ref: "other.yaml#/X"}, {properties: {b: {}}}]}`},
		{`{required: [a], allOf: [{$ref: "other.yaml#/X"}, {properties: {a: {%s: true}}}]}`, `{required: [a], allOf: [{$ref: "other.yaml#/X"}]}`},
	} {
		for _, version := range []string{"2.0", "3.0.3"} {
			readOnly := fmt.Sprintf(tt.with, "readOnly")
			for _, uses := range [][]string{{"sent"}, {"sent", "received"}} {
				assert.Contains(t, schemaChanges(t, version, version, readOnly, tt.without, "", uses...), "error modified S.required[a]", version)
			}
			assert.NotContains(t, strings.Join(schemaChanges(t, version, version, readOnly, tt.without, "", "received"), "\n"), ".required[a]", version)
			assert.NotContains(t, strings.Join(schemaChanges(t, version, version, tt.without, readOnly, "", "sent"), "\n"), ".required[a]", version)
		}
		for _, version := range []string{"2.0", "3.0.3", "3.1.0", "3.2.0"} {
			writeOnly := fmt.Sprintf(tt.with, "writeOnly")
			for _, uses := range [][]string{{"received"}, {"sent", "received"}} {
				assert.Contains(t, schemaChanges(t, version, version, tt.without, writeOnly, "", uses...), "error modified S.required[a]", version)
			}
			assert.NotContains(t, strings.Join(schemaChanges(t, version, version, tt.without, writeOnly, "", "sent"), "\n"), ".required[a]", version)
			assert.NotContains(t, strings.Join(schemaChanges(t, version, version, writeOnly, tt.without, "", "received"), "\n"), ".required[a]", version)
		}
	}
	// From OAS 3.1 a $dynamicRef is one that is not followed.
	const dynamic = `{required: [a], allOf: [{$dynamicRef: "#x"}, {properties: {a: {writeOnly: true}}}]}`
	assert.NotContains(t, strings.Join(schemaChanges(t, "3.1.0", "3.1.0", dynamic, `{required: [a], allOf: [{$dynamicRef: "#x"}]}`, "", "received"), "\n"), ".required[a]")
	assert.NotContains(t, strings.Join(schemaChanges(t, "3.1.0", "3.1.0", dynamic, `{required: [a], allOf: [{$ref: "other.yaml#/X"}, {properties: {a: {}}}]}`, "", "received"), "\n"), ".required[a]")
}

// A reference that is not followed may be all that said readOnly of a property, so an entry may
// come into effect for a request where it goes. One that comes may say writeOnly, so an entry
// may go out of effect for a response.
func TestDiffRequiredBesideUnfollowedRefThatComesOrGoes(t *testing.T) {
	const maySend = `required field "a" may hold for a request only now: whether the property was readOnly is not worked out`
	const mayMiss = `required field "a" may no longer hold for a response: whether the property is writeOnly now is not worked out`
	for _, tt := range []struct{ with, without string }{
		{`{required: [a], properties: {a: {type: string}}, allOf: [{$ref: "other.yaml#/X"}]}`, `{required: [a], properties: {a: {type: string}}}`},
		{`{required: [a], properties: {a: {$ref: "other.yaml#/X"}}}`, `{required: [a], properties: {}}`},
		{`{required: [a], properties: {a: {allOf: [{$ref: "other.yaml#/X"}, {type: string}]}}}`, `{required: [a], properties: {a: {allOf: [{type: string}]}}}`},
	} {
		// reported returns the messages of the required entries that are an error.
		reported := func(version, source, target string, uses ...string) []string {
			var found []string
			for _, change := range diffCaseSpecs(t, versionDoc(version, source, "", uses...), versionDoc(version, target, "", uses...)).Changes {
				if strings.Contains(change.Path, ".required[") {
					assert.Equal(t, SeverityError, change.Severity, change.Message)
					found = append(found, change.Message)
				}
			}
			return found
		}
		for _, version := range []string{"2.0", "3.0.3", "3.1.0", "3.2.0"} {
			for _, uses := range [][]string{{"sent"}, {"sent", "received"}} {
				if version == "2.0" || version == "3.0.3" {
					assert.Equal(t, []string{maySend}, reported(version, tt.with, tt.without, uses...), "%s at %s", tt.with, version)
				} else {
					assert.Empty(t, reported(version, tt.with, tt.without, uses...), "%s at %s", tt.with, version)
				}
			}
			for _, uses := range [][]string{{"received"}, {"sent", "received"}} {
				assert.Equal(t, []string{mayMiss}, reported(version, tt.without, tt.with, uses...), "%s at %s", tt.with, version)
			}
			assert.Empty(t, reported(version, tt.without, tt.with, "sent"), "%s at %s", tt.with, version)
			assert.Empty(t, reported(version, tt.with, tt.without, "received"), "%s at %s", tt.with, version)
		}
	}
}

// A property that is known to be one of the two is both where the reference says the other, and
// its entry holds whatever the reference says.
func TestDiffRequiredBesideUnfollowedRefHoldsEitherWay(t *testing.T) {
	const without = `{required: [a], allOf: [{properties: {b: {}}}]}`
	for _, with := range []string{
		`{required: [a], allOf: [{properties: {b: {}, a: {allOf: [{$ref: "other.yaml#/X"}, {%s: true}]}}}]}`,
		`{required: [a], allOf: [{properties: {b: {}, a: {%s: true}}}, {$ref: "other.yaml#/X"}]}`,
	} {
		for _, version := range []string{"2.0", "3.0.3", "3.1.0", "3.2.0"} {
			added := schemaChanges(t, version, version, without, fmt.Sprintf(with, "readOnly"), "", "received")
			assert.NotContains(t, strings.Join(added, "\n"), ".required[a]", "%s at %s", with, version)
			removed := schemaChanges(t, version, version, fmt.Sprintf(with, "writeOnly"), without, "", "sent")
			assert.NotContains(t, strings.Join(removed, "\n"), ".required[a]", "%s at %s", with, version)
			// One that may be readOnly before, or writeOnly now, and nothing else, may not hold.
			added = schemaChanges(t, version, version, without, fmt.Sprintf(with, "deprecated"), "", "received")
			assert.Contains(t, added, "error modified S.required[a]", "%s at %s", with, version)
		}
	}
}

// A property known to be writeOnly is readOnly too at most, so its required entry held for a
// request before OAS 3.1 as it does from there, whatever a reference that is not followed says.
func TestDiffRequiredOfWriteOnlyBesideUnfollowedRefWhereTheVersionIsRaised(t *testing.T) {
	const schema = `{type: object, required: [pw], properties: {pw: {type: string%s}}, allOf: [{$ref: "other.yaml#/X"}]}`
	for _, older := range []string{"2.0", "3.0.3"} {
		writeOnly, neither := fmt.Sprintf(schema, ", writeOnly: true"), fmt.Sprintf(schema, "")
		assert.Empty(t, schemaChanges(t, older, "3.1.0", writeOnly, writeOnly, "", "sent"), older)
		assert.Equal(t, []string{"error modified S.required[pw]"}, schemaChanges(t, older, "3.1.0", neither, neither, "", "sent"), older)
	}
}

// Where the schema that holds the entry says itself that the property is writeOnly, or
// where a reference that is not followed may, the change is graded there alone.
func TestDiffWriteOnlyIsReportedOnce(t *testing.T) {
	const writeOnly = `{type: string, writeOnly: true}`
	for _, tt := range []struct {
		source, target, more string
		want                 []string
	}{
		{`{required: [a], properties: {a: {type: string}}}`, `{required: [a], properties: {a: ` + writeOnly + `}}`, "", []string{"error modified S.properties.a.writeOnly"}},
		{`{required: [a], properties: {a: ` + writeOnly + `}}`, `{required: [a], properties: {b: {}}}`, "", []string{"info added S.properties.b", "error removed S.properties.a"}},
		{`{required: [a], properties: {b: {}}}`, `{required: [a], properties: {b: {}, a: ` + writeOnly + `}}`, "", []string{"error added S.properties.a"}},
		{`{required: [a], properties: {a: ` + writeOnly + `}}`, `{required: [a], properties: {a: {type: string}}, allOf: [{properties: {a: ` + writeOnly + `}}]}`, "",
			[]string{"info added S.allOf[0]", "error modified S.properties.a.writeOnly"}},
		{`{required: [a], properties: {b: ` + writeOnly + `}}`, `{required: [a], properties: {b: ` + writeOnly + `}, allOf: [{$ref: "other.yaml#/X"}]}`, `C: {properties: {a: ` + writeOnly + `}}`,
			[]string{"info added S.allOf[0]", "error modified S.required[a]"}},
		{`{required: [a], allOf: [{$ref: "other.yaml#/X"}]}`, `{required: [a]}`, `C: {properties: {a: ` + writeOnly + `}}`, []string{"error removed S.allOf[0]"}},
	} {
		for _, pair := range [][2]string{{"3.0.3", "3.0.3"}, {"3.1.0", "3.1.0"}, {"3.0.3", "3.1.0"}, {"3.2.0", "3.0.3"}} {
			assert.ElementsMatch(t, tt.want, schemaChanges(t, pair[0], pair[1], tt.source, tt.target, tt.more, "received"), "%s, %s to %s", tt.target, pair[0], pair[1])
		}
	}

	// A property that is both counts as neither, whatever another schema says of it.
	const without, both = `{required: [a], allOf: [{properties: {%s}}]}`, `{required: [a], properties: {a: {readOnly: true, writeOnly: true}}, allOf: [{properties: {%s}}]}`
	for _, version := range []string{"3.0.3", "3.1.0"} {
		assert.NotContains(t, strings.Join(schemaChanges(t, version, version, fmt.Sprintf(without, ""), fmt.Sprintf(both, "a: "+writeOnly), "", "received"), "\n"), ".required[a]", version)
		result := diffCaseSpecs(t, versionDoc(version, fmt.Sprintf(without, "a: "+writeOnly), "", "received"), versionDoc(version, fmt.Sprintf(both, ""), "", "received"))
		assert.True(t, slices.ContainsFunc(result.Changes, func(change Change) bool {
			return change.Message == `required field "a" holds for a response now: the property is readOnly too`
		}), version)
	}
}

// A readOnly tuple position is graded for requests, and what is compared after it for
// every way the schema is used.
func TestDiffAfterReadOnlyPrefixItem(t *testing.T) {
	const more = `contains: {enum: [x, y]}, propertyNames: {enum: [x, y]}}`
	const moreAfter = `contains: {enum: [y, z]}, propertyNames: {enum: [y, z]}}`
	assert.ElementsMatch(t, []string{"error added S.prefixItems[1]", "error added S.contains.enum", "error added S.propertyNames.enum", "error removed S.contains.enum", "error removed S.propertyNames.enum"},
		schemaChanges(t, "3.1.0", "3.1.0", `{items: true, prefixItems: [{}], `+more, `{items: true, prefixItems: [{}, {readOnly: true}], `+moreAfter, "", "sent", "received"))
	assert.ElementsMatch(t, []string{"info added S.prefixItems[1]", "error added S.contains.enum", "error added S.propertyNames.enum", "info removed S.contains.enum", "info removed S.propertyNames.enum"},
		schemaChanges(t, "3.1.0", "3.1.0", `{items: true, prefixItems: [{}], `+more, `{items: true, prefixItems: [{}, {readOnly: true}], `+moreAfter, "", "received"))
	// Only a request can be refused for one, so under a not it takes nothing from a response.
	assert.Equal(t, []string{"info added S.not.prefixItems[1]"},
		schemaChanges(t, "3.1.0", "3.1.0", `{not: {items: true, prefixItems: [{}]}}`, `{not: {items: true, prefixItems: [{}, {readOnly: true}]}}`, "", "received"))
}

// An if takes the writeOnly of the branch beside it along, and a branch says nothing
// without one.
func TestDiffIfBesideWriteOnlyBranch(t *testing.T) {
	for _, branch := range []string{"then", "else"} {
		with, without := `{if: {type: string}, `+branch+`: {writeOnly: true}}`, `{`+branch+`: {writeOnly: true}}`
		for _, version := range []string{"3.1.0", "3.2.0"} {
			for use, want := range map[string]string{"received": "error", "sent": "warning"} {
				assert.Equal(t, []string{want + " removed S.if"}, schemaChanges(t, version, version, with, without, "", use), "%s at %s, %s", branch, version, use)
				assert.Equal(t, []string{want + " added S.if"}, schemaChanges(t, version, version, without, with, "", use), "%s at %s, %s", branch, version, use)
			}
		}
	}
}

// Each change is reported once, where it is written, with a reason that applies.
func TestDiffReadOnlyReportedOnce(t *testing.T) {
	const id = `P: {type: string}`
	for _, tt := range []struct {
		name, from, to, source, target string
		want                           []string
	}{
		{"readOnly beside a $ref removed while the version is raised", "3.0.3", "3.1.0", `{properties: {id: {$ref: "REF/P", readOnly: true}}}`, `{properties: {id: {$ref: "REF/P"}}}`, nil},
		{"readOnly added while the version is raised", "3.0.3", "3.1.0", `{properties: {id: {type: string}}}`, `{properties: {id: {type: string, readOnly: true}}}`,
			[]string{"error modified S.properties.id.readOnly"}},
		{"a readOnly tuple position added", "2.0", "2.0", `{type: array, items: [{}], additionalItems: true}`, `{type: array, items: [{}, {readOnly: true}], additionalItems: true}`,
			[]string{"info added S.items[1]"}},
		{"a property that is both moves to an entry that says readOnly", "3.0.3", "3.0.3", `{required: [id], properties: {id: {readOnly: true, writeOnly: true}}}`, `{required: [id], allOf: [{properties: {id: {readOnly: true}}}]}`,
			[]string{"info modified S.required[id]", "warning removed S.properties.id", "error added S.allOf[0]"}},
		{"a property that was both is only readOnly", "3.0.3", "3.0.3", `{required: [id], properties: {id: {readOnly: true, writeOnly: true}}}`, `{required: [id], properties: {id: {readOnly: true}}}`,
			[]string{"info modified S.required[id]", "warning modified S.properties.id.writeOnly"}},
		{"a readOnly property added inside a readOnly one that takes anything", "3.0.3", "3.0.3", `{properties: {p: {readOnly: true, additionalProperties: true, properties: {a: {}}}}}`,
			`{properties: {p: {readOnly: true, additionalProperties: true, properties: {a: {}, b: {readOnly: true}}}}}`, []string{"info added S.properties.p.properties.b"}},
		{"readOnly removed from a required property while the version is raised", "3.0.3", "3.1.0", `{required: [id], properties: {id: {type: string, readOnly: true}}}`, `{required: [id], properties: {id: {type: string}}}`,
			[]string{"error modified S.properties.id.readOnly"}},
		{"readOnly removed from a required property written out, for a $ref", "3.0.3", "3.1.0", `{required: [id], properties: {id: {type: string, readOnly: true}}}`, `{required: [id], properties: {id: {$ref: "REF/P"}}}`,
			[]string{"error added S.properties.id.$ref", "error modified S.properties.id.readOnly", "error modified S.required[id]"}},
		{"a property that is both removed beside one that is readOnly while the version is raised", "3.0.3", "3.1.0", `{required: [id], properties: {id: {readOnly: true, writeOnly: true}}, allOf: [{properties: {id: {readOnly: true}}}]}`,
			`{required: [id], allOf: [{properties: {id: {readOnly: true}}}]}`, []string{"warning removed S.properties.id"}},
		{"a readOnly entry of a required property removed while the version is raised", "3.0.3", "3.1.0", `{required: [id], properties: {id: {allOf: [{type: string}, {readOnly: true}]}}}`, `{required: [id], properties: {id: {allOf: [{type: string}]}}}`,
			[]string{"error removed S.properties.id.allOf[1]", "error modified S.required[id]"}},
		{"readOnly that only the newer version reads, on a property another schema calls readOnly", "3.0.3", "3.1.0",
			`{required: [id], properties: {id: {$ref: "REF/P", readOnly: true}}, allOf: [{properties: {id: {readOnly: true}}}]}`, `{required: [id], properties: {id: {$ref: "REF/P", readOnly: true}}, allOf: [{properties: {id: {readOnly: true}}}]}`,
			[]string{"error modified S.properties.id.readOnly", "error modified S.required[id]"}},
	} {
		assert.ElementsMatch(t, tt.want, schemaChanges(t, tt.from, tt.to, tt.source, tt.target, id, "sent"), tt.name)
	}

	assert.ElementsMatch(t, []string{"error removed S.properties.id.$ref", "error modified S.properties.id.readOnly", "error modified S.required[id]"},
		schemaChanges(t, "3.0.3", "3.1.0", `{required: [id], properties: {id: {$ref: "REF/Id"}}}`, `{required: [id], properties: {id: {type: string}}}`, "Id: {type: string, readOnly: true}", "sent"))

	// Where a $ref leads to the readOnly, that is graded by the uses of the component it
	// names, which can be milder than those of the entry.
	const holder = "\nT: {required: [id], properties: {id: {$ref: \"REF/Id\"}}}"
	assert.ElementsMatch(t, []string{"error modified document.components.schemas.T.required[id]", "warning modified document.components.schemas.Id.readOnly"},
		gradedSummaries(diffCaseSpecs(t, versionDoc("3.0.3", `{items: {$ref: "REF/Id"}}`, "Id: {type: string, readOnly: true}"+holder, "received"),
			versionDoc("3.1.0", `{items: {$ref: "REF/Id"}}`, "Id: {type: string}"+holder, "received"))))
}

// What the schemas a schema leads to say of who sends a value is worked out once for
// each, and is what reading them one by one from there gives, in a cycle too.
func TestAnnotatedInGraphs(t *testing.T) {
	random := rand.New(rand.NewPCG(1, 2))
	for range 300 {
		const count = 9
		schemas := make(map[string]*parser.Schema)
		nodes := make([]*parser.Schema, 0, count)
		for i := range count {
			node := &parser.Schema{ReadOnly: random.IntN(6) == 0, WriteOnly: random.IntN(6) == 0}
			nodes = append(nodes, node)
			schemas[string(rune('A'+i))] = node
		}
		for _, node := range nodes {
			other := func() *parser.Schema { return nodes[random.IntN(count)] }
			switch random.IntN(6) {
			case 0:
				node.Ref = "#/components/schemas/" + string(rune('A'+random.IntN(count)))
				node.AllOf = []*parser.Schema{other()}
			case 1:
				node.AllOf = []*parser.Schema{other(), nil, other()}
			case 2:
				node.AnyOf = []*parser.Schema{other()}
			case 3:
				node.OneOf = []*parser.Schema{other(), other()}
			case 4:
				if random.IntN(3) == 0 {
					node.Ref = "other.yaml#/X"
				}
			}
		}
		for _, beside := range []bool{false, true} {
			doc := &refDoc{schemas: schemas, schemaPrefix: "#/components/schemas/", besideSchemaRef: beside}
			var read func(schema *parser.Schema, what annotation, seen map[*parser.Schema]bool) (said, unfollowed bool)
			read = func(schema *parser.Schema, what annotation, seen map[*parser.Schema]bool) (said, unfollowed bool) {
				if schema == nil || seen[schema] {
					return false, false
				}
				seen[schema] = true
				var parts []*parser.Schema
				if schema.Ref != "" {
					target, ok := doc.schemaAt(schema.Ref)
					unfollowed = !ok
					parts = append(parts, target)
				}
				if schema.Ref == "" || beside {
					said = what.on(schema)
					parts = slices.Concat(parts, schema.AllOf, schema.AnyOf, schema.OneOf)
				}
				for _, part := range parts {
					partSaid, partUnfollowed := read(part, what, seen)
					said, unfollowed = said || partSaid, unfollowed || partUnfollowed
				}
				return said, unfollowed
			}
			for _, i := range random.Perm(count) {
				for what := range annotations {
					want := no
					switch said, unfollowed := read(nodes[i], what, make(map[*parser.Schema]bool)); {
					case said:
						want = yes
					case unfollowed:
						want = maybe
					}
					require.Equal(t, want, doc.annotated(nodes[i], what))
				}
			}
		}
	}
}

// Reading a document for its readOnly and writeOnly properties costs what its size does, however its
// schemas lead to each other: four times the schemas do not take sixteen times the memory.
func TestUnsentRequiredCostGrowsWithTheDocument(t *testing.T) {
	ref := func(name string, i int) string { return fmt.Sprintf(`{$ref: "REF/%s%d"}`, name, i) }
	each := func(count int, line func(i int) string) []string {
		lines := make([]string, count)
		for i := range lines {
			lines[i] = line(i)
		}
		return lines
	}
	properties := func(count int, schema string) string {
		return `{required: [p0], properties: {` + strings.Join(each(count, func(i int) string { return fmt.Sprintf("p%d: %s", i, schema) }), ", ") + `}}`
	}
	const base = `B0: {type: object, discriminator: {propertyName: k}, properties: {k: {type: string}, id: {readOnly: true}}}`
	for name, shape := range map[string]func(count int) (schema, more string){
		"properties that name a chain": func(count int) (string, string) {
			return properties(count, ref("C", 0)), strings.Join(append(each(count, func(i int) string { return fmt.Sprintf("C%d: {allOf: [%s]}", i, ref("C", i+1)) }),
				fmt.Sprintf("C%d: {required: [b], properties: {b: {type: string}}}", count)), "\n")
		},
		"properties that name a chain that ends in additionalProperties": func(count int) (string, string) {
			return properties(count, ref("C", 0)), strings.Join(append(each(count, func(i int) string { return fmt.Sprintf("C%d: {allOf: [%s]}", i, ref("C", i+1)) }),
				fmt.Sprintf("C%d: {additionalProperties: true, readOnly: true}", count)), "\n")
		},
		"properties that name a wide anyOf": func(count int) (string, string) {
			return properties(count, ref("Big", 0)), `Big0: {anyOf: [` + strings.Join(each(count, func(i int) string { return fmt.Sprintf("{maxLength: %d}", i+1) }), ", ") + `]}`
		},
		"properties that name each schema of a chain": func(count int) (string, string) {
			return `{required: [p0], properties: {` + strings.Join(each(count, func(i int) string { return fmt.Sprintf("p%d: %s", i, ref("C", i)) }), ", ") + `}}`,
				strings.Join(append(each(count, func(i int) string { return fmt.Sprintf("C%d: {allOf: [%s]}", i, ref("C", i+1)) }),
					fmt.Sprintf("C%d: {required: [b], properties: {b: {type: string}}}", count)), "\n")
		},
		"a chain of subtypes": func(count int) (string, string) {
			return ref("B", 0), base + "\n" + strings.Join(each(count, func(i int) string { return fmt.Sprintf("B%d: {allOf: [%s, {required: [id]}]}", i+1, ref("B", i)) }), "\n")
		},
		"a chain of subtypes with properties": func(count int) (string, string) {
			return ref("B", 0), base + "\n" + strings.Join(each(count, func(i int) string {
				return fmt.Sprintf("B%d: {allOf: [%s, {required: [id], properties: {x%d: {}}}]}", i+1, ref("B", i), i+1)
			}), "\n")
		},
	} {
		cost := func(version string, count int) float64 {
			schema, more := shape(count)
			doc := newRefDoc(parseCase(t, versionDoc(version, schema, more, "sent")))
			var before, after runtime.MemStats
			runtime.ReadMemStats(&before)
			doc.unsentRequired()
			doc.unreceivedRequired()
			runtime.ReadMemStats(&after)
			return float64(after.TotalAlloc - before.TotalAlloc)
		}
		for _, version := range []string{"3.0.3", "3.1.0"} {
			assert.Less(t, cost(version, 1600)/cost(version, 400), 8.0, "%s at %s", name, version)
		}
	}
}

// The subtypes of a base are found for one that is asked about.
func TestSubtypesAreFoundWhereABaseIsUsed(t *testing.T) {
	doc := newRefDoc(parseCase(t, versionDoc("3.0.3", `{$ref: "REF/B0"}`, `B0: {type: object, discriminator: {propertyName: k}, properties: {k: {type: string}, id: {readOnly: true}}}
B1: {allOf: [{$ref: "REF/B0"}, {required: [id]}]}
B2: {allOf: [{$ref: "REF/B1"}, {required: [id]}]}
B3: {allOf: [{$ref: "REF/B2"}, {required: [id]}]}`, "sent")))
	pairs := readApplied(doc.unsentRequired().uses, maxAppliedPairs)
	assert.Contains(t, pairs.extensions, "B0")
	assert.NotContains(t, pairs.extensions, "B1")
	assert.NotContains(t, pairs.extensions, "B2")
}

// The schemas with a reference that is not followed are read once for the names they
// may call readOnly, and not again for each required entry.
func TestDiffRequiredBesideUnfollowedRefsCostGrowsWithTheDocument(t *testing.T) {
	cost := func(count int) float64 {
		required, properties, more := make([]string, count), make([]string, count), make([]string, count)
		for i := range count {
			required[i] = fmt.Sprintf("p%d", i)
			properties[i] = fmt.Sprintf("p%d: {readOnly: true}", i)
			more[i] = fmt.Sprintf(`L%d: {allOf: [{$ref: "other.yaml#/X"}]}`, i)
		}
		schema, others := `{required: [`+strings.Join(required, ", ")+`]}`, `R: {properties: {`+strings.Join(properties, ", ")+"}}\n"+strings.Join(more, "\n")
		source, target := parseCase(t, versionDoc("3.0.3", schema, others, "sent")), parseCase(t, versionDoc("3.1.0", schema, others, "sent"))
		d := New()
		d.Mode = ModeBreaking
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		_, err := d.DiffParsed(source, target)
		runtime.ReadMemStats(&after)
		require.NoError(t, err)
		return float64(after.TotalAlloc - before.TotalAlloc)
	}
	assert.Less(t, cost(800)/cost(200), 8.0)
}

// A schema written in place is no component, so no reference of another document leads
// back to it, and what stands beside one says nothing of its entries.
func TestDiffRequiredWrittenInPlaceBesideUnfollowedRefs(t *testing.T) {
	doc := func(version string) string {
		return `
openapi: ` + version + `
info: {title: T, version: "1"}
paths:
  /a:
    post:
      requestBody: {content: {application/json: {schema: {required: [id]}}}}
      responses: {"204": {description: ok}}
components:
  schemas:
    H: {allOf: [{$ref: "other.yaml#/X"}, {properties: {id: {readOnly: true}}}]}
`
	}
	for _, change := range diffCaseSpecs(t, doc("3.0.3"), doc("3.1.0")).Changes {
		assert.NotContains(t, change.Path, "requestBody")
	}
}

// Components can include each other, one that extends a base can include them, and a base
// can be one of them.
func TestDiffSubtypeOfComponentsThatIncludeEachOther(t *testing.T) {
	// Without an end to the cycle this would fill the stack, which ends the process.
	defer debug.SetMaxStack(debug.SetMaxStack(16 << 20))
	const cyclicBase = `Base: {discriminator: {propertyName: k}, properties: {k: {type: string}}, allOf: [{$ref: "REF/X"}]}
X: {allOf: [{$ref: "REF/Base"}, {$ref: "REF/Y"}]}
Y: {allOf: [{$ref: "REF/X"}]}
Root: {allOf: [{$ref: "REF/Base"}, {properties: {k: {}}}]}`
	doc := newRefDoc(parseCase(t, versionDoc("3.0.3", `{$ref: "REF/Root"}`, cyclicBase, "sent")))
	assert.False(t, newUseWalk(&doc).addsProperty("Root"), "it defines what its base does")
	base := func(more string) string {
		return `Base: {discriminator: {propertyName: k}, properties: {k: {type: string}` + more + `}, additionalProperties: true}
Root: {allOf: [{$ref: "REF/Base"}, {$ref: "REF/X"}, {properties: {k: {}}}]}
X: {allOf: [{$ref: "REF/Y"}]}
Y: {allOf: [{$ref: "REF/X"}]}`
	}
	assert.Equal(t, []string{"error added document.components.schemas.Base.properties.z"},
		gradedSummaries(diffCaseSpecs(t, versionDoc("3.0.3", `{$ref: "REF/Root"}`, base(""), "sent"), versionDoc("3.0.3", `{$ref: "REF/Root"}`, base(", z: {type: string}"), "sent"))))
}

// The schemas around a reference that is not followed are read for what they say of a
// property, through the components they include, which can include each other.
func TestDiffPropertyBesideUnfollowedRefInACycle(t *testing.T) {
	defer debug.SetMaxStack(debug.SetMaxStack(16 << 20))
	const loose = `L: {allOf: [{$ref: "other.yaml#/X"}, {$ref: "REF/M"}]}
M: {title: t, allOf: [{$ref: "REF/L"}]}`
	const with, without = `{properties: {a: {}, b: {type: string}}}`, `{properties: {a: {}}}`
	assert.Equal(t, []string{"info added S.properties.b"}, schemaChanges(t, "3.1.0", "3.1.0", without, with, loose, "sent"))
	// One that says nothing of it takes nothing from another that does.
	says := strings.Replace(loose, "title: t", "required: [b]", 1) + `
N: {allOf: [{$ref: "other.yaml#/Y"}]}`
	for range 50 {
		require.Equal(t, []string{"error added S.properties.b"}, schemaChanges(t, "3.1.0", "3.1.0", without, with, says, "sent"))
	}
}

// A document built in Go can hold a schema that is one of its own properties.
func TestUnsentNamesOfSchemaInItself(t *testing.T) {
	defer debug.SetMaxStack(debug.SetMaxStack(16 << 20))
	schema := &parser.Schema{Required: []string{"id"}, Properties: map[string]*parser.Schema{"id": {ReadOnly: true}}}
	schema.Properties["next"] = schema
	doc := newRefDoc(parser.ParseResult{OASVersion: parser.OASVersion303, Document: &parser.OAS3Document{OASVersion: parser.OASVersion303,
		Paths: parser.Paths{}, Components: &parser.Components{Schemas: map[string]*parser.Schema{"S": schema}}}})
	unsent := doc.unsentRequired()
	assert.Equal(t, map[string]bool{"id": true}, unsent.names)
	assert.Equal(t, isUnsent, unsent.of(schema, "id", maxAppliedPairs))
}

// A property that one pattern matches is not left over, whether or not another pattern
// can be read.
func TestDiffPropertyMatchedBesideUnreadPattern(t *testing.T) {
	const closed = `additionalProperties: false, patternProperties: {"^a": {}, "^[xy]": {}}`
	for range 50 {
		require.Equal(t, []string{"info added S.properties.ab"}, schemaChanges(t, "3.1.0", "3.1.0", `{`+closed+`}`, `{`+closed+`, properties: {ab: {type: string}}}`, "", "received"))
	}
}

// A $ref can lead back to itself, and what is written beside one adds to its target from
// OAS 3.1.
func TestReadOrWriteOnlyThroughRefs(t *testing.T) {
	const more = `P: {$ref: "REF/Q"}
Q: {$ref: "REF/P"}
W: {writeOnly: true}`
	for version, want := range map[string]bool{"3.0.3": false, "3.1.0": true} {
		doc := newRefDoc(parseCase(t, versionDoc(version, `{properties: {p: {$ref: "REF/P"}, w: {$ref: "REF/W", readOnly: true}}}`, more, "sent")))
		readOnly, writeOnly := doc.readOrWriteOnly(doc.schemas["S"].Properties["p"])
		assert.False(t, readOnly || writeOnly)
		readOnly, writeOnly = doc.readOrWriteOnly(doc.schemas["S"].Properties["w"])
		assert.Equal(t, want, readOnly)
		assert.True(t, writeOnly)
	}
}

// A component that includes another and extends a base adds nothing where the base holds
// what it defines, unless it says something of names it does not list.
func TestAddsProperty(t *testing.T) {
	doc := newRefDoc(parseCase(t, versionDoc("3.1.0", `{$ref: "REF/Base"}`, `Base: {discriminator: {propertyName: k}, allOf: [{$ref: "REF/X"}, {properties: {k: {type: string}}}]}
X: {properties: {z: {type: string}}}
Same: {allOf: [{$ref: "REF/Base"}, {$ref: "REF/X"}]}
More: {allOf: [{$ref: "REF/Base"}, {properties: {k: {}, y: {}}}]}
Pattern: {allOf: [{$ref: "REF/Base"}, {properties: {k: {}}, patternProperties: {^x: {type: string}}}]}`, "sent")))
	w := newUseWalk(&doc)
	assert.False(t, w.addsProperty("Same"))
	assert.True(t, w.addsProperty("More"))
	assert.True(t, w.addsProperty("Pattern"))
}

// What two walks of one document found is taken together, whichever found it.
func TestBesideUsesAdd(t *testing.T) {
	one, two, both := componentKey{schemaComponent, "One"}, componentKey{schemaComponent, "Two"}, componentKey{schemaComponent, "Both"}
	a, b := place{whole: &parser.Schema{Title: "a"}}, place{whole: &parser.Schema{Title: "b"}}
	places := func(key componentKey, p place) map[componentKey]map[place]bool {
		return map[componentKey]map[place]bool{key: {p: true}, both: {p: true}}
	}
	held := func(key componentKey, name string) map[componentKey]map[string]bool {
		return map[componentKey]map[string]bool{key: {name: true}, both: {name: true}}
	}
	uses := besideUses{places: places(one, a), loose: map[*parser.Schema]bool{a.whole: true}}
	uses.add(besideUses{places: places(two, b), heldBy: held(one, "A"), loose: map[*parser.Schema]bool{b.whole: true}})
	uses.add(besideUses{heldBy: held(two, "B")})
	assert.Equal(t, besideUses{
		places: map[componentKey]map[place]bool{one: {a: true}, two: {b: true}, both: {a: true, b: true}},
		heldBy: map[componentKey]map[string]bool{one: {"A": true}, two: {"B": true}, both: {"A": true, "B": true}},
		loose:  map[*parser.Schema]bool{a.whole: true, b.whole: true},
	}, uses)
}

// A blank entry of a map or a list says nothing, wherever what a document uses is read.
func TestUsesOfBlankEntries(t *testing.T) {
	doc := func(minLength string) string {
		return `
openapi: 3.0.3
info: {title: T, version: "1"}
paths:
  /blank:
  /a:
    post:
      parameters: [{$ref: "#/components/parameters/P"}]
      requestBody: {content: {application/json: {schema: {$ref: "#/components/schemas/S"}}}}
      responses: {"204": {description: ok}}
components:
  parameters:
    P:
  schemas:
    S:
      required: [id]
      properties: {id: {type: string, readOnly: true}, blank: }
      oneOf: [{type: string, minLength: ` + minLength + `}, null]
`
	}
	d := New()
	d.Mode = ModeBreaking
	source, err := parser.New().ParseBytes([]byte(doc("1")))
	require.NoError(t, err)
	target, err := parser.New().ParseBytes([]byte(doc("2")))
	require.NoError(t, err)
	result, err := d.DiffParsed(*source, *target)
	require.NoError(t, err)
	assert.Equal(t, []string{"error modified document.components.schemas.S.oneOf[0].minLength"}, gradedSummaries(result))
}

// A schema that applies a component beside a readOnly takes the component's required entry
// out of effect wherever that schema is written, though no operation leads to it.
func TestDiffReadOnlyBesideComponentInEveryKindOfComponent(t *testing.T) {
	const wrap = `{allOf: [{$ref: "#/components/schemas/S"}, {properties: {id: {readOnly: true}}}]}`
	const content = `{content: {application/json: {schema: ` + wrap + `}}}`
	const item = `{post: {requestBody: ` + content + `, responses: {"204": {description: ok}}}}`
	for kind, component := range map[string]string{
		"schemas":       wrap,
		"parameters":    `{name: p, in: query, schema: ` + wrap + `}`,
		"requestBodies": content,
		"responses":     `{description: ok, content: {application/json: {schema: ` + wrap + `}}}`,
		"headers":       `{schema: ` + wrap + `}`,
		"callbacks":     `{"{$request.body#/url}": ` + item + `}`,
		"pathItems":     item,
		"mediaTypes":    `{schema: ` + wrap + `}`,
	} {
		doc := func(version string) string {
			more := "    S: {type: object, required: [id]}\n"
			if kind == "schemas" {
				more += "    R: " + component + "\n"
			} else {
				more += "  " + kind + ":\n    R: " + component + "\n"
			}
			return `
openapi: ` + version + `
info: {title: T, version: "1"}
paths:
  /send:
    post:
      requestBody: {content: {application/json: {schema: {$ref: "#/components/schemas/S"}}}}
      responses: {"204": {description: ok}}
components:
  schemas:
` + more
		}
		assert.Contains(t, gradedSummaries(diffCaseSpecs(t, doc("3.0.3"), doc("3.1.0"))), "error modified document.components.schemas.S.required[id]", kind)
	}
}

// A schema that names no property takes none from the unevaluatedProperties that called it
// readOnly.
func TestDiffReadOnlyRuleReplacedBesideAllOfThatNamesNothing(t *testing.T) {
	for _, version := range []string{"3.1.0", "3.2.0"} {
		for entry, want := range map[string]string{`{title: t}`: "info", `{properties: {id: {type: string}}}`: "error"} {
			schema := `{allOf: [` + entry + `], unevaluatedProperties: {readOnly: true}`
			assert.Equal(t, []string{want + " added S.additionalProperties"},
				schemaChanges(t, version, version, schema+`}`, schema+`, additionalProperties: {readOnly: true}}`, "", "sent"), "%s at %s", entry, version)
		}
	}
}

// A required entry comes into effect where the property is defined as writeOnly too, though
// another schema said before that it is readOnly.
func TestDiffRequiredOfPropertyDefinedAsReadAndWriteOnly(t *testing.T) {
	for _, version := range []string{"2.0", "3.0.3"} {
		assert.Contains(t, schemaChanges(t, version, version, `{required: [id], allOf: [{properties: {id: {readOnly: true}}}]}`,
			`{required: [id], properties: {id: {readOnly: true, writeOnly: true}}, allOf: [{properties: {id: {readOnly: true}}}]}`, "", "sent"),
			"error modified S.required[id]", version)
	}
}

// Two schemas can say readOnly and writeOnly of one property. It is both then, and its
// required entry holds either way.
func TestDiffRequiredOfPropertyThatIsBothByTwoSchemas(t *testing.T) {
	const entries = `{required: [a], properties: {a: {allOf: [{$ref: "REF/V"}, {writeOnly: true}]}}}`
	const twice = `{allOf: [{required: [a], properties: {a: {type: string, readOnly: true}}}, {properties: {a: {type: string%s}}}]}`
	const twiceOptional = `{allOf: [{properties: {a: {type: string, readOnly: true}}}, {properties: {a: {type: string, writeOnly: true}}}]}`
	readOnly, both := fmt.Sprintf(twice, ""), fmt.Sprintf(twice, ", writeOnly: true")
	change := func(changes []string, path string) string {
		var found []string
		for _, line := range changes {
			if severity, ok := strings.CutSuffix(line, path); ok {
				found = append(found, severity)
			}
		}
		return strings.Join(found, ", ")
	}
	for _, version := range []string{"2.0", "3.0.3", "3.1.0", "3.2.0"} {
		older := version == "2.0" || version == "3.0.3"
		entry := func(source, target, use string) string {
			return change(schemaChanges(t, version, version, source, target, "", use), " S.allOf[0].required[a]")
		}
		inOlder := func(want string) string {
			if older {
				return want
			}
			return ""
		}
		assert.Equal(t, inOlder("error modified"), entry(readOnly, both, "sent"), version)
		assert.Equal(t, inOlder("info modified"), entry(both, readOnly, "sent"), version)
		assert.Empty(t, entry(readOnly, both, "received"), version)
		assert.Empty(t, entry(both, readOnly, "received"), version)
		// An entry that comes or goes holds for a request, and for a response.
		assert.Equal(t, "error added", entry(twiceOptional, both, "sent"), version)
		assert.Equal(t, "error removed", entry(both, twiceOptional, "received"), version)

		v := func(schema, use string) string {
			return change(gradedSummaries(diffCaseSpecs(t, versionDoc(version, entries, `V: {type: string, readOnly: true}`, use), versionDoc(version, entries, `V: `+schema, use))),
				" "+schemasPath(version)+"S.required[a]")
		}
		assert.Empty(t, v(`{type: string}`, "sent"), version)
		assert.Equal(t, "error modified", v(`{type: string}`, "received"), version)
	}

	// A property that is both is sent and received, so what is asked of it is too.
	for _, says := range []string{`readOnly: true, allOf: [{writeOnly: true}]`, `writeOnly: true, allOf: [{readOnly: true}]`} {
		source, target := `{properties: {a: {`+says+`, enum: [x, y]}}}`, `{properties: {a: {`+says+`, enum: [x]}}}`
		assert.Equal(t, []string{"error removed S.properties.a.enum"}, schemaChanges(t, "3.0.3", "3.0.3", source, target, "", "sent"), says)
		assert.Equal(t, []string{"error added S.properties.a.enum"}, schemaChanges(t, "3.0.3", "3.0.3", target, source, "", "received"), says)
	}
}

// From OAS 3.1 a request can be refused for a value that a schema for properties or elements
// without a name calls readOnly. One that had a definition of its own comes under that schema
// where the definition goes.
func TestDiffReadOnlyRuleTakesOver(t *testing.T) {
	const plain, said = `{type: string}`, `{type: string, readOnly: true}`
	for _, tt := range []struct {
		name, source, target, more, change string
		// sent and received are the grades in a request and in a response.
		sent, received string
	}{
		{"a property beside additionalProperties", `{properties: {a: ` + plain + `}, additionalProperties: ` + said + `}`, `{additionalProperties: ` + said + `}`, "", "removed S.properties.a", "error", "warning"},
		{"a property beside a new additionalProperties", `{properties: {a: ` + plain + `}}`, `{additionalProperties: ` + said + `}`, "", "removed S.properties.a", "error", "warning"},
		{"a property that a pattern may match", `{properties: {a: ` + plain + `}, patternProperties: {"^x.": ` + plain + `}, additionalProperties: ` + said + `}`, `{patternProperties: {"^x.": ` + plain + `}, additionalProperties: ` + said + `}`, "", "removed S.properties.a", "error", "warning"},
		{"a property that a pattern matches", `{properties: {a: ` + plain + `}, patternProperties: {"^a": ` + plain + `}, additionalProperties: ` + said + `}`, `{patternProperties: {"^a": ` + plain + `}, additionalProperties: ` + said + `}`, "", "removed S.properties.a", "warning", "warning"},
		{"a readOnly property", `{properties: {a: ` + said + `}, additionalProperties: ` + said + `}`, `{additionalProperties: ` + said + `}`, "", "removed S.properties.a", "warning", "warning"},
		{"a property that accepts nothing", `{properties: {a: false}, additionalProperties: {readOnly: true}}`, `{additionalProperties: {readOnly: true}}`, "", "removed S.properties.a", "warning", "error"},
		{"a property beside a rule that accepts anything", `{properties: {a: {}}, additionalProperties: {readOnly: true}}`, `{additionalProperties: {readOnly: true}}`, "", "removed S.properties.a", "error", "warning"},
		{"a property beside unevaluatedProperties", `{properties: {a: {}}, unevaluatedProperties: {readOnly: true}}`, `{unevaluatedProperties: {readOnly: true}}`, "", "removed S.properties.a", "error", "warning"},
		{"a property of an entry beside unevaluatedProperties", `{allOf: [{properties: {a: {}}}], unevaluatedProperties: {readOnly: true}}`, `{allOf: [{properties: {}}], unevaluatedProperties: {readOnly: true}}`, "", "removed S.allOf[0].properties.a", "error", "warning"},
		{"an entry beside unevaluatedProperties", `{allOf: [{properties: {a: {}}}, {title: t}], unevaluatedProperties: {readOnly: true}}`, `{allOf: [{title: t}], unevaluatedProperties: {readOnly: true}}`, "", "removed S.allOf[1]", "info", "info"},
		{"the entry beside unevaluatedProperties", `{allOf: [{properties: {a: {}}}], unevaluatedProperties: {readOnly: true}}`, `{unevaluatedProperties: {readOnly: true}}`, "", "removed S.allOf[0]", "error", "error"},
		{"an entry that names nothing", `{allOf: [{minProperties: 1}], unevaluatedProperties: {readOnly: true}}`, `{unevaluatedProperties: {readOnly: true}}`, "", "removed S.allOf[0]", "info", "error"},
		{"a pattern beside additionalProperties", `{patternProperties: {"^a": ` + plain + `}, additionalProperties: ` + said + `}`, `{additionalProperties: ` + said + `}`, "", "removed S.patternProperties.^a", "error", "warning"},
		{"a readOnly pattern", `{patternProperties: {"^a": ` + said + `}, additionalProperties: ` + said + `}`, `{additionalProperties: ` + said + `}`, "", "removed S.patternProperties.^a", "warning", "warning"},
		{"additionalProperties beside unevaluatedProperties", `{additionalProperties: ` + plain + `, unevaluatedProperties: ` + said + `}`, `{unevaluatedProperties: ` + said + `}`, "", "removed S.additionalProperties", "error", "error"},
		{"additionalProperties: true beside unevaluatedProperties", `{additionalProperties: true, unevaluatedProperties: {readOnly: true}}`, `{unevaluatedProperties: {readOnly: true}}`, "", "removed S.additionalProperties", "error", "warning"},
		{"readOnly additionalProperties", `{additionalProperties: {readOnly: true}, unevaluatedProperties: {readOnly: true}}`, `{unevaluatedProperties: {readOnly: true}}`, "", "removed S.additionalProperties", "warning", "warning"},
		{"prefixItems beside items", `{prefixItems: [` + plain + `], items: ` + said + `}`, `{items: ` + said + `}`, "", "removed S.prefixItems", "error", "warning"},
		{"a prefixItems entry beside items", `{prefixItems: [` + plain + `, ` + plain + `], items: ` + said + `}`, `{prefixItems: [` + plain + `], items: ` + said + `}`, "", "removed S.prefixItems[1]", "error", "warning"},
		{"a readOnly prefixItems entry", `{prefixItems: [` + said + `], items: ` + said + `}`, `{items: ` + said + `}`, "", "removed S.prefixItems", "warning", "warning"},
		{"items beside unevaluatedItems", `{items: {}, unevaluatedItems: {readOnly: true}}`, `{unevaluatedItems: {readOnly: true}}`, "", "removed S.items", "error", "warning"},
		{"a contains beside unevaluatedItems", `{contains: {type: string}, unevaluatedItems: {readOnly: true}}`, `{unevaluatedItems: {readOnly: true}}`, "", "removed S.contains", "error", "error"},
		{"a property beside a rule that is not readOnly", `{properties: {a: {}}, unevaluatedProperties: true}`, `{unevaluatedProperties: true}`, "", "removed S.properties.a", "warning", "warning"},
	} {
		for _, version := range []string{"3.1.0", "3.2.0"} {
			graded := func(uses ...string) []string {
				return schemaChanges(t, version, version, tt.source, tt.target, tt.more, uses...)
			}
			assert.Contains(t, graded("sent"), tt.sent+" "+tt.change, "%s at %s", tt.name, version)
			assert.Contains(t, graded("received"), tt.received+" "+tt.change, "%s at %s in a response", tt.name, version)
			both := graver(severityNamed(t, tt.sent), severityNamed(t, tt.received)).String()
			assert.Contains(t, graded("sent", "received"), both+" "+tt.change, "%s at %s, used both ways", tt.name, version)
		}
	}

	// Before OAS 3.1 the schema for other properties says nothing by its readOnly.
	const source, target = `{properties: {a: ` + plain + `}, additionalProperties: ` + said + `}`, `{additionalProperties: ` + said + `}`
	for _, version := range []string{"2.0", "3.0.3"} {
		assert.Equal(t, []string{"warning removed S.properties.a"}, schemaChanges(t, version, version, source, target, "", "sent"), version)
	}
	assert.Contains(t, schemaChanges(t, "3.1.0", "3.0.3", source, target, "", "sent"), "warning removed S.properties.a")
	assert.Contains(t, schemaChanges(t, "3.0.3", "3.1.0", source, target, "", "sent"), "error removed S.properties.a")

	// The schema can stand around a use of the component that loses the property. One that comes
	// there loses nothing.
	const around = `{allOf: [{$ref: "REF/B"}], unevaluatedProperties: {readOnly: true}}`
	const defined, open = `B: {properties: {a: {}, b: {}}}`, `B: {properties: {b: {}}}`
	graded := func(from, to string, uses ...string) []string {
		return gradedSummaries(diffCaseSpecs(t, versionDoc("3.1.0", around, from, uses...), versionDoc("3.1.0", around, to, uses...)))
	}
	assert.Equal(t, []string{"error removed document.components.schemas.B.properties.a"}, graded(defined, open, "sent"))
	assert.Equal(t, []string{"warning removed document.components.schemas.B.properties.a"}, graded(defined, open, "received"))
	assert.Equal(t, []string{"info added document.components.schemas.B.properties.a"}, graded(open, defined, "sent", "received"))

	// It takes nothing from what comes, and nothing from a response.
	const holder = `{allOf: [%s], unevaluatedProperties: {readOnly: true}}`
	const two = "C: {properties: {b: {}}}\nD: {properties: {a: {}, b: {}}}"
	assert.ElementsMatch(t, []string{"info added S.allOf[0].properties.a", "info modified S.allOf[0].$ref"},
		schemaChanges(t, "3.1.0", "3.1.0", fmt.Sprintf(holder, `{$ref: "REF/C"}`), fmt.Sprintf(holder, `{$ref: "REF/D"}`), two, "received"))
	assert.Equal(t, []string{"info added S.allOf[1]"}, schemaChanges(t, "3.1.0", "3.1.0", fmt.Sprintf(holder, `{title: t}`), fmt.Sprintf(holder, `{title: t}, {properties: {a: {}}}`), "", "received"))
	assert.Equal(t, []string{"warning added S.if"}, schemaChanges(t, "3.1.0", "3.1.0", `{unevaluatedProperties: {readOnly: true}}`, `{if: {properties: {a: {}}}, unevaluatedProperties: {readOnly: true}}`, "", "sent"))
	for _, change := range schemaChanges(t, "2.0", "3.1.0", `{items: [`+plain+`], additionalItems: `+said+`}`, `{prefixItems: [`+plain+`], items: `+plain+`}`, "", "sent") {
		assert.NotContains(t, change, "error")
	}
}

// What is written beside the $ref of a property, or in an entry of its schema, tells whether
// its required entry held before.
func TestDiffRequiredOfPropertySaidBesideItsRef(t *testing.T) {
	const more = "V: {type: string}"
	for _, version := range []string{"3.1.0", "3.2.0"} {
		assert.Equal(t, []string{"info removed S.required[a]"}, schemaChanges(t, version, version, `{required: [a], properties: {a: {$ref: "REF/V", writeOnly: true}}}`,
			`{properties: {a: {$ref: "REF/V", writeOnly: true}}}`, more, "received"), version)
	}
	assert.Equal(t, []string{"error removed S.required[a]"}, schemaChanges(t, "3.0.3", "3.0.3", `{required: [a], properties: {a: {$ref: "REF/V", writeOnly: true}}}`,
		`{properties: {a: {$ref: "REF/V", writeOnly: true}}}`, more, "received"))

	// A component that becomes writeOnly is reported there, and not at each entry for it.
	const named = `{required: [a], properties: {a: {$ref: "REF/V"}}}`
	for _, version := range []string{"2.0", "3.0.3", "3.1.0", "3.2.0"} {
		assert.Equal(t, []string{"error modified " + schemasPath(version) + "V.writeOnly"},
			gradedSummaries(diffCaseSpecs(t, versionDoc(version, named, more, "received"), versionDoc(version, named, "V: {type: string, writeOnly: true}", "received"))), version)
	}

	// The property is readOnly in an entry now, which 3.0 reads where 3.1 did not.
	assert.ElementsMatch(t, []string{"warning modified S.properties.a.readOnly", "error modified S.properties.a", "info modified S.required[a]", "error added S.properties.a.anyOf[0]"},
		schemaChanges(t, "3.1.0", "3.0.3", `{required: [a], properties: {a: {type: string, readOnly: true}}}`, `{required: [a], properties: {a: {type: string, anyOf: [{readOnly: true}]}}}`, "", "sent"))

	// A property whose $ref is not followed is graded as one that is sent and received. Its
	// entry says what is not worked out.
	const with, without = `{required: [a], properties: {b: {}, a: {$ref: "other.yaml#/X"}}}`, `{required: [a], properties: {b: {}}}`
	assert.ElementsMatch(t, []string{"warning removed S.properties.a", "error modified S.required[a]"}, schemaChanges(t, "3.0.3", "3.0.3", with, without, "", "sent"))
	assert.ElementsMatch(t, []string{"warning removed S.properties.a"}, schemaChanges(t, "3.1.0", "3.1.0", with, without, "", "sent"))
	assert.ElementsMatch(t, []string{"info added S.properties.a", "error modified S.required[a]"}, schemaChanges(t, "3.1.0", "3.1.0", without, with, "", "received"))

	// A reference that goes, where the property is writeOnly from now on.
	result := diffCaseSpecs(t, versionDoc("3.1.0", `{required: [a], allOf: [{$ref: "other.yaml#/X"}]}`, "", "received"), versionDoc("3.1.0", `{required: [a], allOf: [{properties: {a: {writeOnly: true}}}]}`, "", "received"))
	assert.True(t, slices.ContainsFunc(result.Changes, func(change Change) bool {
		return change.Message == `required field "a" may no longer hold for a response: the property is writeOnly now, and whether it was before is not worked out`
	}))
}

// A variant of a schema that calls a required property writeOnly, or readOnly, says nothing of the
// other uses of the schema.
func TestDiffRequiredOfPropertyThatAVariantAnnotates(t *testing.T) {
	const (
		plain     = `{type: object, required: [b], properties: {b: {type: string}}}`
		annotated = `{type: object, required: [b], properties: {b: {type: string}}, allOf: [{properties: {b: {type: string, %s: true}}}]}`
		variant   = `T: {allOf: [{$ref: "REF/%s"}, {properties: {b: {type: string, %s: true}}}]}`
		entry     = "error modified S.required[b]"
	)
	all := []string{"2.0", "3.0.3", "3.1.0", "3.2.0"}
	for _, tt := range []struct {
		name, use, what        string
		versions               []string
		source, target         string
		sourceMore, targetMore string
		noVariant              bool
		want                   []string
	}{
		{"writeOnly comes into the schema", "received", "writeOnly", all, plain, fmt.Sprintf(annotated, "writeOnly"), "", "", false,
			[]string{entry, "info added S.allOf[0]"}},
		{"readOnly goes from the schema", "sent", "readOnly", all[:2], fmt.Sprintf(annotated, "readOnly"), plain, "", "", false,
			[]string{entry, "info removed S.allOf[0]"}},
		{"the variant is applied at one use", "received", "writeOnly", all, `{allOf: [{$ref: "REF/U"}]}`, `{allOf: [{$ref: "REF/U"}, {$ref: "REF/T"}]}`,
			"U: " + plain + "\nV: {allOf: [{$ref: \"REF/U\"}]}", "U: " + plain + "\nV: {allOf: [{$ref: \"REF/U\"}]}", false,
			[]string{entry, "info added S.allOf[1]"}},
		{"the variant is applied beside a $ref", "received", "writeOnly", all[2:], `{$ref: "REF/U"}`, `{$ref: "REF/U", allOf: [{$ref: "REF/T"}]}`,
			"U: " + plain, "U: " + plain, false, []string{entry, "info added S.allOf[0]"}},
		{"it may come with a $ref that is not followed", "received", "writeOnly", all, plain,
			`{type: object, required: [b], properties: {b: {type: string}}, allOf: [{$ref: "other.yaml#/X"}]}`, "", "", false,
			[]string{entry, "info added S.allOf[0]"}},
		{"it comes with an entry of a new anyOf", "received", "writeOnly", all[1:], `{allOf: [` + plain + `]}`,
			`{allOf: [` + plain + `, {anyOf: [{properties: {b: {writeOnly: true}}}, {maxProperties: 3}]}]}`, "", "", false,
			[]string{entry, "info added S.allOf[1]"}},
		{"it held for the values of one entry of an anyOf", "received", "writeOnly", all[1:], `{allOf: [` + plain + `], anyOf: [{properties: {b: {writeOnly: true}}}, {maxProperties: 3}]}`,
			`{allOf: [` + plain + `, {properties: {b: {writeOnly: true}}}], anyOf: [{properties: {b: {writeOnly: true}}}, {maxProperties: 3}]}`, "", "", false,
			[]string{entry, "info added S.allOf[1]"}},
		// Where the schema has one use, what stands there applies to all of its values.
		{"writeOnly moves from the only use into the schema", "received", "writeOnly", all, `{allOf: [{$ref: "REF/U"}, {properties: {b: {writeOnly: true}}}]}`,
			`{allOf: [{$ref: "REF/U"}, {properties: {b: {writeOnly: true}}}]}`, "U: " + plain, "U: " + fmt.Sprintf(annotated, "writeOnly"), true,
			[]string{"info added U.allOf[0]"}},
		{"the only use calls the property readOnly", "received", "writeOnly", all, `{allOf: [{$ref: "REF/U"}, {properties: {b: {readOnly: true}}}]}`,
			`{allOf: [{$ref: "REF/U"}, {properties: {b: {readOnly: true}}}]}`, "U: " + plain + "\nW: {properties: {b: {writeOnly: true}}}",
			"U: " + fmt.Sprintf(annotated, "writeOnly") + "\nW: {properties: {b: {writeOnly: true}}}", true,
			[]string{"info added U.allOf[0]"}},
		// A schema that applies one which shows the change adds nothing to it.
		{"a use of a schema that changes", "received", "writeOnly", all, `{allOf: [{$ref: "REF/U"}, {maxProperties: 5}]}`, `{allOf: [{$ref: "REF/U"}, {maxProperties: 5}]}`,
			"U: " + plain, "U: " + fmt.Sprintf(annotated, "writeOnly"), false,
			[]string{"error modified U.required[b]", "info added U.allOf[0]"}},
	} {
		more := ""
		switch {
		case tt.noVariant:
		case tt.sourceMore == "":
			more = fmt.Sprintf(variant, "S", tt.what)
		default:
			more = fmt.Sprintf(variant, "U", tt.what)
		}
		for _, version := range tt.versions {
			source, target := versionDoc(version, tt.source, tt.sourceMore+"\n"+more, tt.use), versionDoc(version, tt.target, tt.targetMore+"\n"+more, tt.use)
			for range 5 {
				require.ElementsMatch(t, tt.want, schemaChangesOf(t, schemasPath(version), source, target), "%s, %s", tt.name, version)
			}
		}
	}

	// A property that is both is sent.
	assert.Contains(t, schemaChanges(t, "3.0.3", "3.0.3", fmt.Sprintf(annotated, "readOnly"),
		`{type: object, required: [b], properties: {b: {type: string}}, allOf: [{properties: {b: {type: string, readOnly: true}}}, {properties: {b: {type: string, writeOnly: true}}}]}`,
		fmt.Sprintf(variant, "S", "readOnly"), "sent"), entry)

	// From OAS 3.1 what stands beside the $ref applies.
	const beside, more = `{$ref: "REF/U", allOf: [{$ref: "REF/T"}]}`, "U: " + plain + `
T: {allOf: [{$ref: "REF/U"}, {properties: {b: {type: string, writeOnly: true}}}]}`
	assert.ElementsMatch(t, []string{entry, "info added S.allOf[0]"}, schemaChanges(t, "3.0.3", "3.1.0", beside, beside, more, "received"))
}

// A schema that applies one that is not followed may call the property writeOnly, which is not
// known, so an entry beside a $ref to it is not taken to hold for no response.
func TestDiffWriteOnlyDefinedBesideRequiredThatMayHold(t *testing.T) {
	const more = `V: {allOf: [{$ref: "o.yaml#/X"}], required: [b]}`
	assert.Contains(t, schemaChanges(t, "3.0.3", "3.1.0", `{$ref: "REF/V", required: [b]}`,
		`{$ref: "REF/V", required: [b], properties: {b: {type: string, writeOnly: true}}}`, more, "received"),
		"error added S.properties.b")
}

// Where both documents take a readOnly property out of a request, one that another component with
// a $ref that is not followed calls readOnly says nothing of the entry.
func TestDiffRequiredWhereAnotherDocumentMayAnnotateInOneVersion(t *testing.T) {
	const more = `L: {allOf: [{$ref: "o.yaml#/X"}], properties: {id: {readOnly: true}}}`
	for _, version := range []string{"2.0", "3.0.3"} {
		assert.Equal(t, []string{"error added S.properties.id"}, schemaChanges(t, version, version, `{type: object, required: [id]}`,
			`{type: object, required: [id], properties: {id: {type: string}}}`, more, "sent"), version)
	}
}
