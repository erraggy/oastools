package differ

import (
	"os"
	"os/exec"
	"runtime"
	"runtime/debug"
	"strings"
	"testing"
	"time"

	"github.com/erraggy/oastools/parser"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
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
		{"a path item in a webhook", `webhooks: {w: {$ref: "#/paths/~1get"}}`, "", eitherWay},
		{"a response of a path in a webhook", `webhooks: {w: {post: {responses: {"200": {$ref: "#/paths/~1get/get/responses/200"}}}}}`, "", eitherWay},
		{"a request schema in a request", post(`{$ref: "#/paths/~1put/put/requestBody/content/a~1b/schema"}`) + `
  /put: {put: {requestBody: {content: {a/b: {schema: {type: object}}}}, responses: {"204": {description: ok}}}}`, "", received},
		{"a callback of a webhook in a path", `  /post: {post: {callbacks: {c: {$ref: "#/webhooks/w/post/callbacks/c"}}, responses: {"204": {description: ok}}}}`, "", eitherWay},
		{"the document", post(`{$ref: "#"}`), "", eitherWay},
		{"a component that is not there", post(`{$ref: "#/components/schemas/Gone"}`), "", received},
		{"another document", post(`{$ref: "other.yaml#/paths/~1get"}`), "", eitherWay},
		{"another document in a response", `  /b: {get: {responses: {"200": {description: ok, content: {a/b: {schema: {$ref: "other.yaml"}}}}}}}`, "", received},
		{"a URI of the document", post(`{$ref: "https://example.com/api.yaml#/components/schemas/S"}`), "", eitherWay},
		{"another document in a webhook response", `webhooks: {w: {post: {responses: {"200": {description: ok, content: {a/b: {schema: {$ref: "other.yaml"}}}}}}}}`, "", eitherWay},
		{"a request body in another document", `  /post: {post: {requestBody: {$ref: "other.yaml#/b"}, responses: {"204": {description: ok}}}}`, "", eitherWay},
		{"a parameter in another document", `  /post: {post: {parameters: [{$ref: "other.yaml#/p"}], responses: {"204": {description: ok}}}}`, "", eitherWay},
		{"a response in another document", `  /b: {get: {responses: {"200": {$ref: "other.yaml#/r"}}}}`, "", received},
		{"a header in another document", `  /b: {get: {responses: {"200": {description: ok, headers: {H: {$ref: "other.yaml#/h"}}}}}}`, "", received},
		{"a path item in another document", `  /b: {$ref: "other.yaml"}`, "", eitherWay},
		{"a callback in another document", `  /post: {post: {callbacks: {c: {$ref: "other.yaml#/c"}}, responses: {"204": {description: ok}}}}`, "", eitherWay},
		{"a mapping to another document", post(`{discriminator: {propertyName: k, mapping: {a: other.yaml}}}`), "", eitherWay},
		{"a mapping by default to another document", post(`{discriminator: {propertyName: k, defaultMapping: "./other"}}`), "", eitherWay},
		{"a mapping to a place", post(`{discriminator: {propertyName: k, mapping: {a: "` + place + `"}}}`), "", eitherWay},
		{"a mapping to a name that is not there", post(`{discriminator: {propertyName: k, mapping: {a: Gone}}}`), "", received},
		{"an $id of a component", post(`{$ref: "https://example.com/named"}`), `
    Named: {$id: "https://example.com/named"}`, received},
		{"an $id of a component, with an empty fragment", post(`{$ref: "https://example.com/named#"}`), `
    Named: {$id: "https://example.com/named"}`, received},
		{"a place inside an $id", post(`{$ref: "https://example.com/named#/items"}`), `
    Named: {$id: "https://example.com/named"}`, eitherWay},
		{"a pointer as a dynamic reference", post(`{$dynamicRef: "#/components/schemas/S"}`), "", eitherWay},
		{"an anchor in no component", post(`{$ref: "#here"}`), "", eitherWay},
		{"an anchor in a component", post(`{$ref: "#here"}`), `
    Named: {items: {$anchor: here}}`, received},
		{"a dynamic anchor in a component", post(`{$dynamicRef: "#here"}`), `
    Named: {items: {$dynamicAnchor: here}}`, received},
		{"a dynamic anchor in no component", post(`{$dynamicRef: "#here"}`), "", eitherWay},
	} {
		t.Run(tt.name, func(t *testing.T) { assertDirection(t, tt.want, doc(tt.use, tt.more)) })
	}
}

