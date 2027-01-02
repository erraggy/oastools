package doccopy

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
	"unsafe"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/erraggy/oastools/internal/blanktest"
	"github.com/erraggy/oastools/parser"
)

// sharedPlaces lists up to limit places where b holds the very pointer, map or
// slice that a holds at the same place. It is written apart from the copier,
// with no memory of what it has visited, so it is for values that are trees.
func sharedPlaces(a, b any, limit int) []string {
	var found []string
	var walk func(x, y reflect.Value, path string)
	walk = func(x, y reflect.Value, path string) {
		if len(found) >= limit {
			return
		}
		switch x.Kind() {
		case reflect.Interface:
			if !x.IsNil() && !y.IsNil() {
				walk(x.Elem(), y.Elem(), path)
			}
		case reflect.Pointer:
			if x.IsNil() || y.IsNil() {
				return
			}
			if x.UnsafePointer() == y.UnsafePointer() {
				found = append(found, path+" (pointer)")
				return
			}
			walk(x.Elem(), y.Elem(), path)
		case reflect.Map:
			if x.IsNil() || y.IsNil() {
				return
			}
			if x.UnsafePointer() == y.UnsafePointer() {
				found = append(found, path+" (map)")
				return
			}
			for entries := x.MapRange(); entries.Next(); {
				if other := y.MapIndex(entries.Key()); other.IsValid() {
					walk(entries.Value(), other, fmt.Sprintf("%s[%v]", path, entries.Key()))
				}
			}
		case reflect.Slice:
			if x.Len() == 0 || y.Len() == 0 {
				return
			}
			if x.UnsafePointer() == y.UnsafePointer() {
				found = append(found, path+" (slice)")
				return
			}
			for i := range min(x.Len(), y.Len()) {
				walk(x.Index(i), y.Index(i), fmt.Sprintf("%s[%d]", path, i))
			}
		case reflect.Array:
			for i := range x.Len() {
				walk(x.Index(i), y.Index(i), fmt.Sprintf("%s[%d]", path, i))
			}
		case reflect.Struct:
			for i := range x.NumField() {
				walk(x.Field(i), y.Field(i), path+"."+x.Type().Field(i).Name)
			}
		}
	}
	walk(reflect.ValueOf(a), reflect.ValueOf(b), "")
	return found
}

// fillEvery gives every field below v a value that is not its zero value. A
// type already on the path from the root is left nil, which ends the
// recursion.
func fillEvery(v reflect.Value, onPath map[reflect.Type]int) {
	switch v.Kind() {
	case reflect.String:
		v.SetString("fill")
	case reflect.Bool:
		v.SetBool(true)
	case reflect.Int, reflect.Int64:
		v.SetInt(1)
	case reflect.Float64:
		v.SetFloat(1)
	case reflect.Interface:
		// What a parse puts into a field of type any: an object holding a list.
		v.Set(reflect.ValueOf(map[string]any{"list": []any{map[string]any{"deep": "fill"}, "text"}}))
	case reflect.Pointer:
		if onPath[v.Type().Elem()] >= 1 {
			return
		}
		elem := reflect.New(v.Type().Elem())
		fillEvery(elem.Elem(), onPath)
		v.Set(elem)
	case reflect.Struct:
		onPath[v.Type()]++
		for i := range v.NumField() {
			fillEvery(v.Field(i), onPath)
		}
		onPath[v.Type()]--
		if schema, ok := v.Addr().Interface().(*parser.Schema); ok {
			// What a parse puts into the schema-or-bool fields.
			leaf := func() *parser.Schema {
				return &parser.Schema{Properties: map[string]*parser.Schema{"p": {Type: "string"}}}
			}
			schema.Items = leaf()
			schema.AdditionalItems = []*parser.Schema{leaf(), nil}
			schema.AdditionalProperties = leaf()
			schema.UnevaluatedItems = true
			schema.UnevaluatedProperties = leaf()
		}
	case reflect.Slice:
		s := reflect.MakeSlice(v.Type(), 2, 2)
		fillEvery(s.Index(0), onPath)
		fillEvery(s.Index(1), onPath)
		v.Set(s)
	case reflect.Map:
		m := reflect.MakeMap(v.Type())
		elem := reflect.New(v.Type().Elem()).Elem()
		fillEvery(elem, onPath)
		m.SetMapIndex(reflect.ValueOf("fill").Convert(v.Type().Key()), elem)
		v.Set(m)
	default:
		panic("fillEvery has no value for a " + v.Kind().String())
	}
}

