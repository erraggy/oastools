package fixer

import (
	"encoding/json"
	"fmt"
	"reflect"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/erraggy/oastools/parser"
)

// sharedSize builds a document only Go code can build: one schema with a CSV
// enum, held by a response of each of three paths.
func sharedSize() (*parser.OAS3Document, *parser.Schema) {
	size := &parser.Schema{Type: "integer", Enum: []any{"1,2"}}
	paths := parser.Paths{}
	for _, path := range []string{"/a", "/b", "/c"} {
		paths[path] = &parser.PathItem{Get: &parser.Operation{Responses: &parser.Responses{Codes: map[string]*parser.Response{
			"200": {Description: "d", Content: map[string]*parser.MediaType{"application/json": {Schema: size}}},
		}}}}
	}
	return &parser.OAS3Document{
		OpenAPI:    "3.0.3",
		OASVersion: parser.OASVersion303,
		Info:       &parser.Info{Title: "t", Version: "1"},
		Paths:      paths,
	}, size
}

func parsedOAS3(doc *parser.OAS3Document) parser.ParseResult {
	return parser.ParseResult{Document: doc, OASVersion: doc.OASVersion, Version: doc.OpenAPI}
}

func sizeOf(t *testing.T, doc any, path string) *parser.Schema {
	t.Helper()
	held, ok := doc.(*parser.OAS3Document)
	require.True(t, ok)
	return held.Paths[path].Get.Responses.Codes["200"].Content["application/json"].Schema
}

// A schema a document holds at several places is one schema, so a run fixes
// it once and lists it once, at the first place it has, whether the run
// writes to a copy or to the document it was handed.
func TestASchemaHeldAtSeveralPlacesIsFixedOnce(t *testing.T) {
	runs := map[string][]Option{
		"a copy":                 nil,
		"a dry run":              {WithDryRun(true)},
		"a dry run, mutable":     {WithDryRun(true), WithMutableInput(true)},
		"the document handed in": {WithMutableInput(true)},
	}
	for name, opts := range runs {
		t.Run(name, func(t *testing.T) {
			doc, _ := sharedSize()
			opts = append([]Option{WithParsed(parsedOAS3(doc)), WithEnabledFixes(FixTypeEnumCSVExpanded)}, opts...)
			result, err := FixWithOptions(opts...)
			require.NoError(t, err)

			require.Len(t, result.Fixes, 1)
			assert.Equal(t, 1, result.FixCount)
			assert.Equal(t, "paths./a.get.responses.200.content.application/json.schema", result.Fixes[0].Path)
		})
	}
}

// Every way of running writes one fixed schema at the three places.
func TestASchemaHeldAtSeveralPlacesStaysOneSchema(t *testing.T) {
	build := func() *parser.OAS3Document {
		doc, _ := sharedSize()
		return doc
	}
	everyMode(t, build, FixTypeEnumCSVExpanded, func(t *testing.T, fixed *parser.OAS3Document) {
		size := sizeOf(t, fixed, "/a")
		assert.Equal(t, []any{int64(1), int64(2)}, size.Enum)
		assert.Same(t, size, sizeOf(t, fixed, "/b"))
		assert.Same(t, size, sizeOf(t, fixed, "/c"))
	})
}

// The copy a run writes to is shaped as the document is: what the document
// holds at several places is one object in the result too, and none of it is
// the caller's.
func TestTheResultSharesWhatTheDocumentShares(t *testing.T) {
	doc, size := sharedSize()
	before := written(t, doc)

	result, err := FixWithOptions(WithParsed(parsedOAS3(doc)), WithEnabledFixes(FixTypeEnumCSVExpanded))
	require.NoError(t, err)

	assert.Equal(t, before, written(t, doc), "the caller's document")
	assert.Equal(t, []any{"1,2"}, size.Enum)
	fixed := sizeOf(t, result.Document, "/a")
	assert.NotSame(t, size, fixed)
	assert.Equal(t, []any{int64(1), int64(2)}, fixed.Enum)
	assert.Same(t, fixed, sizeOf(t, result.Document, "/b"))
	assert.Same(t, fixed, sizeOf(t, result.Document, "/c"))
}

