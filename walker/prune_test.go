package walker

import (
	"fmt"
	"reflect"
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/erraggy/oastools/parser"
)

// The builders below put a $ref on every object that can hold one and fill
// every child position the walker visits, so that each handler has an event
// wherever the walker can deliver one.

func fullSchema() *parser.Schema {
	cycle := &parser.Schema{Ref: "#/cycle"}
	cycle.Not = cycle
	return &parser.Schema{
		Ref:                  "#/s",
		Properties:           map[string]*parser.Schema{"p": {Ref: "#/p"}, "cycle": cycle},
		AdditionalProperties: map[string]any{"$ref": "#/map"},
		Items:                []*parser.Schema{{Ref: "#/tuple"}},
	}
}

func fullExamples() map[string]*parser.Example {
	return map[string]*parser.Example{"e": {Ref: "#/e"}}
}

func fullContent() map[string]*parser.MediaType {
	return map[string]*parser.MediaType{
		"application/json": {Schema: fullSchema(), Examples: fullExamples()},
	}
}

// encodedMediaType adds the positions a Media Type Object has besides schema.
func encodedMediaType() *parser.MediaType {
	encoding := func() *parser.Encoding {
		return &parser.Encoding{Headers: map[string]*parser.Header{
			"X-E": {Ref: "#/eh", Schema: fullSchema(), Content: fullContent(), Examples: fullExamples()},
		}}
	}
	return &parser.MediaType{
		ItemSchema:     fullSchema(),
		Encoding:       map[string]*parser.Encoding{"file": encoding()},
		ItemEncoding:   encoding(),
		PrefixEncoding: []*parser.Encoding{encoding()},
	}
}

func fullHeaders() map[string]*parser.Header {
	return map[string]*parser.Header{
		"X-H": {Ref: "#/h", Schema: fullSchema(), Content: fullContent(), Examples: fullExamples()},
	}
}

func fullParameter() *parser.Parameter {
	return &parser.Parameter{Ref: "#/pa", Schema: fullSchema(), Content: fullContent(), Examples: fullExamples()}
}

func fullResponse() *parser.Response {
	return &parser.Response{
		Ref:     "#/r",
		Headers: fullHeaders(),
		Content: fullContent(),
		Schema:  fullSchema(),
		Links:   map[string]*parser.Link{"l": {Ref: "#/l"}},
	}
}

func fullResponses() *parser.Responses {
	return &parser.Responses{
		Default: fullResponse(),
		Codes:   map[string]*parser.Response{"200": fullResponse()},
	}
}

func fullCallback(depth int) *parser.Callback {
	return &parser.Callback{"{$url}": fullPathItem(depth)}
}

// fullOperation nests callbacks depth levels deep.
func fullOperation(depth int) *parser.Operation {
	op := &parser.Operation{
		ExternalDocs: &parser.ExternalDocs{URL: "https://example.com"},
		Parameters:   []*parser.Parameter{fullParameter()},
		RequestBody: &parser.RequestBody{Ref: "#/rb", Content: map[string]*parser.MediaType{
			"multipart/mixed": encodedMediaType(),
		}},
		Responses:    fullResponses(),
		CallbackRefs: map[string]*parser.Reference{"ref": {Ref: "#/cb"}},
	}
	if depth > 0 {
		op.Callbacks = map[string]*parser.Callback{"cb": fullCallback(depth - 1)}
	}
	return op
}

func fullPathItem(depth int) *parser.PathItem {
	return &parser.PathItem{
		Ref:                  "#/pi",
		Parameters:           []*parser.Parameter{fullParameter()},
		Get:                  fullOperation(depth),
		AdditionalOperations: map[string]*parser.Operation{"PURGE": fullOperation(0)},
	}
}

