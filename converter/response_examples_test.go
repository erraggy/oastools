package converter

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/erraggy/oastools/internal/docpath"
	"github.com/erraggy/oastools/parser"
)

// convertOneResponse converts a document whose one response is written as response, and
// returns what it becomes, as JSON, with the issues that name an example.
func convertOneResponse(t *testing.T, source, target, produces, response string) (string, []string) {
	t.Helper()
	head := "openapi: " + source
	if source == "2.0" {
		head = `swagger: "2.0"`
	}
	if produces != "" {
		produces = "\n      produces: " + produces
	}
	code := "200"
	if strings.Contains(response, "nothing") {
		code = "204"
	}
	parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(head + `
info: {title: t, version: "1"}
paths:
  /pets:
    get:` + produces + `
      responses:
        "` + code + `": ` + response)))
	require.NoError(t, err)
	before, err := json.Marshal(parsed.Document)
	require.NoError(t, err)
	result, err := New().ConvertParsed(*parsed, target)
	require.NoError(t, err)
	after, err := json.Marshal(parsed.Document)
	require.NoError(t, err)
	assert.JSONEq(t, string(before), string(after), "the source is changed")

	var issues []string
	for _, issue := range result.Issues {
		if strings.Contains(issue.Path, "example") {
			assert.Equal(t, SeverityInfo, issue.Severity)
			issues = append(issues, strings.TrimPrefix(issue.Path, "paths./pets.get.responses."+code+".")+": "+issue.Message)
		}
	}
	var paths parser.Paths
	if doc, ok := result.Document.(*parser.OAS2Document); ok {
		paths = doc.Paths
	} else {
		paths = result.Document.(*parser.OAS3Document).Paths
	}
	out, err := json.Marshal(paths["/pets"].Get.Responses.Codes[code])
	require.NoError(t, err)
	return string(out), issues
}

// OAS 2.0 keys a response's examples by media type, and OAS 3.x holds each in its Media
// Type Object (#578).
func TestConvertResponseExamplesFromOAS2(t *testing.T) {
	for _, tt := range []struct {
		name, produces, response, want string
		issues                         []string
	}{
		{"one", "[application/json]", `{description: d, schema: {type: object}, examples: {application/json: {name: Rex}}}`,
			`{"description":"d","content":{"application/json":{"schema":{"type":"object"},"example":{"name":"Rex"}}}}`, nil},
		{"one for each media type", "[application/json, text/csv]", `{description: d, schema: {type: string}, examples: {application/json: a, text/csv: b}}`,
			`{"description":"d","content":{"application/json":{"schema":{"type":"string"},"example":"a"},"text/csv":{"schema":{"type":"string"},"example":"b"}}}`, nil},
		{"no schema", "[text/csv]", `{description: d, examples: {text/csv: "a,b"}}`,
			`{"description":"d","content":{"text/csv":{"example":"a,b"}}}`, nil},
		{"no schema and no produces", "", `{description: d, examples: {text/csv: "a,b"}}`,
			`{"description":"d","content":{"text/csv":{"example":"a,b"}}}`, nil},
		{"no produces", "", `{description: d, schema: {type: integer}, examples: {application/json: 0}}`,
			`{"description":"d","content":{"application/json":{"schema":{"type":"integer"},"example":0}}}`, nil},
		{"another case", "[application/json]", `{description: d, schema: {type: integer}, examples: {Application/JSON: 1}}`,
			`{"description":"d","content":{"application/json":{"schema":{"type":"integer"},"example":1}}}`, nil},
		{"two spellings", "[application/json]", `{description: d, schema: {type: integer}, examples: {application/json: 2, Application/JSON: 1}}`,
			`{"description":"d","content":{"application/json":{"schema":{"type":"integer"},"example":1}}}`,
			[]string{"examples.application/json: Response example is dropped: another spelling of its media type has one"}},
		{"a media type not produced", "[application/json]", `{description: d, schema: {type: integer}, examples: {text/csv: "1"}}`,
			`{"description":"d","content":{"application/json":{"schema":{"type":"integer"}}}}`,
			[]string{"examples.text/csv: Response example is dropped: the response has no such media type"}},
		{"a status with no body", "[application/json]", `{description: nothing, examples: {application/json: 1}}`,
			`{"description":"nothing"}`,
			[]string{"examples.application/json: Response example is dropped: the response has no such media type"}},
		{"null", "[application/json]", `{description: d, schema: {type: integer}, examples: {application/json: null}}`,
			`{"description":"d","content":{"application/json":{"schema":{"type":"integer"}}}}`,
			[]string{"examples.application/json: Response example is dropped: it is null"}},
	} {
		for _, target := range []string{"3.0.3", "3.1.0", "3.2.0"} {
			got, issues := convertOneResponse(t, "2.0", target, tt.produces, tt.response)
			assert.JSONEq(t, tt.want, got, "%s to %s", tt.name, target)
			assert.Equal(t, tt.issues, issues, "%s to %s", tt.name, target)
		}
	}
}

