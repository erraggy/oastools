package validator

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/erraggy/oastools/parser"
)

const emptyResponsesMarker = "must contain at least one response code"

// emptyResponsesSpecs holds one document per version, each placing an operation
// at every position that version admits, all carrying the same RESPONSES value.
// The expected paths are the Responses Object of each of those operations.
var emptyResponsesSpecs = []struct {
	name     string
	spec     string
	expected []string
}{
	{
		name: "2.0",
		spec: `
swagger: "2.0"
info: {title: T, version: "1"}
paths:
  /a:
    get:
      responses: RESPONSES
`,
		expected: []string{"paths./a.get.responses"},
	},
	{
		name: "3.0.3",
		spec: `
openapi: 3.0.3
info: {title: T, version: "1"}
paths:
  /a:
    get:
      callbacks:
        cb:
          '{$request.body#/u}':
            post:
              responses: RESPONSES
      responses: RESPONSES
`,
		expected: []string{
			"paths./a.get.callbacks.cb.{$request.body#/u}.post.responses",
			"paths./a.get.responses",
		},
	},
	{
		name: "3.1.0",
		spec: `
openapi: 3.1.0
info: {title: T, version: "1"}
paths:
  /a:
    get:
      callbacks:
        cb:
          '{$request.body#/u}':
            post:
              responses: RESPONSES
      responses: RESPONSES
webhooks:
  hook:
    post:
      responses: RESPONSES
components:
  pathItems:
    pi:
      get:
        responses: RESPONSES
`,
		expected: []string{
			"components.pathItems.pi.get.responses",
			"paths./a.get.callbacks.cb.{$request.body#/u}.post.responses",
			"paths./a.get.responses",
			"webhooks.hook.post.responses",
		},
	},
	{
		name: "3.2.0",
		spec: `
openapi: 3.2.0
info: {title: T, version: "1"}
paths:
  /a:
    get:
      callbacks:
        cb:
          '{$request.body#/u}':
            additionalOperations:
              PURGE:
                responses: RESPONSES
      responses: RESPONSES
    additionalOperations:
      PURGE:
        responses: RESPONSES
webhooks:
  hook:
    additionalOperations:
      PURGE:
        responses: RESPONSES
components:
  pathItems:
    pi:
      query:
        responses: RESPONSES
`,
		expected: []string{
			"components.pathItems.pi.query.responses",
			"paths./a.additionalOperations.PURGE.responses",
			"paths./a.get.callbacks.cb.{$request.body#/u}.additionalOperations.PURGE.responses",
			"paths./a.get.responses",
			"webhooks.hook.additionalOperations.PURGE.responses",
		},
	},
}

// emptyResponsesPaths returns the paths of every empty-Responses error the
// document produces, in the order the validator reports them.
func emptyResponsesPaths(t *testing.T, spec string) []string {
	t.Helper()

	result := validateSpec(t, spec)
	var paths []string
	for _, e := range result.Errors {
		if strings.Contains(e.Message, emptyResponsesMarker) {
			paths = append(paths, e.Path)
		}
	}
	return paths
}

// TestEmptyResponsesObjectIsAnError covers a Responses Object holding no
// response: every version says it MUST contain at least one response code. An
// object holding only specification extensions holds none either, since an
// extension is not a response. Each version is checked at every position that
// version admits an operation, because the rule has to follow the operation
// wherever it appears rather than a single traversal.
func TestEmptyResponsesObjectIsAnError(t *testing.T) {
	for _, tc := range emptyResponsesSpecs {
		for _, body := range []string{"{}", "{x-a: 1}"} {
			t.Run(tc.name+"/"+body, func(t *testing.T) {
				spec := strings.ReplaceAll(tc.spec, "RESPONSES", body)

				assert.ElementsMatch(t, tc.expected, emptyResponsesPaths(t, spec))
			})
		}
	}
}

// TestNonEmptyResponsesObjectIsAccepted is the counterpart. `default` alone is a
// response (the specification's own examples use it alone), as is a status code
// and a range. Without these the test above would pass for a check that flagged
// every Responses Object.
func TestNonEmptyResponsesObjectIsAccepted(t *testing.T) {
	bodies := map[string]string{
		"default":            `{default: {description: d}}`,
		"status code":        `{"200": {description: d}}`,
		"range":              `{"2XX": {description: d}}`,
		"code and extension": `{"200": {description: d}, x-a: 1}`,
	}
	for _, tc := range emptyResponsesSpecs {
		for name, body := range bodies {
			if tc.name == "2.0" && name == "range" {
				continue // wildcard ranges begin at 3.0
			}
			t.Run(tc.name+"/"+name, func(t *testing.T) {
				spec := strings.ReplaceAll(tc.spec, "RESPONSES", body)

				assert.Empty(t, emptyResponsesPaths(t, spec))
			})
		}
	}
}

