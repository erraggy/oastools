package converter

import (
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/erraggy/oastools/internal/pathutil"
	"github.com/erraggy/oastools/parser"
	"github.com/erraggy/oastools/validator"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// movedRefCase is a document holding a local $ref past a component, and where
// that reference must point after conversion.
type movedRefCase struct {
	name, target, spec string
	// want is the converted $ref of schema Use's property p, "" when the
	// target has no place in the output.
	want string
}

const use2 = `
  Use: {type: object, properties: {p: {$ref: "REF"}}}
`

func convertMovedRef(t *testing.T, spec, target string) (*ConversionResult, string) {
	t.Helper()
	parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(spec)))
	require.NoError(t, err)
	before := documentText(t, parsed.Document)
	res, err := ConvertWithOptions(WithParsed(*parsed), WithTargetVersion(target))
	require.NoError(t, err)
	assert.Equal(t, before, documentText(t, parsed.Document), "the source is not written to")

	var use *parser.Schema
	switch doc := res.Document.(type) {
	case *parser.OAS2Document:
		use = doc.Definitions["Use"]
	case *parser.OAS3Document:
		use = doc.Components.Schemas["Use"]
	}
	require.NotNil(t, use)
	return res, use.Properties["p"].Ref
}

func documentText(t *testing.T, doc any) string {
	t.Helper()
	data, err := json.Marshal(doc)
	require.NoError(t, err)
	return string(data)
}

func assertNoMarks(t *testing.T, doc any) {
	t.Helper()
	data, err := json.Marshal(doc)
	require.NoError(t, err)
	assert.NotContains(t, string(data), "x-oastools")
	visitRefNodes(doc, func(path []string, n refNode) {
		if n.extra == nil {
			return
		}
		for key := range *n.extra {
			assert.False(t, strings.HasPrefix(key, refMarkPrefix), "mark left at %v", path)
		}
	})
}

func assertRefsResolve(t *testing.T, res *ConversionResult) {
	t.Helper()
	vr, err := validator.ValidateWithOptions(validator.WithParsed(*res.ToParseResult()))
	require.NoError(t, err)
	for _, e := range vr.Errors {
		assert.NotContains(t, e.Message, "does not resolve")
	}
}

func TestMovedRefTargets(t *testing.T) {
	oas2 := func(rest, ref string) string {
		return "swagger: \"2.0\"\ninfo: {title: t, version: \"1\"}\n" + rest +
			"definitions:" + strings.Replace(use2, "REF", ref, 1)
	}
	oas3 := func(version, rest, schemas, ref string) string {
		return "openapi: " + version + "\ninfo: {title: t, version: \"1\"}\n" + rest +
			"components:\n  schemas:" + strings.ReplaceAll(strings.Replace(use2, "REF", ref, 1), "\n  Use", "\n    Use") + schemas
	}
	const ok = `responses: {"200": {description: ok}}`
	tuple := `  Pair: {type: array, items: [{type: string}, {type: integer}]}
`
	prefix := `    Pair: {type: array, prefixItems: [{type: string}, {type: integer}], items: {type: boolean}}
`
	pathsOnly := "paths: {}\n"

	cases := []movedRefCase{
		{"2.0 to 3.1 tuple position", "3.1.0",
			oas2(pathsOnly, "#/definitions/Pair/items/1") + tuple,
			"#/components/schemas/Pair/prefixItems/1"},
		{"2.0 to 3.0 dropped tuple position", "3.0.3",
			oas2(pathsOnly, "#/definitions/Pair/items/1") + tuple, ""},
		{"2.0 to 3.0 uniform tuple collapses", "3.0.3",
			oas2(pathsOnly, "#/definitions/Same/items/1") + `  Same: {type: array, maxItems: 2, items: [{type: string}, {type: string}]}
`, "#/components/schemas/Same/items"},
		{"root response schema", "3.1.0",
			oas2(pathsOnly+"responses: {R: {description: d, schema: {type: string}}}\n", "#/responses/R/schema"),
			"#/components/responses/R/content/application~1json/schema"},
		{"inline response schema", "3.0.3",
			oas2("paths: {/a: {get: {responses: {\"200\": {description: d, schema: {type: string}}}}}}\n", "#/paths/~1a/get/responses/200/schema"),
			"#/paths/~1a/get/responses/200/content/application~1json/schema"},
		{"inline body schema", "3.0.3",
			oas2("paths: {/a: {post: {parameters: [{name: b, in: body, schema: {type: string}}], "+ok+"}}}\n", "#/paths/~1a/post/parameters/0/schema"),
			"#/paths/~1a/post/requestBody/content/application~1json/schema"},
		{"parameter items", "3.0.3",
			oas2(pathsOnly+"parameters: {Q: {name: q, in: query, type: array, items: {type: string}}}\n", "#/parameters/Q/items"),
			"#/components/parameters/Q/schema/items"},
		{"encoded pointer", "3.1.0",
			oas2(pathsOnly, "#/definitions/Pair%2Fitems%2F0") + tuple,
			"#/components/schemas/Pair/prefixItems/0"},
		{"3.1 to 2.0 tuple position", "2.0",
			oas3("3.1.0", pathsOnly, prefix, "#/components/schemas/Pair/prefixItems/1"),
			"#/definitions/Pair/items/1"},
		{"3.1 to 2.0 items beside a tuple", "2.0",
			oas3("3.1.0", pathsOnly, prefix, "#/components/schemas/Pair/items"),
			"#/definitions/Pair/additionalItems"},
		{"3.1 to 3.0 tuple position", "3.0.3",
			oas3("3.1.0", pathsOnly, prefix, "#/components/schemas/Pair/prefixItems/1"), ""},
		{"component response schema", "2.0",
			oas3("3.0.3", pathsOnly, "  responses: {R: {description: d, content: {application/json: {schema: {type: string}}}}}\n",
				"#/components/responses/R/content/application~1json/schema"),
			"#/responses/R/schema"},
		{"media type not kept", "2.0",
			oas3("3.0.3", pathsOnly, "  responses: {R: {description: d, content: {application/json: {schema: {type: string}}, application/xml: {schema: {type: integer}}}}}\n",
				"#/components/responses/R/content/application~1xml/schema"), ""},
		{"inline request body schema", "2.0",
			oas3("3.0.3", "paths: {/a: {post: {requestBody: {content: {application/json: {schema: {type: string}}}}, "+ok+"}}}\n", "",
				"#/paths/~1a/post/requestBody/content/application~1json/schema"),
			"#/paths/~1a/post/parameters/0/schema"},
		{"component parameter schema", "2.0",
			oas3("3.0.3", pathsOnly, "  parameters: {Q: {name: q, in: query, schema: {type: string}}}\n", "#/components/parameters/Q/schema"), ""},
		{"renamed wildcard code", "2.0",
			oas3("3.0.3", "paths: {/a: {get: {responses: {2XX: {description: d, content: {application/json: {schema: {type: string}}}}}}}}\n", "",
				"#/paths/~1a/get/responses/2XX/content/application~1json/schema"),
			"#/paths/~1a/get/responses/200/schema"},
		{"dangling stays as written", "3.1.0",
			oas2(pathsOnly, "#/definitions/Pair/items/7") + tuple,
			"#/components/schemas/Pair/items/7"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res, got := convertMovedRef(t, tc.spec, tc.target)
			assert.Equal(t, tc.want, got)
			assertNoMarks(t, res.Document)
			if tc.name != "dangling stays as written" {
				assertRefsResolve(t, res)
			}
			var lost []ConversionIssue
			for _, issue := range res.Issues {
				if strings.Contains(issue.Message, "is not in the converted document") {
					lost = append(lost, issue)
				}
			}
			if tc.want != "" {
				assert.Empty(t, lost)
				return
			}
			require.Len(t, lost, 1, "%v", res.Issues)
			assert.Equal(t, SeverityCritical, lost[0].Severity)
			assert.False(t, res.Success)
		})
	}
}

func issueText(res *ConversionResult) string {
	var b strings.Builder
	for _, issue := range res.Issues {
		b.WriteString(issue.Severity.String() + " " + issue.Message + "\n")
	}
	return b.String()
}

// A reference by position in a list follows its entry when another is removed.
func TestMovedParameterRefs(t *testing.T) {
	for _, tc := range []struct{ name, target, spec string }{
		{"body removed from the list", "3.0.3", `
swagger: "2.0"
info: {title: t, version: "1"}
paths:
  /a:
    post:
      parameters: [{name: b, in: body, schema: {type: string}}, {name: h, in: header, type: string}, {name: q, in: query, type: string}]
      responses: {"200": {description: ok}}
    put:
      parameters: [{$ref: "#/paths/~1a/post/parameters/1"}]
      responses: {"200": {description: ok}}
`},
		{"cookie removed from the list", "2.0", `
openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /a:
    post:
      parameters: [{name: c, in: cookie, schema: {type: string}}, {name: h, in: header, schema: {type: string}}, {name: q, in: query, schema: {type: string}}]
      responses: {"200": {description: ok}}
    put:
      parameters: [{$ref: "#/paths/~1a/post/parameters/1"}]
      responses: {"200": {description: ok}}
`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			res := convertSpecText(t, tc.spec, tc.target)
			var paths parser.Paths
			switch doc := res.Document.(type) {
			case *parser.OAS2Document:
				paths = doc.Paths
			case *parser.OAS3Document:
				paths = doc.Paths
			}
			ref := paths["/a"].Put.Parameters[0].Ref
			assert.Equal(t, "#/paths/~1a/post/parameters/0", ref)
			assert.Equal(t, "h", paths["/a"].Post.Parameters[0].Name)
			assertNoMarks(t, res.Document)
		})
	}
}