func fullDocuments() map[string]*parser.ParseResult {
	return map[string]*parser.ParseResult{
		"oas3": {Document: &parser.OAS3Document{
			OpenAPI:  "3.2.0",
			Info:     &parser.Info{},
			Paths:    parser.Paths{"/a": fullPathItem(2)},
			Webhooks: map[string]*parser.PathItem{"hook": fullPathItem(1)},
			Components: &parser.Components{
				Schemas:         map[string]*parser.Schema{"S": fullSchema()},
				Responses:       map[string]*parser.Response{"R": fullResponse()},
				Parameters:      map[string]*parser.Parameter{"P": fullParameter()},
				Examples:        fullExamples(),
				RequestBodies:   map[string]*parser.RequestBody{"B": {Ref: "#/rb", Content: fullContent()}},
				Headers:         fullHeaders(),
				SecuritySchemes: map[string]*parser.SecurityScheme{"K": {Ref: "#/k"}},
				Links:           map[string]*parser.Link{"L": {Ref: "#/l"}},
				Callbacks:       map[string]*parser.Callback{"C": fullCallback(1)},
				CallbackRefs:    map[string]*parser.Reference{"CR": {Ref: "#/cb"}},
				PathItems:       map[string]*parser.PathItem{"I": fullPathItem(1)},
				MediaTypes:      map[string]*parser.MediaType{"M": encodedMediaType()},
			},
		}},
		"oas2": {Document: &parser.OAS2Document{
			Swagger:             "2.0",
			Info:                &parser.Info{},
			Paths:               parser.Paths{"/a": fullPathItem(0)},
			Definitions:         map[string]*parser.Schema{"S": fullSchema()},
			Parameters:          map[string]*parser.Parameter{"P": fullParameter()},
			Responses:           map[string]*parser.Response{"R": fullResponse()},
			SecurityDefinitions: map[string]*parser.SecurityScheme{"K": {Ref: "#/k"}},
		}},
	}
}

// recorder logs one handler's events. name identifies the handler, and node
// identifies what it was called with.
type recorder func(name string, wc *WalkContext, node string)

func visit[T any](rec recorder, name string) func(*WalkContext, T) Action {
	return func(wc *WalkContext, node T) Action {
		rec(name, wc, fmt.Sprintf("%p", any(node)))
		return Continue
	}
}

func after[T any](rec recorder, name string) func(*WalkContext, T) {
	return func(wc *WalkContext, node T) {
		rec(name, wc, fmt.Sprintf("%p", any(node)))
	}
}

// prunableHandlers lists every handler that can keep a subtree from being pruned.
var prunableHandlers = map[string]func(recorder) Option{
	"path":        func(r recorder) Option { return WithPathHandler(visit[*parser.PathItem](r, "path")) },
	"pathItem":    func(r recorder) Option { return WithPathItemHandler(visit[*parser.PathItem](r, "pathItem")) },
	"operation":   func(r recorder) Option { return WithOperationHandler(visit[*parser.Operation](r, "operation")) },
	"parameter":   func(r recorder) Option { return WithParameterHandler(visit[*parser.Parameter](r, "parameter")) },
	"requestBody": func(r recorder) Option { return WithRequestBodyHandler(visit[*parser.RequestBody](r, "requestBody")) },
	"response":    func(r recorder) Option { return WithResponseHandler(visit[*parser.Response](r, "response")) },
	"header":      func(r recorder) Option { return WithHeaderHandler(visit[*parser.Header](r, "header")) },
	"mediaType":   func(r recorder) Option { return WithMediaTypeHandler(visit[*parser.MediaType](r, "mediaType")) },
	"schema":      func(r recorder) Option { return WithSchemaHandler(visit[*parser.Schema](r, "schema")) },
	"link":        func(r recorder) Option { return WithLinkHandler(visit[*parser.Link](r, "link")) },
	"callback":    func(r recorder) Option { return WithCallbackHandler(visit[parser.Callback](r, "callback")) },
	"example":     func(r recorder) Option { return WithExampleHandler(visit[*parser.Example](r, "example")) },
	"externalDocs": func(r recorder) Option {
		return WithExternalDocsHandler(visit[*parser.ExternalDocs](r, "externalDocs"))
	},
	"securityScheme": func(r recorder) Option {
		return WithSecuritySchemeHandler(visit[*parser.SecurityScheme](r, "securityScheme"))
	},
	"ref": func(r recorder) Option {
		return WithRefHandler(func(wc *WalkContext, ref *RefInfo) Action {
			r("ref", wc, string(ref.NodeType)+" "+ref.Ref)
			return Continue
		})
	},
	"schemaSkipped": func(r recorder) Option {
		return WithSchemaSkippedHandler(func(wc *WalkContext, reason string, s *parser.Schema) {
			r("schemaSkipped", wc, fmt.Sprintf("%s %p", reason, s))
		})
	},
	"schemaPost":    func(r recorder) Option { return WithSchemaPostHandler(after[*parser.Schema](r, "schemaPost")) },
	"operationPost": func(r recorder) Option { return WithOperationPostHandler(after[*parser.Operation](r, "operationPost")) },
	"pathItemPost":  func(r recorder) Option { return WithPathItemPostHandler(after[*parser.PathItem](r, "pathItemPost")) },
	"responsePost":  func(r recorder) Option { return WithResponsePostHandler(after[*parser.Response](r, "responsePost")) },
	"requestBodyPost": func(r recorder) Option {
		return WithRequestBodyPostHandler(after[*parser.RequestBody](r, "requestBodyPost"))
	},
	"callbackPost": func(r recorder) Option { return WithCallbackPostHandler(after[parser.Callback](r, "callbackPost")) },
}

