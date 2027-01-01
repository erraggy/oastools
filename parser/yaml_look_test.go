package parser

import (
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v4"
)

// aliasPairs is a list of n anchors, each aliased beside where it is written.
func aliasPairs(n int) string {
	var b strings.Builder
	for i := range n {
		fmt.Fprintf(&b, "&p%x 1,*p%[1]x,", i)
	}
	return "[" + b.String() + "]"
}

// A value held by one that was looked over is not looked over again. Each look
// kept a map of the aliases it met, so a chain of 9,900 encodings over 7,000
// aliases, 262 KB, allocated 3.7 GB.
func TestYAMLNestedLookIsNotRepeated(t *testing.T) {
	for name, level := range map[string]struct {
		open, shut string
		target     func() any
	}{
		"itemEncoding":   {`{itemEncoding: `, `}`, func() any { return new(Encoding) }},
		"prefixEncoding": {`{prefixEncoding: [`, `]}`, func() any { return new(Encoding) }},
		"encoding":       {`{encoding: {e: `, `}}`, func() any { return new(Encoding) }},
		"headers":        {`{headers: {h: {content: {a: {encoding: {e: `, `}}}}}}`, func() any { return new(Encoding) }},
		"callbacks":      {`{callbacks: {c: {/x: {get: `, `}}}}`, func() any { return new(Operation) }},
		"components":     {`{callbacks: {c: {/x: {get: `, `}}}}`, func() any { return new(Components) }},
	} {
		t.Run(name, func(t *testing.T) {
			// What the aliases cost beyond the same text without them.
			extra := func(depth int) int64 {
				cost := func(leaf string) int64 {
					text := []byte(strings.Repeat(level.open, depth) + leaf + strings.Repeat(level.shut, depth))
					out := level.target()
					return int64(allocatedBy(func() { require.NoError(t, yaml.Unmarshal(text, out)) }))
				}
				return cost(`{x-a: `+aliasPairs(2000)+`}`) - cost(`{x-a: [1]}`)
			}
			shallow, deep := extra(20), extra(200)
			assert.Less(t, deep, shallow+4<<20, "the aliases at the bottom cost more the deeper they are")
		})
	}
}

// Schemas refused without going below them were each looked over first, and each
// look kept a map of what it met: 5.5 GB for 226 KB.
func TestYAMLRefusedSchemasKeepNoMemoryOfALook(t *testing.T) {
	doc := func(entry string) []byte {
		var b strings.Builder
		b.WriteString("{x: &s " + aliasPairs(2000) + ", schemas: {")
		for i := range 1000 {
			fmt.Fprintf(&b, "k%d: %s,", i, entry)
		}
		b.WriteString("}}")
		return []byte(b.String())
	}
	for name, entry := range map[string]string{
		"a list":            `[*s]`,
		"a key twice":       `{a: 1, a: 1, x: *s}`,
		"a key set by name": `{title: a, title: b, x: *s}`,
	} {
		t.Run(name, func(t *testing.T) {
			text := doc(entry)
			var err error
			allocated := allocatedBy(func() { err = yaml.Unmarshal(text, new(Components)) })
			require.Error(t, err)
			assert.Less(t, allocated, uint64(90<<20))
		})
	}
}

// Every value that reaches an anchor holding itself is refused with its name,
// which the document may write at any length: 600 MB of messages for 259 KB.
func TestYAMLRefusalQuotesALongAnchorInPart(t *testing.T) {
	name := strings.Repeat("L", 50000)
	err := yaml.Unmarshal([]byte(`{schemas: {a: &s {not: &`+name+` {not: *`+name+`}}, b: *s, c: *s}}`), new(Components))
	require.Error(t, err)
	assert.Equal(t, 3, strings.Count(err.Error(), "value contains itself"))
	assert.Less(t, len(err.Error()), 1000)
}

// An alias of a reference is the reference, under both owners of `callbacks`.
func TestYAMLCallbackAliasOfAReference(t *testing.T) {
	const text = `callbacks: {first: &cb {$ref: '#/components/callbacks/C'}, second: *cb}`
	want := map[string]*Reference{
		"first":  {Ref: "#/components/callbacks/C"},
		"second": {Ref: "#/components/callbacks/C"},
	}
	var operation Operation
	require.NoError(t, yaml.Unmarshal([]byte(text), &operation))
	assert.Equal(t, want, operation.CallbackRefs)
	assert.Equal(t, map[string]*Callback{}, operation.Callbacks)

	var components Components
	require.NoError(t, yaml.Unmarshal([]byte(text), &components))
	assert.Equal(t, want, components.CallbackRefs)
	assert.Equal(t, map[string]*Callback{}, components.Callbacks)
}

