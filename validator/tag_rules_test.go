package validator

import (
	"strings"
	"testing"

	"github.com/erraggy/oastools/parser"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// tagErrors validates spec and returns every error under tags.
func tagErrors(t *testing.T, spec string) []ValidationError {
	t.Helper()
	parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(spec)))
	require.NoError(t, err)
	result, err := ValidateWithOptions(WithParsed(*parsed))
	require.NoError(t, err)
	var errs []ValidationError
	for _, e := range result.Errors {
		if strings.HasPrefix(e.Path, "tags") {
			errs = append(errs, e)
		}
	}
	return errs
}

// TestValidateTags_Issue887 is the reproduction from #887: a Tag Object with
// no name used to validate clean. `name` is REQUIRED in every version.
func TestValidateTags_Issue887(t *testing.T) {
	headers := map[string]string{
		"2.0":   "swagger: \"2.0\"",
		"3.0.3": "openapi: 3.0.3",
		"3.1.1": "openapi: 3.1.1",
		"3.2.0": "openapi: 3.2.0",
	}
	for version, header := range headers {
		t.Run(version, func(t *testing.T) {
			spec := header + `
info: {title: t, version: "1"}
tags:
  - {name: pets}
  - {description: no name here}
paths: {}
`
			errs := tagErrors(t, spec)
			require.Len(t, errs, 1)
			assert.Equal(t, "tags[1].name", errs[0].Path)
			assert.Equal(t, "name", errs[0].Field)
			assert.True(t, strings.HasSuffix(errs[0].SpecRef, "#tag-object"), errs[0].SpecRef)
		})
	}
}

func TestValidateTags_NamedTagsPass(t *testing.T) {
	const spec = `openapi: 3.0.3
info: {title: t, version: "1"}
tags:
  - {name: pets, description: Pet operations}
  - {name: " "}
paths: {}
`
	assert.Empty(t, tagErrors(t, spec))
}