// The media types are read once for all the examples whose names are written in
// another case, and not once for each.
func TestResponseExamplesInAnotherCaseAreFoundCheaply(t *testing.T) {
	const count = 300
	examples := make(map[string]any, count)
	content := make(map[string]*parser.MediaType, count)
	for i := range count {
		examples[fmt.Sprintf("Application/X%d", i)] = i
		content[fmt.Sprintf("application/x%d", i)] = &parser.MediaType{}
	}
	c, result := New(), &ConversionResult{}
	allocated := testing.AllocsPerRun(3, func() {
		for _, media := range content {
			media.Example = nil
		}
		c.responseExamplesToContent(examples, content, result, docpath.RouteOf("responses"))
	})
	assert.Empty(t, result.Issues)
	assert.Equal(t, 7, content["application/x7"].Example)
	assert.Less(t, allocated, float64(20*count), "allocations for %d examples", count)
}

// Most responses have no examples, so one without them costs nothing.
func TestAResponseWithoutExamplesAllocatesNothingForThem(t *testing.T) {
	content := map[string]*parser.MediaType{"application/json": {}}
	c, result := New(), &ConversionResult{}
	assert.Zero(t, testing.AllocsPerRun(100, func() {
		c.responseExamplesToContent(nil, content, result, docpath.Route{})
	}))
}

func TestConvertResponseExamplesToOAS2(t *testing.T) {
	const at = "content.application/json.examples: "
	for _, tt := range []struct {
		name, content, want string
		issues              []string
	}{
		{"example", `{application/json: {schema: {type: integer}, example: 0}}`,
			`{"description":"d","schema":{"type":"integer"},"examples":{"application/json":0}}`, nil},
		{"one named example", `{application/json: {schema: {type: object}, examples: {rex: {value: {name: Rex}}}}}`,
			`{"description":"d","schema":{"type":"object"},"examples":{"application/json":{"name":"Rex"}}}`, nil},
		{"one named example with a summary", `{application/json: {schema: {type: integer}, examples: {one: {summary: s, value: 1}}}}`,
			`{"description":"d","schema":{"type":"integer"},"examples":{"application/json":1}}`,
			[]string{at + "The one named example 'one' is kept without its summary and description"}},
		{"several named examples", `{application/json: {schema: {type: integer}, examples: {b: {value: 2}, c: {value: 3}, a: {externalValue: "https://example.com/a"}}}}`,
			`{"description":"d","schema":{"type":"integer"},"examples":{"application/json":2}}`,
			[]string{at + "Response has 3 named examples, keeping the value of 'b'"}},
		{"no value to keep", `{application/json: {schema: {type: integer}, examples: {a: {externalValue: "https://example.com/a"}}}}`,
			`{"description":"d","schema":{"type":"integer"}}`,
			[]string{at + "Response examples are dropped: none holds its value in the document"}},
		{"example beside examples", `{application/json: {schema: {type: integer}, example: 1, examples: {a: {value: 2}}}}`,
			`{"description":"d","schema":{"type":"integer"},"examples":{"application/json":1}}`,
			[]string{at + "Response examples are dropped: 'example' is kept"}},
		{"a media type whose schema is not kept", `{application/json: {schema: {type: integer}, example: 1}, text/csv: {schema: {type: string}, example: "1"}}`,
			`{"description":"d","schema":{"type":"integer"},"examples":{"application/json":1,"text/csv":"1"}}`, nil},
		{"no schema", `{text/csv: {example: "a,b"}}`,
			`{"description":"d","examples":{"text/csv":"a,b"}}`, nil},
	} {
		for _, source := range []string{"3.0.3", "3.1.0"} {
			got, issues := convertOneResponse(t, source, "2.0", "", "{description: d, content: "+tt.content+"}")
			assert.JSONEq(t, tt.want, got, "%s from %s", tt.name, source)
			assert.Equal(t, tt.issues, issues, "%s from %s", tt.name, source)
		}
	}
}