// A callback entry can get its $ref through a merge key (#957). Reading the
// document directly must split the callbacks the same way a parse does.
func TestYAMLCallbackMergedReference(t *testing.T) {
	const text = `openapi: 3.1.0
info: {title: API, version: "1"}
x-m: &m {$ref: '#/components/callbacks/shared'}
paths:
  /things:
    post:
      responses: {'200': {description: ok}}
      callbacks:
        referenced: {<<: *m}
components:
  callbacks:
    shared: {}
`
	result, err := New().ParseBytes([]byte(text))
	require.NoError(t, err)
	parsed, ok := result.OAS3Document()
	require.True(t, ok)
	want := parsed.Paths["/things"].Post
	require.Equal(t, map[string]*Reference{"referenced": {Ref: "#/components/callbacks/shared"}}, want.CallbackRefs)

	var doc OAS3Document
	require.NoError(t, yaml.Unmarshal([]byte(text), &doc))
	got := doc.Paths["/things"].Post
	assert.Equal(t, want.CallbackRefs, got.CallbackRefs)
	assert.Equal(t, want.Callbacks, got.Callbacks)
}

func TestYAMLCallbackMergePrecedence(t *testing.T) {
	var components Components
	require.NoError(t, yaml.Unmarshal([]byte(`
callbacks:
  first: &ref {$ref: '#/first'}
  alias: *ref
  own: {<<: *ref, $ref: '#/own'}
  sequence: {<<: [{summary: merged}, *ref, {$ref: '#/last'}]}
  inline: &inline {'{$request.query.url}': {summary: notify}}
  merged: {<<: *inline}
`), &components))
	assert.Equal(t, map[string]*Reference{
		"first":    {Ref: "#/first"},
		"alias":    {Ref: "#/first"},
		"own":      {Ref: "#/own"},
		"sequence": {Ref: "#/first", Summary: "merged"},
	}, components.CallbackRefs)
	inline := &Callback{"{$request.query.url}": {Summary: "notify"}}
	assert.Equal(t, map[string]*Callback{"inline": inline, "merged": inline}, components.Callbacks)
}

// A merge key whose value is not a mapping (or a list of mappings) is refused
// while the merged keys are read, rather than being taken for a callback.
func TestYAMLCallbackMergeRejectsInvalidValue(t *testing.T) {
	var components Components
	err := yaml.Unmarshal([]byte(`
callbacks:
  bad: {<<: 123}
`), &components)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "map merge requires map or sequence of maps as the value")
}

// A callback's path items and their operations are read as types of this
// package's own, and come out as the ones Callback declares.
func TestYAMLCallbackDecodesAsDeclared(t *testing.T) {
	const entry = `{/x: {summary: s, get: {operationId: g}, additionalOperations: {PURGE: {operationId: p}, NONE: }, x-a: 1}, /blank: }`
	want := &Callback{
		"/x": {
			Summary:              "s",
			Get:                  &Operation{OperationID: "g"},
			AdditionalOperations: map[string]*Operation{"PURGE": {OperationID: "p"}, "NONE": nil},
			Extra:                map[string]any{"x-a": 1},
		},
		"/blank": nil,
	}
	var operation Operation
	require.NoError(t, yaml.Unmarshal([]byte(`{callbacks: {a: `+entry+`, b: {}, c: }}`), &operation))
	assert.Equal(t, map[string]*Callback{"a": want, "b": {}, "c": nil}, operation.Callbacks)

	(*operation.Callbacks["a"])["/later"] = &PathItem{Summary: "added"}
	assert.Len(t, *operation.Callbacks["a"], 3)
}