// A parameter or response whose target is gone cannot be left as an empty
// object: the parameter is removed and the response described.
func TestMovedRefTargetsThatAreGone(t *testing.T) {
	res := convertSpecText(t, `
openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /a:
    post:
      parameters: [{name: c, in: cookie, schema: {type: string}}]
      responses:
        "200": {description: ok, links: {l: {operationId: x}}}
    put:
      parameters: [{$ref: "#/paths/~1a/post/parameters/0"}]
      responses:
        "200": {$ref: "#/paths/~1a/trace/responses/200"}
    trace:
      responses:
        "200": {description: gone}
`, "2.0")
	doc := res.Document.(*parser.OAS2Document)
	put := doc.Paths["/a"].Put
	assert.Empty(t, put.Parameters)
	assert.Empty(t, put.Responses.Codes["200"].Ref)
	assert.NotEmpty(t, put.Responses.Codes["200"].Description)
	assert.Contains(t, issueText(res), "critical $ref \"#/paths/~1a/post/parameters/0\"")
	assert.Contains(t, issueText(res), "critical $ref \"#/paths/~1a/trace/responses/200\"")
	assertNoMarks(t, res.Document)
}

// A parameter $ref naming a response has nothing to name once converted.
func TestMovedRefTargetOfAnotherKind(t *testing.T) {
	res := convertSpecText(t, `
swagger: "2.0"
info: {title: t, version: "1"}
paths:
  /a:
    post:
      responses: {"200": {description: ok}}
    put:
      parameters: [{$ref: "#/paths/~1a/post/responses/200"}]
      responses: {"200": {description: ok}}
`, "3.0.3")
	assert.Empty(t, res.Document.(*parser.OAS3Document).Paths["/a"].Put.Parameters)
	assert.Contains(t, issueText(res), "is not in the converted document")
}

// Discriminator mappings are references too, and a target copied under several
// media types is named under the first.
func TestMovedRefTargetsInMappingsAndCopies(t *testing.T) {
	res := convertSpecText(t, `
swagger: "2.0"
info: {title: t, version: "1"}
produces: [application/xml, application/json]
paths: {}
responses: {R: {description: d, schema: {type: object, x-keep: 1}}}
definitions:
  Base:
    type: object
    discriminator: kind
    properties: {kind: {type: string}}
    x-ref: {$ref: "#/not/a/position"}
  Use: {type: object, properties: {p: {$ref: "#/responses/R/schema"}}}
`, "3.0.3")
	doc := res.Document.(*parser.OAS3Document)
	assert.Equal(t, "#/components/responses/R/content/application~1json/schema", doc.Components.Schemas["Use"].Properties["p"].Ref)
	for _, media := range doc.Components.Responses["R"].Content {
		assert.Equal(t, map[string]any{"x-keep": 1}, media.Schema.Extra)
	}

}

// The first of several copies is chosen by pointer, and an object holding only a
// mark is left with no extensions.
func TestMovedRefTargetChoiceIsStable(t *testing.T) {
	spec := `
swagger: "2.0"
info: {title: t, version: "1"}
produces: [text/plain, application/xml, application/json, text/csv]
paths: {}
responses: {R: {description: d, schema: {type: object}}}
definitions:
  Use: {type: object, properties: {p: {$ref: "#/responses/R/schema"}}}
`
	for range 30 {
		res := convertSpecText(t, spec, "3.0.3")
		doc := res.Document.(*parser.OAS3Document)
		require.Equal(t, "#/components/responses/R/content/application~1json/schema", doc.Components.Schemas["Use"].Properties["p"].Ref)
		for _, media := range doc.Components.Responses["R"].Content {
			require.Nil(t, media.Schema.Extra)
		}
	}
}

func TestMovedRefTargetsInDiscriminators(t *testing.T) {
	res := convertSpecText(t, `
openapi: 3.2.0
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    Pair: {type: array, maxItems: 1, prefixItems: [{type: object}]}
    Pet:
      type: object
      discriminator:
        propertyName: k
        mapping: {a: "#/components/schemas/Pair/prefixItems/0", b: Pair}
        defaultMapping: "#/components/schemas/Pair/prefixItems/0"
`, "3.0.3")
	d := res.Document.(*parser.OAS3Document).Components.Schemas["Pet"].Discriminator
	assert.Equal(t, "#/components/schemas/Pair/items", d.Mapping["a"])
	assert.Equal(t, "Pair", d.Mapping["b"])
	assert.Equal(t, "#/components/schemas/Pair/items", d.DefaultMapping)
	assertNoMarks(t, res.Document)
}

// Every list and component a gone parameter or response can sit in.
func TestGoneRefsEverywhere(t *testing.T) {
	res := convertSpecText(t, `
swagger: "2.0"
info: {title: t, version: "1"}
paths:
  /a:
    post:
      parameters: [{name: b, in: body, schema: {type: string}}]
      responses: {"200": {description: ok}}
  /b:
    parameters: [{$ref: "#/paths/~1a/post/parameters/0"}]
    get:
      responses:
        default: {$ref: "#/paths/~1a/post/parameters/0"}
        "200": {$ref: "#/paths/~1a/post/parameters/0"}
parameters:
  Alias: {$ref: "#/paths/~1a/post/parameters/0"}
responses:
  Alias: {$ref: "#/paths/~1a/post/parameters/0"}
`, "3.0.3")
	doc := res.Document.(*parser.OAS3Document)
	b := doc.Paths["/b"]
	assert.Empty(t, b.Parameters)
	for _, response := range []*parser.Response{b.Get.Responses.Default, b.Get.Responses.Codes["200"], doc.Components.Responses["Alias"]} {
		assert.Empty(t, response.Ref)
		assert.NotEmpty(t, response.Description)
	}
	assert.NotContains(t, doc.Components.Parameters, "Alias")
}

func convertSpecText(t *testing.T, spec, target string) *ConversionResult {
	t.Helper()
	parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(spec)))
	require.NoError(t, err)
	// JSON cannot write every document (a NaN), and one it cannot is not compared.
	before, unwritten := json.Marshal(parsed.Document)
	res, err := ConvertWithOptions(WithParsed(*parsed), WithTargetVersion(target))
	require.NoError(t, err)
	if unwritten == nil {
		assert.Equal(t, string(before), documentText(t, parsed.Document), "the conversion changed its source")
	}
	return res
}

func TestDeepLocalRef(t *testing.T) {
	for ref, want := range map[string]bool{
		"#/definitions/Pet":                  false,
		"#/parameters/Pet":                   false,
		"#/responses/Pet":                    false,
		"#/securityDefinitions/Pet":          false,
		"#/components/schemas/Pet":           false,
		"#%2Fcomponents%2Fschemas%2FPet":     false,
		"#/components/schemas/a~1b":          false,
		"#/definitions/Pet/properties/id":    true,
		"#/components/schemas/Pet/items":     true,
		"#/definitions%2FPet%2Fitems":        true,
		"#/paths/~1a/get":                    true,
		"#/x-shared/Pet":                     true,
		"#":                                  false,
		"#anchor":                            false,
		"other.yaml#/definitions/Pet/items":  false,
		"":                                   false,
		pathutil.SchemaRef("a/b") + "/items": true,
	} {
		assert.Equal(t, want, deepLocalRef(ref), ref)
	}
}

// Detection runs on every conversion, so it must cost no allocation per node.
func TestHasDeepRefAllocations(t *testing.T) {
	doc := &parser.OAS3Document{Paths: parser.Paths{}, Components: &parser.Components{Schemas: map[string]*parser.Schema{}}}
	for i := range 200 {
		doc.Components.Schemas[fmt.Sprint(i)] = &parser.Schema{
			Properties: map[string]*parser.Schema{"a": {Ref: "#/components/schemas/1"}},
			AllOf:      []*parser.Schema{{Type: "string"}},
		}
	}
	// Past 100 an index costs an allocation to format.
	long := make([]*parser.Schema, 500)
	for i := range long {
		long[i] = &parser.Schema{Type: "string"}
	}
	doc.Components.Schemas["long"] = &parser.Schema{AllOf: long}
	assert.Less(t, testing.AllocsPerRun(10, func() { hasDeepRef(doc) }), 10.0)
}

