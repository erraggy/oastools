package fixer

import (
	"reflect"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/erraggy/oastools/parser"
	"github.com/erraggy/oastools/validator"
)

// everyPathItemPlace declares a path item at every place a document can, each
// with the two faults a fix has to repair at all of them: a path parameter with
// no required: true, on the path item and on its operation, and an operationId
// that another operation has. The entries are written out of order.
const everyPathItemPlace = `openapi: VERSION
info: {title: t, version: "1"}
paths:
  /a:
    parameters: [{name: p, in: path, schema: {type: string}}]
    get:
      operationId: same
      parameters: [{name: o, in: path, schema: {type: string}}]
      responses: {"200": {description: ok}}
      callbacks:
        second:
          http://h/2:
            parameters: [{name: p, in: path, schema: {type: string}}]
            post:
              operationId: same
              parameters: [{name: o, in: path, schema: {type: string}}]
              responses: {"200": {description: ok}}
        first:
          http://h/1:
            post:
              responses: {"200": {description: ok}}
              callbacks:
                nested:
                  http://h/n:
                    parameters: [{name: p, in: path, schema: {type: string}}]
                    post:
                      operationId: same
                      parameters: [{name: o, in: path, schema: {type: string}}]
                      responses: {"200": {description: ok}}
WEBHOOKS
components:
  callbacks:
    Event:
      http://h/c:
        parameters: [{name: p, in: path, schema: {type: string}}]
        post:
          operationId: same
          parameters: [{name: o, in: path, schema: {type: string}}]
          responses: {"200": {description: ok}}
  pathItems:
    Item:
      parameters: [{name: p, in: path, schema: {type: string}}]
      get:
        operationId: same
        parameters: [{name: o, in: path, schema: {type: string}}]
        responses: {"200": {description: ok}}
`

const webhookPlace = `webhooks:
  hook:
    parameters: [{name: p, in: path, schema: {type: string}}]
    post:
      operationId: same
      parameters: [{name: o, in: path, schema: {type: string}}]
      responses: {"200": {description: ok}}`

// fixPaths lists the paths of the fixes of a result in the order made.
func fixPaths(result *FixResult) []string {
	paths := make([]string, 0, len(result.Fixes))
	for _, fix := range result.Fixes {
		paths = append(paths, fix.Path)
	}
	return paths
}

// The required: true fix and the operationId fix used to repair paths, and the
// latter webhooks, and to leave the same fault everywhere else.
func TestAFixReachesEveryPathItem(t *testing.T) {
	for _, version := range []string{"3.0.3", "3.1.0", "3.2.0"} {
		t.Run(version, func(t *testing.T) {
			// The places in the order they are visited, each with the method its
			// operation is under.
			places := []struct{ item, method string }{
				{"paths./a", "get"},
				{"webhooks.hook", "post"},
				{"components.pathItems.Item", "get"},
				{"paths./a.get.callbacks.second.http://h/2", "post"},
				{"components.callbacks.Event.http://h/c", "post"},
				{"paths./a.get.callbacks.first.http://h/1.post.callbacks.nested.http://h/n", "post"},
			}
			webhooks := webhookPlace
			if version == "3.0.3" {
				webhooks = "" // the version has none
				places = append(places[:1], places[2:]...)
			}
			doc := strings.NewReplacer("VERSION", version, "WEBHOOKS", webhooks).Replace(everyPathItemPlace)

			required := make([]string, 0, 2*len(places))
			renamed := make([]string, 0, len(places))
			for i, place := range places {
				required = append(required, place.item+".parameters[0]", place.item+"."+place.method+".parameters[0]")
				if i > 0 {
					renamed = append(renamed, place.item+"."+place.method+".operationId")
				}
			}

			result := fixWith(t, doc, WithEnabledFixes(FixTypePathParameterNotRequired))
			assert.Equal(t, required, fixPaths(result))
			result = fixWith(t, doc, WithEnabledFixes(FixTypeDuplicateOperationId))
			assert.Equal(t, renamed, fixPaths(result))

			result = fixWith(t, doc, WithEnabledFixes(FixTypePathParameterNotRequired, FixTypeDuplicateOperationId))
			checked, err := validator.ValidateWithOptions(validator.WithParsed(*result.ToParseResult()))
			require.NoError(t, err)
			for _, issue := range checked.Errors {
				assert.NotContains(t, issue.Message, "required: true")
				assert.NotContains(t, issue.Message, "Duplicate operationId")
			}
			again := *result.ToParseResult()
			second, err := FixWithOptions(WithParsed(again), WithEnabledFixes(FixTypePathParameterNotRequired, FixTypeDuplicateOperationId))
			require.NoError(t, err)
			assert.Empty(t, second.Fixes, "nothing is left to fix")
		})
	}
}