// What stands around a reference counts for the component it leads to, and for every
// one where it is not known which that is.
func TestDiffUnevaluatedAroundUnfollowedRefs(t *testing.T) {
	const with, without = `{properties: {a: {}, b: {type: string}}}`, `{properties: {a: {}}}`
	for ref, want := range map[string]string{
		`$ref: "#/components/schemas/Named"`: "warning",
		`$ref: "#/components/schemas/Gone"`:  "warning",
		`$ref: "#here"`:                      "warning",
		`$dynamicRef: "#here"`:               "warning",
		`$ref: "https://example.com/named"`:  "warning",
		`$ref: "#gone"`:                      "error",
		`$ref: "https://example.com/other"`:  "error",
		`$ref: "#/paths/~1a"`:                "error",
	} {
		doc := func(schema string) string {
			return `
openapi: 3.1.0
info: {title: T, version: "1"}
paths:
  /a: {post: {requestBody: {content: {a/b: {schema: {$ref: "#/components/schemas/S"}}}}, responses: {"204": {description: ok}}}}
  /b: {post: {requestBody: {content: {a/b: {schema: {` + ref + `, unevaluatedProperties: false}}}}, responses: {"204": {description: ok}}}}
components:
  schemas:
    Named: {$id: "https://example.com/named", $anchor: here, $dynamicAnchor: here}
    S: ` + schema + "\n"
		}
		assert.Equal(t, []string{want + " removed document.components.schemas.S.properties.b"},
			gradedSummaries(diffCaseSpecs(t, doc(with), doc(without))), ref)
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
	} {
		t.Run(tt.name, func(t *testing.T) {
			assert.Contains(t, gradedSummaries(diffCaseSpecs(t, doc(tt.source, tt.before), doc(tt.target, tt.after))), tt.want)
		})
	}
	// In OAS 3.0 a readOnly property is no part of a request, and a reference to it
	// from one sends it all the same.
	t.Run("to a readOnly property", func(t *testing.T) {
		older := func(schema, ref string) string {
			return strings.Replace(doc(schema, ref), "openapi: 3.1.0", "openapi: 3.0.3", 1)
		}
		const source, target = `{properties: {p: {readOnly: true, enum: [a, b]}}}`, `{properties: {p: {readOnly: true, enum: [a]}}}`
		assert.Contains(t, gradedSummaries(diffCaseSpecs(t, older(source, place+`/properties/p"}`), older(target, place+`/properties/p"}`))),
			"error removed"+at+".properties.p.enum")
	})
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
	// Below the place it is under one not, and under two for the response around it.
	assert.Equal(t, []string{"error removed document.paths./a.get.responses[200].content.a/b.schema.not.not.enum"},
		gradedSummaries(diffCaseSpecs(t, doc(`{not: {enum: [a, b]}}`), doc(`{not: {enum: [a]}}`))))
}

