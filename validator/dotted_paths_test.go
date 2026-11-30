package validator

import (
	"testing"

	"github.com/erraggy/oastools/parser"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// OperationContext spells a method in capitals.
const (
	ctxGet  = "GET"
	ctxPost = "POST"
)

func dottedPathsDoc() *parser.OAS3Document {
	op := func(id string) *parser.Operation { return &parser.Operation{OperationID: id} }
	return &parser.OAS3Document{
		OpenAPI: "3.2.0",
		Paths: parser.Paths{
			"/v1": &parser.PathItem{Get: op("listV1")},
			// "/v1.0" begins with "/v1".
			"/v1.0":      &parser.PathItem{Get: op("listV10")},
			"/a.b.c/d":   &parser.PathItem{Post: op("severalDots"), AdditionalOperations: map[string]*parser.Operation{"M.X": op("custom")}},
			"/no.method": &parser.PathItem{},
		},
		Webhooks: map[string]*parser.PathItem{
			"order.created": {Post: op("orderCreated")},
			"order":         {Post: op("orderPlain")},
		},
	}
}

func TestOperationContext_PathsAndWebhooksThatHoldDots(t *testing.T) {
	doc := dottedPathsDoc()
	tracker := buildRefTrackerOAS3(doc)

	tests := []struct {
		name      string
		issuePath string
		path      string
		method    string
		id        string
		webhook   bool
	}{
		{"one dot", "paths./v1.0.get.security[0].x", "/v1.0", ctxGet, "listV10", false},
		{"a prefix path is still read as itself", "paths./v1.get.security[0].x", "/v1", ctxGet, "listV1", false},
		{"several dots", "paths./a.b.c/d.post.requestBody", "/a.b.c/d", ctxPost, "severalDots", false},
		{"custom method on a dotted path", "paths./a.b.c/d.additionalOperations.M.X.requestBody", "/a.b.c/d", "M.X", "custom", false},
		{"the path item itself", "paths./v1.0", "/v1.0", "", "", false},
		{"a path item with no operation", "paths./no.method.parameters[0]", "/no.method", "", "", false},
		{"webhook with a dot", "webhooks.order.created.post.security[0].x", "order.created", ctxPost, "orderCreated", true},
		{"webhook that is a prefix", "webhooks.order.post.requestBody", "order", ctxPost, "orderPlain", true},
		{"webhook item itself", "webhooks.order.created", "order.created", "", "", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := tracker.getOperationContext(tt.issuePath, doc)
			require.NotNil(t, ctx)
			assert.Equal(t, tt.path, ctx.Path)
			assert.Equal(t, tt.method, ctx.Method)
			assert.Equal(t, tt.id, ctx.OperationID)
			assert.Equal(t, tt.webhook, ctx.IsWebhook)
		})
	}

	t.Run("a path the document does not hold keeps the old first-dot reading", func(t *testing.T) {
		ctx := tracker.getOperationContext("paths./gone.get.x", doc)
		require.NotNil(t, ctx)
		assert.Equal(t, "/gone", ctx.Path)
	})
}

// A path may be named like another path plus a method. The issue path then has
// two readings, and the one that lands on an operation is taken, since an
// operation is what most issue paths under a path name (so a path-level
// parameter of a path named "/v2/users.get" reads as GET on "/v2/users", which
// the string cannot tell apart). Between two readings that
// both land on an operation, the longer key wins.
func TestOperationContext_ReadingThatLandsOnAnOperationWins(t *testing.T) {
	op := func(id string) *parser.Operation { return &parser.Operation{OperationID: id} }
	doc := &parser.OAS3Document{
		OpenAPI: "3.1.0",
		Paths: parser.Paths{
			"/v2/users":     &parser.PathItem{Get: op("listV2")},
			"/v2/users.get": &parser.PathItem{Put: op("putOdd")},
		},
	}
	tracker := buildRefTrackerOAS3(doc)

	tests := []struct {
		issuePath string
		path      string
		method    string
		id        string
	}{
		{"paths./v2/users.get.security[0].x", "/v2/users", ctxGet, "listV2"},
		{"paths./v2/users.get", "/v2/users", ctxGet, "listV2"},
		{"paths./v2/users.get.put.x", "/v2/users.get", "PUT", "putOdd"},
		{"paths./v2/users.get.parameters[0]", "/v2/users", ctxGet, "listV2"},
	}
	for _, tt := range tests {
		t.Run(tt.issuePath, func(t *testing.T) {
			ctx := tracker.getOperationContext(tt.issuePath, doc)
			require.NotNil(t, ctx)
			assert.Equal(t, tt.path, ctx.Path)
			assert.Equal(t, tt.method, ctx.Method)
			assert.Equal(t, tt.id, ctx.OperationID)
		})
	}
}

