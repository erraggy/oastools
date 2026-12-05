package converter

import (
	"reflect"
	"strings"
	"testing"

	"github.com/erraggy/oastools/parser"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// convertPathItems converts spec, asserting that the source is not written to
// and that no mark is left in the output.
func convertPathItems(t *testing.T, spec, target string) *ConversionResult {
	t.Helper()
	parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(spec)))
	require.NoError(t, err)
	before := documentText(t, parsed.Document)
	res, err := ConvertWithOptions(WithParsed(*parsed), WithTargetVersion(target))
	require.NoError(t, err)
	assert.Equal(t, before, documentText(t, parsed.Document), "the source is not written to")
	assertNoMarks(t, res.Document)
	return res
}

func pathsOf(t *testing.T, res *ConversionResult) map[string]*parser.PathItem {
	t.Helper()
	switch doc := res.Document.(type) {
	case *parser.OAS2Document:
		return doc.Paths
	case *parser.OAS3Document:
		return doc.Paths
	}
	require.Fail(t, "unexpected document type")
	return nil
}

func TestPathItemRefIsCarried(t *testing.T) {
	const paths = `
paths:
  /a: {get: {responses: {"200": {description: ok}}}}
  /local: {$ref: "#/paths/~1a"}
  /ext: {$ref: "common.yaml#/paths/~1x"}
`
	cases := []struct{ name, version, target string }{
		{"2.0 to 3.0", `swagger: "2.0"`, "3.0.3"},
		{"2.0 to 3.1", `swagger: "2.0"`, "3.1.0"},
		{"2.0 to 3.2", `swagger: "2.0"`, "3.2.0"},
		{"3.0 to 2.0", `openapi: 3.0.3`, "2.0"},
		{"3.1 to 2.0", `openapi: 3.1.0`, "2.0"},
		{"3.2 to 2.0", `openapi: 3.2.0`, "2.0"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res := convertPathItems(t, tc.version+"\ninfo: {title: t, version: \"1\"}"+paths, tc.target)
			out := pathsOf(t, res)
			assert.Equal(t, "#/paths/~1a", out["/local"].Ref)
			assert.Equal(t, "common.yaml#/paths/~1x", out["/ext"].Ref)
			assert.Empty(t, issuesAt(res, "paths./local"))
			requireIssue(t, res, "paths./ext", SeverityWarning, "common.yaml#/paths/~1x")
			requireValidOutput(t, res)
		})
	}
}

func TestPathItemRefToExtensionIsReported(t *testing.T) {
	for _, tc := range []struct{ version, target string }{{`swagger: "2.0"`, "3.0.3"}, {`openapi: 3.0.3`, "2.0"}} {
		res := convertPathItems(t, tc.version+`
info: {title: t, version: "1"}
x-items: {a: {get: {responses: {"200": {description: ok}}}}}
paths:
  /a: {$ref: "#/x-items/a"}
`, tc.target)
		assert.Equal(t, "#/x-items/a", pathsOf(t, res)["/a"].Ref)
		requireIssue(t, res, "paths./a", SeverityWarning, "#/x-items/a")
	}
}

