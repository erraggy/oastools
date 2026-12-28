package differ

import (
	"fmt"
	"strings"
	"testing"

	"github.com/erraggy/oastools/parser"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// refSite is the path of the schema respDoc writes.
const refSite = "document.paths./a.get.responses[200].content.application/json.schema"

const refComponents = `
components:
  schemas:
    Str: {type: string}
    Twin: {type: string}
    Int: {type: integer}
    Alias: {$ref: "#/components/schemas/Str"}
    LoopA: {$ref: "#/components/schemas/LoopB"}
    LoopB: {$ref: "#/components/schemas/LoopA"}
    Described: {$ref: "#/components/schemas/Str", description: d}
    Base: {type: object, required: [a], properties: {a: {type: string}}}
    a/b: {type: string}
    ReadOnlyStr: {$ref: "#/components/schemas/Str", readOnly: true}
    DescribedToo: {$ref: "#/components/schemas/Str", description: d}
    Titled: {type: string, description: t}
    Closed: {type: object, required: [a], properties: {a: {type: string}}, additionalProperties: false}
    BaseTwin: {type: object, required: [a], properties: {a: {type: string}}}
    BaseInt: {type: object, required: [a], properties: {a: {type: integer}}}
    Sealed: {type: object, properties: {a: {type: string}}, unevaluatedProperties: false}
    Narrowed: {$ref: "#/components/schemas/Str", maxLength: 5}
    Null:
`

// respDoc is a document of the given version with one response schema.
func respDoc(version, schema string) string {
	return `
openapi: ` + version + `
info: {title: T, version: "1"}
paths:
  /a:
    get:
      responses:
        "200": {description: ok, content: {application/json: {schema: ` + schema + `}}}
` + refComponents
}

func ref(name string) string { return `{$ref: "#/components/schemas/` + name + `"}` }

// A $ref is a way of writing: what is reported is the difference between what
// stands at a place in each document (#580).
func TestDiffSchemaRefs(t *testing.T) {
	tests := []struct {
		name           string
		version        string
		source, target string
		want           []string
	}{
		{"retargeted", "3.1.0", ref("Str"), ref("Int"),
			[]string{"error modified " + refSite + ".$ref", "error modified " + refSite + ".type"}},
		{"retargeted to a twin", "3.1.0", ref("Str"), ref("Twin"), nil},
		{"moved behind a ref", "3.1.0", `{type: string}`, ref("Str"), nil},
		{"written out from a ref", "3.1.0", ref("Str"), `{type: string}`, nil},
		{"inline to a different ref", "3.1.0", `{type: integer}`, ref("Str"),
			[]string{"error added " + refSite + ".$ref", "error modified " + refSite + ".type"}},
		{"ref to a different inline", "3.1.0", ref("Str"), `{type: integer}`,
			[]string{"error removed " + refSite + ".$ref", "error modified " + refSite + ".type"}},

		{"percent encoded name", "3.1.0", ref("Str"), ref("S%74r"), nil},
		{"encoded prefix", "3.1.0", ref("Str"), `{$ref: "#%2Fcomponents%2Fschemas%2FStr"}`, nil},
		{"escaped slash", "3.1.0", ref("a~1b"), `{type: string}`, nil},
		{"through an alias", "3.1.0", ref("Str"), ref("Alias"), nil},
		{"alias written out", "3.1.0", ref("Alias"), `{type: string}`, nil},

		{"external changed", "3.1.0", `{$ref: "a.yaml#/A"}`, `{$ref: "b.yaml#/B"}`,
			[]string{"error modified " + refSite + ".$ref"}},
		{"external unchanged", "3.1.0", `{$ref: "a.yaml#/A"}`, `{$ref: "a.yaml#/A"}`, nil},
		{"dangling", "3.1.0", ref("Str"), ref("Gone"),
			[]string{"error modified " + refSite + ".$ref"}},
		{"deeper than a component", "3.1.0", ref("Str"), ref("Base/properties/a"),
			[]string{"error modified " + refSite + ".$ref"}},
		{"anchor", "3.1.0", ref("Str"), `{$ref: "#str"}`,
			[]string{"error modified " + refSite + ".$ref"}},
		{"alias loop", "3.1.0", ref("Str"), ref("LoopA"),
			[]string{"error modified " + refSite + ".$ref"}},
		{"a component written with no value", "3.1.0", ref("Str"), ref("Null"),
			[]string{"error modified " + refSite + ".$ref"}},
		{"inline replaced by an external ref", "3.1.0", `{type: string, maxLength: 5}`, `{$ref: "a.yaml#/A"}`,
			[]string{"error added " + refSite + ".$ref"}},
		{"keywords beside external refs are compared", "3.1.0", `{$ref: "a.yaml#/A"}`, `{$ref: "b.yaml#/B", maxLength: 5}`,
			[]string{"error modified " + refSite + ".$ref", "warning added " + refSite + ".maxLength"}},
		{"alias loop unchanged", "3.1.0", ref("LoopA"), ref("LoopA"), nil},

		// From 3.1 the keywords beside a schema's $ref apply along with it. An
		// annotation is carried over to what the $ref names.
		{"description beside a ref hides no type change", "3.1.0", `{type: integer}`, `{$ref: "#/components/schemas/Str", description: d}`,
			[]string{"error added " + refSite + ".$ref", "error modified " + refSite + ".type", "info modified " + refSite + ".description"}},
		{"description moved beside a ref", "3.1.0", `{type: string, description: d}`, `{$ref: "#/components/schemas/Str", description: d}`, nil},
		{"title and deprecated moved beside a ref", "3.1.0", `{type: string, title: t, deprecated: true, readOnly: true}`,
			`{$ref: "#/components/schemas/Str", title: t, deprecated: true, readOnly: true}`, nil},
		{"the outermost annotation wins", "3.1.0", `{type: string, description: outer}`, `{$ref: "#/components/schemas/Described", description: outer}`, nil},
		{"annotation written twice", "3.1.0", `{type: string, description: u}`, `{$ref: "#/components/schemas/Titled", description: u}`, nil},
		{"a component that is a ref with a description", "3.1.0", ref("Described"), `{type: string, description: d}`, nil},
		{"keyword changed beside an unchanged ref", "3.1.0", ref("Str"), `{$ref: "#/components/schemas/Str", maxLength: 5}`,
			[]string{"warning added " + refSite + ".maxLength"}},

		// A constraint beside a $ref on one side only cannot be matched against a
		// schema written in place, so it is reported as breaking and not compared.
		{"constraint beside a ref", "3.1.0", `{type: string}`, `{$ref: "#/components/schemas/Str", maxLength: 5}`,
			[]string{"error added " + refSite + ".$ref"}},
		{"enum of nothing beside a ref", "3.1.0", `{type: string}`, `{$ref: "#/components/schemas/Str", enum: []}`,
			[]string{"error added " + refSite + ".$ref"}},
		{"closing a ref to an open object", "3.1.0", `{type: object, required: [a], properties: {a: {type: string}}, additionalProperties: false}`,
			`{$ref: "#/components/schemas/Base", additionalProperties: false}`,
			[]string{"error added " + refSite + ".$ref"}},
		{"extending a closed object", "3.1.0", `{type: object, required: [a, b], properties: {a: {type: string}, b: {type: string}}, additionalProperties: false}`,
			`{$ref: "#/components/schemas/Closed", required: [b], properties: {b: {type: string}}}`,
			[]string{"error added " + refSite + ".$ref"}},
		{"extending an unevaluated base", "3.1.0", `{type: object, properties: {a: {type: string}, b: {type: string}}, unevaluatedProperties: false}`,
			`{$ref: "#/components/schemas/Sealed", properties: {b: {type: string}}}`,
			[]string{"error added " + refSite + ".$ref"}},
		{"a component with a constraint beside its ref, written out", "3.1.0", ref("Narrowed"), `{type: string, maxLength: 5}`,
			[]string{"error removed " + refSite + ".$ref"}},

		// With a $ref on both sides, the targets and what stands beside them are
		// each compared.
		{"retargeted to a twin with the same constraint beside", "3.1.0", `{$ref: "#/components/schemas/Base", additionalProperties: false}`,
			`{$ref: "#/components/schemas/BaseTwin", additionalProperties: false}`, nil},
		{"a constraint beside does not hide the targets", "3.1.0", `{$ref: "#/components/schemas/Str", maxLength: 200}`,
			`{$ref: "#/components/schemas/Int", maxLength: 200}`,
			[]string{"error modified " + refSite + ".$ref", "error modified " + refSite + ".type"}},
		{"a property refined beside does not hide the targets", "3.1.0", `{$ref: "#/components/schemas/Base", properties: {a: {description: d}}}`,
			`{$ref: "#/components/schemas/BaseInt", properties: {a: {description: d}}}`,
			[]string{"error modified " + refSite + ".$ref", "error modified " + refSite + ".properties.a.type"}},
		// An annotation on a component that only stands for another is part of what
		// a $ref to it means, from 3.1.
		{"retargeted to an alias with an annotation", "3.1.0", ref("Alias"), ref("ReadOnlyStr"),
			[]string{"warning modified " + refSite + ".$ref", "warning modified " + refSite + ".readOnly"}},
		{"retargeted to an alias with the same annotation", "3.1.0", ref("Described"), ref("DescribedToo"), nil},
		{"3.0 ignores an annotation on an alias", "3.0.3", ref("ReadOnlyStr"), `{type: string}`, nil},
		{"3.0 ignores an annotation on a retargeted alias", "3.0.3", ref("Alias"), ref("ReadOnlyStr"), nil},
		{"3.0 ignores keywords beside a source ref", "3.0.3", `{$ref: "#/components/schemas/Str", maxLength: 5}`, `{type: string}`, nil},
		{"3.0 ignores keywords beside a ref", "3.0.3", `{type: string}`, `{$ref: "#/components/schemas/Str", maxLength: 5}`, nil},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			source, target := respDoc(tt.version, tt.source), respDoc(tt.version, tt.target)
			assert.ElementsMatch(t, tt.want, gradedSummaries(diffCaseSpecs(t, source, target)))
			assert.Empty(t, diffCaseSpecs(t, source, source).Changes)
			assert.Empty(t, diffCaseSpecs(t, target, target).Changes)
		})
	}
}