func TestPlacedDirection(t *testing.T) {
	for ref, want := range map[string]direction{
		"#/paths/~1a":                                                                           sent,
		"#/paths/~1a/post/requestBody":                                                          sent,
		"#/paths/~1a/parameters/0/schema":                                                       sent,
		"#/paths/~1a/get/responses/200":                                                         received,
		"#/paths/~1a/get/responses/200/headers/H/schema":                                        received,
		"#/webhooks/w/post/requestBody/content/a~1b/schema":                                     received,
		"#/webhooks/w/post/responses/200/content/a~1b/schema":                                   sent,
		"#/webhooks/responses":                                                                  received,
		"#/paths/~1a/post/callbacks/c/{$url}/post/requestBody":                                  received,
		"#/paths/~1a/post/callbacks/responses/callbacks/post/responses/200":                     sent,
		"#/paths/~1a/post/callbacks/responses/{$url}/post/requestBody":                          received,
		"#/paths/~1a/get/responses/200/content/a~1b/schema/items/0":                             received,
		"#/paths/~1a/get/responses/200/content/a~1b/itemSchema":                                 received,
		"#/paths/~1a/get/responses/200/content/a~1b/itemSchema/not":                             0,
		"#%2Fpaths%2F~1a%2Fget%2Fresponses%2F200":                                               received,
		"#/paths/~1a/get/responses/200/content/a~1b/schema/not":                                 0,
		"#/paths/~1a/get/responses/200/content/a~1b/schema/properties/p":                        0,
		"#/paths/~1a/get/responses/200/content/a~1b/schema/if/items":                            0,
		"#/paths/~1a/get/responses/200/headers/responses/schema":                                received,
		"#/paths/~1a/get/responses/200/headers/callbacks/schema":                                received,
		"#/paths/~1a/post/requestBody/content/a~1b/encoding/responses/headers/callbacks/schema": sent,
		"#/paths/~1a/additionalOperations/responses/requestBody":                                sent,
		"#/paths/~1a/additionalOperations/callbacks/responses/200":                              received,
		"#/components/responses/R":                                                              0,
		"#here":                                                                                 0,
		"other.yaml":                                                                            0,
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
			// The schema writes nothing for the properties it does not name, so the
			// other two grades follow the keyword around it as well. Where that keyword
			// refuses the property, they are changes that break nobody.
			taken, refused := warning, info
			if tt.removed == breaks {
				taken, refused = careful, careful
			}
			oneSidedCase{with: with, without: without, path: "Holder.properties.p.allOf[0].properties.b", removedSent: tt.removed, removedReceived: taken,
				addedReceived: tt.added, addedSent: refused}.check(t, func(schema, use string) string {
				return useDoc(`{`+tt.ref+`, unevaluatedProperties: false}`, use) + `    Holder: {properties: {p: {$anchor: here, $dynamicAnchor: here, allOf: [` + schema + `]}}}
`
			})
		})
	}
}

// A reference can lead to a place inside a component, which it uses as a schema of
// its own: writeOnly and a not around the place take nothing from that use.
func TestDiffDirectionInsideComponents(t *testing.T) {
	const s = `{$ref: "#/components/schemas/S"}`
	for _, tt := range []struct {
		name, holder string // H, which requests use and the reference leads into
		ref          string
		want         direction
	}{
		{"a writeOnly property", `{properties: {p: {writeOnly: true, allOf: [` + s + `]}}}`, `$ref: "#/components/schemas/H/properties/p"`, eitherWay},
		{"the same, percent-encoded", `{properties: {p: {writeOnly: true, allOf: [` + s + `]}}}`, `$ref: "#%2Fcomponents%2Fschemas%2FH%2Fproperties%2Fp"`, eitherWay},
		{"below a writeOnly property", `{properties: {p: {writeOnly: true, items: {items: ` + s + `}}}}`, `$ref: "#/components/schemas/H/properties/p/items"`, eitherWay},
		{"a writeOnly property of a writeOnly one", `{properties: {p: {writeOnly: true, properties: {q: {writeOnly: true, allOf: [` + s + `]}}}}}`, `$ref: "#/components/schemas/H/properties/p/properties/q"`, eitherWay},
		{"a mapping", `{properties: {p: {writeOnly: true, allOf: [` + s + `]}}}`, `discriminator: {propertyName: k, mapping: {k: "#/components/schemas/H/properties/p"}}`, eitherWay},
		{"an anchor on a writeOnly property", `{properties: {p: {$anchor: here, writeOnly: true, allOf: [` + s + `]}}}`, `$ref: "#here"`, eitherWay},
		{"an anchor on the component", `{$anchor: here, properties: {p: {writeOnly: true, allOf: [` + s + `]}}}`, `$ref: "#here"`, sent},
		{"the component", `{properties: {p: {writeOnly: true, allOf: [` + s + `]}}}`, `$ref: "#/components/schemas/H"`, sent},
	} {
		t.Run(tt.name, func(t *testing.T) {
			assertDirection(t, tt.want, func(schema string) string {
				return `
openapi: 3.1.0
info: {title: T, version: "1"}
paths:
  /post:
    post:
      requestBody: {content: {a/b: {schema: {$ref: "#/components/schemas/H"}}}}
      responses: {"204": {description: ok}}
  /get:
    get:
      responses: {"200": {description: ok, content: {a/b: {schema: {` + tt.ref + `}}}}}
components:
  schemas:
    H: ` + tt.holder + `
    S: ` + schema + "\n"
			})
		})
	}

	// H is received here, and so is what is referred to inside it.
	for holder, want := range map[string]direction{`{not: ` + s + `}`: eitherWay, `{not: {not: ` + s + `}}`: eitherWay, `{items: ` + s + `, not: {}}`: received} {
		assertDirection(t, want, func(schema string) string {
			return `
openapi: 3.1.0
info: {title: T, version: "1"}
paths:
  /get:
    get:
      responses: {"200": {description: ok, content: {a/b: {schema: {$ref: "#/components/schemas/H"}}, c/d: {schema: {$ref: "#/components/schemas/H/not"}}}}}
components:
  schemas:
    H: ` + holder + `
    S: ` + schema + "\n"
		})
	}
}