func TestCopyOfEveryFieldIsEqualAndSharesNothing(t *testing.T) {
	oas3, oas2 := &parser.OAS3Document{}, &parser.OAS2Document{}
	fillEvery(reflect.ValueOf(oas3).Elem(), map[reflect.Type]int{})
	fillEvery(reflect.ValueOf(oas2).Elem(), map[reflect.Type]int{})
	require.NotEmpty(t, sharedPlaces(oas3, oas3, 1), "the check finds a shared value")

	made3 := Copy(oas3)
	assert.Equal(t, oas3, made3)
	assert.Empty(t, sharedPlaces(oas3, made3, 5), "the copy holds a value of the original")
	made2 := Copy(oas2)
	assert.Equal(t, oas2, made2)
	assert.Empty(t, sharedPlaces(oas2, made2, 5), "the copy holds a value of the original")
}

// committedDocuments returns every JSON and YAML file in the repository.
func committedDocuments(t *testing.T) []string {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", ".."))
	require.NoError(t, err)
	var files []string
	err = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if name := d.Name(); path != root && (strings.HasPrefix(name, ".") || name == "node_modules" || name == "site") {
				return filepath.SkipDir
			}
			return nil
		}
		switch strings.ToLower(filepath.Ext(path)) {
		case ".json", ".yaml", ".yml":
			files = append(files, path)
		}
		return nil
	})
	require.NoError(t, err)
	return files
}

// TestCopyIsTheGeneratedCopyForEveryCommittedDocument holds Copy to the
// generated DeepCopy over the documents a parse returns, which are the ones
// both can copy.
func TestCopyIsTheGeneratedCopyForEveryCommittedDocument(t *testing.T) {
	const largest = 4 << 20
	compared := 0
	for _, path := range committedDocuments(t) {
		if info, err := os.Stat(path); err != nil || (testing.Short() && info.Size() > largest) {
			continue
		}
		result, err := parser.ParseWithOptions(parser.WithFilePath(path))
		if err != nil || result == nil {
			continue
		}
		var generated, made any
		switch doc := result.Document.(type) {
		case *parser.OAS3Document:
			generated, made = doc.DeepCopy(), Copy(doc)
		case *parser.OAS2Document:
			generated, made = doc.DeepCopy(), Copy(doc)
		default:
			continue
		}
		compared++
		if !assert.True(t, reflect.DeepEqual(generated, made), "%s: Copy and DeepCopy disagree", path) ||
			!assert.True(t, reflect.DeepEqual(result.Document, made), "%s: the copy is not the document", path) {
			continue
		}
		assert.Empty(t, sharedPlaces(result.Document, made, 5), "%s: the copy holds a value of the original", path)
	}
	assert.Greater(t, compared, 100, "too few documents were compared for the walk to have found the repository")
}

func TestCopyKeepsBlankEntriesNilAndEmpty(t *testing.T) {
	t.Run("a blank entry in every map of pointers", func(t *testing.T) {
		oas3, oas2 := blanktest.OAS3(), blanktest.OAS2()
		assert.Equal(t, oas3, Copy(oas3))
		assert.Equal(t, oas3.DeepCopy(), Copy(oas3))
		assert.Equal(t, oas2, Copy(oas2))
		assert.Equal(t, oas2.DeepCopy(), Copy(oas2))
	})

	t.Run("written and empty is not absent", func(t *testing.T) {
		op := &parser.Operation{
			Security: []parser.SecurityRequirement{},
			Consumes: []string{},
			Extra:    map[string]any{"x-list": []any{}, "x-map": map[string]any{}, "x-nil-list": []any(nil), "x-nil-map": map[string]any(nil), "x-null": nil},
		}
		doc := &parser.OAS3Document{
			Paths:    parser.Paths{"/a": {Get: op}, "/blank": nil},
			Webhooks: map[string]*parser.PathItem{},
		}
		made := Copy(doc)

		assert.Equal(t, doc, made)
		get := made.Paths["/a"].Get
		assert.NotNil(t, get.Security)
		assert.NotNil(t, get.Consumes)
		assert.Nil(t, get.Produces)
		assert.Nil(t, get.Callbacks)
		assert.NotNil(t, made.Webhooks)
		assert.Nil(t, made.Components)
		assert.NotNil(t, get.Extra["x-list"])
		assert.NotNil(t, get.Extra["x-map"])
		assert.Contains(t, get.Extra, "x-null")
		assert.Nil(t, get.Extra["x-nil-map"])
		assert.Nil(t, get.Extra["x-nil-list"])
		assert.Contains(t, made.Paths, "/blank")
	})

	t.Run("an empty list with room is not shared", func(t *testing.T) {
		room := make([]string, 0, 4)
		schema := &parser.Schema{Required: room}
		made := Copy(schema)
		require.NotNil(t, made.Required)
		made.Required = append(made.Required, "theirs")
		assert.Equal(t, []string{""}, room[:1], "an append to the copy wrote into the original")
	})

	t.Run("no document", func(t *testing.T) {
		assert.Nil(t, Copy[parser.OAS3Document](nil))
	})
}