// A path held with no item (a nil entry) is still a key the document holds, so its
// name is read whole.
func TestOperationContext_NilPathItemIsStillHeld(t *testing.T) {
	doc := &parser.OAS3Document{
		OpenAPI: "3.1.0",
		Paths: parser.Paths{
			"/v1.0/{id}":   &parser.PathItem{Get: &parser.Operation{OperationID: "byID"}},
			"/v1.0/{name}": nil,
		},
		Webhooks: map[string]*parser.PathItem{"order.created": nil},
	}
	tracker := buildRefTrackerOAS3(doc)

	ctx := tracker.getOperationContext("paths./v1.0/{name}", doc)
	require.NotNil(t, ctx)
	assert.Equal(t, "/v1.0/{name}", ctx.Path)

	ctx = tracker.getOperationContext("webhooks.order.created", doc)
	require.NotNil(t, ctx)
	assert.Equal(t, "order.created", ctx.Path)
	assert.True(t, ctx.IsWebhook)
}

// The reading that lands on an operation has to find that operation: a shorter
// path that holds no GET does not take an issue away from the longer path.
func TestOperationContext_PreferredReadingNeedsTheOperation(t *testing.T) {
	doc := &parser.OAS3Document{
		OpenAPI: "3.2.0",
		Paths: parser.Paths{
			"/v2/users":                      &parser.PathItem{Post: &parser.Operation{OperationID: "postV2"}},
			"/v2/users.get":                  &parser.PathItem{Put: &parser.Operation{OperationID: "putOdd"}},
			"/v3":                            &parser.PathItem{AdditionalOperations: map[string]*parser.Operation{"PURGE": nil}},
			"/v3.additionalOperations.PURGE": &parser.PathItem{},
		},
	}
	tracker := buildRefTrackerOAS3(doc)

	ctx := tracker.getOperationContext("paths./v2/users.get.parameters[0]", doc)
	require.NotNil(t, ctx)
	assert.Equal(t, "/v2/users.get", ctx.Path)
	assert.Empty(t, ctx.Method)

	ctx = tracker.getOperationContext("paths./v3.additionalOperations.PURGE.requestBody", doc)
	require.NotNil(t, ctx)
	assert.Equal(t, "/v3.additionalOperations.PURGE", ctx.Path, "a nil custom operation is no operation")
}

// A custom method named like a standard one is its own operation, even when its
// entry is nil: it never reads as the standard one.
func TestOperationContext_NilCustomMethodIsNotTheStandardOne(t *testing.T) {
	doc := &parser.OAS3Document{
		OpenAPI: "3.2.0",
		Paths: parser.Paths{
			"/a": &parser.PathItem{
				Get:                  &parser.Operation{OperationID: "getA"},
				AdditionalOperations: map[string]*parser.Operation{"GET": nil},
			},
			"/a.additionalOperations.GET": &parser.PathItem{},
		},
	}
	tracker := buildRefTrackerOAS3(doc)

	ctx := tracker.getOperationContext("paths./a.additionalOperations.GET.parameters[0]", doc)
	require.NotNil(t, ctx)
	assert.Equal(t, "/a.additionalOperations.GET", ctx.Path, "a nil custom operation is no operation to prefer")
	assert.Empty(t, ctx.Method)

	only := &parser.OAS3Document{OpenAPI: "3.2.0", Paths: parser.Paths{"/a": doc.Paths["/a"]}}
	ctx = buildRefTrackerOAS3(only).getOperationContext("paths./a.additionalOperations.GET.parameters[0]", only)
	require.NotNil(t, ctx)
	assert.Equal(t, "/a", ctx.Path)
	assert.Equal(t, ctxGet, ctx.Method)
	assert.Empty(t, ctx.OperationID, "the standard GET's id belongs to the standard operation")
}

