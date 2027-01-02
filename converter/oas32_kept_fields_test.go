package converter

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v4"
)

const threeTwoFields = `openapi: 3.2.0
$self: https://example.com/a.yaml
info: {title: t, version: "1"}
tags:
  - {name: a, summary: TAG-SUMMARY, parent: b, kind: TAG-KIND}
  - {name: b}
webhooks:
  hook:
    get:
      responses:
        "200": {description: ok, summary: HOOK-SUMMARY}
paths:
  /search:
    query:
      parameters:
        - {name: q, in: querystring, content: {text/plain: {schema: {type: string, xml: {nodeType: text}}}}}
      responses:
        "200": {description: ok}
    additionalOperations:
      COPY:
        responses:
          "200": {description: ok, summary: COPY-SUMMARY}
    get:
      parameters:
        - {name: whole, in: querystring, content: {text/plain: {schema: {type: string, xml: {nodeType: text}}}}}
      responses:
        "200":
          summary: RESPONSE-SUMMARY
          description: ok
          content:
            application/json:
              schema: {type: object, xml: {nodeType: element}}
              examples: {one: {dataValue: {a: 1}}}
            application/xml:
              schema: {type: object, xml: {nodeType: element}}
        "201":
          description: ok
          content:
            application/jsonl:
              itemSchema: {type: string, xml: {nodeType: text}}
components:
  schemas:
    Pet: {type: object, xml: {nodeType: element}}
  securitySchemes:
    dev:
      type: oauth2
      deprecated: true
      flows:
        deviceAuthorization: {deviceAuthorizationUrl: https://e.com/d, tokenUrl: https://e.com/t, scopes: {}}
        clientCredentials: {tokenUrl: https://e.com/t, scopes: {}}
  mediaTypes:
    J: {schema: {type: string, xml: {nodeType: text}}}
`

// A conversion to OAS 2.0 writes few of the OAS 3.2 fields, so the context of
// each warning says whether the output holds the field.
func TestOAS32FieldWarningSaysWhetherOAS2OutputKeepsIt(t *testing.T) {
	path := filepath.Join(t.TempDir(), "in.yaml")
	require.NoError(t, os.WriteFile(path, []byte(threeTwoFields), 0o600))

	contexts := func(target string) (map[string]string, string) {
		result, err := New().Convert(path, target)
		require.NoError(t, err)
		out, err := yaml.Marshal(result.Document)
		require.NoError(t, err)
		found := map[string]string{}
		for _, issue := range result.Issues {
			if field, _, ok := strings.Cut(issue.Message, "' is OAS 3.2+ only and has no equivalent"); ok {
				found[issue.Path+" "+strings.TrimPrefix(field, "'")] = issue.Context
			}
		}
		return found, string(out)
	}

	const jsonBody = "paths./search.get.responses.200.content.application/json"
	kept := map[string]bool{
		"tags[0] summary": true,
		"tags[0] parent":  true,
		"tags[0] kind":    true,
		`paths./search.get.parameters[0] in: "querystring"`: true,
		"components.schemas.Pet.xml nodeType":               true,
		jsonBody + ".schema.xml nodeType":                   true,

		"$self $self": false,
		"webhooks.hook.get.responses.200 summary":                                           false,
		"paths./search query":                                                               false,
		`paths./search.query.parameters[0] in: "querystring"`:                               false,
		"paths./search.query.parameters[0].content.text/plain.schema.xml nodeType":          false,
		"paths./search additionalOperations":                                                false,
		"paths./search.additionalOperations.COPY.responses.200 summary":                     false,
		"paths./search.get.parameters[0].content.text/plain.schema.xml nodeType":            false,
		"paths./search.get.responses.200 summary":                                           false,
		jsonBody + ".examples.one dataValue":                                                false,
		"paths./search.get.responses.200.content.application/xml.schema.xml nodeType":       false,
		"paths./search.get.responses.201.content.application/jsonl itemSchema":              false,
		"paths./search.get.responses.201.content.application/jsonl.itemSchema.xml nodeType": false,
		"components.securitySchemes.dev deprecated":                                         false,
		"components.securitySchemes.dev.flows deviceAuthorization":                          false,
		"components.securitySchemes.dev.flows.deviceAuthorization deviceAuthorizationUrl":   false,
		"components.mediaTypes mediaTypes":                                                  false,
		"components.mediaTypes.J.schema.xml nodeType":                                       false,
	}

	found, out := contexts("2.0")
	require.Len(t, found, len(kept))
	for field, isKept := range kept {
		want := "The field is left out of the output; keep the target at 3.2 if you need it"
		if isKept {
			want = "The field is preserved in the output, which is no longer a valid OAS 2.0 document; remove it or keep the target at 3.2"
		}
		assert.Equal(t, want, found[field], field)
	}
	for _, written := range []string{"TAG-SUMMARY", "TAG-KIND", "in: querystring"} {
		assert.Contains(t, out, written)
	}
	assert.Equal(t, 2, strings.Count(out, "nodeType:"), out)
	for _, dropped := range []string{"$self", "HOOK-SUMMARY", "COPY-SUMMARY", "RESPONSE-SUMMARY", "dataValue", "itemSchema", "deprecated", "deviceAuthorization", "mediaTypes"} {
		assert.NotContains(t, out, dropped)
	}

	// A 3.x output holds every one of them.
	for _, target := range []string{"3.0.3", "3.1.0"} {
		found, out := contexts(target)
		require.Len(t, found, len(kept), target)
		for field, context := range found {
			assert.Contains(t, context, "The field is preserved in the output", field)
		}
		for _, written := range []string{"$self", "HOOK-SUMMARY", "COPY-SUMMARY", "RESPONSE-SUMMARY", "dataValue", "itemSchema"} {
			assert.Contains(t, out, written, target)
		}
	}
}