// The visitor has to reach every $ref the parser can hold. A new field of a type
// that holds one fails here until visitRefNodes visits it.
func TestVisitRefNodesReachesEveryRef(t *testing.T) {
	for _, root := range []any{&parser.OAS2Document{}, &parser.OAS3Document{}} {
		want := map[string]string{}
		count := 0
		fill(reflect.ValueOf(root).Elem(), map[reflect.Type]bool{}, "", want, &count)
		got := map[string]bool{}
		visitRefNodes(root, func(_ []string, n refNode) {
			if n.ref != nil {
				got[*n.ref] = true
			}
		})
		var missed []string
		for ref, where := range want {
			if !got[ref] {
				missed = append(missed, where)
			}
		}
		assert.Empty(t, missed, "%T", root)
		assert.NotEmpty(t, want)
		if _, isOAS3 := root.(*parser.OAS3Document); isOAS3 {
			places := strings.Join(slices.Collect(maps.Values(want)), " ")
			assert.Contains(t, places, ".Operation.Callbacks.PathItem.Ref", "the inventory reaches into callbacks")
		}
	}
}

// fill populates every pointer, map and slice below v, giving each Ref field a
// distinct value and recording where it is. A type is not filled again inside
// itself, which ends the recursion while every field of every type is reached.
func fill(v reflect.Value, active map[reflect.Type]bool, where string, refs map[string]string, count *int) {
	switch v.Kind() {
	case reflect.Pointer:
		// A Callback is a pointer to a map.
		if kind := v.Type().Elem().Kind(); kind != reflect.Struct && kind != reflect.Map {
			return
		}
		v.Set(reflect.New(v.Type().Elem()))
		fill(v.Elem(), active, where, refs, count)
	case reflect.Struct:
		first := !active[v.Type()]
		if first {
			active[v.Type()] = true
			defer delete(active, v.Type())
		}
		for i := range v.NumField() {
			field := v.Type().Field(i)
			if !field.IsExported() {
				continue
			}
			at := where + "." + v.Type().Name() + "." + field.Name
			if field.Name == "Ref" && field.Type.Kind() == reflect.String {
				*count++
				ref := fmt.Sprintf("#/ref/%d", *count)
				v.Field(i).SetString(ref)
				refs[ref] = at
				continue
			}
			if !first {
				continue
			}
			// A field declared any either holds a *Schema or holds data. A new
			// one has to be listed as one or the other.
			if field.Type.Kind() == reflect.Interface {
				switch v.Type().Name() + "." + field.Name {
				case "Schema.Items", "Schema.AdditionalItems", "Schema.AdditionalProperties",
					"Schema.UnevaluatedItems", "Schema.UnevaluatedProperties":
					schema := reflect.New(reflect.TypeFor[parser.Schema]())
					fill(schema.Elem(), active, at, refs, count)
					v.Field(i).Set(schema)
				case "Schema.Default", "Schema.Type", "Schema.Const", "Schema.ExclusiveMaximum",
					"Schema.ExclusiveMinimum", "Schema.Example",
					"Parameter.Default", "Parameter.Example", "Header.Default", "Header.Example",
					"Items.Default", "MediaType.Example", "Example.Value", "Example.DataValue",
					"Link.RequestBody":
				default:
					refs["unclassified "+at] = at + " is not listed as a schema or as data"
				}
				continue
			}
			fill(v.Field(i), active, at, refs, count)
		}
	case reflect.Map:
		elem := reflect.New(v.Type().Elem()).Elem()
		fill(elem, active, where, refs, count)
		if kind := elem.Kind(); (kind != reflect.Pointer && kind != reflect.Map) || elem.IsNil() {
			return
		}
		v.Set(reflect.MakeMap(v.Type()))
		v.SetMapIndex(reflect.ValueOf("k").Convert(v.Type().Key()), elem)
	case reflect.Slice:
		elem := reflect.New(v.Type().Elem()).Elem()
		fill(elem, active, where, refs, count)
		if elem.Kind() != reflect.Pointer || elem.IsNil() {
			return
		}
		v.Set(reflect.Append(v, elem))
	}
}

// A document built in Go may share schemas or hold a cycle, and the visit still
// ends.
func TestVisitRefNodesBoundsSharedSchemas(t *testing.T) {
	shared := &parser.Schema{}
	shared.AllOf = []*parser.Schema{shared, shared}
	assert.False(t, hasDeepRef(shared))
}

// A callback's operations are lists and responses like any other.
func TestGoneRefsInCallbacks(t *testing.T) {
	res := convertSpecText(t, `
openapi: 3.1.0
info: {title: t, version: "1"}
paths:
  /a:
    post:
      parameters: [{name: h, in: header, schema: {type: string}}]
      responses: {"200": {description: ok}}
      callbacks:
        done:
          "{$request.header.h}":
            post:
              parameters: [{$ref: "#/paths/~1a/post/responses/200"}]
              responses: {"200": {$ref: "#/paths/~1a/post/parameters/0"}}
components:
  callbacks:
    Shared:
      "{$request.header.h}":
        parameters: [{$ref: "#/paths/~1a/post/responses/200"}]
`, "3.0.3")
	doc := res.Document.(*parser.OAS3Document)
	assert.NotContains(t, documentText(t, doc), "x-oastools")
	item := (*doc.Paths["/a"].Post.Callbacks["done"])["{$request.header.h}"]
	assert.Empty(t, item.Post.Parameters)
	assert.NotEmpty(t, item.Post.Responses.Codes["200"].Description)
	assert.Empty(t, (*doc.Components.Callbacks["Shared"])["{$request.header.h}"].Parameters)
}

// An issue written during the conversion quotes the $ref the document wrote,
// including when one placeholder's number begins another's.
func TestIssuesQuoteTheOriginalRef(t *testing.T) {
	var spec strings.Builder
	spec.WriteString(`
openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /a:
    get:
      responses:
        "200":
          description: ok
          headers:
`)
	want := make([]string, 0, 12)
	for i := range 12 {
		ref := fmt.Sprintf("#/paths/~1a/get/responses/200/headers/A%02d", i)
		want = append(want, ref)
		fmt.Fprintf(&spec, "            A%02d: {schema: {type: string}}\n", i)
		fmt.Fprintf(&spec, "            B%02d: {$ref: \"%s\"}\n", i, ref)
	}
	res := convertSpecText(t, spec.String(), "2.0")
	var all strings.Builder
	for _, issue := range res.Issues {
		all.WriteString(issue.Message + " " + issue.Context + "\n")
	}
	assert.NotContains(t, all.String(), "x-oastools")
	for _, ref := range want {
		assert.Contains(t, all.String(), "references "+ref+",")
	}
}

// refsOf returns the $ref of each property of the schema Use.
func refsOf(t *testing.T, res *ConversionResult) map[string]string {
	t.Helper()
	var use *parser.Schema
	switch doc := res.Document.(type) {
	case *parser.OAS2Document:
		use = doc.Definitions["Use"]
	case *parser.OAS3Document:
		use = doc.Components.Schemas["Use"]
	}
	require.NotNil(t, use)
	refs := make(map[string]string, len(use.Properties))
	for name, property := range use.Properties {
		refs[name] = property.Ref
	}
	return refs
}

// Text the document wrote is never taken for a placeholder or a mark.
func TestAuthoredTextIsNotTakenForMarks(t *testing.T) {
	res := convertSpecText(t, `
swagger: "2.0"
info: {title: t, version: "1"}
paths: {}
definitions:
  Pair: {type: array, items: [{type: string, x-oastools-ref-target-note: kept, x-oastools-ref-target-0: also}]}
  Use:
    type: object
    properties:
      real: {$ref: "#/definitions/Pair/items/0"}
      authored: {$ref: "#/x-oastools-ref/0"}
`, "3.1.0")
	refs := refsOf(t, res)
	assert.Equal(t, "#/components/schemas/Pair/prefixItems/0", refs["real"])
	assert.Equal(t, "#/x-oastools-ref/0", refs["authored"])
	position := res.Document.(*parser.OAS3Document).Components.Schemas["Pair"].PrefixItems[0]
	assert.Equal(t, map[string]any{"x-oastools-ref-target-note": "kept", "x-oastools-ref-target-0": "also"}, position.Extra)
}

// A collapsed tuple keeps what every position and the trailing schema held.
func TestCollapsedTupleKeepsDescendantTargets(t *testing.T) {
	res := convertSpecText(t, `
swagger: "2.0"
info: {title: t, version: "1"}
paths: {}
definitions:
  Bounded:
    type: array
    maxItems: 2
    items:
      - {type: object, properties: {id: {type: string}}}
      - {type: object, properties: {id: {type: string}}}
    additionalItems: {type: boolean}
  Open: {type: array, items: [{type: string}], additionalItems: {type: string}}
  Use:
    type: object
    properties:
      second: {$ref: "#/definitions/Bounded/items/1/properties/id"}
      different: {$ref: "#/definitions/Bounded/additionalItems"}
      trailing: {$ref: "#/definitions/Open/additionalItems"}
`, "3.0.3")
	refs := refsOf(t, res)
	assert.Equal(t, "#/components/schemas/Bounded/items/properties/id", refs["second"])
	assert.Equal(t, "#/components/schemas/Open/items", refs["trailing"])
	assert.Empty(t, refs["different"])
	assertNoMarks(t, res.Document)
}

