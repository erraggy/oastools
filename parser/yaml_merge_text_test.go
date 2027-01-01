package parser

import (
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v4"
	"go.yaml.in/yaml/v4/plugin/mergekey"
)

// A plain `<<` that is a value is the text written for a caller who decodes
// into a parser type that has an UnmarshalYAML method, as it is for a parse.
func TestYAMLUnmarshalKeepsAMergeMarkThatIsNoKey(t *testing.T) {
	tests := map[string]struct {
		text       string
		into, want any
	}{
		"schema": {
			`{type: string, enum: [<<, a, null], default: <<, example: [<<, {b: <<}], const: <<, examples: [<<], x-a: <<}`,
			&Schema{}, &Schema{
				Type: "string", Enum: []any{"<<", "a", nil}, Default: "<<", Const: "<<", Examples: []any{"<<"},
				Example: []any{"<<", map[string]any{"b": "<<"}}, Extra: map[string]any{"x-a": "<<"},
			},
		},
		"schema below a schema": {
			`{properties: {a: {default: <<}}, items: {enum: [<<]}, allOf: [{const: <<}]}`,
			&Schema{}, &Schema{
				Properties: map[string]*Schema{"a": {Default: "<<"}},
				Items:      &Schema{Enum: []any{"<<"}},
				AllOf:      []*Schema{{Const: "<<"}},
			},
		},
		"schema beside schemas": {
			`{items: [{title: t}], additionalProperties: false, default: <<}`,
			&Schema{}, &Schema{Items: []*Schema{{Title: "t"}}, AdditionalProperties: false, Default: "<<"},
		},
		"where a schema belongs": {`{items: <<}`, &Schema{}, &Schema{Items: "<<"}},
		"quoted":                 {`{default: "<<", enum: ['<<']}`, &Schema{}, &Schema{Default: "<<", Enum: []any{"<<"}}},
		"tagged":                 {`{default: !!merge other}`, &Schema{}, &Schema{Default: "other"}},
		"through an alias": {
			`{x-t: &t <<, default: *t, x-l: &l [*t], enum: *l}`,
			&Schema{}, &Schema{
				Default: "<<", Enum: []any{"<<"},
				Extra: map[string]any{"x-t": "<<", "x-l": []any{"<<"}},
			},
		},
		"merged in": {
			`{x-b: &b {default: <<, title: merged}, x-c: &c {example: <<}, <<: [*b, *c], title: own}`,
			&Schema{}, &Schema{
				Title: "own", Default: "<<", Example: "<<",
				Extra: map[string]any{"x-b": map[string]any{"default": "<<", "title": "merged"}, "x-c": map[string]any{"example": "<<"}},
			},
		},
		"under the key of no field": {`{-: <<}`, &Operation{}, &Operation{Extra: map[string]any{"-": "<<"}}},
		"key beside a typed one":    {`{title: <<, type: <<, enum: <<, x-a: 1}`, &Schema{}, &Schema{Title: "<<", Type: "<<", Extra: map[string]any{"x-a": 1}}},
		"merged from one":           {`{<<: {default: <<}}`, &Schema{}, &Schema{Default: "<<"}},
		"merged through another":    {`{<<: {title: t, <<: {default: <<}}}`, &Schema{}, &Schema{Title: "t", Default: "<<"}},
		"merged from a list":        {`{<<: [{title: t}, {default: <<}]}`, &Schema{}, &Schema{Title: "t", Default: "<<"}},
		"under an alias key":        {`{title: &description q, *description : <<}`, &Schema{}, &Schema{Title: "q", Extra: map[string]any{"q": "<<"}}},
		"under an alias of one":     {`{title: &m <<, *m : [<<]}`, &Schema{}, &Schema{Title: "<<", Extra: map[string]any{"<<": []any{"<<"}}}},
		"where a list belongs":      {`{enum: <<, title: t}`, &Schema{}, &Schema{Title: "t"}},
		"under keys that are no text": {
			`{example: {1: [<<], 2.5: <<, true: <<, a: <<, ~: <<}}`,
			&Schema{}, &Schema{Example: map[any]any{1: []any{"<<"}, 2.5: "<<", true: "<<", "a": "<<", nil: "<<"}},
		},
		"beside a null key": {`{~: x, x-a: <<}`, &Schema{}, &Schema{Extra: map[string]any{"x-a": "<<"}}},
		"under keys in base64": {
			`{example: {!!binary YQ==: <<, b: <<}, !!binary eC1h: [<<]}`,
			&Schema{}, &Schema{Example: map[any]any{"a": "<<", "b": "<<"}, Extra: map[string]any{"x-a": []any{"<<"}}},
		},
		"response examples": {
			`{description: d, examples: {application/json: <<, b: [<<, 1]}}`,
			&Response{}, &Response{Description: "d", Examples: map[string]any{"application/json": "<<", "b": []any{"<<", 1}}},
		},
		"merged in and replaced": {`{<<: {default: <<}, default: own}`, &Schema{}, &Schema{Default: "own"}},
		"beside a merge in the value": {
			`{example: {<<: {a: <<, b: 1}, b: 2, c: [<<]}}`,
			&Schema{}, &Schema{Example: map[string]any{"a": "<<", "b": 2, "c": []any{"<<"}}},
		},
		"beside every kind of value": {
			`{example: [<<, 1, 1.5, true, ~, 2024-01-02, !!binary aGk=, [], {}, {1: <<, a: ~}]}`,
			&Schema{}, &Schema{Example: []any{
				"<<", 1, 1.5, true, nil, mustYAML(t, `2024-01-02`), "hi", []any{}, map[string]any{}, map[any]any{1: "<<", "a": nil},
			}},
		},
		"discriminator": {
			`{propertyName: <<, mapping: {a: <<}, x-a: [<<]}`,
			&Discriminator{}, &Discriminator{PropertyName: "<<", Mapping: map[string]string{"a": "<<"}, Extra: map[string]any{"x-a": []any{"<<"}}},
		},
		"operation": {
			`{summary: <<, tags: [<<], x-a: <<}`,
			&Operation{}, &Operation{Summary: "<<", Tags: []string{"<<"}, Extra: map[string]any{"x-a": "<<"}},
		},
		"components": {
			`{schemas: {A: {default: <<}}, x-a: {b: <<}}`,
			&Components{}, &Components{
				Schemas: map[string]*Schema{"A": {Default: "<<"}},
				Extra:   map[string]any{"x-a": map[string]any{"b": "<<"}},
			},
		},
		"response": {
			`{description: <<, x-a: <<}`,
			&Response{}, &Response{Description: "<<", Extra: map[string]any{"x-a": "<<"}},
		},
		"response with an empty description": {
			`{description: "", x-a: <<}`,
			&Response{}, &Response{EmptyDescription: true, Extra: map[string]any{"x-a": "<<"}},
		},
		"responses": {
			`{"200": {description: <<, x-a: <<}, x-b: [<<], x-c: 1, x-d: ~}`,
			&Responses{}, &Responses{
				Codes: map[string]*Response{"200": {Description: "<<", Extra: map[string]any{"x-a": "<<"}}},
				Extra: map[string]any{"x-b": []any{"<<"}, "x-c": 1, "x-d": nil},
			},
		},
		"responses with a merge key": {
			`{<<: {x-a: <<}, x-b: <<}`,
			&Responses{}, &Responses{Codes: map[string]*Response{}, Extra: map[string]any{"x-a": "<<", "x-b": "<<"}},
		},
		"server": {
			`{url: <<, variables: {a: {default: <<, enum: [<<], x-a: <<}}, x-a: <<}`,
			&Server{}, &Server{
				URL:       "<<",
				Variables: map[string]ServerVariable{"a": {Default: "<<", Enum: []string{"<<"}, Extra: map[string]any{"x-a": "<<"}}},
				Extra:     map[string]any{"x-a": "<<"},
			},
		},
		"encoding": {
			`{contentType: <<, x-a: <<}`,
			&Encoding{}, &Encoding{ContentType: "<<", Extra: map[string]any{"x-a": "<<"}},
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			require.NoError(t, yaml.Unmarshal([]byte(tt.text), tt.into))
			assert.Equal(t, tt.want, tt.into)
		})
	}
}

