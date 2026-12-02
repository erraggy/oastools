package converter

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/erraggy/oastools/parser"
)

// cookieExplodeIssues converts spec to target and returns the paths of the issues
// reporting a cookie parameter that 3.2.1 refuses.
func cookieExplodeIssues(t *testing.T, spec, target string) []string {
	t.Helper()

	parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(spec)))
	require.NoError(t, err)

	result, err := New().ConvertParsed(*parsed, target)
	require.NoError(t, err)

	var paths []string
	for _, issue := range result.Issues {
		if strings.Contains(issue.Message, "cookie parameter has 'explode: false'") {
			paths = append(paths, issue.Path)
		}
	}
	return paths
}

// 3.2.1 made `explode: false` invalid on a cookie parameter, and every earlier
// version accepts it, so an upgrade can turn a valid document into an invalid one
// while still reporting success.
func TestUpgradeReportsCookieExplodeFalse(t *testing.T) {
	const spec = `
openapi: 3.0.3
info:
  title: API
  version: 1.0.0
paths:
  /a:
    parameters:
      - {name: shared, in: cookie, style: form, explode: false, schema: {type: array, items: {type: string}}}
    get:
      parameters:
        - {name: opt, in: cookie, explode: false, schema: {type: string}}
        - {name: exploded, in: cookie, explode: true, schema: {type: string}}
        - {name: unset, in: cookie, schema: {type: string}}
        - {name: q, in: query, explode: false, schema: {type: array, items: {type: string}}}
      responses:
        "200": {description: ok}
components:
  parameters:
    shared:
      name: shared
      in: cookie
      style: cookie
      explode: false
      schema: {type: string}
`

	t.Run("to 3.2.1 reports each offending parameter", func(t *testing.T) {
		assert.ElementsMatch(t,
			[]string{
				"paths./a.parameters[0]",
				"paths./a.get.parameters[0]",
				"components.parameters.shared",
			},
			cookieExplodeIssues(t, spec, "3.2.1"))
	})

	t.Run("to 3.2.0 reports nothing", func(t *testing.T) {
		assert.Empty(t, cookieExplodeIssues(t, spec, "3.2.0"))
	})

	t.Run("to 3.1.0 reports nothing", func(t *testing.T) {
		assert.Empty(t, cookieExplodeIssues(t, spec, "3.1.0"))
	})
}

func TestUpgradeCookieExplodeReachesCallbacksAndWebhooks(t *testing.T) {
	const spec = `
openapi: 3.1.0
info:
  title: API
  version: 1.0.0
paths:
  /a:
    post:
      callbacks:
        done:
          "{$request.body#/url}":
            post:
              parameters:
                - {name: c, in: cookie, explode: false, schema: {type: string}}
              responses:
                "200": {description: ok}
      responses:
        "200": {description: ok}
webhooks:
  hook:
    post:
      parameters:
        - {name: w, in: cookie, explode: false, schema: {type: string}}
      responses:
        "200": {description: ok}
`
	assert.ElementsMatch(t,
		[]string{
			"paths./a.post.callbacks.done.{$request.body#/url}.post.parameters[0]",
			"webhooks.hook.post.parameters[0]",
		},
		cookieExplodeIssues(t, spec, "3.2.1"))
}

// A 3.2.1 source already carries the rule, so converting it reports nothing new.
func TestCookieExplodeNotReportedFor321Source(t *testing.T) {
	const spec = `
openapi: 3.2.1
info:
  title: API
  version: 1.0.0
paths:
  /a:
    get:
      parameters:
        - {name: c, in: cookie, explode: false, schema: {type: string}}
      responses:
        "200": {description: ok}
`
	assert.Empty(t, cookieExplodeIssues(t, spec, "3.2.1"))
}

// The rule has to reach every place a Parameter Object can live, including the
// 3.2 positions (components.pathItems, additionalOperations) and the ones a
// document reuses by reference (components.callbacks).
func TestUpgradeCookieExplodeReachesEveryPosition(t *testing.T) {
	const spec = `
openapi: 3.2.0
info:
  title: API
  version: 1.0.0
paths:
  /nil: null
  /a:
    additionalOperations:
      PURGE:
        parameters:
          - {name: p, in: cookie, explode: false, schema: {type: string}}
        responses:
          "200": {description: ok}
components:
  pathItems:
    shared:
      parameters:
        - {name: s, in: cookie, explode: false, schema: {type: string}}
  callbacks:
    done:
      "{$request.body#/url}":
        post:
          parameters:
            - {name: c, in: cookie, explode: false, schema: {type: string}}
          responses:
            "200": {description: ok}
    empty: null
`
	assert.ElementsMatch(t,
		[]string{
			"paths./a.additionalOperations.PURGE.parameters[0]",
			"components.pathItems.shared.parameters[0]",
			"components.callbacks.done.{$request.body#/url}.post.parameters[0]",
		},
		cookieExplodeIssues(t, spec, "3.2.1"))
}

// Only the combinations the rule names are reported: a parameter described with
// `content` has no style to explode, and any other style is not a cookie style.
func TestUpgradeCookieExplodeSkipsWhatTheRuleDoesNotName(t *testing.T) {
	const spec = `
openapi: 3.1.0
info:
  title: API
  version: 1.0.0
paths:
  /a:
    get:
      parameters:
        - name: viaContent
          in: cookie
          explode: false
          content:
            application/json:
              schema: {type: string}
        - {name: otherStyle, in: cookie, style: simple, explode: false, schema: {type: string}}
        - {name: defaultExplode, in: cookie, schema: {type: string}}
      responses:
        "200": {description: ok}
`
	assert.Empty(t, cookieExplodeIssues(t, spec, "3.2.1"))
}

// The detector ranges over maps, so without a sort the same document reported
// its issues in a different order on each run.
func TestCookieExplodeIssuesAreOrdered(t *testing.T) {
	spec := `
openapi: 3.2.0
info: {title: t, version: "1"}
paths:
  /a:
    get:
      parameters:
        - {name: c, in: cookie, explode: false, schema: {type: string}}
      responses: {"200": {description: ok}}
  /b:
    get:
      parameters:
        - {name: c, in: cookie, explode: false, schema: {type: string}}
      responses: {"200": {description: ok}}
  /c:
    get:
      parameters:
        - {name: c, in: cookie, explode: false, schema: {type: string}}
      responses: {"200": {description: ok}}
components:
  parameters:
    p1: {name: p, in: cookie, explode: false, schema: {type: string}}
    p2: {name: q, in: cookie, explode: false, schema: {type: string}}
`
	want := cookieExplodeIssues(t, spec, "3.2.1")
	require.Len(t, want, 5)
	assert.IsIncreasing(t, want[:3])
	for range 20 {
		assert.Equal(t, want, cookieExplodeIssues(t, spec, "3.2.1"))
	}
}