// Each kind of object a $ref can stand for is followed.
func TestDiffRefsOfEachKind(t *testing.T) {
	const components = `
components:
  responses:
    A: {description: ok, content: {application/json: {schema: {type: string}}}}
    B: {description: ok, content: {application/json: {schema: {type: integer}}}}
  requestBodies:
    A: {content: {application/json: {schema: {type: string}}}}
    B: {required: true, content: {application/json: {schema: {type: string}}}}
  headers:
    A: {schema: {type: string}}
    B: {schema: {type: integer}}
  links:
    A: {operationId: one}
    B: {operationId: two}
  pathItems:
    A: {get: {responses: {"200": {description: ok}}}}
    B: {post: {responses: {"200": {description: ok}}}}
  mediaTypes:
    A: {schema: {type: string}}
    B: {schema: {type: integer}}
`
	const head = `
openapi: 3.2.0
info: {title: T, version: "1"}
paths:
`
	const op = head + "  /a:\n    post:\n      responses:\n        \"204\": {description: ok}\n      "
	const resp = head + "  /a:\n    get:\n      responses:\n        \"200\": "

	tests := []struct {
		name string
		// use writes a document with a $ref to the named component.
		use  func(name string) string
		path string
		want []string
	}{
		{"response", func(n string) string { return resp + `{$ref: "#/components/responses/` + n + `"}` },
			"document.paths./a.get.responses[200]",
			[]string{"error modified .$ref", "error modified .content.application/json.schema.type"}},
		{"request body", func(n string) string { return op + `requestBody: {$ref: "#/components/requestBodies/` + n + `"}` },
			"document.paths./a.post.requestBody",
			[]string{"error modified .$ref", "error modified .required"}},
		{"header", func(n string) string {
			return resp + `{description: ok, headers: {X-A: {$ref: "#/components/headers/` + n + `"}}}`
		}, "document.paths./a.get.responses[200].headers.X-A",
			[]string{"error modified .$ref", "error modified .schema.type"}},
		{"link", func(n string) string {
			return resp + `{description: ok, links: {next: {$ref: "#/components/links/` + n + `"}}}`
		}, "document.paths./a.get.responses[200].links.next",
			[]string{"warning modified .$ref", "warning modified .operationId"}},
		{"path item", func(n string) string { return head + `  /a: {$ref: "#/components/pathItems/` + n + `"}` },
			"document.paths./a",
			[]string{"error modified .$ref", "error removed .get", "info added .post"}},
		{"media type", func(n string) string {
			return resp + `{description: ok, content: {application/json: {$ref: "#/components/mediaTypes/` + n + `"}}}`
		}, "document.paths./a.get.responses[200].content.application/json",
			[]string{"error modified .$ref", "error modified .schema.type"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			source, target := tt.use("A")+components, tt.use("B")+components
			want := make([]string, len(tt.want))
			for i, w := range tt.want {
				want[i] = strings.Replace(w, " .", " "+tt.path+".", 1)
			}
			assert.ElementsMatch(t, want, gradedSummaries(diffCaseSpecs(t, source, target)))
			assert.Empty(t, diffCaseSpecs(t, source, source).Changes)
		})
	}
}

