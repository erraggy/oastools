package differ

import (
	"strings"
	"testing"

	"github.com/erraggy/oastools/parser"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Pins the ModeBreaking severities that the package docs, rules.go and
// docs/breaking-changes.md state, for components a client sends. Update them
// together with this table. TestDiffGradesByDirection covers the other direction.
func TestDocumentedDefaultSeverities(t *testing.T) {
	const base = `openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /a:
    get:
      responses: {"200": {description: ok}}
    put:
      requestBody:
        required: true
        content:
          application/xml: {schema: {type: string}}
      responses: {"200": {description: ok, headers: {X-Page: {schema: {type: integer}}}}}
    post:
      parameters:
        - {name: opt, in: query, schema: {type: string}}
      requestBody:
        content:
          application/json: {schema: {type: string}}
          text/plain: {schema: {type: string}}
      responses: {"200": {description: ok}}
  /send:
    post:
      requestBody:
        content:
          application/json:
            schema:
              anyOf:
                - {$ref: "#/components/schemas/N"}
                - {$ref: "#/components/schemas/S"}
                - {$ref: "#/components/schemas/U"}
                - {$ref: "#/components/schemas/O"}
                - {$ref: "#/components/schemas/R"}
      responses: {"200": {description: ok}}
components:
  schemas:
    N: {type: integer, maximum: 10}
    S: {type: string, minLength: 2}
    U: {type: string}
    O: {type: object, additionalProperties: true}
    R: {type: object, required: [p], properties: {p: {type: string}, q: {type: string}}}
`
	const swagger = `swagger: "2.0"
info: {title: t, version: "1"}
paths:
  /a:
    get:
      parameters:
        - {name: n, in: query, type: integer}
      responses:
        "200": {description: ok, headers: {H: {type: string}}}
`
	tests := []struct {
		name     string
		base     string // defaults to the OAS 3.0 document above
		old, new string
		message  string
		want     Severity
	}{
		{
			name: "removed endpoint",
			old: `paths:
  /a:`,
			new: `paths:
  /b:`,
			message: `endpoint "/a" removed`,
			want:    SeverityCritical,
		},
		{
			name: "removed operation",
			old: `    get:
      responses: {"200": {description: ok}}
`,
			new:     ``,
			message: "operation get removed",
			want:    SeverityError,
		},
		{
			name: "deprecated operation",
			old:  `    post:`,
			new: `    post:
      deprecated: true`,
			message: "deprecated changed",
			want:    SeverityWarning,
		},
		{
			name: "removed optional parameter",
			old: `      parameters:
        - {name: opt, in: query, schema: {type: string}}
`,
			new:     ``,
			message: `parameter "opt" in query removed`,
			want:    SeverityError,
		},
		{
			name: "removed request body",
			old: `      requestBody:
        content:
          application/json: {schema: {type: string}}
          text/plain: {schema: {type: string}}
`,
			new:     ``,
			message: "request body removed",
			want:    SeverityError,
		},
		{
			name:    "removed optional response header",
			old:     `, headers: {X-Page: {schema: {type: integer}}}`,
			new:     ``,
			message: `response header "X-Page" removed`,
			want:    SeverityError,
		},
		{
			name: "removed request media type",
			old: `          text/plain: {schema: {type: string}}
`,
			new:     ``,
			message: `request body media type "text/plain" removed`,
			want:    SeverityError,
		},
		{
			name:    "relaxed maximum",
			old:     `maximum: 10`,
			new:     `maximum: 11`,
			message: "maximum constraint changed",
			want:    SeverityWarning,
		},
		{
			name:    "raised minLength",
			old:     `minLength: 2`,
			new:     `minLength: 3`,
			message: "minLength constraint changed",
			want:    SeverityError,
		},
		{
			name:    "added nullable",
			old:     `U: {type: string}`,
			new:     `U: {type: string, nullable: true}`,
			message: "nullable changed",
			want:    SeverityWarning,
		},
		{
			name:    "closed additionalProperties",
			old:     `additionalProperties: true`,
			new:     `additionalProperties: false`,
			message: "additionalProperties changed",
			want:    SeverityError,
		},
		{
			name: "removed required request body",
			old: `      requestBody:
        required: true
        content:
          application/xml: {schema: {type: string}}
`,
			new:     ``,
			message: "request body removed",
			want:    SeverityError,
		},
		{
			name: "added error response",
			old: `    get:
      responses: {"200": {description: ok}}`,
			new: `    get:
      responses: {"200": {description: ok}, "400": {description: bad}}`,
			message: "response code 400 added",
			want:    SeverityWarning,
		},
		{
			name:    "removed required property",
			old:     `properties: {p: {type: string}, q: {type: string}}`,
			new:     `properties: {q: {type: string}}`,
			message: `property "p" removed`,
			want:    SeverityWarning,
		},
		{
			name:    "removed optional property",
			old:     `properties: {p: {type: string}, q: {type: string}}`,
			new:     `properties: {p: {type: string}}`,
			message: `property "q" removed`,
			want:    SeverityWarning,
		},
		{
			name:    "removed entry from required",
			old:     `required: [p], `,
			new:     ``,
			message: `required field "p" removed`,
			want:    SeverityInfo,
		},
		{
			name:    "2.0 parameter integer to number",
			base:    swagger,
			old:     `type: integer`,
			new:     `type: number`,
			message: "type changed",
			want:    SeverityWarning,
		},
		{
			name:    "2.0 response header type",
			base:    swagger,
			old:     `H: {type: string}`,
			new:     `H: {type: integer}`,
			message: "type changed",
			want:    SeverityError,
		},
		{
			name:    "lowered maximum",
			old:     `maximum: 10`,
			new:     `maximum: 9`,
			message: "maximum constraint changed",
			want:    SeverityError,
		},
		{
			name:    "schema type change",
			old:     `U: {type: string}`,
			new:     `U: {type: integer}`,
			message: "schema type changed",
			want:    SeverityError,
		},
		{
			name:    "new required entry",
			old:     `required: [p]`,
			new:     `required: [p, q]`,
			message: `required field "q" added`,
			want:    SeverityError,
		},
		{
			name:    "additionalProperties schema to false",
			base:    strings.Replace(base, `additionalProperties: true`, `additionalProperties: {type: string}`, 1),
			old:     `additionalProperties: {type: string}`,
			new:     `additionalProperties: false`,
			message: "additionalProperties",
			want:    SeverityError,
		},
	}

	parse := func(t *testing.T, spec string) parser.ParseResult {
		t.Helper()
		result, err := parser.ParseWithOptions(parser.WithBytes([]byte(spec)))
		require.NoError(t, err)
		return *result
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			source := base
			if tt.base != "" {
				source = tt.base
			}
			require.Contains(t, source, tt.old)
			d := New()
			d.Mode = ModeBreaking
			result, err := d.DiffParsed(parse(t, source), parse(t, strings.Replace(source, tt.old, tt.new, 1)))
			require.NoError(t, err)

			var got []Severity
			for _, change := range result.Changes {
				if strings.Contains(change.Message, tt.message) {
					got = append(got, change.Severity)
				}
			}
			assert.Equal(t, []Severity{tt.want}, got, "changes: %v", result.Changes)
		})
	}
}
