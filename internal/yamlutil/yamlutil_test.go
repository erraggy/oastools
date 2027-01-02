package yamlutil

import (
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v4"
)

// readMap reads the document in data with ReadNode and DecodeMap.
func readMap(data []byte) (map[string]any, error) {
	var root yaml.Node
	if err := ReadNode(data, &root); err != nil {
		return nil, err
	}
	var out map[string]any
	err := DecodeMap(&root, &out)
	return out, err
}

// uniqueKeysOf returns what UniqueKeys says of the document in doc.
func uniqueKeysOf(t *testing.T, doc string) error {
	t.Helper()
	var root yaml.Node
	require.NoError(t, ReadNode([]byte(doc), &root))
	return UniqueKeys(&root)
}

func TestUniqueKeysRefusesARepeatedKey(t *testing.T) {
	tests := []struct {
		name, doc string
		want      []DuplicateKey
	}{
		{"in a small mapping", `
a: 1
b: 2
a: 3
`, []DuplicateKey{{"a", 4, 2}}},
		{"in a nested mapping", `
paths:
  /a: {get: {}, get: {}}
`, []DuplicateKey{{"get", 3, 3}}},
		{"in a mapping inside a list", `
a:
  - {k: 1}
  - {k: 1, k: 2}
`, []DuplicateKey{{"k", 4, 4}}},
		{"written three times", `
k: 1
k: 2
k: 3
`, []DuplicateKey{{"k", 3, 2}, {"k", 4, 2}}},
		{"in JSON", `{"a": 1, "a": 2}`, []DuplicateKey{{"a", 1, 1}}},
		{"a quoted and a plain spelling of one text", `
a: 1
"a": 2
`, []DuplicateKey{{"a", 3, 2}}},
		{"an alias of the text another key spells", `
x: &k foo
m: {foo: 1, *k : 2}
`, []DuplicateKey{{"foo", 3, 3}}},
		{"two aliases of scalars with one text", `
x: [&a 1, &b 1]
m:
  *a : v
  *b : v
`, []DuplicateKey{{"1", 5, 4}}},
		{"a merge key written twice", `
base: &base {x: 1}
m:
  <<: *base
  <<: *base
`, []DuplicateKey{{"<<", 5, 4}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := uniqueKeysOf(t, tt.doc)
			var dup *DuplicateKeyError
			require.ErrorAs(t, err, &dup)
			assert.Equal(t, tt.want, dup.Keys)
			assert.False(t, dup.More)
		})
	}
}

func TestUniqueKeysPassesWhatTheLibraryReads(t *testing.T) {
	for name, doc := range map[string]string{
		"an empty document": ``,
		"the same key in two mappings": `
a: {k: 1}
b: {k: 2}
`,
		"a key a merge brings in, written again": `
base: &base {x: 1, y: 2}
m:
  <<: *base
  x: 3
`,
		"keys that differ in case": `
Get: 1
get: 2
`,
		"a mapping larger than the small form": manyKeys(3*smallMapping, -1),
	} {
		t.Run(name, func(t *testing.T) {
			var want map[string]any
			require.NoError(t, yaml.Unmarshal([]byte(doc), &want))
			require.NoError(t, uniqueKeysOf(t, doc))
			got, err := readMap([]byte(doc))
			require.NoError(t, err)
			assert.Equal(t, want, got)
		})
	}
}

func TestDecodeMapRefusesADocumentThatIsNoObject(t *testing.T) {
	_, err := readMap([]byte(`text`))
	assert.EqualError(t, err, "yaml: construct errors: line 1: cannot construct !!str `text` into map[string]interface {}")
}

// Keys of different kinds are different keys even when neither has text, as an
// empty string and an empty list have none.
func TestUniqueKeysTellsKindsApart(t *testing.T) {
	const emptyTextAndEmptyList = `"": 1
[]: 2
`
	for name, doc := range map[string]string{
		"in a small mapping": emptyTextAndEmptyList,
		"in a large mapping": emptyTextAndEmptyList + manyKeys(3*smallMapping, -1),
	} {
		t.Run(name, func(t *testing.T) {
			var root yaml.Node
			require.NoError(t, yaml.Unmarshal([]byte(doc), &root))
			assert.NoError(t, UniqueKeys(&root))
		})
	}
}