// A position in a list is the one the entry ends up at.
func TestMovedRefAfterARemovedEntry(t *testing.T) {
	res := convertSpecText(t, `
openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /a:
    post:
      parameters: [{name: c, in: cookie, schema: {type: string}}]
      responses: {"200": {description: ok}}
    put:
      parameters:
        - {$ref: "#/paths/~1a/post/parameters/0"}
        - {name: h, in: header, schema: {type: string}}
      responses: {"200": {description: ok}}
    patch:
      parameters: [{$ref: "#/paths/~1a/put/parameters/1"}]
      responses: {"200": {description: ok}}
    delete:
      parameters: [{$ref: "#/paths/~1a/put/parameters/0"}]
      responses: {"200": {description: ok}}
`, "2.0")
	item := res.Document.(*parser.OAS2Document).Paths["/a"]
	require.Len(t, item.Put.Parameters, 1)
	assert.Equal(t, "#/paths/~1a/put/parameters/0", item.Patch.Parameters[0].Ref)
	// A reference to a reference that is removed goes with it.
	assert.Empty(t, item.Delete.Parameters)
	assertNoMarks(t, res.Document)
	assertRefsResolve(t, res)
}

// A name is written so that the reference is a URI, and token boundaries are
// never guessed.
func TestMovedRefNames(t *testing.T) {
	res := convertSpecText(t, `
openapi: 3.1.0
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    Pair:
      type: array
      prefixItems:
        - type: object
          properties:
            first name: {type: string}
            "a\0properties\0b": {type: string}
            a: {type: object, properties: {b: {type: integer}}}
    Flags:
      type: object
      properties:
        Al%70ha: {type: object, additionalProperties: false}
        Alpha: {type: object, additionalProperties: {type: string}}
    Use:
      type: object
      properties:
        spaced: {$ref: "#/components/schemas/Pair/prefixItems/0/properties/first%20name"}
        nul: {$ref: "#/components/schemas/Pair/prefixItems/0/properties/a%00properties%00b"}
        boolean: {$ref: "#/components/schemas/Flags/properties/Al%70ha/additionalProperties"}
`, "2.0")
	refs := refsOf(t, res)
	assert.Equal(t, "#/definitions/Pair/items/0/properties/first%20name", refs["spaced"])
	assert.Equal(t, "#/definitions/Pair/items/0/properties/a%00properties%00b", refs["nul"])
	// The spelling as written names a boolean, so the decoded one is not tried.
	assert.Equal(t, "#/definitions/Flags/properties/Al%2570ha/additionalProperties", refs["boolean"])
	target, found := pathutil.ResolvePointer(decodedOutput(t, res), refs["boolean"])
	require.True(t, found)
	assert.Equal(t, false, target, "the member named as written, not the one it decodes to")
}

func TestVisitRefNodesEndsOnACallbackCycle(t *testing.T) {
	item := &parser.PathItem{}
	callback := &parser.Callback{"a": item, "b": item}
	item.Post = &parser.Operation{Callbacks: map[string]*parser.Callback{"x": callback, "y": callback}}
	doc := &parser.OAS3Document{Paths: parser.Paths{"/a": item}}
	assert.False(t, hasDeepRef(doc))
	removeGoneRefs(doc, map[goneRef]bool{{"#/gone", refKindParameter}: true})
}

// Text that only looks like a placeholder is quoted as the document wrote it.
func TestIssuesQuoteAuthoredTextUnchanged(t *testing.T) {
	res := convertSpecText(t, `
openapi: 3.1.0
info: {title: t, version: "1", summary: "#/x-oastools-ref/0"}
paths: {}
components:
  schemas:
    Pair: {type: array, prefixItems: [{type: string}]}
    Use: {type: object, properties: {p: {$ref: "#/components/schemas/Pair/prefixItems/0"}}}
`, "2.0")
	var all strings.Builder
	for _, issue := range res.Issues {
		all.WriteString(issue.Message + " " + issue.Context + "\n")
	}
	assert.NotContains(t, all.String(), "prefixItems/0")
	summary := issuesAtPath(res, "info.summary")
	require.Len(t, summary, 1, "%v", res.Issues)
	assert.Contains(t, summary[0].Message+" "+summary[0].Context, "#/x-oastools-ref/0")
	assert.Equal(t, "#/definitions/Pair/items/0", refsOf(t, res)["p"])
}

// A document built in Go may reach one path item by many routes, and neither the
// visit nor the removal walks each route.
func TestSharedPathItemsAreBounded(t *testing.T) {
	item := &parser.PathItem{}
	for range 60 {
		callback := &parser.Callback{"x": item}
		item = &parser.PathItem{Post: &parser.Operation{
			Callbacks: map[string]*parser.Callback{"a": callback, "b": callback},
		}}
	}
	doc := &parser.OAS3Document{Paths: parser.Paths{"/a": item}}
	assert.False(t, hasDeepRef(doc))
	removeGoneRefs(doc, map[goneRef]bool{{"#/gone", refKindParameter}: true})
}

// A chain of references into the list ends with a removed entry, and goes with
// it.
func TestGoneRefChain(t *testing.T) {
	var spec strings.Builder
	spec.WriteString(`
openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /a:
    get:
      parameters:
        - {name: c, in: cookie, schema: {type: string}}
      responses: {"200": {description: ok}}
`)
	previous := "#/paths/~1a/get/parameters/0"
	for i := range 20 {
		fmt.Fprintf(&spec, "  /p%02d:\n    parameters: [{$ref: %q}]\n", i, previous)
		previous = fmt.Sprintf("#/paths/~1p%02d/parameters/0", i)
	}
	res := convertSpecText(t, spec.String(), "2.0")
	for path, item := range res.Document.(*parser.OAS2Document).Paths {
		assert.Empty(t, item.Parameters, path)
	}
	assert.Equal(t, 20, strings.Count(issueText(res), "is not in the converted document"))
}

// A response whose target is gone is kept, so a reference to it still has one.
func TestRefToADescribedResponseStays(t *testing.T) {
	res := convertSpecText(t, `
openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /a:
    get:
      responses: {"200": {$ref: "#/paths/~1a/trace/responses/200"}}
    put:
      responses: {"200": {$ref: "#/paths/~1a/get/responses/200"}}
    trace:
      responses: {"200": {description: gone}}
`, "2.0")
	item := res.Document.(*parser.OAS2Document).Paths["/a"]
	assert.Empty(t, item.Get.Responses.Codes["200"].Ref)
	assert.Equal(t, "#/paths/~1a/get/responses/200", item.Put.Responses.Codes["200"].Ref)
	assertNoMarks(t, res.Document)
}

func TestSharedEncodingsAreBounded(t *testing.T) {
	enc := &parser.Encoding{}
	for range 60 {
		enc = &parser.Encoding{Encoding: map[string]*parser.Encoding{"a": enc, "b": enc}}
	}
	doc := &parser.OAS3Document{Components: &parser.Components{
		MediaTypes: map[string]*parser.MediaType{"m": {Encoding: map[string]*parser.Encoding{"e": enc}}},
	}}
	assert.False(t, hasDeepRef(doc))
}

// A document of another type is refused as it was given.
func TestNonDocumentRootIsLeftAlone(t *testing.T) {
	schema := &parser.Schema{Properties: map[string]*parser.Schema{
		"a": {Type: "string"},
		"b": {Ref: "#/properties/a"},
	}}
	_, err := New().ConvertParsed(parser.ParseResult{Version: "3.0.3", OASVersion: parser.OASVersion303, Document: schema}, "2.0")
	require.Error(t, err)
	assert.Equal(t, "#/properties/a", schema.Properties["b"].Ref)
	assert.Nil(t, schema.Properties["a"].Extra)
}

func TestLostDiscriminatorRefsNameTheirEntry(t *testing.T) {
	res := convertSpecText(t, `
openapi: 3.2.0
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    Pair: {type: array, prefixItems: [{type: object}, {type: string}]}
    Pet:
      type: object
      discriminator:
        propertyName: k
        mapping: {a: "#/components/schemas/Pair/prefixItems/0", b: "#/components/schemas/Pair/prefixItems/0"}
        defaultMapping: "#/components/schemas/Pair/prefixItems/0"
`, "3.0.3")
	var paths []string
	for _, issue := range res.Issues {
		if strings.Contains(issue.Message, "is not in the converted document") {
			assert.Equal(t, SeverityCritical, issue.Severity)
			paths = append(paths, issue.Path)
		}
	}
	assert.Equal(t, []string{
		"components.schemas.Pet.discriminator.defaultMapping",
		"components.schemas.Pet.discriminator.mapping.a",
		"components.schemas.Pet.discriminator.mapping.b",
	}, paths)
	assert.False(t, res.Success)
}

