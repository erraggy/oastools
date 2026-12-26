package differ

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// valuePlaces are the places that hold a parameter or a header, whose value VALUE
// describes by a schema or by content.
var valuePlaces = []struct {
	name, at, doc string
	// versions are the versions that have the place, and all of 3.x where that is empty.
	versions string
}{
	{"a query parameter", "document.paths./a.get.parameters[q:query]", `
paths:
  /a: {get: {parameters: [{name: q, in: query, VALUE}], responses: {"204": {description: ok}}}}`, ""},
	{"an ignored header parameter", "document.paths./a.get.parameters[Accept:header]", `
paths:
  /a: {get: {parameters: [{name: Accept, in: header, VALUE}], responses: {"204": {description: ok}}}}`, ""},
	{"a response header", "document.paths./a.get.responses[200].headers.H", `
paths:
  /a: {get: {responses: {"200": {description: ok, headers: {H: {VALUE}}}}}}`, ""},
	{"a reusable parameter", "document.components.parameters.P", `
paths:
  /a: {get: {parameters: [{$ref: "#/components/parameters/P"}], responses: {"204": {description: ok}}}}
components: {parameters: {P: {name: q, in: query, VALUE}}}`, ""},
	{"a reusable header", "document.components.headers.H", `
paths:
  /a: {get: {responses: {"200": {description: ok, headers: {H: {$ref: "#/components/headers/H"}}}}}}
components: {headers: {H: {VALUE}}}`, ""},
	{"a parameter of a webhook", "document.webhooks.w.get.parameters[q:query]", `
webhooks:
  w: {get: {parameters: [{name: q, in: query, VALUE}], responses: {"204": {description: ok}}}}`, "3.1.0 3.2.0"},
}

func valueDoc(version, doc, value string) string {
	return `
openapi: ` + version + `
info: {title: T, version: "1"}` + strings.ReplaceAll(doc, "VALUE", value) + "\n"
}

// A parameter or a header describes its value by a schema or by content, and what changes
// inside the one is graded as inside the other.
func TestDiffContentOfValueAsItsSchema(t *testing.T) {
	const readOnly, required = `{type: object, properties: {b: {type: integer, readOnly: true}}}`, `{type: object, required: [b], properties: {b: {type: integer, readOnly: true}}}`
	const within, any3 = "3.0.3-3.0.3 3.1.0-3.1.0 3.2.0-3.2.0", "3.0.3-3.0.3 3.1.0-3.1.0 3.2.0-3.2.0 3.0.3-3.1.0 3.0.3-3.2.0 3.1.0-3.0.3 3.2.0-3.0.3"
	for _, tt := range []struct{ name, source, target, versions string }{
		{"another type", `{type: string}`, `{type: integer}`, any3},
		{"an enum value added", `{enum: [a]}`, `{enum: [a, b]}`, within},
		{"an enum value removed", `{enum: [a, b]}`, `{enum: [a]}`, within},
		{"a readOnly property where the version is lowered", readOnly, readOnly, "3.1.0-3.0.3 3.2.0-3.0.3"},
		{"a required readOnly property where the version is raised", required, required, "3.0.3-3.1.0 3.0.3-3.2.0"},
		{"readOnly added", `{type: object, properties: {b: {type: integer}}}`, readOnly, any3},
		{"readOnly removed", readOnly, `{type: object, properties: {b: {type: integer}}}`, any3},
		{"a readOnly property that leaves while its entry stays", required, `{type: object, required: [b], properties: {}}`, any3},
	} {
		for _, place := range valuePlaces {
			for pair := range strings.FieldsSeq(tt.versions) {
				from, to, _ := strings.Cut(pair, "-")
				if place.versions != "" && (!strings.Contains(place.versions, from) || !strings.Contains(place.versions, to)) {
					continue
				}
				changes := func(before, after string) (found []string) {
					for _, summary := range gradedSummaries(diffCaseSpecs(t, valueDoc(from, place.doc, before+tt.source+after), valueDoc(to, place.doc, before+tt.target+after))) {
						if strings.Contains(summary, place.at) {
							found = append(found, summary)
						}
					}
					return found
				}
				bySchema := changes(`schema: `, ``)
				if place.name == "a query parameter" { // a response has no rule for readOnly
					require.NotEmpty(t, bySchema, "%s, %s", tt.name, pair)
				}
				for i := range bySchema {
					bySchema[i] = strings.Replace(bySchema[i], place.at+".schema", place.at+".content.application/json.schema", 1)
				}
				assert.Equal(t, bySchema, changes(`content: {application/json: {schema: `, `}}`), "%s in %s, %s", tt.name, place.name, pair)
			}
		}
	}

	// A querystring parameter of OAS 3.2 is described by content alone.
	querystring := func(schema string) string {
		return valueDoc("3.2.0", `
paths:
  /a: {get: {parameters: [{name: q, in: querystring, VALUE}], responses: {"204": {description: ok}}}}`, `content: {application/x-www-form-urlencoded: {schema: `+schema+`}}`)
	}
	assert.Equal(t, []string{"error modified document.paths./a.get.parameters[q:querystring].content.application/x-www-form-urlencoded.schema.properties.b.readOnly"},
		gradedSummaries(diffCaseSpecs(t, querystring(`{type: object, properties: {b: {type: integer}}}`), querystring(readOnly))))
}