// A mapping of every size around the switch from comparing keys to indexing
// them reports a repeat wherever it is.
func TestUniqueKeysFindsARepeatAtEverySize(t *testing.T) {
	for size := 2; size <= 2*smallMapping+2; size++ {
		for _, at := range []int{1, size / 2, size - 1} {
			err := uniqueKeysOf(t, manyKeys(size, at))
			var dup *DuplicateKeyError
			require.ErrorAs(t, err, &dup, "size %d, repeat at %d", size, at)
			assert.Equal(t, []DuplicateKey{{"k0", at + 1, 1}}, dup.Keys, "size %d, repeat at %d", size, at)
		}
	}
}

func TestErrorNamesTheFirstRepeatsAndStops(t *testing.T) {
	doc := "a:\n" + strings.Repeat("  k: 1\n", repeats)
	err := uniqueKeysOf(t, doc)
	var dup *DuplicateKeyError
	require.ErrorAs(t, err, &dup)
	assert.Len(t, dup.Keys, maxReportedKeys)
	assert.True(t, dup.More)
	assert.Equal(t, DuplicateKey{"k", 3, 2}, dup.Keys[0])
	assert.Equal(t, DuplicateKey{"k", 4, 2}, dup.Keys[1])
	assert.Less(t, len(err.Error()), 1000)
	assert.Contains(t, err.Error(), `line 3: mapping key "k" already defined at line 2`)
	assert.Contains(t, err.Error(), "no further keys were checked")

	small := `k: 1
k: 2
`
	assert.EqualError(t, uniqueKeysOf(t, small), `yaml: a mapping holds a key more than once:
  line 2: mapping key "k" already defined at line 1`)
}

// Refusing a mapping that repeats a key costs memory in proportion to the
// document, where the library's own check costs the square of it.
func TestRepeatedKeysAreRefusedCheaply(t *testing.T) {
	var root yaml.Node
	require.NoError(t, ReadNode([]byte("a:\n"+strings.Repeat("  k: 1\n", repeats)), &root))
	allocated := testing.AllocsPerRun(3, func() {
		checked = UniqueKeys(&root)
	})
	assert.Less(t, allocated, float64(20*repeats), "allocations for %d repeats of one key", repeats)
}

// A document with no repeated key is checked without allocating for a mapping
// of up to smallMapping keys.
func TestUniqueKeysAllocatesNothingForSmallMappings(t *testing.T) {
	var root yaml.Node
	require.NoError(t, yaml.Unmarshal([]byte(manyKeys(smallMapping, -1)), &root))
	assert.Zero(t, testing.AllocsPerRun(10, func() { checked = UniqueKeys(&root) }))
	assert.NoError(t, checked)
}

// checked keeps a result where the compiler cannot prove it unused, as a caller
// that returns it does.
var checked error

// The anchor is named again between two keys that are aliases of it, so they
// are different keys, which the library's own check calls one.
const aliasKeysOfARenamedAnchor = `
x: [&a p]
m: {*a : v, k: &a q, *a : w}
`

func TestDecodeMapLeavesOutTheLibrarysCheck(t *testing.T) {
	var root yaml.Node
	require.NoError(t, yaml.Unmarshal([]byte(aliasKeysOfARenamedAnchor), &root))
	require.NoError(t, UniqueKeys(&root))

	var out map[string]any
	require.NoError(t, DecodeMap(&root, &out))
	assert.Equal(t, map[string]any{"p": "v", "k": "q", "q": "w"}, out["m"])
}

// An error holds the start of a long key, not all of it.
func TestErrorShortensALongKey(t *testing.T) {
	long := strings.Repeat("k", 5000)
	err := uniqueKeysOf(t, long+": 1\n"+long+": 2\n")
	var dup *DuplicateKeyError
	require.ErrorAs(t, err, &dup)
	assert.Equal(t, strings.Repeat("k", maxKeyText)+"...", dup.Keys[0].Key)

	// A character the cut would split is left out whole.
	split := strings.Repeat("k", maxKeyText-1) + "é" + long
	err = uniqueKeysOf(t, split+": 1\n"+split+": 2\n")
	require.ErrorAs(t, err, &dup)
	assert.Equal(t, strings.Repeat("k", maxKeyText-1)+"...", dup.Keys[0].Key)
}