// The same for what an encoding holds.
func TestYAMLEncodingDecodesAsDeclared(t *testing.T) {
	var encoding Encoding
	require.NoError(t, yaml.Unmarshal([]byte(`
headers:
  H: {required: true, schema: {type: string}, content: {a/b: {schema: {type: integer}, encoding: {e: {allowReserved: false}}, x-m: 1}}}
  blank:
encoding: {e: {allowReserved: true}, blank: }
itemEncoding: {contentType: text/plain, x-a: 1}
prefixEncoding: [{style: form}, null]
`), &encoding))
	assert.Equal(t, Encoding{
		Headers: map[string]*Header{
			"H": {
				Required: true,
				Schema:   &Schema{Type: "string"},
				Content: map[string]*MediaType{"a/b": {
					Schema:   &Schema{Type: "integer"},
					Encoding: map[string]*Encoding{"e": {AllowReservedFalse: true}},
					Extra:    map[string]any{"x-m": 1},
				}},
			},
			"blank": nil,
		},
		Encoding:       map[string]*Encoding{"e": {AllowReserved: true}, "blank": nil},
		ItemEncoding:   &Encoding{ContentType: "text/plain", Extra: map[string]any{"x-a": 1}},
		PrefixEncoding: []*Encoding{{Style: "form"}, nil},
	}, encoding)

	before := Encoding{ContentType: "before"}
	require.Error(t, yaml.Unmarshal([]byte(`{contentType: [1], style: form}`), &before))
	assert.Equal(t, Encoding{ContentType: "before"}, before)
	require.NoError(t, yaml.Unmarshal([]byte(`{style: form}`), &before))
	assert.Equal(t, Encoding{Style: "form"}, before)
}

// A refusal names the type the document's author would know, whichever shape
// reads it first and in whatever order the refusals were found.
func TestYAMLRefusalsBelowNestedShapesNameDeclaredTypes(t *testing.T) {
	tests := []struct {
		input  string
		target func() any
		want   []string
	}{
		{`{callbacks: !!null [a], parameters: [{schema: {title: [x]}}]}`, func() any { return new(Operation) },
			[]string{"into map[string]*parser.Callback", "into string"}},
		{`{parameters: [{schema: {title: [x]}}], callbacks: !!null [a]}`, func() any { return new(Operation) },
			[]string{"into string", "into map[string]*parser.Callback"}},
		{`{callbacks: {c: {/x: {get: {callbacks: !!null [a], parameters: [{schema: {title: [x]}}]}}}}}`, func() any { return new(Operation) },
			[]string{"into map[string]*parser.Callback", "into string"}},
		{`{callbacks: {c: {/x: !!null {}, /y: [1], /z: {get: !!null {}, additionalOperations: [1], put: [1]}}}}`, func() any { return new(Operation) },
			[]string{"into *parser.PathItem", "into parser.PathItem", "into *parser.Operation", "into map[string]*parser.Operation", "into parser.Alias"}},
		{`{callbacks: {c: {/x: !!null {}}, d: [1]}}`, func() any { return new(Components) },
			[]string{"into *parser.PathItem", "into parser.Callback"}},
		{`{itemEncoding: [1], prefixEncoding: [a]}`, func() any { return new(Encoding) },
			[]string{"into parser.Alias", "into parser.Alias"}},
		{`&a [*a]`, func() any { return new(Schema) }, []string{"cannot construct !!seq into parser.Alias"}},
		{`{headers: [1], encoding: [1], prefixEncoding: {a: 1}, itemEncoding: !!null {}}`, func() any { return new(Encoding) },
			[]string{"into map[string]*parser.Header", "into map[string]*parser.Encoding", "into []*parser.Encoding", "into *parser.Encoding"}},
		{`{headers: {a: [1], b: {schema: !!null {}, content: {a: [1], b: {itemEncoding: !!null {}, itemSchema: !!null {}}, c: !!null {}}}}}`, func() any { return new(Encoding) },
			[]string{"into parser.Header", "into *parser.Schema", "into parser.MediaType", "into *parser.Encoding", "into *parser.Schema", "into *parser.MediaType"}},
	}
	for _, tt := range tests {
		t.Run(tt.input, func(t *testing.T) {
			err := yaml.Unmarshal([]byte(tt.input), tt.target())
			var list *yaml.LoadErrors
			require.ErrorAs(t, err, &list)
			require.Len(t, list.Errors, len(tt.want), "%v", err)
			for i, want := range tt.want {
				assert.True(t, strings.HasSuffix(list.Errors[i].Message, want), "%q does not end in %q", list.Errors[i].Message, want)
			}
		})
	}
}

