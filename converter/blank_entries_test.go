package converter

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestBlankPathsAndReusableResponses(t *testing.T) {
	t.Run("upgrade", func(t *testing.T) {
		result := convertSpec(t, `swagger: "2.0"
info: {title: t, version: "1"}
paths:
  /blank:
responses:
  R1:
`, "3.0.3")
		assertValueAt(t, result.Document, map[string]any{"/blank": nil}, "paths")
		assertValueAt(t, result.Document, map[string]any{"R1": nil}, "components", "responses")
	})

	t.Run("downgrade", func(t *testing.T) {
		result := convertSpec(t, `openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /blank:
  /p:
    get:
      responses:
        "200": {$ref: "#/components/responses/R1"}
components:
  responses:
    R1:
`, "2.0")
		assertValueAt(t, result.Document, map[string]any{
			"/blank": nil,
			"/p": map[string]any{"get": map[string]any{"responses": map[string]any{
				"200": map[string]any{"$ref": "#/responses/R1"},
			}}},
		}, "paths")
		assertValueAt(t, result.Document, map[string]any{"R1": nil}, "responses")
		assert.Empty(t, validateConverted(t, result).Errors)
	})
}

func TestDowngradeUnreferencedBlankParameter(t *testing.T) {
	result := convertSpec(t, `openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  parameters:
    P:
`, "2.0")
	assertValueAt(t, result.Document, map[string]any{"P": nil}, "parameters")
}

func TestBlankSecuritySchemes(t *testing.T) {
	t.Run("upgrade", func(t *testing.T) {
		result := convertSpec(t, `swagger: "2.0"
info: {title: t, version: "1"}
paths: {}
securityDefinitions:
  blank:
`, "3.0.3")
		assertValueAt(t, result.Document, map[string]any{"blank": nil}, "components", "securitySchemes")
	})

	t.Run("downgrade", func(t *testing.T) {
		result := convertSpec(t, `openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  securitySchemes:
    blank:
`, "2.0")
		assertValueAt(t, result.Document, map[string]any{"blank": nil}, "securityDefinitions")
	})
}
