package differ

import (
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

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
		// Before OAS 3.1 a keyword beside a $ref is ignored, so the property is an
		// ordinary one there.
		{"readOnly beside a $ref, which becomes required", `{type: object, properties: {id: {$ref: "REF/Id", readOnly: true}}}`,
			`{type: object, required: [id], properties: {id: {$ref: "REF/Id", readOnly: true}}}`, `Id: {type: string}`,
			"added S.required[id]", grades{breaks, info, breaks}, grades{breaks, info, breaks}},
		{"readOnly and an enum beside a $ref, which loses a value", `{type: object, properties: {id: {$ref: "REF/Id", readOnly: true, enum: [a, b]}}}`,
			`{type: object, properties: {id: {$ref: "REF/Id", readOnly: true, enum: [a]}}}`, `Id: {type: string}`,
			"removed S.properties.id.enum", grades{breaks, info, breaks}, grades{breaks, info, breaks}},

		// Under that name an open object takes, or can hold, anything before the
		// property is defined and after it is removed.
		{"a readOnly property added", `{properties: {a: {}}}`, `{properties: {a: {}, b: {readOnly: true}}}`, "",
			"added S.properties.b", grades{info, info, info}, grades{info, info, info}},
		{"a readOnly property added beside additionalProperties: true", `{additionalProperties: true, properties: {a: {}}}`,
			`{additionalProperties: true, properties: {a: {}, b: {readOnly: true}}}`, "",
			"added S.properties.b", grades{breaks, info, breaks}, grades{info, info, info}},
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
				if tt.name != "under a not" { // OAS 2.0 has no not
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
	}
}

// A required entry whose property one document defines and the other does not is graded
// with that property, once.
func TestDiffReadOnlyRequiredInBothOfOneSidedProperty(t *testing.T) {
	const with, without = `{type: object, required: [id], properties: {id: {type: string, readOnly: true}}}`, `{type: object, required: [id]}`
	assert.Equal(t, []string{"error removed document.components.schemas.S.properties.id"},
		gradedSummaries(diffCaseSpecs(t, versionDoc("3.0.3", with, "", "sent"), versionDoc("3.1.0", without, "", "sent"))))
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
