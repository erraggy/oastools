package differ

import (
	"strings"
	"testing"

	"github.com/erraggy/oastools/parser"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Pins the ModeBreaking severities that the package docs, rules.go and
// docs/breaking-changes.md state. Update them together with this table.
func TestDocumentedDefaultSeverities(t *testing.T) {
	const base = `openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /a:
    get:
      responses: {"200": {description: ok}}
    post:
      parameters:
        - {name: opt, in: query, schema: {type: string}}
      requestBody:
        content:
          application/json: {schema: {type: string}}
          text/plain: {schema: {type: string}}
      responses: {"200": {description: ok}}
components:
  schemas:
    N: {type: integer, maximum: 10}
    S: {type: string, minLength: 2}
    U: {type: string}
    O: {type: object, additionalProperties: true}
`
	tests := []struct {
		name     string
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
			want:    SeverityWarning,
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
			want:    SeverityWarning,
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
	}

	parse := func(t *testing.T, spec string) parser.ParseResult {
		t.Helper()
		result, err := parser.ParseWithOptions(parser.WithBytes([]byte(spec)))
		require.NoError(t, err)
		return *result
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.Contains(t, base, tt.old)
			d := New()
			d.Mode = ModeBreaking
			result, err := d.DiffParsed(parse(t, base), parse(t, strings.Replace(base, tt.old, tt.new, 1)))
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
