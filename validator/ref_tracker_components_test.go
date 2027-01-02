package validator

import (
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/erraggy/oastools/internal/issues"
	"github.com/erraggy/oastools/internal/pathcosttest"
	"github.com/erraggy/oastools/parser"
)

// TestRefTrackerFollowsSharedComponents checks that a component reached only
// through another component names the operation that starts the chain, for each
// kind of component that can hold a reference.
func TestRefTrackerFollowsSharedComponents(t *testing.T) {
	getA := issues.OperationContext{Method: "GET", Path: "/a", OperationID: "getA", IsReusableComponent: true}
	pathA := issues.OperationContext{Path: "/a", IsReusableComponent: true}
	unused := issues.OperationContext{IsReusableComponent: true, AdditionalRefs: -1}

	tests := []struct {
		name string
		spec string
		want map[string]issues.OperationContext
	}{
		{
			name: "response, with its headers and links",
			spec: `openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /a:
    get:
      operationId: getA
      responses:
        '200': {$ref: '#/components/responses/Ok'}
components:
  responses:
    Ok:
      description: ok
      headers:
        X-Rate: {$ref: '#/components/headers/Rate'}
      links:
        next: {$ref: '#/components/links/Next'}
      content:
        application/json:
          schema: {$ref: '#/components/schemas/Pet'}
    Unused:
      description: unused
      content:
        application/json:
          schema: {$ref: '#/components/schemas/OnlyUnused'}
  headers:
    Rate:
      schema: {$ref: '#/components/schemas/Rate'}
  links:
    Next: {$ref: '#/components/links/Real'}
    Real: {operationId: getA}
  schemas:
    Pet:
      properties:
        tag: {$ref: '#/components/schemas/Tag'}
    Tag: {type: string}
    Rate: {type: integer}
    OnlyUnused: {type: string}
`,
			want: map[string]issues.OperationContext{
				"components.responses.Ok":       getA,
				"components.headers.Rate":       getA,
				"components.links.Next":         getA,
				"components.links.Real":         getA,
				"components.schemas.Pet":        getA,
				"components.schemas.Tag":        getA,
				"components.schemas.Rate":       getA,
				"components.responses.Unused":   unused,
				"components.schemas.OnlyUnused": unused,
			},
		},
		{
			name: "parameter and request body, one of them through an alias",
			spec: `openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /a:
    get:
      operationId: getA
      parameters:
        - $ref: '#/components/parameters/Alias'
      requestBody: {$ref: '#/components/requestBodies/Body'}
      responses:
        '200': {description: ok}
components:
  parameters:
    Alias: {$ref: '#/components/parameters/Limit'}
    Limit:
      name: limit
      in: query
      schema: {$ref: '#/components/schemas/Limit'}
  requestBodies:
    Body:
      content:
        application/json:
          schema: {$ref: '#/components/schemas/Payload'}
  schemas:
    Limit: {type: integer}
    Payload: {type: object}
`,
			want: map[string]issues.OperationContext{
				"components.parameters.Limit": getA,
				"components.schemas.Limit":    getA,
				"components.schemas.Payload":  getA,
			},
		},
		{
			name: "callback and path item",
			spec: `openapi: 3.1.0
info: {title: t, version: "1"}
paths:
  /a:
    get:
      operationId: getA
      callbacks:
        done: {$ref: '#/components/callbacks/Alias'}
      responses:
        '200': {description: ok}
  /b:
    $ref: '#/components/pathItems/Shared'
components:
  callbacks:
    Alias: {$ref: '#/components/callbacks/Done'}
    Done:
      '{$request.query.url}':
        post:
          requestBody:
            content:
              application/json:
                schema: {$ref: '#/components/schemas/Event'}
          responses:
            '200': {description: ok}
  pathItems:
    Shared:
      get:
        responses:
          '200':
            description: ok
            content:
              application/json:
                schema: {$ref: '#/components/schemas/Shared'}
  schemas:
    Event: {type: object}
    Shared: {type: object}
`,
			want: map[string]issues.OperationContext{
				"components.callbacks.Done": getA,
				"components.schemas.Event":  getA,
				"components.schemas.Shared": {Path: "/b", IsReusableComponent: true},
			},
		},
		{
			name: "callbacks that lead back to each other",
			spec: `openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /a:
    get:
      operationId: getA
      callbacks:
        one: {$ref: '#/components/callbacks/One'}
      responses:
        '200': {description: ok}
components:
  callbacks:
    One:
      '{$request.query.url}':
        post:
          callbacks:
            two: {$ref: '#/components/callbacks/Two'}
          responses:
            '200': {description: ok}
    Two:
      '{$request.query.url}':
        post:
          callbacks:
            one: {$ref: '#/components/callbacks/One'}
          responses:
            '200':
              description: ok
              content:
                application/json:
                  schema: {$ref: '#/components/schemas/Pet'}
  schemas:
    Pet: {type: string}
`,
			want: map[string]issues.OperationContext{
				"components.callbacks.Two": getA,
				"components.schemas.Pet":   getA,
			},
		},
		{
			name: "a path-level parameter",
			spec: `openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /a:
    parameters:
      - $ref: '#/components/parameters/Limit'
components:
  parameters:
    Limit:
      name: limit
      in: query
      schema: {$ref: '#/components/schemas/Limit'}
  schemas:
    Limit: {type: integer}
`,
			want: map[string]issues.OperationContext{"components.schemas.Limit": pathA},
		},
		{
			name: "a name written with percent-encoding",
			spec: `openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /a:
    get:
      operationId: getA
      responses:
        '200': {$ref: '#/components/responses/O%6B'}
components:
  responses:
    Ok:
      description: ok
      content:
        application/json:
          schema: {$ref: '#/components/schemas/Pet'}
  schemas:
    Pet: {type: string}
`,
			want: map[string]issues.OperationContext{
				"components.responses.Ok": getA,
				"components.schemas.Pet":  getA,
			},
		},
		{
			name: "OAS 2.0 parameter and response",
			spec: `swagger: "2.0"
info: {title: t, version: "1"}
paths:
  /a:
    get:
      operationId: getA
      parameters:
        - $ref: '#/parameters/Body'
      responses:
        '200': {$ref: '#/responses/Ok'}
parameters:
  Body:
    name: body
    in: body
    schema: {$ref: '#/definitions/Payload'}
  Unused:
    name: body
    in: body
    schema: {$ref: '#/definitions/OnlyUnused'}
responses:
  Ok:
    description: ok
    schema: {$ref: '#/definitions/Pet'}
definitions:
  Payload: {type: object}
  Pet: {type: object}
  OnlyUnused: {type: object}
`,
			want: map[string]issues.OperationContext{
				"parameters.Body":        getA,
				"responses.Ok":           getA,
				"definitions.Payload":    getA,
				"definitions.Pet":        getA,
				"definitions.OnlyUnused": unused,
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tracker, doc := trackerFor(t, tt.spec)
			for path, want := range tt.want {
				ctx := tracker.getOperationContext(path, doc)
				require.NotNil(t, ctx, path)
				assert.Equal(t, want, *ctx, path)
			}
		})
	}
}

