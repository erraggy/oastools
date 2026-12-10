package generator

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/erraggy/oastools/parser"
)

// A composition holding only null members describes nothing, so the type is the
// one an unconstrained schema gets.
func TestCompositionOfOnlyNullsGeneratesAny(t *testing.T) {
	for _, header := range []string{"openapi: 3.0.3", `swagger: "2.0"`} {
		for _, keyword := range []string{"allOf", "oneOf", "anyOf"} {
			t.Run(header+"/"+keyword, func(t *testing.T) {
				components := "components:\n  schemas:\n    A: {" + keyword + ": [null]}\n"
				if header != "openapi: 3.0.3" {
					components = "definitions:\n  A: {" + keyword + ": [null]}\n"
				}
				parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(
					header + "\ninfo: {title: t, version: \"1\"}\npaths: {}\n" + components)))
				require.NoError(t, err)
				g := New()
				g.GenerateTypes = true

				result, err := g.GenerateParsed(*parsed)
				require.NoError(t, err)

				var code string
				for _, file := range result.Files {
					code += string(file.Content)
				}
				assert.Contains(t, code, "type A = any")
			})
		}
	}
}