func TestComponentPathItemIsWrittenIntoThePath(t *testing.T) {
	res := convertPathItems(t, `
openapi: 3.1.0
info: {title: t, version: "1"}
paths:
  /one: {$ref: "#/components/pathItems/Item"}
  /alias: {$ref: "#/components/pathItems/Alias"}
  /encoded: {$ref: "#/components/pathItems/Oth%65r"}
components:
  pathItems:
    Alias: {$ref: "#/components/pathItems/Item", summary: aliased, x-alias: 1}
    Item:
      description: shared
      x-item: 2
      parameters: [{name: q, in: query, schema: {type: string}}]
      post:
        operationId: mk
        requestBody: {$ref: "#/components/requestBodies/Thing"}
        responses: {"200": {description: ok, content: {application/json: {schema: {$ref: "#/components/schemas/Thing"}}}}}
    Other:
      put:
        requestBody:
          content: {multipart/form-data: {schema: {type: object, properties: {f: {type: string, format: binary}}}}}
        responses: {"200": {description: ok}}
  requestBodies:
    Thing: {content: {application/json: {schema: {$ref: "#/components/schemas/Thing"}}}}
  schemas:
    Thing: {type: object}
`, "2.0")
	requireValidOutput(t, res)
	out := pathsOf(t, res)

	for _, path := range []string{"/one", "/alias"} {
		item := out[path]
		assert.Empty(t, item.Ref, path)
		requireIssue(t, res, "paths."+path+".description", SeverityInfo, "description")
		assert.Equal(t, 2, item.Extra["x-item"], path)
		require.Len(t, item.Parameters, 1, path)
		assert.Equal(t, "string", item.Parameters[0].Type, path)
		require.NotNil(t, item.Post, path)
		require.Len(t, item.Post.Parameters, 1, path)
		assert.Equal(t, "#/parameters/Thing", item.Post.Parameters[0].Ref, path)
		assert.Equal(t, "#/definitions/Thing", item.Post.Responses.Codes["200"].Schema.Ref, path)
	}
	requireIssue(t, res, "paths./alias.summary", SeverityInfo, "summary")
	assert.Equal(t, 1, out["/alias"].Extra["x-alias"])
	assert.Empty(t, issuesAt(res, "paths./one.summary"))

	// Paths are written in sorted order, so /alias keeps the operationId.
	assert.Equal(t, "mk", out["/alias"].Post.OperationID)
	assert.Empty(t, out["/one"].Post.OperationID)
	requireIssue(t, res, "paths./one.post.operationId", SeverityWarning, `"mk"`)
	assert.Empty(t, issuesAt(res, "paths./alias.post.operationId"))

	require.NotNil(t, out["/encoded"].Put)
	assert.Zero(t, res.CriticalCount, "%v", res.Issues)
}

// A path item written into the path converts as one the document declared there.
func TestInlinedPathItemConvertsAsAWrittenOne(t *testing.T) {
	const head = `
openapi: 3.1.0
info: {title: t, version: "1"}
`
	const item = `
      parameters: [{name: id, in: header, required: true, schema: {type: string}}]
      put:
        requestBody:
          content: {multipart/form-data: {schema: {type: object, properties: {f: {type: string, format: binary}}}}}
        responses: {"200": {description: ok, headers: {X-N: {schema: {type: integer}}}}}
      post:
        parameters: [{$ref: "#/components/parameters/Limit"}]
        requestBody: {$ref: "#/components/requestBodies/Thing"}
        responses: {default: {$ref: "#/components/responses/Err"}}
      trace: {responses: {"200": {description: ok}}}
`
	const shared = `
  parameters:
    Limit: {name: limit, in: query, schema: {type: integer}}
  requestBodies:
    Thing: {required: true, content: {application/xml: {schema: {type: object}}}}
  responses:
    Err: {description: no, content: {application/json: {schema: {type: string}}}}
`
	written := convertPathItems(t, head+"paths:\n  /a:"+item+"components:"+shared, "2.0")
	inlined := convertPathItems(t, head+"paths:\n  /a: {$ref: \"#/components/pathItems/A\"}\ncomponents:\n  pathItems:\n    A:"+
		strings.ReplaceAll(item, "\n  ", "\n    ")+shared, "2.0")
	assert.Equal(t, documentText(t, written.Document), documentText(t, inlined.Document))
	assert.ElementsMatch(t, written.Issues, inlined.Issues)
}