// TestRefTrackerReferenceIntoAComponent checks that a $ref to a value inside a
// component leaves the operations that use the whole component on its label, and
// that one to another value inside it adds nothing.
func TestRefTrackerReferenceIntoAComponent(t *testing.T) {
	tracker, doc := trackerFor(t, `openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /a:
    get:
      responses:
        '200': {$ref: '#/components/responses/R.1'}
  /b:
    get:
      responses:
        '200': {$ref: '#/components/responses/S'}
  /c:
    get:
      responses:
        '200': {$ref: '#/components/responses/R'}
  /d:
    get:
      parameters:
        - {name: a, in: query, schema: {$ref: '#/components/schemas/User/properties/home'}}
        - {name: b, in: query, schema: {$ref: '#/components/schemas/User/properties/%6Cast'}}
      responses:
        '200': {description: ok}
  /e:
    get:
      parameters:
        - {name: a, in: query, schema: {$ref: '#/components/schemas/User/properties/home/properties/city'}}
      responses:
        '200': {description: ok}
components:
  responses:
    R: {description: a name that R.1 begins with}
    R.1:
      description: ok
      headers:
        H: {schema: {type: string}}
    S:
      description: ok
      headers:
        H: {$ref: '#/components/responses/R.1/headers/H'}
  schemas:
    User:
      type: object
      properties:
        last: {type: string}
        home: {type: object, properties: {city: {type: string}}}
`)
	for path, want := range map[string]issues.OperationContext{
		"components.responses.R.1.headers.H.schema":                 {Method: "GET", Path: "/a", IsReusableComponent: true, AdditionalRefs: 1},
		"components.responses.R":                                    {Method: "GET", Path: "/c", IsReusableComponent: true},
		"components.schemas.User.properties.home.properties.city.x": {Method: "GET", Path: "/d", IsReusableComponent: true, AdditionalRefs: 1},
		"components.schemas.User.properties.home.type":              {Method: "GET", Path: "/d", IsReusableComponent: true},
		"components.schemas.User.properties.last":                   {Method: "GET", Path: "/d", IsReusableComponent: true},
		"components.schemas.User.type":                              {Method: "GET", Path: "/d", IsReusableComponent: true, AdditionalRefs: 1},
	} {
		ctx := tracker.getOperationContext(path, doc)
		require.NotNil(t, ctx, path)
		assert.Equal(t, want, *ctx, path)
	}
}

