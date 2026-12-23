package generator

import (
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
