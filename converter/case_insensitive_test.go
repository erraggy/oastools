package converter

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/erraggy/oastools/parser"
)

// An HTTP authentication scheme name is case-insensitive, so `Basic` is the
// scheme OAS 2.0 calls basic and needs no compatibility warning.
func TestConvertHTTPSchemeIsCaseInsensitive(t *testing.T) {
	for _, scheme := range []string{"basic", "Basic", "BASIC"} {
		t.Run(scheme, func(t *testing.T) {
			src := &parser.OAS3Document{
				Components: &parser.Components{
					SecuritySchemes: map[string]*parser.SecurityScheme{
						"auth": {Type: securityTypeHTTP, Scheme: scheme},
					},
				},
			}
			dst := &parser.OAS2Document{}
			result := &ConversionResult{}
			New().convertSecuritySchemes(src, dst, result)

			require.Contains(t, dst.SecurityDefinitions, "auth")
			assert.Equal(t, "basic", dst.SecurityDefinitions["auth"].Type)
			assert.Empty(t, result.Issues, "got: %v", result.Issues)
		})
	}

	t.Run("bearer still warns", func(t *testing.T) {
		src := &parser.OAS3Document{
			Components: &parser.Components{
				SecuritySchemes: map[string]*parser.SecurityScheme{
					"auth": {Type: securityTypeHTTP, Scheme: "Bearer"},
				},
			},
		}
		result := &ConversionResult{}
		New().convertSecuritySchemes(src, &parser.OAS2Document{}, result)
		assert.NotEmpty(t, result.Issues)
	})
}