// TestRefTrackerPointerCostsItsLength checks that a $ref with many steps costs a
// few copies of itself to record and to ask about, and not one for each step.
func TestRefTrackerPointerCostsItsLength(t *testing.T) {
	pathcosttest.SkipInRaceBuild(t)
	ref := "#/components/schemas/A" + strings.Repeat("/properties/a~1b", 2000)
	path := "components.schemas.A" + strings.Repeat(".properties.a/b", 2000)
	doc := &parser.OAS3Document{Paths: parser.Paths{"/a": {Get: &parser.Operation{
		Parameters: []*parser.Parameter{{Schema: &parser.Schema{Ref: ref}}},
	}}}}
	allocated := pathcosttest.Allocated(func() {
		tracker := newRefTrackerOAS3(doc)
		count, _ := tracker.operationsUsing(path)
		assert.Equal(t, 1, count)
	})
	assert.Less(t, allocated, uint64(20*len(ref)))
}

// TestRefTrackerPointersThatReadTheSame checks that two references whose pointers
// divide one path differently always give one answer: the operations that use what
// either is inside of.
func TestRefTrackerPointersThatReadTheSame(t *testing.T) {
	uses := func(ref string) *parser.PathItem {
		return &parser.PathItem{Get: &parser.Operation{Parameters: []*parser.Parameter{{Schema: &parser.Schema{Ref: ref}}}}}
	}
	for range 50 {
		tracker := newRefTrackerOAS3(&parser.OAS3Document{Paths: parser.Paths{
			"/a": uses("#/components/schemas/A"),
			"/b": uses("#/components/schemas/A.b"),
			"/c": uses("#/components/schemas/A/b/c"),
			"/d": uses("#/components/schemas/A.b/c"),
		}})
		count, first := tracker.operationsUsing("components.schemas.A.b.c")
		require.Equal(t, 4, count)
		require.Equal(t, "/a", first.Path)
	}
}

