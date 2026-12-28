package joiner

import (
	"encoding/json"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"unsafe"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/erraggy/oastools/internal/refpositiontest"
	"github.com/erraggy/oastools/parser"
)

func TestFoldedRef(t *testing.T) {
	renames := map[string]string{
		"/pets":      "/v1/pets",
		"/pets/{id}": "/v1/pets/{id}",
		"/pets/get":  "/v1/pets/get",
		"/a~b":       "/v1/a~b",
		"/100%":      "/v1/100%",
		"/a%20b":     "/v1/a%20b",
		"/x y":       "/v1/x y",
	}
	paths := parser.Paths{"/other": nil, "/x%20y": nil}
	for key := range renames {
		paths[key] = nil
	}
	tests := []struct {
		name string
		ref  string
		want string
	}{
		{name: "a path item", ref: "#/paths/~1pets", want: "#/paths/~1v1~1pets"},
		{name: "deeper than the item", ref: "#/paths/~1pets/get/responses/200", want: "#/paths/~1v1~1pets/get/responses/200"},
		{name: "a template", ref: "#/paths/~1pets~1{id}/get", want: "#/paths/~1v1~1pets~1{id}/get"},
		{name: "a percent-encoded token", ref: "#/paths/~1pets~1%7Bid%7D/get", want: "#/paths/~1v1~1pets~1{id}/get"},
		{name: "a tilde in the key", ref: "#/paths/~1a~0b", want: "#/paths/~1v1~1a~0b"},
		{name: "a key that decoding would change is read as written", ref: "#/paths/~1100%", want: "#/paths/~1v1~1100%"},
		{name: "a key holding an escape is read as written first", ref: "#/paths/~1a%20b", want: "#/paths/~1v1~1a%20b"},
		{name: "a percent-encoded pointer", ref: "#%2Fpaths%2F~1pets%2Fget", want: "#/paths/~1v1~1pets/get"},
		{name: "an encoded separator after the prefix", ref: "#/paths/~1pets%2Fget", want: "#/paths/~1v1~1pets/get"},
		{name: "a written separator inside the key", ref: "#/paths/~1pets~1get", want: "#/paths/~1v1~1pets~1get"},
		{name: "an escape that cannot be decoded", ref: "#/paths/~1nothing%zz"},
		{name: "an encoded separator and an encoded key", ref: "#/paths/~1pets~1%7Bid%7D%2Fget", want: "#/paths/~1v1~1pets~1{id}/get"},
		{name: "decoded as a whole, it names the folded key and not the kept one", ref: "#/paths/~1x%20y%2Fget", want: "#/paths/~1v1~1x y/get"},
		{name: "a key that kept its name", ref: "#/paths/~1other"},
		{name: "a key found only once decoded", ref: "#/paths/~1x%20y~1z"},
		{name: "a kept key that decodes to a folded one", ref: "#/paths/~1x%20y/get"},
		{name: "a folded key beside a kept one that decodes to it", ref: "#/paths/~1x y/get", want: "#/paths/~1v1~1x y/get"},
		{name: "a pointer decoded as a whole is not decoded again", ref: "#%2Fpaths%2F~1100%2525"},
		{name: "a trailing slash", ref: "#/paths/~1pets/", want: "#/paths/~1v1~1pets/"},
		{name: "a longer key", ref: "#/paths/~1pets~1all"},
		{name: "a component", ref: "#/components/schemas/Pet"},
		{name: "the whole Paths Object", ref: "#/paths"},
		{name: "another document", ref: "other.yaml#/paths/~1pets"},
		{name: "a url", ref: "https://example.com/api.yaml#/paths/~1pets"},
		{name: "an escaped hash is a file name", ref: "%23/paths/~1pets"},
		{name: "a bad escape", ref: "#%2Fpaths%2F~1pets%ZZ"},
		{name: "empty"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := foldedRef(tt.ref, paths, renames)
			assert.Equal(t, tt.want != "", ok)
			assert.Equal(t, tt.want, got)
		})
	}
}

// walkedRefs returns every reference a walk of doc reaches.
func walkedRefs(doc any) []string {
	var refs []string
	walkRefs(doc, func(ref *string) bool {
		refs = append(refs, *ref)
		return true
	})
	return refs
}