// A pair of components is compared once, at the first place in path order, and
// every place it stands carries the gravest severity found.
func TestDiffRefPairComparedOnce(t *testing.T) {
	doc := func(name string) string {
		return `
openapi: 3.1.0
info: {title: T, version: "1"}
paths:
  /c:
    post:
      requestBody: {content: {application/json: {schema: {$ref: "#/components/schemas/` + name + `"}}}}
      responses: {"204": {description: ok}}
  /a:
    post:
      requestBody: {content: {application/json: {schema: {$ref: "#/components/schemas/` + name + `"}}}}
      responses: {"204": {description: ok}}
  /b:
    post:
      requestBody: {content: {application/json: {schema: {$ref: "#/components/schemas/` + name + `"}}}}
      responses: {"204": {description: ok}}
components:
  schemas:
    Old: {type: object, properties: {owner: {$ref: "#/components/schemas/Str"}}}
    New: {type: object, properties: {owner: {$ref: "#/components/schemas/Int"}}}
    Str: {type: string}
    Int: {type: integer}
`
	}
	at := func(path string) string {
		return "document.paths." + path + ".post.requestBody.content.application/json.schema"
	}

	result := diffCaseSpecs(t, doc("Old"), doc("New"))
	require.Equal(t, []string{
		"error modified " + at("/a") + ".$ref",
		"error modified " + at("/a") + ".properties.owner.$ref",
		"error modified " + at("/a") + ".properties.owner.type",
		"error modified " + at("/b") + ".$ref",
		"error modified " + at("/c") + ".$ref",
	}, gradedSummaries(result))
	for _, change := range result.Changes[3:] {
		assert.Contains(t, change.Message, at("/a"), change.Path)
	}
	assert.NotContains(t, result.Changes[0].Message, "listed at")
}

// Components that refer to themselves are compared once like any other.
func TestDiffRecursiveRefPair(t *testing.T) {
	doc := func(name string) string {
		return respDoc("3.1.0", `{$ref: "#/components/schemas/`+name+`"}`) + `
    Node: {type: object, properties: {next: {$ref: "#/components/schemas/Node"}, v: {type: string}}}
    Tree: {type: object, properties: {next: {$ref: "#/components/schemas/Tree"}, v: {type: integer}}}
`
	}
	assert.ElementsMatch(t, []string{
		"error modified " + refSite + ".$ref",
		"error modified " + refSite + ".properties.v.type",
		"error modified " + refSite + ".properties.next.$ref",
	}, gradedSummaries(diffCaseSpecs(t, doc("Node"), doc("Tree"))))
}

// An alias repointed is reported where it is declared, not where it is used.
func TestDiffRepointedAlias(t *testing.T) {
	source := respDoc("3.1.0", ref("Alias"))
	target := strings.Replace(source, `Alias: {$ref: "#/components/schemas/Str"}`, `Alias: {$ref: "#/components/schemas/Int"}`, 1)
	assert.ElementsMatch(t, []string{
		"error modified document.components.schemas.Alias.$ref",
		"error modified document.components.schemas.Alias.type",
	}, gradedSummaries(diffCaseSpecs(t, source, target)))
}