// A webhooks field that OAS 3.0 does not have is an error of its own, and what
// it holds is left as it was.
func TestAFixLeavesWebhooksBelowOAS31(t *testing.T) {
	doc := "openapi: 3.0.3\ninfo: {title: t, version: \"1\"}\npaths:\n  /a: {get: {operationId: same, responses: {\"200\": {description: ok}}}}\n" + webhookPlace + "\n"
	assert.Empty(t, fixWith(t, doc, WithEnabledFixes(FixTypePathParameterNotRequired, FixTypeDuplicateOperationId)).Fixes)
}

// An operation under paths keeps its operationId when the operation that has it
// too is in a callback, even the callback of an earlier path, and no new name is
// one that an operation anywhere has.
func TestARenamedOperationIdIsNewToTheWholeDocument(t *testing.T) {
	result := fixWith(t, `openapi: 3.2.0
info: {title: t, version: "1"}
paths:
  /a:
    get:
      responses: {"200": {description: ok}}
      callbacks:
        none:
        event:
          x-note: {post: {operationId: same}}
          http://h/blank:
          http://h/x:
            additionalOperations:
              NOTIFY: {operationId: same, responses: {"200": {description: ok}}}
  /b: {get: {operationId: same, responses: {"200": {description: ok}}}}
components:
  pathItems:
    Blank:
    Item: {get: {operationId: same2, responses: {"200": {description: ok}}}}
  callbacks:
    Event:
      http://h/c: {post: {operationId: same3, responses: {"200": {description: ok}}}}
`, WithEnabledFixes(FixTypeDuplicateOperationId))

	require.Len(t, result.Fixes, 1)
	fix := result.Fixes[0]
	assert.Equal(t, "paths./a.get.callbacks.event.http://h/x.additionalOperations.NOTIFY.operationId", fix.Path)
	assert.Equal(t, "same4", fix.After)
	assert.Equal(t, `renamed duplicate operationId "same" to "same4" (first occurrence at GET /b)`, fix.Description)
}

// {path} in a naming template is the key that holds the path item.
func TestTheNamingTemplateTakesTheKeyOfAPathItem(t *testing.T) {
	config := DefaultOperationIdNamingConfig()
	config.Template = "{operationId}_{path}"
	doc := strings.NewReplacer("VERSION", "3.1.0", "WEBHOOKS", webhookPlace).Replace(everyPathItemPlace)
	result := fixWith(t, doc, WithEnabledFixes(FixTypeDuplicateOperationId), WithOperationIdNamingConfig(config))
	names := make([]any, 0, len(result.Fixes))
	for _, fix := range result.Fixes {
		names = append(names, fix.After)
	}
	assert.Equal(t, []any{"same_hook", "same_Item", "same_http_h_2", "same_http_h_c", "same_http_h_n"}, names)
}

// fixShared runs the operationId fix on a document built in Go itself, and not
// on a copy, which would hold nothing twice.
func fixShared(t *testing.T, doc *parser.OAS3Document) *FixResult {
	t.Helper()
	parsed := parser.ParseResult{Document: doc, Version: doc.OpenAPI, OASVersion: doc.OASVersion, SourceFormat: parser.SourceFormatYAML}
	result, err := FixWithOptions(WithParsed(parsed), WithEnabledFixes(FixTypeDuplicateOperationId), WithMutableInput(true))
	require.NoError(t, err)
	return result
}