// The walk reaches a $ref wherever the document writes one: the count is taken
// from the JSON the document marshals to, which shares no traversal with it.
func TestWalkRefsReachesEveryWrittenRef(t *testing.T) {
	doc, names := refpositiontest.Document(func(position string) string { return position })
	require.NotEmpty(t, names)
	doc.Components.Links = map[string]*parser.Link{"L": {OperationRef: "#/paths/~1a/get"}, "M": {Ref: "#/components/links/L"}}
	doc.Components.Examples = map[string]*parser.Example{"E": {Ref: "#/components/examples/F"}}
	doc.Components.SecuritySchemes = map[string]*parser.SecurityScheme{"S": {Ref: "#/components/securitySchemes/T"}}
	doc.Components.CallbackRefs = map[string]*parser.Reference{"ByRef": {Ref: "#/components/callbacks/D"}}
	doc.Paths["/ref"] = &parser.PathItem{Ref: "#/paths/~1a"}
	doc.Components.Schemas["Tuple"] = &parser.Schema{
		Items:                []*parser.Schema{{Ref: "#/components/schemas/TupleItem"}},
		AdditionalProperties: &parser.Schema{Ref: "#/components/schemas/Additional"},
		AdditionalItems:      true,
		Default:              map[string]any{"$ref": "data, not a reference"},
		Extra:                map[string]any{"x-ref": map[string]any{"$ref": "#/paths/~1a"}},
	}

	out, err := json.Marshal(doc)
	require.NoError(t, err)
	written := strings.Count(string(out), `"$ref":`) + strings.Count(string(out), `"operationRef":`)
	const inData = 2 // the default and the extension above

	refs := walkedRefs(doc)
	assert.Len(t, refs, written-inData)
	assert.NotContains(t, refs, "data, not a reference")
	assert.Contains(t, refs, "#/paths/~1a/get")
}

func TestWalkRefsOAS2(t *testing.T) {
	doc := &parser.OAS2Document{
		Paths: parser.Paths{"/a": {
			Ref:        "#/paths/~1b",
			Parameters: []*parser.Parameter{{Ref: "#/parameters/P"}},
			Get: &parser.Operation{Responses: &parser.Responses{
				Default: &parser.Response{Ref: "#/responses/R"},
				Codes:   map[string]*parser.Response{"200": {Schema: &parser.Schema{Ref: "#/definitions/D"}}},
			}},
		}},
		Definitions: map[string]*parser.Schema{"D": {Properties: map[string]*parser.Schema{"p": {Ref: "#/definitions/E"}}}},
		Parameters:  map[string]*parser.Parameter{"P": {Schema: &parser.Schema{Ref: "#/definitions/F"}}},
		Responses:   map[string]*parser.Response{"R": {Schema: &parser.Schema{Ref: "#/definitions/G"}}},
	}
	assert.ElementsMatch(t, []string{
		"#/paths/~1b", "#/parameters/P", "#/responses/R", "#/definitions/D", "#/definitions/E", "#/definitions/F", "#/definitions/G",
	}, walkedRefs(doc))
}

// An object reached twice, or through itself, is visited once: a second visit
// would fold a reference that was already folded.
func TestWalkRefsVisitsASharedObjectOnce(t *testing.T) {
	shared := &parser.Schema{Ref: "#/paths/~1a/get/responses/200/schema"}
	loop := &parser.Schema{Ref: "#/paths/~1a"}
	loop.Not = loop
	doc := &parser.OAS3Document{Components: &parser.Components{Schemas: map[string]*parser.Schema{
		"A": shared, "B": shared, "Loop": loop,
	}}}

	assert.Len(t, walkedRefs(doc), 2)

	followFoldedPaths(doc, parser.Paths{"/a": nil}, map[string]string{"/a": "/a/a"}, nil)
	assert.Equal(t, "#/paths/~1a~1a/get/responses/200/schema", shared.Ref)
	assert.Equal(t, "#/paths/~1a~1a", loop.Ref)
}