// TestRefTrackerIgnoresWhatIsBesideAReference checks that a schema named only in
// what the validator ignores, beside the $ref of a response, parameter, request
// body or header, is used by nothing.
func TestRefTrackerIgnoresWhatIsBesideAReference(t *testing.T) {
	ghost := map[string]*parser.MediaType{"application/json": {Schema: &parser.Schema{Ref: "#/components/schemas/Ghost"}}}
	for name, op := range map[string]*parser.Operation{
		"response":     {Responses: &parser.Responses{Default: &parser.Response{Ref: "#/components/responses/Alias"}}},
		"parameter":    {Parameters: []*parser.Parameter{{Ref: "#/components/parameters/Alias"}}},
		"request body": {RequestBody: &parser.RequestBody{Ref: "#/components/requestBodies/Alias"}},
		"header": {Responses: &parser.Responses{Default: &parser.Response{
			Headers: map[string]*parser.Header{"X": {Ref: "#/components/headers/Alias"}},
		}}},
	} {
		t.Run(name, func(t *testing.T) {
			tracker := newRefTrackerOAS3(&parser.OAS3Document{
				Paths: parser.Paths{"/a": {Get: op}},
				Components: &parser.Components{
					Responses:     map[string]*parser.Response{"Alias": {Ref: "#/components/responses/To", Content: ghost}, "To": {}},
					Parameters:    map[string]*parser.Parameter{"Alias": {Ref: "#/components/parameters/To", Content: ghost}, "To": {}},
					RequestBodies: map[string]*parser.RequestBody{"Alias": {Ref: "#/components/requestBodies/To", Content: ghost}, "To": {}},
					Headers:       map[string]*parser.Header{"Alias": {Ref: "#/components/headers/To", Content: ghost}, "To": {}},
					Schemas:       map[string]*parser.Schema{"Ghost": {Type: "string"}},
				},
			})
			count, _ := tracker.operationsUsing("components.schemas.Ghost")
			assert.Zero(t, count)
			used := 0
			for _, kind := range []string{"responses", "parameters", "requestBodies", "headers"} {
				n, _ := tracker.operationsUsing("components." + kind + ".To")
				used += n
			}
			assert.Equal(t, 1, used)
		})
	}

	oas2 := newRefTrackerOAS2(&parser.OAS2Document{
		Paths: parser.Paths{"/a": {Get: &parser.Operation{
			Parameters: []*parser.Parameter{{Ref: "#/parameters/To", Schema: &parser.Schema{Ref: "#/definitions/Ghost"}}},
			Responses:  &parser.Responses{Default: &parser.Response{Ref: "#/responses/To", Schema: &parser.Schema{Ref: "#/definitions/Ghost"}}},
		}}},
		Definitions: map[string]*parser.Schema{"Ghost": {Type: "string"}},
	})
	count, _ := oas2.operationsUsing("definitions.Ghost")
	assert.Zero(t, count)
}

// TestRefTrackerCountsOperationsSharingAComponent checks the number of other
// operations a label gives for a schema some hold directly and others share
// through a response.
func TestRefTrackerCountsOperationsSharingAComponent(t *testing.T) {
	tracker, doc := trackerFor(t, `openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /a:
    get:
      operationId: getA
      responses:
        '200': {$ref: '#/components/responses/Ok'}
        default: {$ref: '#/components/responses/Ok'}
  /b:
    get:
      responses:
        '200': {$ref: '#/components/responses/Ok'}
  /c:
    get:
      responses:
        '200':
          description: ok
          content:
            application/json:
              schema: {$ref: '#/components/schemas/Pet'}
components:
  responses:
    Ok:
      description: ok
      content:
        application/json:
          schema: {$ref: '#/components/schemas/Pet'}
  schemas:
    Pet: {type: string}
`)
	ctx := tracker.getOperationContext("components.schemas.Pet", doc)
	require.NotNil(t, ctx)
	assert.Equal(t, issues.OperationContext{
		Method: "GET", Path: "/a", OperationID: "getA", IsReusableComponent: true, AdditionalRefs: 2,
	}, *ctx)
}

