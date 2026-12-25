package generator

import (
	"go/parser"
	"go/token"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

// An enum of numbers generates the same Go from YAML and from JSON.
func TestEnumNumbersGenerateAlikeFromEitherFormat(t *testing.T) {
	for _, tc := range []struct{ name, yaml, json, want string }{
		{
			"OAS 3.0", `
openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    S:
      type: object
      properties:
        limit: {type: integer, format: int64, enum: [1000000, 2000000]}
    Name: {type: string, enum: [1000000]}
`, `{
  "openapi": "3.0.3",
  "info": {"title": "t", "version": "1"},
  "paths": {},
  "components": {"schemas": {
    "S": {"type": "object", "properties": {
      "limit": {"type": "integer", "format": "int64", "enum": [1000000, 2000000]}
    }},
    "Name": {"type": "string", "enum": [1000000]}
  }}
}`, "oneof=1000000 2000000",
		},
		{
			"OAS 2.0", `
swagger: "2.0"
info: {title: t, version: "1"}
paths: {}
definitions:
  Name: {type: string, enum: [1000000]}
`, `{
  "swagger": "2.0",
  "info": {"title": "t", "version": "1"},
  "paths": {},
  "definitions": {"Name": {"type": "string", "enum": [1000000]}}
}`, `= "1000000"`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fromYAML := goFiles(generateFromSpec(t, tc.yaml, WithTypes(true)))
			fromJSON := goFiles(generateFromSpec(t, tc.json, WithTypes(true)))
			assert.Equal(t, fromYAML, fromJSON)
			assert.Contains(t, fromJSON["types.go"], tc.want)
		})
	}
}

// A string enum holding a number and the string that reads the same gets one
// constant for the two, since a second one of the same name does not compile.
func TestEnumMembersOfOneTextGetOneConstant(t *testing.T) {
	for _, tc := range []struct{ name, spec string }{
		{
			"OAS 3.0, YAML", `
openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    Name: {type: string, enum: ["1000000", 1000000, 1000000.0, a]}
`,
		},
		{
			"OAS 3.0, JSON", `{
  "openapi": "3.0.3",
  "info": {"title": "t", "version": "1"},
  "paths": {},
  "components": {"schemas": {"Name": {"type": "string", "enum": ["1000000", 1000000, 1000000.0, "a"]}}}
}`,
		},
		{
			"OAS 2.0, YAML", `
swagger: "2.0"
info: {title: t, version: "1"}
paths: {}
definitions:
  Name: {type: string, enum: ["1000000", 1000000, 1000000.0, a]}
`,
		},
		{
			"OAS 2.0, JSON", `{
  "swagger": "2.0",
  "info": {"title": "t", "version": "1"},
  "paths": {},
  "definitions": {"Name": {"type": "string", "enum": ["1000000", 1000000, 1000000.0, "a"]}}
}`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			types := goFiles(generateFromSpec(t, tc.spec, WithTypes(true)))["types.go"]
			assert.Equal(t, 1, strings.Count(types, `Name = "1000000"`), types)
			assert.Equal(t, 1, strings.Count(types, `Name = "a"`), types)
			_, err := parser.ParseFile(token.NewFileSet(), "types.go", types, parser.DeclarationErrors)
			assert.NoError(t, err)
		})
	}
}