// shareEqual makes a document hold one pointer, map or list wherever it holds
// two that are equal, which is the most a document built in Go can share. What
// the document is written as does not change.
func shareEqual(doc any) {
	kept := map[string][]reflect.Value{}
	one := func(v reflect.Value) reflect.Value {
		text, err := json.Marshal(v.Interface())
		if err != nil {
			return v
		}
		key := v.Type().String() + string(text)
		for _, earlier := range kept[key] {
			if reflect.DeepEqual(earlier.Interface(), v.Interface()) {
				return earlier
			}
		}
		kept[key] = append(kept[key], v)
		return v
	}
	var share func(v reflect.Value) reflect.Value
	share = func(v reflect.Value) reflect.Value {
		switch v.Kind() {
		case reflect.Pointer:
			if v.IsNil() || v.Elem().Kind() != reflect.Struct {
				return v
			}
			share(v.Elem())
			return one(v)
		case reflect.Struct:
			for i := range v.NumField() {
				if field := v.Field(i); field.CanSet() {
					field.Set(share(field))
				}
			}
		case reflect.Interface:
			if !v.IsNil() {
				switch v.Elem().Kind() {
				case reflect.Pointer, reflect.Map, reflect.Slice:
					return share(v.Elem())
				}
			}
		case reflect.Map:
			if v.Len() == 0 {
				return v
			}
			for entries := v.MapRange(); entries.Next(); {
				v.SetMapIndex(entries.Key(), share(entries.Value()))
			}
			return one(v)
		case reflect.Slice:
			if v.Len() == 0 {
				return v
			}
			for i := range v.Len() {
				v.Index(i).Set(share(v.Index(i)))
			}
			return one(v)
		}
		return v
	}
	share(reflect.ValueOf(doc))
}

// sharingDocuments hold equal objects at places that need different fixes and
// at places that need the same one, so that shareEqual gives them one object
// there: an operation under several path templates, of which the first needs
// no parameter, a path item under two, in paths and outside them, a schema
// under two names, and the lists and maps these hold. The path item of the
// callback has no operationId: held by several callbacks it keeps one name
// for all of them (see occurrences).
var sharingDocuments = map[string]string{
	"OAS 2.0": `swagger: '2.0'
info: {title: t, version: '1'}
paths:
  /0/{x}:
    parameters:
      - {name: x, in: path, type: string, required: true}
    get: &op
      operationId: same
      parameters:
        - {name: status, in: query, type: integer, enum: ['1,2,3']}
        - {name: z, in: path, type: string}
      responses:
        '200': {description: d, schema: {$ref: '#/definitions/Page[Pet]'}}
        '404': {description: d, schema: {$ref: '#/definitions/Gone'}}
        '500': {description: d, schema: &inline {type: object, properties: {size: {type: integer, enum: ['4,5']}}}}
  /a/{x}:
    get: *op
  /b/{y}:
    get: *op
    put: *op
  /c/{x}:
    get: *op
  /d/{x}: &item
    parameters:
      - {name: x, in: path, type: integer, enum: ['1,2']}
    post:
      operationId: same
      parameters:
        - {name: w, in: path, type: string}
      responses:
        '200': {description: d, schema: *inline}
  /e/{x}/{y}: *item
  /f/{x}:
    parameters:
      - {name: x, in: path, type: string, required: true}
    get: *op
  /empty/{e}: &empty
    parameters:
      - {name: e, in: path, type: integer, enum: ['1,2']}
  /empty/{e}/{f}: *empty
definitions:
  Page[Pet]: &page {type: object, properties: {size: {type: integer, enum: ['4,5']}, next: {$ref: '#/definitions/List[Pet]'}}}
  List[Pet]: *page
  Unused[Pet]: &unused {type: object}
  Unused: *unused
`,
	"OAS 3.2": `openapi: 3.2.0
info: {title: t, version: '1'}
paths:
  /0/{x}:
    parameters:
      - {name: x, in: path, required: true, schema: {type: string}}
    get: &op
      operationId: same
      parameters:
        - {name: status, in: query, schema: {type: integer, enum: ['1,2,3']}}
        - {name: z, in: path, schema: {type: string}}
      requestBody: {$ref: '#/components/requestBodies/Gone'}
      callbacks:
        gone: {$ref: '#/components/callbacks/Gone'}
        event: &event
          http://h/{c}: &hook
            post:
              parameters:
                - {name: c, in: path, schema: {type: string}}
              responses: {'200': {description: d}}
      responses:
        '200': {description: d, content: {application/json: {schema: {$ref: '#/components/schemas/Page[Pet]'}}}}
        '404': {description: d, content: {application/json: {schema: {$ref: '#/components/schemas/Gone'}}}}
        '500': {description: d, content: {application/json: {schema: &inline {type: object, properties: {size: {type: integer, enum: ['4,5']}}}}}}
  /a/{x}:
    get: *op
  /b/{y}:
    get: *op
    query: *op
    additionalOperations:
      PURGE: *op
  /c/{x}:
    get: *op
    additionalOperations:
      PURGE: *op
  /d/{x}: &item
    parameters:
      - {name: x, in: path, schema: {type: integer, enum: ['1,2']}}
    post:
      operationId: same
      parameters:
        - {name: w, in: path, schema: {type: string}}
      responses:
        '200': {description: d, content: {application/json: {schema: *inline}}}
  /e/{x}/{y}: *item
  /f/{x}:
    parameters:
      - {name: x, in: path, required: true, schema: {type: string}}
    get: *op
  /empty/{e}: &empty
    parameters:
      - {name: e, in: path, schema: {type: integer, enum: ['1,2']}}
  /empty/{e}/{f}: *empty
webhooks:
  hook: *hook
  item: *item
components:
  pathItems:
    Item: *item
    Hook: *hook
  callbacks:
    Event: *event
  schemas:
    Page[Pet]: &page {type: object, properties: {size: {type: integer, enum: ['4,5']}, next: {$ref: '#/components/schemas/List[Pet]'}}}
    List[Pet]: *page
    Unused[Pet]: &unused {type: object, properties: {name: &name {type: string, nullable: true}, tag: {type: [string, integer], nullable: true}}}
    Unused: *unused
`,
}