// What a document built in Go holds at several places is one value in the
// copy too, at the same places, and none of it is the original's.
func TestCopyOfASharedValueIsOneValue(t *testing.T) {
	shared := &parser.Schema{Type: "string", Enum: []any{"a,b"}}
	list := []any{"x"}
	object := map[string]any{"k": list}
	required := []string{"a", "b", "c"}
	operation := &parser.Operation{OperationID: "one"}
	holder := &parser.Schema{
		Properties: map[string]*parser.Schema{"a": shared, "b": shared},
		Items:      shared,
		AllOf:      []*parser.Schema{shared},
		Default:    object,
		Example:    object,
		Extra:      map[string]any{"x-list": list},
		Required:   required,
	}
	doc := &parser.OAS3Document{
		Paths: parser.Paths{"/a": {Get: operation}, "/b": {Get: operation}},
		Components: &parser.Components{Schemas: map[string]*parser.Schema{
			"Holder": holder,
			"Shared": shared,
			"Other":  {Properties: holder.Properties, Required: required[:2]},
		}},
	}

	made := Copy(doc)
	require.Equal(t, doc, made)
	require.Equal(t, doc.DeepCopy(), made)
	assert.Empty(t, sharedPlaces(doc, made, 5))

	assert.Same(t, made.Paths["/a"].Get, made.Paths["/b"].Get)
	assert.NotSame(t, operation, made.Paths["/a"].Get)
	schemas := made.Components.Schemas
	got := schemas["Holder"]
	assert.NotSame(t, shared, schemas["Shared"])
	assert.Same(t, schemas["Shared"], got.Properties["a"])
	assert.Same(t, got.Properties["a"], got.Properties["b"])
	assert.Same(t, got.Properties["a"], got.Items)
	assert.Same(t, got.Items, got.AllOf[0])

	got.Default.(map[string]any)["new"] = true
	assert.Contains(t, got.Example, "new")
	assert.NotContains(t, object, "new")
	got.Extra["x-list"].([]any)[0] = "changed"
	assert.Equal(t, "changed", got.Example.(map[string]any)["k"].([]any)[0])
	assert.Equal(t, "x", list[0])
	schemas["Other"].Properties["c"] = nil
	assert.Contains(t, got.Properties, "c")
	assert.NotContains(t, holder.Properties, "c")

	// Two lists that begin at one place and end at different ones are two
	// lists, and each is copied at its own length.
	assert.Equal(t, []string{"a", "b", "c"}, got.Required)
	assert.Equal(t, []string{"a", "b"}, schemas["Other"].Required)
	got.Required[0] = "changed"
	assert.Equal(t, "a", schemas["Other"].Required[0])
	assert.Equal(t, "a", required[0])
}

// A schema used at two places of each of many levels has a copy for each use
// only at a cost that doubles with each level. Each is copied once.
func TestCopyOfSchemasSharedAtManyLevelsCostsOneCopyEach(t *testing.T) {
	const levels = 40
	leaf := &parser.Schema{Type: "string"}
	top := leaf
	for range levels {
		top = &parser.Schema{Properties: map[string]*parser.Schema{"a": top, "b": top}}
	}

	var made *parser.Schema
	allocations := testing.AllocsPerRun(1, func() { made = Copy(top) })
	assert.Less(t, allocations, float64(levels*20))

	for range levels {
		require.Same(t, made.Properties["a"], made.Properties["b"])
		made = made.Properties["a"]
	}
	assert.Equal(t, leaf, made)
	assert.NotSame(t, leaf, made)
}