func mustYAML(t *testing.T, text string) any {
	t.Helper()
	var value any
	require.NoError(t, yaml.Unmarshal([]byte(text), &value))
	return value
}

// A node tree is the caller's: decoding it changes nothing in it, so several
// goroutines may decode one at the same time.
func TestYAMLMergeMarkLeavesTheTreeAlone(t *testing.T) {
	var root yaml.Node
	require.NoError(t, yaml.Unmarshal([]byte(`{x-t: &t <<, default: *t, enum: [<<]}`), &root))

	var wait sync.WaitGroup
	schemas := make([]Schema, 4)
	errs := make([]error, len(schemas))
	for i := range schemas {
		wait.Go(func() { errs[i] = root.Decode(&schemas[i]) })
	}
	wait.Wait()
	for i := range schemas {
		require.NoError(t, errs[i])
		assert.Equal(t, "<<", schemas[i].Default)
		assert.Equal(t, []any{"<<"}, schemas[i].Enum)
	}
	assert.Equal(t, "!!merge", root.Content[0].Content[1].Tag)
	assert.Equal(t, yaml.AliasNode, root.Content[0].Content[3].Kind)
}

// A node built in Go may leave its tag for the library to work out.
func TestYAMLMergeMarkInATreeBuiltInGo(t *testing.T) {
	text := func(value string, style yaml.Style) *yaml.Node {
		return &yaml.Node{Kind: yaml.ScalarNode, Value: value, Style: style}
	}
	node := &yaml.Node{Kind: yaml.MappingNode, Content: []*yaml.Node{
		text("default", 0), text("<<", 0),
		text("example", 0), text("<<", yaml.DoubleQuotedStyle),
		text("enum", 0), {Kind: yaml.SequenceNode, Content: []*yaml.Node{text("<<", yaml.DoubleQuotedStyle), text("<<", 0)}},
	}}
	var schema Schema
	require.NoError(t, node.Decode(&schema))
	assert.Equal(t, Schema{Default: "<<", Example: "<<", Enum: []any{"<<", "<<"}}, schema)
}