// A run that writes to a copy that shares as the document does, and a run on
// the document itself, write the document a run writes when every place has
// an object of its own, and all of them list the same fixes.
func TestARunWritesTheSameDocumentHoweverItIsShared(t *testing.T) {
	sets := map[string][]FixType{"every fix": everyFix}
	for _, fix := range everyFix {
		sets[string(fix)] = []FixType{fix}
	}
	for version, text := range sharingDocuments {
		for name, enabled := range sets {
			if len(enabled) == 1 && !appliesTo(enabled[0], version) {
				continue
			}
			t.Run(version+", "+name, func(t *testing.T) {
				run := func(shared bool, opts ...Option) (*FixResult, parser.ParseResult) {
					parsed := parseText(t, text)
					if shared {
						shareEqual(parsed.Document)
					}
					opts = append([]Option{WithParsed(parsed), WithEnabledFixes(enabled...), WithInferTypes(true)}, opts...)
					result, err := FixWithOptions(opts...)
					require.NoError(t, err)
					return result, parsed
				}
				apart, _ := run(false, WithMutableInput(true))
				require.Positive(t, apart.FixCount, "the document needs the fix")
				want := written(t, apart.Document)

				copied, given := run(true)
				assert.Equal(t, want, written(t, copied.Document), "a run on a copy")
				unfixed := parseText(t, text)
				assert.Equal(t, written(t, unfixed.Document), written(t, given.Document), "the caller's document")

				handed, _ := run(true, WithMutableInput(true))
				assert.Equal(t, want, written(t, handed.Document), "a run on the document itself")

				dry, _ := run(true, WithDryRun(true))
				assert.Equal(t, copied.Fixes, handed.Fixes)
				assert.Equal(t, copied.Fixes, dry.Fixes)
				assert.Equal(t, copied.FixCount, dry.FixCount)
				assert.LessOrEqual(t, copied.FixCount, apart.FixCount)
			})
		}
	}
}

// shareEqual is held to what it says: the document is written as it was, and
// holds one object where it held equal ones.
func TestShareEqualSharesWithoutChangingWhatIsWritten(t *testing.T) {
	for version, text := range sharingDocuments {
		t.Run(version, func(t *testing.T) {
			parsed := parseText(t, text)
			before := written(t, parsed.Document)
			shareEqual(parsed.Document)
			assert.Equal(t, before, written(t, parsed.Document))

			var paths parser.Paths
			switch doc := parsed.Document.(type) {
			case *parser.OAS2Document:
				paths = doc.Paths
				assert.Same(t, doc.Definitions["Page[Pet]"], doc.Definitions["List[Pet]"])
			case *parser.OAS3Document:
				paths = doc.Paths
				assert.Same(t, doc.Components.Schemas["Page[Pet]"], doc.Components.Schemas["List[Pet]"])
				assert.Same(t, doc.Webhooks["item"], paths["/d/{x}"])
			}
			assert.Same(t, paths["/a/{x}"].Get, paths["/b/{y}"].Get)
			assert.Same(t, paths["/a/{x}"].Get, paths["/f/{x}"].Get)
			assert.Same(t, paths["/d/{x}"], paths["/e/{x}/{y}"])
		})
	}
}