func TestDiffWebhookBehindRef(t *testing.T) {
	const head = `
openapi: 3.1.0
info: {title: T, version: "1"}
components:
  pathItems:
    P: {get: {responses: {"200": {description: ok}}}}
webhooks:
`
	result := diffCaseSpecs(t, head+`  w: {post: {responses: {"200": {description: ok}}}}`, head+`  w: {$ref: "#/components/pathItems/P"}`)
	assert.ElementsMatch(t, []string{
		"error added document.webhooks.w.$ref",
		"error removed document.webhooks.w.post",
		"info added document.webhooks.w.get",
	}, gradedSummaries(result))
}

// A 2.0 and a 3.x document name the same component under different prefixes, and
// only a cross-version diff compares what the two names stand for.
func TestDiffRefsAcrossVersions(t *testing.T) {
	const oas2 = `
swagger: "2.0"
info: {title: T, version: "1"}
produces: [application/json]
paths:
  /a:
    get:
      responses:
        "200": {description: ok, schema: {$ref: "#/definitions/Pet"}}
definitions:
  Pet: {type: string}
`
	oas3 := func(petType string) string {
		return `
openapi: 3.0.3
info: {title: T, version: "1"}
paths:
  /a:
    get:
      responses:
        "200": {description: ok, content: {application/json: {schema: {$ref: "#/components/schemas/Pet"}}}}
components:
  schemas:
    Pet: {type: ` + petType + `}
`
	}

	same := diffCaseSpecs(t, oas2, oas3("string"))
	for _, change := range same.Changes {
		assert.NotContains(t, change.Path, "$ref")
		assert.NotContains(t, change.Path, "Pet")
	}

	changed := changeSummaries(diffCaseSpecs(t, oas2, oas3("integer")))
	assert.Contains(t, changed, "modified document.definitions.Pet.type")
	for _, summary := range changed {
		assert.NotContains(t, summary, "$ref")
	}
}

// A change to a shared parameter is reported where the parameter is declared,
// not again at every operation that takes it.
func TestDiffSharedParameterReportedOnce(t *testing.T) {
	doc := func(refName, aType string) string {
		return `
openapi: 3.0.3
info: {title: T, version: "1"}
paths:
  /a:
    get:
      parameters: [{$ref: "#/components/parameters/` + refName + `"}]
      responses: {"200": {description: ok}}
  /b:
    parameters: [{$ref: "#/components/parameters/A"}]
    get:
      responses: {"200": {description: ok}}
components:
  parameters:
    A: {name: q, in: query, schema: {type: ` + aType + `}}
    Other: {name: q, in: query, schema: {type: boolean}}
`
	}

	t.Run("changed", func(t *testing.T) {
		assert.Equal(t, []string{"error modified document.components.parameters.A.schema.type"},
			gradedSummaries(diffCaseSpecs(t, doc("A", "string"), doc("A", "integer"))))
	})
	t.Run("retargeted", func(t *testing.T) {
		assert.Equal(t, []string{"error modified document.paths./a.get.parameters[q:query].schema.type"},
			gradedSummaries(diffCaseSpecs(t, doc("A", "string"), doc("Other", "string"))))
	})
}

// The report does not depend on the order maps are read in.
func TestDiffRefsAreDeterministic(t *testing.T) {
	doc := func(first, second string) string {
		var paths strings.Builder
		for i := range 12 {
			fmt.Fprintf(&paths, "  /p%d:\n    get:\n      responses:\n        \"200\": {description: ok, content: {application/json: {schema: {$ref: \"#/components/schemas/%s\"}}}}\n        \"201\": {description: ok, content: {application/json: {schema: {$ref: \"#/components/schemas/%s\"}}}}\n", i, first, second)
		}
		return "openapi: 3.1.0\ninfo: {title: T, version: \"1\"}\npaths:\n" + paths.String() + refComponents
	}
	source, target := doc("Str", "Base"), doc("Int", "Str")
	first := diffCaseSpecs(t, source, target).Changes
	require.NotEmpty(t, first)
	for range 40 {
		require.Equal(t, first, diffCaseSpecs(t, source, target).Changes)
	}
}

// Schemas that all refer to each other cost one comparison for each pair, not
// one for each route to it.
func TestDiffRefsCostIsBounded(t *testing.T) {
	const count = 40
	doc := func(prefix string) *parser.ParseResult {
		var b strings.Builder
		b.WriteString("openapi: 3.1.0\ninfo: {title: T, version: \"1\"}\ncomponents:\n  schemas:\n")
		fmt.Fprintf(&b, "    Root: {$ref: \"#/components/schemas/%s0\"}\n", prefix)
		for i := range count {
			for _, p := range []string{"A", "B"} {
				fmt.Fprintf(&b, "    %s%d:\n      type: object\n      properties:\n", p, i)
				for j := range count {
					fmt.Fprintf(&b, "        f%d: {$ref: \"#/components/schemas/%s%d\"}\n", j, p, j)
				}
			}
		}
		parsed, err := parser.New().ParseBytes([]byte(b.String()))
		require.NoError(t, err)
		return parsed
	}
	source, target := doc("A"), doc("B")
	d := New()
	d.Mode = ModeBreaking

	allocs := testing.AllocsPerRun(1, func() {
		result, err := d.DiffParsed(*source, *target)
		require.NoError(t, err)
		require.Empty(t, result.Changes)
	})
	// One comparison of the 40 pairs reached, each with 40 properties.
	assert.Less(t, allocs, 100_000.0)
}

// A component spelled two ways is one component: its change is reported where it
// is declared and nowhere else.
func TestDiffRespelledRefToChangedComponent(t *testing.T) {
	for name, respelled := range map[string]string{"Str": "S%74r", "Described": "Describe%64"} {
		source := respDoc("3.1.0", ref(name))
		target := strings.Replace(respDoc("3.1.0", ref(respelled)),
			"Str: {type: string}", "Str: {type: integer}", 1)
		assert.Equal(t, []string{"error modified document.components.schemas.Str.type"},
			gradedSummaries(diffCaseSpecs(t, source, target)), name)
	}
}

