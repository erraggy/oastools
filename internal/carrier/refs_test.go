package carrier

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v4"

	"github.com/erraggy/oastools/internal/stacktest"
	"github.com/erraggy/oastools/internal/yamlutil"
	oas "github.com/erraggy/oastools/parser"
)

// plainText reads a value as a parse does.
func plainText(t *testing.T, text string) map[string]any {
	t.Helper()
	var root yaml.Node
	require.NoError(t, yaml.Unmarshal([]byte(text), &root))
	var out map[string]any
	require.NoError(t, yamlutil.DecodeTextKeys(&root, &out))
	return out
}

const everyReference = `
x-item-schema:
  $ref: '#/s/1'
  properties: {p: {$ref: '#/s/2'}}
  items: [{$ref: '#/s/3'}, {$ref: '#/s/4'}]
  discriminator:
    mapping: {a: One, b: '#/s/5'}
    defaultMapping: Two
    x-default-mapping: Three
x-item-encoding:
  headers:
    X-H:
      $ref: '#/h/1'
      schema: {$ref: '#/s/6'}
      examples: {e: {$ref: '#/e/1'}}
      content:
        a/b:
          schema: {$ref: '#/s/7'}
          x-item-schema: {$ref: '#/s/8', not: {$ref: '#/s/9'}}
          examples: {f: {$ref: '#/e/2'}}
          encoding: {q: {headers: {X-J: {schema: {$ref: '#/s/10'}}}}}
          x-prefix-encoding: [null, {itemEncoding: {headers: {X-K: {schema: {$ref: '#/s/11'}}}}}]
  x-encoding: {n: {x-item-encoding: {headers: {X-L: {schema: {$ref: '#/s/12'}}}}}}
x-other: {$ref: '#/not/read'}
`

// The encodings in a media type's own fields are looked into for the values
// they carry, and for nothing else.
func mediaTypeHoldingEveryReference(t *testing.T) *oas.MediaType {
	t.Helper()
	deep := map[string]any{"x-item-encoding": map[string]any{"headers": map[string]any{"X-M": map[string]any{"schema": map[string]any{"$ref": "#/s/13"}}}}}
	return &oas.MediaType{
		Schema: &oas.Schema{Ref: "#/not/visited"},
		Encoding: map[string]*oas.Encoding{
			"own":  {Headers: map[string]*oas.Header{"X": {Ref: "#/not/visited"}}},
			"deep": {ItemEncoding: &oas.Encoding{Extra: deep}},
		},
		ItemEncoding:   &oas.Encoding{Extra: deep},
		PrefixEncoding: []*oas.Encoding{nil, {Extra: deep}},
		Extra:          plainText(t, everyReference),
	}
}