// A value JSON cannot encode, which YAML can write, changes nothing about how
// references are followed.
func TestMovedRefsBesideAValueJSONCannotEncode(t *testing.T) {
	res := convertSpecText(t, `
swagger: "2.0"
info: {title: t, version: "1"}
paths: {}
definitions:
  Odd: {type: number, example: .nan, description: "\t\na"}
  Pair: {type: array, items: [{type: string, x-oastools-ref-target-0: kept}]}
  Flags:
    type: object
    properties:
      Al%70ha: {type: object, additionalProperties: false}
      Alpha: {type: object, additionalProperties: {type: string}}
  Use:
    type: object
    properties:
      real: {$ref: "#/definitions/Pair/items/0"}
      boolean: {$ref: "#/definitions/Flags/properties/Al%70ha/additionalProperties"}
`, "3.1.0")
	refs := refsOf(t, res)
	assert.Equal(t, "#/components/schemas/Pair/prefixItems/0", refs["real"])
	assert.Equal(t, "#/components/schemas/Flags/properties/Al%2570ha/additionalProperties", refs["boolean"])
	target, found := pathutil.ResolvePointer(decodedOutput(t, res), refs["boolean"])
	require.True(t, found)
	assert.Equal(t, false, target, "the member named as written, not the one it decodes to")
	position := res.Document.(*parser.OAS3Document).Components.Schemas["Pair"].PrefixItems[0]
	assert.Equal(t, map[string]any{"x-oastools-ref-target-0": "kept"}, position.Extra)
}

// Depth alone never ends the visit: a reference far down a schema, or down a
// chain of items or encodings, is reached.
func TestVisitRefNodesReachesDeepNodes(t *testing.T) {
	schema := &parser.Schema{Ref: "#/definitions/Pair/items/0"}
	for range 2000 {
		schema = &parser.Schema{Properties: map[string]*parser.Schema{"p": schema}}
	}
	assert.True(t, hasDeepRef(schema))

	enc := &parser.Encoding{Headers: map[string]*parser.Header{"h": {Ref: "#/paths/x"}}}
	for range 2000 {
		enc = &parser.Encoding{Encoding: map[string]*parser.Encoding{"e": enc}}
	}
	assert.True(t, hasDeepRef(&parser.OAS3Document{Components: &parser.Components{
		MediaTypes: map[string]*parser.MediaType{"m": {Encoding: map[string]*parser.Encoding{"e": enc}}},
	}}))
}

func TestVisitRefNodesEndsOnCycles(t *testing.T) {
	schema := &parser.Schema{}
	schema.Not = schema
	assert.False(t, hasDeepRef(schema))

	enc := &parser.Encoding{}
	enc.ItemEncoding = enc
	items := &parser.Items{}
	items.Items = items
	assert.False(t, hasDeepRef(&parser.OAS3Document{Components: &parser.Components{
		MediaTypes: map[string]*parser.MediaType{"m": {ItemEncoding: enc}},
		Parameters: map[string]*parser.Parameter{"p": {Items: items}},
	}}))
}

// What two places share is visited at each, however deep, since only a node
// inside itself is a cycle.
func TestVisitRefNodesVisitsSharedDeepNodesAtEachPlace(t *testing.T) {
	const length = 1200
	var items *parser.Items
	for range length {
		items = &parser.Items{Items: items}
	}
	seen := 0
	visitRefNodes(&parser.OAS2Document{Parameters: map[string]*parser.Parameter{"a": {Items: items}, "b": {Items: items}}},
		func(_ []string, n refNode) {
			if n.kind == refKindItems {
				seen++
			}
		})
	assert.Equal(t, 2*length, seen)
}

// A rewritten pointer is read back by the same reader, which takes the spelling
// as written first, so it must not also name something else as written.
func TestRestoredPointerNamesOnlyItsTarget(t *testing.T) {
	res := convertSpecText(t, `
openapi: 3.1.0
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    Pair:
      type: object
      properties:
        p%20q: {type: string}
        p%2520q: {type: integer}
        a b: {type: boolean}
        a%20b: {type: number}
        c/d e: {type: array}
        c/d%20e: {type: object}
    Use:
      type: object
      properties:
        percent: {$ref: "#/%63omponents/schemas/Pair/properties/p%2520q"}
        space: {$ref: "#/%63omponents/schemas/Pair/properties/a%20b"}
        plain: {$ref: "#/components/schemas/Pair/properties/p%20q"}
        slashed: {$ref: "#/%63omponents/schemas/Pair/properties/c~1d%20e"}
`, "3.2.0")
	var root any
	require.NoError(t, json.Unmarshal([]byte(documentText(t, res.Document)), &root))
	refs := refsOf(t, res)
	for name, want := range map[string]string{"percent": "string", "space": "boolean", "plain": "string", "slashed": "array"} {
		target, found := pathutil.ResolvePointer(root, refs[name])
		require.True(t, found, "%s: %s", name, refs[name])
		assert.Equal(t, want, target.(map[string]any)["type"], "%s: %s", name, refs[name])
	}
}

func issuesAtPath(res *ConversionResult, path string) []ConversionIssue {
	var out []ConversionIssue
	for _, issue := range res.Issues {
		if issue.Path == path {
			out = append(out, issue)
		}
	}
	return out
}

// A boolean schema holds no mark, so it is found through the schema holding it,
// whether it stays under its keyword or moves with a tuple.
func TestRefsToBooleanSchemas(t *testing.T) {
	spec := `
openapi: 3.1.0
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    Pair: {type: array, prefixItems: [{type: string}], items: false}
    Shut: {type: object, additionalProperties: false}
    Use:
      type: object
      properties:
        moved: {$ref: "#/components/schemas/Pair/items"}
        stays: {$ref: "#/components/schemas/Shut/additionalProperties"}
`
	res := convertSpecText(t, spec, "2.0")
	refs := refsOf(t, res)
	assert.Equal(t, "#/definitions/Pair/additionalItems", refs["moved"])
	assert.Equal(t, "#/definitions/Shut/additionalProperties", refs["stays"])
	assert.Empty(t, issuesAtPath(res, "components.schemas.Use.properties.moved"), "%v", res.Issues)
	assert.Empty(t, issuesAtPath(res, "components.schemas.Use.properties.stays"))

	same := refsOf(t, convertSpecText(t, spec, "3.2.0"))
	assert.Equal(t, "#/components/schemas/Pair/items", same["moved"])
}

// A lost reference is reported where the document wrote it, when that is one
// place.
func TestLostRefIsReportedWhereItWasWritten(t *testing.T) {
	res := convertSpecText(t, `
openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /a:
    put:
      parameters:
        - {name: c, in: cookie, schema: {type: string}}
        - {$ref: "#/paths/~1a/put/parameters/0"}
      responses: {"200": {description: ok}}
`, "2.0")
	var paths []string
	for _, issue := range res.Issues {
		if strings.Contains(issue.Message, "is not in the converted document") {
			paths = append(paths, issue.Path)
		}
	}
	assert.Equal(t, []string{"paths./a.put.parameters.1"}, paths)
}

// Removing a component parameter takes the references naming it too.
func TestRemovedComponentParameterTakesItsReferences(t *testing.T) {
	res := convertSpecText(t, `
openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /a:
    get:
      parameters: [{name: c, in: cookie, schema: {type: string}}]
      responses: {"200": {description: ok}}
    put:
      parameters: [{$ref: "#/components/parameters/Alias"}]
      responses: {"200": {description: ok}}
components:
  parameters:
    Alias: {$ref: "#/paths/~1a/get/parameters/0"}
    Second: {$ref: "#/components/parameters/Al%69as"}
`, "2.0")
	doc := res.Document.(*parser.OAS2Document)
	assert.Empty(t, doc.Parameters)
	assert.Empty(t, doc.Paths["/a"].Put.Parameters)
	// Both aliases, and the operation's reference to one, reach the cookie
	// parameter, which has no OAS 2.0 form.
	requireIssue(t, res, "components.parameters.Alias", SeverityCritical, "Cookie")
	requireIssue(t, res, "components.parameters.Second", SeverityCritical, "Cookie")
	requireIssue(t, res, "paths./a.put.parameters[0]", SeverityCritical, "cookie")
}

func TestUnusedPrefixes(t *testing.T) {
	for text, want := range map[string]string{
		``:                         "p-",
		`p-`:                       "p-0-",
		`p-1-`:                     "p-0-",
		`p-0`:                      "p-0-",
		`p-0- and p-2- and p-1-3-`: "p-3-",
		`p-0-p-1-`:                 "p-2-",
		`p-0- p-0000000001-`:       "p-1-",
	} {
		doc := &parser.OAS3Document{Info: &parser.Info{Description: text}}
		got := unusedPrefixes(doc, [2]string{"p-", "q/"}, [2]string{"-", "/"})
		assert.Equal(t, [2]string{want, "q/"}, got, text)
	}
}

func TestRemovedOAS3ComponentParameterTakesItsReferences(t *testing.T) {
	res := convertSpecText(t, `
swagger: "2.0"
info: {title: t, version: "1"}
paths:
  /a:
    post:
      parameters: [{name: b, in: body, schema: {type: string}}]
      responses: {"200": {description: ok}}
    put:
      parameters: [{$ref: "#/parameters/Alias"}]
      responses: {"200": {description: ok}}
parameters:
  Alias: {$ref: "#/paths/~1a/post/parameters/0"}
`, "3.0.3")
	doc := res.Document.(*parser.OAS3Document)
	assert.Empty(t, doc.Components.Parameters)
	assert.Empty(t, doc.Paths["/a"].Put.Parameters)
}

