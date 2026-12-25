package differ

import (
	"testing"

	"github.com/erraggy/oastools/parser"
	"github.com/stretchr/testify/assert"
)

// A reference can lead to a place inside paths, webhooks or another component.
// What stands there is then used the way the reference is as well.
func TestDiffDirectionThroughPlaces(t *testing.T) {
	const s = `{$ref: "#/components/schemas/S"}`
	// /get answers with S, and /post takes what each case refers to.
	doc := func(use, more string) func(string) string {
		return func(schema string) string {
			return `
openapi: 3.1.0
info: {title: T, version: "1"}
paths:
  /get:
    get:
      responses: {"200": {description: ok, content: {application/json: {schema: {title: t, allOf: [` + s + `], properties: {p: ` + s + `}}}}}}
` + use + `
components:
  schemas:
    S: ` + schema + more + "\n"
		}
	}
	const place = `#/paths/~1get/get/responses/200/content/application~1json/schema`
	post := func(schema string) string {
		return `  /post: {post: {requestBody: {content: {application/json: {schema: ` + schema + `}}}, responses: {"204": {description: ok}}}}`
	}
	for _, tt := range []struct {
		name, use, more string
		want            direction
	}{
		{"no reference", "", "", received},
		{"a response schema in a request", post(`{$ref: "` + place + `"}`), "", eitherWay},
		{"the same, percent-encoded", post(`{$ref: "#%2Fpaths%2F~1get%2Fget%2Fresponses%2F200%2Fcontent%2Fapplication~1json%2Fschema"}`), "", eitherWay},
		{"a property of a response schema in a request", post(`{$ref: "` + place + `/properties/p"}`), "", eitherWay},
		{"a response schema in a response", `  /b: {get: {responses: {"200": {description: ok, content: {a/b: {schema: {$ref: "` + place + `"}}}}}}}`, "", received},
		{"an entry of a response schema in a response", `  /b: {get: {responses: {"200": {description: ok, content: {a/b: {schema: {$ref: "` + place + `/allOf/0"}}}}}}}`, "", received},
		{"a response in a response", `  /b: {get: {responses: {"200": {$ref: "#/paths/~1get/get/responses/200"}}}}`, "", received},
		{"a path item in a path", `  /b: {$ref: "#/paths/~1get"}`, "", received},
		{"a path item in a webhook", "webhooks: {w: {$ref: \"#/paths/~1get\"}}", "", eitherWay},
		{"a response of a path in a webhook", `webhooks: {w: {post: {responses: {"200": {$ref: "#/paths/~1get/get/responses/200"}}}}}`, "", eitherWay},
		{"a request schema in a request", post(`{$ref: "#/paths/~1put/put/requestBody/content/a~1b/schema"}`) + `
  /put: {put: {requestBody: {content: {a/b: {schema: {type: object}}}}, responses: {"204": {description: ok}}}}`, "", received},
		{"a callback of a webhook in a path", `  /post: {post: {callbacks: {c: {$ref: "#/webhooks/w/post/callbacks/c"}}, responses: {"204": {description: ok}}}}`, "", eitherWay},
		{"the document", post(`{$ref: "#"}`), "", eitherWay},
		{"a component that is not there", post(`{$ref: "#/components/schemas/Gone"}`), "", received},
		{"another document", post(`{$ref: "other.yaml#/paths/~1get"}`), "", received},
		{"an anchor in no component", post(`{$ref: "#here"}`), "", eitherWay},
		{"an anchor in a component", post(`{$ref: "#here"}`), "\n    Named: {items: {$anchor: here}}", received},
		{"a dynamic anchor in a component", post(`{$dynamicRef: "#here"}`), "\n    Named: {items: {$dynamicAnchor: here}}", received},
		{"a dynamic anchor in no component", post(`{$dynamicRef: "#here"}`), "", eitherWay},
	} {
		t.Run(tt.name, func(t *testing.T) { assertDirection(t, tt.want, doc(tt.use, tt.more)) })
	}
}

// The place itself is graded with the references to it, whichever document has them.
func TestDiffReferredPlaces(t *testing.T) {
	const place = `{$ref: "#/paths/~1get/get/responses/200/content/a~1b/schema`
	doc := func(schema, ref string) string {
		spec := `
openapi: 3.1.0
info: {title: T, version: "1"}
paths:
  /get: {get: {responses: {"200": {description: ok, content: {a/b: {schema: ` + schema + `}}}}}}
`
		if ref != "" {
			spec += `  /post: {post: {requestBody: {content: {a/b: {schema: ` + ref + `}}}, responses: {"204": {description: ok}}}}
`
		}
		return spec
	}
	const narrow, wide = `{enum: [a]}`, `{enum: [a, b]}`
	const at = " document.paths./get.get.responses[200].content.a/b.schema"
	for _, tt := range []struct{ name, source, target, before, after, want string }{
		{"in both", wide, narrow, place + `"}`, place + `"}`, "error removed" + at + ".enum"},
		{"in the source", wide, narrow, place + `"}`, `{}`, "error removed" + at + ".enum"},
		{"in the target", wide, narrow, `{}`, place + `"}`, "error removed" + at + ".enum"},
		{"in neither", wide, narrow, "", "", "info removed" + at + ".enum"},
		{"around a not", `{not: ` + narrow + `}`, `{not: ` + wide + `}`, place + `"}`, place + `"}`, "error added" + at + ".not.enum"},
		{"to a readOnly property", `{properties: {p: {readOnly: true, enum: [a, b]}}}`, `{properties: {p: {readOnly: true, enum: [a]}}}`, place + `/properties/p"}`, place + `/properties/p"}`,
			"error removed" + at + ".properties.p.enum"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			assert.Contains(t, gradedSummaries(diffCaseSpecs(t, doc(tt.source, tt.before), doc(tt.target, tt.after))), tt.want)
		})
	}
}

