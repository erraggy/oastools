package validator

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// An entry of a map whose key is empty is still an entry, and its path ends in
// the dot before the key.
func TestAnIssueUnderAnEmptyKeyNamesTheEntry(t *testing.T) {
	result := validateWith(t, `openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    s:
      type: object
      properties:
        "": {type: strng, allOf: [{$ref: "#/components/schemas/none"}]}
`)
	paths := make([]string, 0, len(result.Errors))
	for _, issue := range result.Errors {
		paths = append(paths, issue.Path)
	}
	assert.Equal(t, []string{"components.schemas.s.properties..allOf[0]", "components.schemas.s.properties..type"}, paths)
}

// A reference that leads nowhere is reported where it is written, through every
// way an encoding is held and through a callback.
func TestReferencesInHeldObjectsNameTheirPlace(t *testing.T) {
	result := validateWith(t, `openapi: 3.2.0
info: {title: t, version: "1"}
paths:
  /a:
    post:
      requestBody:
        content:
          multipart/mixed:
            encoding:
              n:
                headers: {H: {$ref: "#/components/headers/none"}}
                encoding: {m: {headers: {H: {$ref: "#/components/headers/none"}}}}
                itemEncoding: {headers: {H: {$ref: "#/components/headers/none"}}}
          multipart/x:
            itemEncoding: {headers: {H: {$ref: "#/components/headers/none"}}}
            prefixEncoding:
              - {}
              - headers: {H: {$ref: "#/components/headers/none"}}
                prefixEncoding: [{}, {headers: {H: {schema: {$ref: "#/components/schemas/none"}}}}]
      responses: {"200": {description: ok}}
      callbacks:
        c:
          https://host/hook:
            parameters: [{$ref: "#/components/parameters/none"}]
`)
	var paths []string
	for _, issue := range result.Errors {
		if issue.Field == "$ref" {
			paths = append(paths, issue.Path)
		}
	}
	const content = "paths./a.post.requestBody.content."
	assert.Equal(t, []string{
		"paths./a.post.callbacks.c.https://host/hook.parameters[0]",
		content + "multipart/mixed.encoding.n.encoding.m.headers.H",
		content + "multipart/mixed.encoding.n.headers.H",
		content + "multipart/mixed.encoding.n.itemEncoding.headers.H",
		content + "multipart/x.itemEncoding.headers.H",
		content + "multipart/x.prefixEncoding[1].headers.H",
		content + "multipart/x.prefixEncoding[1].prefixEncoding[1].headers.H.schema",
	}, paths)
}
