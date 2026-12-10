package httpvalidator

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/erraggy/oastools/parser"
)

// The boolean schema false admits no value and true admits any, wherever a
// schema is written.
func TestBooleanSchemas(t *testing.T) {
	for schema, tc := range map[string]struct {
		body  string
		valid bool
	}{
		`false`:                                         {`42`, false},
		`true`:                                          {`42`, true},
		`{oneOf: [null, false]}`:                        {`42`, false},
		`{oneOf: [null, true]}`:                         {`42`, true},
		`{oneOf: [true, false]}`:                        {`42`, true},
		`{anyOf: [false]}`:                              {`42`, false},
		`{allOf: [true, false]}`:                        {`42`, false},
		`{type: object, properties: {a: false}}`:        {`{"a":1}`, false},
		`{type: object, properties: {a: false} }`:       {`{}`, true},
		`{type: array, items: {allOf: [true, false]}}`:  {`[1]`, false},
		`{type: array, items: {allOf: [true, false]} }`: {`[]`, true},
	} {
		for mode, resolve := range map[string]bool{"plain": false, "resolved": true} {
			t.Run(schema+"/"+mode, func(t *testing.T) {
				parsed, err := parser.ParseWithOptions(parser.WithResolveRefs(resolve), parser.WithBytes([]byte(`
openapi: 3.1.0
info: {title: t, version: "1"}
paths:
  /a:
    post:
      requestBody:
        content:
          application/json:
            schema: `+schema+`
      responses: {"200": {description: ok}}
`)))
				require.NoError(t, err)
				v, err := New(parsed)
				require.NoError(t, err)
				request := httptest.NewRequest("POST", "/a", strings.NewReader(tc.body))
				request.Header.Set("Content-Type", "application/json")

				result, err := v.ValidateRequest(request)

				require.NoError(t, err)
				assert.Equal(t, tc.valid, result.Valid, "%v", result.Errors)
			})
		}
	}
}
