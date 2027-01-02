package validator

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/erraggy/oastools/parser"
)

func TestNullableFromOAS31IsWarnedAbout(t *testing.T) {
	const around = `; if a oneOf, not or if around it accepts null already, remove "nullable" instead`
	const head = `"nullable" has no meaning from OAS 3.1 on, so it does not admit null; `
	for _, tt := range []struct{ name, schema, advice string }{
		{"a type", `{type: string, nullable: true}`, `to admit null, make "type" a list and add "null" to it` + around},
		{"a list", `{type: [string, integer], nullable: true}`, `to admit null, add "null" to the "type" list` + around},
		{"an enum without null", `{type: string, enum: [a], nullable: true}`, `to admit null, make "type" a list and add "null" to it, and add null to "enum"` + around},
		{"an empty enum", `{type: string, enum: [], nullable: true}`, `to admit null, make "type" a list and add "null" to it, and add null to "enum"` + around},
		{"an enum with null", `{type: string, enum: [a, null], nullable: true}`, `to admit null, make "type" a list and add "null" to it` + around},
		{"a const", `{type: string, const: a, nullable: true}`, `to admit null, make "type" a list and add "null" to it, and remove "const", which refuses null` + around},
		{"an enum and a const beside an allOf", `{type: string, enum: [a], const: a, allOf: [{}], nullable: true}`, `to admit null, make "type" a list and add "null" to it, and add null to "enum", and remove "const", which refuses null; another keyword beside "type" may refuse null too` + around},
		{"a list beside an allOf", `{type: [string, integer], allOf: [{type: string}], nullable: true}`, `to admit null, add "null" to the "type" list; another keyword beside "type" may refuse null too` + around},
		{"a list with null beside an enum", `{type: [string, "null"], enum: [a], nullable: true}`, `"type" already names "null", so remove "nullable"`},
		{"a list with null", `{type: [string, "null"], nullable: true}`, `"type" already names "null", so remove "nullable"`},
		{"no type", `{allOf: [{type: string}], nullable: true}`, `where the schema's other keywords refuse null, move them into an "anyOf" beside {"type": "null"}` + around},
		{"false", `{type: string, nullable: false}`, ""},
		{"absent", `{type: string}`, ""},
	} {
		for _, version := range []string{"3.0.3", "3.1.0", "3.2.0"} {
			t.Run(tt.name+" at "+version, func(t *testing.T) {
				parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte("openapi: " + version +
					"\ninfo: {title: t, version: '1'}\npaths: {}\ncomponents: {schemas: {S: " + tt.schema + "}}")))
				require.NoError(t, err)
				result, err := New().ValidateParsed(*parsed)
				require.NoError(t, err)
				var found []ValidationError
				for _, w := range result.Warnings {
					if w.Field == "nullable" {
						found = append(found, w)
					}
				}
				if tt.advice == "" || version == "3.0.3" {
					assert.Empty(t, found)
					return
				}
				assert.True(t, result.Valid)
				require.Len(t, found, 1)
				assert.Equal(t, head+tt.advice, found[0].Message)
				assert.Equal(t, "components.schemas.S", found[0].Path)
				assert.Equal(t, true, found[0].Value)
				assert.Equal(t, "https://spec.openapis.org/oas/v"+version+".html#schema-object", found[0].SpecRef)
			})
		}
	}
}

// A schema in a place the specification says to ignore means nothing either way.
func TestNullableInAnIgnoredPlaceIsNotWarnedAbout(t *testing.T) {
	parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(`openapi: 3.1.0
info: {title: t, version: '1'}
paths: {}
components:
  parameters:
    Ignored: {name: Accept, in: header, schema: {type: string, nullable: true}}
    Read: {name: X-A, in: header, schema: {type: string, nullable: true}}
`)))
	require.NoError(t, err)
	result, err := New().ValidateParsed(*parsed)
	require.NoError(t, err)
	var paths []string
	for _, w := range result.Warnings {
		if w.Field == "nullable" {
			paths = append(paths, w.Path)
		}
	}
	assert.Equal(t, []string{"components.parameters.Read.schema"}, paths)
}