// Where the library gives up on a value it returns that error alone, and what it
// refused before is reworded all the same, in the order it was found. The error
// it gave up with comes last, as the library wrote it, at the line it names.
func TestYAMLRefusalsBeforeTheLibraryGivesUp(t *testing.T) {
	for input, target := range map[string]any{
		"style: s\nprefixEncoding: 1\nx-a: {? [a] : 1}":                 new(Encoding),
		"title: s\nallOf: 1\nx-a: {? [a] : 1}":                          new(Schema),
		"summary: s\ncallbacks: {c: {/x: !!null {}}}\nx-a: {? [a] : 1}": new(Operation),
	} {
		err := yaml.Unmarshal([]byte("\n"+input), target)
		var list *yaml.LoadErrors
		require.ErrorAs(t, err, &list, input)
		require.Len(t, list.Errors, 2, input)
		assert.NotContains(t, err.Error(), "yamlChecked", input)
		assert.Contains(t, list.Errors[0].Error(), "line 3: cannot construct", input)
		assert.Equal(t, "yaml: line 4: cannot use '[]interface {}{\"a\"}' as a map key; try decoding into yaml.Node", list.Errors[1].Error(), input)
		assert.Equal(t, 1, strings.Count(err.Error(), "line 4: cannot use"), input)
		assert.NotContains(t, err.Error(), "load error", input)
	}

	// A value the library cannot read as its tag says is refused with no place,
	// and is given the line of the object that holds it, after an earlier
	// refusal as with none.
	for input, want := range map[string]string{
		"title: ok\nproperties:\n  p:\n    maxLength: !!int abc\n":               "yaml: construct errors: line 4: yaml: cannot construct !!str `abc` as a !!int",
		"title: ok\nproperties:\n  p:\n    allOf: x\n    maxLength: !!int abc\n": "yaml: construct errors: line 4: cannot construct !!str `x` into []*parser.Schema; line 4: yaml: cannot construct !!str `abc` as a !!int",
	} {
		assert.EqualError(t, yaml.Unmarshal([]byte(input), new(Schema)), want, input)
	}
}

// What the library returned alone is put after the refusals it kept back: its
// own refusal as it is, and any other error as a refusal at the node being read.
func TestYAMLWithEarlierRefusals(t *testing.T) {
	earlier := &yaml.LoadError{Stage: yaml.ConstructorStage, Message: "earlier", Mark: yaml.Mark{Line: 2}}
	handing := func(node *yaml.Node, list error) func(any) error {
		return func(v any) error {
			if probe, ok := v.(*yamlNodeProbe); ok && node != nil {
				probe.node = node
			}
			return list
		}
	}
	kept := func() error { return &yaml.LoadErrors{Errors: []*yaml.LoadError{earlier}} }
	node := &yaml.Node{Kind: yaml.MappingNode, Line: 7, Column: 3}
	plain := errors.New("given up")
	own := &yaml.LoadError{Stage: yaml.ConstructorStage, Message: "given up", Mark: yaml.Mark{Line: 9, Column: 1}}

	// A list is all the library has, and with nothing kept back there is nothing to add.
	list := kept()
	assert.Same(t, list, yamlWithEarlierRefusals(handing(node, kept()), list))
	assert.Same(t, plain, yamlWithEarlierRefusals(handing(node, nil), plain))
	assert.Same(t, plain, yamlWithEarlierRefusals(handing(node, errors.New("no list")), plain))

	var got *yaml.LoadErrors
	require.ErrorAs(t, yamlWithEarlierRefusals(handing(node, kept()), own), &got)
	require.Len(t, got.Errors, 2)
	assert.Same(t, earlier, got.Errors[0])
	assert.Same(t, own, got.Errors[1])

	// A refusal that names no place is given the node's.
	nowhere := &yaml.LoadError{Stage: yaml.ResolverStage, Message: "given up"}
	require.ErrorAs(t, yamlWithEarlierRefusals(handing(node, kept()), nowhere), &got)
	require.Len(t, got.Errors, 2)
	assert.Equal(t, yaml.Mark{Line: 7, Column: 3}, got.Errors[1].Mark)
	assert.ErrorIs(t, got.Errors[1], nowhere)

	require.ErrorAs(t, yamlWithEarlierRefusals(handing(node, kept()), plain), &got)
	require.Len(t, got.Errors, 2)
	assert.Same(t, earlier, got.Errors[0])
	assert.Equal(t, "given up", got.Errors[1].Message)
	assert.Equal(t, yaml.ConstructorStage, got.Errors[1].Stage)
	assert.Equal(t, yaml.Mark{Line: 7, Column: 3}, got.Errors[1].Mark)
	assert.ErrorIs(t, got.Errors[1], plain)

	// A null is handed to no method, so there is no node to take a place from.
	require.ErrorAs(t, yamlWithEarlierRefusals(handing(nil, kept()), plain), &got)
	require.Len(t, got.Errors, 2)
	assert.Equal(t, yaml.Mark{}, got.Errors[1].Mark)
	assert.ErrorIs(t, got.Errors[1], plain)
}