// selfHolding builds documents that reach themselves, one for each kind of
// value that can close the loop.
var selfHolding = map[string]func() (*parser.OAS3Document, func(t *testing.T, made *parser.OAS3Document)){
	"a schema that is its own items": func() (*parser.OAS3Document, func(*testing.T, *parser.OAS3Document)) {
		s := &parser.Schema{Type: "array"}
		s.Items = s
		return schemaDocument(s), func(t *testing.T, made *parser.OAS3Document) {
			node := made.Components.Schemas["Node"]
			assert.Same(t, node, node.Items)
		}
	},
	"a schema among its own properties": func() (*parser.OAS3Document, func(*testing.T, *parser.OAS3Document)) {
		s := &parser.Schema{Type: "object"}
		s.Properties = map[string]*parser.Schema{"self": s}
		return schemaDocument(s), func(t *testing.T, made *parser.OAS3Document) {
			node := made.Components.Schemas["Node"]
			assert.Same(t, node, node.Properties["self"])
		}
	},
	"a schema in its own allOf, by way of another": func() (*parser.OAS3Document, func(*testing.T, *parser.OAS3Document)) {
		s := &parser.Schema{}
		s.AllOf = []*parser.Schema{{Not: s}}
		return schemaDocument(s), func(t *testing.T, made *parser.OAS3Document) {
			node := made.Components.Schemas["Node"]
			assert.Same(t, node, node.AllOf[0].Not)
		}
	},
	"a schema in its own tuple": func() (*parser.OAS3Document, func(*testing.T, *parser.OAS3Document)) {
		s := &parser.Schema{}
		s.Items = []*parser.Schema{s}
		return schemaDocument(s), func(t *testing.T, made *parser.OAS3Document) {
			node := made.Components.Schemas["Node"]
			assert.Same(t, node, node.Items.([]*parser.Schema)[0])
		}
	},
	"an extension object that holds itself": func() (*parser.OAS3Document, func(*testing.T, *parser.OAS3Document)) {
		m := map[string]any{}
		m["loop"] = m
		return schemaDocument(&parser.Schema{Extra: map[string]any{"x-loop": m}}), func(t *testing.T, made *parser.OAS3Document) {
			loop := made.Components.Schemas["Node"].Extra["x-loop"].(map[string]any)
			assert.Equal(t, reflect.ValueOf(loop).UnsafePointer(), reflect.ValueOf(loop["loop"]).UnsafePointer())
			assert.NotEqual(t, reflect.ValueOf(m).UnsafePointer(), reflect.ValueOf(loop).UnsafePointer())
		}
	},
	"a default list that holds itself": func() (*parser.OAS3Document, func(*testing.T, *parser.OAS3Document)) {
		l := []any{"first", nil}
		l[1] = l
		return schemaDocument(&parser.Schema{Default: l}), func(t *testing.T, made *parser.OAS3Document) {
			list := made.Components.Schemas["Node"].Default.([]any)
			inner := list[1].([]any)
			assert.Equal(t, reflect.ValueOf(list).UnsafePointer(), reflect.ValueOf(inner).UnsafePointer())
			assert.NotEqual(t, reflect.ValueOf(l).UnsafePointer(), reflect.ValueOf(list).UnsafePointer())
		}
	},
	"a path item reached again through a callback": func() (*parser.OAS3Document, func(*testing.T, *parser.OAS3Document)) {
		item := &parser.PathItem{Get: &parser.Operation{}}
		item.Get.Callbacks = map[string]*parser.Callback{"again": {"{$request.body#/url}": item}}
		doc := &parser.OAS3Document{Paths: parser.Paths{"/a": item}}
		return doc, func(t *testing.T, made *parser.OAS3Document) {
			got := made.Paths["/a"]
			assert.NotSame(t, item, got)
			assert.Same(t, got, (*got.Get.Callbacks["again"])["{$request.body#/url}"])
		}
	},
	"an encoding that is its own item encoding": func() (*parser.OAS3Document, func(*testing.T, *parser.OAS3Document)) {
		e := &parser.Encoding{}
		e.ItemEncoding = e
		e.Encoding = map[string]*parser.Encoding{"part": e}
		doc := &parser.OAS3Document{Components: &parser.Components{MediaTypes: map[string]*parser.MediaType{"m": {ItemEncoding: e}}}}
		return doc, func(t *testing.T, made *parser.OAS3Document) {
			got := made.Components.MediaTypes["m"].ItemEncoding
			assert.NotSame(t, e, got)
			assert.Same(t, got, got.ItemEncoding)
			assert.Same(t, got, got.Encoding["part"])
		}
	},
}