// everyMode runs a fix of a document built by build in each way a run can
// write, and hands check the document written to and the fixes listed, which
// have to be the same in all of them.
func everyMode(t *testing.T, build func() *parser.OAS3Document, fix FixType, check func(t *testing.T, fixed *parser.OAS3Document)) {
	t.Helper()
	var listed []Fix
	for _, mode := range []struct{ dry, mutable bool }{{false, false}, {false, true}, {true, false}, {true, true}} {
		doc := build()
		before := written(t, doc)
		result, err := FixWithOptions(WithParsed(parsedOAS3(doc)), WithEnabledFixes(fix), WithDryRun(mode.dry), WithMutableInput(mode.mutable))
		require.NoError(t, err)
		if listed == nil {
			listed = result.Fixes
			require.NotEmpty(t, listed)
		}
		assert.Equal(t, listed, result.Fixes, "dry run %t, mutable input %t", mode.dry, mode.mutable)
		if mode.dry {
			assert.Equal(t, before, written(t, doc), "a dry run writes nothing")
			continue
		}
		fixed, ok := result.Document.(*parser.OAS3Document)
		require.True(t, ok)
		assert.Equal(t, mode.mutable, fixed == doc)
		if !mode.mutable {
			assert.Equal(t, before, written(t, doc), "the caller's document")
		}
		check(t, fixed)
	}
}

func okResponses() *parser.Responses {
	return &parser.Responses{Codes: map[string]*parser.Response{"200": {Description: "d"}}}
}

func paramNames(op *parser.Operation) []string {
	names := make([]string, 0, len(op.Parameters))
	for _, param := range op.Parameters {
		names = append(names, param.Name)
	}
	return names
}

// A path parameter is right for one path template only. An operation two
// paths hold is given it where both templates name it, and otherwise each
// path gets an operation of its own, with the parameters its template names.
func TestAnOperationTwoPathsHoldGetsTheParametersOfEachPath(t *testing.T) {
	build := func() *parser.OAS3Document {
		op := &parser.Operation{Parameters: []*parser.Parameter{{Name: "q", In: "query"}}, Responses: okResponses()}
		declared := &parser.PathItem{Get: op, Parameters: []*parser.Parameter{{Name: "x", In: "path", Required: true}}}
		return &parser.OAS3Document{
			OpenAPI: "3.1.0", OASVersion: parser.OASVersion310, Info: &parser.Info{Title: "t", Version: "1"},
			Paths: parser.Paths{
				"/0/{x}":     declared,
				"/a/{x}":     {Get: op, Put: op},
				"/b/{y}":     {Get: op},
				"/c/{x}":     {Get: op},
				"/d/{x}/{y}": {Get: op},
				"/e":         {Get: op},
				"/f/{x}":     declared,
			},
			Webhooks: map[string]*parser.PathItem{"hook": {Post: op}},
		}
	}
	everyMode(t, build, FixTypeMissingPathParameter, func(t *testing.T, fixed *parser.OAS3Document) {
		want := map[string][]string{
			"/0/{x}": {"q"}, "/a/{x}": {"q", "x"}, "/b/{y}": {"q", "y"}, "/c/{x}": {"q", "x"},
			"/d/{x}/{y}": {"q", "x", "y"}, "/e": {"q"}, "/f/{x}": {"q"},
		}
		for path, names := range want {
			assert.Equal(t, names, paramNames(fixed.Paths[path].Get), path)
		}
		assert.Equal(t, []string{"q", "x"}, paramNames(fixed.Paths["/a/{x}"].Put))
		assert.Equal(t, []string{"q"}, paramNames(fixed.Webhooks["hook"].Post), "a webhook has no template")

		// What needs no parameter stays the one operation it was.
		assert.Same(t, fixed.Paths["/0/{x}"].Get, fixed.Paths["/e"].Get)
		assert.Same(t, fixed.Paths["/0/{x}"].Get, fixed.Webhooks["hook"].Post)
		assert.Same(t, fixed.Paths["/0/{x}"], fixed.Paths["/f/{x}"])
	})
}