func TestPathItemFieldsBesideAnInlinedRef(t *testing.T) {
	res := convertPathItems(t, `
openapi: 3.2.0
info: {title: t, version: "1"}
paths:
  /two:
    $ref: "#/components/pathItems/Item"
    summary: local
    x-both: local
    additionalOperations: {PURGE: {responses: {"200": {description: ok}}}}
    parameters: [{name: here, in: query, schema: {type: string}}]
    get: {responses: {"200": {description: mine}}}
    head: {responses: {"200": {description: local only}}}
    servers: [{url: "https://local.example.com"}]
components:
  pathItems:
    Item:
      summary: shared
      description: kept
      x-both: shared
      x-shared: 1
      additionalOperations: {COPY: {responses: {"200": {description: ok}}}}
      parameters: [{name: there, in: query, schema: {type: string}}]
      get: {operationId: theirs, responses: {"200": {description: theirs}}}
      delete: {responses: {"200": {description: ok}}}
`, "2.0")
	requireValidOutput(t, res)
	item := pathsOf(t, res)["/two"]
	assert.Empty(t, item.Ref)
	requireIssue(t, res, "paths./two.description", SeverityInfo, "description")
	assert.Equal(t, "local", item.Extra["x-both"])
	require.Len(t, item.Parameters, 1)
	assert.Equal(t, "here", item.Parameters[0].Name)
	assert.Equal(t, "mine", item.Get.Responses.Codes["200"].Description)
	assert.NotNil(t, item.Delete)
	var both []string
	for _, issue := range res.Issues {
		if strings.Contains(issue.Message, "declared both") {
			both = append(both, issue.Path)
		}
	}
	assert.ElementsMatch(t, []string{"paths./two.summary", "paths./two.parameters", "paths./two.get", "paths./two.x-both"}, both)
}

// An operation declared beside a $ref is not a copy of the one it hides, so the
// next path to take that one keeps its operationId.
func TestOperationBesideARefIsNotACopy(t *testing.T) {
	res := convertPathItems(t, `
openapi: 3.1.0
info: {title: t, version: "1"}
paths:
  /a: {$ref: "#/components/pathItems/Item", get: {responses: {"200": {description: mine}}}}
  /b: {$ref: "#/components/pathItems/Item"}
components:
  pathItems:
    Item: {get: {operationId: theirs, responses: {"200": {description: theirs}}}}
`, "2.0")
	assert.Equal(t, "theirs", pathsOf(t, res)["/b"].Get.OperationID)
	assert.Empty(t, issuesAt(res, "paths./b.get.operationId"))
}

func TestPathItemRefToADroppedLocation(t *testing.T) {
	res := convertPathItems(t, `
openapi: 3.1.0
info: {title: t, version: "1"}
paths:
  /hook: {$ref: "#/webhooks/ping"}
  /callback: {$ref: "#/paths/~1sub/post/callbacks/done/%7B$request.body%23~1url%7D"}
  /shared: {$ref: "#/components/callbacks/Done/%7B$request.body%23~1url%7D"}
  /viapath: {$ref: "#/paths/~1hook"}
  /sub:
    post:
      callbacks:
        done: {"{$request.body#/url}": {put: {responses: {"200": {description: callback}}}}}
      responses: {"200": {description: ok}}
webhooks:
  ping: {get: {responses: {"200": {description: webhook}}}}
components:
  callbacks:
    Done: {"{$request.body#/url}": {patch: {responses: {"200": {description: component}}}}}
`, "2.0")
	requireValidOutput(t, res)
	out := pathsOf(t, res)
	for path, want := range map[string]string{"/hook": "webhook", "/callback": "callback", "/shared": "component"} {
		item := out[path]
		assert.Empty(t, item.Ref, path)
		ops := parser.GetOperations(item, parser.OASVersion20)
		var got []string
		for _, op := range ops {
			if op != nil {
				got = append(got, op.Responses.Codes["200"].Description)
			}
		}
		assert.Equal(t, []string{want}, got, path)
	}
	// A path stays in the output, so a $ref to one is kept.
	assert.Equal(t, "#/paths/~1hook", out["/viapath"].Ref)
}

func TestPathItemAliasEndingOutsideComponents(t *testing.T) {
	res := convertPathItems(t, `
openapi: 3.1.0
info: {title: t, version: "1"}
paths:
  /a: {get: {responses: {"200": {description: ok}}}}
  /local: {$ref: "#/components/pathItems/Local"}
  /ext: {$ref: "#/components/pathItems/External"}
components:
  pathItems:
    Local: {$ref: "#/paths/~1a", summary: via}
    External: {$ref: "common.yaml#/x"}
`, "2.0")
	requireValidOutput(t, res)
	out := pathsOf(t, res)
	assert.Equal(t, "#/paths/~1a", out["/local"].Ref)
	requireIssue(t, res, "paths./local.summary", SeverityInfo, "summary")
	assert.Equal(t, "common.yaml#/x", out["/ext"].Ref)
	requireIssue(t, res, "paths./ext", SeverityWarning, "common.yaml#/x")
}