// One map used for several kinds of path item is given to each of them before
// one is renamed in it.
func TestOneMapOfPathItemsInSeveralPlaces(t *testing.T) {
	build := func() map[string]*parser.PathItem {
		return map[string]*parser.PathItem{"x": {Post: sharedOperation("notify")}}
	}
	type places struct {
		paths, webhooks, pathItems map[string]*parser.PathItem
	}
	all, first, second := build(), build(), build()
	cases := map[string]places{
		"all three":               {all, all, all},
		"paths and components":    {first, map[string]*parser.PathItem{"h": first["x"]}, first},
		"webhooks and components": {parser.Paths{"/a": second["x"]}, second, second},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			doc := sharedDocument(parser.OASVersion310, "3.1.0", false, tc.paths, tc.webhooks)
			doc.Components = &parser.Components{PathItems: tc.pathItems}

			assert.Equal(t, 2, fixShared(t, doc).FixCount)

			var ids []string
			for _, items := range []map[string]*parser.PathItem{doc.Paths, doc.Webhooks, doc.Components.PathItems} {
				require.Len(t, items, 1)
				for _, item := range items {
					ids = append(ids, item.Post.OperationID)
				}
			}
			assert.Equal(t, []string{"notify", "notify2", "notify3"}, ids)
		})
	}
}

// What a callback of a document built in Go shares with another place.
func TestADuplicateOperationIdInASharedCallback(t *testing.T) {
	t.Run("an operation that a path holds too", func(t *testing.T) {
		op := sharedOperation("same")
		item := &parser.PathItem{Post: op}
		doc := sharedDocument(parser.OASVersion310, "3.1.0", false, parser.Paths{"/a": {Get: op}}, nil)
		doc.Components = &parser.Components{Callbacks: map[string]*parser.Callback{"c": {"http://h/x": item}}}

		require.Len(t, fixShared(t, doc).Fixes, 1)
		assert.Equal(t, "same", doc.Paths["/a"].Get.OperationID)
		assert.Same(t, item, (*doc.Components.Callbacks["c"])["http://h/x"])
		assert.Equal(t, "same2", item.Post.OperationID)
	})
	t.Run("a path item that two callbacks hold", func(t *testing.T) {
		item := &parser.PathItem{Post: sharedOperation("same")}
		get := sharedOperation("same")
		get.Callbacks = map[string]*parser.Callback{"c": {"http://h/1": item, "http://h/2": item}}
		doc := sharedDocument(parser.OASVersion310, "3.1.0", false, parser.Paths{"/a": {Get: get}}, nil)

		result := fixShared(t, doc)
		require.Len(t, result.Fixes, 1)
		assert.Equal(t, "paths./a.get.callbacks.c.http://h/1.post.operationId", result.Fixes[0].Path)
		assert.Equal(t, "same2", item.Post.OperationID)
	})
	t.Run("a path item reached again through its own callbacks", func(t *testing.T) {
		item, other := &parser.PathItem{Post: sharedOperation("same")}, &parser.PathItem{Post: sharedOperation("same")}
		item.Post.Callbacks = map[string]*parser.Callback{"c": {"http://h/1": item, "http://h/2": other}}
		other.Post.Callbacks = map[string]*parser.Callback{"c": {"http://h/1": item, "http://h/2": other}}
		doc := sharedDocument(parser.OASVersion310, "3.1.0", false, parser.Paths{"/a": item}, nil)

		require.Len(t, fixShared(t, doc).Fixes, 1)
		assert.Equal(t, "same", item.Post.OperationID)
		assert.Equal(t, "same2", other.Post.OperationID)
	})
}

// OAS 2.0 has no Callback Object, so what a document built in Go holds in the
// field is none of its operations.
func TestAnOAS2DocumentHasNoCallbacks(t *testing.T) {
	op, inner := sharedOperation("same"), sharedOperation("same")
	op.Callbacks = map[string]*parser.Callback{"c": {"http://h/x": {Post: inner}}}
	doc := &parser.OAS2Document{Swagger: "2.0", OASVersion: parser.OASVersion20, Info: &parser.Info{Title: "t", Version: "1"}, Paths: parser.Paths{"/a": {Get: op}}}
	parsed := parser.ParseResult{Document: doc, Version: "2.0", OASVersion: parser.OASVersion20, SourceFormat: parser.SourceFormatYAML}

	result, err := FixWithOptions(WithParsed(parsed), WithEnabledFixes(FixTypeDuplicateOperationId), WithMutableInput(true))
	require.NoError(t, err)
	assert.Empty(t, result.Fixes)
	assert.Equal(t, "same", inner.OperationID)
}