// The first path to need a parameter for an operation nothing else holds
// before it writes into the operation, and a later path whose template names
// the same parameters holds that operation still: one fix, listed once.
func TestAnOperationPathsWithOneTemplateHoldIsFixedOnce(t *testing.T) {
	build := func() *parser.OAS3Document {
		op := &parser.Operation{Responses: okResponses()}
		return &parser.OAS3Document{
			OpenAPI: "3.0.3", OASVersion: parser.OASVersion303, Info: &parser.Info{Title: "t", Version: "1"},
			Paths: parser.Paths{"/a/{x}": {Get: op, Put: op}, "/b/{x}": {Get: op}, "/c/{x}/{y}": {Get: op}, "/d": {Get: op}},
		}
	}
	everyMode(t, build, FixTypeMissingPathParameter, func(t *testing.T, fixed *parser.OAS3Document) {
		assert.Equal(t, []string{"x"}, paramNames(fixed.Paths["/a/{x}"].Get))
		assert.Same(t, fixed.Paths["/a/{x}"].Get, fixed.Paths["/a/{x}"].Put)
		assert.Same(t, fixed.Paths["/a/{x}"].Get, fixed.Paths["/b/{x}"].Get)
		assert.Equal(t, []string{"x", "y"}, paramNames(fixed.Paths["/c/{x}/{y}"].Get))
		assert.Empty(t, fixed.Paths["/d"].Get.Parameters, "a path with no template")
	})

	// A path item only one path holds stays that path item, with an operation
	// of its own in it.
	doc := build()
	later := doc.Paths["/c/{x}/{y}"]
	_, err := FixWithOptions(WithParsed(parsedOAS3(doc)), WithEnabledFixes(FixTypeMissingPathParameter), WithMutableInput(true))
	require.NoError(t, err)
	assert.Same(t, later, doc.Paths["/c/{x}/{y}"])
	assert.NotSame(t, doc.Paths["/a/{x}"].Get, later.Get)

	doc = build()
	result, err := FixWithOptions(WithParsed(parsedOAS3(doc)), WithEnabledFixes(FixTypeMissingPathParameter))
	require.NoError(t, err)
	paths := make([]string, 0, len(result.Fixes))
	for _, fix := range result.Fixes {
		paths = append(paths, fix.Path)
	}
	assert.Equal(t, []string{"paths./a/{x}.get.parameters", "paths./c/{x}/{y}.get.parameters", "paths./c/{x}/{y}.get.parameters"}, paths)
}