func schemaDocument(s *parser.Schema) *parser.OAS3Document {
	return &parser.OAS3Document{Components: &parser.Components{Schemas: map[string]*parser.Schema{"Node": s}}}
}

func TestCopyReturnsForADocumentThatHoldsItself(t *testing.T) {
	for name, build := range selfHolding {
		t.Run(name, func(t *testing.T) {
			doc, check := build()
			made := Copy(doc)
			require.NotNil(t, made)
			assert.NotSame(t, doc, made)
			// reflect.DeepEqual follows a value that holds itself once.
			assert.True(t, reflect.DeepEqual(doc, made), "the copy is not the document")
			if doc.Components != nil && doc.Components.Schemas != nil {
				assert.NotSame(t, doc.Components.Schemas["Node"], made.Components.Schemas["Node"])
			}
			check(t, made)
		})
	}
}

// A document that holds itself is copied as it is shaped: each value once.
// Copied once for each way to it, schemas that all name each other would cost
// a copy for each route through them, which for forty is more than there is
// memory for.
func TestCopyOfADocumentThatHoldsItselfIsShapedAsItIs(t *testing.T) {
	const count = 40
	schemas := make(map[string]*parser.Schema, count)
	for i := range count {
		schemas[fmt.Sprintf("S%02d", i)] = &parser.Schema{Type: "object"}
	}
	shared := &parser.Schema{Type: "string"}
	for _, schema := range schemas {
		schema.Properties = map[string]*parser.Schema{"shared": shared}
		for name, other := range schemas {
			schema.Properties[name] = other
		}
	}
	operation := &parser.Operation{OperationID: "one"}
	doc := &parser.OAS3Document{
		Paths:      parser.Paths{"/a": {Get: operation}, "/b": {Get: operation}},
		Components: &parser.Components{Schemas: schemas},
	}

	made := Copy(doc)

	require.True(t, reflect.DeepEqual(doc, made), "the copy is not the document")
	got := made.Components.Schemas
	require.Len(t, got, count)
	for name, schema := range got {
		assert.NotSame(t, schemas[name], schema)
		require.Len(t, schema.Properties, count+1)
		for other, property := range schema.Properties {
			if other == "shared" {
				assert.Same(t, got["S00"].Properties["shared"], property)
				assert.NotSame(t, shared, property)
				continue
			}
			require.Same(t, got[other], property, "%s.properties.%s", name, other)
		}
	}
	// What such a document shares outside its loop is shared in the copy too.
	assert.Same(t, made.Paths["/a"].Get, made.Paths["/b"].Get)
	assert.NotSame(t, operation, made.Paths["/a"].Get)
}

// Values that all hold each other are each copied once, whichever kind of
// value closes the loops: a copy for each route through them would never end.
func TestCopyOfAKnotReadsEachValueOnce(t *testing.T) {
	const count = 40

	t.Run("pointers", func(t *testing.T) {
		schemas := make([]*parser.Schema, count)
		for i := range schemas {
			schemas[i] = &parser.Schema{}
		}
		at := func(i int) *parser.Schema { return schemas[i%count] }
		for i, schema := range schemas {
			schema.Not, schema.If, schema.Then, schema.Else = at(i+1), at(i+2), at(i+3), at(i+4)
			schema.Contains, schema.PropertyNames, schema.ContentSchema = at(i+5), at(i+6), at(i+7)
		}
		made := Copy(schemas[0])
		assert.NotSame(t, schemas[0], made)
		assert.Same(t, made.Not.Not, made.If)
		assert.Same(t, made.Not.If, made.Then)
	})

	t.Run("maps", func(t *testing.T) {
		maps := make([]map[string]any, count)
		for i := range maps {
			maps[i] = map[string]any{}
		}
		for _, m := range maps {
			for i, other := range maps {
				m[fmt.Sprintf("m%02d", i)] = other
			}
		}
		made := Copy(&parser.Schema{Extra: maps[0]})
		require.Len(t, made.Extra, count)
		first := made.Extra["m01"].(map[string]any)
		assert.Equal(t, reflect.ValueOf(made.Extra).UnsafePointer(), reflect.ValueOf(first["m00"]).UnsafePointer())
		assert.NotEqual(t, reflect.ValueOf(maps[0]).UnsafePointer(), reflect.ValueOf(made.Extra).UnsafePointer())
	})

	t.Run("slices", func(t *testing.T) {
		lists := make([][]any, count)
		for i := range lists {
			lists[i] = make([]any, count)
		}
		for _, list := range lists {
			for i, other := range lists {
				list[i] = other
			}
		}
		made := Copy(&parser.Schema{Enum: lists[0]})
		require.Len(t, made.Enum, count)
		first := made.Enum[1].([]any)
		assert.Equal(t, reflect.ValueOf(made.Enum).UnsafePointer(), reflect.ValueOf(first[0]).UnsafePointer())
		assert.NotEqual(t, reflect.ValueOf(lists[0]).UnsafePointer(), reflect.ValueOf(made.Enum).UnsafePointer())
	})
}