// setDetectLimits lowers detectBudget and detectDepth for one test.
func setDetectLimits(t *testing.T, budget, depth int) {
	t.Helper()
	savedBudget, savedDepth := detectBudget, detectDepth
	detectBudget, detectDepth = budget, depth
	t.Cleanup(func() { detectBudget, detectDepth = savedBudget, savedDepth })
}

// setDetectBudget lowers detectBudget for one test.
func setDetectBudget(t *testing.T, budget int) {
	t.Helper()
	setDetectLimits(t, budget, detectDepth)
}

// A walk that only detects ends on a cycle, and still reaches what lies after
// it. Properties is walked before Not, so the folded reference is reached only
// once the walk has come back out of the loop. A short loop is ended by the
// walk seeing its first object again. A loop longer than a limit is ended by
// that limit, from which the walk remembers, so it goes round once more at
// most.
func TestNamesFoldedPathEndsOnACycle(t *testing.T) {
	tests := []struct {
		name          string
		length        int
		budget, depth int
		maxVisits     int
	}{
		{name: "the object is seen again", length: 1, budget: 1 << 18, depth: 1 << 12, maxVisits: 3},
		{name: "the budget is spent", length: 16, budget: 8, depth: 1 << 12, maxVisits: 8 + 16 + 1},
		{name: "the depth is reached", length: 16, budget: 1 << 18, depth: 8, maxVisits: 8 + 16 + 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			setDetectLimits(t, tt.budget, tt.depth)
			loop := make([]*parser.Schema, tt.length)
			for i := range loop {
				loop[i] = &parser.Schema{Ref: "#/components/schemas/Loop"}
			}
			for i, schema := range loop {
				schema.Properties = map[string]*parser.Schema{"next": loop[(i+1)%len(loop)]}
			}
			loop[0].Not = &parser.Schema{Ref: "#/paths/~1a/get"}
			doc := &parser.OAS3Document{Components: &parser.Components{Schemas: map[string]*parser.Schema{"Loop": loop[0]}}}

			visits := 0
			detectRefs(doc, func(*string) bool {
				visits++
				return true
			})
			// Each object gone into visits its $ref.
			assert.Greater(t, visits, tt.length, "the walk went into the loop's first object twice")
			assert.LessOrEqual(t, visits, tt.maxVisits, "the walk is bounded")

			assert.True(t, namesFoldedPath(doc, parser.Paths{"/a": nil}, map[string]string{"/a": "/v1/a"}))
			assert.False(t, namesFoldedPath(doc, parser.Paths{"/a": nil}, map[string]string{"/b": "/v1/b"}))
		})
	}
}

// An object reached twice gives a walk that only detects the same answer as
// one that visits it once.
func TestNamesFoldedPathWithASharedObject(t *testing.T) {
	tests := []struct {
		name string
		ref  string
		want bool
	}{
		{name: "a shared reference to a folded path", ref: "#/paths/~1a/get", want: true},
		{name: "a shared reference to a kept path", ref: "#/paths/~1b/get"},
		{name: "a shared reference to a component", ref: "#/components/schemas/C"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			setDetectBudget(t, 1)
			shared := &parser.Schema{Ref: tt.ref}
			doc := &parser.OAS3Document{Components: &parser.Components{Schemas: map[string]*parser.Schema{
				"A": shared, "B": shared, "C": {Items: shared, Not: shared},
			}}}
			got := namesFoldedPath(doc, parser.Paths{"/a": nil, "/b": nil}, map[string]string{"/a": "/v1/a"})
			assert.Equal(t, tt.want, got)
		})
	}
}