// A request body's media type is graded by other rules than a response's, so one
// pair of media types is compared once for each.
func TestDiffMediaTypeRefInBothDirections(t *testing.T) {
	doc := func(name string) string {
		return `
openapi: 3.2.0
info: {title: T, version: "1"}
paths:
  /a:
    post:
      requestBody: {content: {application/json: {$ref: "#/components/mediaTypes/` + name + `"}}}
      responses:
        "200": {description: ok, content: {application/json: {$ref: "#/components/mediaTypes/` + name + `"}}}
components:
  mediaTypes:
    A: {schema: {type: string}}
    B: {}
`
	}
	const request = "document.paths./a.post.requestBody.content.application/json"
	const response = "document.paths./a.post.responses[200].content.application/json"
	assert.ElementsMatch(t, []string{
		"error modified " + request + ".$ref",
		"error added " + request + ".schema",
		"info modified " + response + ".$ref",
		"info added " + response + ".schema",
	}, gradedSummaries(diffCaseSpecs(t, doc("B"), doc("A"))))
}

// A pointer into a component, spelled alike after each version's prefix, is the
// same place in both documents.
func TestDiffDeepRefAcrossVersions(t *testing.T) {
	const oas2 = `
swagger: "2.0"
info: {title: T, version: "1"}
paths:
  /a:
    post:
      parameters: [{name: b, in: body, schema: {$ref: "#/definitions/Pet/properties/n"}}]
      responses: {"204": {description: ok}}
definitions:
  Pet: {type: object, properties: {n: {type: string}}}
`
	const oas3 = `
openapi: 3.0.3
info: {title: T, version: "1"}
paths:
  /a:
    post:
      parameters: [{name: b, in: body, schema: {$ref: "#/components/schemas/Pet/properties/n"}}]
      responses: {"204": {description: ok}}
components:
  schemas:
    Pet: {type: object, properties: {n: {type: string}}}
`
	for _, change := range diffCaseSpecs(t, oas2, oas3).Changes {
		assert.NotContains(t, change.Path, "$ref")
	}
}

func TestDiffSharedParameterReportedOnceOAS2(t *testing.T) {
	doc := func(paramType string) string {
		return `
swagger: "2.0"
info: {title: T, version: "1"}
paths:
  /a:
    get:
      parameters: [{$ref: "#/parameters/Q"}]
      responses: {"200": {description: ok}}
parameters:
  Q: {name: q, in: query, type: ` + paramType + `}
`
	}
	assert.Equal(t, []string{"error modified document.parameters.Q.type"},
		gradedSummaries(diffCaseSpecs(t, doc("string"), doc("integer"))))
}

// A $ref to an entry written with no value names nothing to compare.
func TestDiffRefToBlankComponent(t *testing.T) {
	doc := func(name string) string {
		return `
openapi: 3.1.0
info: {title: T, version: "1"}
paths:
  /a:
    get:
      responses:
        "200": {$ref: "#/components/responses/` + name + `"}
components:
  responses:
    A: {description: ok}
    Blank:
`
	}
	assert.Equal(t, []string{"error modified document.paths./a.get.responses[200].$ref"},
		gradedSummaries(diffCaseSpecs(t, doc("A"), doc("Blank"))))
}

// A place with keywords beside its $ref is its own pair, not that of the places
// naming the same components without them.
func TestDiffRefWithSiblingsIsItsOwnPair(t *testing.T) {
	doc := func(first, second string) string {
		return `
openapi: 3.1.0
info: {title: T, version: "1"}
paths:
  /a:
    get:
      responses:
        "200": {description: ok, content: {application/json: {schema: ` + first + `}}}
        "201": {description: ok, content: {application/json: {schema: ` + second + `}}}
` + refComponents
	}
	result := diffCaseSpecs(t, doc(ref("Int"), ref("Int")), doc(ref("Str"), `{$ref: "#/components/schemas/Str", maxLength: 5}`))
	assert.Contains(t, gradedSummaries(result),
		"warning added document.paths./a.get.responses[201].content.application/json.schema.maxLength")
}

// Places with the same keywords beside the same $refs are one pair.
func TestDiffRefsWithSameSiblingsComparedOnce(t *testing.T) {
	doc := func(name string) string {
		use := `{$ref: "#/components/schemas/` + name + `", description: d}`
		return respDoc("3.1.0", `{type: object, properties: {p: `+use+`, q: `+use+`}}`)
	}
	assert.ElementsMatch(t, []string{
		"error modified " + refSite + ".properties.p.$ref",
		"error modified " + refSite + ".properties.p.type",
		"error modified " + refSite + ".properties.q.$ref",
	}, gradedSummaries(diffCaseSpecs(t, doc("Str"), doc("Int"))))
}

// chainDoc declares two rings of schemas, each naming the next, and one response
// naming the first of one of them. A pair of the two is met one level deeper than
// the last, as many times as the rings take to line up again.
func chainDoc(use string, first, second int) string {
	var b strings.Builder
	b.WriteString(respDoc("3.1.0", `{$ref: "#/components/schemas/`+use+`0"}`))
	for _, ring := range []struct {
		name  string
		size  int
		extra string
	}{{"A", first, ", required: [n]"}, {"B", second, ""}} {
		for i := range ring.size {
			fmt.Fprintf(&b, "    %s%d: {type: object%s, properties: {n: {$ref: \"#/components/schemas/%s%d\"}}}\n",
				ring.name, i, ring.extra, ring.name, (i+1)%ring.size)
		}
	}
	return b.String()
}