// repeats is how often the tests of cost write one key. It is small enough that
// the YAML library's own check, which costs the square of it, fails a test
// instead of exhausting memory.
const repeats = 500

func BenchmarkUniqueKeys(b *testing.B) {
	var root yaml.Node
	require.NoError(b, yaml.Unmarshal([]byte(manyKeys(2000, -1)), &root))
	b.ReportAllocs()
	for b.Loop() {
		require.NoError(b, UniqueKeys(&root))
	}
}

// manyKeys returns a mapping of size keys, one per line, in which the key on
// line repeat+1 is the first key again; no key repeats when repeat is negative.
func manyKeys(size, repeat int) string {
	var b strings.Builder
	for i := range size {
		if i == repeat {
			b.WriteString("k0: x\n")
			continue
		}
		fmt.Fprintf(&b, "k%d: {v: %d}\n", i, i)
	}
	return b.String()
}

// TextKey marks a scalar key as a string, which decodes it as the text written.
func TestTextKeyMarksAScalarKeyAsAString(t *testing.T) {
	var root yaml.Node
	require.NoError(t, yaml.Unmarshal([]byte(`
plain: a
"quoted": b
404: c
0x1F: d
1.10: e
true: f
2001-01-01: g
!!binary aGk=: h
!!int "7": i
null: j
Null: k
NULL: l
~: m
`), &root))
	mapping := root.Content[0]
	var texts []string
	for i := 0; i+1 < len(mapping.Content); i += 2 {
		key := mapping.Content[i]
		text, null := TextKey(key)
		require.False(t, null, key.Value)
		require.Same(t, key, text, "a key nothing else names is marked in place")
		var decoded any
		require.NoError(t, text.Decode(&decoded))
		require.IsType(t, "", decoded, key.Value)
		texts = append(texts, decoded.(string))
	}
	assert.Equal(t, []string{"plain", "quoted", "404", "0x1F", "1.10", "true", "2001-01-01", "aGk=", "7", "null", "Null", "NULL", "~"}, texts)
}

// A scalar an alias may name as a value keeps its own type: the key is a copy.
func TestTextKeyCopiesAScalarAnAliasMayName(t *testing.T) {
	var root yaml.Node
	require.NoError(t, yaml.Unmarshal([]byte(`
code: &code 404
&anchored 200: by anchor
*code : by alias
`), &root))
	mapping := root.Content[0]
	value, anchored, alias := mapping.Content[1], mapping.Content[2], mapping.Content[4]

	text, null := TextKey(anchored)
	require.False(t, null)
	assert.NotSame(t, anchored, text)
	assert.Equal(t, yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: "200", Line: 3, Column: 1}, *text)
	assert.Equal(t, "!!int", anchored.Tag, "the anchored key is as written")
	assert.Equal(t, "anchored", anchored.Anchor)

	text, null = TextKey(alias)
	require.False(t, null)
	assert.Equal(t, yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: "404", Line: 4, Column: 1}, *text,
		"the copy is where the key was written")
	assert.Equal(t, "!!int", value.Tag, "the value the alias names is as written")
	var decoded any
	require.NoError(t, value.Decode(&decoded))
	assert.Equal(t, 404, decoded)
}

// A null key with no spelling, a string key, a merge key and a non-scalar key
// are left as written.
func TestTextKeyLeavesOtherKeysAsTheyAre(t *testing.T) {
	var root yaml.Node
	require.NoError(t, yaml.Unmarshal([]byte(`
text: &text name
nothing: &nothing !!null ""
!!null "": null key
*nothing : alias of null
*text : alias of text
<<: {merged: 1}
[a, b]: list key
{a: b}: object key
`), &root))
	mapping := root.Content[0]
	wantNull := []bool{false, false, true, true, false, false, false, false}
	for i := 0; i+1 < len(mapping.Content); i += 2 {
		key := mapping.Content[i]
		before := *key
		text, null := TextKey(key)
		assert.Equal(t, wantNull[i/2], null, "key %d, line %d", i/2, key.Line)
		assert.Same(t, key, text, "key %d, line %d", i/2, key.Line)
		assert.Equal(t, before, *key, "key %d, line %d", i/2, key.Line)
	}
}