// A path item two paths hold is one path item at both where neither needs a
// parameter the other does not, and otherwise the later path gets its own.
// One that a webhook, a reusable path item or a callback holds too is left as
// it was there.
func TestAPathItemHeldAtSeveralPlacesGetsTheParametersOfEachPath(t *testing.T) {
	build := func() *parser.OAS3Document {
		item := &parser.PathItem{
			Get:                  &parser.Operation{Responses: okResponses()},
			AdditionalOperations: map[string]*parser.Operation{"PURGE": {Responses: okResponses()}},
		}
		outside := &parser.PathItem{Post: &parser.Operation{Responses: okResponses()}}
		called := &parser.PathItem{Post: &parser.Operation{Responses: okResponses()}}
		outside.Post.Callbacks = map[string]*parser.Callback{"event": {"http://h": called}}
		// Path items that only callbacks hold beside a path: one in a callback
		// of an operation under paths, one in a callback of an operation that
		// is itself in a callback only, and one in a reusable callback.
		nested := &parser.PathItem{Post: &parser.Operation{Responses: okResponses()}}
		middle := &parser.PathItem{Post: &parser.Operation{Responses: okResponses(),
			Callbacks: map[string]*parser.Callback{"nested": {"http://n": nested}}}}
		direct := &parser.PathItem{Post: &parser.Operation{Responses: okResponses(),
			Callbacks: map[string]*parser.Callback{"middle": {"http://m": middle}}}}
		caller := &parser.PathItem{Post: &parser.Operation{Responses: okResponses(),
			Callbacks: map[string]*parser.Callback{"direct": {"http://d": direct}}}}
		reusable := &parser.PathItem{Post: &parser.Operation{Responses: okResponses()}}
		return &parser.OAS3Document{
			OpenAPI: "3.2.0", OASVersion: parser.OASVersion320, Info: &parser.Info{Title: "t", Version: "1"},
			Paths: parser.Paths{
				"/a/{x}": item, "/b/{x}": item, "/c/{y}": item,
				"/hook/{h}": outside, "/called/{c}": called,
				"/caller": caller, "/direct/{d}": direct, "/nested/{n}": nested, "/reusable/{r}": reusable,
			},
			Webhooks: map[string]*parser.PathItem{"hook": outside},
			Components: &parser.Components{
				PathItems: map[string]*parser.PathItem{"Hook": outside},
				Callbacks: map[string]*parser.Callback{"Reusable": {"http://r": reusable}},
			},
		}
	}
	everyMode(t, build, FixTypeMissingPathParameter, func(t *testing.T, fixed *parser.OAS3Document) {
		paths := fixed.Paths
		assert.Same(t, paths["/a/{x}"], paths["/b/{x}"])
		assert.NotSame(t, paths["/a/{x}"], paths["/c/{y}"])
		assert.Equal(t, []string{"x"}, paramNames(paths["/a/{x}"].Get))
		assert.Equal(t, []string{"x"}, paramNames(paths["/a/{x}"].AdditionalOperations["PURGE"]))
		assert.Equal(t, []string{"y"}, paramNames(paths["/c/{y}"].Get))
		assert.Equal(t, []string{"y"}, paramNames(paths["/c/{y}"].AdditionalOperations["PURGE"]))

		assert.Equal(t, []string{"h"}, paramNames(paths["/hook/{h}"].Post))
		assert.Empty(t, fixed.Webhooks["hook"].Post.Parameters)
		assert.Same(t, fixed.Webhooks["hook"], fixed.Components.PathItems["Hook"])
		assert.Equal(t, []string{"c"}, paramNames(paths["/called/{c}"].Post))
		called := (*paths["/hook/{h}"].Post.Callbacks["event"])["http://h"]
		assert.Empty(t, called.Post.Parameters)
		assert.Same(t, called, (*fixed.Webhooks["hook"].Post.Callbacks["event"])["http://h"])

		assert.Equal(t, []string{"d"}, paramNames(paths["/direct/{d}"].Post))
		assert.Equal(t, []string{"n"}, paramNames(paths["/nested/{n}"].Post))
		assert.Equal(t, []string{"r"}, paramNames(paths["/reusable/{r}"].Post))
		direct := (*paths["/caller"].Post.Callbacks["direct"])["http://d"]
		assert.Empty(t, direct.Post.Parameters)
		middle := (*direct.Post.Callbacks["middle"])["http://m"]
		assert.Empty(t, (*middle.Post.Callbacks["nested"])["http://n"].Post.Parameters)
		assert.Empty(t, (*fixed.Components.Callbacks["Reusable"])["http://r"].Post.Parameters)
	})
}

// Two operations can hold one list of parameters, and a list can have room
// after its last entry. A parameter written into that room would be the other
// operation's next one too.
func TestAParameterIsNotWrittenIntoAListAnotherOperationHolds(t *testing.T) {
	build := func() *parser.OAS3Document {
		list := make([]*parser.Parameter, 1, 8)
		list[0] = &parser.Parameter{Name: "q", In: "query"}
		return &parser.OAS3Document{
			OpenAPI: "3.0.3", OASVersion: parser.OASVersion303, Info: &parser.Info{Title: "t", Version: "1"},
			Paths: parser.Paths{
				"/a/{x}": {Get: &parser.Operation{Parameters: list, Responses: okResponses()}},
				"/b/{y}": {Get: &parser.Operation{Parameters: list, Responses: okResponses()}},
			},
		}
	}
	everyMode(t, build, FixTypeMissingPathParameter, func(t *testing.T, fixed *parser.OAS3Document) {
		assert.Equal(t, []string{"q", "x"}, paramNames(fixed.Paths["/a/{x}"].Get))
		assert.Equal(t, []string{"q", "y"}, paramNames(fixed.Paths["/b/{y}"].Get))
	})
}

// With references resolved a parse gives the places a reference was written
// at one list in objects of their own (an enum, here). A run on a copy fixes
// each object, as a run on a copy that shares nothing does.
func TestARunOnAParseWithResolvedReferencesFixesEveryPlace(t *testing.T) {
	for version, text := range dryRunDocuments {
		t.Run(version, func(t *testing.T) {
			parse := func() parser.ParseResult {
				parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(text)), parser.WithResolveRefs(true))
				require.NoError(t, err)
				return *parsed
			}
			apart := parse()
			switch doc := apart.Document.(type) {
			case *parser.OAS2Document:
				apart.Document = doc.DeepCopy()
			case *parser.OAS3Document:
				apart.Document = doc.DeepCopy()
			}
			want, err := FixWithOptions(WithParsed(apart), WithEnabledFixes(everyFix...), WithMutableInput(true))
			require.NoError(t, err)
			require.Positive(t, want.FixCount)

			got, err := FixWithOptions(WithParsed(parse()), WithEnabledFixes(everyFix...))
			require.NoError(t, err)
			assert.Equal(t, written(t, want.Document), written(t, got.Document))
			assert.Equal(t, want.Fixes, got.Fixes)
		})
	}
}