// A list that is shorter than its node for another reason is left as it is.
func TestYAMLMergeMarkInAListOfAnotherLength(t *testing.T) {
	var root yaml.Node
	require.NoError(t, yaml.Unmarshal([]byte(`[<<, a, b]`), &root))
	assert.Equal(t, []any{"a"}, yamlWithMergeText(root.Content[0], []any{"a"}))
}

// A list or an object tagged as a null beside a `<<`, or around one, is read as
// the library reads it into an `any`.
func TestYAMLMergeMarkBesideACollectionTaggedAsNull(t *testing.T) {
	tests := map[string]any{
		`{default: <<, example: !!null {a: <<}}`:            map[string]any{"a": "<<"},
		`{default: <<, example: [!!null [<<, 1]]}`:          []any{[]any{"<<", 1}},
		`{x-n: &n !!null {a: 1}, default: <<, example: *n}`: map[string]any{"a": 1},
	}
	for text, example := range tests {
		var schema Schema
		require.NoError(t, yaml.Unmarshal([]byte(text), &schema), text)
		assert.Equal(t, example, schema.Example, text)
		assert.Equal(t, "<<", schema.Default, text)
	}
}

// An anchor that holds itself is no matter in a value that is never built, here
// because the server's own key replaces it.
func TestYAMLMergeMarkBesideAnAnchorTheMergeLeavesOut(t *testing.T) {
	var server Server
	require.NoError(t, yaml.Unmarshal([]byte(`{<<: {x-a: &a [*a]}, x-a: <<, url: u}`), &server))
	assert.Equal(t, Server{URL: "u", Extra: map[string]any{"x-a": "<<"}}, server)
}

// Putting the text back builds nothing again, so a document that uses a list
// many times through an alias is as far from the library's limit as before.
func TestYAMLMergeMarkCountsNoValueTwice(t *testing.T) {
	const uses = 600
	for _, entry := range []string{"a", "<<"} {
		text := "x-e: &e [" + entry + strings.Repeat(", b", 499) + "]\nallOf:\n" + strings.Repeat("  - {enum: *e}\n", uses)
		var schema Schema
		require.NoError(t, yaml.Unmarshal([]byte(text), &schema), entry)
		require.Len(t, schema.AllOf, uses)
		require.Len(t, schema.AllOf[uses-1].Enum, 500)
		assert.Equal(t, entry, schema.AllOf[uses-1].Enum[0])
	}
}