type foreign struct {
	Names []string
	Next  *foreign
}

func TestCopyKeepsWhatIsNotADocumentValue(t *testing.T) {
	when := time.Date(2026, 12, 28, 0, 0, 0, 0, time.UTC)
	theirs := &foreign{Names: []string{"a"}}
	theirs.Next = theirs
	called := 0
	fn := func() { called++ }
	ch := make(chan int)
	number := 7
	held := &number
	schema := &parser.Schema{Extra: map[string]any{
		"x-time":          when,
		"x-time-pointer":  &when,
		"x-struct":        foreign{Names: theirs.Names},
		"x-pointer":       theirs,
		"x-func":          fn,
		"x-chan":          ch,
		"x-number":        held,
		"x-number-again":  held,
		"x-pointer-twice": &held,
	}}

	made := Copy(schema)

	assert.Equal(t, when, made.Extra["x-time"])
	assert.Same(t, &when, made.Extra["x-time-pointer"])
	assert.Same(t, theirs, made.Extra["x-pointer"], "a struct of another package is the caller's, as DeepCopy leaves it")
	assert.Equal(t, reflect.ValueOf(theirs.Names).UnsafePointer(), reflect.ValueOf(made.Extra["x-struct"].(foreign).Names).UnsafePointer())
	made.Extra["x-func"].(func())()
	assert.Equal(t, 1, called)
	assert.Equal(t, ch, made.Extra["x-chan"])

	assert.Same(t, held, made.Extra["x-number"], "a pointer held as any is the caller's too")
	assert.Same(t, held, *made.Extra["x-pointer-twice"].(**int))

	// A map or a list of a type no parse gives is kept, and one a parse gives
	// is copied.
	theirMap := map[string]string{"a": "b"}
	theirList := []int{1}
	texts := []string{"a"}
	other := Copy(&parser.Schema{Type: texts, Extra: map[string]any{"x-map": theirMap, "x-list": theirList, "x-texts": texts}})
	other.Extra["x-map"].(map[string]string)["a"] = "changed"
	assert.Equal(t, "changed", theirMap["a"])
	other.Extra["x-list"].([]int)[0] = 2
	assert.Equal(t, 2, theirList[0])
	other.Extra["x-texts"].([]string)[0] = "changed"
	other.Type.([]string)[0] = "changed"
	assert.Equal(t, "a", texts[0])

	// A schema that is its own default does not hold itself as far as a copy
	// goes: the copy's default is the schema given, as DeepCopy leaves it.
	self := &parser.Schema{Type: "object"}
	self.Default = self
	self.Extra = map[string]any{"x-self": self}
	twin := Copy(self)
	assert.NotSame(t, self, twin)
	assert.Same(t, self, twin.Default)
	assert.Same(t, self, twin.Extra["x-self"])

	// One held as the default and the example of each schema of a chain is
	// not copied twice for each schema of it.
	chain := &parser.Schema{}
	for range 64 {
		chain = &parser.Schema{Default: chain, Example: chain}
	}
	assert.Same(t, chain.Default, Copy(chain).Default)
}