// sharedMaps are documents that use one map at two places, each with the fix
// that adds, removes or renames an entry of one of them.
var sharedMaps = map[string]struct {
	fix   FixType
	build func() *parser.OAS3Document
}{
	"the schemas as the properties of a schema, renamed": {FixTypeRenamedGenericSchema, func() *parser.OAS3Document {
		return schemasAsProperties(map[string]*parser.Schema{"Page[Pet]": {Type: "string"}})
	}},
	"the schemas as the properties of a schema, pruned": {FixTypePrunedUnusedSchema, func() *parser.OAS3Document {
		return schemasAsProperties(map[string]*parser.Schema{"id": {Type: "string"}})
	}},
	"the schemas as the properties of a schema, stubbed": {FixTypeStubMissingRef, func() *parser.OAS3Document {
		return schemasAsProperties(map[string]*parser.Schema{"id": {Ref: "#/components/schemas/Gone"}})
	}},
	"the responses as those of an operation": {FixTypeStubMissingRef, func() *parser.OAS3Document {
		doc := schemasAsProperties(nil)
		responses := map[string]*parser.Response{"200": {Ref: "#/components/responses/Gone"}}
		doc.Components.Responses = responses
		doc.Paths["/a"].Get.Responses.Codes = responses
		return doc
	}},
	"the headers as those of a response": {FixTypeStubMissingRef, func() *parser.OAS3Document {
		doc := schemasAsProperties(nil)
		headers := map[string]*parser.Header{"X-Rate": {Ref: "#/components/headers/Gone"}}
		doc.Components.Headers = headers
		doc.Paths["/a"].Get.Responses.Codes["200"].Headers = headers
		return doc
	}},
	"the reusable path items as the webhooks": {FixTypeStubMissingRef, func() *parser.OAS3Document {
		doc := schemasAsProperties(nil)
		items := map[string]*parser.PathItem{"hook": {Ref: "#/components/pathItems/Gone"}}
		doc.Components.PathItems, doc.Webhooks = items, items
		return doc
	}},
	"the paths as the webhooks": {FixTypePrunedEmptyPath, func() *parser.OAS3Document {
		doc := schemasAsProperties(nil)
		doc.Paths["/empty"] = &parser.PathItem{}
		doc.Webhooks = doc.Paths
		return doc
	}},
	"the paths as a callback": {FixTypePrunedEmptyPath, func() *parser.OAS3Document {
		doc := schemasAsProperties(nil)
		doc.Paths["/empty"] = &parser.PathItem{}
		callback := parser.Callback(doc.Paths)
		doc.Components.Callbacks = map[string]*parser.Callback{"Paths": &callback}
		return doc
	}},
}

// schemasAsProperties is a document whose reusable schemas are also the
// properties of the schema of its one response.
func schemasAsProperties(schemas map[string]*parser.Schema) *parser.OAS3Document {
	responses := okResponses()
	responses.Codes["200"].Content = map[string]*parser.MediaType{"application/json": {
		Schema: &parser.Schema{Type: "object", Properties: schemas},
	}}
	return &parser.OAS3Document{
		OpenAPI: "3.1.0", OASVersion: parser.OASVersion310, Info: &parser.Info{Title: "t", Version: "1"},
		Paths:      parser.Paths{"/a": {Get: &parser.Operation{Responses: responses}}},
		Components: &parser.Components{Schemas: schemas},
	}
}

// writesAsApart holds every way of running a fix to the document a run writes
// when every place of the document has an object of its own.
func writesAsApart(t *testing.T, build func() *parser.OAS3Document, fix FixType) {
	t.Helper()
	apart, err := FixWithOptions(WithParsed(parsedOAS3(build().DeepCopy())), WithEnabledFixes(fix), WithMutableInput(true))
	require.NoError(t, err)
	require.Positive(t, apart.FixCount, "the document needs the fix")
	want := written(t, apart.Document)

	everyMode(t, build, fix, func(t *testing.T, fixed *parser.OAS3Document) {
		assert.Equal(t, want, written(t, fixed))
	})
}