// A caller who refuses unknown fields gets the text back too.
func TestYAMLMergeMarkWithKnownFields(t *testing.T) {
	var schema Schema
	require.NoError(t, yaml.Load([]byte(`{title: t, default: <<, x-a: 1}`), &schema, yaml.WithKnownFields(true)))
	assert.Equal(t, Schema{Title: "t", Default: "<<", Extra: map[string]any{"x-a": 1}}, schema)
}

// Aliases that multiply are refused with a `<<` at the bottom as they are with
// any other text there, and no later for what was built on the way.
func TestYAMLMergeMarkBelowMultiplyingAliases(t *testing.T) {
	build := func(leaf string) string {
		var text strings.Builder
		text.WriteString("x-0: &a0 [" + leaf + "]\n")
		for i := 1; i < 12; i++ {
			before := "*a" + string(rune('a'+i-2))
			if i == 1 {
				before = "*a0"
			}
			text.WriteString("x-" + string(rune('a'+i-1)) + ": &a" + string(rune('a'+i-1)) + " [" + strings.Repeat(before+", ", 9) + before + "]\n")
		}
		text.WriteString("default: *ak\n")
		return text.String()
	}
	for _, leaf := range []string{"a", "<<"} {
		var err error
		allocated := allocatedBy(func() { err = yaml.Unmarshal([]byte(build(leaf)), new(Schema)) })
		require.ErrorContains(t, err, "excessive aliasing", leaf)
		assert.Less(t, allocated, uint64(512<<20), leaf)
	}
}

// An object merging more than the library lets a decoder expand in a document
// that holds nothing else is as good as any other.
func TestYAMLMergeMarkBesideALargeMerge(t *testing.T) {
	var shared strings.Builder
	shared.WriteString("x-b: &b {default: <<")
	for i := range 250 {
		fmt.Fprintf(&shared, ", x-%d: v", i)
	}
	shared.WriteString("}\n")

	var inside Schema
	require.NoError(t, yaml.Unmarshal([]byte(shared.String()+"example: {<<: *b, own: <<}\n"), &inside))
	example, ok := inside.Example.(map[string]any)
	require.True(t, ok)
	assert.Len(t, example, 252)
	assert.Equal(t, "<<", example["own"])
	assert.Equal(t, "<<", example["default"])

	var merged Schema
	require.NoError(t, yaml.Unmarshal([]byte(shared.String()+"<<: *b\n"), &merged))
	assert.Equal(t, "<<", merged.Default)
	assert.Len(t, merged.Extra, 251)
}