// What a schema-or-bool field holds is copied where it is a schema or a tuple
// of schemas, and kept where a caller put anything else there.
func TestCopyOfASchemaOrBoolField(t *testing.T) {
	inner := &parser.Schema{Type: "string"}
	object := map[string]any{"type": "string"}
	schema := &parser.Schema{
		Items:                 inner,
		AdditionalItems:       []*parser.Schema{inner, nil},
		AdditionalProperties:  false,
		UnevaluatedItems:      (*parser.Schema)(nil),
		UnevaluatedProperties: object,
	}

	made := Copy(schema)

	assert.Equal(t, schema.DeepCopy(), made)
	assert.NotSame(t, inner, made.Items)
	assert.Equal(t, inner, made.Items)
	tuple := made.AdditionalItems.([]*parser.Schema)
	require.Len(t, tuple, 2)
	assert.NotSame(t, inner, tuple[0])
	assert.Nil(t, tuple[1])
	assert.Equal(t, false, made.AdditionalProperties)
	assert.Nil(t, made.UnevaluatedItems, "a nil schema held there is nothing held, as DeepCopy makes it")
	made.UnevaluatedProperties.(map[string]any)["type"] = "changed"
	assert.Equal(t, "changed", object["type"], "a map there is no schema, and DeepCopy keeps it")
}

func TestCopyOfValuesHeldByValue(t *testing.T) {
	inner := &parser.Schema{Type: "string"}
	array := [2]any{map[string]any{"k": "v"}, inner}
	plain := [2]string{"a", "b"}
	schema := &parser.Schema{Extra: map[string]any{
		"x-schema-value": parser.Schema{Not: inner, Required: []string{"r"}},
		"x-array":        array,
		"x-array-ptr":    &array,
		"x-plain-array":  plain,
		"x-inner":        inner,
	}}
	variable := parser.ServerVariable{Enum: []string{"a"}, Extra: map[string]any{"x-a": []any{"b"}}}
	doc := &parser.OAS3Document{
		Servers:    []*parser.Server{{Variables: map[string]parser.ServerVariable{"v": variable}}},
		Components: &parser.Components{Schemas: map[string]*parser.Schema{"S": schema}},
	}

	made := Copy(doc)
	require.Equal(t, doc, made)

	// A struct the parser declares, held by value where its type says so, is
	// copied with what it holds.
	assert.Empty(t, sharedPlaces(doc.Servers, made.Servers, 5))
	made.Servers[0].Variables["v"].Enum[0] = "changed"
	assert.Equal(t, "a", variable.Enum[0])

	extra := made.Components.Schemas["S"].Extra
	assert.Same(t, &array, extra["x-array-ptr"])
	assert.Same(t, inner, extra["x-inner"])
	assert.Equal(t, plain, extra["x-plain-array"])

	// A struct or an array held by value in a field of type any is kept with
	// what it holds, as DeepCopy keeps it.
	assert.Same(t, inner, extra["x-schema-value"].(parser.Schema).Not)
	assert.Same(t, inner, extra["x-array"].([2]any)[1])

	// One that holds another at two places, level upon level, is not copied
	// once for each way to it.
	var nested any = parser.Schema{Type: "string"}
	var pairs any = [2]any{}
	for range 64 {
		nested = parser.Schema{Items: nested, AdditionalProperties: nested}
		pairs = [2]any{pairs, pairs}
	}
	deep := &parser.Schema{Items: nested, Default: pairs}
	assert.Equal(t, deep, Copy(deep))

	// Two slices that begin at one place and end at different ones are two
	// slices: the shorter, held by the longer, keeps its length.
	whole := make([]any, 2)
	whole[0] = whole[:1]
	gotWhole := Copy(&parser.Schema{Default: whole}).Default.([]any)
	require.Len(t, gotWhole, 2)
	short, ok := gotWhole[0].([]any)
	require.True(t, ok)
	require.Len(t, short, 1)
	assert.Len(t, short[0], 1)
}

// TestCopyAllocatesAsTheGeneratedCopyDoes holds the cost of a copy to the
// generated one's: an allocation for each value copied and no more for each
// map entry or each value of type any.
func TestCopyAllocatesAsTheGeneratedCopyDoes(t *testing.T) {
	doc := &parser.OAS3Document{Components: &parser.Components{Schemas: map[string]*parser.Schema{}}}
	for i := range 200 {
		doc.Components.Schemas[fmt.Sprintf("S%03d", i)] = &parser.Schema{
			Type:       "object",
			Required:   []string{"a"},
			Properties: map[string]*parser.Schema{"a": {Type: "string", Enum: []any{"x", "y", 1.5}}, "b": {Type: "integer"}},
			Example:    map[string]any{"a": "x", "b": 1, "c": []any{"one", 2.0, true}, "d": map[string]any{"e": "f"}},
		}
	}
	generated := testing.AllocsPerRun(5, func() { _ = doc.DeepCopy() })
	made := testing.AllocsPerRun(5, func() { _ = Copy(doc) })
	assert.LessOrEqual(t, made, generated*1.1, "Copy made %v allocations where DeepCopy made %v", made, generated)
}

