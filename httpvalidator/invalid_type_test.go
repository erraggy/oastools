package httpvalidator

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/erraggy/oastools/parser"
)

// The typed document does not hold a value of the wrong type, so a validator
// built from it would accept requests the specification means to refuse: here,
// one without a required property.
func TestNewRefusesAValueOfTheWrongType(t *testing.T) {
	parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(`
openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /a:
    post:
      requestBody:
        content:
          application/json:
            schema: {type: object, required: name}
      responses: {"200": {description: ok}}
`)))
	require.NoError(t, err)

	v, err := New(parsed)

	require.ErrorIs(t, err, parser.ErrInvalidType)
	assert.Nil(t, v)
}