// The walks that change or count references visit a shared object once, whatever
// the budget of a walk that only detects. With no budget that walk remembers
// every object from the root, so the case that holds the exact walks apart from
// it is one within its budget: a detecting walk goes into an object a second
// time when its probe first sees the repeat, so two entries of one list naming
// the same schema have it visited twice.
func TestExactWalksIgnoreTheDetectBudget(t *testing.T) {
	t.Run("no budget", func(t *testing.T) {
		setDetectBudget(t, 0)
		shared := &parser.Schema{Ref: "other.yaml#/components/schemas/Pet"}
		doc := &parser.OAS3Document{Components: &parser.Components{Schemas: map[string]*parser.Schema{
			"A": shared, "B": shared, "C": {Items: shared, Not: shared},
		}}}
		assert.Len(t, walkedRefs(doc), 1)
		example, count := relativeRefs(doc)
		assert.Equal(t, 1, count)
		assert.Equal(t, "other.yaml#/components/schemas/Pet", example)

		folded := &parser.Schema{Ref: "#/paths/~1a"}
		doc = &parser.OAS3Document{Components: &parser.Components{Schemas: map[string]*parser.Schema{"A": folded, "B": folded}}}
		// /a folds to /a/a, which is also a key the document wrote: folding twice
		// would land on /a/a/a.
		followFoldedPaths(doc, parser.Paths{"/a": nil, "/a/a": nil}, map[string]string{"/a": "/a/a", "/a/a": "/a/a/a"}, nil)
		assert.Equal(t, "#/paths/~1a~1a", folded.Ref)
	})

	t.Run("a repeat within the budget", func(t *testing.T) {
		setDetectBudget(t, 64)
		twice := func(schema *parser.Schema) *parser.OAS3Document {
			return &parser.OAS3Document{Components: &parser.Components{Schemas: map[string]*parser.Schema{
				"A": {AllOf: []*parser.Schema{schema, schema}},
			}}}
		}
		shared := &parser.Schema{Ref: "other.yaml#/components/schemas/Pet"}
		detected := 0
		detectRefs(twice(shared), func(*string) bool {
			detected++
			return true
		})
		require.Equal(t, 2, detected, "a detecting walk visits the repeated schema twice")

		assert.Len(t, walkedRefs(twice(shared)), 1)
		_, count := relativeRefs(twice(shared))
		assert.Equal(t, 1, count)

		folded := &parser.Schema{Ref: "#/paths/~1a"}
		followFoldedPaths(twice(folded), parser.Paths{"/a": nil, "/a/a": nil}, map[string]string{"/a": "/a/a", "/a/a": "/a/a/a"}, nil)
		assert.Equal(t, "#/paths/~1a~1a", folded.Ref)
	})
}

// A visit that ends the walk is the last one, whether the references left are
// in the same map, the same list, or a later field of a struct holding the one
// that ended it. No parser type has a reference field after a field holding
// objects, so the last case is a type of its own.
func TestWalkRefsStopsWhenTold(t *testing.T) {
	type refAfterObjects struct {
		Schemas []*parser.Schema
		Ref     string
	}
	tests := []struct {
		name string
		doc  any
	}{
		{
			name: "a map",
			doc: &parser.OAS3Document{Components: &parser.Components{Schemas: map[string]*parser.Schema{
				"A": {Ref: "#/a"}, "B": {Ref: "#/b"}, "C": {Ref: "#/c"},
			}}},
		},
		{
			name: "a list",
			doc:  &parser.Schema{AllOf: []*parser.Schema{{Ref: "#/a"}, {Ref: "#/b"}, {Ref: "#/c"}}},
		},
		{
			name: "a struct field after the objects",
			doc:  &refAfterObjects{Schemas: []*parser.Schema{{Ref: "#/a"}}, Ref: "#/b"},
		},
	}
	walks := []struct {
		name string
		walk func(any, func(*string) bool)
	}{{"walkRefs", walkRefs}, {"detectRefs", detectRefs}}
	for _, tt := range tests {
		for _, w := range walks {
			t.Run(tt.name+"/"+w.name, func(t *testing.T) {
				visits := 0
				w.walk(tt.doc, func(*string) bool {
					visits++
					return false
				})
				assert.Equal(t, 1, visits)
			})
		}
	}
}