// Where the nodes cannot say what the library built, its reading stands: nothing
// is added to it, lost from it or exchanged, and nothing fails.
func TestYAMLMergeMarkLeavesWhatItCannotTell(t *testing.T) {
	repeats := yaml.WithUniqueKeys(false)
	tests := map[string]struct {
		text    string
		into    any
		options []yaml.Option
		want    any
	}{
		"a key that equals no other":    {`{example: {.nan: [1]}}`, &Schema{}, nil, nil},
		"a time with a zone of its own": {`{example: {2024-01-02T03:04:05+05:30: [1]}}`, &Schema{}, nil, nil},
		"one key spelled two ways":      {`{example: {0x1: [], 1: <<}}`, &Schema{}, nil, &Schema{Example: map[any]any{1: []any{}}}},
		"a key and an alias of it":      {`{example: {&k a: 1, *k : <<}}`, &Schema{}, nil, &Schema{Example: map[string]any{"a": 1}}},
		"a null for the examples": {
			`{description: d, x-a: 1, examples: {a: [1]}, examples: ~}`, &Response{}, []yaml.Option{repeats},
			&Response{Description: "d", Extra: map[string]any{"x-a": 1}},
		},
		"a merge the library leaves out": {
			`{url: u, x-a: 1, <<: &a {<<: [*a, *a]}, <<: {}}`, &Server{}, []yaml.Option{repeats},
			&Server{URL: "u", Extra: map[string]any{"x-a": 1}},
		},
		"a default replaced by a null": {
			`{default: a, default: ~}`, &ServerVariable{}, []yaml.Option{repeats}, &ServerVariable{DefaultAbsent: true},
		},
		"a key that is an alias of a merge key": {
			`{title: &m <<, example: {*m : <<, 1: 2}}`, &Schema{}, nil, &Schema{Title: "<<", Example: map[any]any{1: 2}},
		},
		"no merges into a field": {
			`{<<: {default: <<}}`, &Schema{}, []yaml.Option{yaml.WithPlugin(mergekey.New(mergekey.WithDisable(true)))},
			&Schema{Extra: map[string]any{"<<": map[string]any{"default": "<<"}}},
		},
		"no merges into a default": {
			`{<<: {default: <<}}`, &ServerVariable{}, []yaml.Option{yaml.WithPlugin(mergekey.New(mergekey.WithDisable(true)))},
			&ServerVariable{DefaultAbsent: true, Extra: map[string]any{"<<": map[string]any{"default": "<<"}}},
		},
		"no merges into the examples": {
			`{description: d, <<: {examples: {a: <<}}}`, &Response{}, []yaml.Option{yaml.WithPlugin(mergekey.New(mergekey.WithDisable(true)))},
			&Response{Description: "d", Extra: map[string]any{"<<": map[string]any{"examples": map[string]any{"a": "<<"}}}},
		},
		"examples that were never built": {
			`{description: d, <<: {examples: ~}, <<: {examples: {a: <<}}, x-a: 1}`, &Response{},
			[]yaml.Option{repeats, yaml.WithPlugin(mergekey.New(mergekey.WithMultiple("combine")))},
			&Response{Description: "d", Extra: map[string]any{"x-a": 1}},
		},
		"a field written twice": {`{default: <<, default: ~}`, &Schema{}, []yaml.Option{repeats}, &Schema{}},
		"no merges, and as many extensions as the mapping below has": {
			`{<<: {default: <<, x-a: 1}}`, &Schema{}, []yaml.Option{yaml.WithPlugin(mergekey.New(mergekey.WithDisable(true)))},
			&Schema{Extra: map[string]any{"<<": map[string]any{"default": "<<", "x-a": 1}}},
		},
		"no merges, and as many keys beside a default": {
			`{<<: {default: <<, x-a: 1}}`, &ServerVariable{}, []yaml.Option{yaml.WithPlugin(mergekey.New(mergekey.WithDisable(true)))},
			&ServerVariable{DefaultAbsent: true, Extra: map[string]any{"<<": map[string]any{"default": "<<", "x-a": 1}}},
		},
		"a merged null that the last wins over a field": {
			`{default: <<, <<: {default: ~}}`, &Schema{}, []yaml.Option{yaml.WithPlugin(mergekey.New(mergekey.WithConflicts("last")))},
			&Schema{},
		},
		"a merged null that the last wins over an extension": {
			`{x-a: <<, <<: {x-a: ~}}`, &Schema{}, []yaml.Option{yaml.WithPlugin(mergekey.New(mergekey.WithConflicts("last")))},
			&Schema{Extra: map[string]any{"x-a": nil}},
		},
		"a merged null that the last wins over a list": {
			`{enum: [<<], <<: {enum: ~}}`, &Schema{}, []yaml.Option{yaml.WithPlugin(mergekey.New(mergekey.WithConflicts("last")))},
			&Schema{},
		},
		"a merged null behind an alias": {
			`{x-n: &n ~, default: <<, <<: {default: *n}}`, &Schema{}, []yaml.Option{yaml.WithPlugin(mergekey.New(mergekey.WithConflicts("last")))},
			&Schema{Extra: map[string]any{"x-n": nil}},
		},
		"a merged null that the last wins over a default": {
			`{default: <<, <<: {default: ~}}`, &ServerVariable{}, []yaml.Option{yaml.WithPlugin(mergekey.New(mergekey.WithConflicts("last")))},
			&ServerVariable{DefaultAbsent: true},
		},
		"a key written again as a null": {
			`{example: {a: <<, a: ~}}`, &Schema{}, []yaml.Option{repeats}, &Schema{Example: map[string]any{"a": nil}},
		},
		"a list written twice": {
			`{enum: [<<, b], enum: [c, <<]}`, &Schema{}, []yaml.Option{repeats}, &Schema{Enum: []any{"c"}},
		},
		"an extension written twice": {
			`{x-a: [<<, b], x-a: [c, <<]}`, &Schema{}, []yaml.Option{repeats}, &Schema{Extra: map[string]any{"x-a": []any{"c"}}},
		},
		"an entry written twice": {
			`{example: {a: <<, a: ~, b: [<<, 1], b: [2, <<]}}`, &Schema{}, []yaml.Option{repeats},
			&Schema{Example: map[string]any{"a": nil, "b": []any{2}}},
		},
		"a list in an object written twice": {
			`{example: {b: [<<, 1], b: [2, <<]}}`, &Schema{}, []yaml.Option{repeats},
			&Schema{Example: map[string]any{"b": []any{2}}},
		},
		"all merges": {
			`{example: {<<: {a: <<}, <<: {b: 1}}}`, &Schema{},
			[]yaml.Option{repeats, yaml.WithPlugin(mergekey.New(mergekey.WithMultiple("combine")))},
			&Schema{Example: map[string]any{"b": 1}},
		},
		"two merges into an object": {
			`{example: {<<: {a: 1}, <<: {a: [<<]}}}`, &Schema{}, []yaml.Option{repeats},
			&Schema{Example: map[string]any{"a": []any{}}},
		},
		"a null of the first of two merges": {
			`{default: <<, <<: {default: ~}, <<: {}}`, &Schema{},
			[]yaml.Option{yaml.WithPlugin(mergekey.New(mergekey.WithMultiple("combine"), mergekey.WithConflicts("last")))},
			&Schema{},
		},
		"a null of the first of two merges further in": {
			`{default: <<, <<: {<<: {default: ~}, <<: {}}}`, &Schema{},
			[]yaml.Option{yaml.WithPlugin(mergekey.New(mergekey.WithMultiple("combine"), mergekey.WithConflicts("last")))},
			&Schema{},
		},
		"an entry written twice beside a merge": {
			`{example: {<<: {c: 1}, b: [<<, 1], b: [2, <<]}}`, &Schema{}, []yaml.Option{repeats},
			&Schema{Example: map[string]any{"b": []any{2}, "c": 1}},
		},
		"no merges, and an extension written twice": {
			`{x-a: 1, x-a: 2, <<: {default: <<}}`, &Schema{}, []yaml.Option{repeats, yaml.WithPlugin(mergekey.New(mergekey.WithDisable(true)))},
			&Schema{Extra: map[string]any{"<<": map[string]any{"default": "<<"}, "x-a": 2}},
		},
		"no merges, and an entry written twice": {
			`{example: {c: 1, c: 2, <<: {b: <<}}}`, &Schema{}, []yaml.Option{repeats, yaml.WithPlugin(mergekey.New(mergekey.WithDisable(true)))},
			&Schema{Example: map[string]any{"<<": map[string]any{"b": "<<"}, "c": 2}},
		},
		"no merges, and an extension called as the merge key": {
			`{<<: {"<<": 1, default: <<}}`, &Schema{}, []yaml.Option{yaml.WithPlugin(mergekey.New(mergekey.WithDisable(true)))},
			&Schema{Extra: map[string]any{"<<": map[string]any{"<<": 1, "default": "<<"}}},
		},
		"no merges, and an entry called as the merge key": {
			`{example: {<<: {"<<": 1, b: <<}}}`, &Schema{}, []yaml.Option{yaml.WithPlugin(mergekey.New(mergekey.WithDisable(true)))},
			&Schema{Example: map[string]any{"<<": map[string]any{"<<": 1, "b": "<<"}}},
		},
		"no merges": {
			`{example: {<<: {a: [1]}}}`, &Schema{}, []yaml.Option{yaml.WithPlugin(mergekey.New(mergekey.WithDisable(true)))},
			&Schema{Example: map[string]any{"<<": map[string]any{"a": []any{1}}}},
		},
		"the last merge wins": {
			`{example: {<<: {a: ~}, a: <<}}`, &Schema{}, []yaml.Option{yaml.WithPlugin(mergekey.New(mergekey.WithConflicts("last")))},
			&Schema{Example: map[string]any{"a": nil}},
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			require.NoError(t, yaml.Load([]byte(tt.text), tt.into, tt.options...))
			if tt.want == nil { // a key that is not equal to itself when read again
				schema, ok := tt.into.(*Schema)
				require.True(t, ok)
				assert.Len(t, schema.Example, 1)
				return
			}
			assert.Equal(t, tt.want, tt.into)
		})
	}
}