func TestPathItemRefThatReachesNothing(t *testing.T) {
	res := convertPathItems(t, `
openapi: 3.1.0
info: {title: t, version: "1"}
paths:
  /missing: {$ref: "#/components/pathItems/Nope"}
  /cycle: {$ref: "#/components/pathItems/A"}
  /null: {$ref: "#/components/pathItems/Null"}
components:
  pathItems:
    A: {$ref: "#/components/pathItems/B"}
    B: {$ref: "#/components/pathItems/A", get: {responses: {"200": {description: ok}}}}
    Null:
`, "2.0")
	requireValidOutput(t, res)
	out := pathsOf(t, res)
	for _, path := range []string{"/missing", "/cycle", "/null"} {
		assert.Empty(t, out[path].Ref, path)
	}
	assert.NotNil(t, out["/cycle"].Get, "what the cycle declares is kept")
	requireIssue(t, res, "paths./missing", SeverityCritical, "#/components/pathItems/Nope")
	requireIssue(t, res, "paths./cycle", SeverityCritical, "#/components/pathItems/A")
	requireIssue(t, res, "paths./null", SeverityCritical, "#/components/pathItems/Null")
}

func TestPathItemRefWithoutComponents(t *testing.T) {
	res := convertPathItems(t, `
openapi: 3.1.0
info: {title: t, version: "1"}
paths:
  /missing: {$ref: "#/components/pathItems/Nope"}
`, "2.0")
	assert.Empty(t, pathsOf(t, res)["/missing"].Ref)
	requireIssue(t, res, "paths./missing", SeverityCritical, "#/components/pathItems/Nope")
}

func TestRefsIntoAnInlinedPathItem(t *testing.T) {
	res := convertPathItems(t, `
openapi: 3.1.0
info: {title: t, version: "1"}
paths:
  /one: {$ref: "#/components/pathItems/Item"}
  /two: {$ref: "#/components/pathItems/Item"}
  /other:
    post:
      parameters: [{$ref: "#/components/pathItems/Item/parameters/0"}]
      requestBody: {$ref: "#/components/pathItems/Item/post/requestBody"}
      responses: {"200": {description: ok}}
components:
  pathItems:
    Item:
      parameters: [{name: q, in: query, schema: {type: string}}]
      post:
        requestBody: {content: {application/json: {schema: {type: object, properties: {id: {type: string}}}}}}
        responses: {"200": {description: ok}}
  schemas:
    Use: {$ref: "#/components/pathItems/Item/post/requestBody/content/application~1json/schema/properties/id"}
`, "2.0")
	requireValidOutput(t, res)
	assertRefsResolve(t, res)
	assert.Zero(t, res.CriticalCount, "%v", res.Issues)
	assert.Empty(t, issuesAt(res, "paths./two.post.operationId"), "there is no operationId to drop")
	doc := res.Document.(*parser.OAS2Document)
	assert.Equal(t, "#/paths/~1one/post/parameters/0/schema/properties/id", doc.Definitions["Use"].Ref)

	post := doc.Paths["/other"].Post
	require.Len(t, post.Parameters, 2)
	assert.Equal(t, "q", post.Parameters[0].Name)
	assert.Equal(t, "body", post.Parameters[1].In)
}

func TestInlinedPathItemReportsWhatOAS2Drops(t *testing.T) {
	res := convertPathItems(t, `
openapi: 3.2.0
info: {title: t, version: "1"}
paths:
  /a: {$ref: "#/components/pathItems/Item"}
components:
  pathItems:
    Item:
      query: {responses: {"200": {description: ok}}}
      additionalOperations: {PURGE: {responses: {"200": {description: ok}}}}
`, "2.0")
	requireIssue(t, res, "paths./a.query", SeverityCritical, "QUERY")
	requireIssue(t, res, "paths./a.additionalOperations.PURGE", SeverityCritical, "PURGE")
}