func TestRefsVisitsEachReferenceOnce(t *testing.T) {
	var got []string
	Refs(mediaTypeHoldingEveryReference(t), "m", func(r Ref) string {
		kind := map[RefKind]string{SchemaRef: "schema", MappingRef: "mapping", HeaderRef: "header", ExampleRef: "example"}[r.Kind]
		got = append(got, fmt.Sprintf("%s %s at %s in %d whole=%t beside=%q media=%q", kind, r.Value, r.Path(), r.Schema, r.Whole, r.Beside, r.MediaType))
		return r.Value
	})
	const content = "m.x-item-encoding.headers.X-H.content.a/b"
	assert.Equal(t, []string{
		`schema #/s/1 at m.x-item-schema in 1 whole=true beside="#/not/visited" media=""`,
		`schema #/s/2 at m.x-item-schema.properties.p in 1 whole=false beside="" media=""`,
		`schema #/s/3 at m.x-item-schema.items[0] in 1 whole=false beside="" media=""`,
		`schema #/s/4 at m.x-item-schema.items[1] in 1 whole=false beside="" media=""`,
		`mapping One at m.x-item-schema.discriminator.mapping.a in 1 whole=false beside="" media=""`,
		`mapping #/s/5 at m.x-item-schema.discriminator.mapping.b in 1 whole=false beside="" media=""`,
		`mapping Two at m.x-item-schema.discriminator.defaultMapping in 1 whole=false beside="" media=""`,
		`mapping Three at m.x-item-schema.discriminator.x-default-mapping in 1 whole=false beside="" media=""`,
		`header #/h/1 at m.x-item-encoding.headers.X-H in 0 whole=false beside="" media=""`,
		`schema #/s/6 at m.x-item-encoding.headers.X-H.schema in 2 whole=true beside="" media=""`,
		`schema #/s/7 at ` + content + `.schema in 3 whole=true beside="" media="a/b"`,
		`schema #/s/8 at ` + content + `.x-item-schema in 4 whole=true beside="#/s/7" media="a/b"`,
		`schema #/s/9 at ` + content + `.x-item-schema.not in 4 whole=false beside="" media="a/b"`,
		`schema #/s/10 at ` + content + `.encoding.q.headers.X-J.schema in 5 whole=true beside="" media="a/b"`,
		`schema #/s/11 at ` + content + `.x-prefix-encoding[1].itemEncoding.headers.X-K.schema in 6 whole=true beside="" media="a/b"`,
		`example #/e/2 at ` + content + `.examples.f in 0 whole=false beside="" media="a/b"`,
		`example #/e/1 at m.x-item-encoding.headers.X-H.examples.e in 0 whole=false beside="" media=""`,
		`schema #/s/12 at m.x-item-encoding.x-encoding.n.x-item-encoding.headers.X-L.schema in 7 whole=true beside="" media=""`,
		`schema #/s/13 at m.encoding.deep.itemEncoding.x-item-encoding.headers.X-M.schema in 8 whole=true beside="" media=""`,
		`schema #/s/13 at m.itemEncoding.x-item-encoding.headers.X-M.schema in 9 whole=true beside="" media=""`,
		`schema #/s/13 at m.prefixEncoding[1].x-item-encoding.headers.X-M.schema in 10 whole=true beside="" media=""`,
	}, got)
}

// A visit that changes one reference changes that string and nothing else, and
// writes to no map or list the document was given.
func TestRefsChangesTheReferenceAlone(t *testing.T) {
	var all []string
	Refs(mediaTypeHoldingEveryReference(t), "m", func(r Ref) string { all = append(all, r.Path()); return r.Value })
	for _, path := range all {
		mt := mediaTypeHoldingEveryReference(t)
		held, deep := mt.Extra, mt.Encoding["deep"].ItemEncoding.Extra
		given := map[string]any{}
		for key, value := range held {
			given[key] = value
		}
		before, deepBefore := fmt.Sprint(given), fmt.Sprint(deep["x-item-encoding"])
		old := ""
		Refs(mt, "m", func(r Ref) string {
			if r.Path() == path {
				old = r.Value
				return "CHANGED"
			}
			return r.Value
		})
		assert.Equal(t, before, fmt.Sprint(given), path)
		after := fmt.Sprint(mt.Extra)
		if strings.HasPrefix(path, "m.x-") {
			assert.Equal(t, 1, strings.Count(after, "CHANGED"), path)
			assert.Equal(t, before, strings.Replace(after, "CHANGED", old, 1), path)
			continue
		}
		assert.Equal(t, before, after, path)
		written := fmt.Sprint(mt.Encoding["deep"].ItemEncoding.Extra["x-item-encoding"], mt.ItemEncoding.Extra["x-item-encoding"])
		assert.Contains(t, written, "CHANGED")
		assert.NotEqual(t, deepBefore, written)
	}
}