// Every field a document type writes as $ref or operationRef is one the walk
// treats as a reference, so a new one is not missed for having another name.
func TestWalkRefsKnowsEveryReferenceField(t *testing.T) {
	seen := map[reflect.Type]bool{}
	var check func(typ reflect.Type)
	check = func(typ reflect.Type) {
		for typ.Kind() == reflect.Pointer || typ.Kind() == reflect.Slice || typ.Kind() == reflect.Map {
			typ = typ.Elem()
		}
		if typ.Kind() != reflect.Struct || seen[typ] {
			return
		}
		seen[typ] = true

		known := map[int]bool{}
		for _, field := range refFieldsOf(typ) {
			known[field.index] = field.ref
		}
		for i := range typ.NumField() {
			field := typ.Field(i)
			name, _, _ := strings.Cut(field.Tag.Get("json"), ",")
			if name == "$ref" || name == "operationRef" {
				assert.True(t, known[i], "%s.%s is written as %s", typ.Name(), field.Name, name)
			}
			if field.IsExported() {
				check(field.Type)
			}
		}
	}
	check(reflect.TypeFor[parser.OAS3Document]())
	check(reflect.TypeFor[parser.OAS2Document]())
	require.True(t, seen[reflect.TypeFor[parser.Link]()], "the check reached the types that hold references")
	require.True(t, seen[reflect.TypeFor[parser.Schema]()])
}

func TestHoldsObjects(t *testing.T) {
	tests := []struct {
		name string
		typ  reflect.Type
		want bool
	}{
		{name: "a pointer", typ: reflect.TypeFor[*parser.Schema](), want: true},
		{name: "a struct", typ: reflect.TypeFor[parser.Discriminator](), want: true},
		{name: "a schema or a boolean", typ: reflect.TypeFor[any](), want: true},
		{name: "a list of pointers", typ: reflect.TypeFor[[]*parser.Schema](), want: true},
		{name: "a map of pointers", typ: reflect.TypeFor[map[string]*parser.Schema](), want: true},
		{name: "a list of structs", typ: reflect.TypeFor[[]parser.Discriminator](), want: true},
		{name: "a map of maps", typ: reflect.TypeFor[map[string]map[string]*parser.PathItem](), want: true},
		{name: "a map of lists", typ: reflect.TypeFor[map[string][]*parser.Schema](), want: true},
		{name: "a map of structs, which cannot be changed in place", typ: reflect.TypeFor[map[string]parser.ServerVariable]()},
		{name: "a map of any value", typ: reflect.TypeFor[map[string]any]()},
		{name: "a list of any value", typ: reflect.TypeFor[[]any]()},
		{name: "a list of strings", typ: reflect.TypeFor[[]string]()},
		{name: "a string", typ: reflect.TypeFor[string]()},
		{name: "a number", typ: reflect.TypeFor[*float64](), want: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, holdsObjects(tt.typ))
		})
	}
}

// A list of values held where a schema may be is data, however it is nested.
func TestWalkRefsLeavesDataAlone(t *testing.T) {
	type holder struct {
		Ref string
	}
	doc := &parser.OAS3Document{Components: &parser.Components{Schemas: map[string]*parser.Schema{
		"A": {Items: []any{&holder{Ref: "#/paths/~1a"}}, Ref: "#/components/schemas/B"},
	}}}
	assert.Equal(t, []string{"#/components/schemas/B"}, walkedRefs(doc))
}

// A field the package cannot read is not walked.
func TestRefFieldsSkipWhatCannotBeRead(t *testing.T) {
	type holder struct {
		Ref    string
		hidden *parser.PathItem
		Item   *parser.PathItem
	}
	typ := reflect.TypeFor[holder]()
	fields := refFieldsOf(typ)
	assert.Equal(t, []refField{
		{index: 0, ref: true, kind: reflect.String, offset: typ.Field(0).Offset},
		{index: 2, kind: reflect.Pointer, offset: typ.Field(2).Offset},
	}, fields)
	assert.Nil(t, holder{}.hidden)
}

