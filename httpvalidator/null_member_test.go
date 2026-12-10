package httpvalidator

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/erraggy/oastools/parser"
)

// A null member of a composition is not a schema, so the result is the same as
// without it: it does not match every value.
func TestNullCompositionMemberMatchesNothing(t *testing.T) {
	for _, keyword := range []string{"anyOf", "oneOf", "allOf"} {
		for mode, resolve := range map[string]bool{"plain": false, "resolved": true} {
			t.Run(keyword+"/"+mode, func(t *testing.T) {
				parsed, err := parser.ParseWithOptions(parser.WithResolveRefs(resolve), parser.WithBytes([]byte(`
openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /a:
    post:
      requestBody:
        content:
          application/json:
            schema: {`+keyword+`: [null, {type: string}]}
      responses: {"200": {description: ok}}
`)))
				require.NoError(t, err)
				v, err := New(parsed)
				require.NoError(t, err)

				valid := func(body string) bool {
					request := httptest.NewRequest("POST", "/a", strings.NewReader(body))
					request.Header.Set("Content-Type", "application/json")
					result, err := v.ValidateRequest(request)
					require.NoError(t, err)
					return result.Valid
				}

				assert.True(t, valid(`"ok"`))
				assert.False(t, valid(`42`))
			})
		}
	}
}