// The media type of a parameter or a header is how its value is written, so another one is
// read by nobody who was told the first.
func TestDiffMediaTypeOfValue(t *testing.T) {
	const components = `
components: {mediaTypes: {M: {schema: {type: string}}, N: {}}}`
	for _, place := range valuePlaces[:3] {
		category, breaks, comes, goes := CategoryParameter, "error", "error", "warning"
		switch place.name {
		case "an ignored header parameter":
			breaks, comes = "warning", "info"
		case "a response header":
			category, comes, goes = CategoryResponse, "info", "error"
		}
		at := " " + place.at + "."
		for _, tt := range []struct {
			name, source, target, more string
			want                       []string
		}{
			{"another media type", `content: {a/b: {schema: {type: string}}}`, `content: {a/c: {schema: {type: string}}}`, "", []string{breaks + " removed" + at + "content.a/b", "info added" + at + "content.a/c"}},
			{"another spelling of it", `content: {a/b: {schema: {type: string}}}`, `content: {A/B: {schema: {type: string}}}`, "", nil},
			{"a schema that comes", `content: {a/b: {}}`, `content: {a/b: {schema: {type: string}}}`, "", []string{comes + " added" + at + "content.a/b.schema"}},
			{"a schema that goes", `content: {a/b: {schema: {type: string}}}`, `content: {a/b: {}}`, "", []string{goes + " removed" + at + "content.a/b.schema"}},
			{"a $ref to what stood there", `content: {a/b: {schema: {type: string}}}`, `content: {a/b: {$ref: "#/components/mediaTypes/M"}}`, components, nil},
			{"a $ref to another media type", `content: {a/b: {$ref: "#/components/mediaTypes/M"}}`, `content: {a/b: {$ref: "#/components/mediaTypes/N"}}`, components, []string{goes + " modified" + at + "content.a/b.$ref", goes + " removed" + at + "content.a/b.schema"}},
			{"content for a schema", `schema: {type: string}`, `content: {a/b: {schema: {type: string}}}`, "", []string{breaks + " removed" + at + "schema"}},
		} {
			result := diffCaseSpecs(t, valueDoc("3.2.0", place.doc+tt.more, tt.source), valueDoc("3.2.0", place.doc+tt.more, tt.target))
			assert.ElementsMatch(t, tt.want, gradedSummaries(result), "%s in %s", tt.name, place.name)
			for _, change := range result.Changes {
				assert.Equal(t, category, change.Category, "%s in %s", tt.name, place.name)
			}
		}
	}
}