// Text has no alias of an alias, and a tree built in Go may have one.
func TestYAMLMergeMarkBehindAnAliasOfAnAlias(t *testing.T) {
	twice := func(node *yaml.Node) *yaml.Node {
		for range 2 {
			node = &yaml.Node{Kind: yaml.AliasNode, Value: "m", Alias: node}
		}
		return node
	}
	tests := map[string]struct {
		text  string
		alias func(root *yaml.Node) **yaml.Node // the node to put behind two aliases
		want  *Schema
	}{
		"a value": {
			`{default: <<}`, func(root *yaml.Node) **yaml.Node { return &root.Content[1] }, &Schema{Default: "<<"},
		},
		"an entry of a list": {
			`{enum: [<<, a]}`, func(root *yaml.Node) **yaml.Node { return &root.Content[1].Content[0] },
			&Schema{Enum: []any{"<<", "a"}},
		},
		"a list": {
			`{example: [<<, a]}`, func(root *yaml.Node) **yaml.Node { return &root.Content[1] },
			&Schema{Example: []any{"<<", "a"}},
		},
		"an object": {
			`{example: {a: <<, b: 1}}`, func(root *yaml.Node) **yaml.Node { return &root.Content[1] },
			&Schema{Example: map[string]any{"a": "<<", "b": 1}},
		},
		"a key": {
			`{example: {a: <<, b: 1}}`, func(root *yaml.Node) **yaml.Node { return &root.Content[1].Content[0] },
			&Schema{Example: map[string]any{"a": "<<", "b": 1}},
		},
		"a merged null": {
			`{default: <<, <<: {default: ~}}`, func(root *yaml.Node) **yaml.Node { return &root.Content[3].Content[1] },
			&Schema{},
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			var document yaml.Node
			require.NoError(t, yaml.Unmarshal([]byte(tt.text), &document))
			target := tt.alias(document.Content[0])
			*target = twice(*target)
			var schema Schema
			require.NoError(t, document.Decode(&schema))
			assert.Equal(t, tt.want, &schema)
		})
	}
}