// A decode into a schema that held another keeps nothing of it from YAML. JSON
// merges into what was there, as encoding/json does for a struct, except for the
// one field no key names: left set, it wrote the object just read as the boolean
// it replaced.
func TestSchemaDecodedOverAnother(t *testing.T) {
	var schema Schema
	require.NoError(t, yaml.Unmarshal([]byte(`false`), &schema))
	require.NoError(t, yaml.Unmarshal([]byte(`{type: string}`), &schema))
	assert.Equal(t, Schema{Type: "string"}, schema)
	text, err := yaml.Marshal(&schema)
	require.NoError(t, err)
	assert.Equal(t, "type: string\n", string(text))

	require.NoError(t, yaml.Unmarshal([]byte(`{type: integer, items: {}, not: {}, x-a: 1}`), &schema))
	require.NoError(t, yaml.Unmarshal([]byte(`{type: string}`), &schema))
	assert.Equal(t, Schema{Type: "string"}, schema)

	schema = Schema{}
	require.NoError(t, json.Unmarshal([]byte(`false`), &schema))
	require.NoError(t, json.Unmarshal([]byte(`{"type":"string"}`), &schema))
	assert.Equal(t, Schema{Type: "string"}, schema)

	// By the convention encoding/json states for the method, a null does
	// nothing. It was read as false, the schema that accepts no value.
	require.NoError(t, json.Unmarshal([]byte(`null`), &schema))
	assert.Equal(t, Schema{Type: "string"}, schema)
	require.NoError(t, json.Unmarshal([]byte(`true`), &schema))
	assert.Equal(t, Schema{BoolForm: ptrTo(true)}, schema)
}

// The same for a discriminator written as a string and then as an object, and
// the other way round.
func TestDiscriminatorDecodedOverAnother(t *testing.T) {
	var discriminator Discriminator
	require.NoError(t, json.Unmarshal([]byte(`"petType"`), &discriminator))
	require.NoError(t, json.Unmarshal([]byte(`{"propertyName":"kind","mapping":{"a":"b"}}`), &discriminator))
	assert.Equal(t, Discriminator{PropertyName: "kind", Mapping: map[string]string{"a": "b"}}, discriminator)
}

// Text that nests would be visited once for each level if a value below one that
// was looked over looked again. No type can lead back to itself by a type that
// looks: each on the way is read as one that does not.
func TestYAMLNothingBelowALookLooksAgain(t *testing.T) {
	looks := map[reflect.Type]bool{
		reflect.TypeFor[Schema]():        true,
		reflect.TypeFor[Encoding]():      true,
		reflect.TypeFor[Operation]():     true,
		reflect.TypeFor[yamlCallbacks](): true,
	}
	// below collects the types that decode themselves among what t holds.
	var below func(typ reflect.Type, seen, found map[reflect.Type]bool)
	below = func(typ reflect.Type, seen, found map[reflect.Type]bool) {
		switch typ.Kind() {
		case reflect.Pointer, reflect.Slice, reflect.Map:
			below(typ.Elem(), seen, found)
		case reflect.Struct:
			if seen[typ] {
				return
			}
			seen[typ] = true
			if _, decodes := reflect.PointerTo(typ).MethodByName("UnmarshalYAML"); decodes {
				found[typ] = true
				return
			}
			for i := range typ.NumField() {
				if typ.Field(i).Tag.Get("yaml") != "-" {
					below(typ.Field(i).Type, seen, found)
				}
			}
		}
	}
	for name, tt := range map[string]struct {
		shape   *yamlShape
		mayLook []reflect.Type // a look at a type that does not lead back here
	}{
		"schema":     {schemaYAMLShape(), nil},
		"encoding":   {encodingYAMLShape(), nil},
		"header":     {headerYAMLShape(), nil},
		"media type": {mediaTypeYAMLShape(), nil},
		"operation":  {operationYAMLShape(), []reflect.Type{reflect.TypeFor[Schema](), reflect.TypeFor[Encoding]()}},
		"path item":  {pathItemYAMLShape(), []reflect.Type{reflect.TypeFor[Schema](), reflect.TypeFor[Encoding]()}},
	} {
		found := map[reflect.Type]bool{}
		below(tt.shape.aux, map[reflect.Type]bool{}, found)
		assert.NotEmpty(t, found, name)
		for typ := range found {
			assert.False(t, looks[typ] && !slices.Contains(tt.mayLook, typ), "%s holds a %s, which looks", name, typ)
		}
	}

	// And the types they are read as do not look: given an anchor that holds
	// itself, each goes on to decode it.
	held := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
	held.Content = []*yaml.Node{
		{Kind: yaml.ScalarNode, Tag: "!!str", Value: "x"},
		{Kind: yaml.AliasNode, Value: "a", Alias: held},
	}
	unmarshal := func(v any) error {
		if probe, ok := v.(*yamlNodeProbe); ok {
			probe.node = held
		}
		return nil
	}
	type decoder interface{ UnmarshalYAML(func(any) error) error }
	for _, looking := range []decoder{new(Schema), new(Encoding), new(Operation), new(yamlCallbacks)} {
		assert.ErrorContains(t, looking.UnmarshalYAML(unmarshal), "anchor 'a' value contains itself", "%T", looking)
	}
	for _, checked := range []decoder{
		new(yamlCheckedSchema), new(yamlSchemaOrBool), new(yamlCheckedEncoding), new(yamlCheckedHeader),
		new(yamlCheckedMediaType), new(yamlCheckedOperation), new(yamlCheckedPathItem),
		new(yamlCheckedCallbacks), new(yamlCallbackEntry),
	} {
		assert.NoError(t, checked.UnmarshalYAML(unmarshal), "%T", checked)
	}
}

