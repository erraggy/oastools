package parser

import (
	"errors"
	"fmt"
	"maps"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v4"
)

// An anchor that holds itself has no finite expansion. The YAML library refuses
// one, and decoding into a parser type has to leave that refusal in place: a
// method that starts a decoder of its own for every level never meets the same
// alias twice, and recurses until the Go stack is exhausted, which ends the
// process and cannot be recovered from.
func TestYAMLAnchorHoldingItselfIsRefused(t *testing.T) {
	tests := []struct {
		name   string
		target func() any
		input  string
	}{
		{"schema under properties", func() any { return new(Schema) }, `&a
properties:
  x: *a
`},
		{"schema under allOf", func() any { return new(Schema) }, `&a {allOf: [*a]}`},
		{"schema under not", func() any { return new(Schema) }, `&a {not: *a}`},
		{"schema under items", func() any { return new(Schema) }, `&a {items: *a}`},
		{"schema under a tuple", func() any { return new(Schema) }, `&a {items: [*a]}`},
		{"schema under additionalProperties", func() any { return new(Schema) }, `&a {additionalProperties: *a}`},
		{"schema under unevaluatedProperties", func() any { return new(Schema) }, `&a {properties: {x: {unevaluatedProperties: *a}}}`},
		{"schema two anchors deep", func() any { return new(Schema) }, `&a {not: &b {anyOf: [*b, *a]}}`},
		{"schema through a merge", func() any { return new(Schema) }, `&a {not: {<<: *a}}`},
		{"operation under callbacks", func() any { return new(Operation) }, `&a {callbacks: {cb: {/x: {get: *a}}}}`},
		{"operation beside a callback reference", func() any { return new(Operation) }, `&a
callbacks:
  ref:
    $ref: '#/components/callbacks/c'
  cb:
    /x:
      post: *a
`},
		{"path item under callbacks", func() any { return new(PathItem) }, `&a {get: {callbacks: {cb: {/x: *a}}}}`},
		{"callback", func() any { return new(Callback) }, `&a {/x: {get: {callbacks: {cb: *a}}}}`},
		{"parameter schema", func() any { return new(Parameter) }, `{name: p, in: query, schema: &a {oneOf: [*a]}}`},
		{"response content schema", func() any { return new(Response) }, `{description: d, content: {application/json: {schema: &a {not: *a}}}}`},
		{"responses", func() any { return new(Responses) }, `{'200': {description: d, content: {application/json: {schema: &a {not: *a}}}}}`},
		{"components schemas", func() any { return new(Components) }, `{schemas: {A: &a {not: *a}}}`},
		{"components callbacks", func() any { return new(Components) }, `{callbacks: {cb: {/x: {get: &a {callbacks: {cb: {/x: {get: *a}}}}}}}}`},
		{"OAS 3 document", func() any { return new(OAS3Document) }, `{components: {schemas: {A: &a {not: *a}}}}`},
		{"OAS 2 document", func() any { return new(OAS2Document) }, `{definitions: {A: &a {not: *a}}}`},
		{"server extension", func() any { return new(Server) }, `&a {url: /, x-self: *a}`},
		{"response extension", func() any { return new(Response) }, `&a {x-self: *a}`},
		{"encoding", func() any { return new(Encoding) }, `&a {encoding: {x: *a}}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := yaml.Unmarshal([]byte(tt.input), tt.target())
			require.Error(t, err)
			assert.Contains(t, err.Error(), "value contains itself")
		})
	}
}

// The YAML library counts the values it builds out of aliases and refuses a
// document that is mostly expansion. A parser type that starts a decoder of its
// own restarts that count, so twelve short lines came to four thousand schemas
// and each further line doubled them.
func TestYAMLAliasExpansionIsCountedAcrossParserTypes(t *testing.T) {
	nested := func(open, shut string) string {
		var doc strings.Builder
		doc.WriteString("a0: &a0 {type: string}\n")
		for i := 1; i <= 12; i++ {
			fmt.Fprintf(&doc, "a%d: &a%d %s*a%d, *a%d%s\n", i, i, open, i-1, i-1, shut)
		}
		return doc.String()
	}
	tests := []struct {
		name   string
		target func() any
		input  string
	}{
		{"schemas under allOf", func() any { return new(map[string]*Schema) }, nested("{allOf: [", "]}")},
		{"schemas under a tuple", func() any { return new(map[string]*Schema) }, nested("{items: [", "]}")},
		{"schemas under properties", func() any { return new(map[string]*Schema) }, func() string {
			var doc strings.Builder
			doc.WriteString("a0: &a0 {type: string}\n")
			for i := 1; i <= 12; i++ {
				fmt.Fprintf(&doc, "a%d: &a%d {properties: {x: *a%d}, items: *a%d}\n", i, i, i-1, i-1)
			}
			return doc.String()
		}()},
		{"operations under callbacks", func() any { return new(map[string]*Operation) }, func() string {
			var doc strings.Builder
			doc.WriteString("a0: &a0 {operationId: leaf}\n")
			for i := 1; i <= 12; i++ {
				fmt.Fprintf(&doc, "a%d: &a%d {callbacks: {cb: {/x: {get: *a%d, put: *a%d}}}}\n", i, i, i-1, i-1)
			}
			return doc.String()
		}()},
		{"responses in an operation", func() any { return new(map[string]*Operation) }, func() string {
			var doc strings.Builder
			doc.WriteString("s0: &s0 {type: string}\n")
			for i := 1; i <= 8; i++ {
				fmt.Fprintf(&doc, "s%d: &s%d {allOf: [*s%d, *s%d]}\n", i, i, i-1, i-1)
			}
			doc.WriteString("r: &r {description: d, headers: {A: {schema: *s8}, B: {schema: *s8}}}\n")
			doc.WriteString("op: {callbacks: {cb: {/x: {get: {x-r: [*r, *r, *r, *r, *r, *r, *r, *r]}}}}}\n")
			return doc.String()
		}()},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := yaml.Unmarshal([]byte(tt.input), tt.target())
			require.Error(t, err)
			assert.Contains(t, err.Error(), "excessive aliasing")
		})
	}
}

// A schema nested under `items` was decoded twice at every level, once into a
// generic map and once into a Schema, so the cost of a chain grew with the
// square of its depth: 189 MB for the 9 KB that nests a thousand.
func TestYAMLNestedSchemaDecodesOnce(t *testing.T) {
	for _, key := range []string{"items", "additionalProperties", "additionalItems", "unevaluatedItems", "unevaluatedProperties", "not"} {
		t.Run(key, func(t *testing.T) {
			bytesFor := func(depth int) uint64 {
				doc := []byte(strings.Repeat("{"+key+": ", depth) + "{}" + strings.Repeat("}", depth))
				var schema Schema
				return allocatedBy(func() { require.NoError(t, yaml.Unmarshal(doc, &schema)) })
			}
			shallow, deep := bytesFor(100), bytesFor(400)
			assert.Less(t, deep, 6*shallow,
				"four times the depth should cost about four times the memory, not sixteen")
		})
	}
}

// The types that read part of a mapping a second time, or read a field as
// another type, are held to what they decoded to before they shared the
// caller's decoder.
func TestYAMLOneDecoderKeepsWhatWasDecoded(t *testing.T) {
	t.Run("schema-or-bool fields", func(t *testing.T) {
		var schema Schema
		require.NoError(t, yaml.Unmarshal([]byte(`
items: {type: string, items: true}
additionalProperties: false
additionalItems: [{type: integer}, null]
unevaluatedItems: {}
unevaluatedProperties: text
x-kept: 1
other: [2]
`), &schema))
		items, ok := schema.Items.(*Schema)
		require.True(t, ok, "items is %T", schema.Items)
		assert.Equal(t, "string", items.Type)
		assert.Equal(t, true, items.Items)
		assert.Equal(t, false, schema.AdditionalProperties)
		tuple, ok := schema.AdditionalItems.([]*Schema)
		require.True(t, ok, "additionalItems is %T", schema.AdditionalItems)
		require.Len(t, tuple, 2)
		assert.Equal(t, "integer", tuple[0].Type)
		assert.Nil(t, tuple[1])
		assert.Equal(t, &Schema{}, schema.UnevaluatedItems)
		assert.Equal(t, "text", schema.UnevaluatedProperties)
		assert.Equal(t, map[string]any{"x-kept": 1, "other": []any{2}}, schema.Extra)
	})

	t.Run("schema-or-bool field through a merge", func(t *testing.T) {
		var schema Schema
		require.NoError(t, yaml.Unmarshal([]byte(`
<<: {items: {type: string}, additionalProperties: {type: integer}, title: merged}
additionalProperties: true
`), &schema))
		assert.Equal(t, &Schema{Type: "string"}, schema.Items)
		assert.Equal(t, true, schema.AdditionalProperties)
		assert.Equal(t, "merged", schema.Title)
	})

	t.Run("boolean schema", func(t *testing.T) {
		var schemas map[string]*Schema
		require.NoError(t, yaml.Unmarshal([]byte(`
accepts: &t true
refuses: false
alias: *t
`), &schemas))
		for name, want := range map[string]bool{"accepts": true, "refuses": false, "alias": true} {
			got, isBool := schemas[name].IsBool()
			assert.True(t, isBool, name)
			assert.Equal(t, want, got, name)
		}

		// Text is no schema: a quoted "true", a `yes` the library would read
		// as true when asked for a bool, and a value tagged as a bool that is
		// none.
		for input, want := range map[string]string{
			`quoted: "true"`:   "cannot construct !!str `true` into parser.Alias",
			`word: yes`:        "cannot construct !!str `yes` into parser.Alias",
			`tagged: !!bool a`: "cannot construct !!str `a` as a !!bool",
		} {
			refused := map[string]*Schema{}
			err := yaml.Unmarshal([]byte(input), &refused)
			require.Error(t, err, input)
			assert.Contains(t, err.Error(), want)
			for name, schema := range refused {
				_, isBool := schema.IsBool()
				assert.False(t, isBool, name)
			}
		}
	})

	t.Run("callbacks with references", func(t *testing.T) {
		for name, target := range map[string]func() (any, func() (map[string]*Callback, map[string]*Reference)){
			"operation": func() (any, func() (map[string]*Callback, map[string]*Reference)) {
				op := new(Operation)
				return op, func() (map[string]*Callback, map[string]*Reference) { return op.Callbacks, op.CallbackRefs }
			},
			"components": func() (any, func() (map[string]*Callback, map[string]*Reference)) {
				c := new(Components)
				return c, func() (map[string]*Callback, map[string]*Reference) { return c.Callbacks, c.CallbackRefs }
			},
		} {
			t.Run(name, func(t *testing.T) {
				out, read := target()
				require.NoError(t, yaml.Unmarshal([]byte(`
shared: &shared
  later:
    $ref: '#/components/callbacks/later'
callbacks:
  <<: *shared
  ref:
    $ref: '#/components/callbacks/c'
    summary: s
  inline:
    /x: {}
  blank:
`), out))
				callbacks, refs := read()
				assert.Equal(t, map[string]*Callback{"inline": {"/x": &PathItem{}}, "blank": nil}, callbacks)
				assert.Equal(t, map[string]*Reference{
					"ref":   {Ref: "#/components/callbacks/c", Summary: "s"},
					"later": {Ref: "#/components/callbacks/later"},
				}, refs)
			})
		}
	})

	t.Run("callbacks holding only references is not nil", func(t *testing.T) {
		var op Operation
		require.NoError(t, yaml.Unmarshal([]byte(`callbacks: {ref: {$ref: '#/c'}}`), &op))
		assert.NotNil(t, op.Callbacks)
		assert.Empty(t, op.Callbacks)
		assert.Len(t, op.CallbackRefs, 1)

		var empty Operation
		require.NoError(t, yaml.Unmarshal([]byte(`callbacks: {}`), &empty))
		assert.NotNil(t, empty.Callbacks)
		assert.Nil(t, empty.CallbackRefs)

		var none Operation
		require.NoError(t, yaml.Unmarshal([]byte(`operationId: a`), &none))
		assert.Nil(t, none.Callbacks)
		assert.Nil(t, none.CallbackRefs)
	})

	t.Run("a failed decode leaves the value as it was", func(t *testing.T) {
		schema := Schema{Title: "before"}
		require.Error(t, yaml.Unmarshal([]byte(`{title: [1], description: d}`), &schema))
		assert.Equal(t, Schema{Title: "before"}, schema)

		op := Operation{OperationID: "before"}
		require.Error(t, yaml.Unmarshal([]byte(`{operationId: [1], summary: s}`), &op))
		assert.Equal(t, Operation{OperationID: "before"}, op)
	})

	t.Run("a decode replaces what the value held", func(t *testing.T) {
		schema := Schema{Title: "before", Items: true, Extra: map[string]any{"x-old": 1}}
		require.NoError(t, yaml.Unmarshal([]byte(`{description: d}`), &schema))
		assert.Equal(t, Schema{Description: "d"}, schema)
	})

	t.Run("discriminator at the root", func(t *testing.T) {
		var text, object Discriminator
		require.NoError(t, yaml.Unmarshal([]byte(`petType`), &text))
		assert.Equal(t, Discriminator{PropertyName: "petType", StringForm: true}, text)
		require.NoError(t, yaml.Unmarshal([]byte(`{propertyName: p}`), &object))
		assert.Equal(t, Discriminator{PropertyName: "p"}, object)
	})
}

// A value that is no mapping is refused in the words the library has for the
// type, and a refusal can be printed: the library keeps the errors a method
// returns in storage it has already handed out, so a method that wraps one
// builds an error that holds itself.
func TestYAMLOneDecoderRefusals(t *testing.T) {
	tests := []struct {
		name   string
		target func() any
		input  string
		want   []string
	}{
		{"schema from text", func() any { return new(Schema) }, `abc`,
			[]string{"cannot construct !!str `abc` into parser.Alias"}},
		{"schema from a list", func() any { return new(Schema) }, `[a]`,
			[]string{"cannot construct !!seq into parser.Alias"}},
		{"operation from text", func() any { return new(Operation) }, `abc`,
			[]string{"cannot construct !!str `abc` into parser.Alias"}},
		{"components from a list", func() any { return new(Components) }, `[a]`,
			[]string{"cannot construct !!seq into parser.Alias"}},
		{"callbacks from text", func() any { return new(Operation) }, `{callbacks: abc}`,
			[]string{"cannot construct !!str `abc` into map[string]*parser.Callback"}},
		{"callback from text", func() any { return new(Operation) }, `{callbacks: {cb: abc}}`,
			[]string{"cannot construct !!str `abc` into parser.Callback"}},
		{"callback reference of the wrong type", func() any { return new(Operation) },
			`{callbacks: {r: {$ref: [a]}, ok: {$ref: x}}}`,
			[]string{"line 1: cannot construct !!seq into string"}},
		{"every fault of a schema and of the schemas in it", func() any { return new(Schema) },
			`{title: [x], items: {maxLength: x}, additionalItems: [{title: {a: b}}], not: {title: [y]}}`,
			[]string{"cannot construct !!seq into string", "cannot construct !!str `x` into int", "cannot construct !!map into string"}},
		{"server variable default of the wrong type beside another fault", func() any { return new(Server) },
			`{url: /, variables: {v: {default: [a], enum: x}}}`,
			[]string{"cannot construct !!seq into string", "cannot construct !!str `x` into []string"}},
		{"response fault", func() any { return new(Response) }, `{description: [a]}`,
			[]string{"cannot construct !!seq into string"}},
		{"discriminator from a list", func() any { return new(Schema) }, `{discriminator: [a]}`,
			[]string{"'discriminator' must be a string (OAS 2.0) or a mapping (OAS 3.0+), but got: SequenceNode"}},
		{"a key written twice", func() any { return new(Operation) }, `{callbacks: {r: {$ref: x}, r: {/x: {}}}}`,
			[]string{`mapping key "r" already defined`}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := yaml.Unmarshal([]byte(tt.input), tt.target())
			require.Error(t, err)
			message := err.Error()
			for _, want := range tt.want {
				assert.Contains(t, message, want)
			}
			assert.Less(t, len(message), 400, "the message names a type by its fields: %s", message)
		})
	}
}

// A decoder set to refuse unknown fields keeps that setting below a parser
// type, and the second read some types make of one key does not trip it.
func TestYAMLOneDecoderKeepsTheCallersOptions(t *testing.T) {
	decode := func(input string, out any) error {
		decoder := yaml.NewDecoder(strings.NewReader(input))
		decoder.KnownFields(true)
		return decoder.Decode(out)
	}

	var doc OAS3Document
	require.NoError(t, decode(`
openapi: 3.1.0
info: {title: t, version: "1"}
servers:
  - url: https://{host}
    description: d
    variables:
      host: {default: a, description: d, enum: [a]}
      port:
paths:
  /a:
    get:
      callbacks: {ref: {$ref: '#/components/callbacks/c'}}
      responses:
        "200":
          description: ""
          content:
            application/json:
              schema: {type: array, items: {type: string}, discriminator: {propertyName: p}}
components:
  schemas: {A: {additionalProperties: false, title: t}}
  responses:
    Empty:
      description: ""
      headers: {X-A: {schema: {type: string}}}
`, &doc))
	assert.True(t, doc.Components.Responses["Empty"].HasDescription())
	require.Len(t, doc.Servers, 1)
	assert.True(t, doc.Servers[0].Variables["host"].HasDefault())
	assert.False(t, doc.Servers[0].Variables["port"].HasDefault())
	assert.True(t, doc.Paths["/a"].Get.Responses.Codes["200"].HasDescription())

	// What sits under a parser type is held to the setting too. Tag has no
	// place for a key it does not declare here, so it stands in for any type
	// the caller nests of their own.
	var holder struct {
		Schema Schema `yaml:"schema"`
		Strict struct {
			Known string `yaml:"known"`
		} `yaml:"strict"`
	}
	err := decode(`{schema: {type: string}, strict: {known: a, unknown: b}}`, &holder)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "unknown")

	// A value under a key that is only passed over is not looked into, whatever
	// it is tagged as.
	for name, target := range map[string]any{"response": new(Response), "server": new(Server), "server variable": new(ServerVariable)} {
		require.NoError(t, decode(`{x-a: !!null {b: 1}, x-b: {c: [d]}}`, target), name)
	}
}

// The library's refusal of an anchor that holds itself ends a decode into plain
// types. Below a type with an UnmarshalYAML it only ends that one value, and the
// values beside it are decoded next: each alias written beside the first went
// round the anchor once more, one lap deeper on the stack each time, so 144 KB
// overflowed it, and twelve aliases were tried in every order (480 MB from
// 13 KB). The parser types look for such an anchor before they descend.
func TestYAMLAnchorHoldingItselfIsRefusedBeforeDescending(t *testing.T) {
	filler := "x-f: [" + strings.Repeat("1,", 5000) + "1]"

	tests := []struct {
		name   string
		target func() any
		input  string
	}{
		{"schema: many aliases at the end of a long chain", func() any { return new(Schema) },
			"{" + filler + ", not: &a " + strings.Repeat("{not: ", 2000) +
				"{allOf: [" + strings.Repeat("{not: *a},", 61) + "]}" + strings.Repeat("}", 2000) + "}"},
		{"schema: an alias in each of twelve schemas", func() any { return new(Schema) },
			"{" + filler + ", not: &" + strings.Repeat("a", 200) + " {allOf: [" +
				strings.Repeat("{not: *"+strings.Repeat("a", 200)+"},", 12) + "]}}"},
		{"schema: the anchor is on a list", func() any { return new(Schema) },
			"{" + filler + ", allOf: &l [" + strings.Repeat("{allOf: *l},", 12) + "]}"},
		{"schema: the anchor is on a map", func() any { return new(Schema) },
			"{" + filler + ", properties: &p {a: {properties: *p}, b: {properties: *p}, c: {properties: *p}}}"},
		{"operation: an alias in each of twelve callbacks", func() any { return new(Operation) },
			"{" + filler + ", callbacks: &c {" + func() string {
				var b strings.Builder
				for i := range 12 {
					fmt.Fprintf(&b, "c%d: {/x: {get: {callbacks: *c}}},", i)
				}
				return b.String()
			}() + "}}"},
		{"encoding: an alias in each of twelve encodings", func() any { return new(Encoding) },
			"{" + filler + ", encoding: &e {" + func() string {
				var b strings.Builder
				for i := range 12 {
					fmt.Fprintf(&b, "e%d: {encoding: *e},", i)
				}
				return b.String()
			}() + "}}"},
		{"encoding: round a header and a media type", func() any { return new(Encoding) },
			"{" + filler + ", headers: &h {" + func() string {
				var b strings.Builder
				for i := range 12 {
					fmt.Fprintf(&b, "H%d: {content: {a/b: {encoding: {e: {headers: *h}}}}},", i)
				}
				return b.String()
			}() + "}}"},
		{"document: schemas that each reach the anchor", func() any { return new(OAS3Document) },
			"{components: {schemas: {A: &a {allOf: [" + strings.Repeat("{not: *a},", 12) + "]}, " + func() string {
				var b strings.Builder
				for i := range 12 {
					fmt.Fprintf(&b, "S%d: {not: *a},", i)
				}
				return b.String()
			}() + "}}}"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Reading the text into nodes is most of what any decode costs, so
			// that is what the decode is held to.
			reading := allocatedBy(func() { require.NoError(t, yaml.Unmarshal([]byte(tt.input), new(yaml.Node))) })
			var err error
			out := tt.target()
			decoding := allocatedBy(func() { err = yaml.Unmarshal([]byte(tt.input), out) })
			require.Error(t, err)
			message := err.Error()
			assert.Contains(t, message, "value contains itself")
			assert.Less(t, len(message), 4000, "one refusal for each value that was asked for, not one for each path")
			assert.Less(t, decoding, reading+1<<20, "the anchor was entered: %d bytes for %d of input", decoding, len(tt.input))
		})
	}
}

// Anchors that each hold an alias of the next nest as deep as their depths
// added together, which no document could be written to, since the library
// stops the text at 10,000 levels. Decoding one level takes a few frames of
// stack, and enough levels end the process.
func TestYAMLNestingThroughAliasesIsBounded(t *testing.T) {
	var doc strings.Builder
	doc.WriteString("a0: &a0 {type: string}\n")
	for i := 1; i <= 12; i++ {
		fmt.Fprintf(&doc, "a%d: &a%d %s*a%d%s\n", i, i, strings.Repeat("{not: ", 1000), i-1, strings.Repeat("}", 1000))
	}
	var schemas map[string]*Schema
	err := yaml.Unmarshal([]byte(doc.String()), &schemas)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "nested deeper than 10000 levels")
	assert.NotNil(t, schemas["a9"], "nine thousand levels is within what the text itself may hold")
	assert.Nil(t, schemas["a12"])

	// The depth the text itself reaches is not refused.
	deep := strings.Repeat("{not: ", 9990) + "{}" + strings.Repeat("}", 9990)
	var schema Schema
	require.NoError(t, yaml.Unmarshal([]byte(deep), &schema))
}

// A mapping tagged as a null is still a mapping to the library when it arrives
// through a merge, and it reaches a struct's fields a different way than a
// plain one does.
func TestYAMLMergeOfATaggedMapping(t *testing.T) {
	var schema Schema
	require.NoError(t, yaml.Unmarshal([]byte(`{<<: !!null {type: string, items: {type: integer}}}`), &schema))
	assert.Equal(t, "string", schema.Type)
	assert.Equal(t, &Schema{Type: "integer"}, schema.Items)

	var list Schema
	require.NoError(t, yaml.Unmarshal([]byte(`{<<: [!!null {title: a}, {type: string}]}`), &list))
	assert.Equal(t, "a", list.Title)
	assert.Equal(t, "string", list.Type)

	var op Operation
	require.NoError(t, yaml.Unmarshal([]byte(`{<<: !!null {operationId: a, callbacks: {r: {$ref: x}}}}`), &op))
	assert.Equal(t, "a", op.OperationID)
	assert.Equal(t, map[string]*Reference{"r": {Ref: "x"}}, op.CallbackRefs)

	var components Components
	require.NoError(t, yaml.Unmarshal([]byte(`{<<: !!null {schemas: {A: {}}}}`), &components))
	assert.Contains(t, components.Schemas, "A")

	var doc OAS3Document
	require.NoError(t, yaml.Unmarshal([]byte(`{components: {schemas: {A: {<<: !!null {type: string}}}}}`), &doc))
	assert.Equal(t, "string", doc.Components.Schemas["A"].Type)
}

// A refusal names the parser type, never the type the decode is carried out in,
// whose name is the list of its fields: a key spelled two ways got 5.6 KB of it
// each time.
func TestYAMLRefusalsNameTheParserType(t *testing.T) {
	var doc strings.Builder
	doc.WriteString("x-k: [")
	for i := range 50 {
		fmt.Fprintf(&doc, "&k%d type,", i)
	}
	doc.WriteString("]\n")
	for i := range 50 {
		fmt.Fprintf(&doc, "*k%d : s\n", i)
	}
	for name, target := range map[string]any{"Schema": new(Schema), "Operation": new(Operation), "Components": new(Components)} {
		t.Run(name, func(t *testing.T) {
			input := doc.String()
			if name != "Schema" {
				input = strings.ReplaceAll(input, "type", "callbacks")
				input = strings.ReplaceAll(input, " : s", " : {}")
			}
			err := yaml.Unmarshal([]byte(input), target)
			require.Error(t, err)
			assert.Contains(t, err.Error(), "already set in type parser."+name)
			assert.Less(t, len(err.Error()), 50*120)
		})
	}

	// A keyword's schemas are read as a type of this package's own, which a
	// refusal does not name either, at the top or below it.
	for _, input := range []string{
		`{properties: [1], allOf: {a: 1}, not: [1]}`,
		`{not: {properties: [1], allOf: {a: 1}}}`,
		`{items: [{properties: [1], allOf: {a: 1}}]}`,
	} {
		err := yaml.Unmarshal([]byte(input), new(Schema))
		require.Error(t, err, input)
		assert.Contains(t, err.Error(), "into map[string]*parser.Schema", input)
		assert.Contains(t, err.Error(), "into []*parser.Schema", input)
		assert.NotContains(t, err.Error(), "yamlChecked", input)
	}

	// Many boolean schemas cost what they are, not a type name each.
	bools := []byte("{allOf: [" + strings.Repeat("true,", 2000) + "]}")
	reading := allocatedBy(func() { require.NoError(t, yaml.Unmarshal(bools, new(yaml.Node))) })
	var schema Schema
	decoding := allocatedBy(func() { require.NoError(t, yaml.Unmarshal(bools, &schema)) })
	assert.Len(t, schema.AllOf, 2000)
	assert.Less(t, decoding, reading+2000*2048)
}

// allocatedBy returns the bytes f allocates.
func allocatedBy(f func()) uint64 {
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	f()
	runtime.ReadMemStats(&after)
	return after.TotalAlloc - before.TotalAlloc
}

// Looking for an anchor that holds itself must not refuse an alias of a value
// that is merely written earlier, must not take longer than the document is
// large, and must not trust a tree to say which of its nodes are anchored.
func TestYAMLWalkBeforeDescending(t *testing.T) {
	t.Run("an anchor used beside itself is not held by itself", func(t *testing.T) {
		var schema Schema
		require.NoError(t, yaml.Unmarshal([]byte(`
properties:
  first: &shared {type: string, items: &inner {type: integer}}
  second: *shared
  third: {allOf: [*shared, *inner, *shared], not: *inner}
`), &schema))
		assert.Equal(t, schema.Properties["first"], schema.Properties["second"])
		assert.Len(t, schema.Properties["third"].AllOf, 3)
		assert.Equal(t, "integer", schema.Properties["third"].Not.Type)
	})

	t.Run("aliases that double forty times are looked over once each", func(t *testing.T) {
		var doc strings.Builder
		doc.WriteString("a0: &a0 {type: string}\n")
		for i := 1; i <= 40; i++ {
			fmt.Fprintf(&doc, "a%d: &a%d {allOf: [*a%d, *a%d]}\n", i, i, i-1, i-1)
		}
		var schemas map[string]*Schema
		err := yaml.Unmarshal([]byte(doc.String()), &schemas)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "excessive aliasing")
	})

	t.Run("an anchored scalar used twice", func(t *testing.T) {
		var schema Schema
		require.NoError(t, yaml.Unmarshal([]byte(`{title: &text t, description: *text, x-a: *text, x-b: [*text, *text]}`), &schema))
		assert.Equal(t, "t", schema.Description)
		assert.Equal(t, []any{"t", "t"}, schema.Extra["x-b"])
	})

	t.Run("an anchor met a second time counts its whole height", func(t *testing.T) {
		// The anchor has 4,000 levels below it along its first key and one
		// along its last. Used once near the top and once more further down, it
		// stays within the limit only while the second use is no more than
		// 6,000 levels down.
		doc := func(down int) string {
			return "{x-a: &a {x-deep: " + strings.Repeat("[", 4000) + strings.Repeat("]", 4000) + ", x-flat: 1}, " +
				"x-near: *a, x-far: " + strings.Repeat("[", down-1) + "*a" + strings.Repeat("]", down-1) + "}"
		}
		var schema Schema
		require.NoError(t, yaml.Unmarshal([]byte(doc(yamlMaxNesting-4000)), &schema))
		err := yaml.Unmarshal([]byte(doc(yamlMaxNesting-4000+1)), &schema)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "nested deeper than 10000 levels")
	})

	t.Run("a tree built by hand", func(t *testing.T) {
		// An alias of a node that does not say it is anchored, which a parse
		// never produces and a program may.
		held := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
		held.Content = []*yaml.Node{
			{Kind: yaml.ScalarNode, Tag: "!!str", Value: "not"},
			{Kind: yaml.AliasNode, Value: "a", Alias: held},
		}
		err := held.Decode(new(Schema))
		require.Error(t, err)
		assert.Contains(t, err.Error(), "anchor 'a' value contains itself")

		// An alias of itself, and one of nothing.
		self := &yaml.Node{Kind: yaml.AliasNode, Value: "s"}
		self.Alias = self
		root := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map", Content: []*yaml.Node{
			{Kind: yaml.ScalarNode, Tag: "!!str", Value: "not"}, self,
		}}
		err = root.Decode(new(Schema))
		require.Error(t, err)
		assert.Contains(t, err.Error(), "anchor 's' value contains itself")

		empty := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map", Content: []*yaml.Node{
			{Kind: yaml.ScalarNode, Tag: "!!str", Value: "x-a"}, {Kind: yaml.AliasNode, Value: "none"},
		}}
		// The library itself cannot decode this one, so only the walk is asked.
		var walk yamlWalk
		assert.Equal(t, 1, walk.height(empty, 0))
		assert.Nil(t, walk.self)
		assert.False(t, walk.deep)
	})

	t.Run("the limit on nesting is the library's own", func(t *testing.T) {
		// Exactly as deep as the text may be, with the last levels behind an
		// alias, and one level deeper.
		doc := func(levels int) string {
			return "a: &a " + strings.Repeat("{not: ", levels-5000) + "{}" + strings.Repeat("}", levels-5000) +
				"\nb: " + strings.Repeat("{not: ", 5000) + "*a" + strings.Repeat("}", 5000) + "\n"
		}
		var schemas map[string]*Schema
		require.NoError(t, yaml.Unmarshal([]byte(doc(yamlMaxNesting)), &schemas))
		err := yaml.Unmarshal([]byte(doc(yamlMaxNesting+1)), &schemas)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "nested deeper than 10000 levels")
	})
}

// A schema held by a schema is not looked over again: the look at the top has
// seen everything below. Looking again is visible in what it allocates once an
// alias is in reach, since each look that meets one keeps a map.
func TestYAMLSchemaHeldBySchemaIsNotLookedOverAgain(t *testing.T) {
	const depth = 60
	for name, level := range map[string]string{
		"a keyword's schema":     `{not: %s}`,
		"an entry of a map":      `{properties: {p: %s}}`,
		"an entry of a list":     `{allOf: [%s]}`,
		"a schema or bool field": `{additionalProperties: %s}`,
		"a tuple position":       `{items: [%s]}`,
		"all of them in turn":    `{if: {$defs: {d: {oneOf: [{items: [{items: %s}]}]}}}}`,
	} {
		t.Run(name, func(t *testing.T) {
			nest := func(leaf string) []byte {
				text := leaf
				for range depth {
					text = fmt.Sprintf(level, text)
				}
				return []byte(text)
			}
			allocations := func(text []byte) float64 {
				return testing.AllocsPerRun(5, func() {
					var schema Schema
					require.NoError(t, yaml.Unmarshal(text, &schema))
				})
			}
			plain := allocations(nest(`{x-a: [1], x-b: [1]}`))
			aliased := allocations(nest(`{x-a: &a [1], x-b: *a}`))
			assert.Less(t, aliased-plain, float64(depth)/2,
				"an alias at the bottom cost %v allocations more, over %d levels", aliased-plain, depth)
		})
	}
}

// What a held schema decodes to is what a schema at the top decodes to.
func TestYAMLSchemaHeldBySchemaDecodesAsOne(t *testing.T) {
	const inner = `{type: object, items: {type: string}, additionalProperties: false, discriminator: kind, x-a: 1}`
	var want Schema
	require.NoError(t, yaml.Unmarshal([]byte(inner), &want))

	var got Schema
	require.NoError(t, yaml.Unmarshal([]byte(`
not: `+inner+`
properties: {p: `+inner+`, q: true, r: }
allOf: [`+inner+`, false]
items: [`+inner+`]
`), &got))

	assert.Equal(t, &want, got.Not)
	require.Len(t, got.Properties, 3)
	assert.Equal(t, &want, got.Properties["p"])
	assert.Equal(t, &Schema{BoolForm: ptrTo(true)}, got.Properties["q"])
	assert.Nil(t, got.Properties["r"])
	assert.Equal(t, []*Schema{&want, {BoolForm: ptrTo(false)}}, got.AllOf)
	assert.Equal(t, []*Schema{&want}, got.Items)

	var refused Schema
	err := yaml.Unmarshal([]byte(`{title: kept, not: {properties: {p: [1]}}}`), &refused)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "parser.Alias")
	assert.Equal(t, Schema{}, refused)
}

func ptrTo[T any](v T) *T { return &v }

// An anchor nothing aliases costs the look nothing, however many there are.
func TestYAMLWalkKeepsOnlyWhatAnAliasLedTo(t *testing.T) {
	var document yaml.Node
	require.NoError(t, yaml.Unmarshal([]byte(`{a: &a [1], b: &b {c: &c [2]}, d: *c}`), &document))
	root := document.Content[0]

	var walk yamlWalk
	walk.height(root, 0)
	assert.Nil(t, walk.self)
	assert.False(t, walk.deep)
	assert.Len(t, walk.heights, 1)

	var none yaml.Node
	require.NoError(t, yaml.Unmarshal([]byte(`{a: &a [1], b: &b {c: &c [2]}}`), &none))
	walk = yamlWalk{}
	walk.height(none.Content[0], 0)
	assert.Nil(t, walk.heights)
}

// Another YAML library that knows the function style calls these methods and
// hands the probe no node. Each type then decodes its fields as declared, and
// none returns having decoded nothing.
func TestYAMLCalledByAnotherLibrary(t *testing.T) {
	// The other library, as far as these methods can tell: it fills what it is
	// given from the text, knows nothing of the probe, and cannot fill a field
	// of this library's nodes.
	another := func(text string) func(any) error {
		return func(v any) error {
			if _, ok := v.(*yamlNodeProbe); ok {
				return nil
			}
			if rest := reflect.ValueOf(v).Elem().FieldByName("Rest"); rest.IsValid() {
				return errors.New("cannot fill a node")
			}
			return yaml.Unmarshal([]byte(text), v)
		}
	}
	// The same library told to refuse a key no field takes: the probe has no
	// field, so it is refused, by name.
	strict := func(text string) func(any) error {
		return func(v any) error {
			if _, ok := v.(*yamlNodeProbe); ok {
				return errors.New("line 1: field type not found in type parser.yamlNodeProbe")
			}
			return another(text)(v)
		}
	}
	for name, library := range map[string]func(string) func(any) error{"plain": another, "strict": strict} {
		var schema Schema
		require.NoError(t, schema.UnmarshalYAML(library(`{type: object, title: T}`)), name)
		assert.Equal(t, Schema{Type: "object", Title: "T"}, schema, name)

		var discriminator Discriminator
		require.NoError(t, discriminator.UnmarshalYAML(library(`{propertyName: kind}`)), name)
		assert.Equal(t, Discriminator{PropertyName: "kind"}, discriminator, name)

		var operation Operation
		require.NoError(t, operation.UnmarshalYAML(library(`{operationId: op}`)), name)
		assert.Equal(t, "op", operation.OperationID, name)

		var components Components
		require.NoError(t, components.UnmarshalYAML(library(`{x-a: 1}`)), name)
		assert.Equal(t, map[string]any{"x-a": 1}, components.Extra, name)

		var encoding Encoding
		require.NoError(t, encoding.UnmarshalYAML(library(`{contentType: text/plain}`)), name)
		assert.Equal(t, "text/plain", encoding.ContentType, name)

		// A default that is not written as text is the text such a library
		// makes of it, as it was before these methods could be called by one.
		var port ServerVariable
		require.NoError(t, port.UnmarshalYAML(library(`{default: 8443}`)), name)
		assert.Equal(t, ServerVariable{Default: "8443"}, port, name)
	}

	// Any other refusal of the probe is this library's, and is returned.
	refused := errors.New("yaml: document contains excessive aliasing")
	err := new(Schema).UnmarshalYAML(func(any) error { return refused })
	assert.Same(t, refused, err)

	var schema Schema
	require.NoError(t, schema.UnmarshalYAML(another(`{type: object, title: T}`)))
	assert.Equal(t, Schema{Type: "object", Title: "T"}, schema)

	var operation Operation
	require.NoError(t, operation.UnmarshalYAML(another(`{operationId: op}`)))
	assert.Equal(t, Operation{OperationID: "op"}, operation)

	var components Components
	require.NoError(t, components.UnmarshalYAML(another(`{x-a: 1}`)))
	assert.Equal(t, Components{Extra: map[string]any{"x-a": 1}}, components)

	var discriminator Discriminator
	require.NoError(t, discriminator.UnmarshalYAML(another(`{propertyName: kind}`)))
	assert.Equal(t, Discriminator{PropertyName: "kind"}, discriminator)

	var response Response
	require.NoError(t, response.UnmarshalYAML(another(`{description: "", x-a: 1}`)))
	assert.Equal(t, Response{Extra: map[string]any{"x-a": 1}}, response)

	var server Server
	require.NoError(t, server.UnmarshalYAML(another(`{url: u, variables: {port: }}`)))
	assert.Equal(t, "u", server.URL)
	assert.Contains(t, server.Variables, "port")

	var variable ServerVariable
	require.NoError(t, variable.UnmarshalYAML(another(`{default: d, x-a: 1}`)))
	assert.Equal(t, ServerVariable{Default: "d", Extra: map[string]any{"x-a": 1}}, variable)

	var encoding Encoding
	require.NoError(t, encoding.UnmarshalYAML(another(`{contentType: text/plain}`)))
	assert.Equal(t, Encoding{ContentType: "text/plain"}, encoding)

	// A refusal of the second read by a caller that does hand over a node, as
	// this library does, is still returned.
	refusing := func(v any) error {
		if probe, ok := v.(*yamlNodeProbe); ok {
			probe.node = &yaml.Node{Kind: yaml.MappingNode}
			return nil
		}
		return another(`{description: "", default: d}`)(v)
	}
	require.EqualError(t, new(Response).UnmarshalYAML(refusing), "cannot fill a node")
	require.EqualError(t, new(ServerVariable).UnmarshalYAML(refusing), "cannot fill a node")
}

// A refusal is reworded once, by the schema that got it, not again by every
// schema above that one.
func TestYAMLRefusalsAreRewordedOnce(t *testing.T) {
	const depth, faults = 300, 3000
	text := []byte(strings.Repeat("{not: ", depth) + "{allOf: [" + strings.Repeat("1,", faults) + "]}" + strings.Repeat("}", depth))
	var err error
	allocated := allocatedBy(func() { err = yaml.Unmarshal(text, new(Schema)) })
	require.Error(t, err)
	assert.Equal(t, faults, strings.Count(err.Error(), "cannot construct !!int `1` into parser.Alias"))
	assert.Less(t, allocated, uint64(24<<20))

	// Only the type a refusal names is reworded, never what the document wrote.
	err = yaml.Unmarshal([]byte(`{not: {parser.yamlCheckedSchema: 1, parser.yamlCheckedSchema: 2}}`), new(Schema))
	require.Error(t, err)
	assert.Contains(t, err.Error(), `"parser.yamlCheckedSchema"`)

	// A refusal the library could be asked about by type still can be.
	err = yaml.Unmarshal([]byte(`{not: {properties: [1]}}`), new(Schema))
	var list *yaml.LoadErrors
	require.ErrorAs(t, err, &list)
	require.Len(t, list.Errors, 1)
	assert.Equal(t, "cannot construct !!seq into map[string]*parser.Schema", list.Errors[0].Err.Error())
	assert.EqualError(t, errors.Unwrap(list.Errors[0].Err), "cannot construct !!seq into map[string]*parser.Schema")
}

// A schema's maps and lists are handed over under the type Schema declares
// with no copy, so they have to behave as that type in every later use.
func TestYAMLHeldSchemasAreOrdinaryValues(t *testing.T) {
	var schema Schema
	require.NoError(t, yaml.Unmarshal([]byte(`{properties: {a: {type: string}, b: {not: {type: integer}}}, allOf: [{title: one}], not: {title: n}}`), &schema))
	assert.Equal(t, reflect.TypeFor[map[string]*Schema](), reflect.TypeOf(schema.Properties))
	assert.Equal(t, reflect.TypeFor[[]*Schema](), reflect.TypeOf(schema.AllOf))

	kept := schema.Properties["b"].Not // an inner pointer, the only thing kept of b
	for i := range 2000 {
		schema.Properties[fmt.Sprintf("p%d", i)] = &Schema{Title: fmt.Sprint(i)}
		schema.AllOf = append(schema.AllOf, &Schema{Title: fmt.Sprint(i)})
	}
	delete(schema.Properties, "b")
	runtime.GC()
	clone := maps.Clone(schema.Properties)
	for i := 0; i < 2000; i += 2 {
		delete(schema.Properties, fmt.Sprintf("p%d", i))
	}
	runtime.GC()

	assert.Len(t, schema.Properties, 1001)
	assert.Len(t, clone, 2001)
	assert.Equal(t, "string", schema.Properties["a"].Type)
	assert.Equal(t, "1999", schema.Properties["p1999"].Title)
	assert.Equal(t, "integer", kept.Type)
	assert.Len(t, schema.AllOf, 2001)
	assert.Equal(t, "one", schema.AllOf[0].Title)
	assert.True(t, schema.DeepCopy().Equals(&schema))
}

// A caller may let a key be written twice, and the library then hands the field
// to its method twice. The second reading replaces the first whole.
func TestYAMLCallbacksWrittenTwice(t *testing.T) {
	var operation Operation
	require.NoError(t, yaml.Load([]byte(`
callbacks: {a: {$ref: x}, b: {$ref: y}}
callbacks: {a: {/x: {}}}
`), &operation, yaml.WithUniqueKeys(false)))
	assert.Equal(t, map[string]*Callback{"a": {"/x": {}}}, operation.Callbacks)
	assert.Nil(t, operation.CallbackRefs)
}

// The same for a discriminator written as a mapping and then as a string.
func TestYAMLDiscriminatorWrittenTwice(t *testing.T) {
	var schema Schema
	require.NoError(t, yaml.Load([]byte(`
discriminator: {propertyName: p, mapping: {a: b}, x-q: 1}
discriminator: petType
`), &schema, yaml.WithUniqueKeys(false)))
	assert.Equal(t, &Discriminator{PropertyName: "petType", StringForm: true}, schema.Discriminator)
}

// The types a field is read as are this package's own, and a refusal names the
// type the field is declared with.
func TestYAMLRefusalsNameTheDeclaredFieldType(t *testing.T) {
	for input, named := range map[string]string{
		`{callbacks: !!null [a]}`:     "into map[string]*parser.Callback",
		`{callbacks: {a: !!null {}}}`: "into *parser.Callback",
	} {
		for _, target := range []any{new(Operation), new(Components)} {
			err := yaml.Unmarshal([]byte(input), target)
			require.Error(t, err, input)
			assert.Contains(t, err.Error(), named, input)
			assert.NotContains(t, err.Error(), "parser.yaml", input)
		}
	}
	err := yaml.Unmarshal([]byte(`{items: !!null [a]}`), new(Schema))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "into interface {}")
	assert.NotContains(t, err.Error(), "parser.yaml")
}