// An encoded leading slash leaves one reading, the whole fragment decoded.
func TestEncodedLeadingSlash(t *testing.T) {
	res := convertSpecText(t, `
openapi: 3.1.0
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    Pair:
      type: object
      properties:
        p%20q: {type: string}
        p q: {type: integer}
    Use:
      type: object
      properties:
        p: {$ref: "#%2Fcomponents/schemas/Pair/properties/p%20q"}
`, "2.0")
	assert.Equal(t, "#/%64efinitions/Pair/properties/p%20q", refsOf(t, res)["p"])
	target, found := pathutil.ResolvePointer(decodedOutput(t, res), refsOf(t, res)["p"])
	require.True(t, found)
	assert.Equal(t, "integer", target.(map[string]any)["type"])
}

// "00" is not an array index, so such a $ref named nothing and is left alone.
func TestNoncanonicalIndexNamesNothing(t *testing.T) {
	res := convertSpecText(t, `
openapi: 3.1.0
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    Pair: {type: array, prefixItems: [{type: object, additionalProperties: false}]}
    Use: {type: object, properties: {p: {$ref: "#/components/schemas/Pair/prefixItems/00/additionalProperties"}}}
`, "2.0")
	assert.Equal(t, "#/definitions/Pair/prefixItems/00/additionalProperties", refsOf(t, res)["p"])
	assert.NotContains(t, issueText(res), "is not in the converted document")
}

// A boolean schema goes where its keyword's contents go.
func TestBooleanSchemaThatMovesIsFollowed(t *testing.T) {
	for _, tc := range []struct{ name, target, spec, want string }{
		{"items beside a tuple", "2.0", `
openapi: 3.1.0
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    Pair: {type: array, prefixItems: [{type: string}], items: false}
    Use: {type: object, properties: {p: {$ref: "#/components/schemas/Pair/items"}}}
`, "#/definitions/Pair/additionalItems"},
		{"additionalItems beside a tuple", "3.1.0", `
swagger: "2.0"
info: {title: t, version: "1"}
paths: {}
definitions:
  Pair: {type: array, items: [{type: string}], additionalItems: false}
  Use: {type: object, properties: {p: {$ref: "#/definitions/Pair/additionalItems"}}}
`, "#/components/schemas/Pair/items"},
		{"inside a schema that moved", "3.0.3", `
swagger: "2.0"
info: {title: t, version: "1"}
paths: {}
responses: {R: {description: d, schema: {type: object, additionalProperties: false}}}
definitions:
  Use: {type: object, properties: {p: {$ref: "#/responses/R/schema/additionalProperties"}}}
`, "#/components/responses/R/content/application~1json/schema/additionalProperties"},
		{"inside a renamed component", "3.0.3", `
swagger: "2.0"
info: {title: t, version: "1"}
paths: {}
definitions:
  A B: {type: object, additionalProperties: false}
  Use: {type: object, properties: {p: {$ref: "#/definitions/A%20B/additionalProperties"}}}
`, "#/components/schemas/A_B/additionalProperties"},
		{"dropped with its tuple", "3.0.3", `
openapi: 3.1.0
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    Pair: {type: array, prefixItems: [{type: string}], items: false}
    Use: {type: object, properties: {p: {$ref: "#/components/schemas/Pair/items"}}}
`, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			res := convertSpecText(t, tc.spec, tc.target)
			assert.Equal(t, tc.want, refsOf(t, res)["p"], "%v", res.Issues)
			assert.Equal(t, tc.want == "", strings.Contains(issueText(res), "is not in the converted document"))
			assertNoMarks(t, res.Document)
		})
	}
}

func decodedOutput(t *testing.T, res *ConversionResult) any {
	t.Helper()
	root := decodedValue(res.Document)
	require.NotNil(t, root)
	return root
}

// Every list a parameter can sit in is pruned.
func TestRemoveGoneRefsReachesEveryList(t *testing.T) {
	gone := map[goneRef]bool{{"#/gone", refKindParameter}: true}
	item := func() *parser.PathItem {
		list := func() []*parser.Parameter { return []*parser.Parameter{{Ref: "#/gone"}, {Ref: "#/kept"}} }
		return &parser.PathItem{
			Parameters:           list(),
			Get:                  &parser.Operation{Parameters: list()},
			AdditionalOperations: map[string]*parser.Operation{"PURGE": {Parameters: list()}},
		}
	}
	doc := &parser.OAS3Document{
		Paths:      parser.Paths{"/a": item()},
		Webhooks:   map[string]*parser.PathItem{"w": item()},
		Components: &parser.Components{PathItems: map[string]*parser.PathItem{"p": item()}},
	}
	removeGoneRefs(doc, gone)
	for _, got := range []*parser.PathItem{doc.Paths["/a"], doc.Webhooks["w"], doc.Components.PathItems["p"]} {
		assert.Len(t, got.Parameters, 1)
		assert.Len(t, got.Get.Parameters, 1)
		assert.Len(t, got.AdditionalOperations["PURGE"].Parameters, 1)
	}
}

// A document built in Go may hold nil entries.
func TestVisitRefNodesSkipsNilEntries(t *testing.T) {
	assert.False(t, hasDeepRef((*parser.OAS2Document)(nil)))
	assert.False(t, hasDeepRef((*parser.OAS3Document)(nil)))
	assert.False(t, hasDeepRef(&parser.OAS3Document{
		Paths: parser.Paths{"/a": {Get: &parser.Operation{Parameters: []*parser.Parameter{nil}}}, "/b": nil},
		Components: &parser.Components{
			Schemas:         map[string]*parser.Schema{"s": nil},
			Responses:       map[string]*parser.Response{"r": nil},
			Parameters:      map[string]*parser.Parameter{"p": nil},
			Examples:        map[string]*parser.Example{"e": nil},
			RequestBodies:   map[string]*parser.RequestBody{"b": nil},
			Headers:         map[string]*parser.Header{"h": nil},
			SecuritySchemes: map[string]*parser.SecurityScheme{"x": nil},
			Links:           map[string]*parser.Link{"l": nil},
			Callbacks:       map[string]*parser.Callback{"c": nil},
			CallbackRefs:    map[string]*parser.Reference{"d": nil},
			PathItems:       map[string]*parser.PathItem{"i": nil},
			MediaTypes:      map[string]*parser.MediaType{"m": nil},
		},
	}))
	var op *parser.Operation
	(&refVisitor{visit: func([]string, refNode) {}}).operation(op)
}

// A boolean that is no schema is held by no schema to mark, and its $ref is left
// as written.
func TestRefToABooleanOutsideASchema(t *testing.T) {
	res := convertSpecText(t, `
openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  parameters:
    Q: {name: q, in: path, required: true, schema: {type: string}}
  schemas:
    Use: {type: object, properties: {p: {$ref: "#/components/parameters/Q/required"}}}
`, "2.0")
	assert.Equal(t, "#/parameters/Q/required", refsOf(t, res)["p"])
}

// Finding the $refs to a boolean schema of one schema does not read those to
// every other one, so a conversion does not cost the schemas times the $refs.
func TestBooleanRefsAreFoundThroughTheirSchema(t *testing.T) {
	const rounds, calls = 4, 50
	// The loop allocates nothing, so its time is compared with that of the same
	// calls in a small document. The quickest of several rounds leaves out what
	// else the machine was doing.
	quickest := func(count int, find func(*movedRefs, *parser.Schema)) time.Duration {
		schemas := make(map[string]*parser.Schema, 2*count)
		for i := range count {
			n := strconv.Itoa(i)
			schemas["L"+n] = &parser.Schema{Type: []any{"array", "string"}, Items: false}
			schemas["R"+n] = &parser.Schema{Ref: "#/components/schemas/L" + n + "/items"}
		}
		parsed := parser.ParseResult{Version: "3.1.0", OASVersion: parser.OASVersion310, Document: &parser.OAS3Document{
			OpenAPI: "3.1.0", OASVersion: parser.OASVersion310,
			Info: &parser.Info{Title: "t", Version: "1"}, Components: &parser.Components{Schemas: schemas},
		}}
		moved, endless := markDeepRefs(&parsed, parser.OASVersion303)
		require.False(t, endless)
		require.Len(t, moved.booleans, count)
		doc, ok := parsed.Document.(*parser.OAS3Document)
		require.True(t, ok)
		best := time.Duration(math.MaxInt64)
		for round := range rounds {
			start := time.Now()
			for i := range calls {
				find(moved, doc.Components.Schemas["L"+strconv.Itoa(round*calls+i)])
			}
			best = min(best, time.Since(start))
		}
		return best
	}
	for name, find := range map[string]func(*movedRefs, *parser.Schema){
		"followBooleanItems": func(m *movedRefs, s *parser.Schema) { m.followBooleanItems(s, &parser.Schema{}) },
		// Under a keyword no $ref names, none ends the search early.
		"namesBoolean": func(m *movedRefs, s *parser.Schema) { m.namesBoolean(s, fieldAdditionalItems) },
	} {
		t.Run(name, func(t *testing.T) {
			// Reading every $ref takes 200 times as long in the larger document.
			assert.Less(t, quickest(200*rounds*calls, find), 20*quickest(rounds*calls, find)+time.Millisecond)
		})
	}
}