// unsetAt reads a field in place as reflect reads it: unset only when reflect
// finds it nil or empty, and an empty list it cannot tell from its first word
// is left to the caller.
func TestUnsetAt(t *testing.T) {
	type fields struct {
		Pointer   *parser.Schema
		Map       map[string]*parser.Schema
		Slice     []*parser.Schema
		Interface any
		String    string
		Struct    parser.Discriminator
	}
	tests := []struct {
		name  string
		value fields
		unset []string
	}{
		{
			name:  "every field unset",
			unset: []string{"Pointer", "Map", "Slice", "Interface", "String"},
		},
		{
			name: "every field set",
			value: fields{
				Pointer: &parser.Schema{}, Map: map[string]*parser.Schema{"a": nil}, Slice: []*parser.Schema{nil},
				Interface: false, String: "x", Struct: parser.Discriminator{PropertyName: "kind"},
			},
		},
		{
			name:  "an empty map and an empty list that are not nil",
			value: fields{Map: map[string]*parser.Schema{}, Slice: []*parser.Schema{}},
			unset: []string{"Pointer", "Interface", "String"},
		},
		{
			name:  "an interface holding a nil pointer",
			value: fields{Interface: (*parser.Schema)(nil)},
			unset: []string{"Pointer", "Map", "Slice", "String"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			v := reflect.ValueOf(&tt.value).Elem()
			base := v.Addr().UnsafePointer()
			typ := v.Type()
			var unset []string
			for i := range typ.NumField() {
				field := typ.Field(i)
				if unsetAt(unsafe.Add(base, field.Offset), field.Type.Kind()) {
					unset = append(unset, field.Name)
					assert.True(t, v.Field(i).IsZero(), "%s is reported unset but reflect finds it set", field.Name)
				}
			}
			assert.Equal(t, tt.unset, unset)
		})
	}
}

// A struct reached by value, which cannot be read in place, has its fields
// read through reflect, and the references it points to are found all the
// same.
func TestWalkRefsOfAStructByValue(t *testing.T) {
	schema := parser.Schema{
		Ref:        "#/components/schemas/A",
		Properties: map[string]*parser.Schema{"p": {Ref: "#/components/schemas/B"}},
		Items:      &parser.Schema{Ref: "#/components/schemas/C"},
	}
	assert.Subset(t, walkedRefs(schema), []string{"#/components/schemas/B", "#/components/schemas/C"})
}

// A default, an example or a constant is data whatever Go type holds it, so a
// reference inside one is left alone.
func TestWalkRefsLeavesTypedDataAlone(t *testing.T) {
	data := func() *parser.Schema { return &parser.Schema{Ref: "#/paths/~1pets"} }
	schema := &parser.Schema{
		Default: data(), Example: data(), Const: data(),
		Items: &parser.Schema{Ref: "#/components/schemas/Item"},
	}
	var seen []string
	walkRefs(schema, func(ref *string) bool {
		seen = append(seen, *ref)
		return true
	})
	assert.Equal(t, []string{"#/components/schemas/Item"}, seen)
}

// Every field of any value in a document object is known as data or as one
// that takes a schema, so a new one is classified before the walk meets it.
func TestEveryFieldOfAnyValueIsClassified(t *testing.T) {
	data := map[string]bool{
		"Default": true, "Example": true, "Const": true, "Type": true, "Value": true,
		"ExclusiveMinimum": true, "ExclusiveMaximum": true, "DataValue": true, "RequestBody": true,
	}
	seen := map[reflect.Type]bool{}
	var visit func(t reflect.Type)
	visit = func(typ reflect.Type) {
		switch typ.Kind() {
		case reflect.Pointer, reflect.Slice, reflect.Array, reflect.Map:
			visit(typ.Elem())
		case reflect.Struct:
			if seen[typ] {
				return
			}
			seen[typ] = true
			for i := range typ.NumField() {
				field := typ.Field(i)
				if !field.IsExported() {
					continue
				}
				if field.Type.Kind() == reflect.Interface {
					assert.True(t, data[field.Name] != schemaOrBoolFields[field.Name],
						"%s.%s holds any value: name it as data here, or in schemaOrBoolFields if it takes a schema", typ.Name(), field.Name)
					continue
				}
				visit(field.Type)
			}
		}
	}
	visit(reflect.TypeFor[parser.OAS3Document]())
	visit(reflect.TypeFor[parser.OAS2Document]())
}

// wideDocument holds count schemas, each two objects deep and none shared.
func wideDocument(count int) *parser.OAS3Document {
	schemas := make(map[string]*parser.Schema, count)
	for i := range count {
		schemas["S"+strconv.Itoa(i)] = &parser.Schema{Items: &parser.Schema{Ref: "#/components/schemas/S0"}}
	}
	return &parser.OAS3Document{Components: &parser.Components{Schemas: schemas}}
}