// recordWalk walks result with the named handlers and returns each one's events.
func recordWalk(t *testing.T, result *parser.ParseResult, names ...string) map[string][]string {
	t.Helper()
	events := make(map[string][]string)
	rec := func(name string, wc *WalkContext, node string) {
		events[name] = append(events[name], fmt.Sprintf("%s node=%s template=%q method=%q status=%q name=%q component=%t depth=%d",
			wc.JSONPath, node, wc.PathTemplate, wc.Method, wc.StatusCode, wc.Name, wc.IsComponent, wc.Depth()))
	}
	opts := make([]Option, 0, 2+len(names))
	opts = append(opts, WithParentTracking(), WithMapRefTracking())
	for _, name := range names {
		opts = append(opts, prunableHandlers[name](rec))
	}
	require.NoError(t, Walk(result, opts...))
	return events
}

// TestPruningKeepsEveryEvent compares each handler registered alone, where the
// walker may prune, against the same handler in a walk with all of them
// registered, where nothing can be pruned.
func TestPruningKeepsEveryEvent(t *testing.T) {
	all := make([]string, 0, len(prunableHandlers))
	for name := range prunableHandlers {
		all = append(all, name)
	}

	seen := make(map[string]bool)
	for version, result := range fullDocuments() {
		full := recordWalk(t, result, all...)
		for name := range prunableHandlers {
			t.Run(version+"/"+name, func(t *testing.T) {
				assert.Equal(t, full[name], recordWalk(t, result, name)[name])
			})
			seen[name] = seen[name] || len(full[name]) > 0
		}
	}
	for name := range prunableHandlers {
		assert.True(t, seen[name], "the documents give the %s handler nothing to see", name)
	}
}

// TestEveryHandlerIsListenedFor fails when a Walker gains a handler field that
// [Walker.listening] does not account for.
func TestEveryHandlerIsListenedFor(t *testing.T) {
	// These are called from the document root, which is never pruned.
	rootOnly := map[string]bool{
		"onDocument": true, "onOAS2Document": true, "onOAS3Document": true,
		"onOAS2DocumentPost": true, "onOAS3DocumentPost": true,
		"onInfo": true, "onServer": true, "onTag": true,
	}

	typ := reflect.TypeFor[Walker]()
	for i := range typ.NumField() {
		field := typ.Field(i)
		if field.Type.Kind() != reflect.Func {
			continue
		}
		w := New()
		target := reflect.NewAt(field.Type, reflect.ValueOf(w).Elem().Field(i).Addr().UnsafePointer()).Elem()
		target.Set(reflect.MakeFunc(field.Type, func([]reflect.Value) []reflect.Value { return nil }))
		assert.Equal(t, rootOnly[field.Name], w.listening() == 0, "handler field %s", field.Name)
	}
}

// TestOperationWalkSkipsComponentSchemas measures by allocation: visiting the
// schemas would cost several allocations each.
func TestOperationWalkSkipsComponentSchemas(t *testing.T) {
	allocs := func(schemas int) float64 {
		components := &parser.Components{Schemas: make(map[string]*parser.Schema, schemas)}
		for i := range schemas {
			components.Schemas["S"+strconv.Itoa(i)] = &parser.Schema{
				Properties: map[string]*parser.Schema{"p": {}},
			}
		}
		result := &parser.ParseResult{Document: &parser.OAS3Document{
			Paths:      parser.Paths{"/a": {Get: &parser.Operation{}}},
			Components: components,
		}}
		handler := WithOperationHandler(func(*WalkContext, *parser.Operation) Action { return Continue })
		return testing.AllocsPerRun(20, func() { _ = Walk(result, handler) })
	}

	assert.Less(t, allocs(500)-allocs(1), 20.0)
}