// A reference can lead to a schema under a not, where accepting more is harmless to
// the not and breaks the reference.
func TestDiffReferredUnderNot(t *testing.T) {
	doc := func(schema string) string {
		return `
openapi: 3.1.0
info: {title: T, version: "1"}
paths:
  /a: {get: {responses: {"200": {description: ok, content: {a/b: {schema: {not: ` + schema + `}}}}}}}
  /b: {get: {responses: {"200": {description: ok, content: {a/b: {schema: {$ref: "#/paths/~1a/get/responses/200/content/a~1b/schema/not"}}}}}}}
`
	}
	assert.Equal(t, []string{"error added document.paths./a.get.responses[200].content.a/b.schema.not.enum"},
		gradedSummaries(diffCaseSpecs(t, doc(`{enum: [a]}`), doc(`{enum: [a, b]}`))))
}

func TestPlacedDirection(t *testing.T) {
	for ref, want := range map[string]direction{
		"#/paths/~1a":                                                       sent,
		"#/paths/~1a/post/requestBody":                                      sent,
		"#/paths/~1a/parameters/0/schema":                                   sent,
		"#/paths/~1a/get/responses/200":                                     received,
		"#/paths/~1a/get/responses/200/headers/H/schema":                    received,
		"#/webhooks/w/post/requestBody/content/a~1b/schema":                 received,
		"#/webhooks/w/post/responses/200/content/a~1b/schema":               sent,
		"#/webhooks/responses":                                              received,
		"#/paths/~1a/post/callbacks/c/{$url}/post/requestBody":              received,
		"#/paths/~1a/post/callbacks/responses/callbacks/post/responses/200": sent,
		"#/paths/~1a/post/callbacks/responses/{$url}/post/requestBody":      received,
		"#/paths/~1a/get/responses/200/content/a~1b/schema/items/0":         received,
		"#/paths/~1a/get/responses/200/content/a~1b/itemSchema":             received,
		"#%2Fpaths%2F~1a%2Fget%2Fresponses%2F200":                           received,
		"#/paths/~1a/get/responses/200/content/a~1b/schema/not":             0,
		"#/paths/~1a/get/responses/200/content/a~1b/schema/properties/p":    0,
		"#/paths/~1a/get/responses/200/content/a~1b/schema/if/items":        0,
		"#/components/responses/R":                                          0,
		"#here":                                                             0,
		"other.yaml":                                                        0,
	} {
		assert.Equal(t, want, placedDirection(ref), ref)
	}
}

// What stands around a reference to a place inside a component, or to one that is
// no component, governs what the schema there leaves over.
func TestDiffUnevaluatedAroundPlaces(t *testing.T) {
	const info, warning, breaks = "info", "warning", "error"
	const with, without = `{properties: {a: {}, b: {type: string}}}`, `{properties: {a: {}}}`
	for _, tt := range []struct {
		name, ref      string
		removed, added string
	}{
		{"a property of a component", `$ref: "#/components/schemas/Holder/properties/p"`, breaks, breaks},
		{"an entry of a component", `$ref: "#/components/schemas/Holder/properties/p/allOf/0"`, breaks, breaks},
		{"an anchor", `$ref: "#here"`, breaks, breaks},
		{"a dynamic anchor", `$dynamicRef: "#here"`, breaks, breaks},
		{"the component around it", `$ref: "#/components/schemas/Holder"`, warning, info},
	} {
		t.Run(tt.name, func(t *testing.T) {
			oneSidedCase{with: with, without: without, path: "Holder.properties.p.allOf[0].properties.b", removedSent: tt.removed, removedReceived: breaks,
				addedReceived: tt.added, addedSent: breaks}.check(t, func(schema, use string) string {
				return useDoc(`{`+tt.ref+`, unevaluatedProperties: false}`, use) + "    Holder: {properties: {p: {$anchor: here, $dynamicAnchor: here, allOf: [" + schema + "]}}}\n"
			})
		})
	}
}

// Which places are referred to does not depend on the order maps are read in.
func TestDocumentUsesAreDeterministic(t *testing.T) {
	parsed := parseCase(t, `
openapi: 3.1.0
info: {title: T, version: "1"}
paths:
  /a: {get: {responses: {"200": {description: ok, content: {a/b: {schema: {$ref: "#/webhooks/w/post/requestBody/content/a~1b/schema/properties/p"}}}}}}}
  /b: {post: {requestBody: {content: {a/b: {schema: {$ref: "#/components/schemas/A/properties/p", unevaluatedProperties: false}}}}, responses: {"204": {description: ok}}}}
webhooks:
  w: {post: {requestBody: {content: {a/b: {schema: {properties: {p: {$ref: "#/components/schemas/B"}}}}}}, responses: {"200": {$ref: "#/paths/~1a/get/responses/200"}}}}
components:
  schemas:
    A: {properties: {p: {allOf: [{$ref: "#/components/schemas/B"}]}}}
    B: {type: object}
`)
	doc := newRefDoc(parsed)
	want := usesOf(&doc)
	assert.Equal(t, received|sent|sent<<properties.shift(), want.anywhere)
	for range 50 {
		assert.Equal(t, want, usesOf(&doc))
	}
	assert.Zero(t, usesOf(&refDoc{schemas: map[string]*parser.Schema{"S": {}}}).anywhere)
}