// The place itself is graded with the references to it, and the other components
// without them.
func TestDiffReferredInsideComponents(t *testing.T) {
	const one, two = `{enum: [a]}`, `{enum: [a, b]}`
	for _, tt := range []struct {
		name string
		// holder is the component H with the enum left out, which operations use the
		// first way, and refer to by the pointer the second way.
		holder, whole, pointer, inside, path string
		added, removed                       string
	}{
		{"a writeOnly property in a response", `{properties: {p: {writeOnly: true, allOf: [ENUM]}}}`, "sent", "/properties/p", "received", ".properties.p.allOf[0].enum", "error", "error"},
		{"a writeOnly property in a request", `{properties: {p: {writeOnly: true, allOf: [ENUM]}}}`, "sent", "/properties/p", "sent", ".properties.p.allOf[0].enum", "info", "error"},
		{"a writeOnly property of a component nothing else uses", `{properties: {p: {writeOnly: true, allOf: [ENUM]}}}`, "", "/properties/p", "received", ".properties.p.allOf[0].enum", "error", "info"},
		{"a writeOnly property, from a component nothing uses", `{properties: {p: {writeOnly: true, allOf: [ENUM]}}}`, "", "/properties/p", "unused", ".properties.p.allOf[0].enum", "error", "error"},
		{"under a not", `{not: ENUM}`, "sent", "/not", "sent", ".not.enum", "error", "error"},
		{"under a not, in a response", `{not: ENUM}`, "received", "/not", "received", ".not.enum", "error", "error"},
		{"under two nots", `{not: {not: ENUM}}`, "sent", "/not", "sent", ".not.not.enum", "error", "error"},
		{"an if of a writeOnly property", `{properties: {p: {writeOnly: true, if: ENUM, then: {maxLength: 1}}}}`, "received", "/properties/p", "received", ".properties.p.if.enum", "error", "error"},
		{"in the component", `{properties: {p: {writeOnly: true, allOf: [ENUM]}}}`, "sent", "", "received", ".properties.p.allOf[0].enum", "info", "error"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			use := func(way, path, ref string) string {
				content := `content: {a/b: {schema: {$ref: "#/components/schemas/H` + ref + `"}}}`
				switch way {
				case "sent":
					return path + `: {post: {requestBody: {` + content + `}, responses: {"204": {description: ok}}}}`
				case "received":
					return path + `: {get: {responses: {"200": {description: ok, ` + content + `}}}}`
				}
				return path + `: {get: {responses: {"204": {description: ok}}}}`
			}
			doc := func(enum string) string {
				return `
openapi: 3.1.0
info: {title: T, version: "1"}
paths:
  ` + use(tt.whole, "/whole", "") + `
  ` + use(tt.inside, "/inside", tt.pointer) + `
components:
  schemas:
    H: ` + strings.Replace(tt.holder, "ENUM", enum, 1) + `
    Unused: {$ref: "#/components/schemas/H` + tt.pointer + `"}
`
			}
			const at = " document.components.schemas.H"
			assert.Equal(t, []string{tt.added + " added" + at + tt.path}, gradedSummaries(diffCaseSpecs(t, doc(one), doc(two))))
			assert.Equal(t, []string{tt.removed + " removed" + at + tt.path}, gradedSummaries(diffCaseSpecs(t, doc(two), doc(one))))
		})
	}
}