// TestAbsentResponsesIsNotAnEmptyResponsesObject covers `responses` left out or
// null. That is an absent object, which 2.0 and 3.0.x report as a missing
// required field and 3.1 and later admit, so this rule says nothing about it.
func TestAbsentResponsesIsNotAnEmptyResponsesObject(t *testing.T) {
	for _, spec := range []string{
		"openapi: 3.1.0\ninfo: {title: T, version: \"1\"}\npaths:\n  /a:\n    get: {}\n",
		"openapi: 3.1.0\ninfo: {title: T, version: \"1\"}\npaths:\n  /a:\n    get:\n      responses:\n",
		"swagger: \"2.0\"\ninfo: {title: T, version: \"1\"}\npaths:\n  /a:\n    get: {}\n",
	} {
		assert.Empty(t, emptyResponsesPaths(t, spec), spec)
	}
}

// TestEmptyResponsesObjectBuiltInGo covers a document that never went through a
// decoder. A Responses with nil maps is the empty object, and one holding only
// Extra is too.
func TestEmptyResponsesObjectBuiltInGo(t *testing.T) {
	for name, responses := range map[string]*parser.Responses{
		"zero value": {},
		"extension":  {Extra: map[string]any{"x-a": 1}},
	} {
		t.Run(name, func(t *testing.T) {
			doc := &parser.OAS3Document{
				OpenAPI:    "3.1.0",
				OASVersion: parser.OASVersion310,
				Info:       &parser.Info{Title: "T", Version: "1"},
				Paths:      parser.Paths{"/a": {Get: &parser.Operation{Responses: responses}}},
			}
			result, err := New().ValidateParsed(parser.ParseResult{Document: doc, OASVersion: parser.OASVersion310})
			require.NoError(t, err)

			var paths []string
			for _, e := range result.Errors {
				if strings.Contains(e.Message, emptyResponsesMarker) {
					paths = append(paths, e.Path)
				}
			}
			assert.Equal(t, []string{"paths./a.get.responses"}, paths)
		})
	}
}

// TestEmptyResponsesObjectDoesNotAlsoWarnAboutSuccess covers strict mode, which
// warns when an operation defines no successful response. An empty object is
// already an error, and a second message about the same object adds nothing.
func TestEmptyResponsesObjectDoesNotAlsoWarnAboutSuccess(t *testing.T) {
	spec := `
openapi: 3.1.0
info: {title: T, version: "1"}
paths:
  /a:
    get:
      summary: empty
      responses: {}
  /b:
    get:
      summary: no success
      responses:
        "404": {description: Not Found}
`
	warnings := strings.Join(warningsWithStrict(t, spec, true), "\n")

	assert.NotContains(t, warnings, "paths./a.get.responses")
	assert.Contains(t, warnings, "paths./b.get.responses: Operation should define at least one successful response")
}

// The parser's structure check finds the same fault for the operations under
// paths and webhooks. validate reports it once, at the Responses Object with its
// specification link, and not a second time under "document".
func TestEmptyResponsesIsReportedOnce(t *testing.T) {
	for name, spec := range map[string]string{
		"3.0 paths": `
openapi: 3.0.3
info: {title: T, version: "1"}
paths:
  /a:
    get:
      description: d
      responses: {}
`,
		"2.0 paths": `
swagger: "2.0"
info: {title: T, version: "1"}
paths:
  /a:
    get:
      description: d
      responses: {}
`,
		"3.1 webhooks": `
openapi: 3.1.0
info: {title: T, version: "1"}
webhooks:
  hook:
    post:
      description: d
      responses: {}
`,
	} {
		t.Run(name, func(t *testing.T) {
			result := validateSpec(t, spec)
			var found []ValidationError
			for _, e := range result.Errors {
				if strings.Contains(e.Message, emptyResponsesMarker) {
					found = append(found, e)
				}
			}
			require.Len(t, found, 1, "errors: %v", result.Errors)
			assert.NotEqual(t, "document", found[0].Path)
			assert.NotEmpty(t, found[0].SpecRef)
		})
	}
}