// References are followed only so deep, so a small document cannot make the
// report grow with the square of its pairs.
func TestDiffRefDepthIsBounded(t *testing.T) {
	result := diffCaseSpecs(t, chainDoc("A", 50, 49), chainDoc("B", 50, 49))
	assert.Less(t, len(result.Changes), 200)
	var stopped bool
	for _, change := range result.Changes {
		assert.Less(t, len(change.Path), 600)
		if strings.Contains(change.Message, "not compared") {
			stopped = true
			assert.Equal(t, SeverityError, change.Severity)
		}
	}
	assert.True(t, stopped, "the report says where it stopped")
	assert.True(t, result.HasBreakingChanges)
}

// Many places written out, each replaced by a $ref to one large schema, stop
// being listed at a bound.
func TestDiffRefDifferencesAreBounded(t *testing.T) {
	doc := func(schema, big string) string {
		var b strings.Builder
		b.WriteString("openapi: 3.1.0\ninfo: {title: T, version: \"1\"}\ncomponents:\n  schemas:\n    Big:\n      type: object\n      properties:\n")
		for i := range 600 {
			fmt.Fprintf(&b, "        f%d: {type: %s}\n", i, big)
		}
		for i := range 600 {
			fmt.Fprintf(&b, "    P%d: %s\n", i, schema)
		}
		return b.String()
	}
	result := diffCaseSpecs(t, doc("{type: object}", "string"), doc(ref("Big"), "string"))
	assert.Less(t, len(result.Changes), maxRefChanges+2000)
	assert.Contains(t, result.Changes[len(result.Changes)-1].Message+result.Changes[0].Message, "$ref")
}

// A chain of references, each only another name for the next, is read only so far.
func TestDiffRefChainIsBounded(t *testing.T) {
	doc := func(use string) string {
		var b strings.Builder
		b.WriteString(respDoc("3.1.0", use))
		for i := range 40 {
			fmt.Fprintf(&b, "    R%d: {$ref: \"#/components/schemas/R%d\", description: d%d}\n", i, (i+1)%40, i)
		}
		return b.String()
	}
	source, target := doc(ref("Str")), doc(ref("R0"))
	assert.Equal(t, []string{"error modified " + refSite + ".$ref"},
		gradedSummaries(diffCaseSpecs(t, source, target)))

	// A chain with an end is not read past the bound either.
	end := func(doc string) string {
		return strings.Replace(doc, `R39: {$ref: "#/components/schemas/R0", description: d39}`, `R39: {type: string}`, 1)
	}
	assert.Equal(t, []string{"error modified " + refSite + ".$ref"},
		gradedSummaries(diffCaseSpecs(t, end(source), end(target))))
	assert.Less(t, testing.AllocsPerRun(1, func() { diffCaseSpecs(t, source, target) }), 50_000.0)
}

// Between versions only a definition both documents declare is compared: a
// conversion renames and moves definitions, which is no change on the wire.
func TestDiffDefinitionsOnOneSideAcrossVersions(t *testing.T) {
	const oas2 = `
swagger: "2.0"
info: {title: T, version: "1"}
paths: {}
definitions:
  Old@v1: {type: string}
`
	const oas3 = `
openapi: 3.0.3
info: {title: T, version: "1"}
paths: {}
components:
  schemas:
    Old_v1: {type: string}
`
	result := diffCaseSpecs(t, oas2, oas3)
	for _, change := range result.Changes {
		assert.NotContains(t, change.Path, "Old")
	}
}

// The specification leaves the fields beside a Path Item $ref undefined, so one
// with operations there is not compared with a Path Item written out.
func TestDiffPathItemRefWithOperationsBeside(t *testing.T) {
	const head = `
openapi: 3.1.0
info: {title: T, version: "1"}
components:
  pathItems:
    A: {get: {responses: {"200": {description: ok}}}}
paths:
`
	source := head + `  /a: {get: {responses: {"200": {description: ok}}}, post: {responses: {"200": {description: ok}}}}`
	target := head + `  /a: {$ref: "#/components/pathItems/A", post: {responses: {"200": {description: ok}}}}`
	assert.Equal(t, []string{"error added document.paths./a.$ref"}, gradedSummaries(diffCaseSpecs(t, source, target)))
}

// A pair is as grave as what it leads to, through pairs met before it too.
func TestDiffRefSeverityThroughTwoPairs(t *testing.T) {
	doc := func(n string) string {
		return `
openapi: 3.1.0
info: {title: T, version: "1"}
paths:
  /a:
    get:
      responses:
        "200": {description: ok, content: {application/json: {schema: {$ref: "#/components/schemas/Y` + n + `"}}}}
        "201": {description: ok, content: {application/json: {schema: {$ref: "#/components/schemas/X` + n + `"}}}}
components:
  schemas:
    X1: {type: object, properties: {q: {$ref: "#/components/schemas/Y1"}}}
    X2: {type: object, properties: {q: {$ref: "#/components/schemas/Y2"}}}
    Y1: {type: object, properties: {p: {$ref: "#/components/schemas/Z1"}}}
    Y2: {type: object, properties: {p: {$ref: "#/components/schemas/Z2"}}}
    Z1: {type: string}
    Z2: {type: integer}
`
	}
	assert.Contains(t, gradedSummaries(diffCaseSpecs(t, doc("1"), doc("2"))),
		"error modified document.paths./a.get.responses[201].content.application/json.schema.$ref")
}