func TestOverlayPathItemReachesEveryField(t *testing.T) {
	var from parser.PathItem
	value := reflect.ValueOf(&from).Elem()
	for i := range value.NumField() {
		field := value.Field(i)
		switch field.Kind() {
		case reflect.String:
			field.SetString("set")
		case reflect.Pointer:
			field.Set(reflect.New(field.Type().Elem()))
		case reflect.Slice:
			field.Set(reflect.MakeSlice(field.Type(), 1, 1))
		case reflect.Map:
			m := reflect.MakeMap(field.Type())
			m.SetMapIndex(reflect.ValueOf("x-key"), reflect.Zero(field.Type().Elem()))
			field.Set(m)
		default:
			require.Failf(t, "unhandled kind", "PathItem.%s", value.Type().Field(i).Name)
		}
	}

	var into parser.PathItem
	assert.Empty(t, overlayPathItem(&into, &from))
	// $ref is followed rather than overlaid.
	into.Ref = from.Ref
	assert.Equal(t, from, into)

	// A second overlay finds every field taken.
	assert.Len(t, overlayPathItem(&into, &from), value.NumField()-1)
}

func TestOAS2PathItemHasNoDocumentationOrServers(t *testing.T) {
	res := convertPathItems(t, `
openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /a:
    summary: s
    description: d
    servers: [{url: "https://other.example.com"}]
    get: {responses: {"200": {description: ok}}}
  /b: {get: {responses: {"200": {description: ok}}}}
`, "2.0")
	item := pathsOf(t, res)["/a"]
	assert.Empty(t, item.Summary)
	assert.Empty(t, item.Description)
	assert.Empty(t, item.Servers)
	requireIssue(t, res, "paths./a.summary", SeverityInfo, "summary")
	requireIssue(t, res, "paths./a.description", SeverityInfo, "description")
	requireIssue(t, res, "paths./a.servers", SeverityWarning, "servers")
	for _, field := range []string{"summary", "description", "servers"} {
		assert.Empty(t, issuesAt(res, "paths./b."+field))
	}
}

// A deep $ref is written again, in the spelling of where its target now is.
func TestEncodedPathItemRefIsRespelled(t *testing.T) {
	res := convertPathItems(t, `
openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /x-literal: {get: {responses: {"200": {description: ok}}}}
  /ref: {$ref: "#/paths/~1x%2Dliteral"}
`, "2.0")
	assert.Equal(t, "#/paths/~1x-literal", pathsOf(t, res)["/ref"].Ref)
	assert.Empty(t, issuesAt(res, "paths./ref"))
}

// A templated path is written percent-encoded, which is still that path.
func TestPathItemRefToATemplatedPath(t *testing.T) {
	res := convertPathItems(t, `
openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /pets/{id}: {get: {parameters: [{name: id, in: path, required: true, schema: {type: string}}], responses: {"200": {description: ok}}}}
  /alias/{id}: {$ref: "#/paths/~1pets~1{id}"}
`, "2.0")
	assert.Equal(t, "#/paths/~1pets~1%7Bid%7D", pathsOf(t, res)["/alias/{id}"].Ref)
	assert.Empty(t, issuesAt(res, "paths./alias/{id}"))
}

// A $ref landing on another kind of object is reported as that, however the
// object is named.
func TestPathItemRefToAnotherKindOfObject(t *testing.T) {
	for _, ref := range []string{"#/definitions/x-Pet", "#/definitions/Pet"} {
		res := convertPathItems(t, `
swagger: "2.0"
info: {title: t, version: "1"}
definitions:
  x-Pet: {type: object, properties: {id: {type: string}}}
  Pet: {type: object}
paths:
  /ref: {$ref: "`+ref+`"}
`, "3.0.3")
		assert.NotEmpty(t, pathsOf(t, res)["/ref"].Ref, ref)
		requireIssue(t, res, "paths./ref", SeverityWarning, "names no converted path item")
	}
}