// A $ref to a boolean schema that has moved is one to where it went, and no
// longer to where it was.
func TestBooleanRefLeavesTheSchemaItMovedFrom(t *testing.T) {
	const mark = "x-mark-0"
	moved := &movedRefs{
		markPrefix: "x-mark-",
		marks:      map[string]int{mark: 0},
		targets:    []int{0, 0},
		booleans:   map[int]booleanSlot{0: {written: fieldItems}, 1: {written: fieldUnevaluatedItems}},
		booleansIn: map[int][]int{0: {0, 1}},
	}
	from, first, second := &parser.Schema{Extra: map[string]any{mark: true}}, &parser.Schema{}, &parser.Schema{}
	moved.followBooleanItems(from, first)
	moved.followBooleanItems(from, second)

	assert.False(t, moved.namesBoolean(from, fieldItems))
	assert.True(t, moved.namesBoolean(from, fieldUnevaluatedItems), "one under another keyword stays")
	assert.True(t, moved.namesBoolean(first, fieldItems))
	assert.Empty(t, second.Extra, "nothing was left to follow")
	unmarked := &parser.Schema{Extra: map[string]any{"x-owner": "a"}}
	assert.False(t, moved.namesBoolean(unmarked, fieldUnevaluatedItems), "an extension of the document is no mark")
}

// Only a tuple moves a boolean schema to another keyword.
func TestBooleanSchemaWithoutATupleKeepsItsKeyword(t *testing.T) {
	res := convertSpecText(t, `
openapi: 3.1.0
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    List: {type: array, items: false}
    Use: {type: object, properties: {p: {$ref: "#/components/schemas/List/items"}}}
`, "2.0")
	assert.Equal(t, "#/definitions/List/items", refsOf(t, res)["p"])

	// additionalItems beside items that is no list means nothing, and is
	// dropped rather than taken for the items beside it.
	res = convertSpecText(t, `
swagger: "2.0"
info: {title: t, version: "1"}
paths: {}
definitions:
  List: {type: array, items: false, additionalItems: false}
  Use: {type: object, properties: {p: {$ref: "#/definitions/List/additionalItems"}}}
`, "3.1.0")
	assert.Empty(t, refsOf(t, res)["p"])
}

func TestFindValueReadsCanonicalIndexesOnly(t *testing.T) {
	list := map[string]any{"a": []any{true}}
	value, found := findValue(list, []string{"a", "0"})
	assert.True(t, found)
	assert.Equal(t, true, value)
	for _, token := range []string{"00", "+0", "-0", "1"} {
		_, found := findValue(list, []string{"a", token})
		assert.False(t, found, token)
	}
}

// Path items shared along many routes would be copied once for each.
func TestHeavilySharedPathItemsAreNotCopied(t *testing.T) {
	item := &parser.PathItem{}
	for range 20 {
		callback := &parser.Callback{"x": item}
		item = &parser.PathItem{Post: &parser.Operation{
			Callbacks: map[string]*parser.Callback{"a": callback, "b": callback},
		}}
	}
	deep, endless := surveyRefs(&parser.OAS3Document{
		Paths:      parser.Paths{"/a": item},
		Components: &parser.Components{Schemas: map[string]*parser.Schema{"Use": {Ref: "#/components/schemas/Use/not"}}},
	})
	assert.True(t, deep)
	assert.True(t, endless)
}

// A conversion copies what it keeps, which a cycle would follow without end, so
// a document holding one, as only one built in Go can, is refused whatever the
// direction and whether or not it has a deep $ref.
func TestCyclicDocumentIsRefused(t *testing.T) {
	item := &parser.PathItem{}
	item.Post = &parser.Operation{Callbacks: map[string]*parser.Callback{"x": {"e": item}}}
	self := &parser.Schema{}
	self.AllOf = []*parser.Schema{self}
	first, second := &parser.Schema{}, &parser.Schema{}
	first.Not, second.Not = second, first
	enc := &parser.Encoding{}
	enc.ItemEncoding = enc
	deep := &parser.Schema{Ref: "#/components/schemas/Use/not"}

	for name, components := range map[string]*parser.Components{
		"callbacks":       {Callbacks: map[string]*parser.Callback{"c": {"e": item}}},
		"schema":          {Schemas: map[string]*parser.Schema{"S": self}},
		"two schemas":     {Schemas: map[string]*parser.Schema{"S": first}},
		"encoding":        {MediaTypes: map[string]*parser.MediaType{"m": {ItemEncoding: enc}}},
		"with a deep ref": {Schemas: map[string]*parser.Schema{"S": self, "Use": deep}},
	} {
		for _, target := range []string{"2.0", "3.2.0"} {
			t.Run(name+" to "+target, func(t *testing.T) {
				res, err := New().ConvertParsed(parser.ParseResult{
					Version: "3.1.0", OASVersion: parser.OASVersion310,
					Document: &parser.OAS3Document{
						OpenAPI: "3.1.0", OASVersion: parser.OASVersion310,
						Info:       &parser.Info{Title: "t", Version: "1"},
						Components: components,
					},
				}, target)
				require.ErrorContains(t, err, "cycle")
				assert.Nil(t, res)
			})
		}
	}
}

// Many path items that are each reached once are no cycle, however many.
func TestManyDistinctPathItemsAreNotACycle(t *testing.T) {
	// More than the limit past the limit, so that counting them as repeats
	// would cross it.
	paths := make(parser.Paths, 2*refVisitItemLimit+10)
	for i := range 2*refVisitItemLimit + 10 {
		paths[fmt.Sprintf("/%d", i)] = &parser.PathItem{}
	}
	_, endless := surveyRefs(&parser.OAS3Document{Paths: paths})
	assert.False(t, endless)
}

// A cycle is found however little of the visit budget is left when it is
// reached, and wherever on it the budget runs out.
func TestCyclesFoundPastTheVisitBudget(t *testing.T) {
	original := refVisitBudget
	t.Cleanup(func() { refVisitBudget = original })

	self := &parser.Schema{}
	self.AllOf = []*parser.Schema{self}
	first, second := &parser.Schema{}, &parser.Schema{}
	first.Not, second.Not = second, first
	enc := &parser.Encoding{}
	enc.ItemEncoding = enc

	for budget := range 5 {
		refVisitBudget = budget
		for name, root := range map[string]any{
			"self":     self,
			"pair":     first,
			"encoding": &parser.OAS3Document{Components: &parser.Components{MediaTypes: map[string]*parser.MediaType{"m": {ItemEncoding: enc}}}},
		} {
			_, endless := surveyRefs(root)
			assert.True(t, endless, "%s with budget %d", name, budget)
		}
		// A schema shared without a cycle is not one, past the budget too.
		shared := &parser.Schema{Type: "string"}
		_, endless := surveyRefs(&parser.Schema{AllOf: []*parser.Schema{shared, shared, {Not: shared}}})
		assert.False(t, endless, "shared with budget %d", budget)
	}
}

// "~2" is no escape, so a $ref holding it names nothing and is left alone.
func TestInvalidTildeEscapeNamesNothing(t *testing.T) {
	res := convertSpecText(t, `
openapi: 3.1.0
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    Pair: {type: object, properties: {"a~2": {type: string}, "b~": {type: string}}}
    Use:
      type: object
      properties:
        two: {$ref: "#%2Fcomponents/schemas/Pair/properties/a~2"}
        bare: {$ref: "#/components/schemas/Pair/properties/b~"}
        good: {$ref: "#/components/schemas/Pair/properties/a~02"}
`, "2.0")
	refs := refsOf(t, res)
	assert.Equal(t, "#%2Fcomponents/schemas/Pair/properties/a~2", refs["two"])
	assert.Equal(t, "#/definitions/Pair/properties/b~", refs["bare"])
	assert.Equal(t, "#/definitions/Pair/properties/a~02", refs["good"])
}

// A member holding null is there, so its spelling as written is the one read.
func TestNullMemberIsAValue(t *testing.T) {
	reader := newDocReader(map[string]any{"a": nil})
	assert.True(t, reader.has([]string{"a"}))
	assert.False(t, reader.has([]string{"b"}))
}

// A spelling that is no pointer as written is read decoded, even where a member
// happens to be named that way.
func TestPointerSpellingsAgreeWithTheReader(t *testing.T) {
	source := map[string]any{"a~%30": "literal", "a~": "decoded"}
	assert.Equal(t, [][]string{{"a~"}}, pointerSpellingsOf("#/a~%30", newDocReader(source)))
	value, found := pathutil.ResolvePointer(source, "#/a~%30")
	require.True(t, found)
	assert.Equal(t, "decoded", value)
}