// What is beside a changed reference stays as it was written, whatever a decode
// into the parser's types would make of it.
func TestRefsKeepsEveryOtherValue(t *testing.T) {
	const value = `
x-item-schema:
  type: string
  nullable: true
  default: null
  example: null
  enum: [a, null]
  x-n: null
  minLength: 1.0
  maximum: 9007199254740993
  unknown: {deep: [null, {}]}
  title: 5
  properties: {}
  required: []
  not: {$ref: '#/components/schemas/Old', properties: {blank: null}}
x-item-encoding: {contentType: a/b, headers: {}, explode: false, allowReserved: false, style: ""}
`
	mt := &oas.MediaType{Extra: plainText(t, value)}
	Refs(mt, "", func(r Ref) string { return strings.Replace(r.Value, "Old", "New", 1) })
	assert.Equal(t, plainText(t, strings.Replace(value, "Old", "New", 1)), mt.Extra)
}

// What has another shape than the specification gives the object holds no
// reference.
func TestRefsPassesOverOtherShapes(t *testing.T) {
	for _, value := range []string{
		`x-item-schema: Pet`,
		`x-item-schema: true`,
		`x-item-schema: null`,
		`x-item-schema: {$ref: 5, properties: [a], items: a, discriminator: a}`,
		`x-item-schema: {$ref: "", discriminator: {mapping: a, defaultMapping: 5, x-default-mapping: null}}`,
		`x-item-encoding: a`,
		`x-item-encoding: {headers: a, encoding: [a], itemEncoding: 5, x-prefix-encoding: a}`,
		`x-item-encoding: {headers: {a: 5, b: {schema: 5, content: 5, examples: 5}}}`,
		`x-item-encoding: {headers: {a: {content: {b: 5, c: null}, examples: {d: 5}}}}`,
	} {
		mt := &oas.MediaType{Extra: plainText(t, value)}
		Refs(mt, "m", func(r Ref) string { assert.Fail(t, "visited", "%s: %s", value, r.Path()); return r.Value })
		assert.Equal(t, plainText(t, value), mt.Extra)
	}
	Refs(nil, "m", none)
}

// A reference says which field its extension carries, the outermost of several.
func TestRefsNamesTheCarriedField(t *testing.T) {
	Refs(mediaTypeHoldingEveryReference(t), "m", func(r Ref) string {
		outermost := strings.SplitN(r.Path()[strings.Index(r.Path(), "x-"):], ".", 2)[0]
		assert.Equal(t, outermost, r.Carried.Extension, r.Path())
		return r.Value
	})
}

func TestRefsOnReadsTheObjectAlone(t *testing.T) {
	schema := map[string]any{"headers": map[string]any{"H": map[string]any{"$ref": "#/h"}}}
	inner := &oas.Encoding{Extra: map[string]any{"x-item-encoding": schema}}
	outer := &oas.Encoding{ItemEncoding: inner}
	visits := 0
	count := func(r Ref) string { visits++; return r.Value }
	RefsOn(outer, count)
	assert.Zero(t, visits)
	RefsOn(inner, count)
	RefsOn(&oas.MediaType{Extra: map[string]any{"x-item-encoding": schema}}, count)
	assert.Equal(t, 2, visits)
	RefsOn(&oas.Info{Extra: map[string]any{"x-item-encoding": schema}}, count)
	assert.Equal(t, 2, visits)
}

func TestRefsEndsOnAnEncodingInsideItself(t *testing.T) {
	stacktest.Run(t, stacktest.Small, func(t *testing.T) {
		loop := &oas.Encoding{Extra: map[string]any{"x-item-encoding": encodingWithRef}}
		loop.Encoding = map[string]*oas.Encoding{"a": loop, "b": loop}
		visits := 0
		Refs(&oas.MediaType{ItemEncoding: loop}, "m", func(r Ref) string { visits++; return r.Value })
		assert.Equal(t, 1, visits)
	})
}

// setWalkBudget lowers what a walk reads before it remembers.
func setWalkBudget(t *testing.T, n int) {
	t.Helper()
	given := walkBudget
	walkBudget = n
	t.Cleanup(func() { walkBudget = given })
}

