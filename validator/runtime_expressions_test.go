package validator

import (
	"strconv"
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

const undeclaredMarker = "does not declare"

func undeclaredPaths(t *testing.T, spec string) []string {
	t.Helper()

	var paths []string
	for _, e := range validateSpec(t, spec).Errors {
		if strings.Contains(e.Message, undeclaredMarker) {
			paths = append(paths, e.Path)
		}
	}
	return paths
}

// TestExpressionNamingAnUndeclaredParameterIsAnError covers the specification's
// MUST: "Request parameters MUST be declared in the parameters section of the
// parent operation or they cannot be evaluated". The documents declare no
// parameter anywhere, so every request expression that has a parent operation
// is reported. A link under components has none, so it is not.
func TestExpressionNamingAnUndeclaredParameterIsAnError(t *testing.T) {
	const value, key = `$request.query.nope`, `{$request.query.nope}`

	for _, tc := range runtimeExpressionDocs {
		t.Run(tc.name, func(t *testing.T) {
			spec := strings.NewReplacer("VALUE", value, "KEY", key).Replace(tc.spec)

			var expected []string
			for _, p := range tc.expected(key) {
				if !strings.HasPrefix(p, "components.") || strings.HasPrefix(p, "components.pathItems.") {
					expected = append(expected, p)
				}
			}
			assert.ElementsMatch(t, expected, undeclaredPaths(t, spec))
		})
	}
}

// TestExpressionsThatNeedNoDeclarationAreAccepted: the body and the response are
// not request parameters, and the specification's own `$request.header.accept`
// example names a header it also says SHALL be ignored as a parameter, so
// Accept, Content-Type and Authorization cannot be declared.
func TestExpressionsThatNeedNoDeclarationAreAccepted(t *testing.T) {
	for _, tc := range runtimeExpressionDocs {
		for _, value := range []string{
			`$request.body#/x`, `$response.body#/x`, `$response.header.Server`, `$response.query.q`,
			`$request.header.accept`, `$request.header.Content-Type`, `$request.header.AUTHORIZATION`,
			`$url`, `$method`, `$statusCode`,
		} {
			t.Run(tc.name+"/"+value, func(t *testing.T) {
				spec := strings.NewReplacer("VALUE", value, "KEY", `{`+value+`}`).Replace(tc.spec)

				assert.Empty(t, undeclaredPaths(t, spec))
			})
		}
	}
}

// TestDeclaredParametersSatisfyAnExpression covers how a declaration is found:
// the path item's parameters and the operation's, a $ref to a component, the
// name's case (a header token is not case-sensitive, a query or path name is),
// and the location.
func TestDeclaredParametersSatisfyAnExpression(t *testing.T) {
	spec := `
openapi: 3.0.3
info: {title: T, version: "1"}
paths:
  /pets/{id}:
    parameters:
      - {name: id, in: path, required: true, schema: {type: string}}
    get:
      parameters:
        - {name: limit, in: query, schema: {type: integer}}
        - {name: X-Trace, in: header, schema: {type: string}}
        - $ref: '#/components/parameters/Shared'
      responses:
        "200":
          description: OK
          links:
            l:
              operationId: x
              parameters:
                declaredAtPathItem: $request.path.id
                declaredQuery: $request.query.limit
                declaredByRef: $request.query.shared
                headerAnyCase: $request.header.x-trace
                inText: '/pets/{$request.path.id}?limit={$request.query.limit}'
                undeclaredPath: $request.path.pet
                undeclaredQuery: $request.query.nope
                queryIsCaseSensitive: $request.query.Limit
                wrongLocation: $request.header.limit
                undeclaredHeader: $request.header.X-Other
components:
  parameters:
    Shared: {name: shared, in: query, schema: {type: string}}
`
	assert.ElementsMatch(t, []string{
		"paths./pets/{id}.get.responses.200.links.l.parameters.undeclaredPath",
		"paths./pets/{id}.get.responses.200.links.l.parameters.undeclaredQuery",
		"paths./pets/{id}.get.responses.200.links.l.parameters.queryIsCaseSensitive",
		"paths./pets/{id}.get.responses.200.links.l.parameters.wrongLocation",
		"paths./pets/{id}.get.responses.200.links.l.parameters.undeclaredHeader",
	}, undeclaredPaths(t, spec))
}

// TestAQuerystringParameterCanSupplyAnyQueryName covers OAS 3.2's
// `in: querystring`, which carries the whole query string as one parameter, so a
// query name cannot be called undeclared.
func TestAQuerystringParameterCanSupplyAnyQueryName(t *testing.T) {
	spec := `
openapi: 3.2.0
info: {title: T, version: "1"}
paths:
  /a:
    get:
      parameters:
        - name: qs
          in: querystring
          content: {application/x-www-form-urlencoded: {schema: {type: object}}}
      responses:
        "200":
          description: OK
          links:
            l: {operationId: x, parameters: {a: $request.query.anything, b: $request.path.nope}}
`
	assert.Equal(t, []string{"paths./a.get.responses.200.links.l.parameters.b"}, undeclaredPaths(t, spec))
}

// TestAnUnresolvedParameterMeansTheDeclarationIsUnknown covers a parameter whose
// $ref cannot be followed: it might declare the name, so the expression is not
// reported as undeclared.
func TestAnUnresolvedParameterMeansTheDeclarationIsUnknown(t *testing.T) {
	spec := `
openapi: 3.0.3
info: {title: T, version: "1"}
paths:
  /a:
    get:
      parameters:
        - $ref: 'other.yaml#/components/parameters/Q'
      responses:
        "200":
          description: OK
          links:
            l: {operationId: x, parameters: {a: $request.query.q}}
`
	assert.Empty(t, undeclaredPaths(t, spec))
}

// TestALinkReferenceIgnoresItsSiblings: a Link entry holding `$ref` is a
// Reference Object, whose other properties SHALL be ignored, so a malformed one
// beside the `$ref` is not reported.
func TestALinkReferenceIgnoresItsSiblings(t *testing.T) {
	spec := `
openapi: 3.0.3
info: {title: T, version: "1"}
paths:
  /a:
    get:
      responses:
        "200":
          description: OK
          links:
            l:
              $ref: '#/components/links/Shared'
              parameters: {a: $request.heder.X, b: $request.query.nope}
              requestBody: $request.heder.X
components:
  links:
    Shared: {operationId: x}
`
	assert.Empty(t, runtimeExpressionPaths(t, spec))
	assert.Empty(t, undeclaredPaths(t, spec))
}

// TestPathItemParametersDeclareForEveryOperationPosition: a parameter declared on
// the path item serves each operation under it, wherever that path item sits.
func TestPathItemParametersDeclareForEveryOperationPosition(t *testing.T) {
	spec := `
openapi: 3.2.0
info: {title: T, version: "1"}
paths:
  /a:
    parameters: [{name: p, in: query, schema: {type: string}}]
    get:
      callbacks:
        cb:
          '{$request.query.p}':
            parameters: [{name: cbp, in: query, schema: {type: string}}]
            post:
              responses:
                "200":
                  description: OK
                  links:
                    l: {operationId: x, parameters: {declared: $request.query.cbp, undeclared: $request.query.p}}
            additionalOperations:
              PURGE:
                responses:
                  "200":
                    description: OK
                    links:
                      l: {operationId: x, parameters: {declared: $request.query.cbp, undeclared: $request.query.p}}
      responses:
        "200":
          description: OK
          links:
            l: {operationId: x, parameters: {declared: $request.query.p, undeclared: $request.query.cbp}}
    additionalOperations:
      PURGE:
        responses:
          "200":
            description: OK
            links:
              l: {operationId: x, parameters: {declared: $request.query.p, undeclared: $request.query.cbp}}
webhooks:
  hook:
    parameters: [{name: wp, in: query, schema: {type: string}}]
    post:
      responses:
        "200":
          description: OK
          links:
            l: {operationId: x, parameters: {declared: $request.query.wp, undeclared: $request.query.p}}
components:
  pathItems:
    pi:
      parameters: [{name: cp, in: query, schema: {type: string}}]
      get:
        responses:
          "200":
            description: OK
            links:
              l: {operationId: x, parameters: {declared: $request.query.cp, undeclared: $request.query.p}}
`
	assert.ElementsMatch(t, []string{
		"paths./a.get.callbacks.cb.{$request.query.p}.post.responses.200.links.l.parameters.undeclared",
		"paths./a.get.callbacks.cb.{$request.query.p}.additionalOperations.PURGE.responses.200.links.l.parameters.undeclared",
		"paths./a.get.responses.200.links.l.parameters.undeclared",
		"paths./a.additionalOperations.PURGE.responses.200.links.l.parameters.undeclared",
		"webhooks.hook.post.responses.200.links.l.parameters.undeclared",
		"components.pathItems.pi.get.responses.200.links.l.parameters.undeclared",
	}, undeclaredPaths(t, spec))
}

// TestReusableComponentsAreCheckedAgainstTheOperationUsingThem: a link, a callback
// or a response written once under components and reached by `$ref` reads the
// request of whichever operation uses it, so its `$request` expressions have to
// name parameters that operation declares. The same component can pass in one
// operation and fail in another.
func TestReusableComponentsAreCheckedAgainstTheOperationUsingThem(t *testing.T) {
	spec := `
openapi: 3.1.0
info: {title: T, version: "1"}
paths:
  /declares:
    get:
      parameters: [{name: q, in: query, schema: {type: string}}]
      callbacks:
        byRef: {$ref: '#/components/callbacks/C'}
      responses:
        "200":
          description: OK
          links:
            byRef: {$ref: '#/components/links/L'}
        "201": {$ref: '#/components/responses/R'}
  /missing:
    get:
      callbacks:
        byRef: {$ref: '#/components/callbacks/C'}
      responses:
        "200":
          description: OK
          links:
            byRef: {$ref: '#/components/links/L'}
        "201": {$ref: '#/components/responses/R'}
components:
  links:
    L: {operationId: x, parameters: {a: $request.query.q}, requestBody: '{$request.query.q}'}
  callbacks:
    C:
      '{$request.query.q}':
        post: {responses: {"200": {description: OK}}}
  responses:
    R:
      description: OK
      links:
        inner: {operationId: x, parameters: {a: $request.query.q}}
`
	assert.ElementsMatch(t, []string{
		"paths./missing.get.callbacks.byRef.$ref",
		"paths./missing.get.responses.200.links.byRef.$ref",
		"paths./missing.get.responses.200.links.byRef.$ref",
		"paths./missing.get.responses.201.$ref",
	}, undeclaredPaths(t, spec))
}

// TestAReferenceThatDoesNotResolveAddsNothing: a dangling reference is reported
// by the reference check, and this rule does not guess at what it held.
func TestAReferenceThatDoesNotResolveAddsNothing(t *testing.T) {
	spec := `
openapi: 3.1.0
info: {title: T, version: "1"}
paths:
  /a:
    get:
      callbacks:
        byRef: {$ref: '#/components/callbacks/Nope'}
        looping: {$ref: '#/components/callbacks/LoopA'}
      responses:
        "200":
          description: OK
          links:
            byRef: {$ref: '#/components/links/Nope'}
        "201": {$ref: 'other.yaml#/R'}
components:
  callbacks:
    LoopA: {$ref: '#/components/callbacks/LoopB'}
    LoopB: {$ref: '#/components/callbacks/LoopA'}
`
	assert.Empty(t, undeclaredPaths(t, spec))
}

// TestAResponseReferenceIgnoresItsSiblingLinks: like a Link, a Response holding
// `$ref` is a Reference Object whose other properties SHALL be ignored.
func TestAResponseReferenceIgnoresItsSiblingLinks(t *testing.T) {
	spec := `
openapi: 3.0.3
info: {title: T, version: "1"}
paths:
  /a:
    get:
      responses:
        "200":
          $ref: '#/components/responses/R'
          links:
            l: {operationId: x, parameters: {a: $request.heder.X, b: $request.query.nope}}
components:
  responses:
    R: {description: OK}
`
	assert.Empty(t, runtimeExpressionPaths(t, spec))
	assert.Empty(t, undeclaredPaths(t, spec))
}

// TestReferencesToReusableLinksAreFollowed covers how a link reference is read:
// through a chain of references, through a percent-encoded name, and without
// looping on a cycle.
func TestReferencesToReusableLinksAreFollowed(t *testing.T) {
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
            chained: {$ref: '#/components/links/First'}
            encoded: {$ref: '#/components/links/Fin%61l'}
            cyclic: {$ref: '#/components/links/LoopA'}
        "201": {$ref: '#/components/responses/Outer'}
components:
  links:
    First: {$ref: '#/components/links/Second'}
    Second: {$ref: '#/components/links/Final'}
    Final: {operationId: x, parameters: {a: $request.query.nope}}
    LoopA: {$ref: '#/components/links/LoopB'}
    LoopB: {$ref: '#/components/links/LoopA'}
  responses:
    Outer: {$ref: '#/components/responses/Inner'}
    Inner:
      description: OK
      links:
        l: {operationId: x, parameters: {a: $request.query.nope}}
`
	assert.ElementsMatch(t, []string{
		"paths./a.get.responses.200.links.chained.$ref",
		"paths./a.get.responses.200.links.encoded.$ref",
		"paths./a.get.responses.201.$ref",
	}, undeclaredPaths(t, spec))
}

// TestAReferenceChainIsFollowedToItsEnd covers the bound on a reference to a
// reference: a link reached by eight lookups is read, one reached by nine is
// left alone, and a callback written under components as an alias of another is
// followed to the callback itself.
func TestAReferenceChainIsFollowedToItsEnd(t *testing.T) {
	spec := func(hops int) string {
		var links strings.Builder
		for i := 1; i < hops; i++ {
			links.WriteString("    L" + strconv.Itoa(i) + ": {$ref: '#/components/links/L" + strconv.Itoa(i+1) + "'}\n")
		}
		links.WriteString("    L" + strconv.Itoa(hops) + ": {operationId: x, parameters: {a: $request.query.nope}}\n")
		return `
openapi: 3.1.0
info: {title: T, version: "1"}
paths:
  /a:
    get:
      callbacks:
        viaAlias: {$ref: '#/components/callbacks/Alias'}
      responses:
        "200":
          description: OK
          links:
            l: {$ref: '#/components/links/L1'}
components:
  callbacks:
    Alias: {$ref: '#/components/callbacks/Real'}
    Real:
      '{$request.query.nope}':
        post: {responses: {"200": {description: OK}}}
  links:
` + links.String()
	}

	eight := undeclaredPaths(t, spec(8))
	assert.Contains(t, eight, "paths./a.get.responses.200.links.l.$ref")
	assert.Contains(t, eight, "paths./a.get.callbacks.viaAlias.$ref")

	nine := undeclaredPaths(t, spec(9))
	assert.NotContains(t, nine, "paths./a.get.responses.200.links.l.$ref")
	assert.Contains(t, nine, "paths./a.get.callbacks.viaAlias.$ref")
}

// TestAbsentPiecesAreSkipped covers a document with no `components` at all, a
// null link and a null parameter in a list: each is a state a decoder can
// produce, and none holds an expression to check.
func TestAbsentPiecesAreSkipped(t *testing.T) {
	spec := `
openapi: 3.1.0
info: {title: T, version: "1"}
paths:
  /a:
    get:
      parameters:
        - null
        - {name: q, in: query, schema: {type: string}}
      callbacks:
        byRef: {$ref: '#/components/callbacks/X'}
        nothing: null
      responses:
        "200":
          description: OK
          links:
            nothing: null
            byRef: {$ref: '#/components/links/X'}
            declared: {operationId: x, parameters: {a: $request.query.q}}
        "201": {$ref: '#/components/responses/X'}
`
	assert.Empty(t, undeclaredPaths(t, spec))
}

// TestAResponseReferenceCycleEnds covers a response that refers back to itself
// through another: the walk is bounded, so it ends and reports nothing.
func TestAResponseReferenceCycleEnds(t *testing.T) {
	spec := `
openapi: 3.1.0
info: {title: T, version: "1"}
paths:
  /a:
    get:
      responses:
        "200": {$ref: '#/components/responses/A'}
components:
  responses:
    A: {$ref: '#/components/responses/B'}
    B: {$ref: '#/components/responses/A'}
`
	assert.Empty(t, undeclaredPaths(t, spec))
}

// TestCallbackExtensionsAreNotKeysToRead: a Callback Object may carry `x-`
// extensions beside its expressions, and an extension's name is not one, even
// when it contains `{$`. A real key beside it is still read.
func TestCallbackExtensionsAreNotKeysToRead(t *testing.T) {
	spec := `
openapi: 3.1.0
info: {title: T, version: "1"}
paths:
  /a:
    get:
      callbacks:
        inline:
          x-{$foo}: null
          x-{$request.query.nope}: {note: kept}
          '{$request.query.nope}':
            post: {responses: {"200": {description: OK}}}
        byRef: {$ref: '#/components/callbacks/C'}
      responses: {"200": {description: OK}}
components:
  callbacks:
    C:
      x-{$request.query.nope}: null
      '{$request.query.fine}':
        post: {responses: {"200": {description: OK}}}
`
	assert.Empty(t, runtimeExpressionPaths(t, spec))
	assert.ElementsMatch(t, []string{
		"paths./a.get.callbacks.inline.{$request.query.nope}",
		"paths./a.get.callbacks.byRef.$ref",
	}, undeclaredPaths(t, spec))
}
