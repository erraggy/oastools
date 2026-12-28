package validator

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/erraggy/oastools/parser"
)

// A media type an OAS 2.0 operation cannot consume or produce is reported at
// its own entry of the list it is in.
func TestOAS2OperationMediaTypesAreReportedAtTheirEntry(t *testing.T) {
	result, err := parser.ParseWithOptions(parser.WithBytes([]byte(`swagger: "2.0"
info: {title: t, version: "1"}
paths:
  /pets:
    post:
      consumes: [application/json, not a media type]
      produces: [also not one, application/json, "nor this"]
      responses:
        "200": {description: ok}
`)))
	require.NoError(t, err)
	validation, err := New().ValidateParsed(*result)
	require.NoError(t, err)
	paths := make([]string, 0, len(validation.Errors))
	for _, issue := range validation.Errors {
		paths = append(paths, issue.Path)
	}
	assert.Equal(t, []string{
		"paths./pets.post.consumes[1]",
		"paths./pets.post.produces[0]",
		"paths./pets.post.produces[2]",
	}, paths)
}