// TestRefTrackerReadsASharedComponentOnce checks that what the tracker records
// does not grow with operations times the references of a response they share.
func TestRefTrackerReadsASharedComponentOnce(t *testing.T) {
	const operations, properties = 50, 40
	wide := &parser.Schema{Properties: map[string]*parser.Schema{}}
	schemas := map[string]*parser.Schema{}
	for i := range properties {
		name := fmt.Sprintf("S%d", i)
		wide.Properties[name] = &parser.Schema{Ref: "#/components/schemas/" + name}
		schemas[name] = &parser.Schema{Type: "string"}
	}
	paths := parser.Paths{}
	for i := range operations {
		paths[fmt.Sprintf("/p%d", i)] = &parser.PathItem{Get: &parser.Operation{Responses: &parser.Responses{
			Codes: map[string]*parser.Response{"200": {Ref: "#/components/responses/Ok"}},
		}}}
	}
	tracker := newRefTrackerOAS3(&parser.OAS3Document{
		Paths: paths,
		Components: &parser.Components{
			Responses: map[string]*parser.Response{"Ok": {Content: map[string]*parser.MediaType{"application/json": {Schema: wide}}}},
			Schemas:   schemas,
		},
	})
	count, _ := tracker.operationsUsing("components.schemas.S0")
	assert.Equal(t, operations, count)

	links := 0
	for _, ref := range tracker.refs {
		links += len(ref.ops) + len(ref.from)
	}
	assert.Equal(t, operations+properties, links)
}

// TestRefTrackerSurvivesNilComponents covers components a document built in code
// declares with no value.
func TestRefTrackerSurvivesNilComponents(t *testing.T) {
	oas3 := &parser.OAS3Document{
		Paths: parser.Paths{"/a": {
			Ref: "#/components/pathItems/Nil",
			Get: &parser.Operation{
				Parameters:   []*parser.Parameter{{Ref: "#/components/parameters/Nil"}},
				RequestBody:  &parser.RequestBody{Ref: "#/components/requestBodies/Nil"},
				CallbackRefs: map[string]*parser.Reference{"c": {Ref: "#/components/callbacks/Nil"}, "r": {Ref: "#/components/callbacks/NilRef"}},
				Responses: &parser.Responses{Codes: map[string]*parser.Response{
					"200": {Ref: "#/components/responses/Nil"},
					"201": {
						Headers: map[string]*parser.Header{"X": {Ref: "#/components/headers/Nil"}},
						Links:   map[string]*parser.Link{"l": {Ref: "#/components/links/Nil"}},
					},
				}},
			},
		}},
		Components: &parser.Components{
			PathItems:     map[string]*parser.PathItem{"Nil": nil},
			Parameters:    map[string]*parser.Parameter{"Nil": nil},
			RequestBodies: map[string]*parser.RequestBody{"Nil": nil},
			Callbacks:     map[string]*parser.Callback{"Nil": nil},
			CallbackRefs:  map[string]*parser.Reference{"NilRef": nil},
			Responses:     map[string]*parser.Response{"Nil": nil},
			Headers:       map[string]*parser.Header{"Nil": nil},
			Links:         map[string]*parser.Link{"Nil": nil},
		},
	}
	tracker := newRefTrackerOAS3(oas3)
	for _, kind := range []string{"pathItems", "parameters", "requestBodies", "callbacks", "responses", "headers", "links"} {
		count, _ := tracker.operationsUsing("components." + kind + ".Nil")
		assert.Equal(t, 1, count, kind)
	}

	oas2 := newRefTrackerOAS2(&parser.OAS2Document{
		Paths: parser.Paths{"/a": {Get: &parser.Operation{
			Parameters: []*parser.Parameter{{Ref: "#/parameters/Nil"}},
			Responses:  &parser.Responses{Default: &parser.Response{Ref: "#/responses/Nil"}},
		}}},
		Parameters: map[string]*parser.Parameter{"Nil": nil},
		Responses:  map[string]*parser.Response{"Nil": nil},
	})
	for _, path := range []string{"parameters.Nil", "responses.Nil"} {
		count, _ := oas2.operationsUsing(path)
		assert.Equal(t, 1, count, path)
	}

	bare := newRefTrackerOAS3(&parser.OAS3Document{Paths: parser.Paths{"/a": {Ref: "#/components/pathItems/Gone"}}})
	assert.Nil(t, bare.componentUsesFor("components.schemas.Any"))
}