// A pointer key reads back as the tokens it was built from, so a token holding
// "/" or "~", or none at all, is still one token.
func TestPointerKeyKeepsEachToken(t *testing.T) {
	for _, tokens := range [][]string{
		{"paths", "/pets/{id}", "a~b", "", "~1"},
		{""},
		{"components", "schemas", "Pet"},
	} {
		assert.Equal(t, tokens, pointerTokens(pointerKey(tokens)))
		assert.Equal(t, pointerKey(tokens), string(appendPointerKey(nil, tokens)))
	}
	assert.Equal(t, "/a//b", pointerKey([]string{"a", "", "b"}))
}

// hasDeepRef reports whether any $ref of doc is a deep one.
func hasDeepRef(doc any) bool {
	deep, _ := surveyRefs(doc)
	return deep
}

// assertNoDanglingRefs fails for each local $ref of doc naming nothing doc
// holds.
func assertNoDanglingRefs(t *testing.T, doc any) {
	t.Helper()
	output := newDocReader(doc)
	visitRefNodes(doc, func(path []string, n refNode) {
		if n.ref == nil || !strings.HasPrefix(*n.ref, "#") {
			return
		}
		found := slices.ContainsFunc(pointerSpellingsOf(*n.ref, output), output.has)
		assert.True(t, found, "$ref %q at %v names nothing in the output", *n.ref, path)
	})
}

// A component parameter removed because its own $ref is gone takes every
// parameter $ref naming it with it, however long the chain, in each direction
// that keeps component parameters.
func TestRemovedParameterChainTakesItsReferences(t *testing.T) {
	gone := func(ref string) string {
		return fmt.Sprintf("$ref %q names something that is not in the converted document", ref)
	}
	type issue struct{ path, message string }
	tests := []struct {
		name, spec string
		targets    []string
		// want is every critical issue, where the paths and messages name
		// what the author wrote.
		want []issue
		// criticals counts the critical issues where they do not.
		criticals int
		// kept counts the operation's parameters left, which are inline.
		kept int
	}{
		{
			name:    "OAS 3.0 two links",
			targets: []string{"3.1.0", "3.2.0"},
			spec: `
openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /a:
    get:
      parameters: [{$ref: '#/components/parameters/A'}]
      responses: {'200': {description: ok}}
components:
  parameters:
    A: {$ref: '#/components/parameters/B'}
    B: {$ref: '#/components/schemas/S/properties/p'}
  schemas:
    S: {type: object, properties: {p: {type: string}}}
`,
			want: []issue{
				{"components.parameters.A", gone("#/components/parameters/B")},
				{"components.parameters.B", gone("#/components/schemas/S/properties/p")},
				{"paths./a.get.parameters.0", gone("#/components/parameters/A")},
			},
		},
		{
			name:    "OAS 3.0 three links",
			targets: []string{"3.1.0", "3.2.0"},
			spec: `
openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /a:
    get:
      parameters: [{$ref: '#/components/parameters/A'}]
      responses: {'200': {description: ok}}
components:
  parameters:
    A: {$ref: '#/components/parameters/B'}
    B: {$ref: '#/components/parameters/C'}
    C: {$ref: '#/components/schemas/S/properties/p'}
  schemas:
    S: {type: object, properties: {p: {type: string}}}
`,
			want: []issue{
				{"components.parameters.A", gone("#/components/parameters/B")},
				{"components.parameters.B", gone("#/components/parameters/C")},
				{"components.parameters.C", gone("#/components/schemas/S/properties/p")},
				{"paths./a.get.parameters.0", gone("#/components/parameters/A")},
			},
		},
		{
			name:    "OAS 3.0 operation names the middle link",
			targets: []string{"3.1.0", "3.2.0"},
			spec: `
openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /a:
    get:
      parameters: [{$ref: '#/components/parameters/B'}]
      responses: {'200': {description: ok}}
components:
  parameters:
    A: {$ref: '#/components/parameters/B'}
    B: {$ref: '#/components/parameters/C'}
    C: {$ref: '#/components/schemas/S/properties/p'}
  schemas:
    S: {type: object, properties: {p: {type: string}}}
`,
			want: []issue{
				{"components.parameters.A", gone("#/components/parameters/B")},
				{"components.parameters.B", gone("#/components/parameters/C")},
				{"components.parameters.C", gone("#/components/schemas/S/properties/p")},
				{"paths./a.get.parameters.0", gone("#/components/parameters/B")},
			},
		},
		{
			name:    "OAS 2.0 two links",
			targets: []string{"3.0.3", "3.1.0", "3.2.0"},
			spec: `
swagger: "2.0"
info: {title: t, version: "1"}
paths:
  /a:
    get:
      parameters: [{$ref: '#/parameters/A'}]
      responses: {'200': {description: ok}}
parameters:
  A: {$ref: '#/parameters/B'}
  B: {$ref: '#/definitions/S/properties/p'}
definitions:
  S: {type: object, properties: {p: {type: string}}}
`,
			criticals: 3,
		},
		{
			name:    "OAS 2.0 three links",
			targets: []string{"3.0.3", "3.1.0", "3.2.0"},
			spec: `
swagger: "2.0"
info: {title: t, version: "1"}
paths:
  /a:
    get:
      parameters: [{$ref: '#/parameters/A'}]
      responses: {'200': {description: ok}}
parameters:
  A: {$ref: '#/parameters/B'}
  B: {$ref: '#/parameters/C'}
  C: {$ref: '#/definitions/S/properties/p'}
definitions:
  S: {type: object, properties: {p: {type: string}}}
`,
			criticals: 4,
		},
		{
			name:    "OAS 2.0 operation names the middle link",
			targets: []string{"3.0.3", "3.1.0", "3.2.0"},
			spec: `
swagger: "2.0"
info: {title: t, version: "1"}
paths:
  /a:
    get:
      parameters: [{$ref: '#/parameters/B'}]
      responses: {'200': {description: ok}}
parameters:
  A: {$ref: '#/parameters/B'}
  B: {$ref: '#/parameters/C'}
  C: {$ref: '#/definitions/S/properties/p'}
definitions:
  S: {type: object, properties: {p: {type: string}}}
`,
			criticals: 4,
		},
		{
			name:    "OAS 3.0 names needing escape",
			targets: []string{"3.1.0", "3.2.0"},
			spec: `
openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /a:
    get:
      parameters:
        - {$ref: '#/components/parameters/x~1y'}
        - {$ref: '#/components/parameters/x%2Fz'}
        - {name: q, in: query, schema: {type: string}}
      responses: {'200': {description: ok}}
components:
  parameters:
    x/y: {$ref: '#/components/parameters/B'}
    x/z: {$ref: '#/components/parameters/B'}
    B: {$ref: '#/components/schemas/S/properties/p'}
  schemas:
    S: {type: object, properties: {p: {type: string}}}
`,
			want: []issue{
				{"components.parameters.B", gone("#/components/schemas/S/properties/p")},
				{"components.parameters.x/y", gone("#/components/parameters/B")},
				{"components.parameters.x/z", gone("#/components/parameters/B")},
				{"paths./a.get.parameters.0", gone("#/components/parameters/x~1y")},
				{"paths./a.get.parameters.1", gone("#/components/parameters/x%2Fz")},
			},
			kept: 1,
		},
		{
			name:    "OAS 2.0 names needing escape",
			targets: []string{"3.0.3", "3.1.0", "3.2.0"},
			spec: `
swagger: "2.0"
info: {title: t, version: "1"}
paths:
  /a:
    get:
      parameters:
        - {$ref: '#/parameters/a~1b'}
        - {$ref: '#/parameters/a%2Fb'}
        - {name: q, in: query, type: string}
      responses: {'200': {description: ok}}
parameters:
  a/b: {$ref: '#/parameters/x~0y'}
  x~y: {$ref: '#/definitions/S/properties/p'}
definitions:
  S: {type: object, properties: {p: {type: string}}}
`,
			criticals: 4,
			kept:      1,
		},
	}
	for _, tt := range tests {
		for _, target := range tt.targets {
			t.Run(tt.name+" to "+target, func(t *testing.T) {
				res := convertSpecText(t, tt.spec, target)
				var got []issue
				for _, i := range res.Issues {
					if i.Severity == SeverityCritical {
						got = append(got, issue{i.Path, i.Message})
					}
				}
				slices.SortFunc(got, func(a, b issue) int { return strings.Compare(a.path, b.path) })
				if tt.want != nil {
					assert.Equal(t, tt.want, got)
				} else {
					assert.Len(t, got, tt.criticals, "one per link and one per operation $ref")
				}
				doc := res.Document.(*parser.OAS3Document)
				params := doc.Paths["/a"].Get.Parameters
				assert.Len(t, params, tt.kept)
				for _, param := range params {
					assert.Empty(t, param.Ref)
				}
				if doc.Components != nil {
					assert.Empty(t, doc.Components.Parameters)
				}
				assertNoDanglingRefs(t, res.Document)
			})
		}
	}
}
