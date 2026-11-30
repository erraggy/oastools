package validator

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

const runtimeExpressionMarker = "runtime expression"

// runtimeExpressionSpec places a Link carrying VALUE as a parameter and as a
// request body, and a Callback keyed KEY, at every position the version admits
// them. The operation under components.pathItems and the additionalOperations
// entry exist only where the version has them.
const runtimeExpressionBase = `
info: {title: T, version: "1"}
paths:
  /pets/{id}:
    get:
      callbacks:
        cb:
          'KEY':
            post:
              responses:
                "200":
                  description: OK
                  links:
                    inner: {operationId: x, parameters: {id: 'VALUE'}, requestBody: 'VALUE'}
      responses:
        "200":
          description: OK
          links:
            l: {operationId: x, parameters: {id: 'VALUE'}, requestBody: 'VALUE'}
components:
  links:
    cl: {operationId: x, parameters: {id: 'VALUE'}, requestBody: 'VALUE'}
  responses:
    r:
      description: d
      links:
        l: {operationId: x, parameters: {id: 'VALUE'}}
  callbacks:
    ccb:
      'KEY':
        post:
          responses: {"200": {description: OK}}
`

const (
	runtimeExpressionWebhooks = `
webhooks:
  hook:
    post:
      responses:
        "200":
          description: OK
          links:
            l: {operationId: x, parameters: {id: 'VALUE'}, requestBody: 'VALUE'}
`
	runtimeExpressionPathItems = `
  pathItems:
    pi:
      get:
        responses:
          "200":
            description: OK
            links:
              l: {operationId: x, parameters: {id: 'VALUE'}, requestBody: 'VALUE'}
`
	runtimeExpressionAdditional = `
    additionalOperations:
      PURGE:
        responses:
          "200":
            description: OK
            links:
              l: {operationId: x, parameters: {id: 'VALUE'}, requestBody: 'VALUE'}
`
)

func linkPaths(prefix string) []string {
	return []string{prefix + ".links.l.parameters.id", prefix + ".links.l.requestBody"}
}

// runtimeExpressionBasePaths is every position the 3.0 document has.
func runtimeExpressionBasePaths(key string) []string {
	return append([]string{
		"paths./pets/{id}.get.callbacks.cb." + key,
		"paths./pets/{id}.get.callbacks.cb." + key + ".post.responses.200.links.inner.parameters.id",
		"paths./pets/{id}.get.callbacks.cb." + key + ".post.responses.200.links.inner.requestBody",
		"components.callbacks.ccb." + key,
		"components.links.cl.parameters.id",
		"components.links.cl.requestBody",
		"components.responses.r.links.l.parameters.id",
	}, linkPaths("paths./pets/{id}.get.responses.200")...)
}

var runtimeExpressionDocs = []struct {
	name     string
	spec     string
	expected func(key string) []string
}{
	{
		name:     "3.0.3",
		spec:     "openapi: 3.0.3" + runtimeExpressionBase,
		expected: runtimeExpressionBasePaths,
	},
	{
		name: "3.1.0",
		spec: "openapi: 3.1.0" + runtimeExpressionBase + runtimeExpressionWebhooks,
		expected: func(key string) []string {
			return append(runtimeExpressionBasePaths(key), linkPaths("webhooks.hook.post.responses.200")...)
		},
	},
	{
		name: "3.1.0 with component path items",
		spec: strings.Replace("openapi: 3.1.0"+runtimeExpressionBase, "\n  callbacks:", runtimeExpressionPathItems+"  callbacks:", 1),
		expected: func(key string) []string {
			return append(runtimeExpressionBasePaths(key), linkPaths("components.pathItems.pi.get.responses.200")...)
		},
	},
	{
		name: "3.2.0",
		spec: strings.Replace("openapi: 3.2.0"+runtimeExpressionBase, "\ncomponents:", runtimeExpressionAdditional+"components:", 1),
		expected: func(key string) []string {
			return append(runtimeExpressionBasePaths(key), linkPaths("paths./pets/{id}.additionalOperations.PURGE.responses.200")...)
		},
	},
}

func runtimeExpressionPaths(t *testing.T, spec string) []string {
	t.Helper()

	var paths []string
	for _, e := range validateSpec(t, spec).Errors {
		if strings.Contains(e.Message, runtimeExpressionMarker) {
			paths = append(paths, e.Path)
		}
	}
	return paths
}

// TestMalformedRuntimeExpressionsAreErrors covers every position a Link Object
// or a Callback Object appears in. The rule has to follow the object, not one
// traversal: a callback's own operations hold links, a webhook holds an
// operation, and components hold links and callbacks outside any operation.
func TestMalformedRuntimeExpressionsAreErrors(t *testing.T) {
	const badValue, badKey = `$request.heder.X-Trace`, `{$request.body#/url`

	for _, tc := range runtimeExpressionDocs {
		t.Run(tc.name, func(t *testing.T) {
			spec := strings.NewReplacer("VALUE", badValue, "KEY", badKey).Replace(tc.spec)

			assert.ElementsMatch(t, tc.expected(badKey), runtimeExpressionPaths(t, spec))
		})
	}
}

// TestWellFormedRuntimeExpressionsAndConstantsAreAccepted is the counterpart: a
// real expression, an embedded one, and a plain constant (which a Link
// parameter and a Callback key may both be) must not be reported.
func TestWellFormedRuntimeExpressionsAndConstantsAreAccepted(t *testing.T) {
	for _, tc := range runtimeExpressionDocs {
		for _, pair := range [][2]string{
			{`$request.path.id`, `{$request.body#/url}`},
			{`$response.body#/id`, `$request.query.queryUrl`},
			{`/pets/{$request.path.id}`, `http://x/{$request.body#/a}/{$request.body#/b}`},
			{`constant`, `https://example.org/hook`},
			{`$5.00`, `{id}`},
		} {
			t.Run(tc.name+"/"+pair[0], func(t *testing.T) {
				spec := strings.NewReplacer("VALUE", pair[0], "KEY", pair[1]).Replace(tc.spec)

				assert.Empty(t, runtimeExpressionPaths(t, spec))
			})
		}
	}
}

// TestNonStringLinkValuesAreLiterals covers a Link value that is not a string.
// `Any | {expression}` makes it a literal, and only a string can be an
// expression, so a number, a boolean or an object holding a string that looks
// like one is left alone.
func TestNonStringLinkValuesAreLiterals(t *testing.T) {
	spec := `
openapi: 3.1.0
info: {title: T, version: "1"}
paths:
  /a:
    get:
      responses:
        "200":
          description: OK
          links:
            l:
              operationId: x
              parameters:
                number: 5
                flag: true
                nothing: null
                list: ['$request.heder.X']
              requestBody: {key: '$request.heder.X'}
`
	assert.Empty(t, runtimeExpressionPaths(t, spec))
}
