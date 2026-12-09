package converter

import (
	"encoding/json"
	"testing"

	"github.com/erraggy/oastools/parser"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const schemalessMediaTypesSource = `swagger: "2.0"
info: {title: Pets, version: "1"}
paths:
  /pets:
    get:
      produces: [application/json, application/xml]
      responses:
        "200": {description: ok}
        "204": {description: none}
        "304": {description: unchanged}
        default: {description: error}
    post:
      consumes: [application/json]
      produces: [application/json]
      responses:
        "201": {description: created}
`

func TestUpgradeKeepsProducesOfSchemalessResponses(t *testing.T) {
	for _, target := range []string{"3.0.3", "3.1.0", "3.2.0"} {
		t.Run(target, func(t *testing.T) {
			result := convertSpec(t, schemalessMediaTypesSource, target)
			doc, ok := result.Document.(*parser.OAS3Document)
			require.True(t, ok)
			get := doc.Paths["/pets"].Get
			for _, resp := range []*parser.Response{get.Responses.Codes["200"], get.Responses.Default} {
				require.Len(t, resp.Content, 2)
				for _, mt := range []string{"application/json", "application/xml"} {
					require.Contains(t, resp.Content, mt)
					assert.Nil(t, resp.Content[mt].Schema)
				}
			}
			assert.Empty(t, get.Responses.Codes["204"].Content, "204 admits no body")
			assert.Empty(t, get.Responses.Codes["304"].Content, "304 admits no body")
			assert.Contains(t, doc.Paths["/pets"].Post.Responses.Codes["201"].Content, "application/json")
		})
	}
}

func TestUpgradeReportsConsumesWithNoBody(t *testing.T) {
	result := convertSpec(t, schemalessMediaTypesSource, "3.0.3")
	doc := result.Document.(*parser.OAS3Document)
	assert.Nil(t, doc.Paths["/pets"].Post.RequestBody)
	issues := reportsAt(result, "paths./pets.post.consumes")
	require.Len(t, issues, 1)
	assert.Contains(t, issues[0], "consumes is dropped")
	assert.Empty(t, reportsAt(result, "paths./pets.get.consumes"))
}

func TestUpgradeReportsRootConsumesNoOperationTook(t *testing.T) {
	const source = `swagger: "2.0"
info: {title: t, version: "1"}
consumes: [application/json]
paths:
  /a:
    get:
      responses:
        "200": {description: ok}
`
	result := convertSpec(t, source, "3.0.3")
	issues := reportsAt(result, "consumes")
	require.Len(t, issues, 1)
	assert.Contains(t, issues[0], "Root consumes is dropped")

	const withBody = `swagger: "2.0"
info: {title: t, version: "1"}
consumes: [application/json]
paths:
  /a:
    post:
      parameters:
        - {name: b, in: body, schema: {type: object}}
      responses:
        "200": {description: ok}
`
	assert.Empty(t, reportsAt(convertSpec(t, withBody, "3.0.3"), "consumes"))
}

func TestSchemalessMediaTypesSurviveRoundTrip(t *testing.T) {
	up := convertSpec(t, schemalessMediaTypesSource, "3.0.3")
	data, err := json.Marshal(up.Document)
	require.NoError(t, err)
	back := convertSpec(t, string(data), "2.0")
	doc := back.Document.(*parser.OAS2Document)
	assert.Equal(t, []string{"application/json", "application/xml"}, doc.Paths["/pets"].Get.Produces)
}

func TestUpgradeReportsRootConsumesEveryBodyOverrides(t *testing.T) {
	const source = `swagger: "2.0"
info: {title: t, version: "1"}
consumes: [application/json]
paths:
  /a:
    post:
      consumes: [application/xml]
      parameters:
        - {name: b, in: body, schema: {type: object}}
      responses:
        "200": {description: ok}
`
	result := convertSpec(t, source, "3.0.3")
	issues := reportsAt(result, "consumes")
	require.Len(t, issues, 1)
	assert.Contains(t, issues[0], "Root consumes is dropped")
}

func TestUpgradeRootConsumesTakenByInheritedBodyParameter(t *testing.T) {
	const source = `swagger: "2.0"
info: {title: t, version: "1"}
consumes: [application/json]
paths:
  /a:
    parameters:
      - {name: b, in: body, schema: {type: object}}
    post:
      responses:
        "200": {description: ok}
    delete: null
  /nil: null
`
	assert.Empty(t, reportsAt(convertSpec(t, source, "3.0.3"), "consumes"))
}