// The memory a look hands to the next holds nothing of the document it was for.
func TestYAMLLookLeavesItsMemoryEmpty(t *testing.T) {
	var document yaml.Node
	require.NoError(t, yaml.Unmarshal([]byte(`{a: &a [1], b: [*a, *a], c: &c {d: *a}, e: *c}`), &document))
	var walk yamlWalk
	walk.height(document.Content[0], 0)
	memory := walk.heights
	require.Len(t, memory.of, 2)
	kept := memory.keys[:2:2]
	walk.close()
	assert.Empty(t, memory.of)
	assert.Empty(t, memory.keys)
	assert.Equal(t, []*yaml.Node{nil, nil}, kept)
}

// A refusal that was read is stepped over with all that were read with it, so a
// list handed up through many levels is not gone through at each. The refusals
// here say they were read together, and one that was not is left as it is.
func TestYAMLRefusalsReadTogetherAreSteppedOver(t *testing.T) {
	const message = "cannot construct !!seq into parser.yamlCheckedSchema"
	// A refusal the library made prints as its refusals do, so five of its own
	// are filled in.
	var list *yaml.LoadErrors
	require.ErrorAs(t, yaml.Unmarshal([]byte(`[[], [], [], [], []]`), new([]string)), &list)
	require.Len(t, list.Errors, 5)
	for i, entry := range []struct {
		message string
		run     int
	}{
		{message, 0},
		{"first", 3},
		{message, 0}, // stepped over, though it was not read
		{"third", 1},
		{message, 0},
	} {
		list.Errors[i].Message, list.Errors[i].Mark.Index = entry.message, -entry.run
	}
	readTogether := func() int {
		return -list.Errors[0].Mark.Index
	}
	texts := func() []string {
		texts := make([]string, 0, len(list.Errors))
		for _, entry := range list.Errors {
			texts = append(texts, entry.Message)
		}
		return texts
	}
	const reworded = "cannot construct !!seq into parser.Schema"
	want := []string{reworded, "first", message, "third", reworded}
	schemaYAMLShape().nameShapedType(list)
	assert.Equal(t, want, texts())
	assert.Equal(t, 5, readTogether())

	// The whole list is one step for the shape above, and stays as it is.
	schemaYAMLShape().nameShapedType(list)
	assert.Equal(t, want, texts())

	schemaYAMLShape().nameShapedType(&yaml.LoadErrors{})

	// What the library hands up is such a list at every level.
	err := yaml.Unmarshal([]byte(`{not: {title: [1], not: {title: [1], allOf: [1, 2]}, type: a}, description: [1], items: {title: [1]}}`), new(Schema))
	require.ErrorAs(t, err, &list)
	require.Len(t, list.Errors, 6)
	assert.Equal(t, 6, readTogether())
}