// Only a value built in Go holds itself. The walk ends, soon, and by whichever way
// the value leads back.
func TestRefsEndsOnAValueInsideItself(t *testing.T) {
	loops := map[string]func() map[string]any{
		"schema": func() map[string]any {
			loop := map[string]any{"$ref": "#/s"}
			loop["properties"] = map[string]any{"a": loop, "b": loop}
			loop["not"] = loop
			return map[string]any{"x-item-schema": loop}
		},
		"encoding": func() map[string]any {
			loop := map[string]any{"headers": map[string]any{"H": map[string]any{"$ref": "#/h"}}}
			loop["x-encoding"] = map[string]any{"a": loop, "b": loop}
			loop["itemEncoding"] = loop
			return map[string]any{"x-item-encoding": loop}
		},
		"header content": func() map[string]any {
			mt := map[string]any{"schema": map[string]any{"$ref": "#/s"}}
			loop := map[string]any{"headers": map[string]any{"H": map[string]any{"content": map[string]any{"a/b": mt, "c/d": mt}}}}
			mt["x-item-encoding"] = loop
			return map[string]any{"x-item-encoding": loop}
		},
	}
	stacktest.Run(t, 8*stacktest.Small, func(t *testing.T) {
		for name, build := range loops {
			visits := 0
			Refs(&oas.MediaType{Extra: build()}, "m", func(r Ref) string { visits++; return r.Value })
			assert.Positive(t, visits, name)
			assert.Less(t, visits, 5*walkCycleDepth, name)

			// A change is made to a copy, of which there is no end either.
			mt := &oas.MediaType{Extra: build()}
			Refs(mt, "m", func(Ref) string { return "#/changed" })
		}
	})
}

// A map that many others hold is read once past the budget, and changed for all of
// them.
func TestRefsReadsASharedValueOnce(t *testing.T) {
	setWalkBudget(t, 100)
	const depth = 60
	build := map[string]func(inner map[string]any) map[string]any{
		"x-item-schema": func(inner map[string]any) map[string]any {
			return map[string]any{"properties": map[string]any{"a": inner, "b": inner}}
		},
		"x-item-encoding": func(inner map[string]any) map[string]any {
			return map[string]any{"encoding": map[string]any{"a": inner}, "x-item-encoding": inner}
		},
	}
	for extension, wrap := range build {
		t.Run(extension, func(t *testing.T) {
			value := map[string]any{"$ref": "#/s"}
			if extension == "x-item-encoding" {
				value = map[string]any{"headers": map[string]any{"H": map[string]any{"$ref": "#/s"}}}
			}
			leaf := fmt.Sprint(value)
			for range depth {
				value = wrap(value)
			}
			mt := &oas.MediaType{Extra: map[string]any{extension: value}}
			visits := 0
			Refs(mt, "m", func(Ref) string { visits++; return "#/changed" })
			assert.Less(t, visits, 3*walkBudget)

			// Every way down leads to the changed reference.
			for _, way := range []string{"a", "b"} {
				at := mt.Extra[extension].(map[string]any)
				for range depth {
					switch {
					case extension == "x-item-schema":
						at = at["properties"].(map[string]any)[way].(map[string]any)
					case way == "a":
						at = at["encoding"].(map[string]any)["a"].(map[string]any)
					default:
						at = at["x-item-encoding"].(map[string]any)
					}
				}
				assert.Equal(t, strings.Replace(leaf, "#/s", "#/changed", 1), fmt.Sprint(at))
			}
		})
	}
}

// One map may be both a schema and an encoding, which hold their references
// under other keys.
func TestRefsReadsAMapAsEachThingItIs(t *testing.T) {
	setWalkBudget(t, 0)
	both := map[string]any{"$ref": "#/s", "headers": map[string]any{"H": map[string]any{"$ref": "#/h"}}}
	var got []string
	Refs(&oas.MediaType{Extra: map[string]any{"x-item-schema": both, "x-item-encoding": both}}, "m",
		func(r Ref) string { got = append(got, r.Value); return r.Value })
	assert.Equal(t, []string{"#/s", "#/h"}, got)
}