// A reference to a place that is not looked up can lead to a readOnly property of a
// component nothing uses, and uses it by itself. In OAS 3.0 nothing else sends such a
// property.
func TestDiffReferredInsideUnusedComponent(t *testing.T) {
	doc := func(enum string) string {
		return `
openapi: 3.0.3
info: {title: T, version: "1"}
paths:
  /a:
    post:
      requestBody: {content: {a/b: {schema: {$ref: "#/paths/~1a/post/responses/200/content/a~1b/schema"}}}}
      responses: {"200": {description: ok, content: {a/b: {schema: {type: object}}}}}
components:
  schemas:
    S: {properties: {p: {readOnly: true, enum: ` + enum + `}}}
`
	}
	assert.Equal(t, []string{"error removed document.components.schemas.S.properties.p.enum"},
		gradedSummaries(diffCaseSpecs(t, doc(`[a, b]`), doc(`[a]`))))
}

// A reference into a schema says nothing about a response of the same name.
func TestDiffReferredInsideOneKind(t *testing.T) {
	doc := func(enum string) string {
		return `
openapi: 3.1.0
info: {title: T, version: "1"}
paths:
  /a:
    post:
      requestBody: {content: {a/b: {schema: {$ref: "#/components/schemas/H/items"}}}}
      responses: {"200": {$ref: "#/components/responses/H"}}
components:
  responses:
    H: {description: ok, content: {a/b: {schema: {enum: ` + enum + `}}}}
  schemas:
    H: {items: {type: string}}
`
	}
	assert.Equal(t, []string{"info removed document.components.responses.H.content.a/b.schema.enum"},
		gradedSummaries(diffCaseSpecs(t, doc(`[a, b]`), doc(`[a]`))))
}

const aloneEnv = "OASTOOLS_TEST_ALONE"

// alone runs the calling test again in a process of its own, where recursion without
// end stops at a small stack or heap. It reports whether this is that process.
func alone(t *testing.T) bool {
	t.Helper()
	if os.Getenv(aloneEnv) == "" {
		self, err := os.Executable()
		require.NoError(t, err)
		cmd := exec.Command(self, "-test.run=^"+t.Name()+"$", "-test.v")
		cmd.Env = append(os.Environ(), aloneEnv+"=1")
		out, err := cmd.CombinedOutput()
		require.NoError(t, err, "%.2000s", out)
		assert.Contains(t, string(out), "--- PASS: "+t.Name())
		return false
	}
	debug.SetMaxStack(1 << 20)
	go func() {
		for {
			var memory runtime.MemStats
			if runtime.ReadMemStats(&memory); memory.HeapAlloc > 256<<20 {
				os.Exit(3)
			}
			time.Sleep(10 * time.Millisecond)
		}
	}()
	return true
}

// A schema built in Go can hold itself.
func TestUsesInsideCyclicComponents(t *testing.T) {
	if !alone(t) {
		return
	}
	loop := &parser.Schema{Not: &parser.Schema{Ref: "#/components/schemas/S"}}
	loop.Items = loop
	loop.AllOf = []*parser.Schema{loop, {AllOf: []*parser.Schema{loop}}}
	turning := &parser.Schema{}
	turning.AllOf = []*parser.Schema{turning}
	item := &parser.PathItem{Get: &parser.Operation{Parameters: []*parser.Parameter{{Name: "p", In: "query", Schema: &parser.Schema{Ref: "#/components/schemas/H/not"}},
		{Name: "t", In: "query", Schema: &parser.Schema{Ref: "#/components/schemas/T"}}}}}
	doc := refDoc{paths: parser.Paths{"/a": item}, schemas: map[string]*parser.Schema{"H": loop, "T": turning, "S": {Type: "string"}}, schemaPrefix: "#/components/schemas/"}
	assert.Equal(t, sent|sentNegated, componentUses(&doc)[componentKey{schemaComponent, "S"}].values())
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
	assert.Equal(t, received|sent, want.anywhere)
	// The keyword beside the $ref is one for other properties, and the place it names
	// writes none.
	assert.Equal(t, sent|sent<<properties.shift()|properties.stated(), want.reached[componentKey{insideSchema, "A"}])
	for range 50 {
		assert.Equal(t, want, usesOf(&doc))
	}
	assert.Zero(t, usesOf(&refDoc{schemas: map[string]*parser.Schema{"S": {}}}).anywhere)
}