// A document that is a tree is searched for a folded reference without
// remembering its objects, which a walk that visits each once has to.
func TestNamesFoldedPathRemembersNothingOfATree(t *testing.T) {
	doc := wideDocument(512)
	paths, renames := parser.Paths{"/a": nil}, map[string]string{"/a": "/v1/a"}

	named := false
	detecting := testing.AllocsPerRun(10, func() {
		named = named || namesFoldedPath(doc, paths, renames)
	})
	require.False(t, named, "no reference names a folded path")
	remembering := testing.AllocsPerRun(10, func() {
		walkRefs(doc, func(*string) bool { return true })
	})
	assert.LessOrEqual(t, detecting, 4.0)
	assert.Greater(t, remembering, detecting)
}

// The depth limit counts how deep the walk stands, not how many objects it has
// been into, so a wide document far larger than the limit is not remembered.
func TestDetectDepthIsADepth(t *testing.T) {
	setDetectLimits(t, 1<<18, 8)
	walk := &refWalk{visit: func(*string) bool { return true }, probe: &refProbe{}}
	walk.value(reflect.ValueOf(wideDocument(512)))
	assert.Nil(t, walk.seen)
	assert.Greater(t, walk.visits, 512)
}

// sharedSchemas builds documents in Go whose schemas are reached many ways.
// Every schema holds a $ref, so a walk's visits to $ref fields count the schemas
// it goes into.
func sharedSchemas() []struct {
	name string
	doc  *parser.OAS3Document
} {
	componentRef := "#/components/schemas/Leaf"
	inComponents := func(schemas map[string]*parser.Schema) *parser.OAS3Document {
		return &parser.OAS3Document{Components: &parser.Components{Schemas: schemas}}
	}
	withProperties := func(count int) *parser.Schema {
		properties := make(map[string]*parser.Schema, count)
		for i := range count {
			properties["p"+strconv.Itoa(i)] = &parser.Schema{Ref: componentRef}
		}
		return &parser.Schema{Ref: componentRef, Properties: properties}
	}

	// Each schema reaches the one before it through two properties, so there
	// are 2^n ways to the first.
	chain := make(map[string]*parser.Schema, 40)
	previous := &parser.Schema{Ref: componentRef}
	for i := range 40 {
		previous = &parser.Schema{Ref: componentRef, Properties: map[string]*parser.Schema{"l": previous, "r": previous}}
		chain["C"+strconv.Itoa(i)] = previous
	}

	// A thousand schemas are each the allOf of the same three.
	parts := []*parser.Schema{withProperties(100), withProperties(100), withProperties(100)}
	allOf := make(map[string]*parser.Schema, 1000)
	for i := range 1000 {
		allOf["A"+strconv.Itoa(i)] = &parser.Schema{Ref: componentRef, AllOf: parts}
	}

	// Eight schemas share one far larger than the walk's memory of recent
	// objects, held in a list so that each pass goes through it in the same
	// order, and each of its schemas is gone into again only after it is
	// forgotten there.
	large := &parser.Schema{Ref: componentRef, AnyOf: make([]*parser.Schema, 20000)}
	for i := range large.AnyOf {
		large.AnyOf[i] = &parser.Schema{Ref: componentRef}
	}
	users := make(map[string]*parser.Schema, 8)
	for i := range 8 {
		users["U"+strconv.Itoa(i)] = &parser.Schema{Ref: componentRef, Items: large}
	}

	return []struct {
		name string
		doc  *parser.OAS3Document
	}{
		{name: "two ways to each schema", doc: inComponents(chain)},
		{name: "one allOf shared by many", doc: inComponents(allOf)},
		{name: "a large schema shared by a few", doc: inComponents(users)},
	}
}

// A walk that only detects goes into an object reached many ways a few times,
// not once for every way to it.
func TestDetectRefsIsLinearInTheObjects(t *testing.T) {
	for _, tt := range sharedSchemas() {
		t.Run(tt.name, func(t *testing.T) {
			objects := len(walkedRefs(tt.doc))
			visits := 0
			detectRefs(tt.doc, func(*string) bool {
				visits++
				return true
			})
			assert.LessOrEqual(t, visits, 3*objects)
		})
	}
}
