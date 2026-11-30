package parser

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func parseErrorMessages(t *testing.T, spec string) []string {
	t.Helper()
	result, err := ParseWithOptions(WithBytes([]byte(spec)))
	require.NoError(t, err)
	msgs := make([]string, len(result.Errors))
	for i, e := range result.Errors {
		msgs[i] = e.Error()
	}
	return msgs
}

func containsAt(msgs []string, path string) bool {
	for _, m := range msgs {
		if strings.Contains(m, "'"+path+"'") && strings.Contains(m, "at least one response") {
			return true
		}
	}
	return false
}

// Every version says a Responses Object MUST contain at least one response
// code, so one that is present and holds none is a structure error wherever the
// operation sits and whichever decoder read it. An absent one is a different
// error (or none, from 3.1), and a specification extension is not a response.
func TestEmptyResponsesObjectIsAStructureError(t *testing.T) {
	tests := []struct {
		name string
		spec string
		path string
	}{
		{"2.0 yaml", `
swagger: "2.0"
info: {title: T, version: "1"}
paths:
  /a:
    get:
      responses: {}
`, "paths./a.get.responses"},
		{"3.0 yaml", `
openapi: 3.0.3
info: {title: T, version: "1"}
paths:
  /a:
    get:
      responses: {}
`, "paths./a.get.responses"},
		{"3.1 json", `{"openapi":"3.1.0","info":{"title":"T","version":"1"},"paths":{"/a":{"get":{"responses":{}}}}}`,
			"paths./a.get.responses"},
		{"extension only", `
openapi: 3.0.3
info: {title: T, version: "1"}
paths:
  /a:
    get:
      responses:
        x-note: not a response
`, "paths./a.get.responses"},
		{"3.1 webhook", `
openapi: 3.1.0
info: {title: T, version: "1"}
webhooks:
  hook:
    post:
      responses: {}
`, "webhooks.hook.post.responses"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			msgs := parseErrorMessages(t, tt.spec)
			assert.True(t, containsAt(msgs, tt.path), "errors: %v", msgs)
		})
	}
}

func TestResponsesWithAnEntryAreNotEmpty(t *testing.T) {
	for name, spec := range map[string]string{
		"code": `
openapi: 3.0.3
info: {title: T, version: "1"}
paths:
  /a:
    get:
      responses: {"200": {description: OK}}
`,
		"default": `
openapi: 3.0.3
info: {title: T, version: "1"}
paths:
  /a:
    get:
      responses: {default: {description: OK}}
`,
		"absent in 3.1": `
openapi: 3.1.0
info: {title: T, version: "1"}
paths:
  /a:
    get: {}
`,
	} {
		t.Run(name, func(t *testing.T) {
			assert.Empty(t, parseErrorMessages(t, spec))
		})
	}
}

func TestResponsesIsEmpty(t *testing.T) {
	var absent *Responses
	assert.False(t, absent.IsEmpty(), "an absent object is not an empty one")
	assert.True(t, (&Responses{}).IsEmpty())
	assert.True(t, (&Responses{Extra: map[string]any{"x-a": 1}}).IsEmpty())
	assert.False(t, (&Responses{Default: &Response{}}).IsEmpty())
	assert.False(t, (&Responses{Codes: map[string]*Response{"200": {}}}).IsEmpty())
}

// The structure check hands back the finding as a *StructureError, so a caller
// that also runs its own check for the same fault can tell it was reported.
func TestEmptyResponsesIsATypedStructureError(t *testing.T) {
	result, err := ParseWithOptions(WithBytes([]byte(`
openapi: 3.0.3
info: {title: T, version: "1"}
paths:
  /a:
    get:
      responses: {}
`)))
	require.NoError(t, err)
	require.Len(t, result.Errors, 1)

	var se *StructureError
	require.ErrorAs(t, result.Errors[0], &se)
	assert.Equal(t, StructureEmptyResponses, se.Kind)
	assert.Equal(t, "paths./a.get.responses", se.Path)
	assert.Equal(t, se.Message, se.Error())
	assert.Contains(t, se.Error(), "at least one response")
}
