package validator

import (
	"strings"
	"testing"

	"github.com/erraggy/oastools/parser"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A Link's local operationRef has to lead to an Operation Object. #868.

const linkHolder = `
openapi: 3.2.0
info: {title: t, version: "1"}
paths:
  /pets/{id}:
    parameters:
      - {name: id, in: path, required: true, schema: {type: string}}
    get:
      operationId: getPet
      responses:
        "200":
          description: ok
          links:
            next: %LINK%
    additionalOperations:
      COPY:
        responses: {"200": {description: ok}}
  /subscribe:
    post:
      callbacks:
        onEvent:
          '{$request.body#/url}':
            post:
              responses: {"200": {description: ok}}
      responses: {"200": {description: ok}}
webhooks:
  created:
    post:
      responses: {"200": {description: ok}}
components:
  links:
    shared: {operationId: getPet}
  pathItems:
    Ping:
      get:
        responses: {"200": {description: ok}}
  callbacks:
    Done:
      '{$request.body#/url}':
        post:
          responses: {"200": {description: ok}}
`

const linkPath = "paths./pets/{id}.get.responses.200.links.next"

func validateLinkDoc(t *testing.T, doc string) *ValidationResult {
	t.Helper()
	parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(doc)))
	require.NoError(t, err)
	result, err := New().ValidateParsed(*parsed)
	require.NoError(t, err)
	return result
}

func operationRefErrors(result *ValidationResult) []ValidationError {
	var found []ValidationError
	for _, e := range result.Errors {
		if strings.HasPrefix(e.Message, "operationRef ") {
			found = append(found, e)
		}
	}
	return found
}

func TestLinkOperationRef(t *testing.T) {
	tests := []struct {
		name string
		ref  string
		ok   bool
	}{
		{"operation", "#/paths/~1pets~1%7Bid%7D/get", true},
		{"operation with a raw brace", "#/paths/~1pets~1{id}/get", true},
		{"operation with an encoded separator", "#/paths%2F~1subscribe%2Fpost", true},
		{"additional operation", "#/paths/~1pets~1%7Bid%7D/additionalOperations/COPY", true},
		{"webhook operation", "#/webhooks/created/post", true},
		{"operation of a path item component", "#/components/pathItems/Ping/get", true},
		{"operation in a callback", "#/paths/~1subscribe/post/callbacks/onEvent/%7B$request.body%23~1url%7D/post", true},
		{"operation in a callback component", "#/components/callbacks/Done/%7B$request.body%23~1url%7D/post", true},
		{"relative reference", "./other.yaml#/paths/~1gone/get", true},
		{"absolute URL", "https://example.com/api.yaml#/paths/~1gone/get", true},
		{"missing path", "#/paths/~1missing/get", false},
		{"missing method", "#/paths/~1subscribe/get", false},
		{"path item", "#/paths/~1subscribe", false},
		{"path parameters", "#/paths/~1pets~1%7Bid%7D/parameters", false},
		{"responses of an operation", "#/paths/~1subscribe/post/responses", false},
		{"info object", "#/info", false},
		{"component link", "#/components/links/shared", false},
		{"additionalOperations map", "#/paths/~1pets~1%7Bid%7D/additionalOperations", false},
		{"fragment that is not a pointer", "#getPet", false},
		{"whole document", "#", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			doc := strings.Replace(linkHolder, "%LINK%", "{operationRef: '"+tt.ref+"'}", 1)
			result := validateLinkDoc(t, doc)
			if tt.ok {
				assert.Empty(t, result.Errors)
				return
			}
			require.Len(t, result.Errors, 1)
			got := result.Errors[0]
			assert.Equal(t, linkPath, got.Path)
			assert.Equal(t, "operationRef", got.Field)
			assert.Equal(t, tt.ref, got.Value)
			assert.Contains(t, got.Message, "does not name an operation in the document")
		})
	}
}

// What stands beside a $ref SHALL be ignored, and a component is reported where
// it is declared, not at each use.
func TestLinkOperationRefOfAReferencedLink(t *testing.T) {
	doc := strings.Replace(linkHolder, "%LINK%",
		"{$ref: '#/components/links/shared', operationRef: '#/paths/~1missing/get'}", 1)
	assert.Empty(t, operationRefErrors(validateLinkDoc(t, doc)))

	doc = strings.Replace(doc, "shared: {operationId: getPet}", "shared: {operationRef: '#/paths/~1missing/get'}", 1)
	found := operationRefErrors(validateLinkDoc(t, doc))
	require.Len(t, found, 1)
	assert.Equal(t, "components.links.shared", found[0].Path)
}

// A link is checked in every response that holds one.
func TestLinkOperationRefPositions(t *testing.T) {
	const response = `{description: ok, links: {bad: {operationRef: '#/paths/~1missing/get'}}}`
	const doc = `
openapi: 3.1.0
info: {title: t, version: "1"}
paths:
  /a:
    get:
      callbacks:
        onEvent:
          '{$request.query.url}':
            post:
              responses: {"200": ` + response + `}
      parameters:
        - {name: url, in: query, schema: {type: string}}
      responses:
        default: ` + response + `
webhooks:
  created:
    post:
      responses: {"200": ` + response + `}
components:
  responses:
    Shared: ` + response + `
`
	found := operationRefErrors(validateLinkDoc(t, doc))
	paths := make([]string, 0, len(found))
	for _, e := range found {
		paths = append(paths, e.Path)
	}
	assert.ElementsMatch(t, []string{
		"paths./a.get.callbacks.onEvent.{$request.query.url}.post.responses.200.links.bad",
		"paths./a.get.responses.default.links.bad",
		"webhooks.created.post.responses.200.links.bad",
		"components.responses.Shared.links.bad",
	}, paths)
}

// A "%" in a path template is part of its name when the pointer leads there as
// written, so the decoded spelling is not what the reference names.
func TestLinkOperationRefToAPathThatHoldsAPercent(t *testing.T) {
	doc := strings.Replace(linkHolder, "paths:\n", "paths:\n  /x%2Fget: {}\n", 1)

	result := validateLinkDoc(t, strings.Replace(doc, "%LINK%", "{operationRef: '#/paths/~1x%2Fget'}", 1))

	assert.Len(t, operationRefErrors(result), 1)
}

// Beside a response's $ref its links are ignored, so nothing follows them.
func TestLinkOperationRefBesideAResponseReference(t *testing.T) {
	result := validateLinkDoc(t, `
openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /a:
    get:
      responses:
        "200":
          $ref: '#/components/responses/R'
          links:
            bad: {operationRef: '#/paths/~1missing/get'}
components:
  responses:
    R: {description: ok}
`)

	assert.Empty(t, operationRefErrors(result))
}

// Many links can share one long operationRef, through a YAML alias for one, and
// it is followed once for all of them.
func TestLinksSharingALongOperationRefFollowItOnce(t *testing.T) {
	name := strings.Repeat("a", 100_000)
	operation := &parser.Operation{Responses: &parser.Responses{}}
	doc := &parser.OAS3Document{Paths: parser.Paths{"/" + name: {Get: operation}}}
	long := strings.Repeat("%61", len(name))

	for ref, want := range map[string]bool{
		"#/paths/~1" + long + "/get":  true,
		"#/paths/~1" + long + "/post": false,
	} {
		index := newRefIndex(doc, 0)
		require.Equal(t, want, index.resolvesToOperation(ref))

		allocs := testing.AllocsPerRun(100, func() {
			if index.resolvesToOperation(ref) != want {
				t.Error("the answer changed")
			}
		})

		assert.Zero(t, allocs)
	}
}