// A fix that adds, removes or renames an entry of a field of the document
// means that field, and not another place that holds the same map.
func TestAFixOfAFieldLeavesAnotherPlaceThatHoldsItsMap(t *testing.T) {
	for name, c := range sharedMaps {
		t.Run(name, func(t *testing.T) {
			writesAsApart(t, c.build, c.fix)
		})
	}
}

// A discriminator two schemas hold, or a mapping two discriminators hold, is
// rewritten once. Read again, the new name of one schema is the decoded
// spelling of the old name of another.
func TestADiscriminatorHeldAtTwoPlacesIsRenamedOnce(t *testing.T) {
	for name, whole := range map[string]bool{"one discriminator": true, "one mapping": false} {
		t.Run(name, func(t *testing.T) {
			build := func() *parser.OAS3Document {
				mapping := map[string]string{"a": "#/components/schemas/Pet@A"}
				first := &parser.Discriminator{PropertyName: "kind", Mapping: mapping, DefaultMapping: "#/components/schemas/Pet@A"}
				second := first
				if !whole {
					second = &parser.Discriminator{PropertyName: "kind", Mapping: mapping}
				}
				doc := schemasAsProperties(map[string]*parser.Schema{"Pet@A": {Type: "string"}, "Pet%5FA": {Type: "integer"}})
				doc.Components.Schemas["One"] = &parser.Schema{Discriminator: first}
				doc.Components.Schemas["Two"] = &parser.Schema{Discriminator: second}
				// The scopes of a security scheme are a map of the same type,
				// and are no references.
				doc.Components.SecuritySchemes = map[string]*parser.SecurityScheme{"oauth": {
					Type:  "oauth2",
					Flows: &parser.OAuthFlows{Implicit: &parser.OAuthFlow{AuthorizationURL: "https://h/auth", Scopes: mapping}},
				}}
				return doc
			}
			writesAsApart(t, build, FixTypeRenamedGenericSchema)
			everyMode(t, build, FixTypeRenamedGenericSchema, func(t *testing.T, fixed *parser.OAS3Document) {
				for _, holder := range []string{"One", "Two"} {
					assert.Equal(t, "#/components/schemas/Pet_A", fixed.Components.Schemas[holder].Discriminator.Mapping["a"], holder)
				}
				assert.Equal(t, "#/components/schemas/Pet_A", fixed.Components.Schemas["One"].Discriminator.DefaultMapping)
				scopes := fixed.Components.SecuritySchemes["oauth"].Flows.Implicit.Scopes
				assert.Equal(t, map[string]string{"a": "#/components/schemas/Pet@A"}, scopes)
			})
		})
	}
}

// The callbacks that many paths lead to are read once: read again for each
// path, they cost the paths times the entries of the callbacks.
func TestCallbacksManyPathsShareAreReadOnce(t *testing.T) {
	const size = 30_000
	entries := make(parser.Callback, size)
	for i := range size {
		entries[fmt.Sprintf("http://h/%d", i)] = &parser.PathItem{}
	}
	callbacks := map[string]*parser.Callback{"event": &entries}
	operation := &parser.Operation{Responses: okResponses(), Callbacks: callbacks}
	item := &parser.PathItem{Get: operation, Post: &parser.Operation{Responses: okResponses(), Callbacks: callbacks}}

	for name, at := range map[string]func() *parser.PathItem{
		"a path item":  func() *parser.PathItem { return item },
		"an operation": func() *parser.PathItem { return &parser.PathItem{Get: operation} },
		"a map of callbacks": func() *parser.PathItem {
			return &parser.PathItem{Get: &parser.Operation{Responses: okResponses(), Callbacks: callbacks}}
		},
		"a callback": func() *parser.PathItem {
			return &parser.PathItem{Get: &parser.Operation{Responses: okResponses(), Callbacks: map[string]*parser.Callback{"event": &entries}}}
		},
	} {
		t.Run(name, func(t *testing.T) {
			paths := make(parser.Paths, size)
			for i := range size {
				paths[fmt.Sprintf("/p%d/{id}", i)] = at()
			}
			places := operationPlaces{walk: pathItemsOAS3(&parser.OAS3Document{OASVersion: parser.OASVersion320, Paths: paths})}
			done := make(chan struct{})
			go func() {
				defer close(done)
				places.readDocument()
			}()
			select {
			case <-done:
			case <-time.After(5 * time.Second):
				require.Fail(t, "the callbacks are read for each path")
			}
			assert.Len(t, places.elsewhereItems, size)
		})
	}
}