// A tree is not remembered.
func TestRefsRemembersNothingOfATree(t *testing.T) {
	value := map[string]any{"type": "string"}
	for range walkCycleDepth - 1 {
		value = map[string]any{"not": value}
	}
	w := &refWalk{visit: none}
	w.own(&oas.MediaType{Extra: map[string]any{"x-item-schema": value}})
	assert.Equal(t, walkCycleDepth, w.reads)
	assert.Nil(t, w.inside)
	assert.Nil(t, w.read)
}

// Each value is read and written once however many others it is inside of, by
// whichever way one is reached from another.
func TestRefsIsLinearInNesting(t *testing.T) {
	ways := map[string]func(inner map[string]any) map[string]any{
		"encoding": func(inner map[string]any) map[string]any {
			return map[string]any{"x-item-encoding": map[string]any{"x-encoding": map[string]any{"a": inner}}}
		},
		"header content": func(inner map[string]any) map[string]any {
			return map[string]any{"x-item-encoding": map[string]any{
				"headers": map[string]any{"X": map[string]any{"content": map[string]any{"a/b": inner}}},
			}}
		},
	}
	for name, wrap := range ways {
		t.Run(name, func(t *testing.T) {
			allocs := func(depth int) float64 {
				value := map[string]any{"x-item-encoding": encodingWithRef}
				for range depth {
					value = wrap(value)
				}
				return testing.AllocsPerRun(2, func() {
					mt := &oas.MediaType{Extra: map[string]any{"x-item-encoding": value["x-item-encoding"]}}
					visits := 0
					Refs(mt, "m", func(Ref) string { visits++; return "#/changed" })
					if visits != 1 {
						panic("the reference is visited once")
					}
				})
			}
			assert.Less(t, allocs(400), 2.5*allocs(200))
		})
	}
}

// Looking for a carried value costs a media type without one nothing.
func TestRefsAllocatesNothingWithoutACarrier(t *testing.T) {
	for name, mt := range map[string]*oas.MediaType{
		"a schema":            {Schema: &oas.Schema{}},
		"an encoding":         {Encoding: map[string]*oas.Encoding{"a": {ContentType: "a/b", Headers: map[string]*oas.Header{"H": {}}}}},
		"other extensions":    {Extra: map[string]any{"x-own": 1}, Encoding: map[string]*oas.Encoding{"a": {Extra: map[string]any{"x-own": 1}}}},
		"sequential encoding": {ItemEncoding: &oas.Encoding{ContentType: "a/b"}, PrefixEncoding: []*oas.Encoding{{}}},
		"a null carrier":      {Extra: map[string]any{"x-item-schema": nil}},
	} {
		assert.False(t, Carries(mt), name)
		assert.Zero(t, testing.AllocsPerRun(100, func() {
			if Carries(mt) {
				Refs(mt, "m", none)
			}
		}), name)
	}
}

// The keywords read are those a field of parser.Schema that holds schemas has.
func TestEverySchemaKeywordIsRead(t *testing.T) {
	schemas := map[reflect.Type]bool{
		reflect.TypeFor[*oas.Schema]():            false,
		reflect.TypeFor[[]*oas.Schema]():          false,
		reflect.TypeFor[map[string]*oas.Schema](): true,
	}
	orBool := map[string]bool{
		"Items": true, "AdditionalItems": true, "AdditionalProperties": true,
		"UnevaluatedItems": true, "UnevaluatedProperties": true,
	}
	want := map[string]bool{}
	for field := range reflect.TypeFor[oas.Schema]().Fields() {
		named, holds := schemas[field.Type]
		if name, _, _ := strings.Cut(field.Tag.Get("json"), ","); name != "-" && (holds || orBool[field.Name]) {
			want[name] = named
		}
	}
	got := map[string]bool{}
	for _, keyword := range schemaKeywords {
		got[keyword.name] = keyword.named
	}
	assert.Equal(t, want, got)
}