// A parse result keeps fields to itself, which no other package can set.
func TestCopyLeavesAnUnexportedFieldAsAssigned(t *testing.T) {
	result, err := parser.ParseWithOptions(parser.WithBytes([]byte(`openapi: 3.0.3
info:
  title: t
  version: "1"
paths: {}
`)), parser.WithSourceMap(true))
	require.NoError(t, err)

	made := Copy(result)

	assert.Equal(t, result, made)
	require.NotNil(t, result.Data)
	made.Data["openapi"] = "changed"
	assert.Equal(t, "3.0.3", result.Data["openapi"])
}

// reachedTwice lists up to limit places of doc whose pointer, map or list an
// earlier place holds too, or only the pointers when pointersOnly is set. It
// follows what Copy follows and is written apart from it. It is for values
// that do not hold themselves.
func reachedTwice(doc any, limit int, pointersOnly bool) []string {
	type held struct {
		at     unsafe.Pointer
		typ    reflect.Type
		length int
	}
	first := map[held]string{}
	var found []string
	var walk func(v reflect.Value, path string)
	walk = func(v reflect.Value, path string) {
		if len(found) >= limit {
			return
		}
		switch v.Kind() {
		case reflect.Interface:
			if !v.IsNil() {
				switch v.Elem().Interface().(type) {
				case map[string]any, []any, []string, *parser.Schema, []*parser.Schema:
					walk(v.Elem(), path)
				}
			}
			return
		case reflect.Struct:
			if v.Type().PkgPath() != reflect.TypeFor[parser.Schema]().PkgPath() {
				return
			}
			for i := range v.NumField() {
				if v.Type().Field(i).IsExported() {
					walk(v.Field(i), path+"."+v.Type().Field(i).Name)
				}
			}
			return
		case reflect.Pointer:
			if v.IsNil() {
				return
			}
		case reflect.Map, reflect.Slice:
			if v.Len() == 0 {
				return
			}
		default:
			return
		}
		key := held{at: v.UnsafePointer(), typ: v.Type()}
		if v.Kind() == reflect.Slice {
			key.length = v.Len()
		}
		if earlier, again := first[key]; again {
			if v.Kind() == reflect.Pointer || !pointersOnly {
				found = append(found, path+" is "+earlier)
			}
			return
		}
		first[key] = path
		switch v.Kind() {
		case reflect.Pointer:
			walk(v.Elem(), path)
		case reflect.Map:
			for entries := v.MapRange(); entries.Next(); {
				walk(entries.Value(), path+"."+entries.Key().String())
			}
		case reflect.Slice:
			for i := range v.Len() {
				walk(v.Index(i), fmt.Sprintf("%s[%d]", path, i))
			}
		}
	}
	walk(reflect.ValueOf(doc), "")
	return found
}

// A parse gives every place of a document an object of its own, so the copy
// of a parsed document is the one DeepCopy makes but for one thing. With
// references resolved, the places a reference was written at hold one list or
// one object in a field that holds any value (an enum, a list of types, a
// default, the parameters of a link), in objects of their own, and the copy
// holds one there too. A fix replaces such a value in the object it fixes and
// does not write into it.
func TestNoParsedDocumentHoldsAValueAtTwoPlaces(t *testing.T) {
	const largest = 4 << 20
	read := 0
	for _, path := range committedDocuments(t) {
		if info, err := os.Stat(path); err != nil || (testing.Short() && info.Size() > largest) {
			continue
		}
		for _, resolve := range []bool{false, true} {
			result, err := parser.ParseWithOptions(parser.WithFilePath(path), parser.WithResolveRefs(resolve))
			if err != nil || result == nil || result.Document == nil {
				continue
			}
			read++
			assert.Empty(t, reachedTwice(result.Document, 3, resolve), "%s, references resolved %t", path, resolve)
		}
	}
	assert.Greater(t, read, 200, "too few documents were read for the walk to have found the repository")
}