// The callbacks of an operation are found under every method a path item has a
// field for, and those of a custom method, in the versions that define it.
func TestCallbacksAreFoundUnderEveryMethod(t *testing.T) {
	for version, text := range map[parser.OASVersion]string{parser.OASVersion310: "3.1.0", parser.OASVersion320: "3.2.0"} {
		t.Run(text, func(t *testing.T) { callbacksUnderEveryMethod(t, version, text) })
	}
}

func callbacksUnderEveryMethod(t *testing.T, version parser.OASVersion, text string) {
	withCallback := func() *parser.Operation {
		op := sharedOperation("")
		op.Callbacks = map[string]*parser.Callback{"c": {"http://h/x": {Post: sharedOperation("same")}}}
		return op
	}
	items := map[string]*parser.PathItem{
		"additionalOperations.PURGE": {AdditionalOperations: map[string]*parser.Operation{"BLANK": nil, "PURGE": withCallback()}},
	}
	for field := range reflect.TypeFor[parser.PathItem]().Fields() {
		if field.Type == reflect.TypeFor[*parser.Operation]() {
			item := &parser.PathItem{}
			reflect.ValueOf(item).Elem().FieldByIndex(field.Index).Set(reflect.ValueOf(withCallback()))
			items[strings.ToLower(field.Name)] = item
		}
	}
	require.Len(t, items, 10)
	for method, item := range items {
		doc := sharedDocument(version, text, false, parser.Paths{"/a": {Get: sharedOperation("same")}, "/b": item}, nil)
		want := []string{"paths./b." + method + ".callbacks.c.http://h/x.post.operationId"}
		if version < parser.OASVersion320 && (method == "query" || strings.Contains(method, ".")) {
			want = []string{}
		}
		assert.Equal(t, want, fixPaths(fixShared(t, doc)), method)
	}
}

// The walk leaves out an entry with no value, and ends where visit says so.
func TestAWalkOverPathItemsStops(t *testing.T) {
	get := sharedOperation("")
	get.Callbacks = map[string]*parser.Callback{"blank": nil, "c": {"1": {}, "2": nil, "3": {}}}
	doc := sharedDocument(parser.OASVersion310, "3.1.0", false, parser.Paths{"/a": {Get: get}, "/b": {}}, nil)
	var names []string
	for stopAt := range 5 {
		names = names[:0]
		pathItemsOAS3(doc).each(func(place pathItemPlace) bool {
			names = append(names, place.name)
			return len(names) != stopAt+1
		})
		assert.Len(t, names, min(stopAt+1, 4))
	}
	assert.Equal(t, []string{"/a", "/b", "1", "3"}, names)
}

// The order of the walk, where each kind of map holds several entries. One that
// came from a map would differ between 50 runs.
func TestTheOrderOfAWalkOverPathItems(t *testing.T) {
	callbacks := func(prefix string) map[string]*parser.Callback {
		held := map[string]*parser.Callback{}
		for _, name := range []string{"c", "a", "b"} {
			held[name] = &parser.Callback{prefix + name + "3": {}, prefix + name + "1": {}, prefix + name + "2": {}}
		}
		return held
	}
	with := func(prefix string) *parser.Operation { return &parser.Operation{Callbacks: callbacks(prefix)} }
	items := func(prefix string) map[string]*parser.PathItem {
		return map[string]*parser.PathItem{prefix + "3": {}, prefix + "1": {}, prefix + "2": {}}
	}
	doc := sharedDocument(parser.OASVersion320, "3.2.0", false, items("/p"), items("w"))
	doc.Paths["/p1"] = &parser.PathItem{Put: with("put-"), Get: with("get-"), AdditionalOperations: map[string]*parser.Operation{"Z": with("z-"), "Y": with("y-")}}
	doc.Components = &parser.Components{PathItems: items("i"), Callbacks: callbacks("comp-")}

	want := make([]string, 0, 54)
	want = append(want, "/p1", "/p2", "/p3", "w1", "w2", "w3", "i1", "i2", "i3")
	for _, prefix := range []string{"y-", "z-", "get-", "put-", "comp-"} {
		for _, name := range []string{"a", "b", "c"} {
			want = append(want, prefix+name+"1", prefix+name+"2", prefix+name+"3")
		}
	}
	for range 50 {
		var names []string
		pathItemsOAS3(doc).each(func(place pathItemPlace) bool {
			names = append(names, place.name)
			return true
		})
		require.Equal(t, want, names)
	}
}