// A node built in Go may be a null with nothing set, or a document in a value.
func TestYAMLMergeMarkBesideANullBuiltInGo(t *testing.T) {
	document := func(tag, value string) *yaml.Node {
		return &yaml.Node{Kind: yaml.DocumentNode, Content: []*yaml.Node{{Kind: yaml.ScalarNode, Tag: tag, Value: value}}}
	}
	last := yaml.WithPlugin(mergekey.New(mergekey.WithConflicts("last")))
	for name, null := range map[string]*yaml.Node{"nothing set": {}, "in a document": document("!!null", "~")} {
		t.Run(name, func(t *testing.T) {
			var root yaml.Node
			require.NoError(t, yaml.Unmarshal([]byte(`{default: <<, x-a: <<, <<: {default: ~, x-a: ~}}`), &root))
			merged := root.Content[0].Content[5]
			merged.Content[1], merged.Content[3] = null, null
			var schema Schema
			require.NoError(t, root.Load(&schema, last))
			assert.Equal(t, Schema{Extra: map[string]any{"x-a": nil}}, schema)
		})
	}

	var root yaml.Node
	require.NoError(t, yaml.Unmarshal([]byte(`{default: ~, enum: [~, a]}`), &root))
	root.Content[0].Content[1] = document("!!merge", "<<")
	root.Content[0].Content[3].Content[0] = document("!!merge", "<<")
	var schema Schema
	require.NoError(t, root.Decode(&schema))
	assert.Equal(t, Schema{Default: "<<", Enum: []any{"<<", "a"}}, schema)
}

