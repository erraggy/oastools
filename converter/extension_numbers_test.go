package converter

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

// Two extensions that would share one place in OAS 2.0 hold the same value when
// they hold the same number, however each is written.
func TestExtensionNumbersCompareByValue(t *testing.T) {
	const same = `
openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /a:
    get:
      operationId: g
      parameters:
        - {name: q, in: query, x-n: 1, x-example: 2, example: 2.0, schema: {type: number, x-n: 1.0}}
        - {name: r, in: query, x-example: 2, examples: {one: {value: 2.0}, two: {value: 3}}, schema: {type: number}}
      responses:
        "200":
          description: ok
          headers:
            H: {x-n: 1, schema: {type: number, x-n: 1.0}}
`
	const different = `
openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /a:
    get:
      operationId: g
      parameters:
        - {name: q, in: query, x-n: 1, x-example: 2, example: 2.5, schema: {type: number, x-n: 1.5}}
        - {name: r, in: query, x-example: 2, examples: {one: {value: 2.5}, two: {value: 3}}, schema: {type: number}}
      responses:
        "200":
          description: ok
          headers:
            H: {x-n: 1, schema: {type: number, x-n: 1.5}}
`
	issuesAt := func(spec string) []string {
		result := convertSpecText(t, spec, "2.0")
		issues := make([]string, 0, len(result.Issues))
		for _, issue := range result.Issues {
			issues = append(issues, issue.Path+": "+issue.Message)
		}
		return issues
	}
	const (
		q      = "paths./a.get.parameters[0]: "
		r      = "paths./a.get.parameters[1]: "
		header = "paths./a.get.responses.200.headers.H: "
	)
	dropped := r + "'examples' dropped, with 2 named example(s): an OAS 2.0 parameter has no field for them"
	assert.Equal(t, []string{
		q + "'example' written as 'x-example'",
		dropped,
	}, issuesAt(same))
	assert.Equal(t, []string{
		q + "'example' cannot be written as 'x-example', which already holds another value; left as written",
		q + "Schema extension 'x-n' left out: the parameter holds another value for it",
		dropped,
		r + "'x-example' left as written, which OAS 2.0 reads as the example though the source does not say so",
		header + "Schema extension 'x-n' left out: the header holds another value for it",
	}, issuesAt(different))
}

// The element and tuple schemas two allOf members declare agree when they hold
// the same numbers.
func TestAllOfElementNumbersCompareByValue(t *testing.T) {
	const same = `
openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /a:
    get:
      operationId: g
      parameters:
        - name: q
          in: query
          schema:
            allOf:
              - {type: array, items: {type: number, enum: [1, 2], default: 1}}
              - {type: array, items: {type: number, enum: [1.0, 2.0], default: 1.0}}
      responses: {"200": {description: ok}}
`
	const different = `
openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /a:
    get:
      operationId: g
      parameters:
        - name: q
          in: query
          schema:
            allOf:
              - {type: array, items: {type: number, enum: [1, 2], default: 1}}
              - {type: array, items: {type: number, enum: [1.0, 2.5], default: 1.0}}
      responses: {"200": {description: ok}}
`
	const tuples = `
openapi: 3.1.0
info: {title: t, version: "1"}
paths:
  /a:
    get:
      operationId: g
      parameters:
        - name: q
          in: query
          schema:
            allOf:
              - {type: array, prefixItems: [{type: number, enum: [1, 2]}]}
              - {type: array, prefixItems: [{type: number, enum: [1.0, 2.0]}]}
      responses: {"200": {description: ok}}
`
	conflicts := func(spec string) int {
		count := 0
		for _, issue := range convertSpecText(t, spec, "2.0").Issues {
			if strings.Contains(issue.Message, "more than once with different values") {
				count++
			}
		}
		return count
	}
	assert.Zero(t, conflicts(same))
	assert.Zero(t, conflicts(tuples))
	assert.Equal(t, 1, conflicts(different))
	assert.Equal(t, 1, conflicts(strings.Replace(tuples, "1.0, 2.0", "1.0, 2.5", 1)))
}