// Extensions beside a $ref and in its target are not two constraints.
func TestDiffRefExtensionBesideAndInTarget(t *testing.T) {
	doc := func(schema string) string {
		return respDoc("3.1.0", schema) + `
    Ext: {type: string, x-a: 1}
`
	}
	result := diffCaseSpecs(t, doc(`{type: string, x-a: 2}`), doc(`{$ref: "#/components/schemas/Ext", x-a: 2}`))
	assert.Empty(t, result.Changes)
}

// A document built in Go names no version, and is read as the newest.
func TestRefDocOfUnknownVersionReadsSiblings(t *testing.T) {
	assert.True(t, newRefDoc(parser.ParseResult{Document: &parser.OAS3Document{}}).besideSchemaRef)
	assert.False(t, newRefDoc(parser.ParseResult{Document: &parser.OAS3Document{}, OASVersion: parser.OASVersion303}).besideSchemaRef)
}

// Severity reaches every place in one pass over the pairs, however long the
// chain of pairs that lead to one another.
func TestDiffRefSeverityAlongALongChain(t *testing.T) {
	const length = 3000
	doc := func(leaf string) *parser.ParseResult {
		var b strings.Builder
		b.WriteString("openapi: 3.1.0\ninfo: {title: T, version: \"1\"}\ncomponents:\n  schemas:\n")
		fmt.Fprintf(&b, "    A%d: {type: string}\n    B%d: {type: %s}\n", length, length, leaf)
		for i := range length {
			// Each H names an A in one document and its B in the other, so every
			// pair (A, B) stands where the documents hold it, and leads to the next.
			for _, side := range []string{"A", "B"} {
				fmt.Fprintf(&b, "    %s%d: {type: object, properties: {n: {$ref: \"#/components/schemas/%s%d\"}}}\n", side, i, side, i+1)
			}
			name := "A"
			if leaf == "integer" {
				name = "B"
			}
			// Named so that path order runs against the order of the chain.
			fmt.Fprintf(&b, "    H%05d: {$ref: \"#/components/schemas/%s%d\"}\n", length-i, name, i)
		}
		parsed, err := parser.New().ParseBytes([]byte(b.String()))
		require.NoError(t, err)
		return parsed
	}
	d := New()
	d.Mode = ModeBreaking
	result, err := d.DiffParsed(*doc("string"), *doc("integer"))
	require.NoError(t, err)
	var errors int
	for _, change := range result.Changes {
		// The line at each H itself, not those found inside its pair.
		if strings.HasPrefix(change.Path, "document.components.schemas.H") && strings.Count(change.Path, ".") == 4 {
			assert.Equal(t, SeverityError, change.Severity, change.Path)
			errors++
		}
	}
	assert.Equal(t, length, errors)
}

// A Path Item $ref with only a summary beside it is compared as any other.
func TestDiffPathItemRefWithSummaryBeside(t *testing.T) {
	const head = `
openapi: 3.1.0
info: {title: T, version: "1"}
components:
  pathItems:
    A: {get: {responses: {"200": {description: ok}}}}
paths:
`
	source := head + `  /a: {get: {responses: {"200": {description: ok}}}}`
	target := head + `  /a: {$ref: "#/components/pathItems/A", summary: s}`
	assert.Empty(t, diffCaseSpecs(t, source, target).Changes)
}

// A schema written out inside a component stands in every pair that component is
// part of, so each place with annotations of its own is its own pair.
func TestDiffRefAnnotationsAgainstOneWrittenSchema(t *testing.T) {
	doc := func(first, second string) string {
		return `
openapi: 3.1.0
info: {title: T, version: "1"}
paths:
  /x:
    get:
      responses:
        "200": {description: ok, content: {application/json: {schema: {$ref: "#/components/schemas/` + first + `"}}}}
        "201": {description: ok, content: {application/json: {schema: {$ref: "#/components/schemas/` + second + `"}}}}
components:
  schemas:
    Str: {type: string}
    C: {type: object, properties: {p: {type: string, description: a}}}
    D1: {type: object, properties: {p: {$ref: "#/components/schemas/Str", description: a}}}
    D2: {type: object, properties: {p: {$ref: "#/components/schemas/Str", description: b}}}
`
	}
	assert.Contains(t, gradedSummaries(diffCaseSpecs(t, doc("C", "C"), doc("D1", "D2"))),
		"info modified document.paths./x.get.responses[201].content.application/json.schema.properties.p.description")
}

// The order of allOf, anyOf and oneOf means nothing, so an entry is compared
// with the one naming the same component, wherever it stands.
func TestDiffComposedRefsPairedByName(t *testing.T) {
	doc := func(keyword, list string) string {
		return respDoc("3.1.0", `{`+keyword+`: [`+list+`]}`) + `
    Cat: {type: object, required: [meow], properties: {meow: {type: string}}}
    Dog: {type: object, required: [bark], properties: {bark: {type: integer}}}
    Bird: {type: object, required: [chirp], properties: {chirp: {type: boolean}}}
`
	}
	list := func(names ...string) string {
		for i, name := range names {
			names[i] = ref(name)
		}
		return strings.Join(names, ", ")
	}
	added := map[string]string{"allOf": "info", "anyOf": "error", "oneOf": "error"}
	removed := map[string]string{"allOf": "error", "anyOf": "info", "oneOf": "error"}

	for keyword := range added {
		t.Run(keyword, func(t *testing.T) {
			at := refSite + "." + keyword
			two := doc(keyword, list("Cat", "Dog"))
			assert.Empty(t, diffCaseSpecs(t, two, doc(keyword, list("Dog", "Cat"))).Changes)
			assert.Equal(t, []string{added[keyword] + " added " + at + "[0]"},
				gradedSummaries(diffCaseSpecs(t, two, doc(keyword, list("Bird", "Cat", "Dog")))))
			assert.Equal(t, []string{removed[keyword] + " removed " + at + "[0]"},
				gradedSummaries(diffCaseSpecs(t, doc(keyword, list("Bird", "Cat", "Dog")), two)))
			// A name listed twice is two entries.
			assert.Equal(t, []string{added[keyword] + " added " + at + "[2]"},
				gradedSummaries(diffCaseSpecs(t, two, doc(keyword, list("Dog", "Cat", "Dog")))))
			assert.Equal(t, []string{removed[keyword] + " removed " + at + "[2]"},
				gradedSummaries(diffCaseSpecs(t, doc(keyword, list("Dog", "Cat", "Dog")), two)))
			// The entries no name pairs are compared in the order they come.
			retargeted := gradedSummaries(diffCaseSpecs(t, two, doc(keyword, list("Dog", "Bird"))))
			assert.Contains(t, retargeted, "error modified "+at+"[0].$ref")
			assert.NotContains(t, strings.Join(retargeted, "\n"), at+"[1]")
			// Written out in the same order, nothing changes.
			assert.Empty(t, diffCaseSpecs(t, two, doc(keyword,
				`{type: object, required: [meow], properties: {meow: {type: string}}}, `+ref("Dog"))).Changes)
		})
	}
}