// Asking for a node counts against the library's limit on aliases, so a server
// that can lack no text does not.
func TestYAMLServerThatLacksNothingIsReadOnce(t *testing.T) {
	for name, tt := range map[string]struct {
		extension string
		reads     int
	}{"a number": {"1", 1}, "a merge mark": {"<<", 2}} {
		t.Run(name, func(t *testing.T) {
			var root yaml.Node
			require.NoError(t, yaml.Unmarshal([]byte("{url: u, x-a: "+tt.extension+"}"), &root))
			reads := 0
			require.NoError(t, new(Server).UnmarshalYAML(func(into any) error {
				reads++
				return root.Decode(into)
			}))
			assert.Equal(t, tt.reads, reads)
		})
	}
}

// A `.nan` key is not equal to itself, so setting its value adds another.
func TestYAMLMergeMarkUnderAKeyThatEqualsNoOther(t *testing.T) {
	var schema Schema
	require.NoError(t, yaml.Load([]byte(`{example: {1: 5, 0x1: 6, .nan: <<}}`), &schema,
		yaml.WithPlugin(mergekey.New(mergekey.WithDisable(true)))))
	assert.Len(t, schema.Example, 2)
}

// An alias that leads back to itself is refused by the library where it reads
// one, and ends the walk everywhere else.
func TestYAMLAliasedEnds(t *testing.T) {
	self := &yaml.Node{Kind: yaml.AliasNode, Value: "s"}
	self.Alias = self
	assert.Same(t, self, yamlAliased(self))
	first, second := &yaml.Node{Kind: yaml.AliasNode}, &yaml.Node{Kind: yaml.AliasNode}
	first.Alias, second.Alias = second, first
	assert.Equal(t, yaml.AliasNode, yamlAliased(&yaml.Node{Kind: yaml.AliasNode, Alias: first}).Kind)
	document := &yaml.Node{Kind: yaml.DocumentNode}
	document.Content = []*yaml.Node{{Kind: yaml.AliasNode, Alias: document}}
	assert.NotNil(t, yamlAliased(document))
	value := &yaml.Node{Kind: yaml.ScalarNode}
	chain := value
	for range 3 * yamlMaxNesting {
		chain = &yaml.Node{Kind: yaml.AliasNode, Alias: chain}
	}
	assert.Same(t, value, yamlAliased(chain))
	var schema Schema
	require.Error(t, (&yaml.Node{Kind: yaml.MappingNode, Content: []*yaml.Node{
		{Kind: yaml.ScalarNode, Value: "default"}, self,
	}}).Decode(&schema))
}

// A merge key in a tree built in Go may have no tag either.
func TestYAMLMergeMarkBelowAnUntaggedMergeKey(t *testing.T) {
	var root yaml.Node
	require.NoError(t, yaml.Unmarshal([]byte(`{example: {<<: {a: <<, b: [1]}, ~: [2], c: <<}, <<: {default: <<}}`), &root))
	var untag func(*yaml.Node)
	untag = func(node *yaml.Node) {
		if node.Kind == yaml.ScalarNode {
			node.Tag = ""
		}
		for _, child := range node.Content {
			untag(child)
		}
	}
	untag(&root)
	var schema Schema
	require.NoError(t, root.Decode(&schema))
	assert.Equal(t, "<<", schema.Default)
	assert.Equal(t, map[string]any{"a": "<<", "b": []any{1}, "c": "<<"}, schema.Example)
}

// Keys a caller lets be written many times are not compared with one another.
func TestYAMLMergeMarkWithManyRepeatedKeys(t *testing.T) {
	text := "example: {" + strings.Repeat("1: [], ", 2000) + "2: 3}"
	var err error
	allocated := allocatedBy(func() { err = yaml.Load([]byte(text), new(Schema), yaml.WithUniqueKeys(false)) })
	require.NoError(t, err)
	assert.Less(t, allocated, uint64(16<<20))
}

// A merge tag the library refuses is still refused where a schema or a boolean
// belongs.
func TestYAMLMergeMarkKeepsTheLibrarysRefusal(t *testing.T) {
	disabled := yaml.WithPlugin(mergekey.New(mergekey.WithDisable(true)))
	for _, key := range []string{"items", "additionalProperties", "additionalItems", "unevaluatedItems", "unevaluatedProperties"} {
		t.Run(key, func(t *testing.T) {
			err := yaml.Load([]byte(key+": !!merge other"), new(Schema), disabled)
			require.ErrorContains(t, err, "merge tag is disabled")
		})
	}
}