// TestWebhookPathItemIsWalkedWhole covers what a webhook's Path Item holds
// besides its operations.
func TestWebhookPathItemIsWalkedWhole(t *testing.T) {
	result := &parser.ParseResult{Document: &parser.OAS3Document{
		OpenAPI: "3.1.0",
		Webhooks: map[string]*parser.PathItem{"hook": {
			Ref:        "#/components/pathItems/Hook",
			Parameters: []*parser.Parameter{{Name: "id", In: "query"}},
			Post:       &parser.Operation{},
		}},
	}}

	var params, refs, posts []string
	var parentIsPathItem bool
	require.NoError(t, Walk(result,
		WithParentTracking(),
		WithParameterHandler(func(wc *WalkContext, _ *parser.Parameter) Action {
			params = append(params, wc.JSONPath)
			return Continue
		}),
		WithRefHandler(func(_ *WalkContext, ref *RefInfo) Action {
			refs = append(refs, ref.SourcePath)
			return Continue
		}),
		WithOperationHandler(func(wc *WalkContext, _ *parser.Operation) Action {
			_, parentIsPathItem = wc.ParentPathItem()
			return Continue
		}),
		WithPathItemPostHandler(func(wc *WalkContext, _ *parser.PathItem) {
			posts = append(posts, wc.JSONPath)
		}),
	))

	assert.Equal(t, []string{"$.webhooks['hook'].parameters[0]"}, params)
	assert.Equal(t, []string{"$.webhooks['hook']"}, refs)
	assert.Equal(t, []string{"$.webhooks['hook']"}, posts)
	assert.True(t, parentIsPathItem)
}

// TestStopIsFinal stops a walk at each of its events in turn and expects no
// handler to be called afterwards.
func TestStopIsFinal(t *testing.T) {
	for version, result := range fullDocuments() {
		t.Run(version, func(t *testing.T) {
			var calls, stopAt int
			var last string
			count := func(name string) Action {
				calls++
				if calls == stopAt {
					last = name
					return Stop
				}
				return Continue
			}
			opts := stoppingHandlers(count, func() { calls++ })
			require.NoError(t, Walk(result, opts...))
			total := calls

			leaks := make(map[string]int)
			for stopAt = 1; stopAt <= total; stopAt++ {
				calls, last = 0, ""
				require.NoError(t, Walk(result, opts...))
				if last != "" && calls > stopAt {
					leaks[last]++
				}
			}
			assert.Empty(t, leaks, "handlers called after a Stop, by the handler that stopped")
		})
	}
}

// stoppingHandlers registers every prunable handler: act for the ones that
// return an Action, and note for the ones that cannot stop a walk.
func stoppingHandlers(act func(string) Action, note func()) []Option {
	return []Option{
		WithPathHandler(func(*WalkContext, *parser.PathItem) Action { return act("path") }),
		WithPathItemHandler(func(*WalkContext, *parser.PathItem) Action { return act("pathItem") }),
		WithOperationHandler(func(*WalkContext, *parser.Operation) Action { return act("operation") }),
		WithParameterHandler(func(*WalkContext, *parser.Parameter) Action { return act("parameter") }),
		WithRequestBodyHandler(func(*WalkContext, *parser.RequestBody) Action { return act("requestBody") }),
		WithResponseHandler(func(*WalkContext, *parser.Response) Action { return act("response") }),
		WithHeaderHandler(func(*WalkContext, *parser.Header) Action { return act("header") }),
		WithMediaTypeHandler(func(*WalkContext, *parser.MediaType) Action { return act("mediaType") }),
		WithSchemaHandler(func(*WalkContext, *parser.Schema) Action { return act("schema") }),
		WithLinkHandler(func(*WalkContext, *parser.Link) Action { return act("link") }),
		WithCallbackHandler(func(*WalkContext, parser.Callback) Action { return act("callback") }),
		WithExampleHandler(func(*WalkContext, *parser.Example) Action { return act("example") }),
		WithExternalDocsHandler(func(*WalkContext, *parser.ExternalDocs) Action { return act("externalDocs") }),
		WithSecuritySchemeHandler(func(*WalkContext, *parser.SecurityScheme) Action { return act("securityScheme") }),
		WithRefHandler(func(*WalkContext, *RefInfo) Action { return act("ref") }),
		WithSchemaSkippedHandler(func(*WalkContext, string, *parser.Schema) { note() }),
		WithSchemaPostHandler(func(*WalkContext, *parser.Schema) { note() }),
		WithOperationPostHandler(func(*WalkContext, *parser.Operation) { note() }),
		WithPathItemPostHandler(func(*WalkContext, *parser.PathItem) { note() }),
		WithResponsePostHandler(func(*WalkContext, *parser.Response) { note() }),
		WithRequestBodyPostHandler(func(*WalkContext, *parser.RequestBody) { note() }),
		WithCallbackPostHandler(func(*WalkContext, parser.Callback) { note() }),
	}
}