// A local $ref is judged by what it names in the converted document, however it
// is spelled.
func TestLocalPathItemRefsAreCheckedAgainstTheOutput(t *testing.T) {
	const body = `
info: {title: t, version: "1"}
x-items: {a: {get: {responses: {"200": {description: ok}}}}}
paths:
  /base: {x-template: {}, get: {responses: {"200": {description: ok}}}}
  /base/sub: {get: {responses: {"200": {description: ok}}}}
  /x-literal: {get: {responses: {"200": {description: ok}}}}
  /null:
  /ref: {$ref: "REF"}
`
	const extra = `
webhooks:
  ping: {x-t: {}}
components:
  x-p: {a: {}}
  pathItems:
    A: {$ref: "#/webhooks/missing"}
    x-named: {get: {responses: {"200": {description: ok}}}}
`
	const (
		kept      = iota // written as is, with nothing to report
		extension        // written as is, and reported
		dropped          // names nothing, so reported as critical
		inlined          // written into the path
	)
	cases := []struct {
		ref  string
		want int
	}{
		{"#/paths/~1base", kept},
		{"#/paths/~1x-literal", kept},
		{"#/paths/~1x-literal%7E", dropped},
		{"#/components/pathItems/x-named", inlined},
		{"#/x-items/a", extension},
		{"#/x-items", extension},
		{"#%2Fx-items%2Fa", extension},
		{"#/paths/~1base/x-template", extension},
		{"#/x-items/nope", dropped},
		{"#/paths/~1nope", dropped},
		{"#/info/title", dropped},
		{"#/paths/~1base/sub", dropped},
		{"#/paths/~1null", dropped},
		{"#/webhooks/missing", dropped},
		{"#/webhooks", dropped},
		{"#/webhooks/ping/x-t", dropped},
		{"#/components/pathItems", dropped},
		{"#/components/x-p/a", dropped},
		{"#/components/pathItems/A", dropped},
		{"#nothing", dropped},
	}
	for _, target := range []string{"2.0", "3.0.3"} {
		for _, tc := range cases {
			t.Run(target+" "+tc.ref, func(t *testing.T) {
				spec := "openapi: 3.1.0" + body + extra
				want := tc.want
				if target == "3.0.3" {
					// The same paths from OAS 2.0, which has no webhooks or components.
					spec = `swagger: "2.0"` + body
					switch tc.ref {
					case "#/components/pathItems/x-named", "#/components/pathItems/A":
						want = dropped
					}
				}
				res := convertPathItems(t, strings.Replace(spec, "REF", tc.ref, 1), target)
				got := pathsOf(t, res)["/ref"]
				switch want {
				case kept:
					assert.Equal(t, tc.ref, got.Ref)
					assert.Empty(t, issuesAt(res, "paths./ref"))
				case extension:
					assert.Equal(t, tc.ref, got.Ref)
					requireIssue(t, res, "paths./ref", SeverityWarning, "names no converted path item")
				case dropped:
					assert.Empty(t, got.Ref)
					requireIssue(t, res, "paths./ref", SeverityCritical, "names no object")
				case inlined:
					assert.Empty(t, got.Ref)
					assert.NotNil(t, got.Get)
				}
			})
		}
	}
}

// The verdict does not depend on which of two paths is judged first, so a $ref
// to another's $ref is dropped on either side of it.
func TestPathItemRefToADroppedRef(t *testing.T) {
	res := convertPathItems(t, `
openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /a: {$ref: "#/paths/~1m/$ref"}
  /m: {$ref: "#/missing"}
  /z: {$ref: "#/paths/~1m/$ref"}
`, "2.0")
	for _, path := range []string{"/a", "/m", "/z"} {
		assert.Empty(t, pathsOf(t, res)[path].Ref, path)
		requireIssue(t, res, "paths."+path, SeverityCritical, "names no object")
	}
}

// The shortcut for a $ref naming a path reads a pointer no differently from the
// full check: an encoded separator splits it, and a bad escape voids it.
func TestPathItemRefThatOnlyLooksLikeAPath(t *testing.T) {
	for _, ref := range []string{"#%2Fpaths%2F~1a%2Fb", "#/paths/~1t~2"} {
		res := convertPathItems(t, `
openapi: 3.1.0
info: {title: t, version: "1"}
paths:
  /a%2Fb: {get: {responses: {"200": {description: ok}}}}
  /t~2: {get: {responses: {"200": {description: ok}}}}
  /ref: {$ref: "`+ref+`"}
`, "2.0")
		assert.Empty(t, pathsOf(t, res)["/ref"].Ref, ref)
		requireIssue(t, res, "paths./ref", SeverityCritical, "names no object")
	}
}