// A text that is no key of the document is never taken as one because a method
// follows it.
func TestOperationContext_ANameTheDocumentDoesNotHoldIsNotTaken(t *testing.T) {
	doc := &parser.OAS3Document{
		OpenAPI: "3.1.0",
		Paths:   parser.Paths{"/a": &parser.PathItem{Get: &parser.Operation{OperationID: "getA"}}},
	}
	ctx := buildRefTrackerOAS3(doc).getOperationContext("paths./a.get.get.x", doc)
	require.NotNil(t, ctx)
	assert.Equal(t, "/a", ctx.Path)
	assert.Equal(t, ctxGet, ctx.Method)
	assert.Equal(t, "getA", ctx.OperationID)
}

func TestOperationContext_OAS2PathThatHoldsADot(t *testing.T) {
	doc := &parser.OAS2Document{
		Swagger: "2.0",
		Paths:   parser.Paths{"/v1.0/users": &parser.PathItem{Get: &parser.Operation{OperationID: "listUsers"}}},
	}
	tracker := buildRefTrackerOAS2(doc)
	ctx := tracker.getOperationContext("paths./v1.0/users.get.responses.200", doc)
	require.NotNil(t, ctx)
	assert.Equal(t, "/v1.0/users", ctx.Path)
	assert.Equal(t, "listUsers", ctx.OperationID)
}

const dottedValidateDoc = `openapi: 3.1.0
info: {title: t, version: "1"}
paths:
  /v1.0/users:
    get:
      operationId: listUsersV1
      security: [{missingA: []}]
      responses: {"200": {description: ok}}
  /v2/users:
    get:
      operationId: listUsersV2
      security: [{missingB: []}]
      responses: {"200": {description: ok}}
webhooks:
  order.created:
    post:
      operationId: orderCreated
      security: [{missingC: []}]
      responses: {"200": {description: ok}}
components:
  schemas:
    Dotted.Name: {type: integer, minimum: 5, maximum: 1}
`

// The reproduction from #640 and #641 through the public entry point.
func TestValidate_DottedKeysCarryLocationAndOperation(t *testing.T) {
	parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(dottedValidateDoc)), parser.WithSourceMap(true))
	require.NoError(t, err)

	v := New()
	v.SourceMap = parsed.SourceMap
	result, err := v.ValidateParsed(*parsed)
	require.NoError(t, err)

	byPath := map[string]ValidationError{}
	for _, e := range append(append([]ValidationError{}, result.Errors...), result.Warnings...) {
		byPath[e.Path] = e
	}

	cases := []struct {
		path string
		line int
		ctx  string
	}{
		{"paths./v1.0/users.get.security[0].missingA", 7, "(operationId: listUsersV1)"},
		{"paths./v2/users.get.security[0].missingB", 12, "(operationId: listUsersV2)"},
		{"webhooks.order.created.post.security[0].missingC", 18, "(webhook: order.created)"},
		{"components.schemas.Dotted.Name", 22, ""},
	}
	for _, c := range cases {
		t.Run(c.path, func(t *testing.T) {
			e, ok := byPath[c.path]
			require.True(t, ok, "no issue at %s in %v", c.path, byPath)
			assert.Equal(t, c.line, e.Line)
			if c.ctx != "" {
				require.NotNil(t, e.OperationContext)
				assert.Equal(t, c.ctx, e.OperationContext.String())
			}
		})
	}
}

// OAS 2.0 has no webhooks, and a document of another type holds no path items.
func TestPathItemFor_NoItem(t *testing.T) {
	oas2 := &parser.OAS2Document{Paths: parser.Paths{"/a": &parser.PathItem{}}}
	item, held := pathItemFor(oas2, "/a", false)
	assert.True(t, held)
	assert.NotNil(t, item)
	for _, doc := range []any{oas2, nil, "not a document"} {
		item, held = pathItemFor(doc, "/a", true)
		assert.False(t, held)
		assert.Nil(t, item)
	}
	item, held = pathItemFor(&parser.OAS3Document{Paths: parser.Paths{"/n": nil}}, "/n", false)
	assert.True(t, held, "a nil entry is held")
	assert.Nil(t, item)
}
