package differ

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/erraggy/oastools/parser"
)

func diffCaseSpecs(t *testing.T, source, target string) *DiffResult {
	t.Helper()
	s, err := parser.New().ParseBytes([]byte(source))
	require.NoError(t, err)
	tg, err := parser.New().ParseBytes([]byte(target))
	require.NoError(t, err)
	d := New()
	d.Mode = ModeBreaking
	result, err := d.DiffParsed(*s, *tg)
	require.NoError(t, err)
	return result
}

const caseSourceSpec = `
openapi: 3.0.3
info: {title: T, version: "1"}
paths:
  /pets:
    post:
      parameters:
        - {name: X-Trace, in: header, required: false, schema: {type: string}}
      requestBody:
        content:
          application/json:
            schema: {type: object}
      responses:
        "200":
          description: OK
          headers:
            X-Rate:
              schema: {type: integer}
          content:
            application/json:
              schema: {type: object}
`

// HTTP's case rules apply to a header name and a media type whatever else the
// document says, so a case-only edit is not a change.
func TestDiffCaseOnlyEditsAreNotChanges(t *testing.T) {
	target := `
openapi: 3.0.3
info: {title: T, version: "1"}
paths:
  /pets:
    post:
      parameters:
        - {name: x-trace, in: header, required: false, schema: {type: string}}
      requestBody:
        content:
          Application/JSON:
            schema: {type: object}
      responses:
        "200":
          description: OK
          headers:
            x-rate:
              schema: {type: integer}
          content:
            Application/JSON:
              schema: {type: object}
`
	result := diffCaseSpecs(t, caseSourceSpec, target)
	assert.Empty(t, result.Changes, "got: %v", result.Changes)
}

// A query parameter name is case-sensitive, so the same edit there is a change.
func TestDiffQueryParameterNameCaseStillMatters(t *testing.T) {
	source := `
openapi: 3.0.3
info: {title: T, version: "1"}
paths:
  /pets:
    get:
      parameters:
        - {name: Limit, in: query, schema: {type: integer}}
      responses: {"200": {description: OK}}
`
	target := `
openapi: 3.0.3
info: {title: T, version: "1"}
paths:
  /pets:
    get:
      parameters:
        - {name: limit, in: query, schema: {type: integer}}
      responses: {"200": {description: OK}}
`
	result := diffCaseSpecs(t, source, target)
	assert.Len(t, result.Changes, 2)
}

// A different spelling does not hide a real change to the thing it names.
func TestDiffCaseDifferingKeysStillCompareDetails(t *testing.T) {
	target := `
openapi: 3.0.3
info: {title: T, version: "1"}
paths:
  /pets:
    post:
      parameters:
        - {name: x-trace, in: header, required: true, schema: {type: string}}
      requestBody:
        content:
          Application/JSON:
            schema: {type: string}
      responses:
        "200":
          description: OK
          headers:
            x-rate:
              required: true
              schema: {type: integer}
          content:
            Application/JSON:
              schema: {type: string}
`
	result := diffCaseSpecs(t, caseSourceSpec, target)
	var requiredChanged, bodySchema, headerRequired, responseSchema bool
	for _, c := range result.Changes {
		switch {
		case containsAll(c.Path, "parameters", "required"):
			requiredChanged = true
		case containsAll(c.Path, "requestBody", "schema"):
			bodySchema = true
		case containsAll(c.Path, "headers", "required"):
			headerRequired = true
		case containsAll(c.Path, "responses", "content", "schema"):
			responseSchema = true
		}
	}
	assert.True(t, requiredChanged, "got: %v", result.Changes)
	assert.True(t, bodySchema, "got: %v", result.Changes)
	assert.True(t, headerRequired, "got: %v", result.Changes)
	assert.True(t, responseSchema, "got: %v", result.Changes)
}

func containsAll(s string, parts ...string) bool {
	for _, p := range parts {
		if !strings.Contains(s, p) {
			return false
		}
	}
	return true
}