func TestDiffComposedRefsAcrossVersions(t *testing.T) {
	const oas2 = `
swagger: "2.0"
info: {title: T, version: "1"}
paths:
  /a:
    post:
      parameters: [{name: b, in: body, schema: {allOf: [{$ref: "#/definitions/A"}, {$ref: "#/definitions/B"}]}}]
      responses: {"204": {description: ok}}
definitions:
  A: {type: object}
  B: {type: string}
`
	const oas3 = `
openapi: 3.0.3
info: {title: T, version: "1"}
paths:
  /a:
    post:
      parameters: [{name: b, in: body, schema: {allOf: [{$ref: "#/components/schemas/B"}, {$ref: "#/components/schemas/A"}]}}]
      responses: {"204": {description: ok}}
components:
  schemas:
    A: {type: object}
    B: {type: string}
`
	for _, change := range diffCaseSpecs(t, oas2, oas3).Changes {
		assert.NotContains(t, change.Path, "allOf")
	}
	more := strings.Replace(oas3, `{$ref: "#/components/schemas/A"}]`, `{$ref: "#/components/schemas/A"}, {type: object}]`, 1)
	assert.Contains(t, gradedSummaries(diffCaseSpecs(t, oas2, more)),
		"error added document.paths./a.post.parameters[b:body].schema.allOf[2]")
}

// A response is written differently in 2.0 and 3.x (its schema and examples, and
// each header's type), so a shared one is not compared between them.
func TestDiffResponseDefinitionsAcrossVersions(t *testing.T) {
	const oas2 = `
swagger: "2.0"
info: {title: T, version: "1"}
paths: {}
responses:
  R: {description: ok, schema: {type: string}, headers: {X-A: {type: integer}}}
`
	const oas3 = `
openapi: 3.0.3
info: {title: T, version: "1"}
paths: {}
components:
  responses:
    R: {description: ok, content: {application/json: {schema: {type: string}}}, headers: {X-A: {schema: {type: integer}}}}
`
	for _, pair := range [][2]string{{oas2, oas3}, {oas3, oas2}} {
		for _, change := range diffCaseSpecs(t, pair[0], pair[1]).Changes {
			assert.NotContains(t, change.Path, "responses")
		}
	}
}

// A request body is required however many names stand between it and the
// definition.
func TestDiffRequiredBodyThroughALongChain(t *testing.T) {
	var b strings.Builder
	b.WriteString("components:\n  requestBodies:\n")
	for i := range 40 {
		fmt.Fprintf(&b, "    R%d: {$ref: \"#/components/requestBodies/R%d\"}\n", i, i+1)
	}
	b.WriteString("    R40: {required: true, content: {application/json: {schema: {type: string}}}}\n")
	const head = "openapi: 3.0.3\ninfo: {title: T, version: \"1\"}\npaths:\n  /a:\n    post:\n      responses: {\"204\": {description: ok}}\n"
	source := head + b.String()
	target := head + "      requestBody: {$ref: \"#/components/requestBodies/R0\"}\n" + b.String()
	assert.Equal(t, []string{"error added document.paths./a.post.requestBody"},
		gradedSummaries(diffCaseSpecs(t, source, target)))
}

// A relative reference to another document is not the component of that name.
func TestDiffComposedExternalRefIsNotAComponent(t *testing.T) {
	source := respDoc("3.0.3", `{anyOf: [{$ref: Str}, `+ref("Str")+`]}`)
	target := respDoc("3.0.3", `{anyOf: [`+ref("Str")+`, {$ref: Str}]}`)
	assert.Empty(t, diffCaseSpecs(t, source, target).Changes)
}

// A request body whose $refs only lead back to themselves is not known to be
// required.
func TestDiffRequestBodyRefLoop(t *testing.T) {
	const components = `
components:
  requestBodies:
    Self: {$ref: "#/components/requestBodies/Self"}
    A: {$ref: "#/components/requestBodies/B"}
    B: {$ref: "#/components/requestBodies/A"}
`
	const head = "openapi: 3.0.3\ninfo: {title: T, version: \"1\"}\npaths:\n  /a:\n    post:\n      responses: {\"204\": {description: ok}}\n"
	for _, name := range []string{"Self", "A"} {
		target := head + "      requestBody: {$ref: \"#/components/requestBodies/" + name + "\"}" + components
		assert.Equal(t, []string{"info added document.paths./a.post.requestBody"},
			gradedSummaries(diffCaseSpecs(t, head+components, target)), name)
	}
}
